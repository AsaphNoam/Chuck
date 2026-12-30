package state

import (
	"testing"
	"time"
)

// FS-02.A74 — only a completed turn marks a reply, an older time never clears a
// newer one, and the marker survives reopening the store.
func TestNewReplyMarker(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.WriteAgent(testAgent("a_1", time.Now())); err != nil {
		t.Fatal(err)
	}
	clock := time.UnixMilli(1_800_000_000_000)
	old := timeNow
	timeNow = func() time.Time { return clock }
	defer func() { timeNow = old }()
	turn := func(id, outcome string) {
		t.Helper()
		clock = clock.Add(time.Minute)
		if err := st.BeginConversationTurn("a_1", id, TurnOrigin{Generation: "g", Kind: TurnOriginPerson}); err != nil {
			t.Fatal(err)
		}
		if err := st.WriteTurnEndStatus(Status{AgentID: "a_1", State: "idle"}, TurnEnd{Generation: "g", TurnID: id, Outcome: outcome}); err != nil {
			t.Fatal(err)
		}
	}
	marker := func() int64 {
		t.Helper()
		got, err := NewManager(st, nil).Touch("a_1")
		if err != nil {
			t.Fatal(err)
		}
		return got.NewReplyAt
	}
	turn("t1", "cancelled")
	turn("t2", "failed")
	if got := marker(); got != 0 {
		t.Fatalf("cancelled or failed turn marked a reply: %d", got)
	}
	turn("t3", "completed")
	first := clock.UnixMilli()
	if got := marker(); got != first {
		t.Fatalf("marker = %d, want %d", got, first)
	}
	turn("t4", "completed")
	second := clock.UnixMilli()
	if _, err := st.MarkReplyOpened("a_1", first); err != nil || marker() != second {
		t.Fatalf("an older reply's report cleared a newer one: %d, %v", marker(), err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if st, err = Open(home); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if got := marker(); got != second {
		t.Fatalf("marker after restart = %d, want %d", got, second)
	}
	if changed, err := st.MarkReplyOpened("a_1", second); err != nil || !changed || marker() != 0 {
		t.Fatalf("opening the reply left its marker: changed=%v %d %v", changed, marker(), err)
	}
	// A client clock or stale tab cannot open a reply that has not arrived.
	if _, err := st.MarkReplyOpened("a_1", second+int64(time.Hour/time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	turn("t5", "completed")
	if got := marker(); got != clock.UnixMilli() {
		t.Fatalf("a future report hid the next reply: %d", got)
	}
}

// TS-02.R74 — the start time follows the state value, not other status writes.
func TestStatusSince(t *testing.T) {
	st, _ := newTestStore(t)
	if err := st.WriteAgent(testAgent("a_1", time.Now())); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		state string
		at    int64
		want  int64
	}{{"busy", 100, 100}, {"busy", 200, 100}, {"idle", 300, 300}, {"idle", 400, 300}, {"error", 500, 500}} {
		if err := st.WriteStatus(Status{AgentID: "a_1", State: step.state, Detail: "d", UpdatedAt: step.at}); err != nil {
			t.Fatal(err)
		}
		got, err := NewManager(st, nil).Touch("a_1")
		if err != nil || got.StateSince != step.want {
			t.Fatalf("%s at %d: since = %d, want %d (%v)", step.state, step.at, got.StateSince, step.want, err)
		}
	}
	if _, err := st.DB().Exec(`UPDATE status SET state_since = 0`); err != nil {
		t.Fatal(err)
	}
	if err := st.WriteStatus(Status{AgentID: "a_1", State: "error", UpdatedAt: 600}); err != nil {
		t.Fatal(err)
	}
	if got, _ := NewManager(st, nil).Touch("a_1"); got.StateSince != 0 {
		t.Fatalf("an unknown start was guessed: %d", got.StateSince)
	}
}

// FS-02.A73 — the card names the open task over a later finished one, and
// counts only unfinished watched tasks while the task waits.
func TestAgentCardProjection(t *testing.T) {
	st, _ := newTestStore(t)
	if task, err := st.CardTaskForAgent("a_owner"); err != nil || task != nil {
		t.Fatalf("task for an agent without one = %+v, %v", task, err)
	}
	owner := newTask(t, st, "proj", "owner")
	if _, err := st.DB().Exec(`UPDATE tasks SET state=?, assigned_agent_id='a_owner', assigned_generation='g1', runtime_claim=?, execution_handle='exec1' WHERE task_id=?`,
		TaskRunning, ClaimCreated, owner.TaskID); err != nil {
		t.Fatal(err)
	}
	done := newTask(t, st, "proj", "done")
	if _, err := st.DB().Exec(`UPDATE tasks SET state=?, assigned_agent_id='a_owner', updated_at='2999-01-01T00:00:00Z' WHERE task_id=?`, TaskFinished, done.TaskID); err != nil {
		t.Fatal(err)
	}
	check := func(state string, waiting int) {
		t.Helper()
		task, err := st.CardTaskForAgent("a_owner")
		if err != nil || task == nil || task.Name != owner.DisplayName || task.State != state || task.WaitingOn != waiting {
			t.Fatalf("card task = %+v, %v; want %q %s waiting on %d", task, err, owner.DisplayName, state, waiting)
		}
	}
	check(TaskRunning, 0)
	var watch []TaskWaitObservation
	for _, name := range []string{"one", "two"} {
		id, err := st.NewTaskID()
		if err != nil {
			t.Fatal(err)
		}
		child, err := st.CreateTaskWithAttachments(Task{TaskID: id, Project: "proj", DisplayName: name, Instruction: "work",
			TargetKind: TargetLaunch, Role: "impl", CreatedByKind: "agent", CreatedByAgentID: "a_owner"}, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		watch = append(watch, TaskWaitObservation{TaskID: child.TaskID, AfterRevision: child.Revision})
	}
	if _, _, err := st.WaitForTasks("a_owner", "g1", "exec1", watch); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CompleteTaskYield(owner.TaskID); err != nil {
		t.Fatal(err)
	}
	check(TaskWaiting, 2)
	if _, err := st.CancelTask(watch[0].TaskID); err != nil {
		t.Fatal(err)
	}
	check(TaskWaiting, 1)
}
