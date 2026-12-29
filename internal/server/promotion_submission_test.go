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
	"github.com/AsaphNoam/Chuck/internal/submission"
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
			op := submission.Promotion{
				Receipts: submission.SteerReceipts{Store: srv.stateStore},
				HeldMessage: func(id string) (runtime.Message, int64, error) {
					msg, seq, err := srv.registry.HeldMessage(id)
					if !afterReceiptRead {
						admit()
					}
					return msg, seq, err
				},
				SteerMessage: func(ctx context.Context, id string, msg runtime.Message) (runtime.SteerOutcome, error) {
					if afterReceiptRead {
						admit()
					}
					return srv.registry.SteerMessage(ctx, id, msg)
				},
			}
			result, ae := op.Submit(t.Context(), id, runtime.Message{RequestID: "steer-intent"}, heldID, 1)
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
