package state

import (
	"encoding/hex"
	"strings"
	"testing"
)

func TestSideChatReservationSurvivesReopenAndFencesAgentID(t *testing.T) {
	st, home := newTestStore(t)
	parent := testAgent("a_000001", timeNow())
	if err := st.WriteAgent(parent); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`INSERT INTO side_chat_creations
 (parent_agent_id, command_id, child_agent_id, payload_hash, created_at)
 VALUES (?, ?, ?, ?, ?)`, parent.AgentID, "first", "a_000003", strings.Repeat("ab", 32), formatTime(timeNow())); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	originalRandRead := randRead
	defer func() { randRead = originalRandRead }()
	calls := 0
	randRead = func(b []byte) (int, error) {
		calls++
		if calls == 1 {
			return hex.Decode(b, []byte("000003"))
		}
		return hex.Decode(b, []byte("000002"))
	}
	if got, err := reopened.NewAgentID(); err != nil || got != "a_000002" || calls != 2 {
		t.Fatalf("NewAgentID = %q, %v after %d calls, want a_000002 after two calls", got, err, calls)
	}
}
