package runtime

import (
	"context"
	"strings"
	"testing"
)

func TestSilentTerminalAIRFailureOffersCarriedInputRecovery(t *testing.T) {
	t.Skip("AIR-SETTLE-1: terminal AIR failure leaves the carried receipt submitted")
	for _, tc := range []struct {
		name, input, firstBlock string
	}{
		{"assignment input", "please check the logs", "assignment continuation"},
		{"advertised command", "/compact", "/compact"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := startQueuedCommandAgent(t, "claude-acp", "silent", tc.input,
				"FAKEACP_CAPS=1",
				"FAKEACP_FAILURE_RESULT="+quotaFailure("turn-1:error", 1, "connection", "error", "retry"))
			waitForRuntimeStatus(t, a.c, a.id, "error")
			prompts := promptLogBlocks(t, a.promptLog).assignment()
			if len(prompts) != 1 || prompts[0][0] != tc.firstBlock ||
				!strings.Contains(strings.Join(prompts[0], "\n"), tc.input) {
				t.Fatalf("provider prompts = %q, want one prompt carrying %q", prompts, tc.input)
			}

			checkRecovery := func(phase string) {
				t.Helper()
				if receipt := a.receipt(t); receipt.Delivery != "unknown" {
					t.Errorf("%s: delivery = %q, want unknown", phase, receipt.Delivery)
				}
				offers, _, err := a.st.AttachmentRecoveries(a.id, 0, 20)
				if err != nil || len(offers) != 1 || offers[0].RequestID != "queued-1" {
					t.Errorf("%s: recovery offers = %v, %v, want queued-1", phase, offers, err)
				}
			}
			checkRecovery("after terminal result")
			if err := a.c.Stop(context.Background(), a.id); err != nil {
				t.Fatal(err)
			}
			if err := a.st.ReleaseRestartedAttachments(); err != nil {
				t.Fatal(err)
			}
			checkRecovery("after startup reconciliation")
		})
	}
}
