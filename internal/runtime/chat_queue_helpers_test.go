package runtime

import (
	"crypto/rand"
	"fmt"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

func queueTestStore(t *testing.T, agentID string) *state.Store {
	t.Helper()
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.WriteAgent(state.Agent{AgentID: agentID, Name: "Queue", Project: "p", Role: "r", Backend: "b", Model: "m", Interface: "chat", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	return st
}

func queueTestEntry(t *testing.T, st *state.Store, agentID, generation, text string) state.AttachmentReceipt {
	t.Helper()
	id := "q_" + rand.Text()
	if err := st.CreateAttachmentReceipt(state.AttachmentReceipt{AgentID: agentID, RequestID: id, PayloadHash: "h", MessageJSON: fmt.Sprintf(`{"text":%q}`, text), Action: "prompt"}); err != nil {
		t.Fatal(err)
	}
	r, err := st.QueueChatInput(agentID, id, state.ChatEnqueue{Generation: generation})
	if err != nil {
		t.Fatal(err)
	}
	return r
}
