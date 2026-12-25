package runtime

import (
	"encoding/json"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/backend"
)

// TS-04.R97/R143. The ability to close a process-local Claude session does
// not prove that a persisted Codex check can be archived, or vice versa.
func TestIsolatedSessionRequiresTheProvidersDisposalOffer(t *testing.T) {
	closeOffer := json.RawMessage(`{"agentCapabilities":{"sessionCapabilities":{"close":{}}}}`)
	deleteOffer := json.RawMessage(`{"agentCapabilities":{"sessionCapabilities":{"delete":{}}}}`)
	want := map[string][2]bool{
		"claude-acp":      {true, false},
		"codex-acp":       {false, true},
		"opencode-acp":    {},
		"antigravity-acp": {},
	}
	for _, kind := range backend.Types() {
		t.Run(kind, func(t *testing.T) {
			expected, ok := want[kind]
			if !ok {
				t.Fatal("registered adapter needs a reviewed check and sidecar disposal expectation")
			}
			profile := isolatedSessionProfileFor(kind)
			actual := [2]bool{profile.advertisesDisposal(closeOffer), profile.advertisesDisposal(deleteOffer)}
			if actual != expected {
				t.Fatalf("close and delete offers = %v, want %v", actual, expected)
			}
		})
	}
}
