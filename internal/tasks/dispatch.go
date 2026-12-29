package tasks

import (
	"context"
	"errors"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func (s *Owner) admitReadyTask(taskID string, plan state.TaskReservation) (state.Task, bool, bool, error) {
	if s.effects.BeforeAdmission != nil {
		s.effects.BeforeAdmission()
	}
	if plan.Claim == state.ClaimBorrowed {
		return s.store.AdmitReadyTask(taskID, plan, 0)
	}
	// Order the charged reservation with settings publication. Planning and
	// runtime startup stay outside this critical section.
	unlock := s.effects.LockSettings()
	defer unlock()
	return s.store.AdmitReadyTask(taskID, plan, s.effects.Budget())
}

// PlanTaskStart decides what this start would do to a runtime before anything is
// claimed: the agent it acts on, the generation it acts under, and whether it
// creates, wakes, or borrows that runtime (TS-10.R4).
func (s *Owner) PlanTaskStart(task state.Task) (state.TaskReservation, bool) {
	attemptID := s.effects.NewAttemptID()
	// A task that already confirmed an assignee acts on that same agent, whatever
	// its target kind. A retried launch-spec task resumes the agent it created
	// rather than minting a second one, which would fork its transcript and its
	// attached-context membership (FS-16.R23).
	if task.AssignedAgentID != "" {
		return s.planExistingAgentStart(task, attemptID, task.AssignedAgentID)
	}
	switch task.TargetKind {
	case state.TargetLaunch:
		agentID, err := s.store.NewAgentID()
		if err != nil {
			s.log.Debug("mint task agent failed", "task", task.TaskID, "err", err)
			return state.TaskReservation{}, false
		}
		// The generation is the attempt id, as it is for a pipeline stage: one
		// start attempt is exactly one launch generation.
		return state.TaskReservation{
			AttemptID: attemptID, AgentID: agentID, Generation: attemptID,
			Claim: state.ClaimCreated,
		}, true
	default:
		return s.planExistingAgentStart(task, attemptID, task.TargetAgentID)
	}
}

// planExistingAgentStart decides how this start would treat an agent that
// already exists. Borrowing a runtime that is already up brings up no process
// and takes no budget; waking a stopped one does. Eligibility is deliberately
// not decided here: a target that can never be started parks its task, and
// parking is a transition out of starting, so it happens once the reservation
// exists.
func (s *Owner) planExistingAgentStart(task state.Task, attemptID, agentID string) (state.TaskReservation, bool) {
	if blocked, err := s.effects.QuotaBlocksAgent(agentID); err != nil || blocked {
		return state.TaskReservation{}, false
	}
	claim := state.ClaimWoke
	generation := attemptID
	if _, err := s.store.ReadRunning(agentID); err == nil {
		claim = state.ClaimBorrowed
		generation = s.effects.Generation(agentID)
		if generation == "" {
			s.log.Debug("task target runtime has no local generation", "task", task.TaskID, "agent", agentID)
			return state.TaskReservation{}, false
		}
	} else if !errors.Is(err, state.ErrNotFound) {
		s.log.Debug("task target liveness read failed", "task", task.TaskID, "err", err)
		return state.TaskReservation{}, false
	}
	return state.TaskReservation{
		AttemptID: attemptID, AgentID: agentID, Generation: generation, Claim: claim,
	}, true
}

// StartAdmittedTask performs the effect the reservation authorized. A task that
// brings up its own agent launches it; one that targets an existing agent crosses
// into that conversation through the dependency activation kind (FS-16.R6).
func (s *Owner) StartAdmittedTask(ctx context.Context, task state.Task) {
	unlock := s.LockStart(task.TaskID)
	defer unlock()
	// Admission and the effect are deliberately separated, so cancellation can
	// finish in between. Re-read under the same server claim cancel takes before
	// launching, resuming, or prompting (TS-10.R4, INV §5).
	fresh, err := s.store.ReadTask(task.TaskID)
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		s.taskProgression.deferTaskStart(task, "read admitted task")
		return
	}
	if err != nil || fresh.State != state.TaskStarting || fresh.StartAttemptID != task.StartAttemptID {
		return
	}
	task = fresh
	if task.RuntimeClaim == state.ClaimCreated {
		s.StartLaunchedTask(ctx, task)
		return
	}
	s.startExistingAgentTask(ctx, task)
}

// lockTaskStart serializes only one task's effect with its cancellation. The
// dispatcher may still launch independent tasks concurrently up to its worker
// and runtime budgets (FS-16.R7, INV §5).
func (s *Owner) LockStart(taskID string) func() {
	s.taskStartMu.Lock()
	lock := s.taskStartLocks[taskID]
	if lock == nil {
		lock = &taskStartLock{}
		s.taskStartLocks[taskID] = lock
	}
	lock.refs++
	s.taskStartMu.Unlock()

	lock.mu.Lock()
	return func() {
		lock.mu.Unlock()
		s.taskStartMu.Lock()
		lock.refs--
		if lock.refs == 0 {
			delete(s.taskStartLocks, taskID)
		}
		s.taskStartMu.Unlock()
	}
}

func (s *Owner) tryLockTaskStart(taskID string) (func(), bool) {
	s.taskStartMu.Lock()
	lock := s.taskStartLocks[taskID]
	if lock == nil {
		lock = &taskStartLock{}
		s.taskStartLocks[taskID] = lock
	}
	lock.refs++
	s.taskStartMu.Unlock()
	if !lock.mu.TryLock() {
		s.taskStartMu.Lock()
		lock.refs--
		if lock.refs == 0 {
			delete(s.taskStartLocks, taskID)
		}
		s.taskStartMu.Unlock()
		return nil, false
	}
	return func() {
		lock.mu.Unlock()
		s.taskStartMu.Lock()
		lock.refs--
		if lock.refs == 0 {
			delete(s.taskStartLocks, taskID)
		}
		s.taskStartMu.Unlock()
	}, true
}

// StartLaunchedTask brings up a new agent for a launch-spec task and then settles
// the row: confirmed into running, given back on a deferral, or spent as one of
// the bounded attempts on a real failure (FS-16.R25, TS-10.R4).
func (s *Owner) StartLaunchedTask(ctx context.Context, task state.Task) {
	// Launch mints the same agent-keyed registration as resume, so the claim
	// covers the launch and its first assignment prompt (TS-01.R16, INV §4/§5).
	if !s.effects.ClaimLifecycle(task.AssignedAgentID) {
		s.taskProgression.deferTaskStart(task, "lifecycle busy")
		return
	}
	defer s.effects.ReleaseLifecycle(task.AssignedAgentID)

	// A known orchestrator never launches without its frozen guidance; the
	// bounded start attempts surface a persistent failure (TS-09.R58).
	instructions, err := s.effects.OrchestratorInstructions(task)
	if err != nil {
		s.taskProgression.FailTaskStart(task, "launch failed: "+err.Error())
		return
	}
	// Pipeline lineage, not the request, selects the run's checkout
	// (TS-09.R62); a lineage read failure never falls back to the project.
	workspaceID, err := s.store.PipelineWorkspaceIDForTask(task.TaskID)
	if err != nil {
		s.taskProgression.FailTaskStart(task, "launch failed: "+err.Error())
		return
	}
	ae := s.effects.Launch(ctx, task, instructions, workspaceID)
	if ae != nil {
		if ctx.Err() != nil {
			s.taskProgression.deferTaskStart(task, "server shutting down")
			return
		}
		s.taskProgression.FailTaskStart(task, "launch failed: "+ae.Message)
		return
	}
	// The task's instruction is the assignment input FS-00.R14–R15 permits, sent
	// as an ordinary turn exactly as a pipeline stage's assignment is. The turn's
	// preparer builds the current assignment and confirms the start before the
	// provider can act on it (FS-16.R60–R61, TS-10.R64).
	if err := s.effects.StartAssignment(task.AssignedAgentID, task.TaskID); err != nil {
		// The claim is already held, so use the unclaimed stop core.
		if stopErr := s.effects.StopClaimed(ctx, task.AssignedAgentID); stopErr != nil {
			s.log.Debug("stop failed task runtime failed", "agent", task.AssignedAgentID, "err", stopErr)
			// The starting reservation is the only durable ownership of this
			// runtime. Keep it until a retry stops the runtime (INV §4/§15).
			s.taskProgression.retainTaskStart(taskStartSettlement{task: task, outcome: startFailed,
				reason: "assignment was not delivered: " + err.Error(), stopRuntime: true})
			return
		}
		s.taskProgression.FailTaskStart(task, "assignment was not delivered: "+err.Error())
		return
	}
}

// startExistingAgentTask crosses into an agent's existing conversation with one
// host-owned dependency activation: the same primitive mail uses, with its own
// instruction and its own retry policy. The activation stays actionable until the
// task confirms its start, so a deferral returns both the row and the task rather
// than spending either (TS-10.R5, R6).
func (s *Owner) startExistingAgentTask(ctx context.Context, task state.Task) {
	agent, err := s.store.ReadAgent(task.AssignedAgentID)
	if errors.Is(err, state.ErrNotFound) {
		s.taskProgression.ParkTaskStart(task, "the target agent no longer exists")
		return
	}
	if err != nil {
		s.taskProgression.deferTaskStart(task, "read target agent")
		return
	}
	// FS-07's messaging boundary: a terminal agent has no model turn to give, so
	// this can never become startable and retrying it is not a repair (FS-16.R2).
	if agent.Interface != "chat" {
		s.taskProgression.ParkTaskStart(task, "the target agent runs a terminal interface and cannot execute work")
		return
	}
	if agent.Archived {
		s.taskProgression.ParkTaskStart(task, "the target agent is archived")
		return
	}
	// The creation-time workspace rule is checked again here, so a target that
	// moved checkouts after the task was written is still refused (FS-14.R95).
	if err := s.store.CheckPipelineTaskTarget(task.TaskID, agent.AgentID); errors.Is(err, state.ErrTaskTargetWorkspace) {
		s.taskProgression.ParkTaskStart(task, TargetWorkspaceMismatch)
		return
	} else if err != nil {
		s.taskProgression.deferTaskStart(task, "read target workspace")
		return
	}
	activation, err := s.store.EnsurePendingDependencyActivation(task.AssignedAgentID, task.TaskID)
	if err != nil {
		s.log.Debug("ensure dependency activation failed", "task", task.TaskID, "err", err)
		s.taskProgression.deferTaskStart(task, "ensure activation")
		return
	}
	token, claimed, err := s.store.ClaimActivation(state.ActivationKindDependency, activation.ActivationID)
	if err != nil {
		s.log.Debug("claim dependency activation failed", "task", task.TaskID, "err", err)
	}
	if err != nil || !claimed {
		s.taskProgression.deferTaskStart(task, "claim activation")
		return
	}

	running := false
	if _, err := s.store.ReadRunning(task.AssignedAgentID); err == nil {
		running = true
	} else if !errors.Is(err, state.ErrNotFound) {
		s.log.Debug("task target liveness read failed", "task", task.TaskID, "err", err)
		s.settleActivationStart(task, activation, token, false, false, nil)
		return
	}
	// The reservation decides whether finishing stops this runtime, so a target
	// that changed liveness between planning and starting is re-planned on the
	// next pass rather than started under a claim that is now wrong (FS-16.R4).
	if running != (task.RuntimeClaim == state.ClaimBorrowed) {
		s.settleActivationStart(task, activation, token, false, false, nil)
		return
	}
	if running {
		generation := s.effects.Generation(task.AssignedAgentID)
		if generation == "" {
			s.settleActivationStart(task, activation, token, false, false, nil)
			return
		}
		if agy, strict := s.effects.ReportMode(task.AssignedAgentID, generation); agy && !strict {
			s.releaseDependencyActivation(activation, token)
			s.taskProgression.ParkTaskStart(task, "Antigravity coordinated work requires a qualified report registration")
			return
		}
		if generation != task.AssignedGeneration {
			updated, ok, err := s.store.SetTaskStartGeneration(task.TaskID, task.StartAttemptID, generation)
			if err != nil || !ok {
				s.log.Debug("record borrowed task generation failed", "task", task.TaskID, "err", err)
				s.settleActivationStart(task, activation, token, false, false, nil)
				return
			}
			task = updated
		}
		attempted, started := s.effects.Activate(ctx, activation, token)
		s.settleActivationStart(task, activation, token, attempted, started, nil)
		return
	}
	// A stopped target is woken on exactly the terms mail is (FS-16.R19).
	ok, ae := s.effects.WakeCandidate(task.AssignedAgentID)
	if ae != nil {
		s.log.Debug("task wake candidacy failed", "task", task.TaskID, "err", ae.Message)
		s.settleActivationStart(task, activation, token, false, false, nil)
		return
	}
	if !ok {
		s.releaseDependencyActivation(activation, token)
		s.taskProgression.ParkTaskStart(task, "the target agent cannot be woken for work")
		return
	}
	// The woken generation and its turn are bound by the turn's own confirmation,
	// before the provider can act (TS-10.R64).
	// The resume runs under the generation this attempt already reserved, so a
	// crash before that binding still names the process it started (TS-10.R15).
	attempted, started, refusal := s.effects.Wake(ctx, activation, token, task.AssignedGeneration)
	s.settleActivationStart(task, activation, token, attempted, started, refusal)
}

// settleActivationStart resolves the task and its activation together. A turn
// that never crossed the attempt boundary spent nothing: both go back. A turn
// that crossed it consumed the opportunity, so the row is retired either way and
// only the task's fate differs (TS-10.R5, FS-16.R25). A started turn was
// already confirmed by its preparer; a turn that did not start spends an
// attempt, and that write is a no-op when confirmation already happened.
func (s *Owner) settleActivationStart(task state.Task, activation state.Activation, token string, attempted, started bool, refusal *runtime.APIError) {
	if !attempted {
		s.releaseDependencyActivation(activation, token)
		s.taskProgression.deferTaskStart(task, "the activation turn did not start")
		return
	}
	if !started {
		reason := "the assignment turn did not complete"
		if refusal != nil && refusal.Code == runtime.CodeProviderSettingRefused {
			reason = refusal.Message
		}
		s.taskProgression.FailTaskStart(task, reason)
	}
	if err := s.store.RetireActivation(state.ActivationKindDependency, activation.ActivationID, token); err != nil {
		s.log.Debug("retire dependency activation failed", "activation", activation.ActivationID, "err", err)
	}
}

func (s *Owner) releaseDependencyActivation(activation state.Activation, token string) {
	if err := s.store.ReleaseActivation(state.ActivationKindDependency, activation.ActivationID, token); err != nil {
		s.log.Debug("release dependency activation failed", "activation", activation.ActivationID, "err", err)
	}
}

// ConfirmTaskStart is the only transition into running: the assignment is in a
// live runtime that holds it (FS-16.R6, TS-10.R4).
func (s *Owner) ConfirmTaskStart(task state.Task) {
	if confirmed, ok, err := s.store.ConfirmTaskStart(task.TaskID, task.StartAttemptID); err != nil {
		s.log.Warn("confirm task start failed", "task", task.TaskID, "attempt", task.StartAttemptID, "err", err)
	} else if !ok {
		s.log.Debug("task start was settled by someone else", "task", task.TaskID)
	} else {
		// A pipeline association becomes standing-owner authority only after the
		// dispatcher confirmed this exact task/runtime assignment. A coordinator
		// or an unstarted task can therefore never report a stage by lineage alone.
		s.effects.PublishPipelineOwner(confirmed.TaskID)
		s.effects.Publish(confirmed)
	}
}

// RecoverTasks is the one bounded startup sweep over dependent work. It never
// asks whether a pre-crash runtime survived, because the registry starts empty
// and stale reconciliation deliberately never re-adopts a live process, so that
// question is unanswerable by construction. Every `starting` row is resolved from
// what it durably reserved instead (TS-10.R15, FS-16.R17).
//
// Failing as a whole is fatal to startup for the same reason it is for mail
// activations: a task left `starting` is invisible to the dispatcher, which only
// ever lists ready rows, so its work would never run again. A single task's
// failure is isolated and does not abort the sweep (INV §7).
func (s *Owner) RecoverTasks(ctx context.Context) error {
	if err := s.store.DiscardDependencyActivations(); err != nil {
		return err
	}
	if err := s.ReconcileDueTaskCleanup(ctx); err != nil {
		return err
	}
	unfinished, err := s.store.TasksInStates(state.TaskStarting, state.TaskRunning, state.TaskWaiting)
	if err != nil {
		return err
	}
	for _, task := range unfinished {
		if task.State == state.TaskWaiting || task.PendingRelease || task.PendingYield {
			continue
		}
		// A room-backed stage task has no runtime of its own: its room holds
		// uncertain work for explicit recovery (TS-10.R38, TS-14.R14).
		if task.TargetKind == state.TargetThinkTank {
			continue
		}
		s.RecoverStart(ctx, task)
	}
	// Arms may have been satisfied by a result committed just before the crash.
	// Re-evaluating is a no-op when nothing changed, because evaluation reads the
	// durable registration rather than an event.
	armed, err := s.store.TasksInStates(state.TaskArmed)
	if err != nil {
		return err
	}
	for _, task := range armed {
		taskID := task.TaskID
		task, err = s.store.ReadTask(taskID)
		if err != nil {
			s.log.Warn("task recovery read arms failed", "task", taskID, "err", err)
			continue
		}
		for _, arm := range task.Arms {
			if arm.Kind != state.ArmWorkResult || arm.State != state.ArmUnsatisfied {
				continue
			}
			s.EvaluateSourceResult(arm.SourceKind, arm.SourceID)
		}
	}
	// A watched change committed just before the crash lost its notification.
	// The first batch is rediscovered here; the dispatcher tick continues it.
	s.ReconcileTaskWaits()
	return nil
}

func (s *Owner) publishRestartInterruption(taskID string) {
	if interrupted, err := s.store.ReadTask(taskID); err != nil {
		s.log.Warn("read committed restart interruption", "task", taskID, "err", err)
	} else if interrupted.State == state.TaskInterrupted {
		s.effects.Publish(interrupted)
	}
	s.NotifyTaskWaiters(taskID)
	s.effects.RecoverStage(taskID, "restart_interrupted", false)
}

// InterruptTaskOnExit is the runtime-exit half of FS-16.R16: an assignee that
// goes away before recording a result leaves its task interrupted, needing
// attention, with its claim and slot released — never converted into a result.
// A task that already recorded one is untouched, which is what makes the stop
// that follows a report safe.
func (s *Owner) InterruptTaskOnExit(agentID, generation, cause string) {
	if task, err := s.store.AssignedTask(agentID); err == nil && task.AssignedGeneration == generation {
		held, err := s.store.QuotaHoldsTask(task)
		if err != nil {
			s.log.Error("read quota-held assignment on exit", "agent", agentID, "err", err)
			return
		}
		if held {
			return
		}
	}
	recoveryKind := "unexpected_exit"
	if cause == "requested_stop" {
		recoveryKind = "interrupted"
	}
	if task, ok, err := s.store.InterruptTaskForAgent(agentID, generation,
		"the assigned agent went away before recording a result: "+cause, recoveryKind); err != nil {
		s.log.Warn("interrupt task on agent exit", "agent_id", agentID, "err", err)
	} else if ok {
		s.effects.Publish(task)
		s.NotifyTaskWaiters(task.TaskID)
		if s.effects.HasPipeline() && cause == "requested_stop" {
			// A person stopped this owner: recovery never restarts stopped work.
			s.effects.PauseInterruptedOwner(task.TaskID, "interrupted")
		} else {
			s.effects.RecoverStage(task.TaskID, "interrupted", false)
		}
		s.log.Info("task interrupted by agent exit", "agent_id", agentID, "cause", cause)
	}
}

// stopTaskRuntime stops the exact generation a task's runtime claim owns. A
// newer generation is never this obligation's to stop. The stop's authority
// comes from the committed intent, not from the caller: an agent-reported
// result or a yield is deferred, so even a timer retry with no observed turn
// stops a live owner only while idle or settling endingTurn; settled=false
// means it is still busy (TS-10.R19/R35/R48, INV §5).
func (s *Owner) StopTaskRuntime(ctx context.Context, task state.Task, endingTurn string) (bool, error) {
	agentID, generation := task.AssignedAgentID, task.AssignedGeneration
	if !s.effects.ClaimLifecycle(agentID) {
		return false, nil
	}
	defer s.effects.ReleaseLifecycle(agentID)
	return s.effects.StopExecution(ctx, agentID, generation, deferredTaskCleanup(task), endingTurn)
}
