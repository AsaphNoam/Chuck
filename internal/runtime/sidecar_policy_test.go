package runtime

import (
	"encoding/json"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/backend"
)

func TestRegisteredSidecarOpeningPolicies(t *testing.T) {
	const claudeOptions = `"persistSession":false,"settingSources":[],"strictMcpConfig":true,"tools":[]`
	want := map[string]struct {
		fresh, nativeMethod, nativeParams string
	}{
		"claude-acp": {
			fresh:        `{"_meta":{"claudeCode":{"options":{` + claudeOptions + `}}},"cwd":"/scratch","mcpServers":[]}`,
			nativeMethod: "session/new",
			nativeParams: `{"_meta":{"claudeCode":{"options":{"forkSession":true,"persistSession":false,"resume":"parent","settingSources":[],"strictMcpConfig":true,"tools":[]}}},"cwd":"/project","mcpServers":[]}`,
		},
		"codex-acp": {
			fresh:        `{"cwd":"/scratch","mcpServers":[]}`,
			nativeMethod: "session/fork",
			nativeParams: `{"_meta":{"chuck":{"ephemeralFork":1}},"cwd":"/scratch","mcpServers":[],"sessionId":"parent"}`,
		},
		"opencode-acp":    {},
		"antigravity-acp": {},
	}
	offer := json.RawMessage(`{"_meta":{"chuck":{"ephemeralForkVersion":1}}}`)
	for _, kind := range backend.Types() {
		t.Run(kind, func(t *testing.T) {
			expected, ok := want[kind]
			if !ok {
				t.Fatal("registered adapter needs a reviewed sidecar expectation")
			}
			native, fresh := SidecarRoutes(kind)
			if native != (expected.nativeMethod != "") || fresh != (expected.fresh != "") {
				t.Fatalf("native=%t fresh=%t for %+v", native, fresh, expected)
			}
			policy := sidecarPolicyFor(kind)
			spec := SidecarSpec{Selection: QuotaCheckSpec{BackendType: kind}, Origin: &SidecarOrigin{SessionID: "parent", Cwd: "/project"}}
			for _, route := range []struct {
				native         bool
				method, params string
			}{{false, "session/new", expected.fresh}, {true, expected.nativeMethod, expected.nativeParams}} {
				got, refusal := policy.opening(spec, route.native, "/scratch", offer)
				if route.params == "" {
					if refusal == "" || got.method != "" {
						t.Errorf("native=%t returned an opening for unsupported adapter: %+v", route.native, got)
					}
					continue
				}
				params, err := json.Marshal(got.params)
				if err != nil || refusal != "" || got.method != route.method || string(params) != route.params {
					t.Errorf("native=%t got %s %s (%s; %v), want %s %s", route.native, got.method, params, refusal, err, route.method, route.params)
				}
			}
		})
	}
}

func TestSidecarEphemeralForkProofIsIndependentOfReadOnlyMode(t *testing.T) {
	policy := sidecarPolicyFor("codex-acp")
	policy.requireReadOnly = false
	spec := SidecarSpec{Selection: QuotaCheckSpec{BackendType: "codex-acp"}, Origin: &SidecarOrigin{SessionID: "parent", Cwd: "/project"}}
	if opening, refusal := policy.opening(spec, true, "/scratch", nil); refusal == "" || opening.method != "" {
		t.Fatalf("native opening without negotiation = %+v, %q", opening, refusal)
	}
	offer := json.RawMessage(`{"_meta":{"chuck":{"ephemeralForkVersion":1}}}`)
	opening, refusal := policy.opening(spec, true, "/scratch", offer)
	if refusal != "" || opening.method != "session/fork" {
		t.Fatalf("native opening with offer = %+v, %q", opening, refusal)
	}
	if refusal := opening.refusal(json.RawMessage(`{"modes":{"currentModeId":"read-only"}}`)); refusal == "" {
		t.Fatal("read-only mode substituted for ephemeral fork proof")
	}
	if refusal := opening.refusal(json.RawMessage(`{"_meta":{"chuck":{"ephemeralFork":{"version":1,"ephemeral":true}}}}`)); refusal != "" {
		t.Fatalf("ephemeral proof refused: %q", refusal)
	}
}
