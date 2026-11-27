package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// QUOTA-RECOVERY-OFFER-1, FS-01.R42/FS-03.R100: a prompt refused by provider
// quota stays offered while its continuation is pending or fails. Once Chuck's
// continuation of that chain succeeds, only that exact input stops being
// offered for resend, and mounted views are told to refetch it.
func TestQuotaContinuationSettlesInterruptedInputOnly(t *testing.T) {
	jerusalem, err := time.LoadLocation("Asia/Jerusalem")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(jerusalem)
	if now.Hour() == 22 && now.Minute() == 0 || now.Hour() == 21 && now.Minute() == 59 {
		t.Skip("observed at the reset minute boundary")
	}
	gate := filepath.Join(t.TempDir(), "reject")
	if err := os.WriteFile(gate, []byte("quota"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKEACP_PROMPT_REJECT_GATE", gate)
	t.Setenv("FAKEACP_PROMPT_REJECT_DATA", `{}`)
	t.Setenv("FAKEACP_PROMPT_REJECT_MESSAGE", "Internal error: You've hit your monthly spend limit · your session limit resets 10pm (Asia/Jerusalem)")
	srv, ts, promptLog := activationTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	if err := srv.stateStore.CreateAttachmentReceipt(state.AttachmentReceipt{
		AgentID: id, RequestID: "unrelated-unknown", PayloadHash: "unrelated",
		MessageJSON: `{"text":"other","attachments":[]}`, Action: "prompt",
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.SetAttachmentDelivery(id, "unrelated-unknown", "unknown"); err != nil {
		t.Fatal(err)
	}
	// Uncertain input from another interruption is bound to its own chain.
	if _, err := srv.stateStore.DB().Exec(`UPDATE attachment_receipts SET quota_chain_id='other-chain' WHERE agent_id=? AND request_id='unrelated-unknown'`, id); err != nil {
		t.Fatal(err)
	}
	const source = "quota-interrupted-request"
	if resp, body := post(t, ts.URL+"/api/sessions/"+id+"/prompt", map[string]string{"text": "keep investigating", "request_id": source}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("prompt = %d: %s", resp.StatusCode, body)
	}
	waitPrompts(t, promptLog, 1)
	scheduled := waitQuota(t, srv, id, func(q state.QuotaIntent) bool { return q.State == state.QuotaScheduled })
	waitStatus(t, srv, id, "error")
	assertRecovery := func(requestID, want string) {
		t.Helper()
		resp, err := http.Get(ts.URL + "/api/sessions/" + id + "/prompt?recovery_request_id=" + requestID)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var snapshot struct {
			RecoveryStatus string `json:"recovery_status"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&snapshot); err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("recovery %s status=%d err=%v", requestID, resp.StatusCode, err)
		}
		if snapshot.RecoveryStatus != want {
			q, _ := srv.stateStore.GetQuota(id)
			t.Fatalf("recovery %s = %s, want %s (quota %+v)", requestID, snapshot.RecoveryStatus, want, q)
		}
	}
	assertRecovery(source, "offered")

	makeDue := func() {
		t.Helper()
		if _, err := srv.stateStore.DB().Exec(`UPDATE quota_intents SET due_at=? WHERE agent_id=?`, time.Now().UTC().Add(-time.Second).Format(time.RFC3339), id); err != nil {
			t.Fatal(err)
		}
	}
	// A continuation renewed by quota keeps the chain and the offer.
	makeDue()
	srv.dispatchQuotaContinuations(context.Background())
	waitPrompts(t, promptLog, 2)
	renewed := waitQuota(t, srv, id, func(q state.QuotaIntent) bool {
		return q.State == state.QuotaScheduled && q.EpisodeID != scheduled.EpisodeID
	})
	if renewed.ChainID != scheduled.ChainID {
		t.Fatalf("renewed chain = %s, want %s", renewed.ChainID, scheduled.ChainID)
	}
	assertRecovery(source, "offered")
	waitTurnReleased(t, srv, id)

	events, unsubscribe := srv.eventBus.Subscribe()
	defer unsubscribe()
	if err := os.Remove(gate); err != nil {
		t.Fatal(err)
	}
	makeDue()
	srv.dispatchQuotaContinuations(context.Background())
	waitPrompts(t, promptLog, 3)
	waitQuota(t, srv, id, func(q state.QuotaIntent) bool { return q.State == state.QuotaContinued && q.SuccessConfirmed })
	assertRecovery(source, "settled")
	assertRecovery("unrelated-unknown", "offered")
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-events:
			if ev.Type != "input_recovery_changed" {
				continue
			}
			raw, _ := json.Marshal(ev.Data)
			var data struct {
				RequestID string `json:"request_id"`
			}
			if json.Unmarshal(raw, &data) != nil || data.RequestID != source {
				t.Fatalf("recovery change = %s, want only %s", raw, source)
			}
			return
		case <-deadline:
			t.Fatal("no input_recovery_changed for the settled input")
		}
	}
}
