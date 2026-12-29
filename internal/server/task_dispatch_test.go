package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/configsource"
	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/pipeline"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/tasks"
)

// INV §5 / FS-16.R7 — cancellation serializes with only its own task's effect;
// an unrelated launch must retain the dispatcher's configured parallelism.
func TestTaskStartLocksArePerTask(t *testing.T) {
	srv := testServer(t, true)
	releaseFirst := srv.tasks.LockStart("tk_first")
	defer releaseFirst()

	enteredSecond := make(chan func(), 1)
	go func() { enteredSecond <- srv.tasks.LockStart("tk_second") }()
	select {
	case releaseSecond := <-enteredSecond:
		releaseSecond()
	case <-time.After(time.Second):
		t.Fatal("an unrelated task start waited behind the first task")
	}
}

// newLaunchTask creates a ready task that brings up its own agent.
func newLaunchTask(t *testing.T, srv *Server, name string) state.Task {
	t.Helper()
	id, err := srv.stateStore.NewTaskID()
	if err != nil {
		t.Fatalf("NewTaskID: %v", err)
	}
	task, err := srv.stateStore.CreateTaskWithAttachments(state.Task{
		TaskID: id, Project: "tmpproj", DisplayName: name,
		Instruction:   "please do " + name,
		TargetKind:    state.TargetLaunch,
		Role:          "impl",
		CreatedByKind: "person",
	}, nil, "")

	if err != nil {
		t.Fatalf("CreateTask %s: %v", name, err)
	}
	return task
}

// waitTaskState blocks until the task reaches want, which the dispatcher's start
// goroutine reaches asynchronously.
func waitTaskState(t *testing.T, srv *Server, taskID, want string) state.Task {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		task, err := srv.stateStore.ReadTask(taskID)
		if err != nil {
			t.Fatalf("ReadTask: %v", err)
		}
		if task.State == want {
			return task
		}
		if time.Now().After(deadline) {
			t.Fatalf("task %s = %s, want %s", taskID, task.State, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// dispatchUntilTaskState runs dispatch passes until the task reaches want.
func dispatchUntilTaskState(t *testing.T, srv *Server, taskID, want string) state.Task {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		task, err := srv.stateStore.ReadTask(taskID)
		if err != nil {
			t.Fatalf("ReadTask: %v", err)
		}
		if task.State == want {
			return task
		}
		if time.Now().After(deadline) {
			t.Fatalf("task %s = %s after repeated dispatch, want %s", taskID, task.State, want)
		}
		srv.dispatchReadyTasks(context.Background())
		time.Sleep(20 * time.Millisecond)
	}
}

func newDependentTask(t *testing.T, srv *Server, name, sourceKind, sourceID string) state.Task {
	t.Helper()
	id, err := srv.stateStore.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	task, err := srv.stateStore.CreateTaskWithAttachments(state.Task{
		TaskID: id, Project: "tmpproj", DisplayName: name, Instruction: name,
		TargetKind: state.TargetLaunch, Role: "impl", CreatedByKind: "person",
		Arms: []state.TaskArm{{Kind: state.ArmWorkResult, SourceKind: sourceKind, SourceID: sourceID,
			SatisfyingOutcomes: []string{state.OutcomeSuccess}}},
	}, nil, "")

	if err != nil {
		t.Fatal(err)
	}
	return task
}

func seedPipelineRun(t *testing.T, srv *Server, runID string) {
	t.Helper()
	now := time.Now().UTC()
	_, _, err := srv.stateStore.CreatePipelineRun(state.CreatePipelineRunParams{
		Run: state.PipelineRunRecord{RunID: runID, TemplateID: "quality",
			TemplateSnapshot: json.RawMessage(`{"version":1,"inputs":[],"stages":[]}`),
			DisplayName:      "Quality", Project: "tmpproj", Goal: "test",
			Inputs: json.RawMessage(`{}`), Assignments: json.RawMessage(`{}`),
			State: "queued", Revision: 1, CreatedAt: now, UpdatedAt: now},
		RequestID: "request_" + runID, RequestHash: "hash_" + runID,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func assertDependencyChainParked(t *testing.T, srv *Server, tasks ...state.Task) {
	t.Helper()
	for _, original := range tasks {
		task, err := srv.stateStore.ReadTask(original.TaskID)
		if err != nil || task.State != state.TaskDependencyFailed || task.AttentionReason == "" {
			t.Fatalf("task %s = %+v, %v; want surfaced dependency failure", original.TaskID, task, err)
		}
	}
}

// FS-16.A4 / TS-10.R3,R11 — a terminal pipeline result publishes and recursively
// propagates a failure through a three-level dependency chain.
func TestTerminalPipelineFailurePublishesAndPropagatesDependencyFailure(t *testing.T) {
	srv := testServer(t, true)
	seedPipelineRun(t, srv, "pr_failed")
	first := newDependentTask(t, srv, "first", state.SourcePipelineRun, "pr_failed")
	second := newDependentTask(t, srv, "second", state.SourceTask, first.TaskID)
	if err := state.RegisterWorkResultTx(srv.stateStore.DB(), state.WorkResult{SourceKind: state.SourcePipelineRun,
		SourceID: "pr_failed", Outcome: state.OutcomeFailure}, time.Now()); err != nil {
		t.Fatal(err)
	}
	events, unsubscribe := srv.eventBus.Subscribe()
	defer unsubscribe()
	srv.PublishPipelineUpdate(pipeline.PipelineUpdate{RunID: "pr_failed", State: "completed"})
	assertDependencyChainParked(t, srv, first, second)
	seen := map[string]bool{}
	for len(seen) < 2 {
		select {
		case event := <-events:
			if event.Type == "task_update" {
				if data, ok := event.Data.(map[string]any); ok {
					seen[data["task_id"].(string)] = true
				}
			}
		case <-time.After(time.Second):
			t.Fatalf("task_update events = %v", seen)
		}
	}
}

// FS-16.A7 / TS-10.R15 — restart re-evaluation uses the same publication and
// recursive propagation loop as the live result path.
func TestRestartReevaluationPublishesAndPropagatesDependencyFailure(t *testing.T) {
	srv := testServer(t, true)
	seedPipelineRun(t, srv, "pr_failed")
	first := newDependentTask(t, srv, "first", state.SourcePipelineRun, "pr_failed")
	second := newDependentTask(t, srv, "second", state.SourceTask, first.TaskID)
	if err := state.RegisterWorkResultTx(srv.stateStore.DB(), state.WorkResult{SourceKind: state.SourcePipelineRun,
		SourceID: "pr_failed", Outcome: state.OutcomeFailure}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := srv.tasks.RecoverTasks(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertDependencyChainParked(t, srv, first, second)
}

// FS-14.R14/R48: restart recovery must reconcile an interrupted standing task
// with its run, leaving an explicit Retry instead of a running run with no agent.
func TestRestartInterruptedStageRecoversAutomatically(t *testing.T) {
	srv := testServer(t, true)
	now := time.Now().UTC()
	runID, err := srv.stateStore.NewPipelineRunID()
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := srv.stateStore.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := json.Marshal(apiTemplate())
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = srv.stateStore.CreatePipelineRun(state.CreatePipelineRunParams{Run: state.PipelineRunRecord{
		RunID: runID, TemplateID: "one-stage", TemplateSnapshot: snapshot,
		DisplayName: "One stage", Project: "my-app", Goal: "ship", Inputs: json.RawMessage(`{}`),
		Assignments: json.RawMessage(`{}`), State: "running", Revision: 1,
		CurrentStageID: "work", CurrentAgentID: "a_owner", CreatedAt: now, UpdatedAt: now,
	}, RequestID: "restart-stage", RequestHash: "hash", InitialStageTask: &state.CreatePipelineStageTaskParams{
		RunID: runID, ExpectedRevision: 1, StageIndex: 0, AttemptNumber: 1, StageID: "work",
		Task: state.Task{TaskID: taskID, Project: "my-app", DisplayName: "Work", Instruction: "Do the work",
			TargetKind: state.TargetLaunch, Role: "implementer", CreatedByKind: "pipeline"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state = ?, assigned_agent_id = ?, assigned_generation = ? WHERE task_id = ?`,
		state.TaskRunning, "a_owner", "gen-before-restart", taskID); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.BindPipelineStageTaskStandingAgent(taskID, "a_owner"); err != nil {
		t.Fatal(err)
	}

	// FS-14.R101 / TS-09.R70: a restart-interrupted owner is resumed through
	// ordinary admission automatically, spending one recovery round, rather
	// than waiting for a person's Retry.
	if err := srv.tasks.RecoverTasks(context.Background()); err != nil {
		t.Fatal(err)
	}
	task, err := srv.stateStore.ReadTask(taskID)
	if err != nil || task.State != state.TaskReady || task.AssignedAgentID != "a_owner" {
		t.Fatalf("recovered stage task = %+v, %v; want ready for the same owner", task, err)
	}
	run, err := srv.stateStore.ReadPipelineRun(runID)
	if err != nil || run.State != "queued" || run.PendingAction != "dispatch_stage_task" || run.RecoveryRoundsUsed != 1 {
		t.Fatalf("recovered run = %+v, %v; want automatic retry with one round spent", run, err)
	}
}

// FS-16.R6 / TS-10.R4 — ready work starts without a model in the loop: the host
// launches the agent, sends the task's instruction as its assignment, and only
// then calls the task running. Nothing polls, waits, or announces anything.
func TestALaunchSpecTaskStartsItselfAndBecomesRunning(t *testing.T) {
	srv, _, promptLog := activationTestServer(t)
	task := newLaunchTask(t, srv, "build the thing")

	srv.dispatchReadyTasks(context.Background())
	running := waitTaskState(t, srv, task.TaskID, state.TaskRunning)

	if running.RuntimeClaim != state.ClaimCreated {
		t.Fatalf("runtime claim = %q, want %q", running.RuntimeClaim, state.ClaimCreated)
	}
	if running.AssignedAgentID == "" || running.StartAttemptID == "" {
		t.Fatalf("running task has no confirmed assignee: %+v", running)
	}
	if running.StartAttemptCount != 0 {
		t.Fatalf("a start that worked spent %d attempts, want 0", running.StartAttemptCount)
	}
	if _, err := srv.stateStore.ReadRunning(running.AssignedAgentID); err != nil {
		t.Fatalf("task is running but its agent has no runtime: %v", err)
	}
	agent, err := srv.stateStore.ReadAgent(running.AssignedAgentID)
	if err != nil {
		t.Fatalf("ReadAgent: %v", err)
	}
	if agent.Interface != "chat" || agent.Role != "impl" {
		t.Fatalf("task agent = %s/%s, want a chat agent in the task's role", agent.Interface, agent.Role)
	}

	waitPrompts(t, promptLog, 1)
	raw, err := os.ReadFile(promptLog)
	if err != nil {
		t.Fatalf("read prompt log: %v", err)
	}
	// FS-16.R60 — read the payload the provider actually received: the
	// instruction leads verbatim, then labelled context carrying the confirmed
	// handle, with no reporting boilerplate and no second copy of the text.
	text := firstPromptText(t, raw)
	const instruction = "please do build the thing"
	facts := assignmentFacts(t, text, instruction+"\n\n")
	if facts["task_id"] != task.TaskID || facts["execution_handle"] != running.ExecutionHandle || running.ExecutionHandle == "" {
		t.Fatalf("assignment facts = %v, want task %s handle %s", facts, task.TaskID, running.ExecutionHandle)
	}
	if strings.Contains(text, "report_task_result") || strings.Count(text, instruction) != 1 {
		t.Fatalf("assignment prompt carries boilerplate or a repeated instruction: %q", text)
	}
	if running.ExecutionTurn == "" || running.AssignedGeneration == "" {
		t.Fatalf("running task was not bound to its turn and generation: %+v", running)
	}
	// No mail row was created to carry the assignment: this plane is control
	// state, not conversation (FS-16.R6).
	unread, err := srv.stateStore.ListMessages(running.AssignedAgentID, true, 0)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(unread) != 0 {
		t.Fatalf("starting a task produced %d mail rows, want none", len(unread))
	}
}

// FS-16.R7, R21 / TS-10.R17 — readiness is logical and runtimes are budgeted.
// Three ready tasks with a budget of one leave three ready tasks and one running
// runtime, and the next admission goes to the task that became ready first.
func TestTheBudgetLimitsRuntimesWithoutNarrowingReadiness(t *testing.T) {
	srv, ts := wakeTestServer(t)
	cfg, err := srv.configStore.ReadConfig()
	if err != nil {
		t.Fatalf("ReadConfig: %v", err)
	}
	cfg.TaskConcurrency = 1
	if err := srv.configStore.WriteConfig(cfg); err != nil {
		t.Fatalf("WriteConfig: %v", err)
	}

	first := newLaunchTask(t, srv, "first")
	srv.dispatchReadyTasks(context.Background())
	running := waitTaskState(t, srv, first.TaskID, state.TaskRunning)
	second := newLaunchTask(t, srv, "second")
	third := newLaunchTask(t, srv, "third")
	for i := 2; i <= taskDispatchBatch; i++ {
		newLaunchTask(t, srv, fmt.Sprintf("later task %d", i))
	}
	borrowing := newAgentTask(t, srv, running.AssignedAgentID, "borrow running runtime")
	idle := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	beyondPrefix := newAgentTask(t, srv, idle, "borrow beyond the full page")
	assertSlotWait := func(taskID string, want bool) {
		t.Helper()
		res, err := http.Get(ts.URL + "/api/tasks/" + taskID)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var detail struct {
			WaitingForRuntimeSlot bool `json:"waiting_for_runtime_slot"`
		}
		if err := json.NewDecoder(res.Body).Decode(&detail); err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("read task %s: status %d, decode %v", taskID, res.StatusCode, err)
		}
		if detail.WaitingForRuntimeSlot != want {
			t.Fatalf("task %s waiting for runtime slot = %t, want %t", taskID, detail.WaitingForRuntimeSlot, want)
		}
	}
	assertSlotWait(second.TaskID, true)
	assertSlotWait(borrowing.TaskID, false)
	// Two passes reach a borrowed runtime behind a full page of launches
	// waiting for a slot. The original holder still owns the single slot.
	srv.dispatchReadyTasks(context.Background())
	srv.dispatchReadyTasks(context.Background())
	waitTaskState(t, srv, beyondPrefix.TaskID, state.TaskRunning)
	for _, waiting := range []state.Task{second, third} {
		task, err := srv.stateStore.ReadTask(waiting.TaskID)
		if err != nil {
			t.Fatalf("ReadTask: %v", err)
		}
		if task.State != state.TaskReady {
			t.Fatalf("%s = %s with the budget full, want ready and waiting", task.DisplayName, task.State)
		}
		if task.StartAttemptCount != 0 {
			t.Fatalf("%s spent %d attempts waiting for capacity, want 0", task.DisplayName, task.StartAttemptCount)
		}
	}

	// Finishing and releasing its runtime frees the slot for the oldest ready
	// task. A state-only terminal write must not free an outstanding claim.
	srv.dispatchReadyTasks(context.Background()) // Leave a bounded sweep in the middle of the queue.
	done, err := srv.stateStore.RecordPersonTaskResult(first.TaskID, state.TaskResult{
		Outcome: state.OutcomeSuccess, Summary: "finished",
	})
	if err != nil {
		t.Fatalf("finish first: %v", err)
	}
	srv.tasks.Finish(context.Background(), done.TaskID)
	assertSlotWait(second.TaskID, false)
	srv.dispatchReadyTasks(context.Background())
	waitTaskState(t, srv, second.TaskID, state.TaskRunning)
	assertSlotWait(borrowing.TaskID, true)
	last, err := srv.stateStore.ReadTask(third.TaskID)
	if err != nil {
		t.Fatalf("ReadTask: %v", err)
	}
	if last.State != state.TaskReady {
		t.Fatalf("third = %s, want still waiting behind second", last.State)
	}
}

// FS-16.R21 / TS-10.R17 — a save while dispatch is planning governs the
// reservation, and a subsequent config read failure cannot increase capacity.
func TestTaskAdmissionUsesPublishedBudget(t *testing.T) {
	for _, tc := range []struct {
		name     string
		failRead bool
	}{
		{name: "limit lowered during dispatch"},
		{name: "config unreadable after limit lowered", failRead: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, _ := wakeTestServer(t)
			h := srv.routes()
			save := func(limit int) {
				t.Helper()
				rec := doRequest(t, h, http.MethodPut, "/api/config", map[string]any{"task_concurrency": limit})
				if rec.Code != http.StatusOK {
					t.Fatalf("save task concurrency %d: %d %s", limit, rec.Code, rec.Body)
				}
			}
			save(7)
			for i := 0; i < 4; i++ {
				holder := newLaunchTask(t, srv, fmt.Sprintf("holder %d", i))
				attempt := fmt.Sprintf("ta_holder%d", i)
				_, admitted, _, err := srv.stateStore.AdmitReadyTask(holder.TaskID, state.TaskReservation{
					AttemptID: attempt, Generation: attempt, AgentID: fmt.Sprintf("a_holder%d", i), Claim: state.ClaimCreated,
				}, 7)
				if err != nil || !admitted {
					t.Fatalf("seed holder %d: admitted=%t err=%v", i, admitted, err)
				}
			}
			fifth := newLaunchTask(t, srv, "fifth")
			path := filepath.Join(srv.configStore.Home(), "config.json")
			if tc.failRead {
				save(4)
				if err := os.Rename(path, path+".held"); err != nil {
					t.Fatal(err)
				}
			} else {
				srv.beforeTaskAdmission = func() { save(4) }
			}
			srv.dispatchReadyTasks(context.Background())
			srv.tasks.WaitForStarts()
			srv.beforeTaskAdmission = nil
			task, err := srv.stateStore.ReadTask(fifth.TaskID)
			if err != nil || task.State != state.TaskReady || task.Revision != fifth.Revision {
				t.Fatalf("fifth changed while admission was unavailable: state=%s revision=%d, want ready revision=%d, err=%v",
					task.State, task.Revision, fifth.Revision, err)
			}
			if tc.failRead {
				if err := os.Rename(path+".held", path); err != nil {
					t.Fatal(err)
				}
			}
			save(5)
			srv.dispatchReadyTasks(context.Background())
			srv.tasks.WaitForStarts()
			waitTaskState(t, srv, fifth.TaskID, state.TaskRunning)
		})
	}
}

// FS-04.R43 — the budget is a setting with a shipped default of ten, read fresh
// so a change takes effect without a restart.
func TestTaskConcurrencyBudgetDefaultsToTen(t *testing.T) {
	srv := testServer(t, true)
	if got := srv.taskConcurrencyBudget(); got != 10 {
		t.Fatalf("default budget = %d, want 10", got)
	}
	cfg, err := srv.configStore.ReadConfig()
	if err != nil {
		t.Fatalf("ReadConfig: %v", err)
	}
	cfg.TaskConcurrency = 4
	if err := srv.configStore.WriteConfig(cfg); err != nil {
		t.Fatalf("WriteConfig: %v", err)
	}
	if got := srv.taskConcurrencyBudget(); got != 4 {
		t.Fatalf("configured budget = %d, want 4", got)
	}
	cfg.TaskConcurrency = 0
	if err := srv.configStore.WriteConfig(cfg); err != nil {
		t.Fatalf("WriteConfig: %v", err)
	}
	if got := srv.taskConcurrencyBudget(); got != 10 {
		t.Fatalf("unset budget = %d, want the default", got)
	}
}

// FS-16.R25 — a start that genuinely fails spends one of three attempts and the
// third parks the task, so unstartable work surfaces instead of retrying forever.
func TestRepeatedStartFailuresParkTheTask(t *testing.T) {
	srv, _ := wakeTestServer(t)
	// A role the launch boundary rejects makes every attempt fail for a real
	// reason rather than a simulated one.
	id, err := srv.stateStore.NewTaskID()
	if err != nil {
		t.Fatalf("NewTaskID: %v", err)
	}
	task, err := srv.stateStore.CreateTaskWithAttachments(state.Task{
		TaskID: id, Project: "tmpproj", DisplayName: "unstartable",
		Instruction: "no", TargetKind: state.TargetLaunch, Role: "no-such-role",
		CreatedByKind: "person",
	}, nil, "")

	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	// Keep dispatching rather than counting passes: a pass that lands while the
	// previous attempt is still in flight finds the task starting and admits
	// nothing, which is correct and would make a fixed count flaky.
	parked := dispatchUntilTaskState(t, srv, task.TaskID, state.TaskDependencyFailed)
	if parked.StartAttemptCount != state.MaxTaskStartAttempts {
		t.Fatalf("parked after %d attempts, want %d", parked.StartAttemptCount, state.MaxTaskStartAttempts)
	}
	if parked.AttentionReason == "" {
		t.Fatal("a parked task did not record why it could not start")
	}
	if parked.Outcome != "" {
		t.Fatalf("parking recorded outcome %q; a failed start is not a result", parked.Outcome)
	}
	// Nothing is left holding a runtime or a slot.
	if parked.RuntimeClaim != "" || parked.AssignedAgentID != "" {
		t.Fatalf("parked task still holds %+v", parked)
	}
}

// newAgentTask creates a ready task that crosses into an existing agent.
func newAgentTask(t *testing.T, srv *Server, agentID, name string) state.Task {
	t.Helper()
	id, err := srv.stateStore.NewTaskID()
	if err != nil {
		t.Fatalf("NewTaskID: %v", err)
	}
	task, err := srv.stateStore.CreateTaskWithAttachments(state.Task{
		TaskID: id, Project: "tmpproj", DisplayName: name,
		Instruction:   "please do " + name,
		TargetKind:    state.TargetAgent,
		TargetAgentID: agentID,
		CreatedByKind: "person",
	}, nil, "")

	if err != nil {
		t.Fatalf("CreateTask %s: %v", name, err)
	}
	return task
}

// FS-16.R6, R26 / TS-10.R5 — a task targeting a running agent gives it one
// bounded turn through the dependency activation kind. The agent is told it has
// a task, not told to check its mail, and its runtime is borrowed: it was already
// up for its own reasons, so the task takes no budget slot.
func TestATaskForARunningAgentActivatesThatConversation(t *testing.T) {
	srv, ts, promptLog := activationTestServer(t)
	agentID := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	task := newAgentTask(t, srv, agentID, "review the migration")

	srv.dispatchReadyTasks(context.Background())
	running := waitTaskState(t, srv, task.TaskID, state.TaskRunning)
	if running.AssignedAgentID != agentID || running.RuntimeClaim != state.ClaimBorrowed {
		t.Fatalf("task assigned %q claiming %q, want %q borrowed",
			running.AssignedAgentID, running.RuntimeClaim, agentID)
	}

	waitPrompts(t, promptLog, 1)
	raw, err := os.ReadFile(promptLog)
	if err != nil {
		t.Fatalf("read prompt log: %v", err)
	}
	// FS-16.R60: the borrowed conversation receives the assignment inline,
	// bound to the turn it runs in, with no reporting boilerplate.
	text := firstPromptText(t, raw)
	lead := "Chuck task assignment from the person. Instruction:\n\nplease do review the migration\n\n"
	facts := assignmentFacts(t, text, lead)
	if facts["task_id"] != task.TaskID || facts["execution_handle"] != running.ExecutionHandle || running.ExecutionTurn == "" {
		t.Fatalf("borrowed assignment facts = %v for task %+v", facts, running)
	}
	if strings.Contains(text, "report_task_result") {
		t.Fatalf("borrowed assignment carries reporting boilerplate: %q", text)
	}
	mail, _ := runtime.LookupActivationKind(state.ActivationKindMail)
	if strings.Contains(string(raw), mail.Instruction) {
		t.Fatalf("the activated agent was told to check its messages: %s", raw)
	}
	// The activation record is consumed rather than left to fire again.
	pending, err := srv.stateStore.PendingActivations(state.ActivationKindDependency, agentID, 10)
	if err != nil {
		t.Fatalf("PendingActivations: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("dependency activations still pending after the turn: %+v", pending)
	}
	if _, err := srv.stateStore.ReadRunning(agentID); err != nil {
		t.Fatalf("the borrowed runtime was disturbed: %v", err)
	}
}

// FS-16.R6, R19 — a task targeting a stopped agent wakes it on the same terms
// mail does, and records that it woke the runtime, which is what decides whether
// finishing the task stops it again.
func TestATaskForAStoppedAgentWakesIt(t *testing.T) {
	srv, ts, promptLog := activationTestServer(t)
	agentID := launchThenStop(t, srv, ts)
	task := newAgentTask(t, srv, agentID, "pick this back up")

	srv.dispatchReadyTasks(context.Background())
	running := waitTaskState(t, srv, task.TaskID, state.TaskRunning)
	if running.RuntimeClaim != state.ClaimWoke {
		t.Fatalf("runtime claim = %q, want %q", running.RuntimeClaim, state.ClaimWoke)
	}
	realGeneration := srv.registry.Generation(agentID)
	if realGeneration == "" || running.AssignedGeneration != realGeneration {
		t.Fatalf("woken assignment generation = %q, runtime generation = %q", running.AssignedGeneration, realGeneration)
	}
	waitRunning(t, srv, agentID, true)
	waitPrompts(t, promptLog, 1)
	raw, err := os.ReadFile(promptLog)
	if err != nil {
		t.Fatalf("read prompt log: %v", err)
	}
	// FS-16.R60: an existing agent gets an attributed heading, then the exact
	// instruction as task content, then the confirmed execution's facts, so
	// it can report or wait with no lookup first.
	text := firstPromptText(t, raw)
	if !strings.HasPrefix(text, "Chuck task assignment from ") {
		t.Fatalf("woken prompt = %q, want an attributed assignment heading", text)
	}
	if _, lead, ok := strings.Cut(text, ". Instruction:\n\n"); !ok || !strings.HasPrefix(lead, "please do pick this back up\n\n") {
		t.Fatalf("woken prompt = %q, want the verbatim instruction after the heading", text)
	}
	heading, _, _ := strings.Cut(text, "\n\n")
	facts := assignmentFacts(t, text, heading+"\n\nplease do pick this back up\n\n")
	if facts["execution_handle"] != running.ExecutionHandle || running.ExecutionHandle == "" || running.ExecutionTurn == "" {
		t.Fatalf("woken assignment facts = %v for task %+v", facts, running)
	}
	if _, err := srv.stateStore.RecordAgentTaskResult(task.TaskID, agentID, realGeneration, "",
		state.TaskResult{Outcome: state.OutcomeSuccess, Summary: "done"}); err != nil {
		t.Fatalf("RecordAgentTaskResult with runtime token: %v", err)
	}
	// The result is recorded after the woken turn, so this untargeted turn end
	// is what releases the runtime, and it stops only a released one.
	waitTurnReleased(t, srv, agentID)
	srv.dispatchTurnEnd(agentID, realGeneration, "")
	waitRunning(t, srv, agentID, false)
}

func TestYieldedTaskReleasesThenResumesOnWatchedResult(t *testing.T) {
	srv, _, promptLog := activationTestServer(t)
	owner := newLaunchTask(t, srv, "orchestrate")
	srv.dispatchReadyTasks(context.Background())
	running := waitTaskState(t, srv, owner.TaskID, state.TaskRunning)
	childID, err := srv.stateStore.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	child, err := srv.stateStore.CreateTaskWithAttachments(state.Task{
		TaskID: childID, Project: "tmpproj", DisplayName: "child", Instruction: "do child work",
		TargetKind: state.TargetLaunch, Role: "impl", CreatedByKind: "agent", CreatedByAgentID: running.AssignedAgentID,
	}, nil, "")

	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.stateStore.WaitForTasks(running.AssignedAgentID, running.AssignedGeneration, running.ExecutionHandle,
		[]state.TaskWaitObservation{{TaskID: child.TaskID, AfterRevision: child.Revision}}); err != nil {
		t.Fatalf("WaitForTasks: %v", err)
	}
	waitTurnReleased(t, srv, running.AssignedAgentID)
	srv.dispatchTurnEnd(running.AssignedAgentID, running.AssignedGeneration, "")
	waiting := waitTaskState(t, srv, owner.TaskID, state.TaskWaiting)
	if waiting.RuntimeClaim != "" || waiting.AssignedAgentID != running.AssignedAgentID {
		t.Fatalf("yielded task lost assignment or capacity: %+v", waiting)
	}
	if _, err := srv.stateStore.CancelTask(child.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.NotifyTaskWaiters(child.TaskID); err != nil {
		t.Fatal(err)
	}
	ready := waitTaskState(t, srv, owner.TaskID, state.TaskReady)
	if !ready.ContinuationPending || !ready.ResumeNeeded {
		t.Fatalf("watched change did not request continuation: %+v", ready)
	}

	// FS-16.R60 / A42: the resumed execution is a continuation, not a fresh
	// launch: an attributed heading precedes the unchanged instruction (so a
	// leading command is not run again), and the watched change and a new
	// execution handle arrive inline.
	srv.dispatchReadyTasks(context.Background())
	resumed := waitTaskState(t, srv, owner.TaskID, state.TaskRunning)
	var text string
	for deadline := time.Now().Add(10 * time.Second); text == "" && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		raw, err := os.ReadFile(promptLog)
		if err != nil {
			t.Fatal(err)
		}
		if len(strings.TrimSpace(string(raw))) == 0 {
			continue
		}
		for i := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			if candidate := promptTextAt(t, raw, i); strings.HasPrefix(candidate, "Chuck task continuation") {
				text = candidate
			}
		}
	}
	facts := assignmentFacts(t, text, "Chuck task continuation of your assignment from the person. Original instruction:\n\nplease do orchestrate\n\n")
	if facts["execution_handle"] != resumed.ExecutionHandle || resumed.ExecutionHandle == running.ExecutionHandle {
		t.Fatalf("continuation handle = %v, task %+v, previous %q", facts["execution_handle"], resumed, running.ExecutionHandle)
	}
	observed, _ := facts["observed_changes"].([]any)
	if len(observed) != 1 || observed[0].(map[string]any)["task_id"] != child.TaskID {
		t.Fatalf("continuation observed_changes = %v, want the watched child %s", facts["observed_changes"], child.TaskID)
	}
}

func TestDispatcherReconcilesDueTaskCleanupWithoutRetryingWork(t *testing.T) {
	srv := testServer(t, true)
	task := newLaunchTask(t, srv, "cleanup retry")
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state = ?, outcome = ?, pending_release = 1, runtime_claim = ? WHERE task_id = ?`, state.TaskFinished, state.OutcomeSuccess, state.ClaimBorrowed, task.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.RecordTaskCleanupFailureClassified(task.TaskID, "release", "release:"+task.TaskID, errors.New("temporary stop failure"), false); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET cleanup_next_retry_at = ? WHERE task_id = ?`, time.Now().UTC().Add(-time.Second).Format(time.RFC3339), task.TaskID); err != nil {
		t.Fatal(err)
	}
	if err := srv.tasks.ReconcileDueTaskCleanup(t.Context()); err != nil {
		t.Fatal(err)
	}
	settled, err := srv.stateStore.ReadTask(task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if settled.PendingRelease || settled.RuntimeClaim != "" || settled.Outcome != state.OutcomeSuccess || settled.StartAttemptCount != 0 {
		t.Fatalf("cleanup reconciliation changed work instead of only releasing it: %+v", settled)
	}
}

func TestBorrowedCancellationWithoutTurnIsUnsafeNotAnUnguardedCancel(t *testing.T) {
	srv := testServer(t, true)
	task := newLaunchTask(t, srv, "guarded borrowed cancel")
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state = ?, outcome = ?, pending_release = 1, runtime_claim = ?, assigned_agent_id = ?, assigned_generation = ?, execution_turn = '' WHERE task_id = ?`, state.TaskFinished, state.OutcomeCancelled, state.ClaimBorrowed, "a_borrowed", "g1", task.TaskID); err != nil {
		t.Fatal(err)
	}
	srv.tasks.Finish(context.Background(), task.TaskID)
	retained, err := srv.stateStore.ReadTask(task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !retained.PendingRelease || !retained.CleanupUnsafe || retained.CleanupNextRetryAt != nil {
		t.Fatalf("unguarded borrowed cleanup was not retained as unsafe: %+v", retained)
	}
}

// FS-16.R25 / TS-10.R64 — a woken assignment whose binding is refused spends
// its attempt, never strands the task in starting, and sends nothing.
func TestTaskWithRefusedBindingSettlesItsAttempt(t *testing.T) {
	for _, origin := range []string{"running", "stopped"} {
		t.Run(origin, func(t *testing.T) {
			srv, ts, promptLog := activationTestServer(t)
			agentID := launchAndWaitIdle(t, ts, "impl", "tmpproj")
			if origin == "stopped" {
				if ae := srv.stopAgent(t.Context(), agentID); ae != nil {
					t.Fatal(ae)
				}
			}
			generation := srv.registry.Generation(agentID)
			task := newAgentTask(t, srv, agentID, "attempt then refuse")
			srv.registry.SetTaskTurnPreparer(func(agentID, generation, turnID string, launched bool) (runtime.TaskTurn, error) {
				turn, err := srv.tasks.PrepareTaskTurn(agentID, generation, turnID, launched)
				turn.Confirm = func() error { return tasks.ErrTaskTurnStale }
				return turn, err
			})
			srv.dispatchReadyTasks(context.Background())
			ready := waitTaskState(t, srv, task.TaskID, state.TaskReady)
			if ready.StartAttemptCount != 1 {
				t.Fatalf("spent attempts = %d, want 1", ready.StartAttemptCount)
			}
			if ready.RuntimeClaim != "" || ready.StartAttemptID != "" || ready.ExecutionHandle != "" {
				t.Fatalf("refused binding left a starting claim: %+v", ready)
			}
			if n := promptCount(t, promptLog); n != 0 {
				t.Fatalf("a refused binding sent %d provider prompts", n)
			}
			if current := srv.registry.Generation(agentID); current != generation {
				t.Fatalf("refusal from %s changed runtime ownership: was %q, now %q", origin, generation, current)
			}
		})
	}
}

// FS-16.R2, R19 — a target that can never execute work parks its task instead of
// spending attempts on a start that cannot succeed.
func TestATaskForAnIneligibleTargetParksWithoutSpendingAttempts(t *testing.T) {
	srv, _ := wakeTestServer(t)
	if err := srv.stateStore.WriteAgent(state.Agent{
		AgentID: "a_term", Name: "Shell", Role: "impl", Project: "tmpproj",
		Backend: "claude-acp", Model: "sonnet", Interface: "terminal",
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}
	task := newAgentTask(t, srv, "a_term", "cannot run here")

	srv.dispatchReadyTasks(context.Background())
	parked := waitTaskState(t, srv, task.TaskID, state.TaskDependencyFailed)
	if parked.StartAttemptCount != 0 {
		t.Fatalf("parking a terminal target spent %d attempts, want 0", parked.StartAttemptCount)
	}
	if !strings.Contains(parked.AttentionReason, "terminal") {
		t.Fatalf("attention reason = %q, want it to name the terminal interface", parked.AttentionReason)
	}
	if parked.AssignedAgentID != "" || parked.RuntimeClaim != "" {
		t.Fatalf("a parked task still holds a reservation: %+v", parked)
	}
}

// FS-16.R4 / TS-10.R19 — finishing releases the claim and stops the runtime the
// task itself brought up, at the reporting turn's end rather than inside the
// call, and leaves a non-archived, resumable agent behind.
func TestFinishingStopsTheRuntimeTheTaskCreated(t *testing.T) {
	srv, _ := wakeTestServer(t)
	task := newLaunchTask(t, srv, "build the thing")
	srv.dispatchReadyTasks(context.Background())
	running := waitTaskState(t, srv, task.TaskID, state.TaskRunning)

	agentID := running.AssignedAgentID
	generation := srv.registry.Generation(agentID)
	if generation != running.AssignedGeneration {
		t.Fatalf("live generation %q is not the one the task reserved (%q)",
			generation, running.AssignedGeneration)
	}
	finished, err := srv.stateStore.RecordAgentTaskResult(task.TaskID, agentID, generation, running.ExecutionHandle,
		state.TaskResult{Outcome: state.OutcomeSuccess, Summary: "built it"})
	if err != nil {
		t.Fatalf("RecordAgentTaskResult: %v", err)
	}
	if !finished.PendingRelease {
		t.Fatal("a recorded result committed no release intent")
	}
	// Still up: the reporting agent is receiving its own tool response.
	if _, err := srv.stateStore.ReadRunning(agentID); err != nil {
		t.Fatalf("the reporter was stopped inside its own call: %v", err)
	}

	srv.dispatchTurnEnd(agentID, generation, "")
	waitRunning(t, srv, agentID, false)
	// The real turn-end callback may be finishing cleanup concurrently: the
	// running row disappears during Stop, before its durable release commits.
	var released state.Task
	deadline := time.Now().Add(5 * time.Second)
	for {
		released, err = srv.stateStore.ReadTask(task.TaskID)
		if err != nil {
			t.Fatalf("ReadTask: %v", err)
		}
		if !released.PendingRelease && released.RuntimeClaim == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the release never completed: %+v", released)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if released.AssignedAgentID != agentID {
		t.Fatalf("assignee provenance = %q, want it retained", released.AssignedAgentID)
	}
	agent, err := srv.stateStore.ReadAgent(agentID)
	if err != nil {
		t.Fatalf("ReadAgent: %v", err)
	}
	if agent.Archived {
		t.Fatal("finishing a task archived its agent")
	}
}

// FS-16.R4 — a borrowed runtime was already up for someone else's reasons, so
// finishing releases the claim and leaves the conversation running.
func TestFinishingLeavesABorrowedRuntimeAlone(t *testing.T) {
	srv, ts := wakeTestServer(t)
	agentID := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	task := newAgentTask(t, srv, agentID, "review this")
	srv.dispatchReadyTasks(context.Background())
	running := waitTaskState(t, srv, task.TaskID, state.TaskRunning)
	realGeneration := srv.registry.Generation(agentID)
	if realGeneration == "" || running.AssignedGeneration != realGeneration {
		t.Fatalf("borrowed assignment generation = %q, runtime generation = %q", running.AssignedGeneration, realGeneration)
	}

	if _, err := srv.stateStore.RecordAgentTaskResult(task.TaskID, agentID, realGeneration, "",
		state.TaskResult{Outcome: state.OutcomeBlocked, Summary: "needs a decision"}); err != nil {
		t.Fatalf("RecordAgentTaskResult: %v", err)
	}
	// This untargeted observation must verify that the borrowed turn is idle.
	waitTurnReleased(t, srv, agentID)
	srv.dispatchTurnEnd(agentID, realGeneration, "")

	if _, err := srv.stateStore.ReadRunning(agentID); err != nil {
		t.Fatalf("finishing a task killed a conversation it only borrowed: %v", err)
	}
	released, err := srv.stateStore.ReadTask(task.TaskID)
	if err != nil {
		t.Fatalf("ReadTask: %v", err)
	}
	if released.PendingRelease || released.RuntimeClaim != "" {
		t.Fatalf("the borrowed claim was not released: %+v", released)
	}
}

// FS-16.R4/R12 / TS-10.R4 — effect-time generation wins over the planning
// snapshot when a borrowed runtime was relaunched before its assignment turn.
func TestBorrowedTaskRefreshesGenerationBeforeAssignment(t *testing.T) {
	srv, ts := wakeTestServer(t)
	agentID := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	task := newAgentTask(t, srv, agentID, "use the current runtime")
	reserved, ok, _, err := srv.stateStore.AdmitReadyTask(task.TaskID, state.TaskReservation{
		AttemptID: "ta_stale", AgentID: agentID, Generation: "g_stale", Claim: state.ClaimBorrowed,
	}, 10)
	if err != nil || !ok {
		t.Fatalf("AdmitReadyTask: %+v, %v, %v", reserved, ok, err)
	}
	srv.tasks.StartAdmittedTask(context.Background(), reserved)
	running := waitTaskState(t, srv, task.TaskID, state.TaskRunning)
	current := srv.registry.Generation(agentID)
	if current == "" || running.AssignedGeneration != current || running.AssignedGeneration == "g_stale" {
		t.Fatalf("assigned generation = %q, current = %q", running.AssignedGeneration, current)
	}
}

// FS-16.R5, R6 / TS-10.R3 — the loop closes: a dependent stays armed until its
// prerequisite records a satisfying outcome, then becomes ready and is started,
// with no agent polling, waiting, or announcing anything.
func TestADependentStartsWhenItsPrerequisiteRecordsItsResult(t *testing.T) {
	srv, _ := wakeTestServer(t)
	first := newLaunchTask(t, srv, "first")
	id, err := srv.stateStore.NewTaskID()
	if err != nil {
		t.Fatalf("NewTaskID: %v", err)
	}
	second, err := srv.stateStore.CreateTaskWithAttachments(state.Task{
		TaskID: id, Project: "tmpproj", DisplayName: "second", Instruction: "after the first",
		TargetKind: state.TargetLaunch, Role: "impl", CreatedByKind: "person",
		Arms: []state.TaskArm{{
			Kind: state.ArmWorkResult, SourceKind: state.SourceTask, SourceID: first.TaskID,
			SatisfyingOutcomes: []string{state.OutcomeSuccess},
		}},
	}, nil, "")

	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if second.State != state.TaskArmed {
		t.Fatalf("dependent = %s, want armed", second.State)
	}

	srv.dispatchReadyTasks(context.Background())
	running := waitTaskState(t, srv, first.TaskID, state.TaskRunning)
	// The dependent is untouched while its prerequisite runs: liveness is not a
	// result (FS-16.R3).
	if waiting, err := srv.stateStore.ReadTask(second.TaskID); err != nil || waiting.State != state.TaskArmed {
		t.Fatalf("dependent = %+v, %v; want still armed", waiting, err)
	}

	generation := running.AssignedGeneration
	if _, err := srv.stateStore.RecordAgentTaskResult(first.TaskID, running.AssignedAgentID, generation, running.ExecutionHandle,
		state.TaskResult{Outcome: state.OutcomeSuccess, Summary: "done"}); err != nil {
		t.Fatalf("RecordAgentTaskResult: %v", err)
	}
	srv.tasks.EvaluateTaskResult(first.TaskID)

	ready, err := srv.stateStore.ReadTask(second.TaskID)
	if err != nil {
		t.Fatalf("ReadTask: %v", err)
	}
	if ready.State != state.TaskReady {
		t.Fatalf("dependent = %s after its prerequisite succeeded, want ready", ready.State)
	}
	srv.dispatchTurnEnd(running.AssignedAgentID, generation, "")
	srv.dispatchReadyTasks(context.Background())
	waitTaskState(t, srv, second.TaskID, state.TaskRunning)
}

// FS-16.R8 — a prerequisite that finishes outside its arm's satisfying set parks
// the dependent instead of leaving it waiting on an outcome that can never come.
func TestAnUnsatisfyingResultParksTheDependent(t *testing.T) {
	srv, _ := wakeTestServer(t)
	first := newLaunchTask(t, srv, "first")
	id, err := srv.stateStore.NewTaskID()
	if err != nil {
		t.Fatalf("NewTaskID: %v", err)
	}
	second, err := srv.stateStore.CreateTaskWithAttachments(state.Task{
		TaskID: id, Project: "tmpproj", DisplayName: "second", Instruction: "only after success",
		TargetKind: state.TargetLaunch, Role: "impl", CreatedByKind: "person",
		Arms: []state.TaskArm{{
			Kind: state.ArmWorkResult, SourceKind: state.SourceTask, SourceID: first.TaskID,
			SatisfyingOutcomes: []string{state.OutcomeSuccess},
		}},
	}, nil, "")

	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	srv.dispatchReadyTasks(context.Background())
	running := waitTaskState(t, srv, first.TaskID, state.TaskRunning)
	if _, err := srv.stateStore.RecordAgentTaskResult(first.TaskID, running.AssignedAgentID,
		running.AssignedGeneration, running.ExecutionHandle,
		state.TaskResult{Outcome: state.OutcomeFailure, Summary: "could not"}); err != nil {
		t.Fatalf("RecordAgentTaskResult: %v", err)
	}
	srv.tasks.EvaluateTaskResult(first.TaskID)

	parked, err := srv.stateStore.ReadTask(second.TaskID)
	if err != nil {
		t.Fatalf("ReadTask: %v", err)
	}
	if parked.State != state.TaskDependencyFailed || parked.AttentionReason == "" {
		t.Fatalf("dependent = %s (%q), want it parked and surfaced", parked.State, parked.AttentionReason)
	}
	srv.dispatchReadyTasks(context.Background())
	time.Sleep(100 * time.Millisecond)
	if again, err := srv.stateStore.ReadTask(second.TaskID); err != nil ||
		again.State != state.TaskDependencyFailed {
		t.Fatalf("a parked task started on its own: %+v, %v", again, err)
	}
}

// FS-16.R16 — an assignee that goes away before recording a result leaves its
// task interrupted and needing attention, with its claim released. Chuck
// never converts a process event into success or failure.
func TestAnAgentThatGoesAwayLeavesItsTaskInterrupted(t *testing.T) {
	srv, ts := wakeTestServer(t)
	task := newLaunchTask(t, srv, "long job")
	srv.dispatchReadyTasks(context.Background())
	running := waitTaskSettled(t, srv, task.TaskID)

	if resp, body := post(t, ts.URL+"/api/sessions/"+running.AssignedAgentID+"/stop", nil); resp.StatusCode != 200 {
		t.Fatalf("stop status = %d: %s", resp.StatusCode, body)
	}
	interrupted := waitTaskState(t, srv, task.TaskID, state.TaskInterrupted)
	if interrupted.Outcome != "" {
		t.Fatalf("an agent going away recorded outcome %q", interrupted.Outcome)
	}
	if interrupted.AttentionReason == "" {
		t.Fatal("an interrupted task does not say why its agent went away")
	}
	if interrupted.RuntimeClaim != "" {
		t.Fatalf("an interrupted task still holds a runtime claim: %+v", interrupted)
	}
	if interrupted.AssignedAgentID != running.AssignedAgentID {
		t.Fatalf("assignee provenance = %q, want it retained", interrupted.AssignedAgentID)
	}
}

// FS-16.R17 / TS-10.R15 — a restart resolves every unfinished task from its own
// durable row, never by asking whether a pre-crash runtime survived. A start that
// would have created a runtime is reaped and retried within its limit; one that
// merely borrowed a live conversation never touches it and becomes interrupted;
// a running task becomes interrupted; and a release a reporting turn never
// finished is completed.
func TestRestartResolvesUnfinishedTasksFromTheirOwnRows(t *testing.T) {
	srv, ts := wakeTestServer(t)
	borrowedRunning := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	borrowedStarting := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	// A running task on a conversation it borrowed.
	runningTask := newAgentTask(t, srv, borrowedRunning, "running")
	srv.dispatchReadyTasks(context.Background())
	waitTaskState(t, srv, runningTask.TaskID, state.TaskRunning)

	// A start attempt that had reserved a borrowed runtime and crashed before any
	// effect, and one that would have created its own.
	startingBorrowed := newAgentTask(t, srv, borrowedStarting, "starting borrowed")
	if _, ok, _, err := srv.stateStore.AdmitReadyTask(startingBorrowed.TaskID,
		state.TaskReservation{AttemptID: "ta_borrow", AgentID: borrowedStarting,
			Generation: "g_borrow", Claim: state.ClaimBorrowed}, 10); err != nil || !ok {
		t.Fatalf("admit borrowed start: %v, %v", ok, err)
	}
	startingCreated := newLaunchTask(t, srv, "starting created")
	if _, ok, _, err := srv.stateStore.AdmitReadyTask(startingCreated.TaskID,
		state.TaskReservation{AttemptID: "ta_ghost", AgentID: "a_ghost",
			Generation: "g_ghost", Claim: state.ClaimCreated}, 10); err != nil || !ok {
		t.Fatalf("admit created start: %v, %v", ok, err)
	}

	// A recorded result whose stop never happened.
	reported := newLaunchTask(t, srv, "reported")
	srv.dispatchReadyTasks(context.Background())
	reportedRunning := waitTaskState(t, srv, reported.TaskID, state.TaskRunning)
	if _, err := srv.stateStore.RecordAgentTaskResult(reported.TaskID,
		reportedRunning.AssignedAgentID, reportedRunning.AssignedGeneration, reportedRunning.ExecutionHandle,
		state.TaskResult{Outcome: state.OutcomeSuccess, Summary: "done"}); err != nil {
		t.Fatalf("RecordAgentTaskResult: %v", err)
	}

	if err := srv.tasks.RecoverTasks(context.Background()); err != nil {
		t.Fatalf("recoverTasks: %v", err)
	}

	check := func(taskID, wantState string) state.Task {
		t.Helper()
		task, err := srv.stateStore.ReadTask(taskID)
		if err != nil {
			t.Fatalf("ReadTask: %v", err)
		}
		if task.State != wantState {
			t.Fatalf("%s = %s after recovery, want %s", task.DisplayName, task.State, wantState)
		}
		return task
	}
	check(runningTask.TaskID, state.TaskInterrupted)
	check(startingBorrowed.TaskID, state.TaskInterrupted)
	retryable := check(startingCreated.TaskID, state.TaskReady)
	if retryable.StartAttemptCount != 1 {
		t.Fatalf("a restarted start attempt spent %d attempts, want 1", retryable.StartAttemptCount)
	}
	// This fixture still owns a live reporting turn. TS-10.R19/R48 allow
	// recovery to defer its release until idle; drive the ordinary retry owner.
	deadline := time.Now().Add(5 * time.Second)
	for {
		released := check(reported.TaskID, state.TaskFinished)
		if !released.PendingRelease && released.RuntimeClaim == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("recovery did not finish the promised release: %+v", released)
		}
		if err := srv.tasks.ReconcileDueTaskCleanup(t.Context()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	waitRunning(t, srv, reportedRunning.AssignedAgentID, false)

	// Neither borrowed conversation was touched: R4's promise does not lapse
	// because Chuck restarted.
	for _, agentID := range []string{borrowedRunning, borrowedStarting} {
		if _, err := srv.stateStore.ReadRunning(agentID); err != nil {
			t.Fatalf("recovery stopped a runtime a task only borrowed: %v", err)
		}
	}
	// The in-flight activation rows are gone; the next attempt makes its own.
	pending, err := srv.stateStore.PendingActivations(state.ActivationKindDependency, "", 10)
	if err != nil {
		t.Fatalf("PendingActivations: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("dependency activations survived a restart: %+v", pending)
	}
}

// CR-A2-9 / TS-10.R15 — a startup reap that meets lifecycle contention is
// retried by the bounded dispatcher recovery pass after the contention clears.
func TestStartingTaskRecoveryRetriesAfterLifecycleContention(t *testing.T) {
	srv := testServer(t, true)
	task := newLaunchTask(t, srv, "reap after contention")
	if _, ok, _, err := srv.stateStore.AdmitReadyTask(task.TaskID,
		state.TaskReservation{AttemptID: "ta_recovery", AgentID: "a_recovery",
			Generation: "g_recovery", Claim: state.ClaimCreated}, 10); err != nil || !ok {
		t.Fatalf("admit starting task: %v, %v", err, ok)
	}
	startUnlock := srv.tasks.LockStart(task.TaskID)
	srv.recoverStartingTasks(context.Background())
	startUnlock()
	untouched, err := srv.stateStore.ReadTask(task.TaskID)
	if err != nil || untouched.State != state.TaskStarting {
		t.Fatalf("in-process starting task was reaped: %+v, %v", untouched, err)
	}
	if !srv.claimLifecycle("a_recovery") {
		t.Fatal("claim lifecycle for contention")
	}
	if err := srv.tasks.RecoverTasks(context.Background()); err != nil {
		t.Fatalf("recoverTasks: %v", err)
	}
	starting, err := srv.stateStore.ReadTask(task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if starting.State != state.TaskStarting {
		t.Fatalf("startup recovery state = %q, want starting during contention", starting.State)
	}
	srv.releaseLifecycle("a_recovery")
	srv.recoverStartingTasks(context.Background())
	retried, err := srv.stateStore.ReadTask(task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if retried.State != state.TaskReady || retried.StartAttemptCount != 1 {
		t.Fatalf("retry state = %+v, want ready with one spent attempt", retried)
	}
}

func TestStartingTaskRecoveryRetainsEveryStartupFailure(t *testing.T) {
	srv := testServer(t, true)
	const total = taskDispatchBatch + 1
	tasks := make([]state.Task, 0, total)
	for i := 0; i < total; i++ {
		task := newLaunchTask(t, srv, fmt.Sprintf("reap-%d", i))
		agentID := fmt.Sprintf("a_recovery_%d", i)
		attemptID := fmt.Sprintf("ta_recovery_%d", i)
		if _, ok, _, err := srv.stateStore.AdmitReadyTask(task.TaskID,
			state.TaskReservation{AttemptID: attemptID, AgentID: agentID,
				Generation: attemptID, Claim: state.ClaimCreated}, 20); err != nil || !ok {
			t.Fatalf("admit starting task %d: %v, %v", i, err, ok)
		}
		if !srv.claimLifecycle(agentID) {
			t.Fatalf("claim lifecycle %d", i)
		}
		tasks = append(tasks, task)
	}
	if err := srv.tasks.RecoverTasks(context.Background()); err != nil {
		t.Fatalf("recoverTasks: %v", err)
	}
	for i := range tasks {
		srv.releaseLifecycle(fmt.Sprintf("a_recovery_%d", i))
	}
	held := srv.tasks.LockStart(tasks[0].TaskID)
	srv.recoverStartingTasks(context.Background())
	srv.recoverStartingTasks(context.Background())
	held()
	srv.recoverStartingTasks(context.Background())
	for i, task := range tasks {
		retried, err := srv.stateStore.ReadTask(task.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if retried.State != state.TaskReady || retried.StartAttemptCount != 1 {
			t.Fatalf("task %d retry state = %+v, want ready with one spent attempt", i, retried)
		}
	}
}

// newLaunchTaskWithEffort creates launch-spec work that names the reasoning
// level its agent should run at (FS-16.R27).
func newLaunchTaskWithEffort(t *testing.T, srv *Server, name, effort string) state.Task {
	t.Helper()
	id, err := srv.stateStore.NewTaskID()
	if err != nil {
		t.Fatalf("NewTaskID: %v", err)
	}
	task, err := srv.stateStore.CreateTaskWithAttachments(state.Task{
		TaskID: id, Project: "tmpproj", DisplayName: name,
		Instruction:   "please do " + name,
		TargetKind:    state.TargetLaunch,
		Role:          "impl",
		Effort:        effort,
		CreatedByKind: "person",
	}, nil, "")

	if err != nil {
		t.Fatalf("CreateTask %s: %v", name, err)
	}
	return task
}

// FS-16.A18 (R27) / FS-09.R41 / TS-10.R23 — the level a task stored reaches the agent
// it launches as the explicitly requested effort, and a task that named none
// resolves to the model's default exactly as any other launch does.
func TestALaunchTaskStartsItsAgentAtTheStoredEffort(t *testing.T) {
	for _, tt := range []struct {
		name   string
		stored string
		want   string
	}{
		{name: "stored effort", stored: "high", want: "high"},
		{name: "no effort falls through to the model default", stored: "", want: "medium"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv, _, _ := activationTestServer(t)
			task := newLaunchTaskWithEffort(t, srv, "effort work", tt.stored)

			srv.dispatchReadyTasks(context.Background())
			running := waitTaskState(t, srv, task.TaskID, state.TaskRunning)

			agent, err := srv.stateStore.ReadAgent(running.AssignedAgentID)
			if err != nil {
				t.Fatalf("ReadAgent: %v", err)
			}
			if agent.Effort != tt.want {
				t.Fatalf("task agent effort = %q, want %q", agent.Effort, tt.want)
			}
		})
	}
}

// FS-16.A34 (R50) — an agent-created launch task naming a group no agent carries
// yet launches its agent into that new group, with the label trimmed.
func TestAnAgentCreatedLaunchTaskPlacesItsAgentInANewGroup(t *testing.T) {
	srv, ts, _ := activationTestServer(t)
	task, err := srv.CreateAgentTask(messaging.AgentTaskRequest{
		CreatorAgentID: "creator", Project: "tmpproj", DisplayName: "grouped work",
		Instruction: "do it", Role: "impl", Group: "  reviewers ",
	})
	if err != nil {
		t.Fatalf("CreateAgentTask: %v", err)
	}
	if task.Group != "reviewers" {
		t.Fatalf("stored group = %q, want %q", task.Group, "reviewers")
	}

	// The task HTTP read reports the stored group beside the other launch
	// inputs; only HTTP authoring lacks the field.
	res, err := http.Get(ts.URL + "/api/tasks/" + task.TaskID)
	if err != nil {
		t.Fatalf("GET task: %v", err)
	}
	defer res.Body.Close()
	var detail map[string]any
	if err := json.NewDecoder(res.Body).Decode(&detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail["group"] != "reviewers" {
		t.Fatalf("HTTP detail group = %v, want %q", detail["group"], "reviewers")
	}

	srv.dispatchReadyTasks(context.Background())
	running := waitTaskState(t, srv, task.TaskID, state.TaskRunning)
	agent, err := srv.stateStore.ReadAgent(running.AssignedAgentID)
	if err != nil {
		t.Fatalf("ReadAgent: %v", err)
	}
	if agent.Group != "reviewers" {
		t.Fatalf("task agent group = %q, want %q", agent.Group, "reviewers")
	}
}

// FS-16.A18 (R28) / FS-09.R49, A22 — creation-time acceptance is not a promise the
// launch will succeed. A task whose effort its model no longer declares spends a
// start attempt instead of launching at a substituted level.
func TestALaunchTaskWhoseEffortWasDroppedFailsItsStart(t *testing.T) {
	srv, _, _ := activationTestServer(t)
	task := newLaunchTaskWithEffort(t, srv, "stale effort", "high")

	// The catalog is editable while work sits armed: drop the level the task
	// already asked for, leaving the rest of the specification valid.
	backends, err := srv.configStore.ReadBackends()
	if err != nil {
		t.Fatalf("ReadBackends: %v", err)
	}
	claude := backends.Backends["claude"]
	sonnet := claude.Models["sonnet"]
	sonnet.Efforts = []string{"low", "medium"}
	sonnet.DefaultEffort = "medium"
	claude.Models["sonnet"] = sonnet
	backends.Backends["claude"] = claude
	if err := srv.configStore.WriteBackends(backends); err != nil {
		t.Fatalf("WriteBackends: %v", err)
	}

	// Each pass spends one of the bounded attempts rather than launching at a
	// substituted level; the third parks the task with the reason (FS-16.R25).
	for attempt := 1; attempt <= state.MaxTaskStartAttempts; attempt++ {
		srv.dispatchReadyTasks(context.Background())
		spent := waitTaskAttempts(t, srv, task.TaskID, attempt)
		if spent.State == state.TaskRunning {
			t.Fatalf("a task naming an undeclared level launched anyway: %+v", spent)
		}
	}
	parked := waitTaskState(t, srv, task.TaskID, state.TaskDependencyFailed)
	if !strings.Contains(parked.AttentionReason, "high") {
		t.Fatalf("parked reason did not name the refused level: %q", parked.AttentionReason)
	}
	if agents, err := srv.stateStore.ListAgents(); err != nil {
		t.Fatalf("ListAgents: %v", err)
	} else if len(agents) != 0 {
		t.Fatalf("a refused launch created %d agents, want none", len(agents))
	}
}

// waitTaskAttempts blocks until the task has spent want start attempts, which
// the dispatcher's start goroutine records asynchronously.
func waitTaskAttempts(t *testing.T, srv *Server, taskID string, want int) state.Task {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		task, err := srv.stateStore.ReadTask(taskID)
		if err != nil {
			t.Fatalf("ReadTask: %v", err)
		}
		if task.StartAttemptCount >= want {
			return task
		}
		if time.Now().After(deadline) {
			t.Fatalf("task %s spent %d attempts, want %d (state %s, reason %q)",
				taskID, task.StartAttemptCount, want, task.State, task.AttentionReason)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// bindSourceEffortOverride binds the claude backend to a fixture Claude tree
// whose Chuck-owned overrides name an effort, so a launch composed for the
// seeded project has a source-level effort to lose to an explicit one.
func bindSourceEffortOverride(t *testing.T, srv *Server, override string) {
	t.Helper()
	userHome := t.TempDir()
	root := filepath.Join(userHome, ".claude")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "settings.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	project, err := srv.configStore.ReadProject("tmpproj")
	if err != nil {
		t.Fatalf("ReadProject: %v", err)
	}
	srv.sourceMgr = configsource.NewManager(srv.configStore, map[string]configsource.Resolver{
		configsource.ProviderClaude: configsource.NewClaudeResolver(userHome),
	}, nil)
	// The child must select the fixture's personal root, not the real one.
	t.Setenv("CLAUDE_CONFIG_DIR", root)
	sources, _ := srv.readConfigSources()
	canonicalRoot := canonicalPath(t, root)
	sources.Sources["claude"] = config.SourceBinding{
		Provider: configsource.ProviderClaude, Mode: configsource.ModeLinked, Root: canonicalRoot,
		Claims:    []string{"launch_defaults"},
		Overrides: config.SourceOverrides{Effort: &override},
		Approved:  []string{canonicalRoot, canonicalPath(t, project.Cwd)},
	}
	if err := srv.configStore.WriteConfigSources(sources); err != nil {
		t.Fatalf("WriteConfigSources: %v", err)
	}
}

// writeFastCapableBackend replaces the seeded catalog with one whose only model
// declares fast-mode capability, which the seed deliberately does not.
func writeFastCapableBackend(t *testing.T, srv *Server) {
	t.Helper()
	if err := srv.configStore.WriteBackends(config.BackendsConfig{Version: 2, Backends: map[string]config.Backend{
		"claude": {Name: "Claude", Type: "claude-acp", Default: true, DefaultModel: "sonnet", Models: map[string]config.Model{
			"sonnet": {Name: "Sonnet", Model: "sonnet", Fast: true},
		}},
	}}); err != nil {
		t.Fatalf("WriteBackends: %v", err)
	}
}

// newLaunchTaskWithFast creates a launch-spec task that requests fast mode.
func newLaunchTaskWithFast(t *testing.T, srv *Server, name string) state.Task {
	t.Helper()
	id, err := srv.stateStore.NewTaskID()
	if err != nil {
		t.Fatalf("NewTaskID: %v", err)
	}
	task, err := srv.stateStore.CreateTaskWithAttachments(state.Task{
		TaskID: id, Project: "tmpproj", DisplayName: name,
		Instruction:   "please do " + name,
		TargetKind:    state.TargetLaunch,
		Role:          "impl",
		Backend:       "claude",
		Model:         "sonnet",
		Fast:          true,
		CreatedByKind: "person",
	}, nil, "")

	if err != nil {
		t.Fatalf("CreateTask %s: %v", name, err)
	}
	return task
}

// FS-16.A19 / FS-09.R54 / INV §3 — a task records the fast mode it *requested*
// while the agent it launches records the fast mode that *actually applied*.
// They are different fields with different meanings and must not be conflated:
// nobody watches a task-launched agent start, so an unhonored request that was
// written back as "on" would leave the card, the header, and the archive all
// claiming a speed tier the session never gave it.
func TestALaunchTaskRecordsRequestedFastWhileTheAgentRecordsWhatApplied(t *testing.T) {
	for _, tt := range []struct {
		name       string
		fastOption string
		wantAgent  bool
	}{
		{name: "session advertises fast mode", fastOption: "fast", wantAgent: true},
		{name: "session does not advertise it", fastOption: "", wantAgent: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("FAKEACP_FAST_OPTION", tt.fastOption)
			srv, _, _ := activationTestServer(t)
			writeFastCapableBackend(t, srv)
			task := newLaunchTaskWithFast(t, srv, "fast work")

			srv.dispatchReadyTasks(context.Background())
			waitTaskState(t, srv, task.TaskID, state.TaskRunning)

			stored, err := srv.stateStore.ReadTask(task.TaskID)
			if err != nil {
				t.Fatalf("ReadTask: %v", err)
			}
			if !stored.Fast {
				t.Fatal("the task no longer records the fast mode it requested")
			}
			agent, err := srv.stateStore.ReadAgent(stored.AssignedAgentID)
			if err != nil {
				t.Fatalf("ReadAgent: %v", err)
			}
			if agent.Fast != tt.wantAgent {
				t.Fatalf("agent fast = %v, want %v (the value the live session applied)", agent.Fast, tt.wantAgent)
			}
			session, err := srv.stateStore.ReadSession(stored.AssignedAgentID)
			if err != nil {
				t.Fatalf("ReadSession: %v", err)
			}
			if session.Fast != tt.wantAgent {
				t.Fatalf("session snapshot fast = %v, want %v: resume must restore what ran", session.Fast, tt.wantAgent)
			}
		})
	}
}

// FS-16.A18 (R27) / FS-09.R41 / TS-10.R23 (INV §2) — the effort a task stored
// reaches the provider itself, read off the call the adapter actually receives
// rather than off the persisted agent projection, and an explicit task effort
// beats the effort override a bound configuration source carries. The
// no-effort case proves the override is live, so "beats it" means something.
func TestALaunchTaskEffortReachesTheProviderOverASourceOverride(t *testing.T) {
	for _, tt := range []struct {
		name   string
		stored string
		want   string
	}{
		{name: "explicit task effort beats the source override", stored: "high", want: "high"},
		{name: "no task effort leaves the source override in force", stored: "", want: "low"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dump := filepath.Join(t.TempDir(), "effort_params.json")
			t.Setenv("FAKEACP_EFFORT_DUMP", dump)

			srv, _, _ := activationTestServer(t)
			bindSourceEffortOverride(t, srv, "low")
			task := newLaunchTaskWithEffort(t, srv, "effort work", tt.stored)

			srv.dispatchReadyTasks(context.Background())
			waitTaskState(t, srv, task.TaskID, state.TaskRunning)

			raw, err := os.ReadFile(dump)
			if err != nil {
				t.Fatalf("read effort dump (the provider was never told an effort?): %v", err)
			}
			var params struct {
				ConfigID string `json:"configId"`
				Value    string `json:"value"`
			}
			if err := json.Unmarshal(raw, &params); err != nil {
				t.Fatalf("unmarshal effort params: %v\n%s", err, raw)
			}
			if params.ConfigID != "effort" || params.Value != tt.want {
				t.Fatalf("provider effort = %+v, want configId=effort value=%s", params, tt.want)
			}
		})
	}
}

// CR-A2-1 / FS-16.R4, TS-10.R19/R48: the cleanup tick carries the deferred
// authority of an agent report or yield. While any turn of the owned generation
// is still running it waits without spending a failure; once the turn ends the
// runtime is stopped and released. A person-recorded result stays immediate.
func TestCleanupTickWaitsForDeferredTurnEnd(t *testing.T) {
	for _, mode := range []string{"report", "yield", "person"} {
		t.Run(mode, func(t *testing.T) {
			srv := testServer(t, true)
			srv.registry.Chat().SetCommand(buildFakeACP(t))
			if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
				t.Fatal(err)
			}
			if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
				t.Fatal(err)
			}
			defer srv.registry.Shutdown(context.Background())
			hold := filepath.Join(t.TempDir(), "release")
			t.Setenv("FAKEACP_SCENARIO", "hold_turn")
			t.Setenv("FAKEACP_HOLD_FILE", hold)
			task := newLaunchTask(t, srv, "deferred-"+mode)
			srv.dispatchReadyTasks(context.Background())
			running := waitTaskState(t, srv, task.TaskID, state.TaskRunning)
			id, generation := running.AssignedAgentID, running.AssignedGeneration
			switch mode {
			case "report":
				if _, err := srv.stateStore.RecordAgentTaskResult(task.TaskID, id, generation, running.ExecutionHandle,
					state.TaskResult{Outcome: state.OutcomeSuccess, Summary: "tool response still pending"}); err != nil {
					t.Fatal(err)
				}
			case "yield":
				childID, _ := srv.stateStore.NewTaskID()
				child, err := srv.stateStore.CreateTaskWithAttachments(state.Task{
					TaskID: childID, Project: "tmpproj", DisplayName: "child", Instruction: "x",
					TargetKind: state.TargetLaunch, Role: "impl", CreatedByKind: "agent", CreatedByAgentID: id,
					Arms: []state.TaskArm{{Kind: state.ArmSignal, SignalName: "never"}},
				}, nil, "")

				if err != nil {
					t.Fatal(err)
				}
				if _, _, err := srv.stateStore.WaitForTasks(id, generation, running.ExecutionHandle,
					[]state.TaskWaitObservation{{TaskID: child.TaskID, AfterRevision: child.Revision}}); err != nil {
					t.Fatal(err)
				}
			case "person":
				if _, err := srv.stateStore.RecordPersonTaskResult(task.TaskID,
					state.TaskResult{Outcome: state.OutcomeSuccess, Summary: "recorded by a person"}); err != nil {
					t.Fatal(err)
				}
			}
			if err := srv.tasks.ReconcileDueTaskCleanup(t.Context()); err != nil {
				t.Fatal(err)
			}
			if mode == "person" {
				if srv.registry.Owns(id) {
					t.Fatal("a person-recorded result did not stop its runtime immediately")
				}
				return
			}
			if !srv.registry.Owns(id) {
				t.Fatalf("cleanup tick stopped the runtime while its %s turn was still running", mode)
			}
			busy, err := srv.stateStore.ReadTask(task.TaskID)
			if err != nil || busy.RuntimeClaim != state.ClaimCreated || busy.CleanupFailureCount != 0 || busy.AttentionReason != "" {
				t.Fatalf("busy deferral released, failed or flagged cleanup: %+v, %v", busy, err)
			}
			if err := os.WriteFile(hold, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(5 * time.Second)
			for {
				if err := srv.tasks.ReconcileDueTaskCleanup(t.Context()); err != nil {
					t.Fatal(err)
				}
				settled, err := srv.stateStore.ReadTask(task.TaskID)
				if err == nil && !srv.registry.Owns(id) && settled.RuntimeClaim == "" && !settled.PendingRelease && !settled.PendingYield {
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("cleanup never settled after the turn ended: owned=%v %+v, %v", srv.registry.Owns(id), settled, err)
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
}

// FS-16.R4/R34, TS-10.R19/R28/R29: both borrowed intents keep their
// assignment claim while the provider still owns the tool response's turn.
func TestBorrowedTaskCleanupWaitsForDeferredTurnEnd(t *testing.T) {
	for _, mode := range []string{"report", "watched_yield"} {
		t.Run(mode, func(t *testing.T) {
			srv := fakeACPCleanupTestServer(t)
			hold := filepath.Join(t.TempDir(), "release")
			t.Setenv("FAKEACP_SCENARIO", "hold_turn")
			t.Setenv("FAKEACP_HOLD_FILE", hold)
			launched, ae := srv.launchClaimed(t.Context(), launchRequest{Project: "tmpproj", Role: "impl"}, launchOptions{})
			if ae != nil {
				t.Fatal(ae)
			}
			id := launched.Agent.AgentID
			task := newAgentTask(t, srv, id, mode)
			srv.dispatchReadyTasks(t.Context())
			running := waitTaskState(t, srv, task.TaskID, state.TaskRunning)
			srv.recovering.Store(true) // observe the committed wake before admission
			generation, turn := running.AssignedGeneration, running.ExecutionTurn
			if mode == "report" {
				if _, err := srv.stateStore.RecordBoundAgentTaskResult(task.TaskID, id, generation,
					running.ExecutionHandle, turn, state.TaskResult{Outcome: state.OutcomeSuccess, Summary: "done"}); err != nil {
					t.Fatal(err)
				}
			} else {
				child := newCleanupTestChild(t, srv.stateStore, running)
				if _, _, err := srv.stateStore.WaitForTasks(id, generation, running.ExecutionHandle,
					[]state.TaskWaitObservation{{TaskID: child.TaskID, AfterRevision: child.Revision}}); err != nil {
					t.Fatal(err)
				}
				if _, err := srv.tasks.CancelTask(t.Context(), child.TaskID, nil); err != nil {
					t.Fatal(err)
				}
			}
			if err := srv.tasks.ReconcileDueTaskCleanup(t.Context()); err != nil {
				t.Fatal(err)
			}
			srv.dispatchTurnEnd(id, generation, "stale-turn")
			busy, err := srv.stateStore.ReadTask(task.TaskID)
			if err != nil || busy.RuntimeClaim != state.ClaimBorrowed || busy.CleanupFailureCount != 0 ||
				busy.CleanupNextRetryAt == nil || !srv.registry.Chat().OwnsWork(id) ||
				busy.ContinuationPending || busy.PendingYield != (mode == "watched_yield") ||
				busy.PendingRelease != (mode == "report") || busy.ResumeNeeded != (mode == "watched_yield") {
				t.Fatalf("borrowed claim or intent changed during its held turn: %+v, %v", busy, err)
			}
			if err := os.WriteFile(hold, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			waitFor(t, func() bool {
				settled, err := srv.stateStore.ReadTask(task.TaskID)
				if err != nil {
					t.Fatal(err)
				}
				if settled.PendingRelease || settled.PendingYield {
					return false
				}
				if settled.RuntimeClaim != "" || settled.ContinuationPending != (mode == "watched_yield") ||
					srv.registry.Generation(id) != generation {
					t.Fatalf("settling borrowed work changed its conversation or continuation: %+v", settled)
				}
				return true
			})
		})
	}
}

// TS-10.R19/R35 (ASW1-9): a delayed turn_end of an older generation, or of an
// older turn of the current generation, cannot settle a release the current
// reporter still owes: its held turn keeps running and the release stays.
func TestStaleTurnEndCannotReleaseCurrentTask(t *testing.T) {
	for _, sameGeneration := range []bool{false, true} {
		name := map[bool]string{false: "old_generation", true: "old_turn_same_generation"}[sameGeneration]
		t.Run(name, func(t *testing.T) {
			srv := testServer(t, true)
			srv.registry.Chat().SetCommand(buildFakeACP(t))
			if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
				t.Fatal(err)
			}
			if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
				t.Fatal(err)
			}
			defer srv.registry.Shutdown(context.Background())
			t.Setenv("FAKEACP_SCENARIO", "hold_turn")
			t.Setenv("FAKEACP_HOLD_FILE", filepath.Join(t.TempDir(), "never-released"))
			task := newLaunchTask(t, srv, "current-report")
			srv.dispatchReadyTasks(context.Background())
			running := waitTaskState(t, srv, task.TaskID, state.TaskRunning)
			id, generation := running.AssignedAgentID, running.AssignedGeneration
			finished, err := srv.stateStore.RecordAgentTaskResult(task.TaskID, id, generation, running.ExecutionHandle,
				state.TaskResult{Outcome: state.OutcomeSuccess, Summary: "tool response still pending"})
			if err != nil || !finished.PendingRelease {
				t.Fatalf("record pending release: %+v, %v", finished, err)
			}
			stale := "old-generation"
			if sameGeneration {
				stale = generation
			}
			srv.dispatchTurnEnd(id, stale, "old-turn")
			if !srv.registry.Owns(id) {
				t.Fatalf("stale turn_end stopped generation %q while its turn was running", generation)
			}
			if after, err := srv.stateStore.ReadTask(task.TaskID); err != nil || !after.PendingRelease {
				t.Fatalf("stale turn_end settled the current release: %+v, %v", after, err)
			}
		})
	}
}
