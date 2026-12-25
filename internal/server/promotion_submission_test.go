package server

import (
	"context"
	"reflect"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestPromotionSubmissionUsesOriginalReceiptAndRuntimeSelectors(t *testing.T) {
	const id, requestID, generation = "a_promotion", "original-send", "generation"
	store := openSendSubmissionStore(t, id)
	if err := store.CreateAttachmentReceipt(state.AttachmentReceipt{
		AgentID: id, RequestID: requestID, Action: "prompt", PayloadHash: "original-hash",
		MessageJSON: `{"text":"queued text"}`, OriginalJSON: `{"action":"prompt","text":"queued text"}`,
	}); err != nil {
		t.Fatal(err)
	}
	head, err := store.QueueChatInput(id, requestID, state.ChatEnqueue{Generation: generation, AfterSeq: 12})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	op := promotionSubmission{
		receipts: steerReceiptOperation{store: store},
		heldMessage: func(string) (runtime.Message, int64, error) {
			return runtime.Message{RequestID: requestID, HeldID: head.QueueEntryID, Text: "queued text"}, head.AfterSeq, nil
		},
		steerMessage: func(_ context.Context, agentID string, selector runtime.Message) (runtime.SteerOutcome, error) {
			calls++
			if agentID != id || selector.RequestID != requestID || selector.HeldID != head.QueueEntryID ||
				selector.Text != "" || len(selector.Attachments) != 0 {
				t.Fatalf("runtime must receive the original identity and empty payload: %+v", selector)
			}
			wantRevision := head.Revision
			if calls == 1 {
				wantRevision++
			}
			if selector.ExpectedRevision != wantRevision {
				t.Fatalf("runtime revision = %d, want %d", selector.ExpectedRevision, wantRevision)
			}
			if calls == 1 {
				return "", runtime.ErrHeldChanged
			}
			_, claimed, err := store.ClaimChatQueueHead(id, state.ChatQueueClaim{
				Generation: generation, HeldID: head.QueueEntryID, Revision: head.Revision, Steer: true,
			})
			if err != nil || !claimed {
				t.Fatalf("claim original queue entry: %t, %v", claimed, err)
			}
			if err := store.SetAttachmentDelivery(id, requestID, "submitted"); err != nil {
				t.Fatal(err)
			}
			return runtime.SteerInjected, nil
		},
	}
	cmd := runtime.Message{RequestID: "promotion-command", Text: "  "}
	result, ae := op.submit(t.Context(), id, cmd, head.QueueEntryID, head.Revision+1)
	if ae == nil || ae.Code != runtime.CodeHeldChanged || result.receipt.RequestID != "" || result.filesTransferred {
		t.Fatalf("stale revision must refuse without accepting the old receipt: %+v, %v", result, ae)
	}
	after, err := store.ChatQueueHead(id)
	if err != nil || !reflect.DeepEqual(after, head) {
		t.Fatalf("stale promotion changed the queue: %+v, %v", after, err)
	}
	result, ae = op.submit(t.Context(), id, cmd, head.QueueEntryID, head.Revision)
	if ae != nil || result.replay || result.filesTransferred || result.receipt.RequestID != requestID ||
		result.receipt.Delivery != "submitted" || result.receipt.Outcome != "steered" || result.receipt.Action != "steer" {
		t.Fatalf("promotion must acknowledge the settled original receipt: %+v, %v", result, ae)
	}
	saved, err := store.AttachmentReceipt(id, requestID)
	if err != nil || saved.PayloadHash != head.PayloadHash || saved.OriginalJSON != head.OriginalJSON || saved.MessageJSON != head.MessageJSON {
		t.Fatalf("promotion replaced original request evidence: %+v, %v", saved, err)
	}
	if calls != 2 {
		t.Fatalf("runtime calls = %d, want 2", calls)
	}
}
