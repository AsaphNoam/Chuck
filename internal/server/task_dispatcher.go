package server

import (
	"context"
	"errors"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/tasks"
)

const (
	// taskDispatchInterval is the dispatcher's ticker. Durable rows are the
	// authority, so a missed notification costs latency, never correctness
	// (TS-10.R2).
	taskDispatchInterval = tasks.DispatchInterval
	// taskDispatchBatch bounds one pass both ways: how many ready rows it reads
	// and how many starts it may have in flight across passes (TS-10.R3).
	taskDispatchBatch = tasks.DispatchBatch
)

// startTaskDispatcher runs the admission loop beside the activation executor,
// in this process and with no second scheduler (TS-10.R1).
func (s *Server) startTaskDispatcher(ctx context.Context) {
	go s.runTaskDispatcher(ctx)
}

func (s *Server) runTaskDispatcher(ctx context.Context) {
	ticker := time.NewTicker(taskDispatchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.quotaContinuation.repair(ctx); err != nil {
				s.log.Error("repair quota continuation notices", "err", err)
			}
			s.dispatchQuotaContinuations(ctx)
			if err := s.tasks.ReconcileDueTaskCleanup(ctx); err != nil {
				s.log.Debug("list due task cleanup", "err", err)
			}
			if s.pipelineMgr != nil {
				s.pipelineMgr.ReconcilePending(ctx)
				s.recoverMissedStageStalls()
			}
			s.tasks.ReconcileTaskWaits()
			s.tasks.ReconcileParkedTaskSources()
			s.resolveDueTimeArms()
			s.processDueSchedules()
			s.recoverStartingTasks(ctx)
			s.continueQueuedInput()
			s.dispatchReadyTasks(ctx)
		}
	}
}

func (s *Server) recoverStartingTasks(ctx context.Context) {
	// The startup queue also retains failed interruptions of running tasks.
	s.tasks.RetryStarts(ctx)
}

// dispatchCommittedTasks starts work a caller has just committed without waiting
// for the ticker. A pass admits any ready task and its starts outlive the caller,
// so they belong to the server: a returned HTTP request must not cancel them and
// shutdown must (TS-10.R17).
func (s *Server) dispatchCommittedTasks() {
	s.dispatchReadyTasks(s.lifetime)
}

// beginShutdown ends the server lifetime between admission batches.
func (s *Server) beginShutdown() {
	s.tasks.StopAdmission(s.cancelLifetime)
}

func (s *Server) dispatchReadyTasks(ctx context.Context) {
	if s.recovering.Load() || s.registry == nil {
		return
	}
	s.tasks.DispatchReady(ctx)
}

func (s *Server) publishTaskPipelineOwner(taskID string) {
	visit, err := s.stateStore.ReadPipelineStageTaskByTask(taskID)
	if errors.Is(err, state.ErrNotFound) {
		return
	}
	if err != nil {
		s.log.Warn("read bound pipeline standing owner", "task", taskID, "err", err)
		return
	}
	s.log.Info("bound pipeline standing owner", "run", visit.RunID, "task", taskID, "agent", visit.StandingAgentID)
	run, err := s.stateStore.ReadPipelineRun(visit.RunID)
	if err != nil {
		s.log.Warn("read run after binding standing owner", "run", visit.RunID, "task", taskID, "err", err)
		return
	}
	s.publishPipelineRun(run)
}

// A zero budget defers charged work until the settings can be read again.
// An absent field in a readable config still gets the configured default.
func (s *Server) taskConcurrencyBudget() int {
	cfg, err := s.configStore.ReadConfig()
	if err != nil {
		s.log.Debug("read task concurrency budget failed", "err", err)
		return 0
	}
	normalizeTaskConcurrency(&cfg)
	return cfg.TaskConcurrency
}

// dispatchTurnEnd fans one completed turn out to every control plane that waits
// for a turn boundary. Both wait for the same thing and for the same reason —
// an agent that reported a result is still receiving that call's response, so
// nothing may stop it until the turn ends — so this is one dispatch with two
// subscribers rather than two paths (TS-10.R19, TS-09.R9–R11, INV §2).
func (s *Server) dispatchTurnEnd(agentID, generation, turnID string) {
	s.tasks.OnTurnEnd(context.Background(), agentID, generation, turnID)
	s.continueQueuedInput()
	if s.pipelineMgr != nil {
		task, _, err := s.stateStore.PipelineStageTaskForAssignee(agentID, generation)
		if err == nil {
			if err := s.pipelineMgr.Reconcile(context.Background(), task.RunID); err != nil {
				s.pipelineMgr.RecordReconcileFailure(task.RunID, err)
				s.log.Warn("pipeline task release reconcile", "task", task.TaskID, "err", err)
			}
		}
	}
	s.nudgeStalledOwner(agentID, generation)
}

// reconcilePipelineForTask re-drives the run a settled cleanup effect belongs to.
// A release completed here has no turn boundary behind it — it can be the retry
// timer finishing a transient stop failure, or startup recovery — so without
// this the run sits in `finishing`/`stopping` with nothing left to wake it
// (TS-09.R42/R43, INV §15).
func (s *Server) reconcilePipelineForTask(task state.Task) {
	if s.pipelineMgr == nil {
		return
	}
	lineage, err := s.stateStore.ReadTaskLineage(task.TaskID)
	if errors.Is(err, state.ErrNotFound) || (err == nil && lineage.PipelineRunID == "") {
		return
	}
	if err != nil {
		s.log.Debug("read cleanup task lineage", "task", task.TaskID, "err", err)
		return
	}
	if err := s.pipelineMgr.Reconcile(context.Background(), lineage.PipelineRunID); err != nil {
		s.pipelineMgr.RecordReconcileFailure(lineage.PipelineRunID, err)
		s.log.Warn("pipeline cleanup reconcile", "task", task.TaskID, "run", lineage.PipelineRunID, "err", err)
	}
}

// taskDependencies wires the existing guarded effects at task decision boundaries.
func (s *Server) taskDependencies() tasks.Dependencies {
	return tasks.Dependencies{
		Store: s.stateStore, Log: s.log,
		Effects: tasks.Effects{
			Budget: s.taskConcurrencyBudget,
			LockSettings: func() func() {
				s.configMu.Lock()
				return s.configMu.Unlock
			},
			BeforeAdmission: func() {
				if s.beforeTaskAdmission != nil {
					s.beforeTaskAdmission()
				}
			},
			NewAttemptID:             func() string { return "ta_" + mintHookToken() },
			QuotaBlocksAgent:         s.quotaBlocksAgent,
			Generation:               func(agentID string) string { return s.taskGeneration(agentID) },
			ClaimLifecycle:           s.claimLifecycle,
			ReleaseLifecycle:         s.releaseLifecycle,
			OrchestratorInstructions: s.pipelineOrchestratorInstructions,
			Launch: func(ctx context.Context, task state.Task, instructions, workspaceID string) *runtime.APIError {
				_, ae := s.launchAgent(ctx, launchRequest{
					Role: task.Role, Project: task.Project, Backend: task.Backend, Model: task.Model,
					Effort: task.Effort, Fast: task.Fast, Interface: "chat", Name: task.DisplayName, Group: task.Group,
				}, launchOptions{AgentID: task.AssignedAgentID, Generation: task.AssignedGeneration, OrchestratorInstructions: instructions, WorkspaceID: workspaceID})
				return ae
			},
			StartAssignment: s.registry.StartLaunchedTask,
			StopClaimed:     s.stopRuntimeClaimed,
			StopExecution:   s.stopExecutionClaimed,
			ReportMode: func(agentID, generation string) (bool, bool) {
				return s.registry.Chat().AntigravityTaskReportMode(agentID, generation)
			},
			Activate: func(ctx context.Context, activation state.Activation, token string) (bool, bool) {
				return s.runActivationTurn(ctx, state.ActivationKindDependency, activation, token)
			},
			WakeCandidate: func(agentID string) (bool, *runtime.APIError) {
				_, ok, ae := s.wakeCandidate(agentID)
				return ok, ae
			},
			Wake: func(ctx context.Context, activation state.Activation, token, generation string) (bool, bool, *runtime.APIError) {
				return s.wakeForActivation(ctx, state.ActivationKindDependency, activation, token, generation)
			},
			AssignmentContext:     s.messaging.AssignmentContext,
			BorrowedSettled:       s.registry.TaskTurnSettled,
			CancelBorrowed:        s.registry.CancelGuarded,
			Reap:                  s.execution.ReapInterruptedStart,
			Publish:               s.publishTaskUpdate,
			PublishPipelineOwner:  s.publishTaskPipelineOwner,
			RecoverParkedStage:    s.recoverParkedStageTask,
			DispatchCommitted:     s.dispatchCommittedTasks,
			ReconcilePipeline:     s.reconcilePipelineForTask,
			HasPipeline:           func() bool { return s.pipelineMgr != nil },
			RecoverStage:          s.recoverStageTask,
			PauseInterruptedOwner: s.pauseInterruptedOwner,
		},
	}
}
