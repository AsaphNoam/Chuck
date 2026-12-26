package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// ASRG-2 / FS-01.R49: checking cannot spend allowance or convert a borrowed
// assignment while its continuation would be blocked by runtime capacity.
func TestQuotaCheckDefersAtTaskCapacity(t *testing.T) {
	s, ts, log := activationTestServer(t)
	cfg, err := s.configStore.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.TaskConcurrency = 1
	if err := s.configStore.WriteConfig(cfg); err != nil {
		t.Fatal(err)
	}
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	gen := s.registry.Generation(id)
	if ae := s.stopAgent(context.Background(), id); ae != nil {
		t.Fatal(ae)
	}
	other := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	quotaTask := newAgentTask(t, s, id, "interrupted work")
	occupant := newAgentTask(t, s, other, "occupy runtime budget")
	for _, row := range []struct{ task, agent, generation, claim string }{
		{quotaTask.TaskID, id, gen, state.ClaimBorrowed},
		{occupant.TaskID, other, s.registry.Generation(other), state.ClaimWoke},
	} {
		if _, err := s.stateStore.DB().Exec(`UPDATE tasks SET state=?, assigned_agent_id=?, assigned_generation=?, runtime_claim=? WHERE task_id=?`, state.TaskRunning, row.agent, row.generation, row.claim, row.task); err != nil {
			t.Fatal(err)
		}
	}
	q, err := s.stateStore.ObserveQuota(state.QuotaObservation{AgentID: id, EpisodeID: "capacity-check", SourceGeneration: gen,
		ExecutingTurn: "source", Owner: state.QuotaOwner{Kind: "task", TaskID: quotaTask.TaskID},
		ObservedAt: time.Now().UTC().Add(-61 * time.Minute), State: state.QuotaUnknownReset, Check: true})
	if err != nil {
		t.Fatal(err)
	}
	admit := func(q state.QuotaIntent) bool {
		t.Helper()
		claimed, ok := s.quotaDue.claimDueQuota(q)
		if !ok {
			t.Fatal("claim due check")
		}
		spec, err := s.quotaCheckSpec(id)
		_, admitted := s.admitQuotaCheck(claimed, spec, err)
		return admitted
	}
	if admit(q) {
		t.Fatal("capacity-blocked check admitted")
	}
	q, err = s.stateStore.GetQuota(id)
	if err != nil || q.ChecksStarted != 0 || q.State != state.QuotaDeferred || q.CheckSession != "" {
		t.Fatalf("quota=%+v err=%v", q, err)
	}
	task, err := s.stateStore.ReadTask(quotaTask.TaskID)
	if err != nil || task.RuntimeClaim != state.ClaimBorrowed {
		t.Fatalf("task=%+v err=%v", task, err)
	}
	if n := promptCount(t, log); n != 0 {
		t.Fatalf("provider prompts=%d", n)
	}
	// The same assignment becomes eligible after the occupying reservation is
	// released, while the check still leaves the borrowed claim untouched.
	if _, err := s.stateStore.DB().Exec(`UPDATE tasks SET runtime_claim=? WHERE task_id=?`, state.ClaimBorrowed, occupant.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.stateStore.DB().Exec(`UPDATE quota_intents SET due_at=? WHERE agent_id=?`, time.Now().UTC().Add(-time.Second).Format(time.RFC3339), id); err != nil {
		t.Fatal(err)
	}
	q, _ = s.stateStore.GetQuota(id)
	if !admit(q) {
		t.Fatal("check refused after capacity opened")
	}
	task, err = s.stateStore.ReadTask(quotaTask.TaskID)
	if err != nil || task.RuntimeClaim != state.ClaimBorrowed {
		t.Fatalf("check reserved runtime: %+v err=%v", task, err)
	}
}

func TestQuotaCheckDefersDuringLifecycleAction(t *testing.T) {
	s, ts, log := activationTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	q := observeUnknownQuota(t, s, id)
	q, ok := s.quotaDue.claimDueQuota(q)
	if !ok {
		t.Fatal("claim due check")
	}
	spec, err := s.quotaCheckSpec(id)
	if !s.claimLifecycle(id) {
		t.Fatal("claim lifecycle")
	}
	defer s.releaseLifecycle(id)
	if _, admitted := s.admitQuotaCheck(q, spec, err); admitted {
		t.Fatal("check admitted during lifecycle action")
	}
	q, err = s.stateStore.GetQuota(id)
	if err != nil || q.State != state.QuotaDeferred || q.ChecksStarted != 0 || promptCount(t, log) != 0 {
		t.Fatalf("quota=%+v err=%v", q, err)
	}
}

// ARCH-POST025-2 / FS-16.R42, TS-10.R11: a quota resume that commits the last
// runtime slot invalidates open Tasks views even when Resume then refuses
// before any process starts.
func TestQuotaResumeClaimInvalidatesTasksWhenLaunchRefuses(t *testing.T) {
	s := testServer(t, true)
	cfg, err := s.configStore.ReadConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.TaskConcurrency = 1
	if err := s.configStore.WriteConfig(cfg); err != nil {
		t.Fatal(err)
	}
	q := seedQuotaHTTP(t, s, "stopped-quota-assignee")
	owner := newAgentTask(t, s, q.AgentID, "quota owner")
	ready := newLaunchTask(t, s, "otherwise eligible ready task")
	if _, err := s.stateStore.DB().Exec(`UPDATE tasks
SET state=?, assigned_agent_id=?, assigned_generation=?, runtime_claim=?,
execution_handle='existing-execution', started_at=created_at WHERE task_id=?`,
		state.TaskRunning, q.AgentID, q.SourceGeneration, state.ClaimBorrowed, owner.TaskID); err != nil {
		t.Fatal(err)
	}
	due := time.Now().UTC().Add(-time.Second)
	q, err = s.stateStore.ObserveQuota(state.QuotaObservation{
		AgentID: q.AgentID, EpisodeID: "quota-owned-by-task", SourceGeneration: q.SourceGeneration,
		ExecutingTurn: "task-turn", Owner: state.QuotaOwner{Kind: "task", TaskID: owner.TaskID},
		ObservedAt: due.Add(-2 * time.Minute), ResetAt: quotaResetFor(due), DueAt: &due, State: state.QuotaScheduled,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.stateMgr.Touch(q.AgentID); err != nil {
		t.Fatal(err)
	}
	events, unsubscribe := s.eventBus.Subscribe()
	defer unsubscribe()
	slotWait := func() bool {
		t.Helper()
		w := quotaHTTP(t, s, http.MethodGet, "/api/tasks/"+ready.TaskID, "")
		var out struct {
			Waiting bool `json:"waiting_for_runtime_slot"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK {
			t.Fatalf("GET task: %d, %s, %v", w.Code, w.Body.String(), err)
		}
		return out.Waiting
	}
	if slotWait() {
		t.Fatal("a borrowed source must not occupy a slot")
	}

	// Resume refuses: the stopped assignee has no usable session snapshot.
	s.startQuotaContinuation(context.Background(), q)
	quota, err := s.stateStore.GetQuota(q.AgentID)
	if err != nil || quota.State != state.QuotaNeedsAttention || quota.ReasonCode != "provider_start_failed" {
		t.Fatalf("wanted pre-runtime quota hold: %+v, %v", quota, err)
	}
	updated, err := s.stateStore.ReadTask(owner.TaskID)
	if err != nil || updated.RuntimeClaim != state.ClaimWoke || !slotWait() {
		t.Fatalf("authoritative claim/slot did not change: %+v, %v", updated, err)
	}
	var saw []string
	for {
		select {
		case ev := <-events:
			saw = append(saw, ev.Type)
			if ev.Type == "task_update" || ev.Type == "task_capacity_update" {
				return
			}
		default:
			t.Fatalf("waiting_for_runtime_slot became true with no Tasks invalidation; events: %v", saw)
		}
	}
}
