package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestSteerReceiptFailureRunsQueuedSend(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	c.SetCancelGrace(0)
	dir := t.TempDir()
	promptLog, steerLog := filepath.Join(dir, "prompts.log"), filepath.Join(dir, "steer.log")
	spec.Env = append(spec.Env, "FAKEACP_STEERING=1", "FAKEACP_PROMPT_LOG="+promptLog, "FAKEACP_STEER_LOG="+steerLog)
	ctx := context.Background()
	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop(ctx, h.AgentID)
	events, unsubscribe, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsubscribe()
	if err := c.store.CreateAttachmentReceipt(state.AttachmentReceipt{
		AgentID: h.AgentID, RequestID: "steer", PayloadHash: "hash", Action: "steer", MessageJSON: "{}",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.store.DB().Exec(`CREATE TRIGGER fail_steer_receipt BEFORE UPDATE ON attachment_receipts
WHEN NEW.request_id='steer' AND NEW.delivery='unknown'
BEGIN SELECT RAISE(ABORT, 'injected Steer receipt failure'); END`); err != nil {
		t.Fatal(err)
	}
	entered, unblock := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(unblock) })
	defer release()
	c.SetMessageOutcomeHandler(func(agentID, id, delivery string) error {
		if id == "steer" && delivery == "unknown" {
			close(entered)
			<-unblock
		}
		return c.store.SetAttachmentDelivery(agentID, id, delivery)
	})
	steered := make(chan error, 1)
	go func() {
		_, err := c.SteerMessage(ctx, h.AgentID, Message{Text: "Steer input", RequestID: "steer"})
		steered <- err
	}()
	select {
	case <-entered:
	case err := <-steered:
		t.Fatalf("Steer returned before the fault: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("Steer did not reach its receipt write")
	}
	if held, err := c.SendMessageOrHold(ctx, h.AgentID, Message{Text: "queued successor", RequestID: "queued"}); err != nil || !held {
		t.Fatalf("queued Send held=%v, err=%v", held, err)
	}
	if cancelled, err := c.Cancel(ctx, h.AgentID); err != nil || !cancelled {
		t.Fatalf("Cancel Steer reservation: cancelled=%v err=%v", cancelled, err)
	}
	release()
	if err := <-steered; !errors.Is(err, ErrMessageAccepted) {
		t.Fatalf("Steer error = %v, want accepted input with receipt error", err)
	}
	end := waitForEvent(t, events, EvTurnEnd)
	receipt, err := c.store.AttachmentReceipt(h.AgentID, "queued")
	if err != nil || receipt.Delivery != "submitted" || receipt.ClaimTurnID != end.TurnID {
		t.Fatalf("queued receipt = %+v, err=%v, want submitted for %s", receipt, err, end.TurnID)
	}
	if err := c.Stop(ctx, h.AgentID); err != nil {
		t.Fatal(err)
	}
	restarted := NewChatRuntime(c.store)
	restarted.command = c.command
	spec.Generation = "second-generation"
	if _, err := restarted.Start(ctx, spec); err != nil {
		t.Fatal(err)
	}
	defer restarted.Stop(ctx, h.AgentID)
	if err := restarted.SendPrompt(ctx, h.AgentID, "after restart"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "prompt after restart", func() bool {
		raw, _ := os.ReadFile(promptLog)
		return strings.Contains(string(raw), "after restart")
	})
	raw, err := os.ReadFile(promptLog)
	if err != nil || strings.Count(string(raw), "\n") != 2 || strings.Count(string(raw), "queued successor") != 1 || strings.Contains(string(raw), "Steer input") {
		t.Fatalf("provider prompt log = %q, err=%v", raw, err)
	}
	if raw, err := os.ReadFile(steerLog); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("native Steer crossed the wire after receipt failure: log=%q, err=%v", raw, err)
	}
}

// busyAgent starts an agent on the hold_turn scenario and leaves one turn open,
// which is the state every queue and steer requirement is about. It returns the
// handle, the live event channel, and a release func that ends the open turn.
func busyAgent(t *testing.T, env ...string) (*ChatRuntime, *Handle, <-chan Event, func(), string) {
	return busyAgentRecording(t, nil, env...)
}

func busyAgentRecording(t *testing.T, history *func() []Event, env ...string) (*ChatRuntime, *Handle, <-chan Event, func(), string) {
	t.Helper()
	c, spec := newChatTest(t, "hold_turn")
	if history != nil {
		*history = recordHistory(c)
	}
	dir := t.TempDir()
	holdFile := filepath.Join(dir, "hold")
	promptLog := filepath.Join(dir, "prompts.log")
	spec.Env = append(spec.Env, "FAKEACP_HOLD_FILE="+holdFile, "FAKEACP_PROMPT_LOG="+promptLog)
	spec.Env = append(spec.Env, env...)
	ctx := context.Background()

	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	release := func() { _ = os.WriteFile(holdFile, []byte("go"), 0o644) }
	t.Cleanup(func() {
		release()
		_ = c.Stop(ctx, h.AgentID)
	})

	ch, unsub, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	t.Cleanup(unsub)

	if err := c.SendPrompt(ctx, h.AgentID, "first"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitForChunk(t, ch, "working")
	return c, h, ch, release, promptLog
}

// waitForChunk blocks until the agent streams the given assistant delta. The ACP
// read loop is ordered, so observing it proves the turn is genuinely open.
func waitForChunk(t *testing.T, ch <-chan Event, want string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Type == EvAssistantText {
				var d AssistantTextData
				if err := json.Unmarshal(ev.Data, &d); err == nil && d.Delta == want {
					return
				}
			}
		case <-deadline:
			t.Fatalf("timed out waiting for the %q chunk", want)
		}
	}
}

// promptTexts returns the prompt text of every session/prompt the adapter
// actually received, which is the only evidence that distinguishes "held" from
// "sent" at the provider boundary.
func promptTexts(t *testing.T, logPath string) []string {
	t.Helper()
	raw, err := os.ReadFile(logPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		t.Fatalf("read prompt log: %v", err)
	}
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var params struct {
			Prompt []struct {
				Text string `json:"text"`
			} `json:"prompt"`
		}
		if err := json.Unmarshal([]byte(line), &params); err != nil {
			t.Fatalf("decode prompt log line %q: %v", line, err)
		}
		if len(params.Prompt) > 0 {
			out = append(out, params.Prompt[0].Text)
		}
	}
	return out
}

// waitForPrompts polls the adapter's prompt log until it holds want entries, so
// a test can assert on delivery without sleeping for a fixed interval.
func waitForPrompts(t *testing.T, logPath string, want int) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		got := promptTexts(t, logPath)
		if len(got) >= want {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d provider prompts; got %v", want, got)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func waitForRuntimeStatus(t *testing.T, c *ChatRuntime, agentID, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err := c.store.ReadStatus(agentID)
		if err == nil && got.State == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for status %q (last %+v err %v)", want, got, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestSendPromptOrHoldQueuesOneFollowUpAndDeliversItAsTheNextTurn is FS-03.A31's
// core: the person's send to a busy agent is accepted rather than refused, holds
// exactly one message, a second send replaces rather than stacks, the held
// message reaches neither the provider nor the durable transcript before it is
// sent, and the agent-facing entry point still fails closed throughout.
func TestSendPromptOrHoldQueuesOneFollowUpAndDeliversItAsTheNextTurn(t *testing.T) {
	var history func() []Event
	c, h, _, release, promptLog := busyAgentRecording(t, &history)
	ctx := context.Background()

	held, err := c.SendPromptOrHold(ctx, h.AgentID, "second")
	if err != nil || !held {
		t.Fatalf("SendPromptOrHold while busy = held %v err %v, want held", held, err)
	}
	held, err = c.SendPromptOrHold(ctx, h.AgentID, "third")
	if err != nil || !held {
		t.Fatalf("second SendPromptOrHold = held %v err %v, want held", held, err)
	}

	// TS-01.R29: the shared entry point three agent-facing callers arbitrate on
	// keeps its exact fail-closed contract.
	if err := c.SendPrompt(ctx, h.AgentID, "agent-initiated"); !errors.Is(err, ErrTurnInFlight) {
		t.Fatalf("SendPrompt while busy = %v, want ErrTurnInFlight", err)
	}

	// Nothing held has crossed to the provider or into the durable transcript.
	if got := promptTexts(t, promptLog); len(got) != 1 || got[0] != "first" {
		t.Fatalf("provider prompts while holding = %v, want only [first]", got)
	}
	events := history()
	for _, ev := range events {
		if ev.Type == EvUserPrompt && strings.Contains(string(ev.Data), "third") {
			t.Fatal("held message entered the transcript before it was sent")
		}
	}

	// FS-03.R132: both follow-ups wait in order and each starts its own turn.
	release()
	got := waitForPrompts(t, promptLog, 3)
	if len(got) != 3 || got[1] != "second" || got[2] != "third" {
		t.Fatalf("provider prompts = %v, want [first second third]", got)
	}
}

// The completed turn transfers its gate to the already-held successor before
// any newer Send can claim it. This deterministic gate-level regression covers
// the ordering that a race detector cannot observe (FS-03.A31, INV §5/§15).
func TestHeldSuccessorOwnsGateBeforeNewerSend(t *testing.T) {
	st := queueTestStore(t, "a")
	queueTestEntry(t, st, "a", "g1", "queued first")
	as := &agentState{
		agentID:    "a",
		generation: "g1",
		store:      st,
		journal:    NewJournal("", nil),
		turn:       currentTurn{turnActive: true, turnSeq: 1},
	}
	as.mu.Lock()
	text, turnID := as.reserveHeldSuccessorLocked()
	_, newerClaimed := as.claimTurnForLocked("newer")
	as.mu.Unlock()
	if text.Text != "queued first" || turnID != "t_000000000002" || text.claimTurn != turnID {
		t.Fatalf("reserved successor = %+v %q", text, turnID)
	}
	if newerClaimed {
		t.Fatal("newer Send claimed the gate before the queued successor")
	}
	head, err := st.AttachmentReceipt("a", text.RequestID)
	if err != nil || head.Delivery != "claimed" || head.ClaimTurnID != turnID || !head.IndexPending {
		t.Fatalf("successor receipt %+v %v", head, err)
	}
}

func resolveTurnPermission(t *testing.T, c *ChatRuntime, agentID, generation string) string {
	t.Helper()
	p, err := c.RequestHostPermission(agentID, HostPermissionRequest{
		Generation: generation, Origin: "test", Name: "Turn permission",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Permission(context.Background(), agentID, p.ID, "deny"); err != nil {
		t.Fatal(err)
	}
	return p.ID
}

func checkPermissionRetry(t *testing.T, c *ChatRuntime, agentID, permissionID string, want error) {
	t.Helper()
	if err := c.Permission(context.Background(), agentID, permissionID, "approve"); !errors.Is(err, want) {
		t.Errorf("permission retry = %v, want %v", err, want)
	}
}

func TestConsumedSteerHandsOffToFreshQueueTurn(t *testing.T) {
	for _, mode := range []string{"no cancel", "cancel grace", "cancel write", "no queue claim", "no queued Send"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			ack, seen, ended := filepath.Join(dir, "ack"), filepath.Join(dir, "steer"), filepath.Join(dir, "ended")
			a := newBeginPathAgent(t, "FAKEACP_STEERING=1", "FAKEACP_STEER_ACK_FILE="+ack,
				"FAKEACP_STEER_LOG="+seen, "FAKEACP_PROMPT_END_FILE="+ended)
			const grace = time.Second
			a.c.SetCancelGrace(grace)
			ctx := context.Background()
			as, err := a.c.lookup(a.id)
			if err != nil {
				t.Fatal(err)
			}
			writeEntered, unblockWrite := make(chan struct{}), make(chan struct{})
			releaseWrite := sync.OnceFunc(func() { close(unblockWrite) })
			defer releaseWrite()
			if mode == "cancel write" {
				as.transport.writeSlot <- struct{}{}
				as.transport.w = &cancelBarrierWriter{as.transport.w, writeEntered, unblockWrite}
				<-as.transport.writeSlot
			}
			if err := a.c.SendPrompt(ctx, a.id, "first"); err != nil {
				t.Fatal(err)
			}
			waitForChunk(t, a.ch, "working")
			permissionID := resolveTurnPermission(t, a.c, a.id, a.generation)
			var steerOutcome SteerOutcome
			steered := make(chan error, 1)
			go func() {
				var err error
				steerOutcome, err = a.c.Steer(ctx, a.id, "correction")
				steered <- err
			}()
			waitFor(t, "native Steer request", func() bool { _, err := os.Stat(seen); return err == nil })
			a.release()
			waitFor(t, "fake peer reset prompt hold", func() bool { _, err := os.Stat(ended); return err == nil })
			waitFor(t, "Steer owns the gate", func() bool {
				as.mu.Lock()
				defer as.mu.Unlock()
				return as.turn.steerFallback.TurnID == "t_000000000002"
			})
			checkPermissionRetry(t, a.c, a.id, permissionID, ErrPermissionAlreadyResolved)
			if mode == "no queued Send" {
				if err := os.WriteFile(ack, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := <-steered; err != nil {
					t.Fatal(err)
				}
				if steerOutcome != SteerInjected {
					t.Fatalf("Steer outcome = %q, want %q", steerOutcome, SteerInjected)
				}
				checkPermissionRetry(t, a.c, a.id, permissionID, ErrPermissionAlreadyResolved)
				return
			}
			cancelled := make(chan error, 1)
			if mode == "cancel grace" || mode == "cancel write" {
				go func() {
					ok, err := a.c.Cancel(ctx, a.id)
					if err == nil && !ok {
						err = errors.New("Cancel did not claim the waiting Steer")
					}
					cancelled <- err
				}()
				if mode == "cancel write" {
					select {
					case <-writeEntered:
					case <-time.After(5 * time.Second):
						t.Fatal("Cancel did not enter the provider write")
					}
				} else if err := <-cancelled; err != nil {
					t.Fatal(err)
				}
			}
			if held, err := a.c.SendMessageOrHold(ctx, a.id, Message{Text: "separate Send", RequestID: "next"}); err != nil || !held {
				t.Fatalf("queued Send held=%v err=%v", held, err)
			}
			if mode == "no queue claim" {
				if _, err := a.c.store.DB().Exec(`CREATE TRIGGER refuse_next_claim BEFORE UPDATE ON attachment_receipts
WHEN NEW.request_id='next' AND NEW.delivery='claimed' BEGIN SELECT RAISE(ABORT, 'refuse claim'); END`); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(ack, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := <-steered; err != nil {
				t.Fatal(err)
			}
			if mode == "no queue claim" {
				checkPermissionRetry(t, a.c, a.id, permissionID, ErrPermissionAlreadyResolved)
				if got := promptTexts(t, a.promptLog); len(got) != 1 {
					t.Fatalf("provider prompts = %q, want only the original", got)
				}
				receipt, err := a.c.store.AttachmentReceipt(a.id, "next")
				if err != nil || receipt.Delivery != "held" || receipt.ClaimTurnID != "" {
					t.Fatalf("failed claim receipt = %+v, err=%v", receipt, err)
				}
				as.mu.Lock()
				turn, ok := as.claimTurnLocked()
				as.mu.Unlock()
				if !ok || turn != "t_000000000003" {
					t.Fatalf("next reservation after refused claim = %q, claimed=%v", turn, ok)
				}
				return
			}
			if mode == "cancel write" {
				if got := promptTexts(t, a.promptLog); len(got) != 1 {
					t.Fatalf("successor crossed a blocked Cancel write: %q", got)
				}
				releaseWrite()
				if err := <-cancelled; err != nil {
					t.Fatal(err)
				}
			}
			waitForChunk(t, a.ch, "working")
			checkPermissionRetry(t, a.c, a.id, permissionID, ErrNoPendingPermission)
			if mode == "cancel grace" || mode == "cancel write" {
				// Hold the second prompt through the old reservation's signal deadline.
				time.Sleep(grace + 50*time.Millisecond)
			}
			a.release()
			waitTurnSettled(t, a.c, a.id)
			receipt, err := a.c.store.AttachmentReceipt(a.id, "next")
			if err != nil || receipt.Delivery != "submitted" || receipt.ClaimTurnID != "t_000000000003" {
				t.Fatalf("successor receipt = %+v, err=%v, want submitted on turn 3", receipt, err)
			}
			row := a.turn(t)
			if row.TurnID != receipt.ClaimTurnID || row.Outcome != "completed" {
				t.Fatalf("successor settlement = %+v, want normal completion", row)
			}
			if got := promptTexts(t, a.promptLog); len(got) != 2 || got[0] != "first" || got[1] != "separate Send" {
				t.Fatalf("provider prompts = %q, want original and separate Send", got)
			}
		})
	}
}

type cancelBarrierWriter struct {
	io.Writer
	entered, release chan struct{}
}

func (w *cancelBarrierWriter) Write(p []byte) (int, error) {
	var frame struct{ Method string }
	if json.Unmarshal(p, &frame) == nil && frame.Method == "session/cancel" {
		close(w.entered)
		<-w.release
	}
	return w.Writer.Write(p)
}

// TestWithdrawnFollowUpIsNeverSent covers the withdraw half of FS-03.A31 and
// TS-03.R38's idempotence: a withdrawn message runs no turn, and withdrawing
// again is success rather than an error.
func TestWithdrawnFollowUpIsNeverSent(t *testing.T) {
	c, h, _, release, promptLog := busyAgent(t)
	ctx := context.Background()

	if _, err := c.SendPromptOrHold(ctx, h.AgentID, "never mind"); err != nil {
		t.Fatalf("SendPromptOrHold: %v", err)
	}
	if err := c.WithdrawHeld(h.AgentID); err != nil {
		t.Fatalf("WithdrawHeld: %v", err)
	}
	if err := c.WithdrawHeld(h.AgentID); err != nil {
		t.Fatalf("second WithdrawHeld = %v, want a no-op success", err)
	}

	release()
	waitForPrompts(t, promptLog, 1)
	// Give a mistaken release a chance to appear before asserting it did not.
	time.Sleep(150 * time.Millisecond)
	if got := promptTexts(t, promptLog); len(got) != 1 {
		t.Fatalf("provider prompts = %v, want only the original turn", got)
	}
}

// FS-03.R133, TS-03.R99: withdrawal names one entry; the others keep their
// place, a repeated withdrawal is stale, and a legacy call without an ID
// refuses while more than one entry could be meant.
func TestWithdrawHeldExpectedIDLeavesReplacementUntouched(t *testing.T) {
	c, h, _, release, promptLog := busyAgent(t)
	ctx := context.Background()
	if held, err := c.SendPromptOrHold(ctx, h.AgentID, "first held"); err != nil || !held {
		t.Fatalf("first hold = %v, %v", held, err)
	}
	snapshot, _, heldID, err := c.HeldSnapshot(h.AgentID)
	if err != nil || heldID == "" || snapshot.Text != "first held" {
		t.Fatalf("snapshot = %#v/%q/%v", snapshot, heldID, err)
	}
	if held, err := c.SendPromptOrHold(ctx, h.AgentID, "second held"); err != nil || !held {
		t.Fatalf("second hold = %v, %v", held, err)
	}
	if _, _, err := c.WithdrawHeldExpected(h.AgentID, ""); !errors.Is(err, ErrHeldChanged) {
		t.Fatalf("ambiguous legacy withdraw = %v", err)
	}
	removed, ok, err := c.WithdrawHeldExpected(h.AgentID, heldID)
	if err != nil || !ok || removed.Text != "first held" {
		t.Fatalf("withdraw = %+v %v %v", removed, ok, err)
	}
	if _, removed, err := c.WithdrawHeldExpected(h.AgentID, heldID); !errors.Is(err, ErrHeldChanged) || removed {
		t.Fatalf("stale withdraw = removed %v, err %v", removed, err)
	}
	current, _, currentID, err := c.HeldSnapshot(h.AgentID)
	if err != nil || current.Text != "second held" || currentID == heldID {
		t.Fatalf("remaining entry after withdraw = %#v/%q/%v", current, currentID, err)
	}
	release()
	if got := waitForPrompts(t, promptLog, 2); len(got) != 2 || got[1] != "second held" {
		t.Fatalf("provider prompts = %v", got)
	}
}

// TestCancelDeliversTheHeldFollowUp is FS-03.A32's runtime half: cancelling is
// "stop that, do this instead", so the already-submitted correction runs as the
// next turn rather than being discarded with the turn it replaced.
func TestCancelDeliversTheHeldFollowUp(t *testing.T) {
	c, h, _, _, promptLog := busyAgent(t)
	ctx := context.Background()

	if _, err := c.SendPromptOrHold(ctx, h.AgentID, "do this instead"); err != nil {
		t.Fatalf("SendPromptOrHold: %v", err)
	}
	cancelled, err := c.Cancel(ctx, h.AgentID)
	if err != nil || !cancelled {
		t.Fatalf("Cancel = %v err %v, want an interrupted turn", cancelled, err)
	}

	got := waitForPrompts(t, promptLog, 2)
	if got[1] != "do this instead" {
		t.Fatalf("post-cancel prompts = %v, want the held message as the next turn", got)
	}
}

func TestCancelBeforeSteerFallbackWrite(t *testing.T) {
	for _, promoted := range []bool{false, true} {
		name := "direct"
		if promoted {
			name = "promoted"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			ack := filepath.Join(dir, "ack")
			c, h, events, release, prompts := busyAgent(t, "FAKEACP_STEERING=1",
				"FAKEACP_STEER_OUTCOME=promptRequired", "FAKEACP_PROMPT_END_FILE="+filepath.Join(dir, "end"),
				"FAKEACP_STEER_WAIT_FILE="+ack)
			c.SetCancelGrace(0)
			c.SetMessageOutcomeHandler(c.store.SetAttachmentDelivery)
			ctx := context.Background()
			const correctionID = "correction"
			correction := Message{Text: "correct the first prompt", RequestID: correctionID}
			if promoted {
				if held, err := c.SendMessageOrHold(ctx, h.AgentID, correction); err != nil || !held {
					t.Fatalf("hold correction: held=%v err=%v", held, err)
				}
				head, _, err := c.HeldMessage(h.AgentID)
				if err != nil || head.RequestID != correctionID || head.HeldID == "" || head.revision <= 0 {
					t.Fatalf("read held correction: id=%q held_id=%q revision=%d err=%v", head.RequestID, head.HeldID, head.revision, err)
				}
				correction = Message{HeldID: head.HeldID, ExpectedRevision: head.revision}
			} else if err := c.store.CreateAttachmentReceipt(state.AttachmentReceipt{
				AgentID: h.AgentID, RequestID: correctionID, PayloadHash: "hash", Action: "steer",
				MessageJSON: `{"text":"correct the first prompt","request_id":"correction"}`,
			}); err != nil {
				t.Fatal(err)
			}
			if held, err := c.SendMessageOrHold(ctx, h.AgentID, Message{Text: "separate Send", RequestID: "next"}); err != nil || !held {
				t.Fatalf("hold separate Send: held=%v err=%v", held, err)
			}

			done := make(chan struct{})
			var outcome SteerOutcome
			var steerErr error
			go func() {
				outcome, steerErr = c.SteerMessage(ctx, h.AgentID, correction)
				close(done)
			}()
			as, err := c.lookup(h.AgentID)
			if err != nil {
				t.Fatal(err)
			}
			var fallbackTurn string
			waitFor(t, "original end transferred the gate to Steer", func() bool {
				as.mu.Lock()
				defer as.mu.Unlock()
				fallbackTurn = as.turn.steerFallback.TurnID
				return fallbackTurn != ""
			})
			if cancelled, err := c.Cancel(ctx, h.AgentID); err != nil || !cancelled {
				t.Fatalf("Cancel: cancelled=%v err=%v", cancelled, err)
			}
			if err := os.WriteFile(ack, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("Steer did not settle")
			}
			if steerErr != nil || outcome != SteerNewTurn {
				t.Fatalf("Steer outcome=%q err=%v, want new_turn", outcome, steerErr)
			}
			waitForEvent(t, events, EvTurnEnd) // original prompt
			end := waitForEvent(t, events, EvTurnEnd)
			var data TurnEndData
			if err := json.Unmarshal(end.Data, &data); err != nil || end.TurnID != fallbackTurn || data.StopReason != "cancelled" {
				t.Fatalf("fallback end=%s %s err=%v", end.TurnID, end.Data, err)
			}
			if got := waitForPrompts(t, prompts, 2); len(got) != 2 || got[0] != "first" || got[1] != "separate Send" {
				t.Fatalf("peer received %q, want original and separate Send only", got)
			}
			receipt, err := c.store.AttachmentRecovery(h.AgentID)
			if err != nil || receipt.RequestID != correctionID || receipt.Delivery != "released" || receipt.ReleaseReason != "unsent" || receipt.ClaimTurnID != fallbackTurn {
				t.Fatalf("recovery request=%q delivery=%q reason=%q claim=%q err=%v", receipt.RequestID, receipt.Delivery, receipt.ReleaseReason, receipt.ClaimTurnID, err)
			}
			release()
			waitTurnSettled(t, c, h.AgentID)
			next, err := c.store.AttachmentReceipt(h.AgentID, "next")
			if err != nil || next.Delivery != "submitted" || next.ClaimTurnID == fallbackTurn {
				t.Fatalf("separate Send delivery=%q claim=%q err=%v", next.Delivery, next.ClaimTurnID, err)
			}
		})
	}
}

// TestSteerInjectsIntoTheRunningTurn is FS-03.A33's advertised-runtime case: the
// message reaches the adapter's steering extension, not a second prompt, and the
// runtime reports the adapter's own outcome.
func TestSteerInjectsIntoTheRunningTurn(t *testing.T) {
	steerLog := filepath.Join(t.TempDir(), "steer.log")
	c, h, _, _, promptLog := busyAgent(t, "FAKEACP_STEERING=1", "FAKEACP_STEER_LOG="+steerLog)
	ctx := context.Background()

	if r, err := c.store.ReadRunning(h.AgentID); err != nil || !r.SteeringAvailable {
		t.Fatalf("running row steering_available = %v err %v, want true", r.SteeringAvailable, err)
	}

	outcome, err := c.Steer(ctx, h.AgentID, "actually, use the other file")
	if err != nil {
		t.Fatalf("Steer: %v", err)
	}
	if outcome != SteerInjected {
		t.Fatalf("outcome = %q, want %q", outcome, SteerInjected)
	}
	if got := promptTexts(t, steerLog); len(got) != 1 || got[0] != "actually, use the other file" {
		t.Fatalf("steered prompts = %v, want the message once", got)
	}
	// The turn is still the one that was already running: steering starts no
	// second provider turn.
	if got := promptTexts(t, promptLog); len(got) != 1 {
		t.Fatalf("provider prompts = %v, want the steer to add none", got)
	}
}

// TestSteerReportsTheAdapterStartedANewTurn keeps the incompatible legacy
// contract distinct: Chuck reports it but never retries text the adapter may
// already have consumed (FS-03.R56).
func TestSteerReportsTheAdapterStartedANewTurn(t *testing.T) {
	c, h, _, _, _ := busyAgent(t, "FAKEACP_STEERING=1", "FAKEACP_STEER_OUTCOME=startedNewTurn")
	outcome, err := c.Steer(context.Background(), h.AgentID, "late")
	if err != nil {
		t.Fatalf("Steer: %v", err)
	}
	if outcome != SteerNewTurn {
		t.Fatalf("outcome = %q, want %q", outcome, SteerNewTurn)
	}
}

// TestIdleSteerRowCarriesItsClaimedTurn: a Steer accepted while idle claims a
// turn, and the adapter starts it. The user row is written after the native
// answer (a refusal writes none, STEER-HOLD-2) but before the claim is
// released, so it still belongs to that turn (FS-03.R50).
func TestIdleSteerRowCarriesItsClaimedTurn(t *testing.T) {
	var history func() []Event
	c, h, ch, release, _ := busyAgentRecording(t, &history, "FAKEACP_STEERING=1", "FAKEACP_STEER_OUTCOME=startedNewTurn")
	release()
	waitForEvent(t, ch, EvTurnEnd)
	const requestID = "33333333-3333-4333-8333-333333333333"
	if _, err := c.SteerMessage(context.Background(), h.AgentID, Message{Text: "late", RequestID: requestID}); err != nil {
		t.Fatalf("Steer: %v", err)
	}
	for _, ev := range history() {
		if ev.Type == EvUserPrompt && strings.Contains(string(ev.Data), requestID) {
			if ev.TurnID == "" {
				t.Fatalf("steered row has no turn: %s", ev.Data)
			}
			return
		}
	}
	t.Fatal("started-turn Steer wrote no user row")
}

// TestSteerPromptRequiredRunsAHostOwnedTurn reproduces FS-03.A38's completion
// race. The fake releases the original prompt and puts its response on the wire
// before returning promptRequired without consuming the steer. Chuck then
// owns the replacement through the ordinary gate, so Send holds behind it,
// Cancel settles it, and every accepted prompt has one transcript terminal.
func TestSteerPromptRequiredRunsAHostOwnedTurn(t *testing.T) {
	ended := filepath.Join(t.TempDir(), "prompt-ended")
	steerReply := filepath.Join(t.TempDir(), "steer-reply")
	var history func() []Event
	c, h, ch, release, promptLog := busyAgentRecording(t, &history,
		"FAKEACP_STEERING=1",
		"FAKEACP_STEER_OUTCOME=promptRequired",
		"FAKEACP_PROMPT_END_FILE="+ended,
		"FAKEACP_STEER_WAIT_FILE="+steerReply,
	)
	settling, finishOriginal := blockSettlement(c)
	defer finishOriginal()
	as, lookupErr := c.lookup(h.AgentID)
	if lookupErr != nil {
		t.Fatal(lookupErr)
	}
	permissionID := resolveTurnPermission(t, c, h.AgentID, as.generation)
	as.mu.Lock()
	as.strictReports = true
	as.mu.Unlock()
	const fallbackTurn = "t_000000000002"
	preparing, startFallback := make(chan struct{}), make(chan struct{})
	releaseFallback := sync.OnceFunc(func() { close(startFallback) })
	defer releaseFallback()
	c.SetQuotaManualBind(func(_, _, turnID string) error {
		if turnID == fallbackTurn {
			close(preparing)
			<-startFallback
		}
		return nil
	})
	const requestID = "late-correction"
	c.SetMessageOutcomeHandler(c.store.SetAttachmentDelivery)
	if err := c.store.CreateAttachmentReceipt(state.AttachmentReceipt{
		AgentID: h.AgentID, RequestID: requestID, PayloadHash: "hash", Action: "steer",
		MessageJSON: `{"text":"late correction","request_id":"late-correction"}`,
	}); err != nil {
		t.Fatal(err)
	}

	steerDone := make(chan struct{})
	var outcome SteerOutcome
	var err error
	go func() {
		outcome, err = c.SteerMessage(context.Background(), h.AgentID, Message{Text: "late correction", RequestID: requestID})
		close(steerDone)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, statErr := os.Stat(ended); statErr == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the original prompt to settle")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if held, sendErr := c.SendPromptOrHold(context.Background(), h.AgentID, "after fallback"); sendErr != nil || !held {
		t.Fatalf("SendPromptOrHold while steering reply waits = held %v err %v, want held", held, sendErr)
	}
	select {
	case <-settling:
	case <-time.After(5 * time.Second):
		t.Fatal("original turn did not enter settlement")
	}
	if writeErr := os.WriteFile(steerReply, []byte("reply"), 0o600); writeErr != nil {
		t.Fatalf("release steer reply: %v", writeErr)
	}
	<-steerDone
	if err != nil {
		t.Fatalf("Steer: %v", err)
	}
	if outcome != SteerNewTurn {
		t.Fatalf("outcome = %q, want %q", outcome, SteerNewTurn)
	}
	receipt, readErr := c.store.AttachmentReceipt(h.AgentID, requestID)
	if readErr != nil || receipt.Delivery != "claimed" {
		t.Fatalf("fallback waiting on the original turn: delivery=%q err=%v, want claimed", receipt.Delivery, readErr)
	}
	finishOriginal()
	select {
	case <-preparing:
	case <-time.After(5 * time.Second):
		t.Fatal("fallback did not reach preparation")
	}
	checkPermissionRetry(t, c, h.AgentID, permissionID, ErrNoPendingPermission)
	if as.ownsBusy() {
		t.Error("reserved fallback inherited the old prompt's busy authority")
	}
	as.mu.Lock()
	as.markTurnAnsweredLocked()
	as.mu.Unlock()
	if as.turnAnswered(fallbackTurn) {
		t.Error("correlated activity marked the reserved fallback consumed")
	}
	if err := c.WithTaskReportTurn(h.AgentID, as.generation, fallbackTurn, func() error {
		t.Error("strict report accepted for a reserved fallback")
		return nil
	}); !errors.Is(err, ErrTaskReportTurn) {
		t.Errorf("report eligibility for reserved fallback = %v", err)
	}
	receipt, readErr = c.store.AttachmentReceipt(h.AgentID, requestID)
	if readErr != nil || receipt.Delivery != "claimed" || receipt.ClaimTurnID != fallbackTurn {
		t.Errorf("reserved fallback receipt = %+v err=%v, want original claim on %s", receipt, readErr, fallbackTurn)
	}
	releaseFallback()
	if got := waitForPrompts(t, promptLog, 2); got[1] != "late correction" {
		t.Fatalf("provider prompts = %v, want unchanged fallback once", got)
	}
	waitForChunk(t, ch, "working")
	waitForRuntimeStatus(t, c, h.AgentID, "busy")
	receipt, readErr = c.store.AttachmentReceipt(h.AgentID, requestID)
	if readErr != nil || receipt.Delivery != "submitted" || receipt.ClaimTurnID != fallbackTurn {
		t.Fatalf("fallback receipt after begin = %+v err=%v, want same request submitted on turn 2", receipt, readErr)
	}
	if !as.ownsBusy() || !as.turnAnswered(fallbackTurn) {
		t.Error("executing fallback did not own busy and consumption")
	}
	accepted := false
	if err := c.WithTaskReportTurn(h.AgentID, as.generation, fallbackTurn, func() error {
		accepted = true
		return nil
	}); err != nil || !accepted {
		t.Errorf("report eligibility for executing fallback: accepted=%v err=%v", accepted, err)
	}

	if cancelled, err := c.Cancel(context.Background(), h.AgentID); err != nil || !cancelled {
		t.Fatalf("Cancel fallback = %v err %v, want cancelled", cancelled, err)
	}
	if got := waitForPrompts(t, promptLog, 3); got[2] != "after fallback" {
		t.Fatalf("post-cancel prompts = %v, want held Send as successor", got)
	}
	// The cancel ended only the fallback turn; the successor runs until released.
	release()
	waitTurnSettled(t, c, h.AgentID)

	events := history()
	userCounts := map[string]int{}
	var pendingSeq, retractedSeq int64
	turnEnds := 0
	for _, ev := range events {
		switch ev.Type {
		case EvUserPrompt:
			var prompt UserPromptData
			if err := json.Unmarshal(ev.Data, &prompt); err != nil {
				t.Fatalf("decode user prompt: %v", err)
			}
			if prompt.SteerPending && prompt.Text == "late correction" {
				pendingSeq = ev.Seq
				continue
			}
			userCounts[prompt.Text]++
		case EvSteerResolution:
			var resolution SteerResolutionData
			if json.Unmarshal(ev.Data, &resolution) == nil && resolution.Outcome == "retracted" {
				retractedSeq = resolution.PromptSeq
			}
		case EvTurnEnd:
			turnEnds++
		}
	}
	if pendingSeq == 0 || pendingSeq != retractedSeq {
		t.Fatalf("pending Steer seq = %d, retracted seq = %d", pendingSeq, retractedSeq)
	}
	if userCounts["late correction"] != 1 || userCounts["after fallback"] != 1 {
		t.Fatalf("user prompt counts = %v, want each host-owned prompt once", userCounts)
	}
	if turnEnds != 3 {
		t.Fatalf("turn_end count = %d, want one for each of three accepted prompts", turnEnds)
	}
}

// TestSteerIsUnavailableWithoutTheAdvertisement is the other half of FS-03.A33's
// capability rule: an adapter that does not advertise steering exposes no Steer
// control, and detection comes from the advertisement alone (TS-04.R49).
func TestSteerIsUnavailableWithoutTheAdvertisement(t *testing.T) {
	c, h, _, release, promptLog := busyAgent(t)

	if r, err := c.store.ReadRunning(h.AgentID); err != nil || r.SteeringAvailable {
		t.Fatalf("running row steering_available = %v err %v, want false", r.SteeringAvailable, err)
	}
	if _, err := c.Steer(context.Background(), h.AgentID, "nope"); !errors.Is(err, ErrSteeringUnsupported) {
		t.Fatalf("Steer without the advertisement = %v, want ErrSteeringUnsupported", err)
	}
	// Send is unaffected where Steer is unavailable.
	if held, err := c.SendPromptOrHold(context.Background(), h.AgentID, "queued"); err != nil || !held {
		t.Fatalf("SendPromptOrHold = held %v err %v, want held", held, err)
	}
	release()
	if got := waitForPrompts(t, promptLog, 2); got[1] != "queued" {
		t.Fatalf("prompts = %v, want the queued message delivered", got)
	}
}

// TestSteerPromotesTheHeldFollowUp is FS-03.A33's promotion case: an empty steer
// delivers the held message immediately and clears the hold, so it runs once, in
// the running turn, and not again as its own turn.
func TestSteerPromotesTheHeldFollowUp(t *testing.T) {
	steerLog := filepath.Join(t.TempDir(), "steer.log")
	c, h, _, release, promptLog := busyAgent(t, "FAKEACP_STEERING=1", "FAKEACP_STEER_LOG="+steerLog)
	ctx := context.Background()

	if _, err := c.SendPromptOrHold(ctx, h.AgentID, "changed my mind"); err != nil {
		t.Fatalf("SendPromptOrHold: %v", err)
	}
	outcome, err := c.Steer(ctx, h.AgentID, "")
	if err != nil {
		t.Fatalf("Steer promoting the held message: %v", err)
	}
	if outcome != SteerInjected {
		t.Fatalf("outcome = %q, want %q", outcome, SteerInjected)
	}
	if got := promptTexts(t, steerLog); len(got) != 1 || got[0] != "changed my mind" {
		t.Fatalf("steered prompts = %v, want the held message", got)
	}

	release()
	waitForPrompts(t, promptLog, 1)
	time.Sleep(150 * time.Millisecond)
	if got := promptTexts(t, promptLog); len(got) != 1 {
		t.Fatalf("provider prompts = %v, want the promoted message not to run twice", got)
	}
	if _, err := c.Steer(ctx, h.AgentID, ""); !errors.Is(err, ErrNothingHeld) {
		t.Fatalf("empty steer with nothing held = %v, want ErrNothingHeld", err)
	}
}

// TestRefusedSteerRestoresThePromotedFollowUp guards the one path where a refusal
// could destroy the person's message: a promoted hold exists only in the runtime,
// so a refused steer must put it back rather than swallow it (FS-03.R50).
func TestRefusedSteerRestoresThePromotedFollowUp(t *testing.T) {
	c, h, _, release, promptLog := busyAgent(t, "FAKEACP_STEERING=1", "FAKEACP_STEER_OUTCOME=reject")
	ctx := context.Background()

	if _, err := c.SendPromptOrHold(ctx, h.AgentID, "still wanted"); err != nil {
		t.Fatalf("SendPromptOrHold: %v", err)
	}
	if _, err := c.Steer(ctx, h.AgentID, ""); err == nil {
		t.Fatal("Steer against a refusing adapter = nil, want the adapter's reason")
	} else if !errors.Is(err, ErrSteerRefused) {
		t.Fatalf("refused steer error = %v, want ErrSteerRefused", err)
	}

	release()
	if got := waitForPrompts(t, promptLog, 2); got[1] != "still wanted" {
		t.Fatalf("prompts = %v, want the restored message delivered as the next turn", got)
	}
}

func TestSteeringMethodRefusalWithdrawsOnlyTheLiveOffer(t *testing.T) {
	steerLog := filepath.Join(t.TempDir(), "steers")
	c, h, _, release, promptLog := busyAgent(t, "FAKEACP_STEERING=1",
		"FAKEACP_STEER_OUTCOME=unsupported", "FAKEACP_STEER_LOG="+steerLog)
	ctx := context.Background()
	for _, txt := range []string{"refused", "do not attempt again"} {
		if _, err := c.Steer(ctx, h.AgentID, txt); !errors.Is(err, ErrSteeringUnsupported) {
			t.Fatalf("Steer %q: %v", txt, err)
		}
	}
	if run, err := c.store.ReadRunning(h.AgentID); err != nil || run.SteeringAvailable {
		t.Fatalf("running steering availability: %t, %v", run.SteeringAvailable, err)
	}
	if got := promptTexts(t, steerLog); len(got) != 1 || got[0] != "refused" {
		t.Fatalf("provider Steer requests: %v", got)
	}
	if held, err := c.SendPromptOrHold(ctx, h.AgentID, "ordinary send"); err != nil || !held {
		t.Fatalf("Send after Steer refusal: held=%t, %v", held, err)
	}
	release()
	if got := waitForPrompts(t, promptLog, 2); got[1] != "ordinary send" {
		t.Fatalf("provider prompts: %v", got)
	}
}

// TestDecodeSteeringSupportReadsTheAdvertisementAlone pins INV §12's defensive
// read: anything other than an explicit supported advertisement is unsupported,
// so an unknown adapter degrades to Send-only instead of exposing a control it
// would reject.
func TestDecodeSteeringSupportReadsTheAdvertisementAlone(t *testing.T) {
	cases := []struct {
		name string
		body string
		want bool
	}{
		{"advertised", `{"_meta":{"steering":{"supported":true}}}`, true},
		{"explicitly unsupported", `{"_meta":{"steering":{"supported":false}}}`, false},
		{"no meta", `{"protocolVersion":1}`, false},
		{"other extensions only", `{"_meta":{"goal":{"version":1}}}`, false},
		{"wrong type", `{"_meta":{"steering":"yes"}}`, false},
		{"unreadable", `not json`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := decodeSteeringSupport(json.RawMessage(tc.body)); got != tc.want {
				t.Fatalf("decodeSteeringSupport(%s) = %v, want %v", tc.body, got, tc.want)
			}
		})
	}
}

// TestMapSteerResultRejectsAnythingButTheTwoOutcomes keeps an adapter's "failed"
// or its promptRequired fallback from being read as success and silently
// downgraded to a queue (FS-03.R50, INV §12).
func TestMapSteerResultRejectsAnythingButTheTwoOutcomes(t *testing.T) {
	if got, err := mapSteerResult(json.RawMessage(`{"outcome":"injected"}`), nil); err != nil || got != SteerInjected {
		t.Fatalf("injected = %q err %v", got, err)
	}
	if got, err := mapSteerResult(json.RawMessage(`{"outcome":"startedNewTurn"}`), nil); err != nil || got != SteerNewTurn {
		t.Fatalf("startedNewTurn = %q err %v", got, err)
	}
	if got, err := mapSteerResult(json.RawMessage(`{"outcome":"promptRequired","reason":"noRunningTurn"}`), nil); err != nil || got != steerPromptRequired {
		t.Fatalf("promptRequired = %q err %v", got, err)
	}
	for _, body := range []string{`{"outcome":"failed"}`, `{}`, `nope`} {
		if got, err := mapSteerResult(json.RawMessage(body), nil); err == nil {
			t.Fatalf("mapSteerResult(%s) = %q, want an error", body, got)
		}
	}
	sentinel := errors.New("transport gone")
	if _, err := mapSteerResult(nil, sentinel); !errors.Is(err, sentinel) {
		t.Fatalf("call error = %v, want it surfaced verbatim", err)
	}
}

// TS-14.R4: events carry the executing turn, not the counter. The held
// successor's id is reserved before the first turn's terminal emission, yet
// that turn_end still names the original turn and the successor's events name
// its own.
func TestEventsCarryTheExecutingTurnAcrossAHeldSuccessor(t *testing.T) {
	var history func() []Event
	c, h, ch, release, _ := busyAgentRecording(t, &history)
	ctx := context.Background()
	events := history()
	first := ""
	for _, ev := range events {
		if ev.Type == EvUserPrompt {
			first = ev.TurnID
		}
	}
	if first == "" {
		t.Fatal("the first turn's prompt carries no executing turn id")
	}
	if held, err := c.SendPromptOrHold(ctx, h.AgentID, "second"); err != nil || !held {
		t.Fatalf("SendPromptOrHold = %v %v", held, err)
	}
	release()
	var ends, prompts []string
	deadline := time.After(5 * time.Second)
	for len(ends) < 2 {
		select {
		case ev := <-ch:
			switch ev.Type {
			case EvTurnEnd:
				ends = append(ends, ev.TurnID)
			case EvUserPrompt:
				prompts = append(prompts, ev.TurnID)
			}
		case <-deadline:
			t.Fatalf("turn ends = %v", ends)
		}
	}
	if ends[0] != first || len(prompts) != 1 || prompts[0] == first || ends[1] != prompts[0] {
		t.Fatalf("turn ends %v, successor prompt %v, first turn %s", ends, prompts, first)
	}
}

// FS-03.R99/R134, TS-01.R54: a follow-up accepted while the turn was healthy
// is never submitted when the turn's end latches a history failure. Its claim
// is released unsent, so the person recovers it explicitly.
func TestHeldSurvivesHistoryRefusal(t *testing.T) {
	c, h, _, release, promptLog := busyAgent(t)
	if held, err := c.SendPromptOrHold(context.Background(), h.AgentID, "keep this follow-up"); err != nil || !held {
		t.Fatalf("hold = %v, %v", held, err)
	}
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	as.journal.Attach(&recordingWriter{syncFail: true}, &removalIndexer{})
	release()
	// The turn settles and its successor is refused before any write.
	deadline := time.Now().Add(5 * time.Second)
	for {
		as.mu.Lock()
		idle := !as.turn.turnActive
		as.mu.Unlock()
		recovery, err := c.store.AttachmentRecovery(h.AgentID)
		if idle && err == nil && recovery.ReleaseReason == "unsent" && strings.Contains(recovery.MessageJSON, "keep this follow-up") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("recovery after history refusal = %+v %v; native prompts = %v", recovery, err, promptTexts(t, promptLog))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := promptTexts(t, promptLog); len(got) != 1 {
		t.Fatalf("native prompts = %v; the refused follow-up must not be submitted", got)
	}
}
