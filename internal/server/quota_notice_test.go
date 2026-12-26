package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// FS-01.A27: permission-pending tool intent, metadata and stale/child events
// cannot corroborate automatic continuation; actual root execution can.
func TestQuotaProgressRequiresExecutingRootActivity(t *testing.T) {
	for _, tc := range []struct {
		name, typ, body string
		child           bool
		want            bool
	}{
		{"pending tool", runtime.EvToolCall, `{"tool_call_id":"tool-1","name":"Read","status":"pending"}`, false, false},
		{"executing tool", runtime.EvToolCall, `{"tool_call_id":"tool-1","name":"Read","status":"in_progress"}`, false, true},
		{"root text", runtime.EvAssistantText, `{"delta":"Started"}`, false, true},
		{"empty text", runtime.EvAssistantText, `{"delta":""}`, false, false},
		{"child text", runtime.EvAssistantText, `{"delta":"Started"}`, true, false},
		{"notice", runtime.EvNotice, `{"severity":"info","title":"Retrying"}`, false, false},
	} {
		ev := runtime.Event{AgentID: "agent", Generation: "generation", TurnID: "turn", Type: tc.typ, Data: json.RawMessage(tc.body)}
		if tc.child {
			ev.ActivityID = "child"
		}
		if got := qualifyingQuotaProgress(ev); got != tc.want {
			t.Fatalf("%s progress=%v, want %v", tc.name, got, tc.want)
		}
	}
}

func seedQuotaNoticeClaim(t *testing.T, s *Server, id string, confirmed bool) state.QuotaIntent {
	t.Helper()
	q := seedStartedQuotaNoticeClaim(t, s, id)
	key := state.QuotaNoticeKey(q)
	if err := s.stateStore.MarkQuotaNotice(id, q.EpisodeID, q.Revision, q.AttemptToken, key); err != nil {
		t.Fatal(err)
	}
	q, err := s.stateStore.GetQuota(id)
	if err != nil {
		t.Fatal(err)
	}
	if confirmed {
		if err := s.stateStore.ConfirmQuotaSuccess(id, q.EpisodeID, q.Revision, q.AttemptToken, q.ContinuedGeneration, q.ContinuedTurn, key); err != nil {
			t.Fatal(err)
		}
		q, err = s.stateStore.GetQuota(id)
		if err != nil {
			t.Fatal(err)
		}
	}
	return q
}

func seedStartedQuotaNoticeClaim(t *testing.T, s *Server, id string) state.QuotaIntent {
	t.Helper()
	if err := s.indexer.UpsertSessionMeta(id, runtime.SessionMetaData{
		Name: id, Role: "default", Project: "my-app", Backend: "claude", Model: "sonnet", Interface: "chat", CreatedAt: time.Now().UTC().Add(-time.Hour).Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.stateStore.WriteAgent(state.Agent{AgentID: id, Name: id, Role: "default", Project: "my-app", Backend: "claude", Model: "sonnet", Interface: "chat", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	// Claims are admitted through due schedules; due follows the known reset,
	// which has elapsed since the observation.
	observed := now.Add(-2 * time.Minute)
	reset := now.Add(-90 * time.Second)
	due := now.Add(-time.Second)
	q, err := s.stateStore.ObserveQuota(state.QuotaObservation{AgentID: id, EpisodeID: "notice-episode", SourceGeneration: "source-gen", ExecutingTurn: "source-turn", Owner: state.QuotaOwner{Kind: "ordinary"}, ObservedAt: observed, ResetAt: &reset, DueAt: &due, State: state.QuotaScheduled})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.stateStore.ClaimQuota(id, q.EpisodeID, q.Revision, "notice-attempt"); err != nil {
		t.Fatal(err)
	}
	q, err = s.stateStore.GetQuota(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.stateStore.MarkQuotaProviderStarted(id, q.EpisodeID, q.Revision, q.AttemptToken, "continued-gen", "continued-turn"); err != nil {
		t.Fatal(err)
	}
	q, err = s.stateStore.GetQuota(id)
	if err != nil {
		t.Fatal(err)
	}
	w, err := transcript.Open(s.configStore.Home(), id, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return q
}

// FS-01.A27: an empty successful turn must leave an atomic receipt even
// when the transcript writer fails. Stores from before the repair can have
// success without a key, with or without a previous restart's uncertain hold.
func TestQuotaNoticeRepairsEmptySuccessAcrossRestart(t *testing.T) {
	for _, scenario := range []string{"writer interrupted", "legacy claimed", "legacy uncertain"} {
		t.Run(scenario, func(t *testing.T) {
			s := testServer(t, true)
			q := seedStartedQuotaNoticeClaim(t, s, "empty-continuation")
			seedQuotaNoticeRecoveryInputs(t, s, q)
			if scenario == "writer interrupted" {
				// Reject any split write of terminal success before its key.
				if _, err := s.stateStore.DB().Exec(`CREATE TRIGGER require_success_notice_key
BEFORE UPDATE OF success_confirmed ON quota_intents WHEN NEW.success_confirmed=1 AND NEW.notice_key=''
BEGIN SELECT RAISE(ABORT, 'missing notice key'); END`); err != nil {
					t.Fatal(err)
				}
				unavailable := errors.New("transcript unavailable")
				s.quotaContinuation.persistNotice = func(state.QuotaIntent) error { return unavailable }
				if err := s.quotaTurns.settleTurn(q.AgentID, q.ContinuedGeneration, q.ContinuedTurn, nil, true); !errors.Is(err, unavailable) {
					t.Fatalf("empty completion error = %v, want transcript failure after atomic receipt", err)
				}
				got, err := s.stateStore.GetQuota(q.AgentID)
				if err != nil || !got.SuccessConfirmed || got.NoticeKey == "" || got.NoticeConfirmed {
					t.Fatalf("empty completion receipt = %+v, err=%v", got, err)
				}
			} else {
				if _, err := s.stateStore.DB().Exec(`UPDATE quota_intents SET success_confirmed=1 WHERE agent_id=?`, q.AgentID); err != nil {
					t.Fatal(err)
				}
				if scenario == "legacy uncertain" {
					if err := s.stateStore.HoldQuota(q.AgentID, q.EpisodeID, q.Revision, q.AttemptToken, "uncertain_delivery"); err != nil {
						t.Fatal(err)
					}
				}
			}
			s = reopenQuotaNoticeServer(t, s)
			got, err := s.stateStore.GetQuota(q.AgentID)
			if err != nil || got.State != state.QuotaContinued || got.ReasonCode != "" || !got.SuccessConfirmed || !got.NoticeConfirmed {
				t.Fatalf("recovered empty completion = %+v, err=%v", got, err)
			}
			assertSingleQuotaNotice(t, s, got)
			assertQuotaInputRecovery(t, s, q.AgentID, "interrupted-input", "settled")
			assertQuotaInputRecovery(t, s, q.AgentID, "other-input", "offered")
		})
	}
}

// FS-01.A27: fail the notice append after qualifying progress, then settle a
// non-quota failure. The notice survives both the hold and episode replacement.
func TestQuotaNoticeRepairsFailedProgressAcrossRestart(t *testing.T) {
	for _, replace := range []bool{false, true} {
		t.Run(fmt.Sprintf("replace=%t", replace), func(t *testing.T) {
			s := testServer(t, true)
			q := seedStartedQuotaNoticeClaim(t, s, "failed-progress")
			seedQuotaNoticeRecoveryInputs(t, s, q)
			unavailable := errors.New("transcript unavailable")
			s.quotaContinuation.persistNotice = func(state.QuotaIntent) error { return unavailable }
			ev := runtime.Event{AgentID: q.AgentID, Generation: q.ContinuedGeneration, TurnID: q.ContinuedTurn,
				Type: runtime.EvAssistantText, Data: json.RawMessage(`{"delta":"progress before failure"}`)}
			if err := s.quotaContinuation.confirmProgress(ev); !errors.Is(err, unavailable) {
				t.Fatalf("progress error = %v, want transcript failure", err)
			}
			if err := s.quotaTurns.settleTurn(q.AgentID, q.ContinuedGeneration, q.ContinuedTurn, nil, false); err != nil {
				t.Fatal(err)
			}
			held, err := s.stateStore.GetQuota(q.AgentID)
			if err != nil || held.State != state.QuotaNeedsAttention || held.ReasonCode != "non_quota_failure" || held.NoticeKey == "" {
				t.Fatalf("non-quota failure = %+v, err=%v", held, err)
			}
			if replace {
				if err := s.quotaTurns.settleTurn(q.AgentID, "new-generation", "new-turn", &runtime.QuotaEvidence{FailureID: "new-quota"}, false); err != nil {
					t.Fatal(err)
				}
			}
			before, err := s.stateStore.GetQuota(q.AgentID)
			if err != nil || replace && before.EpisodeID == q.EpisodeID {
				t.Fatalf("pre-restart episode = %+v, err=%v", before, err)
			}
			s = reopenQuotaNoticeServer(t, s)
			assertSingleQuotaNotice(t, s, held)
			after, err := s.stateStore.GetQuota(q.AgentID)
			if err != nil || after.EpisodeID != before.EpisodeID || after.State != before.State ||
				after.ReasonCode != before.ReasonCode || after.SuccessConfirmed ||
				(replace && (after.Revision != before.Revision || after.NoticeKey != "")) ||
				(!replace && !after.NoticeConfirmed) {
				t.Fatalf("notice repair changed settlement: before=%+v after=%+v err=%v", before, after, err)
			}
			assertQuotaInputRecovery(t, s, q.AgentID, "interrupted-input", "offered")
			assertQuotaInputRecovery(t, s, q.AgentID, "other-input", "offered")
		})
	}
}

func TestQuotaNoticeRepairVisitsPastFailedBatchAndWraps(t *testing.T) {
	s := testServer(t, true)
	var claims []state.QuotaIntent
	for i := range 9 {
		claims = append(claims, seedQuotaNoticeClaim(t, s, fmt.Sprintf("repair-%02d", i), true))
	}
	original := s.quotaContinuation.persistNotice
	blocked := true
	var visits []string
	s.quotaContinuation.persistNotice = func(q state.QuotaIntent) error {
		visits = append(visits, q.AgentID)
		if blocked && q.AgentID != claims[8].AgentID {
			return errors.New("writer unavailable")
		}
		return original(q)
	}
	sweep := func() {
		t.Helper()
		visits = nil
		if err := s.quotaContinuation.repair(t.Context()); err != nil || len(visits) > 8 {
			t.Fatalf("bounded sweep visited %v: %v", visits, err)
		}
	}
	sweep()
	sweep()
	got, err := s.stateStore.GetQuota(claims[8].AgentID)
	if err != nil || got.State != state.QuotaContinued {
		t.Fatalf("healthy ninth continuation was starved: %+v, err=%v", got, err)
	}
	blocked = false
	sweep()
	sweep()
	for _, q := range claims {
		got, err := s.stateStore.GetQuota(q.AgentID)
		if err != nil || got.State != state.QuotaContinued {
			t.Fatalf("previously unavailable writer did not recover: %+v, err=%v", got, err)
		}
		assertSingleQuotaNotice(t, s, q)
	}
}

// TS-01.R76/R80: failed claim recovery prevents notice repair and readiness.
func TestQuotaStartupStopsBeforeNoticeRepairOnClaimFailure(t *testing.T) {
	s := testServer(t, true)
	seedStartedQuotaNoticeClaim(t, s, "interrupted-continuation")
	q := seedQuotaNoticeClaim(t, s, "pending-notice", true)
	if _, err := s.stateStore.DB().Exec(`CREATE TRIGGER reject_quota_recovery
BEFORE UPDATE ON quota_intents WHEN OLD.agent_id='interrupted-continuation'
BEGIN SELECT RAISE(ABORT, 'injected quota claim recovery failure'); END`); err != nil {
		t.Fatal(err)
	}
	s.OnReady = func() error {
		t.Error("startup published readiness after quota claim recovery failed")
		return nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := s.recoverAndPublish(ctx); err == nil || !strings.Contains(err.Error(), "recover quota continuation: injected quota claim recovery failure") {
		t.Fatalf("startup error = %v, want quota claim recovery failure", err)
	}
	got, err := s.stateStore.GetQuota(q.AgentID)
	if err != nil || got.State != state.QuotaClaimed || got.NoticeConfirmed {
		t.Fatalf("startup altered the pending notice after claim recovery failed: %+v, err=%v", got, err)
	}
	events, err := transcript.ReadFile(s.configStore.Home(), q.AgentID, transcript.ReadOptions{Raw: true})
	if err != nil || len(events) != 0 {
		t.Fatalf("startup wrote transcript events after claim recovery failed: %+v, err=%v", events, err)
	}
}

func reopenQuotaNoticeServer(t *testing.T, s *Server) *Server {
	t.Helper()
	if err := s.stateStore.Close(); err != nil {
		t.Fatal(err)
	}
	store, err := state.Open(s.configStore.Home())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	reopened := New(s.configStore, store, runtime.NewRegistry(store), config.DefaultConfig(), s.log)
	if err := reopened.quotaContinuation.recoverQuotaAtStartup(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := reopened.quotaContinuation.repair(t.Context()); err != nil {
		t.Fatal(err)
	}
	return reopened
}

func assertSingleQuotaNotice(t *testing.T, s *Server, q state.QuotaIntent) {
	t.Helper()
	events, err := transcript.ReadFile(s.configStore.Home(), q.AgentID, transcript.ReadOptions{Raw: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Type != runtime.EvNotice {
		t.Fatalf("want one notice and no replay, got %+v", events)
	}
	var data runtime.NoticeData
	if err := json.Unmarshal(events[0].Data, &data); err != nil || data.Origin != "chuck" ||
		q.NoticeKey == "" || data.ContinuationAttempt != q.NoticeKey || data.Title != runtime.QuotaContinuationNoticeTitle {
		t.Fatalf("invalid continuation notice: %+v, err=%v", data, err)
	}
}

func seedQuotaNoticeRecoveryInputs(t *testing.T, s *Server, q state.QuotaIntent) {
	t.Helper()
	for request, chain := range map[string]string{"interrupted-input": q.ChainID, "other-input": "other-chain"} {
		if err := s.stateStore.CreateAttachmentReceipt(state.AttachmentReceipt{
			AgentID: q.AgentID, RequestID: request, PayloadHash: request,
			MessageJSON: `{"text":"recover this input","attachments":[]}`, Action: "prompt",
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.stateStore.DB().Exec(`UPDATE attachment_receipts SET delivery='unknown', quota_chain_id=? WHERE agent_id=? AND request_id=?`,
			chain, q.AgentID, request); err != nil {
			t.Fatal(err)
		}
	}
}

func assertQuotaInputRecovery(t *testing.T, s *Server, agentID, requestID, want string) {
	t.Helper()
	if status, err := s.stateStore.AttachmentRecoveryStatus(agentID, requestID); err != nil || status != want {
		t.Fatalf("%s recovery = %q, err=%v; want %q", requestID, status, err, want)
	}
}

func TestQuotaNoticeRepairLeavesReplacementClaim(t *testing.T) {
	s := testServer(t, true)
	q := seedQuotaNoticeClaim(t, s, "quota-notice-replaced", false)
	// Make a replacement visible at the first read after acknowledgement.
	// The replacement has been claimed but has not started its provider turn.
	if _, err := s.stateStore.DB().Exec(`CREATE TRIGGER replace_acknowledged_quota
AFTER UPDATE OF notice_confirmed ON quota_intents WHEN NEW.notice_confirmed=1
BEGIN
  UPDATE quota_intents SET episode_id='replacement', attempt_token='replacement-attempt',
    revision=NEW.revision+2, provider_started=0, continued_generation='', continued_turn='',
    notice_key='', notice_confirmed=0
  WHERE agent_id=NEW.agent_id;
END`); err != nil {
		t.Fatal(err)
	}
	if err := s.quotaContinuation.repair(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, err := s.stateStore.GetQuota(q.AgentID)
	if err != nil || got.EpisodeID != "replacement" || got.AttemptToken != "replacement-attempt" ||
		got.State != state.QuotaClaimed || got.Revision != q.Revision+3 || got.ProviderStarted || got.NoticeKey != "" {
		t.Fatalf("repair changed the replacement claim: %+v, err=%v", got, err)
	}
}

func TestQuotaNoticeAcknowledgesReplacementDuringWrite(t *testing.T) {
	s := testServer(t, true)
	q := seedQuotaNoticeClaim(t, s, "quota-replaced-during-write", false)
	persist := s.quotaContinuation.persistNotice
	var replacement state.QuotaIntent
	s.quotaContinuation.persistNotice = func(receipt state.QuotaIntent) error {
		var err error
		replacement, err = s.stateStore.ObserveQuota(state.QuotaObservation{
			AgentID: q.AgentID, EpisodeID: "new-episode", SourceGeneration: "new-generation",
			ExecutingTurn: "new-turn", ObservedAt: time.Now().UTC(), State: state.QuotaUnknownReset,
			Owner: state.QuotaOwner{Kind: "ordinary"},
		})
		if err != nil {
			return err
		}
		return persist(receipt)
	}
	if err := s.quotaContinuation.repair(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, err := s.stateStore.GetQuota(q.AgentID)
	if err != nil || got.EpisodeID != "new-episode" || got.Revision != replacement.Revision || got.NoticeKey != "" {
		t.Fatalf("acknowledgement changed the replacement: %+v, err=%v", got, err)
	}
	if pending, err := s.stateStore.PendingQuotaNotices(state.QuotaNoticeCursor{}, 1); err != nil || len(pending) != 0 {
		t.Fatalf("acknowledged notice still pending: %+v, err=%v", pending, err)
	}
	assertSingleQuotaNotice(t, s, q)
}

func TestQuotaNoticeRepairHoldsProgressWithoutSuccessReceipt(t *testing.T) {
	s := testServer(t, true)
	q := seedQuotaNoticeClaim(t, s, "quota-notice-progress", false)
	if err := s.quotaContinuation.repair(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := s.stateStore.GetQuota(q.AgentID)
	if err != nil || got.State != state.QuotaNeedsAttention || got.ReasonCode != "uncertain_delivery" {
		t.Fatalf("progress-only recovery: %+v err=%v", got, err)
	}
	events, err := transcript.ReadFile(s.configStore.Home(), q.AgentID, transcript.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, ev := range events {
		if ev.Type != runtime.EvNotice {
			continue
		}
		var n runtime.NoticeData
		if json.Unmarshal(ev.Data, &n) == nil && n.ContinuationAttempt == q.NoticeKey {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("repaired continuation notices=%d, want one", count)
	}
	if err := s.quotaContinuation.repair(context.Background()); err != nil {
		t.Fatal(err)
	}
	events, _ = transcript.ReadFile(s.configStore.Home(), q.AgentID, transcript.ReadOptions{})
	count = 0
	for _, ev := range events {
		if ev.Type == runtime.EvNotice {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("notice duplicated on retry: %d", count)
	}
}

func TestQuotaNoticeRepairCompletesOnlyConfirmedSuccess(t *testing.T) {
	s := testServer(t, true)
	q := seedQuotaNoticeClaim(t, s, "quota-notice-success", true)
	busEvents, unsubscribe := s.eventBus.Subscribe()
	defer unsubscribe()
	progress, _ := json.Marshal(runtime.AssistantTextData{Delta: "visible reply"})
	ev := runtime.Event{AgentID: q.AgentID, Generation: q.ContinuedGeneration, TurnID: q.ContinuedTurn, Type: runtime.EvAssistantText, Data: progress}
	if err := s.quotaContinuation.confirmProgress(ev); err != nil {
		t.Fatal(err)
	}
	if err := s.quotaContinuation.confirmProgress(ev); err != nil {
		t.Fatal(err)
	}
	if err := s.quotaContinuation.repair(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := s.stateStore.GetQuota(q.AgentID)
	if err != nil || got.State != state.QuotaContinued {
		t.Fatalf("confirmed recovery: %+v err=%v", got, err)
	}
	events, err := transcript.ReadFile(s.configStore.Home(), q.AgentID, transcript.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, ev := range events {
		if ev.Type == runtime.EvNotice {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("confirmed recovery notices=%d, want one", count)
	}
	busNotices := 0
	for {
		select {
		case event := <-busEvents:
			if event.Type != "new_message" {
				continue
			}
			if runtimeEvent, ok := event.Data.(runtime.Event); ok && runtimeEvent.Type == runtime.EvNotice {
				busNotices++
			}
		default:
			if busNotices != 1 {
				t.Fatalf("published quota notice events=%d, want exactly one", busNotices)
			}
			return
		}
	}
}

func TestQuotaNoticeRepairIndexesOnceAcrossAppendCrash(t *testing.T) {
	for _, tc := range []struct {
		name            string
		alreadyAppended bool
		alreadyIndexed  bool
		laterIndexed    bool
	}{
		{name: "new notice"},
		{name: "transcript append before index", alreadyAppended: true},
		{name: "old live index before receipt", alreadyAppended: true, alreadyIndexed: true},
		{name: "unindexed notice before later event", alreadyAppended: true, laterIndexed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testServer(t, true)
			q := seedQuotaNoticeClaim(t, s, "quota-index-repair", true)
			if tc.alreadyAppended {
				w, err := transcript.Open(s.configStore.Home(), q.AgentID, nil)
				if err != nil {
					t.Fatal(err)
				}
				data, err := json.Marshal(runtime.NoticeData{Severity: "info", Title: runtime.QuotaContinuationNoticeTitle, Origin: "chuck", ContinuationAttempt: q.NoticeKey})
				if err != nil {
					t.Fatal(err)
				}
				ev := runtime.Event{AgentID: q.AgentID, Generation: q.ContinuedGeneration, TurnID: q.ContinuedTurn, Seq: w.NextSeq(), Type: runtime.EvNotice, Data: data, Ts: time.Now().UTC().Format(time.RFC3339)}
				if err := w.Append(ev); err != nil {
					t.Fatal(err)
				}
				if tc.alreadyIndexed {
					if err := s.indexer.OnEvent(q.AgentID, ev); err != nil {
						t.Fatal(err)
					}
				}
				if tc.laterIndexed {
					data, err := json.Marshal(runtime.AssistantTextData{Delta: "later reply"})
					if err != nil {
						t.Fatal(err)
					}
					later := runtime.Event{AgentID: q.AgentID, Generation: q.ContinuedGeneration, TurnID: q.ContinuedTurn, Seq: ev.Seq + 1, Type: runtime.EvAssistantText, Data: data, Ts: time.Now().UTC().Add(time.Second).Format(time.RFC3339)}
					if err := w.Append(later); err != nil {
						t.Fatal(err)
					}
					if err := s.indexer.OnEvent(q.AgentID, later); err != nil {
						t.Fatal(err)
					}
				}
				if err := w.Sync(); err != nil {
					t.Fatal(err)
				}
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.quotaContinuation.repair(context.Background()); err != nil {
				t.Fatal(err)
			}
			events, err := transcript.ReadFile(s.configStore.Home(), q.AgentID, transcript.ReadOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if len(events) < 1 || events[0].Type != runtime.EvNotice {
				t.Fatalf("transcript events=%+v, want notice first", events)
			}
			var count, lastSeq int64
			var updatedAt string
			readIndex := func() {
				t.Helper()
				if err := s.stateStore.DB().QueryRow(`SELECT event_count, last_seq, updated_at FROM sessions WHERE agent_id=?`, q.AgentID).Scan(&count, &lastSeq, &updatedAt); err != nil {
					t.Fatal(err)
				}
			}
			readIndex()
			last := events[len(events)-1]
			if count != int64(len(events)) || lastSeq != last.Seq || !sameInstant(updatedAt, last.Ts) {
				t.Fatalf("index after repair: count=%d seq=%d updated=%s, want %d/%d/%s", count, lastSeq, updatedAt, len(events), last.Seq, last.Ts)
			}
			if err := s.quotaContinuation.repair(context.Background()); err != nil {
				t.Fatal(err)
			}
			readIndex()
			if count != int64(len(events)) || lastSeq != last.Seq || !sameInstant(updatedAt, last.Ts) {
				t.Fatalf("index changed on retry: count=%d seq=%d updated=%s", count, lastSeq, updatedAt)
			}
		})
	}
}

func TestQuotaNoticeRepairRetriesFailedIndexTransaction(t *testing.T) {
	s := testServer(t, true)
	q := seedQuotaNoticeClaim(t, s, "quota-index-failure", true)
	busEvents, unsubscribe := s.eventBus.Subscribe()
	defer unsubscribe()
	countPublishedNotices := func() int {
		count := 0
		for {
			select {
			case event := <-busEvents:
				if notice, ok := event.Data.(runtime.Event); ok && notice.Type == runtime.EvNotice {
					count++
				}
			default:
				return count
			}
		}
	}
	if _, err := s.stateStore.DB().Exec(`CREATE TRIGGER fail_notice_index BEFORE UPDATE OF event_count ON sessions BEGIN SELECT RAISE(FAIL, 'index unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.quotaContinuation.repair(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := s.stateStore.GetQuota(q.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	if got.NoticeConfirmed {
		t.Fatal("notice receipt acknowledged without session metadata")
	}
	// The canonical record committed, so it is history and published once;
	// only its receipt waits for the index (TS-01.R39, TS-02.R52).
	if count := countPublishedNotices(); count != 1 {
		t.Fatalf("notices published at canonical commit=%d, want one", count)
	}
	if _, err := s.stateStore.DB().Exec(`DROP TRIGGER fail_notice_index`); err != nil {
		t.Fatal(err)
	}
	if err := s.quotaContinuation.repair(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err = s.stateStore.GetQuota(q.AgentID)
	if err != nil || !got.NoticeConfirmed || got.State != state.QuotaContinued {
		t.Fatalf("recovered notice receipt: %+v err=%v", got, err)
	}
	if count := countPublishedNotices(); count != 0 {
		t.Fatalf("index repair republished the notice %d times, want zero", count)
	}
	if err := s.quotaContinuation.repair(context.Background()); err != nil {
		t.Fatal(err)
	}
	if count := countPublishedNotices(); count != 0 {
		t.Fatalf("duplicate notice publications on repeat repair=%d", count)
	}
	events, err := transcript.ReadFile(s.configStore.Home(), q.AgentID, transcript.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var count, lastSeq int64
	if err := s.stateStore.DB().QueryRow(`SELECT event_count, last_seq FROM sessions WHERE agent_id=?`, q.AgentID).Scan(&count, &lastSeq); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || count != 1 || lastSeq != events[0].Seq {
		t.Fatalf("after retry: transcript=%d events, index count=%d seq=%d", len(events), count, lastSeq)
	}
}
