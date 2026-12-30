package server

import (
	"net/http"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/pipeline"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const refuseInterruption = "OLD.state='running' AND NEW.state='interrupted'"

// FS-16.R16, INV §18: Stop succeeds while its interruption is refused. The
// task tick settles the exact exit and frees the slot without a restart.
func TestRefusedExitInterruptionSettlesOnTheTick(t *testing.T) {
	srv, ts := wakeTestServer(t)
	task := newLaunchTask(t, srv, "stopped")
	srv.dispatchReadyTasks(t.Context())
	running := waitTaskSettled(t, srv, task.TaskID)
	restore := refuseWrites(t, srv, "tasks", "state", refuseInterruption)
	if resp, body := post(t, ts.URL+"/api/sessions/"+running.AssignedAgentID+"/stop", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("stop = %d %s", resp.StatusCode, body)
	}
	srv.recoverStartingTasks(t.Context())
	if held := readTaskRow(t, srv, task.TaskID); held.State != state.TaskRunning || held.Revision != running.Revision {
		t.Fatalf("refused interruption changed the task: %+v", held)
	}
	restore()
	srv.recoverStartingTasks(t.Context())
	settled := readTaskRow(t, srv, task.TaskID)
	free, err := srv.stateStore.TaskRuntimeCapacityFree(1)
	if err != nil || !free || settled.State != state.TaskInterrupted || settled.RuntimeClaim != "" || settled.Outcome != "" || settled.AttentionReason == "" {
		t.Fatalf("settled exit = %+v, capacity free=%t, %v", settled, free, err)
	}
	srv.recoverStartingTasks(t.Context())
	if again := readTaskRow(t, srv, task.TaskID); again.Revision != settled.Revision {
		t.Fatalf("settled exit was applied twice: %+v", again)
	}
}

// A person stopped this run's owner. The delayed settlement keeps that cause,
// so recovery pauses the run instead of restarting the owner.
func TestRefusedExitKeepsPipelineStopCause(t *testing.T) {
	srv, ts := wakeTestServer(t)
	createStandingTemplate(t, srv)
	runID := startStandingRun(t, ts.URL, pipeline.RuntimeAssignment{Backend: "claude", Model: "sonnet"})
	owner := waitTaskSettled(t, srv, currentStageTaskRow(t, srv, runID).TaskID)
	restore := refuseWrites(t, srv, "tasks", "state", refuseInterruption)
	if resp, body := post(t, ts.URL+"/api/sessions/"+owner.AssignedAgentID+"/stop", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("stop = %d %s", resp.StatusCode, body)
	}
	restore()
	srv.recoverStartingTasks(t.Context())
	settled := readTaskRow(t, srv, owner.TaskID)
	run, err := srv.stateStore.ReadPipelineRun(runID)
	if err != nil || settled.State != state.TaskInterrupted || run.State != "paused" || run.AttentionReason != "interrupted" {
		t.Fatalf("stopped owner = %s, run = %s (%s), %v", settled.State, run.State, run.AttentionReason, err)
	}
	if current := currentStageTaskRow(t, srv, runID); current.TaskID != owner.TaskID || srv.registry.Owns(owner.AssignedAgentID) {
		t.Fatalf("stopped owner was replaced: %+v", current)
	}
}

// The retained exit rechecks quota ownership and its own generation, and a
// committed interruption wakes watchers even when its detail read fails.
func TestRefusedExitRechecksTheAssignment(t *testing.T) {
	for _, change := range []string{"none", "detail_read", "replacement", "quota_hold"} {
		t.Run(change, func(t *testing.T) {
			srv := testServer(t, true)
			store := srv.stateStore
			owner := newLaunchTask(t, srv, "owner")
			execSQL(t, srv, `UPDATE tasks SET state='running', assigned_agent_id='a_owner', assigned_generation='g_owner', runtime_claim='borrowed', execution_handle='exec' WHERE task_id=?`, owner.TaskID)
			id, err := store.NewTaskID()
			if err != nil {
				t.Fatal(err)
			}
			child, err := store.CreateTaskWithAttachments(state.Task{TaskID: id, Project: "tmpproj", DisplayName: "child", Instruction: "work",
				TargetKind: state.TargetLaunch, Role: "impl", CreatedByKind: "agent", CreatedByAgentID: "a_owner"}, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := store.WaitForTasks("a_owner", "g_owner", "exec", []state.TaskWaitObservation{{TaskID: id, AfterRevision: child.Revision}}); err != nil {
				t.Fatal(err)
			}
			if _, err := store.CompleteTaskYield(owner.TaskID); err != nil {
				t.Fatal(err)
			}
			execSQL(t, srv, `UPDATE tasks SET state='running', assigned_agent_id='a_child', assigned_generation='g_child', runtime_claim='created' WHERE task_id=?`, id)
			before := readTaskRow(t, srv, id)

			restore := refuseWrites(t, srv, "tasks", "state", refuseInterruption)
			srv.tasks.InterruptTaskOnExit("a_child", "g_child", "process_exit")
			srv.tasks.InterruptTaskOnExit("a_child", "g_child", "process_exit")
			restore()
			want, wantWoken := state.TaskInterrupted, true
			switch change {
			case "detail_read":
				execSQL(t, srv, `CREATE TRIGGER break_detail AFTER UPDATE OF state ON tasks WHEN NEW.state='interrupted'
BEGIN UPDATE tasks SET updated_at='invalid' WHERE task_id=NEW.task_id; END`)
			case "replacement":
				execSQL(t, srv, `UPDATE tasks SET assigned_generation='g_next' WHERE task_id=?`, id)
				want, wantWoken = state.TaskRunning, false
			case "quota_hold":
				if err := store.WriteAgent(state.Agent{AgentID: "a_child", Interface: "chat", CreatedAt: time.Now().UTC()}); err != nil {
					t.Fatal(err)
				}
				if _, err := store.ObserveQuota(state.QuotaObservation{AgentID: "a_child", SourceGeneration: "g_child",
					EpisodeID: "quota", ExecutingTurn: "turn", State: state.QuotaUnknownReset,
					Owner: state.QuotaOwner{Kind: "task", TaskID: id}, ObservedAt: time.Now().UTC()}); err != nil {
					t.Fatal(err)
				}
				want, wantWoken = state.TaskRunning, false
			}
			srv.recoverStartingTasks(t.Context())
			if change == "detail_read" {
				execSQL(t, srv, `UPDATE tasks SET updated_at=? WHERE task_id=?`, before.UpdatedAt.Format(time.RFC3339), id)
			}
			if got := readTaskRow(t, srv, id); got.State != want {
				t.Fatalf("child = %+v, want %s", got, want)
			}
			// A woken watcher is dispatched at once, so it may already be starting.
			if got := readTaskRow(t, srv, owner.TaskID); (got.State != state.TaskWaiting) != wantWoken {
				t.Fatalf("watcher = %s, want woken=%t", got.State, wantWoken)
			}
		})
	}
}
