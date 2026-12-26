package server

import (
	"context"
	"errors"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestSendNowSubmissionReplaysOriginalReceipt(t *testing.T) {
	for _, tc := range []struct {
		name             string
		stopBeforeReturn bool
	}{
		{name: "pending admission"},
		{name: "admission wins before Stop", stopBeforeReturn: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const id, originalID, commandID, generation = "a_now", "first-send", "send-now", "g1"
			store := openSendSubmissionStore(t, id)
			if err := store.CreateAttachmentReceipt(state.AttachmentReceipt{
				AgentID: id, RequestID: originalID, Action: "prompt", PayloadHash: "original",
				MessageJSON: `{"text":"queued input"}`,
			}); err != nil {
				t.Fatal(err)
			}
			head, err := store.QueueChatInput(id, originalID, state.ChatEnqueue{Generation: generation, AfterSeq: 7})
			if err != nil {
				t.Fatal(err)
			}
			release := func() {
				t.Helper()
				released, err := store.ReleaseChatQueue(id, generation)
				if err != nil || len(released) != 1 || released[0] != originalID {
					t.Fatalf("Stop should release the original receipt: %v, %v", released, err)
				}
			}
			var admissions, publications int
			op := sendNowSubmission{
				store: store,
				admitHead: func(_ context.Context, agentID, requestID, heldID string, revision int64) error {
					admissions++
					if agentID != id || requestID != commandID || heldID != head.QueueEntryID || revision != 1 {
						t.Fatalf("unexpected runtime selectors: %q, %q, %q, %d", agentID, requestID, heldID, revision)
					}
					_, err := store.RequestChatManualAdmission(agentID, state.ChatManualAdmission{
						RequestID: requestID, Generation: generation, HeldID: heldID, Revision: revision, SendNow: true,
					})
					if err != nil {
						t.Fatal(err)
					}
					if tc.stopBeforeReturn {
						release()
						return runtime.ErrNoHandle
					}
					return nil
				},
				publishRecoveryChanged: func(agentID, requestID string) {
					publications++
					if agentID != id || requestID != commandID {
						t.Fatalf("unexpected recovery publication: %q, %q", agentID, requestID)
					}
				},
			}
			checkConflict := func(requestID, heldID string, revision int64) {
				t.Helper()
				if _, ae := op.submit(t.Context(), id, requestID, heldID, revision); ae == nil || ae.Code != runtime.CodeConflict {
					t.Fatalf("expected conflict for %q, %q, %d: %v", requestID, heldID, revision, ae)
				}
			}
			checkReceipt := func(delivery string, replay bool) {
				t.Helper()
				result, ae := op.submit(t.Context(), id, commandID, head.QueueEntryID, 1)
				rec := result.receipt
				if ae != nil || result.replay != replay || rec.RequestID != originalID || rec.Delivery != delivery ||
					rec.QueueEntryID != head.QueueEntryID || rec.Revision != 1 || rec.AfterSeq != 7 {
					t.Fatalf("want original receipt with delivery=%q replay=%v: %+v, %v", delivery, replay, result, ae)
				}
			}
			checkConflict(originalID, head.QueueEntryID, 1)
			wantPublications := 0
			if !tc.stopBeforeReturn {
				checkReceipt("held", false)
				release()
				wantPublications = 1
			}
			checkReceipt("released", true)
			checkReceipt("released", true)
			checkConflict(commandID, "other-head", 1)
			checkConflict(commandID, head.QueueEntryID, 2)
			if admissions != 1 || publications != wantPublications {
				t.Fatalf("got %d admissions and %d publications, want 1 and %d", admissions, publications, wantPublications)
			}
			if _, err := store.AttachmentReceipt(id, commandID); !errors.Is(err, state.ErrNotFound) {
				t.Fatalf("Send now created a second input receipt: %v", err)
			}
			// A Send or typed Steer that already passed its preflight must
			// still lose at the write boundary once Send now owns this ID.
			if err := store.CreateAttachmentReceipt(state.AttachmentReceipt{
				AgentID: id, RequestID: commandID, Action: "prompt", PayloadHash: "different", MessageJSON: `{"text":"different"}`,
			}); !errors.Is(err, state.ErrChatSubmissionConflict) {
				t.Fatalf("receipt write reused the Send now ID: %v", err)
			}
			if claimed, err := store.ClaimAttachmentRecovery(id, originalID, commandID, "different"); claimed || !errors.Is(err, state.ErrChatSubmissionConflict) {
				t.Fatalf("recovery claim reused the Send now ID: %v %v", claimed, err)
			}
			if _, err := store.RecordDraftSendRefusal(id, commandID, "message_too_large"); !errors.Is(err, state.ErrChatSubmissionConflict) {
				t.Fatalf("draft refusal reused the Send now ID: %v", err)
			}
		})
	}
}

func TestSendNowSubmissionStopsOnReceiptReadFailure(t *testing.T) {
	const id = "a_now"
	store := openSendSubmissionStore(t, id)
	if _, err := store.DB().Exec(`DROP TABLE attachment_receipts`); err != nil {
		t.Fatal(err)
	}
	op := sendNowSubmission{
		store: store,
		admitHead: func(context.Context, string, string, string, int64) error {
			t.Fatal("unreadable message identity reached runtime admission")
			return nil
		},
		publishRecoveryChanged: func(string, string) {
			t.Fatal("unreadable message identity published a recovery change")
		},
	}
	if _, ae := op.submit(t.Context(), id, "now", "held", 1); ae == nil || ae.Code != runtime.CodeInternal {
		t.Fatalf("want internal read error, got %v", ae)
	}
}

func TestSendNowSubmissionRejectsReceiptCreatedAfterLookup(t *testing.T) {
	const id, originalID, commandID, generation = "a_now", "original", "shared", "g1"
	store := openSendSubmissionStore(t, id)
	addReceipt := func(requestID string) {
		t.Helper()
		if err := store.CreateAttachmentReceipt(state.AttachmentReceipt{
			AgentID: id, RequestID: requestID, PayloadHash: requestID, MessageJSON: `{"text":"input"}`, Action: "prompt",
		}); err != nil {
			t.Fatal(err)
		}
	}
	addReceipt(originalID)
	head, err := store.QueueChatInput(id, originalID, state.ChatEnqueue{Generation: generation})
	if err != nil {
		t.Fatal(err)
	}
	op := sendNowSubmission{
		store: store,
		admitHead: func(_ context.Context, id, requestID, heldID string, revision int64) error {
			addReceipt(commandID)
			_, claimed, err := store.ClaimChatQueueHead(id, state.ChatQueueClaim{
				Generation: generation, TurnID: "turn",
				Manual: &state.ChatManualAdmission{RequestID: requestID, Generation: generation, HeldID: heldID, Revision: revision, SendNow: true},
			})
			if claimed || !errors.Is(err, state.ErrChatSubmissionConflict) {
				t.Fatalf("claim crossed the competing receipt: claimed=%v err=%v", claimed, err)
			}
			return err
		},
		publishRecoveryChanged: func(string, string) {
			t.Fatal("conflicting Send now published a recovery change")
		},
	}
	if _, ae := op.submit(t.Context(), id, commandID, head.QueueEntryID, head.Revision); ae == nil || ae.Code != runtime.CodeConflict {
		t.Fatalf("want request conflict, got %v", ae)
	}
	held, err := store.ChatQueueHead(id)
	if err != nil || held.QueueEntryID != head.QueueEntryID || held.ManualAdmissionRequestID != "" {
		t.Fatalf("conflict changed the queue head: %+v %v", held, err)
	}
}
