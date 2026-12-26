package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestBorrowedPageCannotPassOlderTaskForSameAgent(t *testing.T) {
	s, _, id, release := busyChatServer(t, nil)
	first := newAgentTask(t, s, id, "first")
	for i := 1; i <= taskDispatchBatch; i++ {
		newAgentTask(t, s, id, fmt.Sprintf("later %d", i))
	}
	s.dispatchReadyTasks(context.Background())
	waitFor(t, func() bool { return len(s.taskAdmission.slots) == 0 })
	release()
	waitStatus(t, s, id, "idle")
	waitFor(t, func() bool {
		s.dispatchReadyTasks(context.Background())
		var count int
		if err := s.stateStore.DB().QueryRow("SELECT COUNT(*) FROM tasks WHERE state='running' AND assigned_agent_id=?", id).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count == 1
	})
	row, err := s.stateStore.ReadTask(first.TaskID)
	if err != nil || row.State != state.TaskRunning || row.StartAttemptCount != 0 {
		t.Fatalf("oldest after release: %+v %v", row, err)
	}
}

func TestBusyBorrowedPageDoesNotHideIdleTask(t *testing.T) {
	s, ts, log := activationTestServer(t)
	idle := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	hold := filepath.Join(t.TempDir(), "hold")
	t.Setenv("FAKEACP_SCENARIO", "hold_turn")
	t.Setenv("FAKEACP_HOLD_FILE", hold)
	busy := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	ctx := context.Background()
	if err := s.registry.SendPrompt(ctx, busy, "stay busy"); err != nil {
		t.Fatal(err)
	}
	waitPrompts(t, log, 1)
	var page []state.Task
	for i := 0; i < taskDispatchBatch; i++ {
		page = append(page, newAgentTask(t, s, busy, fmt.Sprintf("busy %d", i)))
	}
	ninth := newAgentTask(t, s, idle, "idle")
	for range 3 {
		s.dispatchReadyTasks(ctx)
		waitFor(t, func() bool { return len(s.taskAdmission.slots) == 0 })
	}
	waitTaskState(t, s, ninth.TaskID, state.TaskRunning)
	for _, task := range page {
		row, err := s.stateStore.ReadTask(task.TaskID)
		if err != nil || row.State != state.TaskReady || row.StartAttemptCount != 0 {
			t.Fatalf("deferred = %+v %v", row, err)
		}
	}
	if err := os.WriteFile(hold, nil, 0600); err != nil {
		t.Fatal(err)
	}
	first := dispatchUntilTaskState(t, s, page[0].TaskID, state.TaskRunning)
	if first.StartAttemptCount != 0 {
		t.Fatalf("attempts = %d", first.StartAttemptCount)
	}
}

// CR-A2-6: more than one read batch of quota-blocked work must not hide a
// later eligible provider turn, even when its fast-path notification was lost.
func TestBlockedPrefixDoesNotHideEligibleWork(t *testing.T) {
	for _, kind := range []string{"task", "mail"} {
		t.Run(kind, func(t *testing.T) {
			srv, ts, promptLog := activationTestServer(t)
			eligibleAgent := launchAndWaitIdle(t, ts, "impl", "tmpproj")
			var tasks []state.Task
			blocked := taskDispatchBatch
			if kind == "task" {
				blocked++ // Deleting the first row still leaves a full blocked page.
			}
			for i := 0; i < blocked; i++ {
				id := fmt.Sprintf("a_blocked_%d", i)
				if err := srv.stateStore.WriteAgent(state.Agent{AgentID: id, Name: id, Role: "impl", Project: "tmpproj", Backend: "claude", Model: "sonnet", Interface: "chat", CreatedAt: time.Now().UTC()}); err != nil {
					t.Fatal(err)
				}
				if _, err := srv.stateStore.ObserveQuota(state.QuotaObservation{AgentID: id, EpisodeID: "blocked-episode-" + id, SourceGeneration: "blocked-generation", ExecutingTurn: "blocked-turn", Owner: state.QuotaOwner{Kind: "ordinary"}, ObservedAt: time.Now().UTC(), State: state.QuotaUnknownReset}); err != nil {
					t.Fatal(err)
				}
				if kind == "task" {
					tasks = append(tasks, newAgentTask(t, srv, id, "blocked"))
				} else {
					insertMail(t, srv, id, "blocked")
					if _, err := srv.stateStore.DB().Exec(`UPDATE activations SET created_at=? WHERE agent_id=?`, fmt.Sprintf("2026-01-01T00:00:%02dZ", i), id); err != nil {
						t.Fatal(err)
					}
				}
			}
			if kind == "task" {
				ninth := newAgentTask(t, srv, eligibleAgent, "eligible")
				srv.dispatchReadyTasks(context.Background())
				if _, err := srv.stateStore.DeleteTask(tasks[0].TaskID); err != nil {
					t.Fatal(err)
				}
				srv.dispatchReadyTasks(context.Background())
				waitTaskState(t, srv, ninth.TaskID, state.TaskRunning)
			} else {
				insertMail(t, srv, eligibleAgent, "eligible")
				srv.executePendingMailActivations(context.Background(), "")
				// The first batch exits before the next bounded pass, so no
				// worker-capacity timing can stand in for the selection promise.
				deadline := time.Now().Add(5 * time.Second)
				for len(srv.activationSlots) != 0 {
					if time.Now().After(deadline) {
						t.Fatal("blocked mail workers did not finish")
					}
					time.Sleep(time.Millisecond)
				}
				if _, err := srv.stateStore.DB().Exec(`DELETE FROM activations WHERE agent_id='a_blocked_0'`); err != nil {
					t.Fatal(err)
				}
				srv.executePendingMailActivations(context.Background(), "")
			}
			waitPrompts(t, promptLog, 1)
			for i := 1; i < taskDispatchBatch; i++ {
				if kind == "task" {
					row, err := srv.stateStore.ReadTask(tasks[i].TaskID)
					if err != nil || row.State != state.TaskReady || row.StartAttemptCount != 0 {
						t.Fatalf("blocked task changed retry policy: %+v %v", row, err)
					}
				} else if len(pendingActivations(t, srv, fmt.Sprintf("a_blocked_%d", i))) != 1 {
					t.Fatal("blocked mail was discarded")
				}
			}
		})
	}
}
