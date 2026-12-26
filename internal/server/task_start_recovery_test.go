package server

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestStartingTaskRecoveryDoesNotReapReplacementAttempt(t *testing.T) {
	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	task, err := store.CreateTaskWithAttachments(state.Task{
		TaskID: "tk_recovery", Project: "project", DisplayName: "recovery", Instruction: "work",
		TargetKind: state.TargetLaunch, Role: "impl", CreatedByKind: "human",
	}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	admit := func(attemptID, agentID string) state.Task {
		t.Helper()
		admitted, ok, _, err := store.AdmitReadyTask(task.TaskID, state.TaskReservation{
			AttemptID: attemptID, AgentID: agentID, Generation: attemptID, Claim: state.ClaimCreated,
		}, 1)
		if err != nil || !ok {
			t.Fatalf("admit %s: ok=%t, err=%v", attemptID, ok, err)
		}
		return admitted
	}
	start := admit("ta_original", "a_original")
	var reaped []string
	recovery := taskStartRecovery{
		store: store,
		log:   slog.New(slog.DiscardHandler),
		tryLockStart: func(string) (func(), bool) {
			return func() {}, true
		},
		reap: func(_ context.Context, agentID, _ string) error {
			reaped = append(reaped, agentID)
			return errors.New("lifecycle busy")
		},
		publishUnsuccessfulStart: func(task state.Task) {
			t.Fatalf("published an unsuccessful start: %+v", task)
		},
	}
	recovery.recover(t.Context(), start)
	recovery.retry(t.Context())
	if len(reaped) != 2 || reaped[0] != "a_original" || reaped[1] != "a_original" {
		t.Fatalf("reap calls = %v, want original attempt and its retry", reaped)
	}
	if _, ok, err := store.AbandonTaskStart(task.TaskID, start.StartAttemptID); err != nil || !ok {
		t.Fatalf("abandon original attempt: ok=%t, err=%v", ok, err)
	}
	replacement := admit("ta_replacement", "a_replacement")
	recovery.retry(t.Context())
	if len(reaped) != 2 {
		t.Fatalf("obsolete retry reaped a runtime: %v", reaped)
	}
	fresh, err := store.ReadTask(task.TaskID)
	if err != nil || fresh.State != state.TaskStarting ||
		fresh.StartAttemptID != replacement.StartAttemptID || fresh.Revision != replacement.Revision {
		t.Fatalf("replacement changed during recovery: %+v, err=%v", fresh, err)
	}
}

func TestRestartInterruptionRetriesAndWakesWaiter(t *testing.T) {
	for _, tc := range []struct {
		name, original string
		failDetailRead bool
	}{
		{"starting", state.TaskStarting, false},
		{"running", state.TaskRunning, false},
		{"committed_with_unreadable_detail", state.TaskRunning, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := testServer(t, true)
			store := srv.stateStore
			srv.recovering.Store(true)
			srv.taskStartRecovery.reap = func(context.Context, string, string) error {
				t.Error("startup tried to reap a borrowed runtime")
				return nil
			}
			task := newAgentTask(t, srv, "a_borrowed", "borrowed")
			if _, err := store.DB().Exec(`UPDATE tasks SET created_by_kind='agent', created_by_agent_id='a_watcher'
				WHERE task_id=?`, task.TaskID); err != nil {
				t.Fatal(err)
			}
			start, ok, _, err := store.AdmitReadyTask(task.TaskID, state.TaskReservation{
				AttemptID: "ta_borrowed", AgentID: "a_borrowed", Generation: "g_borrowed", Claim: state.ClaimBorrowed,
			}, 10)
			if err != nil || !ok {
				t.Fatalf("admit borrowed task: ok=%t err=%v", ok, err)
			}
			if tc.original == state.TaskRunning {
				start, ok, err = store.ConfirmTaskStart(task.TaskID, start.StartAttemptID)
				if err != nil || !ok {
					t.Fatalf("confirm borrowed task: ok=%t err=%v", ok, err)
				}
			}

			owner := newLaunchTask(t, srv, "watcher")
			if _, err := store.DB().Exec(`UPDATE tasks SET state=?, assigned_agent_id='a_watcher',
				assigned_generation='g_watcher', runtime_claim=?, execution_handle='exec-watcher' WHERE task_id=?`,
				state.TaskRunning, state.ClaimBorrowed, owner.TaskID); err != nil {
				t.Fatal(err)
			}
			if _, _, err := store.WaitForTasks("a_watcher", "g_watcher", "exec-watcher",
				[]state.TaskWaitObservation{{TaskID: task.TaskID, AfterRevision: start.Revision}}); err != nil {
				t.Fatal(err)
			}
			if _, err := store.CompleteTaskYield(owner.TaskID); err != nil {
				t.Fatal(err)
			}
			if _, err := store.DB().Exec(`CREATE TRIGGER fail_restart_interruption BEFORE UPDATE OF state ON tasks
				WHEN NEW.state='interrupted' BEGIN SELECT RAISE(ABORT, 'interruption unavailable'); END`); err != nil {
				t.Fatal(err)
			}
			if err := srv.recoverTasks(t.Context()); err != nil {
				t.Fatal(err)
			}
			srv.recoverStartingTasks(t.Context())
			stillAssigned, err := store.ReadTask(task.TaskID)
			if err != nil || stillAssigned.State != tc.original || stillAssigned.RuntimeClaim != state.ClaimBorrowed ||
				stillAssigned.Revision != start.Revision {
				t.Fatalf("failed write changed assignment: %+v, err=%v", stillAssigned, err)
			}
			waiter, err := store.ReadTask(owner.TaskID)
			if err != nil || waiter.State != state.TaskWaiting {
				t.Fatalf("failed write woke watcher: %+v, err=%v", waiter, err)
			}
			if _, err := store.DB().Exec(`DROP TRIGGER fail_restart_interruption`); err != nil {
				t.Fatal(err)
			}
			if tc.failDetailRead {
				if _, err := store.DB().Exec(`CREATE TRIGGER break_interrupted_task_detail AFTER UPDATE OF state ON tasks
					WHEN NEW.state='interrupted' BEGIN UPDATE tasks SET updated_at='invalid' WHERE task_id=NEW.task_id; END`); err != nil {
					t.Fatal(err)
				}
			}
			srv.recoverStartingTasks(t.Context())
			waiter, err = store.ReadTask(owner.TaskID)
			if err != nil || waiter.State != state.TaskReady || !waiter.ResumeNeeded || !waiter.ContinuationPending {
				t.Fatalf("settled interruption did not wake watcher: %+v, err=%v", waiter, err)
			}
			if tc.failDetailRead {
				if _, err := store.ReadTask(task.TaskID); err == nil {
					t.Fatal("post-commit detail read succeeded despite injected failure")
				}
				if _, err := store.DB().Exec(`UPDATE tasks SET updated_at=? WHERE task_id=?`,
					start.UpdatedAt.Format(time.RFC3339), task.TaskID); err != nil {
					t.Fatal(err)
				}
				srv.recoverStartingTasks(t.Context())
			}
			interrupted, err := store.ReadTask(task.TaskID)
			if err != nil || interrupted.State != state.TaskInterrupted || interrupted.RuntimeClaim != "" ||
				interrupted.Outcome != "" || interrupted.AttentionReason == "" || interrupted.Revision != start.Revision+1 {
				t.Fatalf("retry did not settle interruption: %+v, err=%v", interrupted, err)
			}
		})
	}
}

func TestRestartInterruptionRetryRechecksRunningAssignment(t *testing.T) {
	for _, change := range []string{"replacement", "quota_hold"} {
		t.Run(change, func(t *testing.T) {
			srv := testServer(t, true)
			store := srv.stateStore
			task := newAgentTask(t, srv, "a_borrowed", "borrowed")
			confirm := func(attempt string) state.Task {
				t.Helper()
				_, ok, _, err := store.AdmitReadyTask(task.TaskID, state.TaskReservation{
					AttemptID: attempt, AgentID: "a_borrowed", Generation: "g_borrowed", Claim: state.ClaimBorrowed,
				}, 10)
				if err != nil || !ok {
					t.Fatalf("admit %s: ok=%t err=%v", attempt, ok, err)
				}
				running, ok, err := store.ConfirmTaskStart(task.TaskID, attempt)
				if err != nil || !ok {
					t.Fatalf("confirm %s: ok=%t err=%v", attempt, ok, err)
				}
				return running
			}
			want := confirm("ta_original")
			if _, err := store.DB().Exec(`CREATE TRIGGER fail_restart_interruption BEFORE UPDATE OF state ON tasks
				WHEN NEW.state='interrupted' BEGIN SELECT RAISE(ABORT, 'interruption unavailable'); END`); err != nil {
				t.Fatal(err)
			}
			if err := srv.recoverTasks(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, err := store.DB().Exec(`DROP TRIGGER fail_restart_interruption`); err != nil {
				t.Fatal(err)
			}
			switch change {
			case "replacement":
				if _, ok, err := store.InterruptTask(task.TaskID, "resolved by another producer"); err != nil || !ok {
					t.Fatalf("interrupt original: ok=%t err=%v", ok, err)
				}
				if _, err := store.RetryTask(task.TaskID); err != nil {
					t.Fatal(err)
				}
				want = confirm("ta_replacement")
			case "quota_hold":
				if err := store.WriteAgent(state.Agent{AgentID: want.AssignedAgentID, Interface: "chat", CreatedAt: time.Now().UTC()}); err != nil {
					t.Fatal(err)
				}
				if _, err := store.ObserveQuota(state.QuotaObservation{
					AgentID: want.AssignedAgentID, SourceGeneration: want.AssignedGeneration,
					EpisodeID: "quota-restart", ExecutingTurn: "turn-restart", State: state.QuotaUnknownReset,
					Owner: state.QuotaOwner{Kind: "task", TaskID: task.TaskID}, ObservedAt: time.Now().UTC(),
				}); err != nil {
					t.Fatal(err)
				}
			}
			srv.recoverStartingTasks(t.Context())
			fresh, err := store.ReadTask(task.TaskID)
			if err != nil || fresh.State != state.TaskRunning || fresh.RuntimeClaim != state.ClaimBorrowed ||
				fresh.ExecutionHandle != want.ExecutionHandle || fresh.Revision != want.Revision {
				t.Fatalf("obsolete startup retry changed %s assignment: %+v, err=%v", change, fresh, err)
			}
		})
	}
}
