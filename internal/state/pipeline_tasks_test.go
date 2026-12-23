package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCreatePipelineStageTaskIsIdempotentAndRetainsLineage(t *testing.T) {
	st, _ := newTestStore(t)
	runID, err := st.NewPipelineRunID()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, _, err := st.CreatePipelineRun(CreatePipelineRunParams{Run: PipelineRunRecord{
		RunID: runID, TemplateID: "quality", TemplateSnapshot: json.RawMessage(`{"version":2}`),
		DisplayName: "Quality", Project: "proj", Goal: "ship", Inputs: json.RawMessage(`{}`), Assignments: json.RawMessage(`{}`),
		State: "queued", Revision: 1, CurrentStageID: "implement", CreatedAt: now, UpdatedAt: now,
	}, RequestID: "stage-task-test", RequestHash: "hash"}); err != nil {
		t.Fatalf("CreatePipelineRun: %v", err)
	}
	taskID, err := st.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	p := CreatePipelineStageTaskParams{RunID: runID, ExpectedRevision: 1, StageIndex: 0, AttemptNumber: 1, StageID: "implement", AssignmentDigest: "digest", Task: Task{
		TaskID: taskID, Project: "proj", DisplayName: "Implement", Instruction: "implement", TargetKind: TargetLaunch,
		Role: "orchestrator", Backend: "claude", Model: "sonnet", CreatedByKind: "pipeline",
	}}
	stage, task, replay, err := st.CreatePipelineStageTask(p)
	if err != nil || replay {
		t.Fatalf("CreatePipelineStageTask = %#v %#v replay=%v err=%v", stage, task, replay, err)
	}
	if task.State != TaskReady || stage.TaskID != taskID || stage.State != "open" {
		t.Fatalf("stage/task = %#v %#v", stage, task)
	}
	lineage, err := st.ReadTaskLineage(taskID)
	if err != nil || lineage.PipelineRunID != runID || lineage.PipelineStageID != "implement" {
		t.Fatalf("lineage = %#v, %v", lineage, err)
	}
	// A control replay supplies the run's new revision but must still find the
	// unique task rather than inserting a second owner.
	p.ExpectedRevision = 2
	stage2, task2, replay, err := st.CreatePipelineStageTask(p)
	if err != nil || !replay || stage2.TaskID != taskID || task2.TaskID != taskID {
		t.Fatalf("replay = %#v %#v %v %v", stage2, task2, replay, err)
	}
	var count int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM pipeline_stage_tasks WHERE run_id = ?`, runID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("stage count = %d, %v", count, err)
	}
}

// TS-09.R53 — retained holds and terminal runs cannot consume a bounded
// recovery batch ahead of a later eligible completed synthesis.
func TestPendingRoomOutputSweepSkipsMoreThanOneBatchOfIneligibleRows(t *testing.T) {
	st, _ := newTestStore(t)
	stamp := formatTime(time.Now().UTC())
	for i := 0; i < 130; i++ {
		runID, taskID, roomID := fmt.Sprintf("run_%03d", i), fmt.Sprintf("task_%03d", i), fmt.Sprintf("room_%03d", i)
		stateName, pending := "paused", "accept_room_output"
		if i >= 65 && i < 129 {
			stateName, pending = "stopped", ""
		} else if i == 129 {
			stateName, pending = "running", "accept_room_output"
		}
		if _, err := st.DB().Exec(`INSERT INTO pipeline_runs(run_id, template_id, display_name, project, goal, state, pending_action, created_at, updated_at) VALUES (?, 't', 'run', 'proj', 'goal', ?, ?, ?, ?)`, runID, stateName, pending, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB().Exec(`INSERT INTO tasks(task_id, project, display_name, instruction, target_kind, state, created_by_kind, created_at, updated_at) VALUES (?, 'proj', 'room', 'room', 'launch', 'ready', 'pipeline', ?, ?)`, taskID, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB().Exec(`INSERT INTO think_tanks(room_id, command_id, goal, origin_project, openings, phase, control, judge_status, created_at, updated_at, pipeline_run_id, pipeline_task_id) VALUES (?, ?, 'goal', 'proj', 0, 'ended', 'running', 'completed', ?, ?, ?, ?)`, roomID, roomID, stamp, stamp, runID, taskID); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB().Exec(`INSERT INTO pipeline_stage_tasks(run_id, stage_index, attempt_number, stage_id, task_id, created_at, execution_kind, room_id) VALUES (?, 0, 1, 'room', ?, ?, 'think_tank', ?)`, runID, taskID, stamp, roomID); err != nil {
			t.Fatal(err)
		}
	}
	stages, err := st.PendingThinkTankStageOutputs(64)
	if err != nil || len(stages) != 1 || stages[0].RunID != "run_129" {
		t.Fatalf("eligible output starved after retained batches: stages=%+v err=%v", stages, err)
	}
}

// FS-14.A52 / TS-09.R56 — prospective output validation accounts for JSON
// escaping and the total of all later room inputs before a producer commits.
func TestProspectiveRoomContextRejectsEscapedAndCumulativeOutput(t *testing.T) {
	st, _ := newTestStore(t)
	runID, _ := st.NewPipelineRunID()
	now := time.Now().UTC()
	template := json.RawMessage(`{"version":2,"stages":[{"id":"draft","title":"Draft","objective":"draft","outputs":[{"name":"draft","value":"draft"}]},{"id":"room","title":"Room","objective":"choose","coordination":"think_tank","inputs":[{"name":"a","value":"draft"},{"name":"b","value":"other"}],"outputs":[{"name":"answer","value":"answer"}]}]}`)
	if _, _, err := st.CreatePipelineRun(CreatePipelineRunParams{Run: PipelineRunRecord{
		RunID: runID, TemplateID: "overflow", TemplateSnapshot: template, DisplayName: "Overflow", Project: "p", Goal: "g",
		Inputs: json.RawMessage(`{"other":""}`), Assignments: json.RawMessage(`{}`), State: "running", Revision: 1,
		CurrentStageID: "draft", CreatedAt: now, UpdatedAt: now,
	}, RequestID: "overflow", RequestHash: "overflow"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`INSERT INTO pipeline_values(run_id, name, value, source_kind, updated_at) VALUES (?, 'other', ?, 'run_input', ?)`, runID, strings.Repeat("x", 100000), formatTime(now)); err != nil {
		t.Fatal(err)
	}
	tx, err := st.DB().Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	tooLarge := strings.Repeat("<", 44000)
	err = validateDestinationTx(tx, runID, string(template), "room", map[string]string{"draft": "draft"}, map[string]string{"draft": tooLarge})
	if !errors.Is(err, ErrThinkTankOutputRefused) {
		t.Fatalf("escaped/cumulative context error = %v, want ErrThinkTankOutputRefused", err)
	}
}

func TestOrdinaryProducerOverflowStaysUnaccepted(t *testing.T) {
	st, _ := newTestStore(t)
	runID, _ := st.NewPipelineRunID()
	taskID, _ := st.NewTaskID()
	now := time.Now().UTC()
	template := json.RawMessage(`{"version":2,"stages":[{"id":"draft","title":"Draft","objective":"draft","outputs":[{"name":"draft","value":"draft"}]},{"id":"room","title":"Room","objective":"choose","coordination":"think_tank","inputs":[{"name":"draft","value":"draft"}],"outputs":[{"name":"answer","value":"answer"}]}]}`)
	_, _, err := st.CreatePipelineRun(CreatePipelineRunParams{Run: PipelineRunRecord{
		RunID: runID, TemplateID: "overflow-ordinary", TemplateSnapshot: template, DisplayName: "Overflow", Project: "p", Goal: "g",
		Inputs: json.RawMessage(`{}`), Assignments: json.RawMessage(`{}`), State: "queued", Revision: 1, CurrentStageID: "draft", CreatedAt: now, UpdatedAt: now,
	}, RequestID: "ordinary-overflow", RequestHash: "ordinary-overflow", InitialStageTask: &CreatePipelineStageTaskParams{
		RunID: runID, ExpectedRevision: 1, StageIndex: 0, AttemptNumber: 1, StageID: "draft", OutputValues: map[string]string{"draft": "draft"}, Task: Task{
			TaskID: taskID, Project: "p", DisplayName: "Draft", Instruction: "draft", TargetKind: TargetLaunch, Role: "orchestrator", CreatedByKind: "pipeline",
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`UPDATE tasks SET state = ?, assigned_agent_id = 'owner', assigned_generation = 'gen', execution_handle = 'handle' WHERE task_id = ?`, TaskRunning, taskID); err != nil {
		t.Fatal(err)
	}
	run, err := st.ReadPipelineRun(runID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.AcceptPipelineStageTaskResult(taskID, "owner", "gen", "handle", run.Revision, TaskResult{
		Outcome: OutcomeSuccess, Summary: "done", Outputs: map[string]string{"draft": strings.Repeat("<", 44000)},
	})
	if !errors.Is(err, ErrThinkTankOutputRefused) {
		t.Fatalf("ordinary overflow error = %v, want ErrThinkTankOutputRefused", err)
	}
	task, err := st.ReadTask(taskID)
	if err != nil || task.State != TaskRunning || task.Outcome != "" || len(task.Outputs) != 0 {
		t.Fatalf("ordinary producer mutated after refusal: task=%+v err=%v", task, err)
	}
	values, err := st.ListPipelineValues(runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range values {
		if value.Name == "draft" {
			t.Fatalf("ordinary producer value persisted: %+v", values)
		}
	}
}

func TestAgentCreatedWorkInheritsStageLineageAndClosureFence(t *testing.T) {
	st, _ := newTestStore(t)
	runID, _ := st.NewPipelineRunID()
	now := time.Now().UTC()
	stageTaskID, _ := st.NewTaskID()
	_, _, err := st.CreatePipelineRun(CreatePipelineRunParams{Run: PipelineRunRecord{
		RunID: runID, TemplateID: "quality", TemplateSnapshot: json.RawMessage(`{"version":2}`),
		DisplayName: "Quality", Project: "proj", Goal: "ship", Inputs: json.RawMessage(`{}`), Assignments: json.RawMessage(`{}`),
		State: "queued", Revision: 1, PendingAction: "dispatch_stage_task", CurrentStageID: "implement", CreatedAt: now, UpdatedAt: now,
	}, RequestID: "lineage-test", RequestHash: "hash", InitialStageTask: &CreatePipelineStageTaskParams{
		RunID: runID, ExpectedRevision: 1, StageIndex: 0, AttemptNumber: 1, StageID: "implement", Task: Task{
			TaskID: stageTaskID, Project: "proj", DisplayName: "Implement", Instruction: "implement", TargetKind: TargetLaunch, Role: "orchestrator", CreatedByKind: "pipeline",
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`UPDATE tasks SET state = ?, assigned_agent_id = 'owner', assigned_generation = 'gen' WHERE task_id = ?`, TaskRunning, stageTaskID); err != nil {
		t.Fatal(err)
	}
	childID, _ := st.NewTaskID()
	child, err := st.CreateTaskWithAttachments(Task{TaskID: childID, Project: "proj", DisplayName: "Child", Instruction: "work", TargetKind: TargetLaunch, Role: "worker", CreatedByKind: "agent", CreatedByAgentID: "owner", CreatedByGeneration: "gen"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	lineage, err := st.ReadTaskLineage(child.TaskID)
	if err != nil || lineage.ParentTaskID != stageTaskID || lineage.PipelineRunID != runID || lineage.PipelineStageID != "implement" {
		t.Fatalf("lineage = %#v, err=%v", lineage, err)
	}
	if _, err := st.DB().Exec(`UPDATE pipeline_stage_tasks SET state='closing', closure_revision=2 WHERE task_id=?`, stageTaskID); err != nil {
		t.Fatal(err)
	}
	blockedID, _ := st.NewTaskID()
	_, err = st.CreateTaskWithAttachments(Task{TaskID: blockedID, Project: "proj", DisplayName: "Too late", Instruction: "work", TargetKind: TargetLaunch, Role: "worker", CreatedByKind: "agent", CreatedByAgentID: "owner", CreatedByGeneration: "gen"}, nil, "")
	if !errors.Is(err, ErrTaskRunClosed) {
		t.Fatalf("closed-stage create error = %v", err)
	}
}

// FS-16.R48 / TS-10.R38 — a room turn, including the judge, owns delegated
// tasks only while its captured generation and turn are current. A later
// private turn under the same generation cannot inherit stale room lineage.
func TestRoomTurnCreatedWorkInheritsStageLineageOnlyDuringTurn(t *testing.T) {
	st, _ := newTestStore(t)
	runID, _ := st.NewPipelineRunID()
	stageTaskID, _ := st.NewTaskID()
	now := time.Now().UTC()
	if _, _, err := st.CreatePipelineRun(CreatePipelineRunParams{Run: PipelineRunRecord{
		RunID: runID, TemplateID: "room", TemplateSnapshot: json.RawMessage(`{"version":2}`),
		DisplayName: "Room", Project: "proj", Goal: "discuss", Inputs: json.RawMessage(`{}`), Assignments: json.RawMessage(`{}`),
		State: "running", Revision: 1, CurrentStageID: "debate", CreatedAt: now, UpdatedAt: now,
	}, RequestID: "room-lineage", RequestHash: "hash", InitialStageTask: &CreatePipelineStageTaskParams{
		RunID: runID, ExpectedRevision: 1, StageIndex: 0, AttemptNumber: 1, StageID: "debate",
		Task: Task{TaskID: stageTaskID, Project: "proj", DisplayName: "Debate", Instruction: "discuss", TargetKind: TargetLaunch, Role: "worker", CreatedByKind: "pipeline"},
	}}); err != nil {
		t.Fatal(err)
	}
	roomID := "room_lineage"
	if _, err := st.DB().Exec(`INSERT INTO think_tanks(room_id, command_id, goal, origin_project, openings, phase, control, created_at, updated_at, pipeline_run_id, pipeline_stage_id, pipeline_task_id) VALUES (?, ?, 'discuss', 'proj', 0, 'discussion', 'running', ?, ?, ?, 'debate', ?)`, roomID, roomID, formatTime(now), formatTime(now), runID, stageTaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`UPDATE pipeline_stage_tasks SET execution_kind = 'think_tank', room_id = ? WHERE task_id = ?`, roomID, stageTaskID); err != nil {
		t.Fatal(err)
	}
	create := func(agent, generation, turn, id string) Task {
		t.Helper()
		created, err := st.CreateTaskWithAttachments(Task{TaskID: id, Project: "proj", DisplayName: "Delegated", Instruction: "work", TargetKind: TargetLaunch, Role: "worker", CreatedByKind: "agent", CreatedByAgentID: agent, CreatedByGeneration: generation}, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		return created
	}
	for _, actor := range []struct{ agent, turn, kind string }{{"participant", "t1", "discussion"}, {"judge", "t2", "judge"}} {
		if _, err := st.DB().Exec(`INSERT INTO think_tank_attempts(attempt_id, room_id, agent_id, turn, token, generation, turn_id, head, checkpoint, delivered_to, state, created_at) VALUES (?, ?, ?, ?, ?, 'gen1', ?, 0, 0, 0, 'running', ?)`, "attempt_"+actor.agent, roomID, actor.agent, actor.kind, "token_"+actor.agent, actor.turn, formatTime(now)); err != nil {
			t.Fatal(err)
		}
		if err := st.BeginConversationTurn(actor.agent, actor.turn, TurnOrigin{}); err != nil {
			t.Fatal(err)
		}
		id, _ := st.NewTaskID()
		child := create(actor.agent, "gen1", actor.turn, id)
		lineage, err := st.ReadTaskLineage(child.TaskID)
		if err != nil || lineage.ParentTaskID != stageTaskID || lineage.PipelineRunID != runID {
			t.Fatalf("%s lineage = %+v, err=%v", actor.agent, lineage, err)
		}
		if err := st.BeginConversationTurn(actor.agent, "private", TurnOrigin{}); err != nil {
			t.Fatal(err)
		}
		id, _ = st.NewTaskID()
		private := create(actor.agent, "gen1", "private", id)
		if _, err := st.ReadTaskLineage(private.TaskID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("same-generation private task inherited room lineage: %v", err)
		}
		id, _ = st.NewTaskID()
		private = create(actor.agent, "gen2", "private", id)
		if _, err := st.ReadTaskLineage(private.TaskID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("new-generation private task inherited room lineage: %v", err)
		}
		if _, err := st.DB().Exec(`UPDATE think_tank_attempts SET state = 'failed' WHERE attempt_id = ?`, "attempt_"+actor.agent); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.DB().Exec(`UPDATE pipeline_runs SET state = 'stopping' WHERE run_id = ?`, runID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`UPDATE think_tank_attempts SET state = 'running' WHERE attempt_id = 'attempt_judge'`); err != nil {
		t.Fatal(err)
	}
	if err := st.BeginConversationTurn("judge", "t2", TurnOrigin{}); err != nil {
		t.Fatal(err)
	}
	id, _ := st.NewTaskID()
	_, err := st.CreateTaskWithAttachments(Task{TaskID: id, Project: "proj", DisplayName: "Too late", Instruction: "work", TargetKind: TargetLaunch, Role: "worker", CreatedByKind: "agent", CreatedByAgentID: "judge", CreatedByGeneration: "gen1"}, nil, "")
	if !errors.Is(err, ErrTaskRunClosed) {
		t.Fatalf("post-Stop create = %v, want closed run", err)
	}
}

// TS-09.R40, TS-10.R28/R31 — agent plus generation does not identify one
// execution: a borrowed runtime can be re-borrowed under the same generation, so
// a stale handle from an earlier assignment could land on the current stage
// task. A standing yield intent is refused for the same transaction, because the
// owner already asked to release this execution to watch child work. Neither
// refusal may leave a partial task result or move the run.
func TestAcceptPipelineStageTaskResultFencesHandleAndYield(t *testing.T) {
	st, _ := newTestStore(t)
	runID, _ := st.NewPipelineRunID()
	now := time.Now().UTC()
	stageTaskID, _ := st.NewTaskID()
	if _, _, err := st.CreatePipelineRun(CreatePipelineRunParams{Run: PipelineRunRecord{
		RunID: runID, TemplateID: "quality", TemplateSnapshot: json.RawMessage(`{"version":2}`),
		DisplayName: "Quality", Project: "proj", Goal: "ship", Inputs: json.RawMessage(`{}`), Assignments: json.RawMessage(`{}`),
		State: "queued", Revision: 1, PendingAction: "dispatch_stage_task", CurrentStageID: "implement", CreatedAt: now, UpdatedAt: now,
	}, RequestID: "handle-fence", RequestHash: "hash", InitialStageTask: &CreatePipelineStageTaskParams{
		RunID: runID, ExpectedRevision: 1, StageIndex: 0, AttemptNumber: 1, StageID: "implement", Task: Task{
			TaskID: stageTaskID, Project: "proj", DisplayName: "Implement", Instruction: "implement", TargetKind: TargetLaunch, Role: "orchestrator", CreatedByKind: "pipeline",
		},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`UPDATE tasks SET state = ?, assigned_agent_id = 'owner', assigned_generation = 'gen', execution_handle = 'ta_current' WHERE task_id = ?`, TaskRunning, stageTaskID); err != nil {
		t.Fatal(err)
	}
	run, err := st.ReadPipelineRun(runID)
	if err != nil {
		t.Fatal(err)
	}
	result := TaskResult{Outcome: OutcomeSuccess, Summary: "done"}

	assertUntouched := func(t *testing.T, what string) {
		t.Helper()
		task, err := st.ReadTask(stageTaskID)
		if err != nil {
			t.Fatal(err)
		}
		if task.State != TaskRunning || task.Outcome != "" || task.PendingRelease {
			t.Fatalf("%s mutated the task result: %#v", what, task)
		}
		after, err := st.ReadPipelineRun(runID)
		if err != nil {
			t.Fatal(err)
		}
		if after.Revision != run.Revision || after.State != run.State {
			t.Fatalf("%s moved the run: %#v", what, after)
		}
	}

	if _, err := st.AcceptPipelineStageTaskResult(stageTaskID, "owner", "gen", "", run.Revision, result); !errors.Is(err, ErrPipelineStageConflict) {
		t.Fatalf("missing handle error = %v, want ErrPipelineStageConflict", err)
	}
	assertUntouched(t, "a stage report without an execution handle")

	if _, err := st.AcceptPipelineStageTaskResult(stageTaskID, "owner", "gen", "ta_previous", run.Revision, result); !errors.Is(err, ErrPipelineStageConflict) {
		t.Fatalf("stale handle error = %v, want ErrPipelineStageConflict", err)
	}
	assertUntouched(t, "a stage report carrying a stale execution handle")

	// A report with otherwise valid authority but a stale run snapshot must
	// tell the caller to refresh and retry, without advancing the current run.
	var refusal *StageResultRefusal
	if _, err := st.AcceptPipelineStageTaskResult(stageTaskID, "owner", "gen", "ta_current", run.Revision-1, result); !errors.As(err, &refusal) ||
		refusal.Code != "stage_run_changed" || !strings.Contains(refusal.Message, "retry if this execution is still current") {
		t.Fatalf("stale revision error = %v, want retry guidance", err)
	}
	assertUntouched(t, "a stage report carrying a stale run revision")

	// The owner registers a wait in the same turn, then reports: yield and
	// release intents must never both stand on one task.
	if _, _, err := st.WaitForTasks("owner", "gen", "ta_current", []TaskWaitObservation{{TaskID: "tk_missing"}}); !errors.Is(err, ErrTaskWaitScope) {
		t.Fatalf("wait on unreadable source = %v", err)
	}
	if _, err := st.DB().Exec(`UPDATE tasks SET pending_yield = 1 WHERE task_id = ?`, stageTaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AcceptPipelineStageTaskResult(stageTaskID, "owner", "gen", "ta_current", run.Revision, result); !errors.Is(err, ErrPipelineStageConflict) {
		t.Fatalf("wait-then-report error = %v, want ErrPipelineStageConflict", err)
	}
	assertUntouched(t, "a stage report from an execution that is yielding")

	// The matching handle on a settled execution is still accepted.
	if _, err := st.DB().Exec(`UPDATE tasks SET pending_yield = 0 WHERE task_id = ?`, stageTaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AcceptPipelineStageTaskResult(stageTaskID, "owner", "gen", "ta_current", run.Revision, completeDecision(result)); err != nil {
		t.Fatalf("AcceptPipelineStageTaskResult with the current handle: %v", err)
	}
	accepted, err := st.ReadTask(stageTaskID)
	if err != nil || accepted.Outcome != OutcomeSuccess || !accepted.PendingRelease {
		t.Fatalf("accepted task = %#v, %v", accepted, err)
	}
}

// TS-09.R37/R39/R41/R49, FS-14.R73 — a standing stage owner must be able to
// read, watch and manage the work its stage owns, including a host-created
// coordinator it did not create and retained predecessor work it inherits on
// replacement. Creator-only authority refused exactly that workflow. Authority
// follows the live stage binding; creation history is never rewritten and an
// unrelated caller still matches nothing.
func TestStandingOwnerManagesRunWorkItDidNotCreate(t *testing.T) {
	st, _ := newTestStore(t)
	runID, _ := st.NewPipelineRunID()
	now := time.Now().UTC()
	stageTaskID, _ := st.NewTaskID()
	if _, _, err := st.CreatePipelineRun(CreatePipelineRunParams{Run: PipelineRunRecord{
		RunID: runID, TemplateID: "quality", TemplateSnapshot: json.RawMessage(`{"version":2}`),
		DisplayName: "Quality", Project: "proj", Goal: "ship", Inputs: json.RawMessage(`{}`), Assignments: json.RawMessage(`{}`),
		State: "queued", Revision: 1, PendingAction: "dispatch_stage_task", CurrentStageID: "implement", CreatedAt: now, UpdatedAt: now,
	}, RequestID: "managed-authority", RequestHash: "hash", InitialStageTask: &CreatePipelineStageTaskParams{
		RunID: runID, ExpectedRevision: 1, StageIndex: 0, AttemptNumber: 1, StageID: "implement", Task: Task{
			TaskID: stageTaskID, Project: "proj", DisplayName: "Implement", Instruction: "implement", TargetKind: TargetLaunch, Role: "orchestrator", CreatedByKind: "pipeline",
		},
		Coordinator: &Task{TaskID: "tk_coord", Project: "proj", DisplayName: "Implement coordinator", Instruction: "coordinate", TargetKind: TargetLaunch, Role: "implementer", CreatedByKind: "pipeline_coordinator"},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`UPDATE tasks SET state = ?, assigned_agent_id = 'owner', assigned_generation = 'gen', execution_handle = 'ta_1' WHERE task_id = ?`, TaskRunning, stageTaskID); err != nil {
		t.Fatal(err)
	}
	if err := st.BindPipelineStageTaskStandingAgent(stageTaskID, "owner"); err != nil {
		t.Fatal(err)
	}

	mustManage := func(t *testing.T, agentID, taskID string, want bool) {
		t.Helper()
		got, err := st.AgentManagesPipelineWork(agentID, taskID)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("AgentManagesPipelineWork(%q, %q) = %v, want %v", agentID, taskID, got, want)
		}
	}
	mustManage(t, "owner", "tk_coord", true)
	mustManage(t, "stranger", "tk_coord", false)
	// The stage task itself mutates only through the pipeline controller.
	mustManage(t, "owner", stageTaskID, false)

	// The owner waits on the managed child it never created.
	child, err := st.ReadTask("tk_coord")
	if err != nil {
		t.Fatal(err)
	}
	if _, task, err := st.WaitForTasks("owner", "gen", "ta_1", []TaskWaitObservation{{TaskID: "tk_coord", AfterRevision: child.Revision}}); err != nil || !task.PendingYield {
		t.Fatalf("WaitForTasks on the managed child = %#v, %v", task, err)
	}
	// Work in the same project that this run does not own stays out of scope.
	outsideID, _ := st.NewTaskID()
	if _, err := st.CreateTaskWithAttachments(Task{TaskID: outsideID, Project: "proj", DisplayName: "Outside", Instruction: "unrelated", TargetKind: TargetLaunch, Role: "worker", CreatedByKind: "agent", CreatedByAgentID: "stranger", CreatedByGeneration: "g"}, nil, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.WaitForTasks("owner", "gen", "ta_1", []TaskWaitObservation{{TaskID: outsideID}}); !errors.Is(err, ErrTaskWaitScope) {
		t.Fatalf("wait on unrelated work = %v, want ErrTaskWaitScope", err)
	}

	// A replacement standing owner inherits that same authority, and the
	// predecessor loses it, without any creator column being rewritten.
	replacementID, _ := st.NewTaskID()
	if _, err := st.DB().Exec(`UPDATE pipeline_stage_tasks SET state = 'replaced' WHERE task_id = ?`, stageTaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`
INSERT INTO tasks(task_id, project, display_name, instruction, target_kind, state, created_by_kind, assigned_agent_id, created_at, updated_at)
VALUES (?, 'proj', 'Implement', 'implement', 'launch', ?, 'pipeline', 'new-owner', ?, ?)`,
		replacementID, TaskRunning, formatTime(now), formatTime(now)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`
INSERT INTO pipeline_stage_tasks(run_id, stage_index, attempt_number, stage_id, task_id, standing_agent_id, state, created_at, visit_sequence)
VALUES (?, 0, 2, 'implement', ?, 'new-owner', 'open', ?, 2)`, runID, replacementID, formatTime(now)); err != nil {
		t.Fatal(err)
	}
	mustManage(t, "new-owner", "tk_coord", true)
	mustManage(t, "owner", "tk_coord", false)
	coordinator, err := st.ReadTask("tk_coord")
	if err != nil || coordinator.CreatedByKind != "pipeline_coordinator" || coordinator.CreatedByAgentID != "" {
		t.Fatalf("coordinator provenance = %#v, %v; want immutable creation history", coordinator, err)
	}
}

// TS-09.R42, TS-10.R29/R32, INV §2/§5/§15 — creation was the only writer that
// checked inherited closure, so work that was already ready, a watch that fired
// later, a retry, a re-arm, and a report that arrived after Stop all escaped it.
// A report was the worst: the caller reads the run revision itself, so a report
// after Stop carried the *new* revision and overwrote `stopping` with
// `finishing`, un-stopping the run before cancellation reached its task.
func TestClosedRunFencesEveryTaskWriter(t *testing.T) {
	st, _ := newTestStore(t)
	runID, _ := st.NewPipelineRunID()
	now := time.Now().UTC()
	stageTaskID, _ := st.NewTaskID()
	if _, _, err := st.CreatePipelineRun(CreatePipelineRunParams{Run: PipelineRunRecord{
		RunID: runID, TemplateID: "quality", TemplateSnapshot: json.RawMessage(`{"version":2}`),
		DisplayName: "Quality", Project: "proj", Goal: "ship", Inputs: json.RawMessage(`{}`), Assignments: json.RawMessage(`{}`),
		State: "queued", Revision: 1, PendingAction: "dispatch_stage_task", CurrentStageID: "implement", CreatedAt: now, UpdatedAt: now,
	}, RequestID: "closure-fence", RequestHash: "hash", InitialStageTask: &CreatePipelineStageTaskParams{
		RunID: runID, ExpectedRevision: 1, StageIndex: 0, AttemptNumber: 1, StageID: "implement", Task: Task{
			TaskID: stageTaskID, Project: "proj", DisplayName: "Implement", Instruction: "implement", TargetKind: TargetLaunch, Role: "orchestrator", CreatedByKind: "pipeline",
		},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`UPDATE tasks SET state = ?, assigned_agent_id = 'owner', assigned_generation = 'gen', execution_handle = 'ta_1' WHERE task_id = ?`, TaskRunning, stageTaskID); err != nil {
		t.Fatal(err)
	}
	// One child already ready to start, one settled waiter watching it.
	readyID, _ := st.NewTaskID()
	if _, err := st.CreateTaskWithAttachments(Task{TaskID: readyID, Project: "proj", DisplayName: "Ready child", Instruction: "work", TargetKind: TargetLaunch, Role: "worker", CreatedByKind: "agent", CreatedByAgentID: "owner", CreatedByGeneration: "gen"}, nil, ""); err != nil {
		t.Fatal(err)
	}
	waiterID, _ := st.NewTaskID()
	if _, err := st.CreateTaskWithAttachments(Task{TaskID: waiterID, Project: "proj", DisplayName: "Waiter", Instruction: "watch", TargetKind: TargetLaunch, Role: "worker", CreatedByKind: "agent", CreatedByAgentID: "owner", CreatedByGeneration: "gen"}, nil, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`UPDATE tasks SET state = ? WHERE task_id = ?`, TaskWaiting, waiterID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`INSERT INTO task_waits(waiting_task_id, wait_version, source_task_id, after_revision) VALUES (?, 1, ?, 0)`, waiterID, readyID); err != nil {
		t.Fatal(err)
	}

	// A person stops the run. Nothing below may escape that fence.
	run, err := st.ReadPipelineRun(runID)
	if err != nil {
		t.Fatal(err)
	}
	stopping, err := st.UpdatePipelineRunCAS(runID, run.Revision, PipelineRunUpdate{
		State: "stopping", PendingAction: "cleanup_run", CurrentStageID: run.CurrentStageID,
	})
	if err != nil {
		t.Fatal(err)
	}

	// The report race: the reporter reads the revision Stop just committed.
	if _, err := st.AcceptPipelineStageTaskResult(stageTaskID, "owner", "gen", "ta_1", stopping.Revision,
		TaskResult{Outcome: OutcomeSuccess, Summary: "done"}); !errors.Is(err, ErrPipelineStageConflict) {
		t.Fatalf("report after Stop = %v, want ErrPipelineStageConflict", err)
	}
	stillStopping, err := st.ReadPipelineRun(runID)
	if err != nil {
		t.Fatal(err)
	}
	if stillStopping.State != "stopping" || stillStopping.PendingAction != "cleanup_run" {
		t.Fatalf("a post-Stop report un-stopped the run: %#v", stillStopping)
	}

	// Admission of work that was already ready.
	if _, ok, _, err := st.AdmitReadyTask(readyID, TaskReservation{AttemptID: "ta_x", AgentID: "a_new", Generation: "ta_x", Claim: ClaimCreated}, 8); err != nil || ok {
		t.Fatalf("admitted a ready child of a stopped run: ok=%v err=%v", ok, err)
	}

	// A watched change firing after the stop.
	if changed, err := st.NotifyTaskWaiters(readyID); err != nil || len(changed) != 0 {
		t.Fatalf("woke a waiter under a stopped run: %+v, %v", changed, err)
	}
	waiter, err := st.ReadTask(waiterID)
	if err != nil || waiter.State != TaskWaiting {
		t.Fatalf("waiter = %#v, %v; want it left waiting", waiter, err)
	}

	// Retry and re-arm of parked work under the same closed run.
	if _, err := st.DB().Exec(`UPDATE tasks SET state = ?, attention_reason = 'stopped' WHERE task_id = ?`, TaskInterrupted, readyID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RetryTask(readyID); !errors.Is(err, ErrTaskRunClosed) {
		t.Fatalf("retry under a stopped run = %v, want ErrTaskRunClosed", err)
	}
	if _, err := st.DB().Exec(`UPDATE tasks SET state = ? WHERE task_id = ?`, TaskArmed, readyID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RearmTask(readyID, []TaskArm{{Kind: ArmSignal, SignalName: "ready"}}); !errors.Is(err, ErrTaskRunClosed) {
		t.Fatalf("rearm under a stopped run = %v, want ErrTaskRunClosed", err)
	}
}

// TS-09.R40, INV §2/§8 — two successive stage tasks can share an agent and
// generation on a borrowed runtime, so an unordered assignee lookup could return
// an already-closed predecessor and live attention would be dropped. The cursor
// is the newest attempt of the newest stage, and acceptance marks that stage
// `closing` while turn-end release still acts on it, so the cursor is not
// filtered to open stages.
func TestStageCursorLookupsAreOrderedAndNotOpenOnly(t *testing.T) {
	st, _ := newTestStore(t)
	runID, _ := st.NewPipelineRunID()
	now := time.Now().UTC()
	firstID, _ := st.NewTaskID()
	if _, _, err := st.CreatePipelineRun(CreatePipelineRunParams{Run: PipelineRunRecord{
		RunID: runID, TemplateID: "quality", TemplateSnapshot: json.RawMessage(`{"version":2}`),
		DisplayName: "Quality", Project: "proj", Goal: "ship", Inputs: json.RawMessage(`{}`), Assignments: json.RawMessage(`{}`),
		State: "queued", Revision: 1, PendingAction: "dispatch_stage_task", CurrentStageID: "implement", CreatedAt: now, UpdatedAt: now,
	}, RequestID: "cursor-order", RequestHash: "hash", InitialStageTask: &CreatePipelineStageTaskParams{
		RunID: runID, ExpectedRevision: 1, StageIndex: 0, AttemptNumber: 1, StageID: "implement", Task: Task{
			TaskID: firstID, Project: "proj", DisplayName: "Implement", Instruction: "implement", TargetKind: TargetLaunch, Role: "orchestrator", CreatedByKind: "pipeline",
		},
	}}); err != nil {
		t.Fatal(err)
	}
	// The first stage is accepted and closing; its successor borrows the same
	// runtime, so both rows carry the same agent and generation.
	if _, err := st.DB().Exec(`UPDATE pipeline_stage_tasks SET state = 'closing', standing_agent_id = 'owner' WHERE task_id = ?`, firstID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`UPDATE tasks SET state = ?, outcome = ?, assigned_agent_id = 'owner', assigned_generation = 'gen' WHERE task_id = ?`, TaskFinished, OutcomeSuccess, firstID); err != nil {
		t.Fatal(err)
	}
	secondID, _ := st.NewTaskID()
	if _, err := st.DB().Exec(`
INSERT INTO tasks(task_id, project, display_name, instruction, target_kind, state, created_by_kind, assigned_agent_id, assigned_generation, created_at, updated_at)
VALUES (?, 'proj', 'Review', 'review', 'agent', ?, 'pipeline', 'owner', 'gen', ?, ?)`,
		secondID, TaskRunning, formatTime(now), formatTime(now)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`
INSERT INTO pipeline_stage_tasks(run_id, stage_index, attempt_number, stage_id, task_id, standing_agent_id, state, created_at, visit_sequence)
VALUES (?, 1, 1, 'review', ?, 'owner', 'open', ?, 2)`, runID, secondID, formatTime(now)); err != nil {
		t.Fatal(err)
	}

	stage, task, err := st.PipelineStageTaskForAssignee("owner", "gen")
	if err != nil || stage.TaskID != secondID || task.TaskID != secondID {
		t.Fatalf("assignee lookup = %#v / %#v, %v; want the current cursor", stage, task, err)
	}
	latest, err := st.LatestPipelineStageTask(runID)
	if err != nil || latest.TaskID != secondID {
		t.Fatalf("LatestPipelineStageTask = %#v, %v", latest, err)
	}

	// A run whose only stage is closing still has a cursor: turn-end release and
	// progression act on exactly that row.
	if _, err := st.DB().Exec(`DELETE FROM pipeline_stage_tasks WHERE task_id = ?`, secondID); err != nil {
		t.Fatal(err)
	}
	closing, err := st.LatestPipelineStageTask(runID)
	if err != nil || closing.TaskID != firstID || closing.State != "closing" {
		t.Fatalf("closing-stage cursor = %#v, %v; want the closing stage retained", closing, err)
	}
}

// TS-09.R67 — a revisit of an earlier stage is the run's newest visit. The
// cursor, the explicit current task and the timeline follow chronology, and the
// revisit allocates that stage's next attempt without touching earlier results.
func TestRevisitIsTheNewestVisitNotTheHighestStage(t *testing.T) {
	st, _ := newTestStore(t)
	runID, _ := st.NewPipelineRunID()
	now := time.Now().UTC()
	workID, _ := st.NewTaskID()
	if _, _, err := st.CreatePipelineRun(CreatePipelineRunParams{Run: PipelineRunRecord{
		RunID: runID, TemplateID: "wrf", TemplateSnapshot: json.RawMessage(`{"version":2}`),
		DisplayName: "WRF", Project: "proj", Goal: "ship", Inputs: json.RawMessage(`{}`), Assignments: json.RawMessage(`{}`),
		State: "queued", Revision: 1, PendingAction: "dispatch_stage_task", CurrentStageID: "work", CreatedAt: now, UpdatedAt: now,
	}, RequestID: "revisit", RequestHash: "hash", InitialStageTask: &CreatePipelineStageTaskParams{
		RunID: runID, ExpectedRevision: 1, StageIndex: 0, AttemptNumber: 1, StageID: "work",
		Task: Task{TaskID: workID, Project: "proj", DisplayName: "Work", Instruction: "work", TargetKind: TargetLaunch, Role: "orchestrator", CreatedByKind: "pipeline"},
	}}); err != nil {
		t.Fatal(err)
	}
	create := func(index int, stageID string) string {
		t.Helper()
		run, err := st.ReadPipelineRun(runID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB().Exec(`UPDATE pipeline_stage_tasks SET state = 'closed' WHERE run_id = ?`, runID); err != nil {
			t.Fatal(err)
		}
		attempt, err := st.NextPipelineStageAttempt(runID, index)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := st.NewTaskID()
		if _, _, _, err := st.CreatePipelineStageTask(CreatePipelineStageTaskParams{RunID: runID, ExpectedRevision: run.Revision, StageIndex: index, AttemptNumber: attempt, StageID: stageID,
			Task: Task{TaskID: id, Project: "proj", DisplayName: stageID, Instruction: stageID, TargetKind: TargetLaunch, Role: "orchestrator", CreatedByKind: "pipeline"}}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	reviewID := create(1, "review")
	reworkID := create(0, "work")

	latest, err := st.LatestPipelineStageTask(runID)
	if err != nil || latest.TaskID != reworkID || latest.StageIndex != 0 || latest.AttemptNumber != 2 || latest.VisitSequence != 3 {
		t.Fatalf("cursor after revisit = %+v %v, want work attempt 2 at visit 3", latest, err)
	}
	if run, err := st.ReadPipelineRun(runID); err != nil || run.CurrentTaskID != reworkID {
		t.Fatalf("current task = %q %v, want %q", run.CurrentTaskID, err, reworkID)
	}
	stages, err := st.ListPipelineStageTasks(runID)
	if err != nil || len(stages) != 3 || stages[0].TaskID != workID || stages[1].TaskID != reviewID || stages[2].TaskID != reworkID {
		t.Fatalf("timeline = %+v %v, want chronological visits", stages, err)
	}
}

// TS-09.R67 — the forward migration numbers existing visits in their old
// stage/attempt order and records each run's current task without changing
// any identity.
func TestVisitBackfillFollowsStageAttemptOrder(t *testing.T) {
	st, home := newTestStore(t)
	now := formatTime(time.Now().UTC())
	if _, err := st.DB().Exec(`INSERT INTO pipeline_runs(run_id, template_id, template_snapshot_json, display_name, project, goal, inputs_json, assignments_json, state, revision, created_at, updated_at)
VALUES ('pr_old', 't', '{}', 'Old', 'proj', 'g', '{}', '{}', 'paused', 3, ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	for i, row := range []struct {
		index, attempt int
		id             string
	}{{1, 1, "tk_c"}, {0, 2, "tk_b"}, {0, 1, "tk_a"}} {
		if _, err := st.DB().Exec(`INSERT INTO tasks(task_id, project, display_name, instruction, target_kind, state, created_by_kind, created_at, updated_at) VALUES (?, 'proj', 'x', 'x', 'launch', ?, 'pipeline', ?, ?)`, row.id, TaskFinished, now, now); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB().Exec(`INSERT INTO pipeline_stage_tasks(run_id, stage_index, attempt_number, stage_id, task_id, state, created_at, visit_sequence) VALUES ('pr_old', ?, ?, ?, ?, 'closed', ?, ?)`,
			row.index, row.attempt, fmt.Sprintf("s%d", row.index), row.id, now, 100+i); err != nil {
			t.Fatal(err)
		}
	}
	// Return the run to its pre-migration shape and reopen.
	if _, err := st.DB().Exec(`DROP INDEX idx_pipeline_stage_visits;
ALTER TABLE pipeline_stage_tasks DROP COLUMN visit_sequence;
ALTER TABLE pipeline_runs DROP COLUMN current_task_id;
DELETE FROM schema_migrations WHERE version = 66`); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	stages, err := st.ListPipelineStageTasks("pr_old")
	if err != nil || len(stages) != 3 {
		t.Fatalf("stages = %+v %v", stages, err)
	}
	for i, want := range []string{"tk_a", "tk_b", "tk_c"} {
		if stages[i].TaskID != want || stages[i].VisitSequence != i+1 {
			t.Fatalf("visit %d = %+v, want %s", i+1, stages[i], want)
		}
	}
	if run, err := st.ReadPipelineRun("pr_old"); err != nil || run.CurrentTaskID != "tk_c" {
		t.Fatalf("backfilled current task = %q %v", run.CurrentTaskID, err)
	}
}

// INV §2, TS-09.R37 — five statements re-spelled the task persistence shape with
// differing creator and ready-time columns, so any schema or default change had
// to find all of them. One transaction-local insert now serves every pipeline
// construction path while each keeps its own explicit lifecycle and ownership.
func TestPipelineTaskConstructionSharesOnePersistenceShape(t *testing.T) {
	st, _ := newTestStore(t)
	runID, _ := st.NewPipelineRunID()
	now := time.Now().UTC()
	firstID, _ := st.NewTaskID()
	if _, _, err := st.CreatePipelineRun(CreatePipelineRunParams{Run: PipelineRunRecord{
		RunID: runID, TemplateID: "quality", TemplateSnapshot: json.RawMessage(`{"version":2}`),
		DisplayName: "Quality", Project: "proj", Goal: "ship", Inputs: json.RawMessage(`{}`), Assignments: json.RawMessage(`{}`),
		State: "queued", Revision: 1, PendingAction: "dispatch_stage_task", CurrentStageID: "implement", CreatedAt: now, UpdatedAt: now,
	}, RequestID: "construction", RequestHash: "hash", InitialStageTask: &CreatePipelineStageTaskParams{
		RunID: runID, ExpectedRevision: 1, StageIndex: 0, AttemptNumber: 1, StageID: "implement",
		Task: Task{TaskID: firstID, Project: "proj", DisplayName: "Implement", Instruction: "implement",
			TargetKind: TargetLaunch, Role: "orchestrator", Backend: "claude", Model: "sonnet", CreatedByKind: "pipeline"},
		Coordinator: &Task{TaskID: "tk_coord", Project: "proj", DisplayName: "Coordinator", Instruction: "coordinate",
			TargetKind: TargetLaunch, Role: "implementer", Backend: "codex", Model: "gpt", CreatedByKind: "pipeline_coordinator"},
	}}); err != nil {
		t.Fatal(err)
	}
	// A continuation attempt on the same stage, with its own coordinator. The
	// first attempt is closed first, exactly as acceptance closes it.
	if _, err := st.DB().Exec(`UPDATE pipeline_stage_tasks SET state='closing', closure_revision=2 WHERE task_id=?`, firstID); err != nil {
		t.Fatal(err)
	}
	created, err := st.ReadPipelineRun(runID)
	if err != nil {
		t.Fatal(err)
	}
	continuationID, _ := st.NewTaskID()
	if _, _, _, err := st.CreatePipelineStageTask(CreatePipelineStageTaskParams{
		RunID: runID, ExpectedRevision: created.Revision, StageIndex: 0, AttemptNumber: 2, StageID: "implement",
		ParentTaskID: firstID,
		Task: Task{TaskID: continuationID, Project: "proj", DisplayName: "Implement", Instruction: "again",
			TargetKind: TargetLaunch, Role: "orchestrator", Backend: "claude", Model: "sonnet", CreatedByKind: "pipeline"},
		Coordinator: &Task{TaskID: "tk_coord2", Project: "proj", DisplayName: "Coordinator", Instruction: "coordinate",
			TargetKind: TargetLaunch, Role: "implementer", Backend: "codex", Model: "gpt", CreatedByKind: "pipeline_coordinator"},
	}); err != nil {
		t.Fatal(err)
	}
	// A replacement successor, armed until its activation intent is replayed.
	if _, err := st.DB().Exec(`UPDATE tasks SET state = ? WHERE task_id = ?`, TaskInterrupted, continuationID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`UPDATE pipeline_runs SET state = 'paused', pending_action = '' WHERE run_id = ?`, runID); err != nil {
		t.Fatal(err)
	}
	run, err := st.ReadPipelineRun(runID)
	if err != nil {
		t.Fatal(err)
	}
	replacementID, _ := st.NewTaskID()
	if _, err := st.PreparePipelineStageReplacement(CreatePipelineStageTaskParams{
		RunID: runID, ExpectedRevision: run.Revision, StageIndex: 0, AttemptNumber: 3, StageID: "implement",
		ParentTaskID: continuationID,
		Task: Task{TaskID: replacementID, Project: "proj", DisplayName: "Implement", Instruction: "replace",
			TargetKind: TargetLaunch, Role: "orchestrator", Backend: "codex", Model: "gpt", CreatedByKind: "pipeline"},
	}, continuationID); err != nil {
		t.Fatal(err)
	}

	for _, want := range []struct {
		taskID, state, createdBy string
		ready                    bool
	}{
		{firstID, TaskReady, "pipeline", true},
		{"tk_coord", TaskArmed, "pipeline_coordinator", false},
		// Replacement finished this attempt as host-cancelled; its ready time and
		// creation provenance are untouched.
		{continuationID, TaskFinished, "pipeline", true},
		{"tk_coord2", TaskArmed, "pipeline_coordinator", false},
		{replacementID, TaskArmed, "pipeline", false},
	} {
		task, err := st.ReadTask(want.taskID)
		if err != nil {
			t.Fatalf("ReadTask(%s): %v", want.taskID, err)
		}
		if task.State != want.state || task.CreatedByKind != want.createdBy || task.AttentionReason != "" {
			t.Fatalf("%s = %#v", want.taskID, task)
		}
		if (task.ReadyAt != nil) != want.ready {
			t.Fatalf("%s ready_at set = %v, want %v", want.taskID, task.ReadyAt != nil, want.ready)
		}
		if task.Project != "proj" || task.Role == "" || task.Backend == "" || task.Model == "" {
			t.Fatalf("%s lost a persisted column: %#v", want.taskID, task)
		}
	}
}

func TestTaskResultOutputsAreImmutable(t *testing.T) {
	st, _ := newTestStore(t)
	task := newTask(t, st, "proj", "outputs")
	if _, err := st.DB().Exec(`UPDATE tasks SET state = ?, assigned_agent_id = ?, assigned_generation = ? WHERE task_id = ?`, TaskRunning, "a", "g", task.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordAgentTaskResult(task.TaskID, "a", "g", "", TaskResult{Outcome: OutcomeSuccess, Summary: "done", Outputs: map[string]string{"artifact": "ok"}}); err != nil {
		t.Fatalf("RecordAgentTaskResult: %v", err)
	}
	outputs, err := st.ReadTaskResultOutputs(task.TaskID)
	if err != nil || outputs["artifact"] != "ok" {
		t.Fatalf("outputs = %#v, %v", outputs, err)
	}
}

// TS-10.R33, INV §16 — named outputs keep the per-value rune limit and the
// encoded aggregate bound on ordinary and stage reports alike; a refusal finishes
// nothing and persists no output.
func TestTaskResultOutputsAreBounded(t *testing.T) {
	st, _ := newTestStore(t)
	report := func(t *testing.T, name string, outputs map[string]string) (Task, error) {
		t.Helper()
		task := newTask(t, st, "proj", name)
		// One agent holds one running assignment, so each report has its own.
		if _, err := st.DB().Exec(`UPDATE tasks SET state = ?, assigned_agent_id = ?, assigned_generation = 'g' WHERE task_id = ?`, TaskRunning, name, task.TaskID); err != nil {
			t.Fatal(err)
		}
		_, err := st.RecordAgentTaskResult(task.TaskID, name, "g", "", TaskResult{Outcome: OutcomeSuccess, Summary: "done", Outputs: outputs})
		after, readErr := st.ReadTask(task.TaskID)
		if readErr != nil {
			t.Fatal(readErr)
		}
		return after, err
	}
	refused := func(t *testing.T, what string, task Task, err error) {
		t.Helper()
		if !errors.Is(err, ErrInvalidReportFields) {
			t.Fatalf("%s error = %v, want ErrInvalidReportFields", what, err)
		}
		if task.State != TaskRunning || task.Outcome != "" || len(task.Outputs) != 0 {
			t.Fatalf("%s mutated the task: %+v", what, task)
		}
	}

	// Runes, not bytes: 64,000 two-byte runes is the exact legal value.
	if task, err := report(t, "exact", map[string]string{"artifact": strings.Repeat("é", MaxStageValueRunes)}); err != nil || task.State != TaskFinished {
		t.Fatalf("exact-limit value: task=%s err=%v", task.State, err)
	}
	task, err := report(t, "over", map[string]string{"artifact": strings.Repeat("x", MaxStageValueRunes+1)})
	refused(t, "a value one rune over", task, err)
	// Three individually legal values: 150,000 raw bytes, but quotes double
	// under JSON encoding, so the encoded result exceeds 256 KiB.
	quoted := strings.Repeat(`"`, 50000)
	task, err = report(t, "aggregate", map[string]string{"a": quoted, "b": quoted, "c": quoted})
	refused(t, "an oversized encoded aggregate", task, err)

	// The stage report shares the same bound.
	runID, _ := st.NewPipelineRunID()
	stageTaskID, _ := st.NewTaskID()
	now := time.Now().UTC()
	if _, _, err := st.CreatePipelineRun(CreatePipelineRunParams{Run: PipelineRunRecord{
		RunID: runID, TemplateID: "bounded", TemplateSnapshot: json.RawMessage(`{"version":2,"stages":[{"id":"draft","title":"Draft","objective":"draft","outputs":[{"name":"draft","value":"draft"}]}]}`),
		DisplayName: "Bounded", Project: "proj", Goal: "g", Inputs: json.RawMessage(`{}`), Assignments: json.RawMessage(`{}`),
		State: "queued", Revision: 1, CurrentStageID: "draft", CreatedAt: now, UpdatedAt: now,
	}, RequestID: "bounded", RequestHash: "bounded", InitialStageTask: &CreatePipelineStageTaskParams{
		RunID: runID, ExpectedRevision: 1, StageIndex: 0, AttemptNumber: 1, StageID: "draft", OutputValues: map[string]string{"draft": "draft"}, Task: Task{
			TaskID: stageTaskID, Project: "proj", DisplayName: "Draft", Instruction: "draft", TargetKind: TargetLaunch, Role: "orchestrator", CreatedByKind: "pipeline",
		},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`UPDATE tasks SET state = ?, assigned_agent_id = 'owner', assigned_generation = 'gen', execution_handle = 'handle' WHERE task_id = ?`, TaskRunning, stageTaskID); err != nil {
		t.Fatal(err)
	}
	run, err := st.ReadPipelineRun(runID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.AcceptPipelineStageTaskResult(stageTaskID, "owner", "gen", "handle", run.Revision, TaskResult{
		Outcome: OutcomeSuccess, Summary: "done", Outputs: map[string]string{"draft": strings.Repeat("x", MaxStageValueRunes+1)},
	})
	stageTask, readErr := st.ReadTask(stageTaskID)
	if readErr != nil {
		t.Fatal(readErr)
	}
	refused(t, "an oversized stage value", stageTask, err)
	if after, err := st.ReadPipelineRun(runID); err != nil || after.Revision != run.Revision {
		t.Fatalf("refused stage report moved the run: %+v %v", after, err)
	}
}

// completeDecision marks a final-step success as the owner's explicit
// completion, which the plan's end requires (TS-09.R66).
func completeDecision(r TaskResult) TaskResult {
	r.Decision = &PipelineDecision{Action: DecisionComplete, Reason: "goal met"}
	return r
}
