package runtime

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/backend"
)

func TestIsolatedCallersRefuseMalformedDisposalBeforeAllocation(t *testing.T) {
	for _, tc := range []struct{ kind, disposal string }{{"claude-acp", "close"}, {"codex-acp", "delete"}} {
		t.Run(tc.kind, func(t *testing.T) {
			checkHarness, sidecarHarness := newQuotaCheckHarness(t), newQuotaCheckHarness(t)
			fork := filepath.Join(sidecarHarness.dir, "fork.json")
			malformed := "FAKEACP_MALFORMED_DISPOSAL=" + tc.disposal
			check, checkSessions := checkHarness.spec(tc.kind, malformed)
			sidecar, sidecarSessions := sidecarHarness.sidecar(tc.kind, malformed,
				"FAKEACP_EPHEMERAL_FORK=1", "FAKEACP_FORK_DUMP="+fork)
			sidecar.Origin = &SidecarOrigin{SessionID: "parent", Cwd: sidecarHarness.dir}
			if out := checkHarness.c.RunQuotaCheck(t.Context(), check); out.Outcome != "unsupported" || !out.Cleaned {
				t.Errorf("check = %+v, want unsupported with no cleanup debt", out)
			}
			if out := sidecarHarness.c.RunSidecar(t.Context(), sidecar); out.Status != SidecarUnavailable || !out.Cleaned {
				t.Errorf("sidecar = %+v, want unavailable with no cleanup debt", out)
			}
			if len(*checkSessions)+len(*sidecarSessions) != 0 {
				t.Errorf("recorded sessions: check %v, sidecar %v", *checkSessions, *sidecarSessions)
			}
			for _, path := range []string{checkHarness.newDump, checkHarness.prompts, sidecarHarness.newDump, sidecarHarness.prompts, fork} {
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("unexpected request trace %s: %v", path, err)
				}
			}
		})
	}
}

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
