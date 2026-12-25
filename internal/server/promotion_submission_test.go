package server

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestPromotionSubmissionLosesHeadToAutomaticAdmission(t *testing.T) {
	for _, afterReceiptRead := range []bool{false, true} {
		name := "before receipt read"
		if afterReceiptRead {
			name = "after receipt read"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			promptLog, steerLog := filepath.Join(dir, "prompts"), filepath.Join(dir, "steers")
			t.Setenv("FAKEACP_STEERING", "1")
			t.Setenv("FAKEACP_PROMPT_LOG", promptLog)
			t.Setenv("FAKEACP_STEER_LOG", steerLog)
			srv, handler, id, release := busyAttachmentTestServer(t)
			const requestID, queuedText = "queued-send", "deliver on turn end"
			base := "/api/sessions/" + id
			resp, body := postJSONHandler(t, handler, base+"/prompt", map[string]string{
				"text": queuedText, "request_id": requestID,
			})
			heldID := fieldOf(t, body, "held_id")
			if resp.StatusCode != http.StatusAccepted || heldID == "" {
				t.Fatalf("hold: %d %s", resp.StatusCode, body)
			}
			var winner state.AttachmentReceipt
			admit := func() {
				release()
				deadline := time.Now().Add(5 * time.Second)
				for {
					var err error
					winner, err = srv.stateStore.AttachmentReceipt(id, requestID)
					if err != nil {
						t.Fatal(err)
					}
					if winner.Delivery == "submitted" {
						return
					}
					if time.Now().After(deadline) {
						t.Fatalf("automatic admission did not submit: %s", winner.Delivery)
					}
					time.Sleep(5 * time.Millisecond)
				}
			}
			op := promotionSubmission{
				receipts: steerReceiptOperation{store: srv.stateStore},
				heldMessage: func(id string) (runtime.Message, int64, error) {
					msg, seq, err := srv.registry.HeldMessage(id)
					if !afterReceiptRead {
						admit()
					}
					return msg, seq, err
				},
				steerMessage: func(ctx context.Context, id string, msg runtime.Message) (runtime.SteerOutcome, error) {
					if afterReceiptRead {
						admit()
					}
					return srv.registry.SteerMessage(ctx, id, msg)
				},
			}
			result, ae := op.submit(t.Context(), id, runtime.Message{RequestID: "steer-intent"}, heldID, 1)
			reply := httptest.NewRecorder()
			srv.writeSteerSubmission(reply, id, result, ae)
			if reply.Code != http.StatusConflict || !bytes.Contains(reply.Body.Bytes(), []byte(`"code":"held_changed"`)) {
				t.Fatalf("lost promotion selection: %d %s", reply.Code, reply.Body)
			}
			saved, err := srv.stateStore.AttachmentReceipt(id, requestID)
			if err != nil || !reflect.DeepEqual(saved, winner) {
				t.Fatalf("promotion modified the winning Send receipt: %+v, %v", saved, err)
			}
			prompts, err := os.ReadFile(promptLog)
			if err != nil || bytes.Count(prompts, []byte(queuedText)) != 1 {
				t.Fatalf("expected one ordinary prompt for the held entry: %s, %v", prompts, err)
			}
			if wire, err := os.ReadFile(steerLog); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("lost promotion reached provider Steer: %s, %v", wire, err)
			}
		})
	}
}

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
