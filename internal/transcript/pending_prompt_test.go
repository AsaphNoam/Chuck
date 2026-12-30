package transcript

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/runtime"
)

// TS-01.R54: a pending_write prompt follows its receipt; markers are never
// content. Without a resolver the synced marker and the absence of an unsent
// settlement decide; a known receipt always wins.
func TestPendingWritePromptFollowsReceipt(t *testing.T) {
	home := t.TempDir()
	w, err := Open(home, "a_test", &runtime.SessionMetaData{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	pending := func(seq int64, id string) runtime.Event {
		ev := event(t, seq, runtime.EvUserPrompt, runtime.UserPromptData{Text: "text " + id, RequestID: id, Delivery: runtime.PromptPendingWrite})
		ev.AgentID = "a_test"
		return ev
	}
	for _, ev := range []runtime.Event{
		event(t, 1, runtime.EvUserPrompt, runtime.UserPromptData{Text: "legacy"}),
		pending(2, "written"),
		event(t, 3, runtime.EvPromptWritten, runtime.PromptReceiptData{RequestID: "written"}),
		pending(4, "unmarked"),
		pending(5, "released"),
		event(t, 6, runtime.EvPromptWritten, runtime.PromptReceiptData{RequestID: "released"}),
		event(t, 7, runtime.EvPromptUnsent, runtime.PromptReceiptData{RequestID: "released"}),
	} {
		if err := w.Append(ev); err != nil {
			t.Fatal(err)
		}
	}
	visibleTexts := func() []string {
		t.Helper()
		events, err := ReadFile(home, "a_test", ReadOptions{})
		if err != nil || len(events) != 7 {
			t.Fatalf("read keeps sequence continuity: %d events, %v", len(events), err)
		}
		var texts []string
		for _, ev := range events {
			if ev.Type == runtime.EvPromptWritten || ev.Type == runtime.EvPromptUnsent {
				t.Fatalf("marker exposed at seq %d", ev.Seq)
			}
			if ev.Type == runtime.EvUserPrompt {
				var d runtime.UserPromptData
				if err := json.Unmarshal(ev.Data, &d); err != nil {
					t.Fatal(err)
				}
				if d.Delivery != "" {
					t.Fatalf("visible prompt kept delivery %q", d.Delivery)
				}
				texts = append(texts, d.Text)
			}
		}
		return texts
	}
	if got := visibleTexts(); len(got) != 2 || got[0] != "legacy" || got[1] != "text written" {
		t.Fatalf("transcript-only visibility = %q", got)
	}

	// The receipt is the authority: a claimed receipt hides even a marked
	// prompt, and a written receipt shows one whose marker is missing.
	SetPromptVisibility(func(_ context.Context, _, requestID string) (bool, bool) {
		switch requestID {
		case "written":
			return false, true
		case "unmarked":
			return true, true
		}
		return false, false
	})
	t.Cleanup(func() { SetPromptVisibility(nil) })
	if got := visibleTexts(); len(got) != 2 || got[0] != "legacy" || got[1] != "text unmarked" {
		t.Fatalf("receipt visibility = %q", got)
	}
}
