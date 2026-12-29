package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/state"
)

type fakeLifecycle struct {
	mu             sync.Mutex
	running        map[string]bool
	launches       []StageExecution
	continuations  []StageExecution
	stops          []string
	startErr       error
	roomStops      []string
	roomStopErrors int
}

func (f *fakeLifecycle) AcquirePipelineStart(context.Context, string) (func(), error) {
	if f.startErr != nil {
		return nil, f.startErr
	}
	return func() {}, nil
}
func (f *fakeLifecycle) ValidateStage(context.Context, StageExecution) error { return nil }
func (f *fakeLifecycle) StopRoom(_ context.Context, roomID string) error {
	f.roomStops = append(f.roomStops, roomID)
	if f.roomStopErrors > 0 {
		f.roomStopErrors--
		return errors.New("injected room close failure")
	}
	return nil
}
func (f *fakeLifecycle) RoomLaunchConfig(_ context.Context, execution StageExecution) (string, error) {
	raw, err := json.Marshal(map[string]any{"role": execution.Role, "project": execution.Project, "backend": execution.Backend, "model": execution.Model, "name": execution.AgentName, "interface": "chat"})
	return string(raw), err
}
func (f *fakeLifecycle) PlanWorkspace(_ context.Context, workspaceID, project string, selection WorkspaceSelection) (state.PipelineWorkspace, error) {
	return state.PipelineWorkspace{Project: project, Mode: selection.Mode, CheckoutPath: "/work/" + project, State: state.PipelineWorkspaceReady}, nil
}
func (f *fakeLifecycle) StopStage(_ context.Context, agentID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.running, agentID)
	f.stops = append(f.stops, agentID)
	return nil
}

type fakePublisher struct {
	updates         []PipelineUpdate
	notifications   []string
	proposalUpdates int
	taskUpdates     []state.Task
}

func (p *fakePublisher) PublishTaskUpdate(task state.Task) {
	p.taskUpdates = append(p.taskUpdates, task)
}

func (p *fakePublisher) PublishPipelineUpdate(update PipelineUpdate) {
	p.updates = append(p.updates, update)
}
func (p *fakePublisher) PublishPipelineNotification(_ PipelineUpdate, kind string) {
	p.notifications = append(p.notifications, kind)
}

func (p *fakePublisher) PublishPipelineProposalUpdate() { p.proposalUpdates++ }

func pipelineManagerFixture(t *testing.T) (*Manager, *fakeLifecycle, *fakePublisher) {
	t.Helper()
	home := t.TempDir()
	configStore := config.NewWithHome(home)
	if err := configStore.EnsureLayout(); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"implementer", "reviewer", "orchestrator"} {
		if err := configStore.WriteRole(role, config.Role{Title: role}); err != nil {
			t.Fatal(err)
		}
	}
	template := Template{
		Version: 2, Title: "Quality", OrchestratorRole: "orchestrator",
		Inputs: []ValueDecl{{Name: "spec", Description: "Specification", Required: true}},
		Stages: []Stage{
			{ID: "work", Title: "Work", Objective: "Implement.", Instruction: "Implement.",
				Inputs:  []StageInput{{Name: "specification", Value: "spec", Required: true}},
				Outputs: []StageOutput{{Name: "implementation", Value: "implementation", Description: "What changed"}},
			},
			{ID: "review", Title: "Review", Objective: "Review.", Instruction: "Review.",
				Inputs: []StageInput{{Name: "implementation", Value: "implementation", Required: true}}, Outputs: []StageOutput{}},
		},
	}
	templates := NewTemplateStore(configStore)
	if record, err := templates.Create("quality", template); err != nil || !record.Valid {
		t.Fatalf("create template = %+v err=%v", record, err)
	}
	store, err := state.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	lifecycle := &fakeLifecycle{running: map[string]bool{}}
	publisher := &fakePublisher{}
	return NewManager(store, templates, lifecycle, publisher), lifecycle, publisher
}

func TestStopQueuedPipelineDoesNotNotifyCompletion(t *testing.T) {
	manager, _, publisher := pipelineManagerFixture(t)
	detail, _, err := manager.Start(context.Background(), StartRequest{
		RequestID: "stop-queued", TemplateID: "quality", DisplayName: "Ship", Project: "app", Goal: "Implement the spec",
		Inputs:       map[string]string{"spec": "Requirements"},
		Orchestrator: RuntimeAssignment{Backend: "codex", Model: "gpt", Effort: "high"},
	})
	if err != nil {
		t.Fatal(err)
	}
	stopped, err := manager.Stop(context.Background(), detail.Run.RunID, detail.Run.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if stopped.Run.State != "stopped" || stopped.Run.FinalOutcome != state.OutcomeCancelled {
		t.Fatalf("stop returned %s / %s", stopped.Run.State, stopped.Run.FinalOutcome)
	}
	if len(publisher.notifications) != 0 {
		t.Fatalf("stopping an unstarted run notified %v", publisher.notifications)
	}
}

// startStagePipeline starts a v2 run and puts its standing stage task into the
// running state the shared dispatcher would leave behind, so control-plane tests
// exercise the task-backed cursor rather than the removed v1 executor.
func startStagePipeline(t *testing.T, manager *Manager, requestID, agentID, generation string) (RunDetail, state.PipelineStageTask) {
	t.Helper()
	detail, replay, err := manager.Start(context.Background(), StartRequest{
		RequestID: requestID, TemplateID: "quality", DisplayName: "Ship", Project: "app", Goal: "Implement the spec",
		Inputs:       map[string]string{"spec": "Requirements"},
		Orchestrator: RuntimeAssignment{Backend: "codex", Model: "gpt", Effort: "high"},
	})
	if err != nil || replay {
		t.Fatalf("Start = %+v replay=%v err=%v", detail, replay, err)
	}
	stages, err := manager.store.ListPipelineStageTasks(detail.Run.RunID)
	if err != nil || len(stages) != 1 {
		t.Fatalf("stage tasks = %#v, err=%v", stages, err)
	}
	if _, err := manager.store.DB().Exec(`UPDATE tasks SET state = ?, assigned_agent_id = ?, assigned_generation = ? WHERE task_id = ?`,
		state.TaskRunning, agentID, generation, stages[0].TaskID); err != nil {
		t.Fatal(err)
	}
	if err := manager.store.BindPipelineStageTaskStandingAgent(stages[0].TaskID, agentID); err != nil {
		t.Fatal(err)
	}
	detail, err = manager.Detail(detail.Run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	stages, _ = manager.store.ListPipelineStageTasks(detail.Run.RunID)
	return detail, stages[0]
}

func TestStartCreatesOneStandingStageTaskWithoutDirectLaunch(t *testing.T) {
	manager, _, _ := pipelineManagerFixture(t)
	detail, replay, err := manager.Start(context.Background(), StartRequest{
		RequestID: "v2-start", TemplateID: "quality", Project: "proj", Goal: "ship",
		Inputs:      map[string]string{"spec": "implement it"},
		Assignments: map[string]RuntimeAssignment{"standing": {Backend: "claude", Model: "sonnet"}},
	})
	if err != nil || replay {
		t.Fatalf("Start = %#v, replay=%v, err=%v", detail, replay, err)
	}
	var taskID string
	if err := manager.store.DB().QueryRow(`SELECT task_id FROM pipeline_stage_tasks WHERE run_id = ?`, detail.Run.RunID).Scan(&taskID); err != nil {
		t.Fatal(err)
	}
	task, err := manager.store.ReadTask(taskID)
	if err != nil || task.Role != "orchestrator" || task.State != state.TaskReady {
		t.Fatalf("stage task = %#v, %v", task, err)
	}
}

func TestDedicatedCoordinatorWaitsForStandingOwnerConfirmation(t *testing.T) {
	manager, _, _ := pipelineManagerFixture(t)
	record, err := manager.templates.Read("quality")
	if err != nil {
		t.Fatal(err)
	}
	record.Template.Stages[0].Coordination = "dedicated"
	record.Template.Stages[0].DedicatedRole = "implementer"
	if updated, err := manager.templates.Update("quality", record.Template); err != nil || !updated.Valid {
		t.Fatalf("update template = %#v, err=%v", updated, err)
	}
	detail, _, err := manager.Start(context.Background(), StartRequest{
		RequestID: "v2-coordinator", TemplateID: "quality", Project: "proj", Goal: "ship",
		Inputs:               map[string]string{"spec": "implement it"},
		Orchestrator:         RuntimeAssignment{Backend: "claude", Model: "sonnet"},
		DedicatedAssignments: map[string]RuntimeAssignment{"work": {Backend: "codex", Model: "gpt"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	stages, err := manager.store.ListPipelineStageTasks(detail.Run.RunID)
	if err != nil || len(stages) != 1 || stages[0].CoordinatorTaskID == "" {
		t.Fatalf("stage tasks = %#v, err=%v", stages, err)
	}
	coordinator, err := manager.store.ReadTask(stages[0].CoordinatorTaskID)
	if err != nil || coordinator.State != state.TaskArmed || coordinator.Role != "implementer" {
		t.Fatalf("coordinator before bind = %#v, err=%v", coordinator, err)
	}
	if err := manager.store.BindPipelineStageTaskStandingAgent(stages[0].TaskID, "standing-agent"); err != nil {
		t.Fatal(err)
	}
	coordinator, err = manager.store.ReadTask(stages[0].CoordinatorTaskID)
	if err != nil || coordinator.State != state.TaskReady {
		t.Fatalf("coordinator after bind = %#v, err=%v", coordinator, err)
	}
	// FS-14.R37 — the confirmed start is the run's queued → running boundary;
	// a run page must not keep reporting QUEUED beside a running attempt.
	run, err := manager.store.ReadPipelineRun(detail.Run.RunID)
	if err != nil || run.State != "running" || run.PendingAction != "" || run.Revision <= detail.Run.Revision {
		t.Fatalf("run after confirmed start = %s/%q rev %d, err=%v", run.State, run.PendingAction, run.Revision, err)
	}
}

func TestContinueFailureCreatesAnotherDurableStageTaskForStandingOwner(t *testing.T) {
	manager, _, _ := pipelineManagerFixture(t)
	detail, _, err := manager.Start(context.Background(), StartRequest{
		RequestID: "v2-continue", TemplateID: "quality", Project: "proj", Goal: "ship",
		Inputs: map[string]string{"spec": "implement it"},
		Assignments: map[string]RuntimeAssignment{
			"standing": {Backend: "claude", Model: "sonnet"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	stages, err := manager.store.ListPipelineStageTasks(detail.Run.RunID)
	if err != nil || len(stages) != 1 {
		t.Fatalf("stage tasks = %#v, err=%v", stages, err)
	}
	if err := manager.store.WriteAgent(state.Agent{AgentID: "agent-standing", Interface: "chat"}); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.store.DB().Exec(`UPDATE pipeline_stage_tasks SET state = 'closing', standing_agent_id = 'agent-standing' WHERE task_id = ?`, stages[0].TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.store.DB().Exec(`UPDATE tasks SET state = ?, outcome = ? WHERE task_id = ?`, state.TaskFinished, state.OutcomeFailure, stages[0].TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.store.DB().Exec(`UPDATE pipeline_runs SET state = 'paused', pending_action = '', attention_reason = 'failure' WHERE run_id = ?`, detail.Run.RunID); err != nil {
		t.Fatal(err)
	}
	detail, err = manager.Detail(detail.Run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	continued, err := manager.Continue(context.Background(), detail.Run.RunID, detail.Run.Revision, "Correct the failed check")
	if err != nil {
		t.Fatal(err)
	}
	stages, err = manager.store.ListPipelineStageTasks(detail.Run.RunID)
	if err != nil || len(stages) != 2 {
		t.Fatalf("stage tasks = %#v, err=%v", stages, err)
	}
	retry, err := manager.store.ReadTask(stages[1].TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if continued.Run.State != "queued" || continued.Run.PendingAction != "dispatch_stage_task" || stages[1].AttemptNumber != 2 || retry.TargetKind != state.TargetAgent || retry.TargetAgentID != "agent-standing" {
		t.Fatalf("continued=%#v stage=%#v task=%#v", continued.Run, stages[1], retry)
	}
	input, err := manager.store.QueuedAssignmentInput("agent-standing")
	if err != nil || len(input) != 1 || input[0].AssignmentTaskID != retry.TaskID || input[0].MessageJSON != `{"text":"Correct the failed check"}` {
		t.Fatalf("resume input = %+v, %v", input, err)
	}
}

func TestReplaceInterruptedStandingOwnerFencesOldTask(t *testing.T) {
	manager, _, _ := pipelineManagerFixture(t)
	detail, _, err := manager.Start(context.Background(), StartRequest{RequestID: "v2-replace", TemplateID: "quality", Project: "proj", Goal: "ship", Inputs: map[string]string{"spec": "implement it"}, Orchestrator: RuntimeAssignment{Backend: "claude", Model: "sonnet"}})
	if err != nil {
		t.Fatal(err)
	}
	stages, _ := manager.store.ListPipelineStageTasks(detail.Run.RunID)
	if _, err := manager.store.DB().Exec(`UPDATE tasks SET state = ?, assigned_agent_id = 'old-owner' WHERE task_id = ?`, state.TaskInterrupted, stages[0].TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.store.DB().Exec(`UPDATE pipeline_stage_tasks SET standing_agent_id = 'old-owner' WHERE task_id = ?`, stages[0].TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.store.DB().Exec(`UPDATE pipeline_runs SET state = 'paused', pending_action = '', attention_reason = 'interrupted' WHERE run_id = ?`, detail.Run.RunID); err != nil {
		t.Fatal(err)
	}
	detail, _ = manager.Detail(detail.Run.RunID)
	replaced, err := manager.Replace(context.Background(), detail.Run.RunID, detail.Run.Revision, RuntimeAssignment{Backend: "codex", Model: "gpt"})
	if err != nil {
		t.Fatal(err)
	}
	stages, _ = manager.store.ListPipelineStageTasks(detail.Run.RunID)
	oldTask, _ := manager.store.ReadTask(stages[0].TaskID)
	newTask, _ := manager.store.ReadTask(stages[1].TaskID)
	if replaced.Run.State != "queued" || stages[0].State != "replaced" || stages[1].AttemptNumber != 2 || oldTask.Outcome != state.OutcomeCancelled || newTask.State != state.TaskReady || newTask.TargetKind != state.TargetLaunch || newTask.Model != "gpt" {
		t.Fatalf("run=%#v stages=%#v old=%#v new=%#v", replaced.Run, stages, oldTask, newTask)
	}
	// FS-14.R93: the replacement owner launches into the run's frozen group.
	if w, err := manager.store.ReadPipelineWorkspaceForRun(detail.Run.RunID); err != nil || w.RunName == "" || newTask.Group != w.RunName || oldTask.Group != w.RunName {
		t.Fatalf("groups old=%q new=%q workspace=%+v err=%v", oldTask.Group, newTask.Group, w, err)
	}
	if _, err := manager.store.AcceptPipelineStageTaskResult(oldTask.TaskID, "old-owner", "", oldTask.ExecutionHandle, replaced.Run.Revision, state.TaskResult{Outcome: state.OutcomeSuccess, Summary: "stale"}); !errors.Is(err, state.ErrPipelineStageConflict) {
		t.Fatalf("stale result error = %v", err)
	}
}

// FS-14.A30: permission attention is derived, edge-triggered, and clears
// without mutating the durable run revision or transition state.
func TestPermissionAttentionIsDerivedAndIdempotent(t *testing.T) {
	manager, _, publisher := pipelineManagerFixture(t)
	detail, _ := startStagePipeline(t, manager, "permission-attention", "a_owner", "gen-1")
	agentID, generation := "a_owner", "gen-1"
	if err := manager.OnPermissionEvent(agentID, generation, "tc_1", true); err != nil {
		t.Fatal(err)
	}
	if err := manager.OnPermissionEvent(agentID, generation, "tc_1", true); err != nil {
		t.Fatal(err)
	}
	derived, err := manager.Detail(detail.Run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if derived.Run.AttentionReason != "awaiting permission approval" || derived.Run.Revision != detail.Run.Revision {
		t.Fatalf("derived run = %+v", derived.Run)
	}
	if len(publisher.notifications) != 1 || publisher.notifications[0] != "needs_attention" {
		t.Fatalf("notifications = %v", publisher.notifications)
	}
	if err := manager.OnPermissionEvent(agentID, generation, "tc_2", true); err != nil {
		t.Fatal(err)
	}
	if err := manager.OnPermissionEvent(agentID, generation, "tc_1", false); err != nil {
		t.Fatal(err)
	}
	stillWaiting, err := manager.Detail(detail.Run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if stillWaiting.Run.AttentionReason != "awaiting permission approval" {
		t.Fatalf("first resolution cleared concurrent permission: %+v", stillWaiting.Run)
	}
	if err := manager.OnPermissionEvent(agentID, generation, "tc_2", false); err != nil {
		t.Fatal(err)
	}
	cleared, err := manager.Detail(detail.Run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if cleared.Run.AttentionReason != "" || cleared.Run.PendingAction != "" {
		t.Fatalf("cleared run = %+v", cleared.Run)
	}
}

// FS-03.R128: a held question is run attention worded as a question; a
// permission held beside it takes precedence, and only the first held gate
// notifies.
func TestQuestionAttentionYieldsToPermission(t *testing.T) {
	manager, _, publisher := pipelineManagerFixture(t)
	detail, _ := startStagePipeline(t, manager, "question-attention", "a_owner", "gen-1")
	reason := func() string {
		t.Helper()
		d, err := manager.Detail(detail.Run.RunID)
		if err != nil {
			t.Fatal(err)
		}
		return d.Run.AttentionReason
	}
	// A question id equal to a tool call id is a separate entry.
	if err := manager.OnQuestionEvent("a_owner", "gen-1", "same", true); err != nil {
		t.Fatal(err)
	}
	if got := reason(); got != "has a question" {
		t.Fatalf("question reason = %q", got)
	}
	if err := manager.OnPermissionEvent("a_owner", "gen-1", "same", true); err != nil {
		t.Fatal(err)
	}
	if got := reason(); got != "awaiting permission approval" {
		t.Fatalf("permission did not take precedence: %q", got)
	}
	if err := manager.OnPermissionEvent("a_owner", "gen-1", "same", false); err != nil {
		t.Fatal(err)
	}
	if got := reason(); got != "has a question" {
		t.Fatalf("resolving the permission cleared the question: %q", got)
	}
	if len(publisher.notifications) != 1 {
		t.Fatalf("notifications = %v, want one for the first held gate", publisher.notifications)
	}
	manager.ClearPermissionAttention("a_owner", "gen-1")
	if got := reason(); got != "" {
		t.Fatalf("exit left question attention: %q", got)
	}
}

// TS-09.R40/R42/R43, INV §5/§15 — waiting only for the standing owner's own
// release advanced the run with the finished stage's descendants still alive,
// and a release that settled in the cleanup timer re-drove nothing, parking
// `finishing` forever. One convergence contract cancels the stage's unfinished
// members, retains the cursor until every effect settles, and only then writes
// the next stage.
func TestStageCleanupCancelsDescendantsBeforeAdvancing(t *testing.T) {
	manager, _, _ := pipelineManagerFixture(t)
	detail, stage := startStagePipeline(t, manager, "stage-cleanup", "a_owner", "gen-1")
	if _, err := manager.store.DB().Exec(`UPDATE tasks SET execution_handle = 'ta_1' WHERE task_id = ?`, stage.TaskID); err != nil {
		t.Fatal(err)
	}
	// Two descendants the owner created for this stage attempt: one running, one
	// still only ready.
	addChild := func(id, taskState string) {
		t.Helper()
		if _, err := manager.store.DB().Exec(`
INSERT INTO tasks(task_id, project, display_name, instruction, target_kind, state, created_by_kind, created_by_agent_id, created_by_generation, created_at, updated_at)
VALUES (?, 'app', ?, 'work', 'launch', ?, 'agent', 'a_owner', 'gen-1', ?, ?)`,
			id, id, taskState, detail.Run.CreatedAt.Format(time.RFC3339Nano), detail.Run.CreatedAt.Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
		if _, err := manager.store.DB().Exec(`
INSERT INTO task_lineage(task_id, parent_task_id, pipeline_run_id, pipeline_stage_id, creation_attempt_id, created_at)
VALUES (?, ?, ?, ?, '1', ?)`, id, stage.TaskID, detail.Run.RunID, stage.StageID,
			detail.Run.CreatedAt.Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
	}
	addChild("tk_running_child", state.TaskRunning)
	addChild("tk_ready_child", state.TaskReady)

	if _, err := manager.store.AcceptPipelineStageTaskResult(stage.TaskID, "a_owner", "gen-1", "ta_1", detail.Run.Revision,
		state.TaskResult{Outcome: state.OutcomeSuccess, Summary: "stage done", Outputs: map[string]string{"implementation": "done"}}); err != nil {
		t.Fatal(err)
	}

	// The owner's release has not settled yet: nothing advances, but both
	// descendants are cancelled now rather than left running beside a new stage.
	if err := manager.Reconcile(context.Background(), detail.Run.RunID); err != nil {
		t.Fatal(err)
	}
	stages, err := manager.store.ListPipelineStageTasks(detail.Run.RunID)
	if err != nil || len(stages) != 1 {
		t.Fatalf("stage tasks = %#v, %v; want the run held at the finishing stage", stages, err)
	}
	for _, id := range []string{"tk_running_child", "tk_ready_child"} {
		child, err := manager.store.ReadTask(id)
		if err != nil || child.State != state.TaskFinished || child.Outcome != state.OutcomeCancelled {
			t.Fatalf("%s = %#v, %v; want a host-cancelled result", id, child, err)
		}
	}
	held, err := manager.store.ReadPipelineRun(detail.Run.RunID)
	if err != nil || held.State != "finishing" || held.PendingAction != "release_stage_task" {
		t.Fatalf("held run = %#v, %v", held, err)
	}
	// Retained cleanup on a finishing run still has an operator repair route.
	if !CleanupRepairable(held.State, held.PendingAction) {
		t.Fatal("a finishing run with retained cleanup has no repair control")
	}

	// The dispatcher's cleanup pass finally completes the release; the same
	// reconcile now converges and writes the next stage.
	if err := manager.store.CompleteTaskRelease(stage.TaskID); err != nil {
		t.Fatal(err)
	}
	if err := manager.Reconcile(context.Background(), detail.Run.RunID); err != nil {
		t.Fatal(err)
	}
	stages, err = manager.store.ListPipelineStageTasks(detail.Run.RunID)
	if err != nil || len(stages) != 2 || stages[1].StageID != "review" {
		t.Fatalf("stage tasks after convergence = %#v, %v", stages, err)
	}
}

// INV §16 — the per-run control mutex was appended and never removed, so a
// long-lived server retained one for every run it had ever started or read a
// control for, including deleted ones. The lock still excludes concurrent
// control transitions on the same run, and the map is reclaimed once the last
// holder and waiter release.
func TestRunLockExcludesAndReclaims(t *testing.T) {
	manager, _, _ := pipelineManagerFixture(t)

	held := manager.lockRun("pr_lock")
	entered := make(chan struct{})
	released := make(chan struct{})
	go func() {
		unlock := manager.lockRun("pr_lock")
		close(entered)
		unlock()
		close(released)
	}()
	select {
	case <-entered:
		t.Fatal("a second holder entered the same run's critical section")
	case <-time.After(50 * time.Millisecond):
	}
	manager.locksMu.Lock()
	waiting := len(manager.locks)
	manager.locksMu.Unlock()
	if waiting != 1 {
		t.Fatalf("retained locks while held = %d, want the one in use", waiting)
	}
	held()
	<-released

	manager.locksMu.Lock()
	remaining := len(manager.locks)
	manager.locksMu.Unlock()
	if remaining != 0 {
		t.Fatalf("retained locks after release = %d, want the map reclaimed", remaining)
	}
}

// TS-09.R42/R43, INV §15 — a Stop has already committed its closure fence, so a
// failed startup reconciliation must not pause the run: pausing dropped the
// fence and re-enabled Retry on a run a person asked to stop. The stop and its
// pending cleanup stand until cleanup can finish.
func TestFailedStartupRecoveryRetainsTheStopFence(t *testing.T) {
	manager, _, _ := pipelineManagerFixture(t)
	detail, _ := startStagePipeline(t, manager, "startup-stop-fence", "a_owner", "gen-1")
	if _, err := manager.store.DB().Exec(`UPDATE pipeline_runs SET state = 'stopping', pending_action = 'cleanup_run' WHERE run_id = ?`, detail.Run.RunID); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.store.DB().Exec(`CREATE TRIGGER stop_reconcile_fail BEFORE UPDATE ON tasks WHEN NEW.state = 'finished' BEGIN SELECT RAISE(ABORT, 'injected stop cleanup failure'); END;`); err != nil {
		t.Fatal(err)
	}
	if err := manager.Startup(context.Background()); err != nil {
		t.Fatal(err)
	}
	run, err := manager.store.ReadPipelineRun(detail.Run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if run.State != "stopping" || run.PendingAction != "cleanup_run" || run.ControllerFailures != 1 {
		t.Fatalf("recovered run = %#v, want the stop and its cleanup retained", run)
	}
	if _, err := manager.Retry(context.Background(), run.RunID, run.Revision); err == nil {
		t.Fatal("Retry became available on a stopping run")
	}
}

// TS-09.R42/R43, INV §7/§15 — a controller write can fail after the standing
// task result and release are committed. Recovery keeps the cursor, retries it
// through the dispatcher-owned action, and never accepts the stage again.
func TestStartupRetainsAcceptedStageCursorAfterControllerFailure(t *testing.T) {
	manager, _, _ := pipelineManagerFixture(t)
	detail, stage := startStagePipeline(t, manager, "startup-controller-retry", "a_owner", "gen-1")
	if _, err := manager.store.DB().Exec(`UPDATE tasks SET execution_handle = 'turn_1' WHERE task_id = ?`, stage.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.store.AcceptPipelineStageTaskResult(stage.TaskID, "a_owner", "gen-1", "turn_1", detail.Run.Revision, state.TaskResult{Outcome: state.OutcomeSuccess, Summary: "done", Outputs: map[string]string{"implementation": "done"}}); err != nil {
		t.Fatal(err)
	}
	if err := manager.store.CompleteTaskRelease(stage.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.store.DB().Exec(`UPDATE pipeline_runs SET template_snapshot_json = '{' WHERE run_id = ?`, detail.Run.RunID); err != nil {
		t.Fatal(err)
	}
	if err := manager.Startup(context.Background()); err != nil {
		t.Fatal(err)
	}
	held, err := manager.store.ReadPipelineRun(detail.Run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if held.State != "finishing" || held.PendingAction != "release_stage_task" {
		t.Fatalf("startup lost accepted cursor: %+v", held)
	}
	if _, err := manager.store.DB().Exec(`UPDATE pipeline_runs SET template_snapshot_json = ?, controller_retry_at = ? WHERE run_id = ?`, `{"version":2,"title":"Quality","orchestrator_role":"orchestrator","inputs":[{"name":"spec","description":"Specification","required":true}],"stages":[{"id":"work","title":"Work","objective":"Implement.","instruction":"Implement.","inputs":[{"name":"specification","value":"spec","required":true}],"outputs":[{"name":"implementation","value":"implementation","description":"What changed"}]},{"id":"review","title":"Review","objective":"Review.","instruction":"Review.","inputs":[{"name":"implementation","value":"implementation","required":true}],"outputs":[]}]}`, time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano), detail.Run.RunID); err != nil {
		t.Fatal(err)
	}
	manager.ReconcilePending(context.Background())
	stages, err := manager.store.ListPipelineStageTasks(detail.Run.RunID)
	if err != nil || len(stages) != 2 {
		t.Fatalf("recovery stages = %#v, %v", stages, err)
	}
	recovered, err := manager.store.ReadPipelineRun(detail.Run.RunID)
	if err != nil || recovered.ControllerFailures != 0 || recovered.ControllerRetryAt != nil || recovered.ControllerLastError != "" {
		t.Fatalf("successful cursor transition retained retry metadata: %+v, %v", recovered, err)
	}
}

func TestStartupRetainsReplacementActivationThroughFailure(t *testing.T) {
	m, _, _ := pipelineManagerFixture(t)
	detail, old := startStagePipeline(t, m, "startup-replacement", "a_owner", "gen-1")
	if _, err := m.store.DB().Exec(`UPDATE tasks SET state = ? WHERE task_id = ?`, state.TaskInterrupted, old.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.store.DB().Exec(`CREATE TRIGGER replacement_fail BEFORE UPDATE ON tasks WHEN OLD.state = 'armed' AND NEW.state = 'ready' BEGIN SELECT RAISE(ABORT, 'injected activation failure'); END;`); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RecoverStageTask(old.TaskID, "owner_unavailable", true); err == nil {
		t.Fatal("replacement activation succeeded through injected failure")
	}
	for i := 0; i < state.MaxPipelineControllerFailures; i++ {
		if err := m.Startup(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	run := readRun(t, m, detail.Run.RunID)
	if run.State != "paused" || run.PendingAction != "activate_replacement" || run.AttentionReason != state.PauseControllerRecoveryFailed {
		t.Fatalf("startup lost the replacement action: %+v", run)
	}
	armed, err := m.store.LatestPipelineStageTask(run.RunID)
	if err != nil || armed.TaskID == old.TaskID {
		t.Fatalf("replacement task = %+v, %v", armed, err)
	}
	if _, err := m.store.DB().Exec(`DROP TRIGGER replacement_fail`); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Continue(context.Background(), run.RunID, run.Revision, ""); err != nil {
		t.Fatal(err)
	}
	task, err := m.store.ReadTask(armed.TaskID)
	if err != nil || task.State != state.TaskReady {
		t.Fatalf("Resume did not activate the same task: %+v, %v", task, err)
	}
	if got := visits(t, m, run.RunID); len(got) != 2 {
		t.Fatalf("replacement visits = %v, want one replacement", got)
	}
}

// TS-09.R41–R43 / INV §15 — live controller faults after an accepted result
// retain the release cursor for both next-stage and approval writes. Removing
// the one-shot store fault lets the dispatcher finish the recorded action.
func TestLiveControllerFaultRetainsAcceptedStageProgression(t *testing.T) {
	for _, tc := range []struct {
		name     string
		prepare  func(t *testing.T, manager *Manager, runID string)
		trigger  string
		stopRace bool
		startup  bool
	}{
		{
			name: "next stage", trigger: `CREATE TRIGGER asrf_fail BEFORE INSERT ON pipeline_stage_tasks WHEN NEW.stage_index = 1 BEGIN SELECT RAISE(ABORT, 'injected next stage'); END;`,
		},
		{
			name: "next stage Stop fence", trigger: `CREATE TRIGGER asrf_fail BEFORE INSERT ON pipeline_stage_tasks WHEN NEW.stage_index = 1 BEGIN SELECT RAISE(ABORT, 'injected next stage'); END;`, stopRace: true,
		},
		{
			name: "approval", trigger: `CREATE TRIGGER asrf_fail BEFORE UPDATE ON pipeline_runs WHEN NEW.pending_action = 'await_approval' BEGIN SELECT RAISE(ABORT, 'injected approval'); END;`, startup: true,
			prepare: func(t *testing.T, manager *Manager, runID string) {
				run, err := manager.store.ReadPipelineRun(runID)
				if err != nil {
					t.Fatal(err)
				}
				var template Template
				if err := json.Unmarshal(run.TemplateSnapshot, &template); err != nil {
					t.Fatal(err)
				}
				template.Stages[0].ApprovalAfterSuccess = true
				raw, err := json.Marshal(template)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := manager.store.DB().Exec(`UPDATE pipeline_runs SET template_snapshot_json = ? WHERE run_id = ?`, raw, runID); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "final", trigger: `CREATE TRIGGER asrf_fail BEFORE UPDATE ON pipeline_runs WHEN NEW.state = 'completed' BEGIN SELECT RAISE(ABORT, 'injected final'); END;`, startup: true,
			prepare: func(t *testing.T, manager *Manager, runID string) {
				run, err := manager.store.ReadPipelineRun(runID)
				if err != nil {
					t.Fatal(err)
				}
				var template Template
				if err := json.Unmarshal(run.TemplateSnapshot, &template); err != nil {
					t.Fatal(err)
				}
				template.Stages = template.Stages[:1]
				raw, err := json.Marshal(template)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := manager.store.DB().Exec(`UPDATE pipeline_runs SET template_snapshot_json = ? WHERE run_id = ?`, raw, runID); err != nil {
					t.Fatal(err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, _, _ := pipelineManagerFixture(t)
			detail, stage := startStagePipeline(t, manager, "live-controller-"+tc.name, "a_owner", "gen-1")
			if tc.prepare != nil {
				tc.prepare(t, manager, detail.Run.RunID)
			}
			if _, err := manager.store.DB().Exec(`UPDATE tasks SET execution_handle = 'turn_1' WHERE task_id = ?`, stage.TaskID); err != nil {
				t.Fatal(err)
			}
			result := state.TaskResult{Outcome: state.OutcomeSuccess, Summary: "done", Outputs: map[string]string{"implementation": "done"}}
			if tc.name == "final" {
				// The plan's end needs the owner's explicit completion (TS-09.R66).
				result.Decision = &state.PipelineDecision{Action: state.DecisionComplete, Reason: "goal met"}
			}
			if _, err := manager.store.AcceptPipelineStageTaskResult(stage.TaskID, "a_owner", "gen-1", "turn_1", detail.Run.Revision, result); err != nil {
				t.Fatal(err)
			}
			if err := manager.store.CompleteTaskRelease(stage.TaskID); err != nil {
				t.Fatal(err)
			}
			if _, err := manager.store.DB().Exec(tc.trigger); err != nil {
				t.Fatal(err)
			}
			if tc.startup {
				if err := manager.Startup(context.Background()); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := manager.Reconcile(context.Background(), detail.Run.RunID); err == nil {
					t.Fatal("Reconcile succeeded through injected controller fault")
				}
				manager.RecordReconcileFailure(detail.Run.RunID, errors.New("injected controller fault"))
			}
			held, err := manager.store.ReadPipelineRun(detail.Run.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if held.State != "finishing" || held.PendingAction != "release_stage_task" || held.ControllerFailures != 1 {
				t.Fatalf("held run = %+v", held)
			}
			if tc.stopRace {
				stopped, err := manager.Stop(context.Background(), detail.Run.RunID, held.Revision)
				if err != nil {
					t.Fatal(err)
				}
				if stopped.Run.State != "stopping" && stopped.Run.State != "stopped" {
					t.Fatalf("Stop lost the closure fence: %+v", stopped.Run)
				}
				if _, err := manager.store.DB().Exec(`DROP TRIGGER asrf_fail; UPDATE pipeline_runs SET controller_retry_at = ? WHERE run_id = ?`, time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano), detail.Run.RunID); err != nil {
					t.Fatal(err)
				}
				manager.ReconcilePending(context.Background())
				stages, err := manager.store.ListPipelineStageTasks(detail.Run.RunID)
				if err != nil || len(stages) != 1 {
					t.Fatalf("Stop recovery replayed accepted work: %#v, %v", stages, err)
				}
				return
			}
			if _, err := manager.store.DB().Exec(`DROP TRIGGER asrf_fail; UPDATE pipeline_runs SET controller_retry_at = ? WHERE run_id = ?`, time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano), detail.Run.RunID); err != nil {
				t.Fatal(err)
			}
			manager.ReconcilePending(context.Background())
			recovered, err := manager.Detail(detail.Run.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "next stage" && recovered.Run.CurrentStageID != "review" {
				t.Fatalf("next stage recovery = %+v", recovered.Run)
			}
			if tc.name == "approval" && recovered.Run.PendingAction != "await_approval" {
				t.Fatalf("approval recovery = %+v", recovered.Run)
			}
			if tc.name == "final" && recovered.Run.State != "completed" {
				t.Fatalf("final recovery = %+v", recovered.Run)
			}
		})
	}
}

// FS-20.R24, INV §5/§15 — cleanup repair ran its member effects before the run
// revision was checked. The revision is now claimed first: of two simultaneous
// repairs at one revision exactly one runs the effects, the loser and any stale
// request see revision_conflict having run none.
func TestRepairCleanupClaimsTheRevisionBeforeEffects(t *testing.T) {
	manager, _, _ := pipelineManagerFixture(t)
	detail, _ := startStagePipeline(t, manager, "repair-claim", "a_owner", "gen-1")
	if _, err := manager.store.DB().Exec(`UPDATE pipeline_runs SET state = 'stopping', pending_action = 'cleanup_run' WHERE run_id = ?`, detail.Run.RunID); err != nil {
		t.Fatal(err)
	}
	run, err := manager.store.ReadPipelineRun(detail.Run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	effects := 0
	repair := func() error {
		mu.Lock()
		effects++
		mu.Unlock()
		return nil
	}
	isConflict := func(err error) bool {
		var controlled *ControlError
		return errors.As(err, &controlled) && controlled.Code == "revision_conflict"
	}

	if _, err := manager.RepairCleanup(context.Background(), run.RunID, run.Revision-1, repair); !isConflict(err) {
		t.Fatalf("stale repair err = %v, want revision_conflict", err)
	}
	if effects != 0 {
		t.Fatalf("stale repair ran %d effects, want none", effects)
	}

	start := make(chan struct{})
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, errs[i] = manager.RepairCleanup(context.Background(), run.RunID, run.Revision, repair)
		}(i)
	}
	close(start)
	wg.Wait()
	accepted, conflicted := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			accepted++
		case isConflict(err):
			conflicted++
		default:
			t.Fatalf("repair err = %v", err)
		}
	}
	if accepted != 1 || conflicted != 1 || effects != 1 {
		t.Fatalf("accepted=%d conflicted=%d effects=%d, want one winner running the effects once", accepted, conflicted, effects)
	}
}

// FS-14.A1 / INV §2: run assignments use configured catalog ids rather than
// the role/project filename slug rule. The seeded Codex id contains dots.
func TestStartAcceptsSeededCodexModelID(t *testing.T) {
	manager, lifecycle, _ := pipelineManagerFixture(t)
	detail, replay, err := manager.Start(context.Background(), StartRequest{
		RequestID: "request-dotted-codex-model", TemplateID: "quality", DisplayName: "Ship", Project: "app", Goal: "Implement the spec",
		Inputs: map[string]string{"spec": "Requirements"},
		Assignments: map[string]RuntimeAssignment{
			"work": {Backend: "codex", Model: "gpt-5.6-sol"}, "review": {Backend: "claude", Model: "sonnet"},
		},
	})
	if err != nil || replay {
		t.Fatalf("Start = %+v replay=%v err=%v", detail, replay, err)
	}
	if len(lifecycle.launches) != 0 {
		t.Fatalf("v2 Start launched directly: %+v", lifecycle.launches)
	}
}

func TestStartRejectsProjectArchiveClaimBeforeDurableMutation(t *testing.T) {
	manager, lifecycle, _ := pipelineManagerFixture(t)
	lifecycle.startErr = &ProjectGateError{Code: "project_archiving", Message: "project archive is in progress"}

	_, _, err := manager.Start(context.Background(), StartRequest{
		RequestID: "request-project-archiving", TemplateID: "quality", DisplayName: "Ship", Project: "app", Goal: "Implement the spec",
		Inputs: map[string]string{"spec": "Requirements"},
		Assignments: map[string]RuntimeAssignment{
			"work": {Backend: "codex", Model: "gpt"}, "review": {Backend: "claude", Model: "sonnet"},
		},
	})
	var gateErr *ProjectGateError
	if !errors.As(err, &gateErr) || gateErr.Code != "project_archiving" {
		t.Fatalf("Start error = %#v", err)
	}
	runs, err := manager.store.ListPipelineRuns(10, 0)
	if err != nil || len(runs) != 0 {
		t.Fatalf("runs = %+v err=%v", runs, err)
	}
}

func TestRunProposalDerivesAStableRequestIDFromExactPayload(t *testing.T) {
	manager, _, _ := pipelineManagerFixture(t)
	proposal, err := manager.ProposeRun(context.Background(), StartRequest{
		TemplateID: "quality", DisplayName: "Ship", Project: "app", Goal: "Implement the spec",
		Inputs: map[string]string{"spec": "Requirements"},
		Assignments: map[string]RuntimeAssignment{
			"work": {Backend: "codex", Model: "gpt"}, "review": {Backend: "claude", Model: "sonnet"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	payload, ok := proposal.Payload.(StartRequest)
	if !ok || payload.RequestID != proposal.ProposalID || payload.RequestID == "proposal-validation" {
		t.Fatalf("proposal = %+v payload = %+v", proposal, payload)
	}
	repeated, err := manager.ProposeRun(context.Background(), StartRequest{
		TemplateID: "quality", DisplayName: "Ship", Project: "app", Goal: "Implement the spec",
		Inputs: map[string]string{"spec": "Requirements"},
		Assignments: map[string]RuntimeAssignment{
			"work": {Backend: "codex", Model: "gpt"}, "review": {Backend: "claude", Model: "sonnet"},
		},
	})
	if err != nil || repeated.ProposalID != proposal.ProposalID {
		t.Fatalf("repeated = %+v err = %v", repeated, err)
	}
}

func TestTemplateProposalEnforcesTheCentralPayloadBound(t *testing.T) {
	manager, _, _ := pipelineManagerFixture(t)
	template := Template{Version: 2, Title: "Oversized", OrchestratorRole: "orchestrator", Inputs: []ValueDecl{}, Stages: []Stage{}}
	for i := 0; i < MaxStages; i++ {
		stageID := fmt.Sprintf("stage-%d", i)
		template.Stages = append(template.Stages, Stage{
			ID: stageID, Title: stageID, Objective: strings.Repeat("x", 9000), Instruction: strings.Repeat("x", 9000),
			Inputs: []StageInput{}, Outputs: []StageOutput{},
		})
	}
	_, err := manager.ProposeTemplate("oversized", template)
	var controlled *ControlError
	if !errors.As(err, &controlled) || controlled.Code != "validation_failed" || !hasDiagnostic(controlled.Diagnostics, "too_large") {
		t.Fatalf("ProposeTemplate error = %#v", err)
	}
}

func TestStartRejectsMissingRequiredFirstStageValueBeforeSideEffects(t *testing.T) {
	manager, lifecycle, _ := pipelineManagerFixture(t)
	_, _, err := manager.Start(context.Background(), StartRequest{
		RequestID: "request-missing-first-input", TemplateID: "quality", DisplayName: "Ship", Project: "app", Goal: "Implement the spec",
		Inputs: map[string]string{"spec": ""},
		Assignments: map[string]RuntimeAssignment{
			"work": {Backend: "codex", Model: "gpt"}, "review": {Backend: "claude", Model: "sonnet"},
		},
	})
	var controlled *ControlError
	if !errors.As(err, &controlled) || controlled.Code != "validation_failed" || !hasDiagnostic(controlled.Diagnostics, "required_for_first_stage") {
		t.Fatalf("Start error = %#v", err)
	}
	if len(lifecycle.launches) != 0 {
		t.Fatalf("missing first-stage input launched %d agents", len(lifecycle.launches))
	}
}

func TestRunListAndStartupIsolateMalformedRunDetail(t *testing.T) {
	manager, _, _ := pipelineManagerFixture(t)
	detail, _ := startStagePipeline(t, manager, "request-corrupt-detail", "a_owner", "gen-1")
	if _, err := manager.store.DB().Exec(`UPDATE pipeline_runs SET template_snapshot_json = '{', pending_action = 'release_stage_task' WHERE run_id = ?`, detail.Run.RunID); err != nil {
		t.Fatal(err)
	}
	runs, err := manager.List(10, 0)
	// The list projection decodes only the frozen snapshot (TS-03.R30), so the
	// diagnostic it shows names that failure and never claims a run-detail read.
	if err != nil || len(runs) != 1 || len(runs[0].Diagnostics) != 1 || !hasDiagnostic(runs[0].Diagnostics, "frozen_stage_title_unavailable") {
		t.Fatalf("List = %+v err=%v", runs, err)
	}
	// Startup reconciliation cannot decode the snapshot either. Keep the
	// failed action for bounded retry without advancing the cursor.
	if err := manager.Startup(context.Background()); err != nil {
		t.Fatal(err)
	}
	run, err := manager.store.ReadPipelineRun(detail.Run.RunID)
	if err != nil || run.PendingAction != "release_stage_task" || run.ControllerFailures != 1 {
		t.Fatalf("recovered run = %+v err=%v", run, err)
	}
}

// Room slots are explicit at start: missing and undeclared slots refuse before
// side effects, and the frozen map round-trips to the public shape (TS-09.R51).
func TestStartValidatesThinkTankAssignments(t *testing.T) {
	manager, lifecycle, _ := pipelineManagerFixture(t)
	const firstKey, secondKey = "participant-c81d", "participant-a246"
	template := Template{
		Version: 2, Title: "Deliberate", OrchestratorRole: "orchestrator", Inputs: []ValueDecl{},
		Stages: []Stage{{
			ID: "debate", Title: "Debate", Objective: "Weigh it.", Coordination: CoordinationThinkTank,
			ThinkTank: &ThinkTankStage{JudgeRole: "reviewer", Participants: []ThinkTankParticipant{
				{ID: firstKey, Role: "implementer", Limit: 2}, {ID: secondKey, Role: "implementer", Limit: 2},
			}},
			Inputs: []StageInput{}, Outputs: []StageOutput{{Name: "synthesis", Value: "synthesis", Description: "Judge synthesis"}},
		}},
	}
	if record, err := manager.templates.Create("debate", template); err != nil || !record.Valid {
		t.Fatalf("create template = %+v err=%v", record, err)
	}
	slot := RuntimeAssignment{Backend: "claude", Model: "sonnet"}
	_, _, err := manager.Start(context.Background(), StartRequest{
		RequestID: "room-slots", TemplateID: "debate", Project: "app", Goal: "Decide",
		ThinkTankAssignments: map[string]ThinkTankAssignment{"debate": {
			Participants: map[string]RuntimeAssignment{firstKey: slot, "ghost": slot},
		}},
	})
	var controlled *ControlError
	if !errors.As(err, &controlled) {
		t.Fatalf("Start error = %#v", err)
	}
	fields := map[string]bool{}
	for _, d := range controlled.Diagnostics {
		fields[d.Field] = true
	}
	for _, want := range []string{"think_tank_assignments.debate.participants." + secondKey, "think_tank_assignments.debate.participants.ghost", "think_tank_assignments.debate.judge"} {
		if !fields[want] {
			t.Errorf("diagnostics %+v missing %s", controlled.Diagnostics, want)
		}
	}
	if fields["assignments.standing"] {
		t.Errorf("a room-only run must not require a standing owner: %+v", controlled.Diagnostics)
	}
	if len(lifecycle.launches) != 0 {
		t.Fatalf("refused start launched %d agents", len(lifecycle.launches))
	}
	// Complete slots start a room-backed stage: one running think_tank task bound
	// to one room with trusted origin, reserved fresh same-project identities,
	// a judge config and durable stage context, and no launch or standing owner.
	detail, _, err := manager.Start(context.Background(), StartRequest{
		RequestID: "room-start", TemplateID: "debate", Project: "app", Goal: "Decide the plan",
		ThinkTankAssignments: map[string]ThinkTankAssignment{"debate": {
			Participants: map[string]RuntimeAssignment{firstKey: slot, secondKey: {Backend: "codex", Model: "gpt"}}, Judge: slot,
		}},
	})
	if err != nil {
		t.Fatalf("Start = %v", err)
	}
	if detail.Run.State != "running" || detail.Run.PendingAction != "" || len(lifecycle.launches) != 0 {
		t.Fatalf("room run = %+v launches=%d", detail.Run, len(lifecycle.launches))
	}
	if got := detail.ThinkTankAssignments["debate"].Participants[secondKey]; got.Backend != "codex" {
		t.Fatalf("frozen room slot = %+v", got)
	}
	if _, ok := detail.Assignments[thinkTankJudgeKey("debate")]; ok {
		t.Fatalf("room slots leaked into ordinary assignments: %+v", detail.Assignments)
	}
	stages, err := manager.store.ListPipelineStageTasks(detail.Run.RunID)
	if err != nil || len(stages) != 1 || stages[0].ExecutionKind != state.StageExecutionThinkTank || stages[0].RoomID == "" || stages[0].StandingAgentID != "" {
		t.Fatalf("stage tasks = %+v err=%v", stages, err)
	}
	task, err := manager.store.ReadTask(stages[0].TaskID)
	if err != nil || task.TargetKind != state.TargetThinkTank || task.State != state.TaskRunning || task.Backend != "" {
		t.Fatalf("room task = %+v err=%v", task, err)
	}
	room, err := manager.store.ReadThinkTank(stages[0].RoomID)
	if err != nil {
		t.Fatal(err)
	}
	if room.Room.PipelineRunID != detail.Run.RunID || room.Room.PipelineTaskID != task.TaskID || room.Room.JudgeConfig == "" || room.Room.OriginProject != "app" {
		t.Fatalf("room origin = %+v", room.Room)
	}
	var stageContext state.ThinkTankStageContext
	if err := json.Unmarshal([]byte(room.Room.StageContext), &stageContext); err != nil || stageContext.Goal != "Decide the plan" || stageContext.Output.Name != "synthesis" {
		t.Fatalf("stage context = %+v err=%v", stageContext, err)
	}
	if len(room.Members) != 2 || room.Members[0].Project != "app" || room.Members[0].SetupConfig == "" || room.Members[0].AgentID == "" {
		t.Fatalf("members = %+v", room.Members)
	}
	for i, want := range []struct{ Name, Backend, Model string }{
		{"Debate · 1", "claude", "sonnet"},
		{"Debate · 2", "codex", "gpt"},
	} {
		member := room.Members[i]
		var launch struct{ Name, Backend, Model string }
		if err := json.Unmarshal([]byte(member.SetupConfig), &launch); err != nil {
			t.Fatalf("participant %d setup: %v", i+1, err)
		}
		if member.AgentName != want.Name || launch != want {
			t.Errorf("participant %d name = %q, launch = %+v, want %+v", i+1, member.AgentName, launch, want)
		}
	}

	frozen := map[string]RuntimeAssignment{thinkTankParticipantKey("debate", firstKey): slot, thinkTankParticipantKey("debate", secondKey): slot, thinkTankJudgeKey("debate"): slot}
	view := ThinkTankAssignmentsFrom(template, frozen)["debate"]
	if view.Judge != slot || len(view.Participants) != 2 || view.Participants[secondKey] != slot {
		t.Fatalf("round trip = %+v", view)
	}
}
