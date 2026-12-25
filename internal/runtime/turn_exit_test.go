package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/state/statetest"
)

func (as *agentState) setExecTurn(turnID string) {
	as.mu.Lock()
	defer as.mu.Unlock()
	as.setExecTurnLocked(turnID)
}

type receiptLog struct {
	mu sync.Mutex
	m  map[string]string
}

func trackReceipts(c *ChatRuntime) *receiptLog {
	r := &receiptLog{m: map[string]string{}}
	record := func(_ string, id, outcome string) {
		r.mu.Lock()
		r.m[id] = outcome
		r.mu.Unlock()
	}
	c.SetMessageOutcomeHandler(func(agentID, id, outcome string) error {
		record(agentID, id, outcome)
		return nil
	})
	c.SetMessageTransitionObserver(record)
	return r
}

func (r *receiptLog) get(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.m[id]
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// EXEC-1 (TS-01.R45, INV §19): Stop lands after beginTurn succeeded but before
// the provider send. Nothing was written to the provider, so the submitted
// receipt is released for recovery instead of staying submitted.
func TestStopBeforeSendReleasesSubmittedReceipt(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.Generation = "g"
	ctx := context.Background()
	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	receipts := trackReceipts(c)
	as.cancelMu.Lock() // an in-flight Cancel holds the send
	held, err := c.SendMessageOrHold(ctx, h.AgentID, Message{Text: "A", RequestID: "req-a"})
	if err != nil || held {
		as.cancelMu.Unlock()
		t.Fatalf("send held=%v err=%v", held, err)
	}
	if rec, err := c.store.AttachmentReceipt(h.AgentID, "req-a"); err != nil || rec.Delivery != "claimed" || !rec.IndexPending {
		as.cancelMu.Unlock()
		t.Fatalf("receipt before Stop = %+v %v, want claimed", rec, err)
	}
	if err := c.Stop(ctx, h.AgentID); err != nil {
		as.cancelMu.Unlock()
		t.Fatal(err)
	}
	as.cancelMu.Unlock()
	waitFor(t, "released receipt", func() bool { return receipts.get("req-a") == "released" })
}

// FS-03.R9, TS-01.R45/R54, INV §5/§19: Cancel wins before writing; the
// receipt is recoverable and the same live runtime accepts the next turn.
func TestCancelBeforePromptWriteReleasesReceiptAndAllowsNextTurn(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	ctx := context.Background()
	logPath := filepath.Join(t.TempDir(), "prompts")
	spec.Env = append(spec.Env, "FAKEACP_PROMPT_LOG="+logPath)
	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Stop(ctx, h.AgentID) })
	as, _ := c.lookup(h.AgentID)
	cancelDone := make(chan error, 1)
	c.beforePromptWrite = func(id string) {
		if id != "cancelled" {
			return
		}
		go func() { _, err := c.Cancel(ctx, h.AgentID); cancelDone <- err }()
		waitFor(t, "Cancel to claim turn", func() bool {
			as.mu.Lock()
			defer as.mu.Unlock()
			return as.turn.cancelledTurnSeq == as.turn.turnSeq
		})
	}
	if _, err := c.SendMessageOrHold(ctx, h.AgentID, Message{Text: "must not send", RequestID: "cancelled"}); err != nil {
		t.Fatal(err)
	}
	if err := <-cancelDone; err != nil {
		t.Fatal(err)
	}
	waitTurnSettled(t, c, h.AgentID)
	rec, err := c.store.AttachmentReceipt(h.AgentID, "cancelled")
	if err != nil || rec.Delivery != "released" || rec.ReleaseReason != "unsent" {
		t.Fatalf("cancelled receipt = %+v, %v; want released unsent", rec, err)
	}
	if raw, _ := os.ReadFile(logPath); len(raw) != 0 {
		t.Fatalf("cancelled prompt reached provider: %s", raw)
	}
	if held, err := c.SendMessageOrHold(ctx, h.AgentID, Message{Text: "next turn", RequestID: "next"}); err != nil || held {
		t.Fatalf("next send = %v, %v", held, err)
	}
	waitTurnSettled(t, c, h.AgentID)
	raw, err := os.ReadFile(logPath)
	if err != nil || strings.Count(string(raw), "\n") != 1 || !strings.Contains(string(raw), "next turn") {
		t.Fatalf("next provider input = %s, %v", raw, err)
	}
}

// EXEC-1 sibling (TS-01.R45, INV §19): Stop lands after preparation recorded the
// prompt submitted but before beginTurn's own start check. The begin refuses,
// and the receipt is released rather than left submitted with no recovery.
func TestStopAfterSubmittedBeforeBeginReleasesReceipt(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	ctx := context.Background()
	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	receipts := trackReceipts(c)
	stopped := make(chan error, 1)
	// Stop wins at the final check before the pre-write commit: nothing is
	// written and the claim is released unsent (TS-01.R54 step 4).
	c.beforePromptWrite = func(id string) {
		if id != "req-a" {
			return
		}
		go func() { stopped <- c.Stop(ctx, h.AgentID) }()
		waitFor(t, "Stop to begin", func() bool {
			as.mu.Lock()
			defer as.mu.Unlock()
			return as.stopping
		})
	}
	_, _ = c.SendMessageOrHold(ctx, h.AgentID, Message{Text: "A", RequestID: "req-a"})
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	waitFor(t, "released receipt", func() bool { return receipts.get("req-a") == "released" })
	rec, err := c.store.AttachmentReceipt(h.AgentID, "req-a")
	if err != nil || rec.Delivery != "released" || rec.ReleaseReason != "unsent" {
		t.Fatalf("receipt after a refused write = %+v %v, want released unsent", rec, err)
	}
}

// QUEUED-TAIL-2 (FS-03.R48, INV §15/§19): an assignment continuation that was
// stopped while an in-flight Cancel held its send never reached the provider.
// The person's queued input stays queued for that assignment, and history
// gets no user row claiming it was sent.
func TestStopBeforeSendKeepsQueuedAssignmentInputUnsent(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	c.SetTaskTurnPreparer(stubTaskTurn("assignment"))
	spec.Generation = "g"
	ctx := context.Background()
	st := c.store
	id := spec.Agent.AgentID
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := st.DB().Exec(`INSERT INTO tasks(task_id, project, display_name, instruction, target_kind, state, created_by_kind, assigned_agent_id, created_at, updated_at)
VALUES ('tk_q', 'my-app', 'Assignment', '', 'agent', 'waiting', 'pipeline', ?, ?, ?)`, id, now, now); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.QueueAssignmentInput(state.AttachmentReceipt{AgentID: id, RequestID: "queued-1", PayloadHash: "h", Action: "prompt", MessageJSON: `{"text":"correction"}`}); err != nil || !ok {
		t.Fatalf("queue = %v %v", ok, err)
	}
	if _, err := st.DB().Exec(`UPDATE tasks SET state='running' WHERE task_id='tk_q'`); err != nil {
		t.Fatal(err)
	}
	c.SetMessageOutcomeHandler(func(agentID, requestID, delivery string) error {
		return st.SetAttachmentDelivery(agentID, requestID, delivery)
	})
	history := recordHistory(c)
	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	act, err := st.EnsurePendingDependencyActivation(id, "tk_q")
	if err != nil {
		t.Fatal(err)
	}
	token, ok, err := st.ClaimActivation(state.ActivationKindDependency, act.ActivationID)
	if err != nil || !ok {
		t.Fatalf("claim activation = %v %v", ok, err)
	}
	as.cancelMu.Lock() // an in-flight Cancel holds the send
	started, err := c.StartActivation(ctx, id, state.ActivationKindDependency, func(turnID string) error {
		_, err := st.AttemptActivation(state.ActivationKindDependency, act.ActivationID, token, turnID, "g")
		return err
	})
	if err != nil || !started {
		as.cancelMu.Unlock()
		t.Fatalf("activation = %v %v", started, err)
	}
	as.mu.Lock()
	decision := as.turn.promptDecided
	as.mu.Unlock()
	if err := c.Stop(ctx, id); err != nil {
		as.cancelMu.Unlock()
		t.Fatal(err)
	}
	as.cancelMu.Unlock()
	select {
	case <-decision.ch:
	case <-time.After(5 * time.Second):
		t.Fatal("stopped send did not finish")
	}
	rec, err := st.AttachmentReceipt(id, "queued-1")
	if err != nil || rec.Delivery != "prepared" || rec.AssignmentTaskID != "tk_q" {
		t.Fatalf("receipt after Stop = %+v %v, want still queued for tk_q", rec, err)
	}
	for _, ev := range history() {
		if ev.Type == EvUserPrompt {
			t.Fatalf("history recorded %s for input the provider never received", ev.Data)
		}
	}
}

// blockSettlement pauses the next turn's real completion after it claimed
// promptSettlement and before finishTurn.
func blockSettlement(c *ChatRuntime) (reached <-chan struct{}, release func()) {
	entered, gate := make(chan struct{}), make(chan struct{})
	var once sync.Once
	c.SetQuotaSettlement(func(string, string, string, *QuotaEvidence, bool) error {
		once.Do(func() { close(entered); <-gate })
		return nil
	})
	return entered, sync.OnceFunc(func() { close(gate) })
}

func turnEnds(events []Event) int {
	n := 0
	for _, ev := range events {
		if ev.Type == EvTurnEnd {
			n++
		}
	}
	return n
}

// EXEC-2 (TS-01.R45, TS-02.R67, INV §5/§15): the end transaction fails. The
// turn still emits turn_end and hands its gate to the held successor, so a
// newer Send cannot overtake it.
func TestFailedTurnEndWriteStillEndsTurnAndRunsHeld(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.Generation = "g"
	ctx := context.Background()
	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Stop(ctx, h.AgentID) })
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	ch, unsub, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()
	reached, release := blockSettlement(c)
	defer release()
	if err := c.SendPrompt(ctx, h.AgentID, "A"); err != nil {
		t.Fatal(err)
	}
	<-reached
	turn, err := c.store.ReadConversationTurn(h.AgentID, as.generation)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.store.DB().Exec(fmt.Sprintf(`CREATE TRIGGER fail_turn_end BEFORE UPDATE ON turn_budget
WHEN NEW.state='ended' AND OLD.turn_id='%s' BEGIN SELECT RAISE(ABORT, 'injected end failure'); END;`, turn.TurnID)); err != nil {
		t.Fatal(err)
	}
	if held, err := c.SendPromptOrHold(ctx, h.AgentID, "B"); err != nil || !held {
		t.Fatalf("B held=%v err=%v", held, err)
	}
	release()
	first := drainTurn(t, ch)
	if turnEnds(first) != 1 {
		t.Fatalf("A emitted %d turn_end events", turnEnds(first))
	}
	second := drainTurn(t, ch)
	var prompt UserPromptData
	for _, ev := range second {
		if ev.Type == EvUserPrompt {
			_ = json.Unmarshal(ev.Data, &prompt)
		}
	}
	if prompt.Text != "B" || turnEnds(second) != 1 {
		t.Fatalf("successor prompt=%q turn_ends=%d, want held B to run", prompt.Text, turnEnds(second))
	}
}

// EXEC-3 (TS-01.R45, INV §5): a completion that claimed its settlement keeps
// its end when Stop arrives before finishTurn: outcome completed, one turn_end.
func TestClaimedCompletionEndsTurnDespiteStop(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.Generation = "g"
	ctx := context.Background()
	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	generation := as.generation
	ch, unsub, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()
	reached, release := blockSettlement(c)
	defer release()
	if err := c.SendPrompt(ctx, h.AgentID, "A"); err != nil {
		t.Fatal(err)
	}
	<-reached
	as.mu.Lock()
	settled := as.turn.promptSettlement
	as.mu.Unlock()
	if held, err := c.SendMessageOrHold(ctx, h.AgentID, Message{Text: "B", RequestID: "held-b"}); err != nil || !held {
		t.Fatalf("B held=%v err=%v", held, err)
	}
	// Stop releases the held message after marking itself stopping; parking it
	// there makes the completion run between Stop's start and its final end.
	stopParked, resumeStop := make(chan struct{}), make(chan struct{})
	c.SetMessageTransitionObserver(func(_ string, id, delivery string) {
		if id == "held-b" && delivery == "released" {
			close(stopParked)
			<-resumeStop
		}
	})
	stopped := make(chan error, 1)
	go func() { stopped <- c.Stop(ctx, h.AgentID) }()
	<-stopParked
	release()
	<-settled
	close(resumeStop)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	var events []Event
	for ev := range ch {
		events = append(events, ev)
	}
	if n := turnEnds(events); n != 1 {
		t.Fatalf("turn_end events = %d, want 1", n)
	}
	turn, err := c.store.ReadConversationTurn(h.AgentID, generation)
	if err != nil {
		t.Fatal(err)
	}
	if turn.State != "ended" || turn.Outcome != "completed" {
		t.Fatalf("turn row = %+v, want ended/completed", turn)
	}
}

func TestStopFinishesWhileClaimedCompletionCallbackIsBlocked(t *testing.T) {
	q := newQuotaTest(t, claudeQuotaBoth)
	c, generation := q.c, q.spec.Generation
	c.SetPersistence(t.TempDir(), func(string, string, *SessionMetaData) (TranscriptWriter, error) {
		return &recordingWriter{}, nil
	}, &removalIndexer{})
	history := recordHistory(c)
	reached, release := blockSettlement(c)
	defer release()
	ctx := context.Background()
	h := q.start(t)
	waitQuota(t, c, h.AgentID, checked)
	q.spec.Agent.AgentID = "a_sibling"
	q.spec.Agent.Name = "Sibling"
	q.spec.Generation = "g_sibling"
	if err := c.store.WriteAgent(q.spec.Agent); err != nil {
		t.Fatal(err)
	}
	q.setResult(t, strings.Replace(claudeQuotaBoth, "42.5", "33", 1))
	sibling := q.start(t)
	waitQuota(t, c, sibling.AgentID, func(s *state.SubscriptionQuota) bool {
		return s.Windows.FiveHour.UsedPercent != nil && *s.Windows.FiveHour.UsedPercent == 33
	})
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	events, unsubscribe, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribe()
	control := make(chan Event, 2)
	c.SetEventSink(func(obs Observation) {
		if obs.Event.Type == EvTurnEnd {
			control <- obs.Event
		}
	})
	if err := c.SendPrompt(ctx, h.AgentID, "complete before Stop"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("completion did not reach quota settlement")
	}
	as.mu.Lock()
	settled := as.turn.promptSettlement
	as.mu.Unlock()
	stopped := make(chan error, 1)
	go func() { stopped <- c.Stop(ctx, h.AgentID) }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stop waited for the blocked settlement callback")
	}
	q.setResult(t, strings.Replace(claudeQuotaBoth, "42.5", "55", 1))
	release()
	select {
	case <-settled:
	case <-time.After(5 * time.Second):
		t.Fatal("completion did not finish")
	}
	row, err := c.store.ReadConversationTurn(h.AgentID, generation)
	if err != nil || row.State != "ended" || row.Outcome != "completed" {
		t.Fatalf("turn row = %+v, err=%v, want ended/completed", row, err)
	}
	status, err := c.store.ReadStatus(h.AgentID)
	if err != nil || status.State != "done" {
		t.Fatalf("status = %+v, err=%v, want done", status, err)
	}
	for source, stream := range map[string][]Event{
		"live":    collectUntilClosed(t, events),
		"history": history(),
	} {
		ends := turnEndEvents(stream)
		if len(ends) != 1 {
			t.Fatalf("%s got %d end events, want one", source, len(ends))
		}
		if outcome, _, err := DecodeTurnEnd(ends[0]); err != nil || outcome != TurnCompleted || ends[0].TurnID != row.TurnID {
			t.Fatalf("%s end = %+v, outcome=%v, err=%v", source, ends[0], outcome, err)
		}
	}
	select {
	case ev := <-control:
		if outcome, _, err := DecodeTurnEnd(ev); err != nil || outcome != TurnCompleted || ev.TurnID != row.TurnID {
			t.Fatalf("control end = %+v, outcome=%v, err=%v", ev, outcome, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("control sink did not get the turn end")
	}
	select {
	case ev := <-control:
		t.Fatalf("control sink received a duplicate end: %+v", ev)
	default:
	}
	// Completion still owes the scope a refresh, which must now use the live sibling.
	waitQuota(t, c, sibling.AgentID, func(s *state.SubscriptionQuota) bool {
		return s.Windows.FiveHour.UsedPercent != nil && *s.Windows.FiveHour.UsedPercent == 55
	})
	if got := q.reads(); got != 3 {
		t.Fatalf("quota reads = %d, want two open reads and one completion refresh", got)
	}
}

func TestExitDuringIdleSteerReservationHasNoTurnBoundary(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	c.SetPersistence(t.TempDir(), func(string, string, *SessionMetaData) (TranscriptWriter, error) {
		return &recordingWriter{}, nil
	}, &removalIndexer{})
	history := recordHistory(c)
	spec.Env = append(spec.Env, "FAKEACP_STEERING=1")
	ctx := context.Background()
	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop(ctx, h.AgentID)
	events, unsubscribe, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribe()
	entered, unblock := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(unblock) })
	defer release()
	var firstWrite atomic.Bool
	c.SetMessageOutcomeHandler(func(_, id, delivery string) error {
		if id == "steer" && delivery == "unknown" && firstWrite.CompareAndSwap(false, true) {
			close(entered)
			<-unblock
		}
		return errors.New("injected receipt refusal")
	})
	result := make(chan error, 1)
	go func() {
		_, err := c.SteerMessage(ctx, h.AgentID, Message{Text: "idle Steer", RequestID: "steer"})
		result <- err
	}()
	select {
	case <-entered:
	case err := <-result:
		t.Fatalf("Steer returned before reservation: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("Steer did not reach its pre-call receipt write")
	}
	if err := as.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	live := collectUntilClosed(t, events)
	release()
	if err := <-result; !errors.Is(err, ErrMessageAccepted) {
		t.Fatalf("Steer returned %v, want accepted input with receipt error", err)
	}
	if _, err := c.store.ReadConversationTurn(h.AgentID, spec.Generation); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("conversation row read = %v, want no begun turn", err)
	}
	if n, retained := turnEnds(live), turnEnds(history()); n != 0 || retained != 0 {
		t.Fatalf("end events live=%d, retained=%d, want zero", n, retained)
	}
	if status, err := c.store.ReadStatus(h.AgentID); err != nil || status.State != "error" {
		t.Fatalf("status = %+v, err=%v, want process error", status, err)
	}
}

// assertChatStatusComposed is TS-01.R46's harness check. A live agent whose turn
// gate is still held is settling and skipped; every other chat agent's stored
// state must equal the composition of its durable inputs.
func assertChatStatusComposed(t *testing.T, c *ChatRuntime) {
	t.Helper()
	settling := func(agentID string) bool {
		as, err := c.lookup(agentID)
		if err != nil {
			return false
		}
		as.mu.Lock()
		defer as.mu.Unlock()
		return as.turn.turnActive || as.turn.promptSettlement != nil || as.stopping && !as.stopped
	}
	mismatches, err := statetest.ChatStatusMismatches(c.store, settling)
	if err != nil {
		t.Errorf("read status composition inputs: %v", err)
	}
	for _, m := range mismatches {
		t.Errorf("TS-01.R46 status composition: %s", m)
	}
}

// TS-01.R54 steps 2–4: a claimed prompt's user event and synced marker are
// committed before the write but reach live subscribers only after the
// writing commit; the marker is published as a content-free placeholder, so
// live sequence stays contiguous and no delivery bookkeeping leaks.
func TestClaimedPromptIsPublishedOnlyAfterWriting(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	ctx := context.Background()
	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	ch, unsub, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()
	var seen []Event
	drain := func() {
		for {
			select {
			case ev := <-ch:
				seen = append(seen, ev)
			default:
				return
			}
		}
	}
	c.beforePromptWrite = func(id string) {
		if id != "req-v" {
			return
		}
		drain()
		for _, ev := range seen {
			if ev.Type == EvUserPrompt || ev.Type == EvPromptWritten {
				t.Errorf("%s published before the writing commit", ev.Type)
			}
		}
	}
	if _, err := c.SendMessageOrHold(ctx, h.AgentID, Message{Text: "visible later", RequestID: "req-v"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(10 * time.Second)
	for !slices.ContainsFunc(seen, func(ev Event) bool { return ev.Type == EvTurnEnd }) {
		select {
		case ev := <-ch:
			seen = append(seen, ev)
		case <-deadline:
			t.Fatalf("no turn_end; saw %d events", len(seen))
		}
	}
	prompts := 0
	for i, ev := range seen {
		if i > 0 && ev.Seq != seen[i-1].Seq+1 {
			t.Fatalf("live sequence gap %d -> %d", seen[i-1].Seq, ev.Seq)
		}
		switch ev.Type {
		case EvPromptWritten, EvPromptUnsent:
			t.Fatalf("delivery marker published live: %+v", ev)
		case EvUserPrompt:
			prompts++
			var d UserPromptData
			if err := json.Unmarshal(ev.Data, &d); err != nil || d.Text != "visible later" || d.Delivery != "" {
				t.Fatalf("published prompt %+v %v", d, err)
			}
		}
	}
	if prompts != 1 {
		t.Fatalf("published prompts = %d, want 1", prompts)
	}
	rec, err := c.store.AttachmentReceipt(h.AgentID, "req-v")
	if err != nil || rec.Delivery != "submitted" || rec.IndexPending {
		t.Fatalf("receipt = %+v %v, want submitted with index published", rec, err)
	}
}

// CHAT-QUEUE-2 (TS-01.R54 step 4, FS-03.R134): when the pre-write commit
// fails and the unsent release cannot be confirmed either, nothing is sent and
// the turn stays fenced. The queued follow-up does not start on missing
// evidence; once the store accepts the release, the claim settles unsent and
// the follow-up runs once.
func TestUnconfirmedWritingCommitFencesTheNextTurn(t *testing.T) {
	t.Run("store recovers", func(t *testing.T) { testUnconfirmedWritingFence(t, "", false) })
	t.Run("Stop while fenced", func(t *testing.T) { testUnconfirmedWritingFence(t, "stop", false) })
	t.Run("EOF while fenced", func(t *testing.T) { testUnconfirmedWritingFence(t, "eof", false) })
	t.Run("writing persisted but unconfirmed", func(t *testing.T) { testUnconfirmedWritingFence(t, "", true) })
}

// With persisted set, the writing commit lands but reports an error and the
// unknown settlement is refused until the fault clears; otherwise the writing
// commit and the unsent release are both refused.
func testUnconfirmedWritingFence(t *testing.T, interrupt string, persisted bool) {
	c, spec := newChatTest(t, "stream_text")
	promptLog := filepath.Join(t.TempDir(), "prompts.log")
	spec.Env = append(spec.Env, "FAKEACP_PROMPT_LOG="+promptLog)
	ctx := context.Background()
	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Stop(ctx, h.AgentID) })
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	triggers := []string{
		`CREATE TRIGGER inject_writing_failure BEFORE UPDATE ON attachment_receipts
WHEN NEW.request_id='req-a' AND NEW.delivery='writing' BEGIN SELECT RAISE(ABORT, 'injected writing failure'); END`,
		`CREATE TRIGGER inject_release_failure BEFORE UPDATE ON attachment_receipts
WHEN NEW.request_id='req-a' AND NEW.delivery='released' BEGIN SELECT RAISE(ABORT, 'injected release failure'); END`,
	}
	settleFault, settledDelivery := "inject_release_failure", "released"
	if persisted {
		// RAISE(FAIL) keeps the row change but reports the statement failed.
		triggers = []string{
			`CREATE TRIGGER inject_writing_unconfirmed AFTER UPDATE ON attachment_receipts
WHEN NEW.request_id='req-a' AND NEW.delivery='writing' BEGIN SELECT RAISE(FAIL, 'injected unconfirmed writing'); END`,
			`CREATE TRIGGER inject_unknown_failure BEFORE UPDATE ON attachment_receipts
WHEN NEW.request_id='req-a' AND NEW.delivery='unknown' BEGIN SELECT RAISE(ABORT, 'injected unknown failure'); END`,
		}
		settleFault, settledDelivery = "inject_unknown_failure", "unknown"
	}
	for _, trigger := range triggers {
		if _, err := c.store.DB().Exec(trigger); err != nil {
			t.Fatal(err)
		}
	}
	queued := make(chan error, 1)
	c.beforePromptWrite = func(id string) {
		if id != "req-a" {
			return
		}
		held, err := c.SendMessageOrHold(ctx, h.AgentID, Message{Text: "follow-up B", RequestID: "req-b"})
		if err == nil && !held {
			err = errors.New("follow-up was not queued behind the active turn")
		}
		queued <- err
	}
	if _, err := c.SendMessageOrHold(ctx, h.AgentID, Message{Text: "message A", RequestID: "req-a"}); err != nil {
		t.Fatal(err)
	}
	if err := <-queued; err != nil {
		t.Fatal(err)
	}
	// While the claim's outcome cannot be established, the gate stays closed.
	time.Sleep(500 * time.Millisecond)
	if raw, _ := os.ReadFile(promptLog); len(raw) != 0 {
		t.Fatalf("provider received a prompt while the claim was unsettled: %q", raw)
	}
	wantUnsettled := "claimed"
	if persisted {
		wantUnsettled = "writing"
	}
	rec, err := c.store.AttachmentReceipt(h.AgentID, "req-a")
	if err != nil || rec.Delivery != wantUnsettled {
		t.Fatalf("unsettled claim = %+v %v, want %s", rec, err, wantUnsettled)
	}
	if rec, err := c.store.AttachmentReceipt(h.AgentID, "req-b"); err != nil || rec.Delivery != "held" {
		t.Fatalf("follow-up = %+v %v, want held behind the fenced turn", rec, err)
	}
	if interrupt != "" {
		// Teardown must finish while the store still refuses A's release.
		if interrupt == "stop" {
			stopped := make(chan error, 1)
			go func() { stopped <- c.Stop(ctx, h.AgentID) }()
			select {
			case err := <-stopped:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("Stop blocked on the fenced turn")
			}
		} else {
			if err := as.cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			select {
			case <-as.persistenceDone:
			case <-time.After(5 * time.Second):
				t.Fatal("EOF teardown blocked on the fenced turn")
			}
		}
		waitFor(t, "follow-up release", func() bool {
			rec, err := c.store.AttachmentReceipt(h.AgentID, "req-b")
			return err == nil && rec.Delivery == "released"
		})
		if raw, _ := os.ReadFile(promptLog); len(raw) != 0 {
			t.Fatalf("provider received a prompt after Stop: %q", raw)
		}
		// Once the store recovers, the stopped claim still reaches recovery
		// without a restart.
		if _, err := c.store.DB().Exec(`DROP TRIGGER inject_release_failure`); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "stopped claim released unsent", func() bool {
			rec, err := c.store.AttachmentReceipt(h.AgentID, "req-a")
			return err == nil && rec.Delivery == "released" && rec.ReleaseReason == "unsent"
		})
		return
	}
	// The store recovers: the claim settles and only B reaches the provider.
	if _, err := c.store.DB().Exec(`DROP TRIGGER ` + settleFault); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "claim settlement", func() bool {
		rec, err := c.store.AttachmentReceipt(h.AgentID, "req-a")
		return err == nil && rec.Delivery == settledDelivery && (persisted || rec.ReleaseReason == "unsent")
	})
	waitFor(t, "follow-up delivery", func() bool {
		raw, _ := os.ReadFile(promptLog)
		return strings.Contains(string(raw), "follow-up B")
	})
	raw, _ := os.ReadFile(promptLog)
	if strings.Contains(string(raw), "message A") || strings.Count(string(raw), "follow-up B") != 1 {
		t.Fatalf("provider prompts = %q, want only follow-up B once", raw)
	}
}
