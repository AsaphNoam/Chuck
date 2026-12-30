package state

import (
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func TestSideChatReservationSurvivesReopenAndFencesAgentID(t *testing.T) {
	st, home := newTestStore(t)
	parent := testAgent("a_000001", timeNow())
	if err := st.WriteAgent(parent); err != nil {
		t.Fatal(err)
	}
	originalRandRead := randRead
	defer func() { randRead = originalRandRead }()
	randRead = func(b []byte) (int, error) {
		return hex.Decode(b, []byte("000003"))
	}
	hash := strings.Repeat("12", 32)
	child, err := st.ReserveSideChatChild(parent.AgentID, "first", hash)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReadAgent(child); !errors.Is(err, ErrNotFound) {
		t.Fatalf("reserved child appears in agent discovery: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got, err := reopened.ReserveSideChatChild(parent.AgentID, "first", strings.Repeat("ab", 32)); !errors.Is(err, ErrSideChatCommandConflict) || got != "" {
		t.Fatalf("changed payload replay = %q, %v", got, err)
	}
	if got, err := reopened.ReserveSideChatChild(parent.AgentID, "first", hash); err != nil || got != child {
		t.Fatalf("exact replay = %q, %v, want %q", got, err, child)
	}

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
