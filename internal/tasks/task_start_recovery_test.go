package tasks

import (
	"context"
	"errors"
	"log/slog"
	"testing"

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
	recovery.RecoverStart(t.Context(), start)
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
