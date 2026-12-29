package submission

import (
	"context"
	"errors"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/attachment"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestTypedSteerSubmissionFileDisposition(t *testing.T) {
	for _, tc := range []struct {
		name      string
		delivery  string
		steerErr  error
		errorCode string
	}{
		{name: "before admission", steerErr: runtime.ErrSteeringUnsupported, errorCode: runtime.CodeConflict},
		{name: "provider refusal", delivery: "failed", steerErr: errors.Join(runtime.ErrMessageAccepted, runtime.ErrSteerRefused), errorCode: runtime.CodeInternal},
		{name: "lost acknowledgement", delivery: "unknown", steerErr: runtime.ErrMessageAccepted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const id, requestID = "a_steer", "steer-1"
			store := openSendSubmissionStore(t, id)
			msg := runtime.Message{RequestID: requestID, Text: "see notes", Attachments: []attachment.Descriptor{
				{ID: "original-file", Name: "notes.txt", Size: 5, SHA256: "notes-hash"},
			}}
			retained := false
			retain := func() {
				rec, err := store.AttachmentReceipt(id, requestID)
				if err != nil || rec.Action != "steer" || rec.Delivery != "prepared" {
					t.Fatalf("retain requires the prepared Steer receipt: %+v, %v", rec, err)
				}
				retained = true
			}
			calls := 0
			op := TypedSteer{MapAdmissionError: SessionOpError,
				Receipts: SteerReceipts{Store: store},
				SteerMessage: func(_ context.Context, agentID string, submitted runtime.Message) (runtime.SteerOutcome, error) {
					calls++
					if !retained || agentID != id || submitted.RequestID != requestID || submitted.Text != "see notes" ||
						len(submitted.Attachments) != 1 || submitted.Attachments[0].ID != "original-file" {
						t.Fatalf("runtime received input before retention or with different content: %+v", submitted)
					}
					if tc.delivery != "" {
						if err := store.SetAttachmentDelivery(id, requestID, tc.delivery); err != nil {
							t.Fatal(err)
						}
					}
					return "", tc.steerErr
				},
			}
			result, ae := op.Submit(t.Context(), id, msg, retain)
			if tc.errorCode == "" && ae != nil || tc.errorCode != "" && (ae == nil || ae.Code != tc.errorCode) {
				t.Fatalf("settlement error = %v, want code %q", ae, tc.errorCode)
			}
			if result.FilesTransferred != (tc.delivery != "") || result.Replay || calls != 1 {
				t.Fatalf("initial disposition = %+v, runtime calls = %d", result, calls)
			}
			if tc.name == "lost acknowledgement" && result.Receipt.Delivery != "unknown" {
				t.Fatalf("settlement lost the uncertain receipt: %+v", result)
			}
			if tc.delivery == "" {
				if _, err := store.AttachmentReceipt(id, requestID); !errors.Is(err, state.ErrNotFound) {
					t.Fatalf("pre-admission refusal left a receipt: %v", err)
				}
				return
			}
			msg.Attachments[0].ID = "retry-file"
			rejectRetention := func() { t.Fatal("retry retained new files") }
			result, ae = op.Submit(t.Context(), id, msg, rejectRetention)
			if ae != nil || !result.Replay || result.FilesTransferred || result.Receipt.Delivery != tc.delivery || calls != 1 {
				t.Fatalf("retry disposition = %+v, error = %v, runtime calls = %d", result, ae, calls)
			}
			msg.Text = "different content"
			result, ae = op.Submit(t.Context(), id, msg, rejectRetention)
			if ae == nil || ae.Code != runtime.CodeConflict || result.FilesTransferred || calls != 1 {
				t.Fatalf("changed payload disposition = %+v, error = %v, runtime calls = %d", result, ae, calls)
			}
		})
	}
}
