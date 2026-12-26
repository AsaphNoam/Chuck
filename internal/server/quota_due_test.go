package server

import (
	"fmt"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// TS-10.R40: a full batch blocked by manual actions must leave the later
// owner reachable on the next tick. No provider or listener is needed.
func TestQuotaDuePassAdvancesPastContendedBatch(t *testing.T) {
	s := testServer(t, true)
	due := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	seed := func(id string) state.QuotaIntent {
		q := seedQuotaHTTP(t, s, id)
		if _, err := s.stateStore.DB().Exec(`UPDATE quota_intents SET due_at=? WHERE agent_id=?`, due, id); err != nil {
			t.Fatal(err)
		}
		return q
	}
	// Seed the last member first. Its tied due time sorts by agent ID.
	last := seed("last")
	if _, err := s.stateStore.DB().Exec(`UPDATE quota_intents SET owner_json='{"kind":"room","room_id":"missing","attempt_id":"source","turn":"discussion"}' WHERE agent_id=?`, last.AgentID); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for i := 0; i < 8; i++ {
		q := seed(fmt.Sprintf("blocked-%d", i))
		keys = append(keys, "agent:"+q.AgentID)
	}
	release, ok := s.claimQuotaActions(keys)
	if !ok {
		t.Fatal("could not reserve manual actions")
	}
	defer release()

	read := func(id string) state.QuotaIntent {
		t.Helper()
		q, err := s.stateStore.GetQuota(id)
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	s.dispatchQuotaContinuations(t.Context())
	if q := read(last.AgentID); q.State != state.QuotaScheduled {
		t.Fatalf("first pass exceeded the eight-row limit: %+v", q)
	}
	s.dispatchQuotaContinuations(t.Context())
	if q := read(last.AgentID); q.State != state.QuotaNeedsAttention || q.ReasonCode != "owner_unavailable" || q.AttemptToken != "" || q.ProviderStarted {
		t.Fatalf("missing owner did not take its hold without claiming or starting: %+v", q)
	}
	for i := 0; i < 8; i++ {
		if q := read(fmt.Sprintf("blocked-%d", i)); q.State != state.QuotaScheduled || q.Revision != 1 || q.AttemptToken != "" {
			t.Fatalf("contended row changed: %+v", q)
		}
	}
}
