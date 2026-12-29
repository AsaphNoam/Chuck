package submission

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// Exercise R83's operation without Server or a provider. The execution
// double moves real receipts at the same boundaries as the runtime.
func openSendSubmissionStore(t *testing.T, id string) *state.Store {
	t.Helper()
	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.WriteAgent(state.Agent{AgentID: id, Name: "Send test", Project: "alpha", Interface: "chat", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	return store
}

func TestSendSubmissionReplaysCurrentReceiptWithoutAnotherWake(t *testing.T) {
	const id, requestID, turnID = "a_send", "send-1", "turn-1"
	store := openSendSubmissionStore(t, id)
	msg := runtime.Message{Text: "review the notes", RequestID: requestID}
	var routes, retains, sends, wakes int
	op := Send{MapAdmissionError: SessionOpError,
		Store: store, Log: slog.New(slog.DiscardHandler),
		AdmitConversation: func(_ context.Context, receipt state.AttachmentReceipt, _ runtime.Message) (state.AttachmentReceipt, bool, error) {
			routes++
			_, err := store.AttachmentReceipt(id, requestID)
			if !errors.Is(err, state.ErrNotFound) || receipt.AgentID != id || receipt.RequestID != requestID {
				t.Fatalf("assignment routing must precede a standalone receipt: %+v, %v", receipt, err)
			}
			return state.AttachmentReceipt{}, false, nil
		},
		SendMessage: func(_ context.Context, agentID string, submitted runtime.Message) (bool, error) {
			sends++
			if agentID != id || submitted.RequestID != requestID || submitted.Text != msg.Text || retains != 1 {
				t.Fatalf("unexpected admission arguments or order: %q, %+v, retains=%d", agentID, submitted, retains)
			}
			if wakes == 0 {
				return false, runtime.ErrNoHandle
			}
			claimed, err := store.ClaimDirectChatInput(id, requestID, turnID)
			if err != nil || !claimed {
				t.Fatalf("claim prepared receipt: %v, %v", claimed, err)
			}
			return false, nil
		},
		Wake: func(context.Context, string) (bool, *runtime.APIError) {
			wakes++
			return true, nil
		},
	}
	retain := func() {
		rec, err := store.AttachmentReceipt(id, requestID)
		if err != nil || rec.Delivery != "prepared" {
			t.Fatalf("file retention needs a durable receipt: %+v, %v", rec, err)
		}
		retains++
	}
	result, ae := op.Submit(t.Context(), id, msg, "", true, retain)
	if ae != nil || !result.FilesTransferred || result.Replay || result.Receipt.Delivery != "claimed" {
		t.Fatalf("Send must acknowledge admission before writing: %+v, %v", result, ae)
	}
	writing, err := store.MarkChatInputWriting(id, requestID, turnID)
	if err != nil || !writing {
		t.Fatalf("begin provider write: %v, %v", writing, err)
	}
	result, ae = op.Submit(t.Context(), id, msg, "", true, retain)
	if ae != nil || result.FilesTransferred || !result.Replay || result.Receipt.Delivery != "writing" {
		t.Fatalf("exact replay must reflect the current receipt without transferring files: %+v, %v", result, ae)
	}
	msg.Text = "different text"
	result, ae = op.Submit(t.Context(), id, msg, "", true, retain)
	if ae == nil || ae.Code != runtime.CodeConflict || result.FilesTransferred {
		t.Fatalf("changed payload must conflict without transferring files: %+v, %v", result, ae)
	}
	if routes != 1 || retains != 1 || sends != 2 || wakes != 1 {
		t.Fatalf("want one routing, one retention and one wake between admissions; got %d, %d, %d, %d", routes, retains, wakes, sends)
	}
}

func TestSendSubmissionDraftRefusalReleasesFileOwnership(t *testing.T) {
	const id, requestID = "a_send", "send-refused"
	store := openSendSubmissionStore(t, id)
	var sends int
	op := Send{MapAdmissionError: SessionOpError,
		Store: store, Log: slog.New(slog.DiscardHandler),
		AdmitConversation: func(context.Context, state.AttachmentReceipt, runtime.Message) (state.AttachmentReceipt, bool, error) {
			return state.AttachmentReceipt{}, false, nil
		},
		SendMessage: func(context.Context, string, runtime.Message) (bool, error) {
			sends++
			return false, runtime.ErrChatQueueFull
		},
	}
	msg := runtime.Message{Text: "leave this draft intact", RequestID: requestID}
	result, ae := op.Submit(t.Context(), id, msg, "", true, func() {})
	if ae == nil || ae.Code != runtime.CodeQueueFull || result.FilesTransferred {
		t.Fatalf("queue refusal must return ownership to HTTP cleanup: %+v, %v", result, ae)
	}
	if _, err := store.AttachmentReceipt(id, requestID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("refused Send left a receipt: %v", err)
	}
	decision, err := store.DraftSendDecision(id, requestID)
	if err != nil || decision != "refused" {
		t.Fatalf("exact draft decision = %q, %v", decision, err)
	}
	result, ae = op.Submit(t.Context(), id, msg, "", true, func() { t.Fatal("refused replay retained files") })
	if ae == nil || ae.Code != runtime.CodeConflict || result.FilesTransferred || sends != 1 {
		t.Fatalf("refused replay performed another admission: %+v, %v, sends=%d", result, ae, sends)
	}
}
