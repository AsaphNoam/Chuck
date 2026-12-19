package transcript

import (
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// CHAT-QUEUE-2 (TS-01.R54, FS-03.R134): with the production receipt
// authority installed, a claimed prompt whose marker reached disk stays
// hidden when its receipt cannot be read. The marker alone never proves
// visibility.
func TestReadableMarkerWithUnreadableReceiptStaysHidden(t *testing.T) {
	home := t.TempDir()
	st, err := state.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.WriteAgent(state.Agent{AgentID: "a_test", Name: "Queue", Project: "p", Role: "r", Backend: "b", Model: "m", Interface: "chat", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateAttachmentReceipt(state.AttachmentReceipt{AgentID: "a_test", RequestID: "claimed", PayloadHash: "h", MessageJSON: `{"text":"Before provider write"}`, Action: "prompt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`UPDATE attachment_receipts SET delivery='claimed',claim_turn_id='t1' WHERE agent_id='a_test' AND request_id='claimed'`); err != nil {
		t.Fatal(err)
	}
	w, err := Open(home, "a_test", &runtime.SessionMetaData{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	prompt := event(t, 1, runtime.EvUserPrompt, runtime.UserPromptData{Text: "Before provider write", RequestID: "claimed", Delivery: runtime.PromptPendingWrite})
	prompt.AgentID = "a_test"
	if err := w.Append(prompt); err != nil {
		t.Fatal(err)
	}
	if err := w.Append(event(t, 2, runtime.EvPromptWritten, runtime.PromptReceiptData{RequestID: "claimed"})); err != nil {
		t.Fatal(err)
	}
	SetPromptVisibility(st.ChatPromptVisibility)
	t.Cleanup(func() { SetPromptVisibility(nil) })
	// The receipt store becomes unavailable after the marker was synced.
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.ChatPromptVisible("a_test", "claimed"); err == nil {
		t.Fatal("closed store still reads receipts; the fault was not injected")
	}
	events, err := ReadFile(home, "a_test", ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range events {
		if ev.Type == runtime.EvUserPrompt {
			t.Fatal("readable marker exposed a prompt while its receipt was unreadable")
		}
	}
}
