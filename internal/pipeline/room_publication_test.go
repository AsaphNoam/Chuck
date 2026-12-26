package pipeline

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// TS-01.R84 and FS-14.A52. Interrupt both transactions after their
// intermediate writes, then resume through a reopened store and manager.
func TestRoomStageAndJudgeAcceptanceRollbackAcrossRestart(t *testing.T) {
	ctx := context.Background()
	m, lifecycle, detail := mixedRoomFixture(t, true)
	runID, draftID := detail.Run.RunID, detail.Run.CurrentTaskID
	commitOrdinaryStage(t, m, runID, "a_owner", map[string]string{"options": "A or B"})

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := m.store.DB().Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	count := func(want int, query string, args ...any) {
		t.Helper()
		var got int
		if err := m.store.DB().QueryRow(query, args...).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: count = %d, want %d, err=%v", query, got, want, err)
		}
	}
	restart := func() {
		t.Helper()
		if err := m.store.Close(); err != nil {
			t.Fatal(err)
		}
		store, err := state.Open(m.templates.config.Home())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		m = NewManager(store, m.templates, lifecycle, &fakePublisher{})
		if err := m.Startup(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// FAIL leaves prior statements in the transaction for its owner to roll back.
	exec(`CREATE TRIGGER fail_room_creation AFTER UPDATE OF current_task_id ON pipeline_runs
		WHEN EXISTS (SELECT 1 FROM pipeline_stage_tasks WHERE task_id = NEW.current_task_id AND stage_id = 'debate')
		BEGIN SELECT RAISE(FAIL, 'injected room creation'); END`)
	publisher := m.publisher.(*fakePublisher)
	runUpdates, taskUpdates := len(publisher.updates), len(publisher.taskUpdates)
	if err := m.Reconcile(ctx, runID); err == nil || !strings.Contains(err.Error(), "injected room creation") {
		t.Fatalf("room creation fault = %v", err)
	}
	run, err := m.store.ReadPipelineRun(runID)
	if err != nil || run.CurrentTaskID != draftID || run.CurrentStageID != "draft" ||
		run.State != "finishing" || run.PendingAction != "release_stage_task" {
		t.Fatalf("rollback lost draft cursor: %+v, err=%v", run, err)
	}
	count(1, `SELECT COUNT(*) FROM tasks`)
	count(1, `SELECT COUNT(*) FROM task_lineage`)
	count(1, `SELECT COUNT(*) FROM pipeline_stage_tasks`)
	count(0, `SELECT COUNT(*) FROM think_tanks`)
	count(0, `SELECT COUNT(*) FROM think_tank_members`)
	count(0, `SELECT COUNT(*) FROM think_tank_entries`)
	if len(publisher.updates) != runUpdates || len(publisher.taskUpdates) != taskUpdates {
		t.Fatal("failed creation published an update")
	}

	exec(`DROP TRIGGER fail_room_creation`)
	restart()
	if err := m.Reconcile(ctx, runID); err != nil {
		t.Fatal(err)
	}
	stages, err := m.store.ListPipelineStageTasks(runID)
	if err != nil || len(stages) != 2 || stages[1].StageID != "debate" || stages[1].AttemptNumber != 1 {
		t.Fatalf("recovered visits = %+v, err=%v", stages, err)
	}
	stage := stages[1]
	if refs := stage.InputRefs; len(refs) != 1 || refs[0].Name != "options" ||
		refs[0].Value != "options" || refs[0].SourceKind != "stage_task" || refs[0].SourceTaskID != draftID {
		t.Fatalf("recovered visit's frozen input = %+v", refs)
	}
	run, err = m.store.ReadPipelineRun(runID)
	if err != nil || run.CurrentTaskID != stage.TaskID || run.CurrentStageID != "debate" || run.State != "running" {
		t.Fatalf("recovered room cursor = %+v, err=%v", run, err)
	}
	room, err := m.store.ReadThinkTank(stage.RoomID)
	if err != nil || room.Room.PipelineTaskID != stage.TaskID || room.Room.PipelineRunID != runID || len(room.Members) != 2 {
		t.Fatalf("recovered bound room = %+v, err=%v", room, err)
	}
	count(2, `SELECT COUNT(*) FROM tasks`)
	count(2, `SELECT COUNT(*) FROM task_lineage`)
	count(1, `SELECT COUNT(*) FROM think_tanks`)
	contextEntries, err := m.store.ListThinkTankEntries(stage.RoomID, 0, 10)
	if err != nil || len(contextEntries) != 1 || contextEntries[0].Kind != state.ThinkTankEntryStageContext ||
		!strings.Contains(contextEntries[0].Body, "A or B") {
		t.Fatalf("recovered room context = %+v, err=%v", contextEntries, err)
	}

	const synthesis = "Choose B.\n\nDissent: A is faster."
	entry := finalizeRoomJudge(t, m.store, stage.RoomID, synthesis)
	// Skip the post-publication kick. The periodic sweep must find the
	// committed judge result even without an in-memory notification.
	exec(`CREATE TRIGGER fail_judge_acceptance BEFORE UPDATE ON pipeline_runs
		WHEN OLD.pending_action = 'accept_room_output' AND NEW.state = 'finishing'
		BEGIN SELECT RAISE(FAIL, 'injected judge acceptance'); END`)
	m.AcceptRoomOutputs(ctx)
	run, err = m.store.ReadPipelineRun(runID)
	if err != nil || run.CurrentTaskID != stage.TaskID || run.State != "running" ||
		run.PendingAction != "accept_room_output" {
		t.Fatalf("rollback lost acceptance obligation: %+v, err=%v", run, err)
	}
	pending, err := m.store.ReadPipelineStageTaskByTask(stage.TaskID)
	if err != nil || pending.State != "open" || pending.AcceptanceEntrySeq != entry.Seq ||
		pending.AcceptanceAttempts != 1 || pending.SourceEntrySeq != 0 {
		t.Fatalf("acceptance obligation = %+v, err=%v", pending, err)
	}
	task, err := m.store.ReadTask(stage.TaskID)
	if err != nil || task.State != state.TaskRunning || task.Outcome != "" {
		t.Fatalf("failed acceptance installed a result: %+v, err=%v", task, err)
	}
	count(0, `SELECT COUNT(*) FROM task_result_outputs WHERE task_id = ?`, stage.TaskID)
	count(0, `SELECT COUNT(*) FROM work_results WHERE source_kind = 'task' AND source_id = ?`, stage.TaskID)
	count(0, `SELECT COUNT(*) FROM pipeline_values WHERE run_id = ? AND name = 'decision'`, runID)

	exec(`DROP TRIGGER fail_judge_acceptance`)
	restart()
	m.AcceptRoomOutputs(ctx)
	accepted, err := m.store.ReadTask(stage.TaskID)
	if err != nil || accepted.State != state.TaskFinished || accepted.Outcome != state.OutcomeSuccess ||
		accepted.OutcomeSource != state.StageExecutionThinkTank || accepted.Outputs["decision"] != synthesis {
		t.Fatalf("recovered task result = %+v, err=%v", accepted, err)
	}
	run, err = m.store.ReadPipelineRun(runID)
	if err != nil || run.CurrentTaskID != stage.TaskID || run.PendingAction != "await_approval" {
		t.Fatalf("recovered run missed approval gate: %+v, err=%v", run, err)
	}
	m.AcceptRoomOutputs(ctx)
	if err := m.AcceptRoomOutput(ctx, runID); err != nil {
		t.Fatal(err)
	}
	replayed, err := m.store.ReadPipelineRun(runID)
	if err != nil || replayed.Revision != run.Revision {
		t.Fatalf("replay moved run from revision %d: %+v, err=%v", run.Revision, replayed, err)
	}
	stage, err = m.store.ReadPipelineStageTaskByTask(stage.TaskID)
	if err != nil || stage.SourceEntrySeq != entry.Seq || stage.AcceptanceAttempts != 2 {
		t.Fatalf("accepted provenance after replay = %+v, err=%v", stage, err)
	}
	count(2, `SELECT COUNT(*) FROM pipeline_stage_tasks`)
	count(1, `SELECT COUNT(*) FROM work_results WHERE source_kind = 'task' AND source_id = ?`, stage.TaskID)
	count(1, `SELECT COUNT(*) FROM task_result_outputs WHERE task_id = ?`, stage.TaskID)
	count(1, `SELECT COUNT(*) FROM pipeline_values WHERE run_id = ? AND name = 'decision' AND value = ? AND source_attempt_id = ?`,
		runID, synthesis, stage.TaskID)
	count(1, `SELECT COUNT(*) FROM think_tank_attempts WHERE room_id = ? AND turn = 'judge'`, stage.RoomID)
	entries, err := m.store.ListThinkTankEntries(stage.RoomID, entry.Seq-1, 10)
	if err != nil || len(entries) != 1 || !reflect.DeepEqual(entries[0], entry) {
		t.Fatalf("recovery changed the canonical synthesis: %+v, err=%v", entries, err)
	}
	taskUpdates = 0
	for _, update := range m.publisher.(*fakePublisher).taskUpdates {
		if update.TaskID == stage.TaskID && update.State == state.TaskFinished {
			taskUpdates++
		}
	}
	if taskUpdates != 1 {
		t.Fatalf("successful acceptance publications = %d, want 1", taskUpdates)
	}
}

func finalizeRoomJudge(t *testing.T, store *state.Store, roomID, synthesis string) state.ThinkTankEntry {
	t.Helper()
	// Stand in for completed participant discussion. Use the real judge turn,
	// read receipt, submission and finalization to produce the committed entry.
	if _, err := store.DB().Exec(`UPDATE think_tanks SET phase = 'ended', judge_status = 'ready' WHERE room_id = ?`, roomID); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteAgent(state.Agent{AgentID: "a_judge", Name: "Judge", Project: "app", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReserveThinkTankJudge(roomID, "a_judge", "Judge", "app"); err != nil {
		t.Fatal(err)
	}
	room, err := store.MarkThinkTankJudgeLaunched(roomID, "Judge", "")
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := store.BeginThinkTankAttempt(state.ThinkTankBegin{RoomID: roomID, Revision: room.Room.Revision,
		AgentID: "a_judge", Turn: state.ThinkTankTurnJudge, Generation: "judge-gen", TurnID: "judge-turn"})
	if err != nil {
		t.Fatal(err)
	}
	page, err := store.ReadThinkTankPage(state.ThinkTankReadRequest{CallerAgentID: attempt.AgentID})
	if err != nil || !page.Complete {
		t.Fatalf("judge context = %+v, err=%v", page, err)
	}
	if _, err := store.StageThinkTankTurn(attempt.AgentID, attempt.Token, state.ThinkTankReply, synthesis, page.ReadReceipt); err != nil {
		t.Fatal(err)
	}
	finished, err := store.FinalizeThinkTankAttempt(attempt.AgentID, attempt.Generation, attempt.TurnID)
	if err != nil || len(finished.Published) != 1 || finished.Published[0].Kind != state.ThinkTankEntrySynthesis ||
		finished.Published[0].Body != synthesis {
		t.Fatalf("judge publication = %+v, err=%v", finished.Published, err)
	}
	return finished.Published[0]
}
