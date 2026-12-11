package runtime

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// UR1207-RECOVER-1 (FS-03.R100, INV §§19/20): when the provider exits mid-turn, a prompt it
// visibly answered keeps its submitted receipt and offers no resend; a prompt with no provider
// output stays uncertain. An error response after output, such as a quota refusal, also stays
// uncertain so its recovery offer survives (FS-01.R42).
func TestPromptReceiptAfterExitFollowsProviderOutput(t *testing.T) {
	for _, tc := range []struct {
		name   string
		silent bool
		reject bool
		want   string
	}{{"answered", false, false, "submitted"}, {"silent", true, false, "unknown"}, {"error_response", false, true, "unknown"}} {
		t.Run(tc.name, func(t *testing.T) {
			c, spec := newChatTest(t, "hold_turn")
			dir := t.TempDir()
			promptLog := filepath.Join(dir, "prompts.log")
			spec.Env = append(spec.Env, "FAKEACP_HOLD_FILE="+filepath.Join(dir, "hold"), "FAKEACP_PROMPT_LOG="+promptLog)
			if tc.silent {
				spec.Env = append(spec.Env, "FAKEACP_HOLD_SILENT=1")
			}
			if tc.reject {
				spec.Env = append(spec.Env, "FAKEACP_PROMPT_REJECT_DATA={}", "FAKEACP_PROMPT_REJECT_AFTER_OUTPUT=1")
			}
			ctx := context.Background()
			h, err := c.Start(ctx, spec)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = c.Stop(ctx, h.AgentID) })
			ch, unsub, err := c.Subscribe(h.AgentID)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(unsub)
			var mu sync.Mutex
			states := []string{}
			settled := make(chan struct{}, 4)
			c.SetMessageOutcomeHandler(func(agentID, id, delivery string) error {
				// Persist before signalling so the durable assertion never races the write.
				err := c.store.SetAttachmentDelivery(agentID, id, delivery)
				if id == "asked" {
					mu.Lock()
					states = append(states, delivery)
					mu.Unlock()
					settled <- struct{}{}
				}
				return err
			})
			if err := c.store.CreateAttachmentReceipt(state.AttachmentReceipt{AgentID: h.AgentID, RequestID: "asked", PayloadHash: "hash", MessageJSON: `{}`, Action: "prompt"}); err != nil {
				t.Fatal(err)
			}
			if held, err := c.SendMessageOrHold(ctx, h.AgentID, Message{RequestID: "asked", Text: "ask me"}); err != nil || held {
				t.Fatalf("send: held=%v err=%v", held, err)
			}
			waitForPrompts(t, promptLog, 1)
			if !tc.reject {
				if tc.silent {
					// The read loop is ordered; give any stray frame time to arrive before the exit.
					time.Sleep(50 * time.Millisecond)
				} else {
					waitForChunk(t, ch, "working")
				}
				as, err := c.lookup(h.AgentID)
				if err != nil {
					t.Fatal(err)
				}
				if err := as.cmd.Process.Kill(); err != nil {
					t.Fatal(err)
				}
			}
			for i := 0; i < 2; i++ {
				select {
				case <-settled:
				case <-time.After(5 * time.Second):
					mu.Lock()
					t.Fatalf("receipt did not settle: %v", states)
				}
			}
			mu.Lock()
			got := append([]string(nil), states...)
			mu.Unlock()
			if len(got) != 2 || got[0] != "submitted" || got[1] != tc.want {
				t.Fatalf("receipt transitions = %v, want [submitted %s]", got, tc.want)
			}
			receipt, err := c.store.AttachmentReceipt(h.AgentID, "asked")
			if err != nil || receipt.Delivery != tc.want {
				t.Fatalf("durable delivery = %+v %v, want %s", receipt, err, tc.want)
			}
			_ = os.Remove(promptLog)
		})
	}
}
