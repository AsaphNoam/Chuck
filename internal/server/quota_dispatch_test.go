package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// FS-01.A24/A27: known-reset fixture evidence resumes the same conversation,
// issues one code-owned continuation, and records one Chuck notice. This test
// proves dispatch mechanics, not any real provider's timestamp support.
func TestQuotaDispatcherContinuesSameConversationOnce(t *testing.T) {
	for _, stopped := range []bool{false, true} {
		t.Run(map[bool]string{false: "running", true: "stopped"}[stopped], func(t *testing.T) {
			s, ts, log := activationTestServer(t)
			id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
			generation := s.registry.Generation(id)
			if stopped {
				if ae := s.stopAgent(context.Background(), id); ae != nil {
					t.Fatal(ae)
				}
			}
			due := time.Now().UTC().Add(-time.Second)
			q, err := s.stateStore.ObserveQuota(state.QuotaObservation{AgentID: id, EpisodeID: "known-reset-fixture", SourceGeneration: generation, ExecutingTurn: "interrupted-turn", Owner: state.QuotaOwner{Kind: "ordinary"}, ObservedAt: due.Add(-2 * time.Minute), ResetAt: quotaResetFor(due), DueAt: &due, State: state.QuotaScheduled})
			if err != nil {
				t.Fatal(err)
			}
			s.startQuotaContinuation(context.Background(), q)
			waitPrompts(t, log, 1)
			raw, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			text := firstPromptText(t, raw)
			if !strings.HasPrefix(text, "Continue the work interrupted by the provider quota") || strings.Contains(text, "Chuck assignment context:") {
				t.Fatalf("ordinary quota prompt acquired task context: %q", text)
			}
			deadline := time.Now().Add(5 * time.Second)
			for {
				q, err = s.stateStore.GetQuota(id)
				if err != nil {
					t.Fatal(err)
				}
				if q.State == state.QuotaContinued {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("continuation did not settle: %+v", q)
				}
				time.Sleep(10 * time.Millisecond)
			}
			if q.ContinuedTurn == "" || q.ContinuedTurn == q.ExecutingTurn {
				t.Fatalf("not a fresh executing turn: %+v", q)
			}
			s.startQuotaContinuation(context.Background(), q)
			if got := promptCount(t, log); got != 1 {
				t.Fatalf("duplicate provider prompts: %d", got)
			}
			waitStatus(t, s, id, "idle")
			// Idle is committed before turn_end. Capture history only after the
			// runtime releases the turn, or the index can match an unfinished
			// prefix while the subsequent HTTP read includes the final event.
			waitTurnReleased(t, s, id)
			events := readEvents(t, s, id)
			notices := 0
			for _, ev := range events {
				if ev.Type != runtime.EvNotice {
					continue
				}
				var n runtime.NoticeData
				if err := json.Unmarshal(ev.Data, &n); err != nil {
					t.Fatal(err)
				}
				if n.Title == "Chuck automatically continued this conversation after a quota interruption" {
					notices++
				}
			}
			if notices != 1 {
				t.Fatalf("continuation notices=%d", notices)
			}
			var wantCount, wantLastSeq int64
			var wantUpdatedAt string
			for _, ev := range events {
				if ev.Seq > 0 {
					wantCount++
				}
				if ev.Seq > wantLastSeq {
					wantLastSeq = ev.Seq
				}
				if ev.Ts > wantUpdatedAt {
					wantUpdatedAt = ev.Ts
				}
			}
			indexDeadline := time.Now().Add(5 * time.Second)
			for {
				var eventCount, lastSeq int64
				var updatedAt string
				if err := s.stateStore.DB().QueryRow(`SELECT event_count, last_seq, updated_at FROM sessions WHERE agent_id=?`, id).Scan(&eventCount, &lastSeq, &updatedAt); err != nil {
					t.Fatal(err)
				}
				if eventCount == wantCount && lastSeq == wantLastSeq && sameInstant(updatedAt, wantUpdatedAt) {
					break
				}
				if time.Now().After(indexDeadline) {
					t.Fatalf("session index count/seq/updated=%d/%d/%s, transcript=%d/%d/%s", eventCount, lastSeq, updatedAt, wantCount, wantLastSeq, wantUpdatedAt)
				}
				time.Sleep(10 * time.Millisecond)
			}
			// FS-01.A24: live reload, phone-sized window and archived reads retain
			// the exact durable order and Chuck attribution of the notice.
			// The chat read also keeps the resume boundary as {resumed_at} (FS-03.R11).
			read, err := transcript.ReadFile(s.configStore.Home(), id, transcript.ReadOptions{ResumeMarkers: true})
			if err != nil {
				t.Fatal(err)
			}
			h := s.routes()
			path := "/api/sessions/" + id + "/transcript"
			for _, suffix := range []string{"", "?limit=100"} {
				got := getWindow(t, h, newLocalRequest(http.MethodGet, path+suffix, nil))
				// The turn-end fork affordance and decoded outcome are read projections, never stored
				// (TS-03.R86); the durable records must otherwise match exactly.
				for i := range got.Events {
					got.Events[i].Fork, got.Events[i].Point, got.Events[i].Target, got.Events[i].Outcome = nil, nil, nil, ""
				}
				if !reflect.DeepEqual(got.Events, read) {
					t.Fatalf("reloaded transcript differs: %s\nwant: %+v\ngot: %+v", suffix, read, got.Events)
				}
			}
			resp, body := post(t, ts.URL+"/api/sessions/"+id+"/archive", map[string]any{})
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("archive = %d %s", resp.StatusCode, body)
			}
			archived := getWindow(t, h, newLocalRequest(http.MethodGet, path, nil))
			for i := range archived.Events {
				archived.Events[i].Fork, archived.Events[i].Point, archived.Events[i].Target, archived.Events[i].Outcome = nil, nil, nil, ""
			}
			if !reflect.DeepEqual(archived.Events, read) {
				t.Fatal("archived transcript changed continuation history or attribution")
			}
		})
	}
}

// QUOTA-START-SETTLE-1, INV §18: a Stop that lands after the continuation's
// provider boundary commits makes the runtime refuse the turn before any frame.
// No turn end settles that claim, so dispatch must, rather than leave it
// claimed with no due time until a restart.
func TestQuotaContinuationRefusedAfterAdmissionLeavesClaim(t *testing.T) {
	for _, tc := range []struct {
		name, owner       string
		failHold, replace bool
	}{
		{name: "ordinary", owner: "ordinary"},
		{name: "room", owner: "room"},
		{name: "retry hold", owner: "ordinary", failHold: true},
		{name: "replacement before retry", owner: "ordinary", failHold: true, replace: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			owner := tc.owner
			termLog := filepath.Join(t.TempDir(), "term.log")
			t.Setenv("FAKEACP_TERM_LOG", termLog)
			s, ts, log := activationTestServer(t)
			id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
			observe := s.stateStore.ObserveQuota
			if owner == "room" {
				other := launchAndWaitIdle(t, ts, "impl", "tmpproj")
				if row, err := s.stateStore.ReadRunning(other); err == nil {
					// It also ignores SIGTERM; skip its cleanup grace window.
					t.Cleanup(func() { _ = syscall.Kill(-row.PID, syscall.SIGKILL) })
				}
				room := createTestRoom(t, s, []string{id, other}, 2)
				d, err := s.stateStore.ReadThinkTank(room)
				if err != nil {
					t.Fatal(err)
				}
				next, ok := state.NextThinkTankOpportunity(d)
				if !ok {
					t.Fatal("no room opportunity")
				}
				id = next.AgentID
				if _, err := s.stateStore.BeginThinkTankAttempt(state.ThinkTankBegin{RoomID: room, Revision: d.Room.Revision,
					AgentID: id, Turn: next.Turn, Generation: s.registry.Generation(id), TurnID: "interrupted-turn"}); err != nil {
					t.Fatal(err)
				}
				observe = s.stateStore.ObserveOwnedQuota
			}
			generation := s.registry.Generation(id)
			running, err := s.stateStore.ReadRunning(id)
			if err != nil {
				t.Fatal(err)
			}
			due := time.Now().UTC().Add(-time.Second)
			obs := state.QuotaObservation{AgentID: id, EpisodeID: "refused-after-admission", SourceGeneration: generation, ExecutingTurn: "interrupted-turn", ObservedAt: due.Add(-2 * time.Minute), ResetAt: quotaResetFor(due), DueAt: &due, State: state.QuotaScheduled}
			if owner == "ordinary" {
				obs.Owner = state.QuotaOwner{Kind: "ordinary"}
			}
			q, err := observe(obs)
			if err != nil {
				t.Fatal(err)
			}
			if owner == "room" {
				// The fixture injects quota evidence directly; record the source
				// turn ending before the next admission.
				if err := s.stateStore.EndConversationTurn(id, state.TurnEnd{Generation: generation, TurnID: "interrupted-turn", Outcome: "quota_blocked"}); err != nil {
					t.Fatal(err)
				}
			}
			// The adapter ignores SIGTERM, so Stop is held inside its grace window:
			// the runtime is stopping but its status is not yet final.
			stopped := make(chan error, 1)
			s.afterQuotaAdmission = func(agentID string) {
				go func() { stopped <- s.registry.Stop(context.Background(), agentID) }()
				deadline := time.Now().Add(5 * time.Second)
				for {
					if _, err := os.Stat(termLog); err == nil {
						return
					}
					if time.Now().After(deadline) {
						t.Error("adapter never received SIGTERM")
						return
					}
					time.Sleep(5 * time.Millisecond)
				}
			}
			if tc.failHold {
				rejectQuotaRefusalHold(t, s)
			}
			s.startQuotaContinuation(context.Background(), q)
			_ = syscall.Kill(-running.PID, syscall.SIGKILL)
			if err := <-stopped; err != nil {
				t.Fatalf("stop: %v", err)
			}
			got, err := s.stateStore.GetQuota(id)
			if err != nil {
				t.Fatal(err)
			}
			if tc.failHold {
				if got.State != state.QuotaClaimed || !got.ProviderStarted || got.ReasonCode != "" {
					t.Fatalf("hold failure did not leave an admitted claim: %+v", got)
				}
				// A second write failure must still leave the refusal eligible for repair.
				if err := s.quotaContinuation.repair(t.Context()); err != nil {
					t.Fatal(err)
				}
				allowQuotaRefusalHold(t, s)
				if tc.replace {
					obs.EpisodeID = "replacement"
					replacement, err := observe(obs)
					if err != nil || replacement.EpisodeID != obs.EpisodeID {
						t.Fatalf("replace refused episode: %+v, %v", replacement, err)
					}
					const replacementAttempt = "replacement-attempt"
					if err := s.stateStore.ClaimQuota(id, replacement.EpisodeID, replacement.Revision, replacementAttempt); err != nil {
						t.Fatal(err)
					}
					if err := s.stateStore.MarkQuotaProviderStarted(id, replacement.EpisodeID, replacement.Revision+1,
						replacementAttempt, "replacement-generation", "replacement-turn"); err != nil {
						t.Fatal(err)
					}
					if err := s.quotaContinuation.repair(t.Context()); err != nil {
						t.Fatal(err)
					}
					got, err := s.stateStore.GetQuota(id)
					if err != nil || got.EpisodeID != replacement.EpisodeID || got.Revision != replacement.Revision+2 ||
						got.State != state.QuotaClaimed || !got.ProviderStarted || got.ReasonCode != "" {
						t.Fatalf("refusal settled replacement: %+v, %v", got, err)
					}
					if n := promptCount(t, log); n != 0 {
						t.Fatalf("provider prompts=%d", n)
					}
					return
				}
				if err := s.quotaContinuation.repair(t.Context()); err != nil {
					t.Fatal(err)
				}
				got, err = s.stateStore.GetQuota(id)
				if err != nil {
					t.Fatal(err)
				}
			}
			if got.State != state.QuotaNeedsAttention || got.ReasonCode != "provider_start_failed" {
				t.Fatalf("quota=%+v", got)
			}
			if got.DueAt != nil || got.NoticeKey != "" || got.SuccessConfirmed {
				t.Fatalf("refusal authorized dispatch or notice: %+v", got)
			}
			if n := promptCount(t, log); n != 0 {
				t.Fatalf("provider prompts=%d", n)
			}
		})
	}
}

func rejectQuotaRefusalHold(t *testing.T, s *Server) {
	t.Helper()
	if _, err := s.stateStore.DB().Exec(`CREATE TRIGGER fail_quota_refusal_hold BEFORE UPDATE ON quota_intents
WHEN OLD.provider_started=1 AND NEW.state='needs_attention' BEGIN SELECT RAISE(FAIL, 'injected refusal hold failure'); END`); err != nil {
		t.Fatal(err)
	}
}

func allowQuotaRefusalHold(t *testing.T, s *Server) {
	t.Helper()
	if _, err := s.stateStore.DB().Exec(`DROP TRIGGER fail_quota_refusal_hold`); err != nil {
		t.Fatal(err)
	}
}

// PERR-2, FS-01.R44/TS-04.R88: a claimed continuation whose provider turn ends
// in a terminal non-quota failure (exhausted 429 retries, reported with
// end_turn) holds needs-attention instead of confirming recovery, and the
// failure stays visible in the durable transcript.
func TestQuotaContinuationTerminalProviderFailureHoldsEpisode(t *testing.T) {
	t.Setenv("FAKEACP_CAPS", "1")
	t.Setenv("FAKEACP_FAILURE_RESULT", `{"id":"turn-429:error","revision":1,"category":"limit","severity":"error","title":"exceeded retry limit, last status: 429 Too Many Requests","actions":["retry"]}`)
	s, ts, log := activationTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	due := time.Now().UTC().Add(-time.Second)
	q, err := s.stateStore.ObserveQuota(state.QuotaObservation{AgentID: id, EpisodeID: "rate-limited-continuation", SourceGeneration: s.registry.Generation(id), ExecutingTurn: "interrupted-turn", Owner: state.QuotaOwner{Kind: "ordinary"}, ObservedAt: due.Add(-2 * time.Minute), ResetAt: quotaResetFor(due), DueAt: &due, State: state.QuotaScheduled})
	if err != nil {
		t.Fatal(err)
	}
	s.startQuotaContinuation(context.Background(), q)
	waitPrompts(t, log, 1)
	waitStatus(t, s, id, "error")
	if q, err = s.stateStore.GetQuota(id); err != nil || q.State != state.QuotaNeedsAttention || q.ReasonCode != "non_quota_failure" {
		t.Fatalf("quota after failed continuation = %+v, %v; want needs_attention/non_quota_failure", q, err)
	}
	visible := false
	for _, ev := range readEvents(t, s, id) {
		var data runtime.ErrorData
		if ev.Type == runtime.EvError && json.Unmarshal(ev.Data, &data) == nil && data.Message == "exceeded retry limit, last status: 429 Too Many Requests" {
			visible = true
		}
	}
	if !visible {
		t.Fatal("terminal provider failure missing from the durable transcript")
	}
}

// FS-01.A25: a provider terminal quota preserves an exclusive live assignment;
// subsequent recovery uses that same task and assignee and records no result.
func TestQuotaTaskAssignmentSurvivesProviderInterruptionAndRestart(t *testing.T) {
	t.Setenv("FAKEACP_CAPS", "1")
	t.Setenv("FAKEACP_FAILURE_RESULT", `{"id":"quota-terminal","revision":1,"category":"limit","severity":"error","title":"Account quota exhausted","actions":[]}`)
	s, _, log := activationTestServer(t)
	task := newLaunchTask(t, s, "unfinished quota work")
	// Two inputs accepted during starting: the first turn claims only the
	// oldest; the quota continuation must carry the remaining receipt once.
	s.registry.SetTaskTurnPreparer(func(agentID, generation, turnID string, launched bool) (runtime.TaskTurn, error) {
		if launched {
			for _, id := range []string{"first-correction", "remaining-correction"} {
				if _, ok, err := s.stateStore.QueueAssignmentInput(state.AttachmentReceipt{
					AgentID: agentID, RequestID: id, PayloadHash: id, Action: "prompt", MessageJSON: `{"text":"` + id + `"}`,
				}); err != nil || !ok {
					t.Fatalf("queue assignment input = %v, %v", ok, err)
				}
			}
		}
		return s.tasks.PrepareTaskTurn(agentID, generation, turnID, launched)
	})
	s.dispatchReadyTasks(context.Background())
	task = waitTaskState(t, s, task.TaskID, state.TaskRunning)
	deadline := time.Now().Add(5 * time.Second)
	var q state.QuotaIntent
	for {
		var err error
		q, err = s.stateStore.GetQuota(task.AssignedAgentID)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("quota episode absent: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if q.Owner.Kind != "task" || q.Owner.TaskID != task.TaskID || q.NextAction != state.QuotaActionCheck || q.ResetAt != nil {
		t.Fatalf("lost owner: %+v", q)
	}
	if err := s.tasks.RecoverTasks(context.Background()); err != nil {
		t.Fatal(err)
	}
	task, err := s.stateStore.ReadTask(task.TaskID)
	if err != nil || task.State != state.TaskRunning || task.Outcome != "" || task.AssignedAgentID != q.AgentID {
		t.Fatalf("restart changed assignment: %+v %v", task, err)
	}
	reset := time.Now().UTC().Add(40 * time.Millisecond)
	due := reset.Add(state.QuotaResetBuffer)
	q, err = s.stateStore.ObserveQuota(state.QuotaObservation{AgentID: q.AgentID, EpisodeID: q.EpisodeID, SourceGeneration: q.SourceGeneration, ExecutingTurn: q.ExecutingTurn, Owner: q.Owner, ObservedAt: q.ObservedAt, ResetAt: &reset, DueAt: &due, State: state.QuotaScheduled})
	if err != nil {
		t.Fatal(err)
	}
	// Fast-forward past the reset buffer rather than sleeping a real minute.
	if _, err := s.stateStore.DB().Exec(`UPDATE quota_intents SET due_at=? WHERE agent_id=?`, reset.UTC().Format(time.RFC3339), q.AgentID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Until(reset) + time.Millisecond)
	// The interrupted turn must have released the runtime, or the continuation
	// defers as busy until a dispatcher tick this fixture does not run.
	waitTurnReleased(t, s, q.AgentID)
	s.startQuotaContinuation(context.Background(), q)
	waitPrompts(t, log, 2)
	// The provider records the request before the runtime settles its receipt.
	waitTurnReleased(t, s, q.AgentID)
	if got := promptCount(t, log); got != 2 {
		t.Fatalf("provider prompts after quota continuation = %d, want 2", got)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	facts := assignmentFacts(t, promptTextAt(t, raw, 1), "Chuck task continuation of your assignment from the person. Original instruction:\n\nplease do unfinished quota work\n\n")
	if facts["task_id"] != task.TaskID || facts["execution_handle"] != task.ExecutionHandle || task.ExecutionHandle == "" {
		t.Fatalf("quota continuation facts = %v, want same task and handle %+v", facts, task)
	}
	var frame struct {
		Prompt []struct {
			Text string `json:"text"`
		} `json:"prompt"`
	}
	if err := json.Unmarshal([]byte(strings.Split(strings.TrimSpace(string(raw)), "\n")[1]), &frame); err != nil {
		t.Fatal(err)
	}
	if len(frame.Prompt) != 3 || !strings.HasPrefix(frame.Prompt[1].Text, "The person sent this message for your assignment") || frame.Prompt[2].Text != "remaining-correction" {
		t.Fatalf("quota continuation did not carry separately attributed queued input: %+v", frame.Prompt)
	}
	if receipt, err := s.stateStore.AttachmentReceipt(task.AssignedAgentID, "remaining-correction"); err != nil || receipt.Delivery != "submitted" || receipt.AssignmentTaskID != "" {
		t.Fatalf("queued input did not move to its provider turn: %+v, %v", receipt, err)
	}
	task, err = s.stateStore.ReadTask(task.TaskID)
	if err != nil || task.State != state.TaskRunning || task.Outcome != "" || task.AssignedAgentID != q.AgentID {
		t.Fatalf("continuation replaced assignment: %+v %v", task, err)
	}
}

// quotaResetFor is the latest reset a continuation due at due may follow.
func quotaResetFor(due time.Time) *time.Time {
	reset := due.Add(-state.QuotaResetBuffer)
	return &reset
}

// ARCH-QUOTA-5, FS-01.R44/TS-10.R40: a policy reread failure after the durable
// claim defers that exact unstarted claim with a visible reason, so repairing
// the configuration lets the ordinary due sweep admit it again without restart.
func TestQuotaPolicyReadFailureDefersClaim(t *testing.T) {
	for _, action := range []string{state.QuotaActionContinue, state.QuotaActionCheck} {
		t.Run(action, func(t *testing.T) {
			s := testServer(t, true)
			q := seedQuotaHTTP(t, s, "policy-"+action)
			if _, err := s.stateStore.DB().Exec(`UPDATE quota_intents SET next_action=?, due_at=? WHERE agent_id=?`,
				action, time.Now().UTC().Add(-time.Second).Format(time.RFC3339), q.AgentID); err != nil {
				t.Fatal(err)
			}
			q, _ = s.stateStore.GetQuota(q.AgentID)
			claimed, ok := s.quotaDue.claimDueQuota(q)
			if !ok {
				t.Fatal("claim refused")
			}
			path := filepath.Join(s.configStore.Home(), "config.json")
			cfg, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			if action == state.QuotaActionCheck {
				if _, ok := s.admitQuotaCheck(claimed, runtime.QuotaCheckSpec{}, nil); ok {
					t.Fatal("check admitted with an unreadable policy")
				}
			} else {
				s.startQuotaContinuation(context.Background(), claimed)
			}
			if err := os.WriteFile(path, cfg, 0o600); err != nil {
				t.Fatal(err)
			}
			fresh, err := s.stateStore.GetQuota(q.AgentID)
			if err != nil {
				t.Fatal(err)
			}
			due, err := s.stateStore.DueQuotaIntents(time.Now().UTC().Add(time.Hour), 8)
			if err != nil {
				t.Fatal(err)
			}
			if fresh.State != state.QuotaDeferred || fresh.ReasonCode != "store_failure" || fresh.ProviderStarted || len(due) != 1 {
				t.Fatalf("after policy read failure: %+v due=%d; want a deferred, re-admittable claim", fresh, len(due))
			}
		})
	}
}

// EXEC-5, TS-01.R49/INV §18: a non-NotFound owner read failure after the durable
// claim defers that unstarted claim ("store_failure") instead of leaving it
// claimed outside the due scan until restart; the next due pass admits it again.
func TestQuotaOwnerReadFailureDefersClaim(t *testing.T) {
	s := testServer(t, true)
	q := seedQuotaHTTP(t, s, "owner-read-failure")
	// Task-owned, so the admission read consults task_lineage.
	if _, err := s.stateStore.DB().Exec(`UPDATE quota_intents SET owner_json='{"kind":"task","task_id":"t-owner-read"}', due_at=? WHERE agent_id=?`,
		time.Now().UTC().Add(-time.Second).Format(time.RFC3339), q.AgentID); err != nil {
		t.Fatal(err)
	}
	q, err := s.stateStore.GetQuota(q.AgentID)
	if err != nil || q.Owner.Kind != "task" {
		t.Fatalf("seed owner: %+v %v", q, err)
	}
	claimed, ok := s.quotaDue.claimDueQuota(q)
	if !ok {
		t.Fatal("claim refused")
	}
	if claimed.State != state.QuotaClaimed {
		t.Fatalf("claim state = %s", claimed.State)
	}
	// Make the post-claim owner read fail with a non-NotFound error.
	if _, err := s.stateStore.DB().Exec(`ALTER TABLE task_lineage RENAME TO task_lineage_broken`); err != nil {
		t.Fatal(err)
	}
	s.startQuotaContinuation(context.Background(), claimed)
	if _, err := s.stateStore.DB().Exec(`ALTER TABLE task_lineage_broken RENAME TO task_lineage`); err != nil {
		t.Fatal(err)
	}
	fresh, err := s.stateStore.GetQuota(q.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.State != state.QuotaDeferred || fresh.ReasonCode != "store_failure" || fresh.ProviderStarted {
		t.Fatalf("after owner read failure: %+v; want deferred/store_failure", fresh)
	}
	// Once the read succeeds, the due sweep (past the retry delay) claims it again.
	due, err := s.stateStore.DueQuotaIntents(time.Now().UTC().Add(time.Hour), 8)
	if err != nil || len(due) != 1 || due[0].AgentID != q.AgentID {
		t.Fatalf("due after defer = %+v %v; want the deferred claim", due, err)
	}
	if _, err := s.stateStore.DB().Exec(`UPDATE quota_intents SET due_at=? WHERE agent_id=?`, time.Now().UTC().Add(-time.Second).Format(time.RFC3339), q.AgentID); err != nil {
		t.Fatal(err)
	}
	fresh, _ = s.stateStore.GetQuota(q.AgentID)
	if again, ok := s.quotaDue.claimDueQuota(fresh); !ok || again.State != state.QuotaClaimed {
		t.Fatalf("re-admission = %+v ok=%v; want claimed", again, ok)
	}
}
