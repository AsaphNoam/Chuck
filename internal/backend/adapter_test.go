package backend

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSteerArtifactVerified(t *testing.T) {
	codex, _ := For("codex-acp")
	claude, _ := For("claude-acp")
	if SteerArtifactVerified(codex, "") {
		t.Fatal("PATH codex-acp must not be proven")
	}
	root := t.TempDir()
	entry := filepath.Join(root, ManagedEntrypoint("codex-acp"))
	if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, []byte("unpatched"), 0o644); err != nil {
		t.Fatal(err)
	}
	if SteerArtifactVerified(codex, root) {
		t.Fatal("unpatched managed entrypoint must not be proven")
	}
	if !SteerArtifactVerified(claude, "") {
		t.Fatal("claude has no codex patch dependency")
	}
}

func TestPatchedHashMatchesReleaseScript(t *testing.T) {
	b, err := os.ReadFile("../../scripts/release/assemble.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `CODEX_ACP_PATCHED_SHA256="`+CodexACPPatchedSHA256+`"`) {
		t.Fatal("CodexACPPatchedSHA256 differs from scripts/release/assemble.sh")
	}
}

func TestForKnownAndUnknown(t *testing.T) {
	for _, typ := range []string{"claude-acp", "codex-acp"} {
		ad, ok := For(typ)
		if !ok {
			t.Fatalf("For(%q) not found", typ)
		}
		if ad.Type() != typ {
			t.Fatalf("For(%q).Type() = %q", typ, ad.Type())
		}
		if ad.Binary() == "" {
			t.Fatalf("For(%q).Binary() empty", typ)
		}
		// Every lifecycle event maps for both backends today; none unsupported.
		if len(ad.UnsupportedHookEvents()) != 0 {
			t.Fatalf("For(%q).UnsupportedHookEvents() = %v, want none", typ, ad.UnsupportedHookEvents())
		}
		for _, ev := range chuckHookEvents {
			if _, ok := ad.HookMap()[ev]; !ok {
				t.Fatalf("For(%q).HookMap() missing %q", typ, ev)
			}
		}
	}

	if _, ok := For("openai-direct"); ok {
		t.Fatalf("For(unknown) returned ok")
	}
}

// FS-09.A9: Claude chat resolves to the official adapter executable rather
// than the retired Zed-era claude-code-acp entry point.
func TestClaudeAdapterUsesOfficialBinary(t *testing.T) {
	ad, ok := For("claude-acp")
	if !ok {
		t.Fatal("For(claude-acp) not found")
	}
	if got := ad.Binary(); got != "claude-agent-acp" {
		t.Fatalf("claude Binary() = %q, want claude-agent-acp", got)
	}
}

// TestNewBackendAdapters covers the Phase 7 opencode/openhands adapters: they
// resolve, launch via `<bin> acp`, run hookless (chat status from the ACP
// stream), and strip the env keys they own so a shell-level value never leaks.
func TestNewBackendAdapters(t *testing.T) {
	cases := []struct {
		typ, bin string
		strip    []string
	}{
		{"opencode-acp", "opencode", []string{"CLAUDECODE", "OPENCODE_CONFIG", "OPENCODE_CONFIG_CONTENT"}},
		{"openhands-acp", "openhands", []string{"CLAUDECODE", "LLM_MODEL"}},
	}
	for _, tc := range cases {
		ad, ok := For(tc.typ)
		if !ok {
			t.Fatalf("For(%q) not found", tc.typ)
		}
		if ad.Type() != tc.typ {
			t.Fatalf("For(%q).Type() = %q", tc.typ, ad.Type())
		}
		if ad.Binary() != tc.bin {
			t.Fatalf("%s Binary() = %q, want %q", tc.typ, ad.Binary(), tc.bin)
		}
		if args := ad.LaunchArgs(); len(args) != 1 || args[0] != "acp" {
			t.Fatalf("%s LaunchArgs() = %v, want [acp]", tc.typ, args)
		}
		if got := ad.StripEnvKeys(); !reflect.DeepEqual(got, tc.strip) {
			t.Fatalf("%s StripEnvKeys() = %v, want %v", tc.typ, got, tc.strip)
		}
		// Hookless: no map, every lifecycle event unsupported, no settings flag.
		if ad.HookMap() != nil {
			t.Fatalf("%s HookMap() = %v, want nil", tc.typ, ad.HookMap())
		}
		if got := ad.UnsupportedHookEvents(); !reflect.DeepEqual(got, sortedHookEvents()) {
			t.Fatalf("%s UnsupportedHookEvents() = %v, want all five", tc.typ, got)
		}
		if got := ad.HookLaunchArgs("/h/a.json"); got != nil {
			t.Fatalf("%s HookLaunchArgs() = %v, want nil", tc.typ, got)
		}
		// Resume: native session/load attempt same-backend, primer floor cross-backend.
		if got := ad.ResolveResumeID("sess-1", true); got != "sess-1" {
			t.Fatalf("%s same-backend resolve = %q, want sess-1", tc.typ, got)
		}
		if got := ad.ResolveResumeID("sess-1", false); got != "" {
			t.Fatalf("%s cross-backend resolve = %q, want empty", tc.typ, got)
		}
		if ad.CanSwitchModelOnResume() {
			t.Fatalf("%s claims unverified model replacement on resume", tc.typ)
		}
	}
}

// TestOpenHandsExtraEnvCarriesModel proves Chuck sends the requested model via
// LLM_MODEL and strips an ambient value. It does not prove provider consumption
// or replacement of the model persisted in a loaded session.
func TestOpenHandsExtraEnvCarriesModel(t *testing.T) {
	ad, _ := For("openhands-acp")
	ep, ok := ad.(ExtraEnvProvider)
	if !ok {
		t.Fatal("openhands adapter must implement ExtraEnvProvider")
	}
	if got := ep.ExtraEnv("anthropic/claude-sonnet-4-5", false); len(got) != 1 || got[0] != "LLM_MODEL=anthropic/claude-sonnet-4-5" {
		t.Fatalf("openhands ExtraEnv = %v, want [LLM_MODEL=anthropic/claude-sonnet-4-5]", got)
	}
	if got := ep.ExtraEnv("", false); got != nil {
		t.Fatalf("openhands ExtraEnv(empty model) = %v, want nil", got)
	}
	// LLM_MODEL must be stripped so the ExtraEnv value is authoritative.
	var strips bool
	for _, k := range ad.StripEnvKeys() {
		if k == "LLM_MODEL" {
			strips = true
		}
	}
	if !strips {
		t.Fatal("openhands StripEnvKeys() must include LLM_MODEL")
	}
}

// sortedHookEvents returns the canonical lifecycle events in sorted order, the
// shape UnsupportedHookEvents() returns for a hookless backend.
func sortedHookEvents() []string {
	return unsupported(nil)
}

func TestHookLaunchArgs(t *testing.T) {
	claude, _ := For("claude-acp")
	if got := claude.HookLaunchArgs("/h/agents/a.json"); len(got) != 2 || got[0] != "--settings" || got[1] != "/h/agents/a.json" {
		t.Fatalf("claude HookLaunchArgs = %v, want [--settings /h/agents/a.json]", got)
	}
	if got := claude.HookLaunchArgs(""); got != nil {
		t.Fatalf("claude HookLaunchArgs(\"\") = %v, want nil", got)
	}
	codex, _ := For("codex-acp")
	if got := codex.HookLaunchArgs("/h/agents/a.json"); got != nil {
		t.Fatalf("codex HookLaunchArgs = %v, want nil (gated)", got)
	}
}

func TestStripEnvKeys(t *testing.T) {
	claude, _ := For("claude-acp")
	if got := claude.StripEnvKeys(); len(got) != 1 || got[0] != "CLAUDECODE" {
		t.Fatalf("claude StripEnvKeys = %v, want [CLAUDECODE]", got)
	}
	codex, _ := For("codex-acp")
	if got := codex.StripEnvKeys(); len(got) != 0 {
		t.Fatalf("codex StripEnvKeys = %v, want none", got)
	}
}

func TestResolveResumeID(t *testing.T) {
	for _, typ := range []string{"claude-acp", "codex-acp"} {
		ad, _ := For(typ)
		// Same backend → keep the native session id.
		if got := ad.ResolveResumeID("sess-1", true); got != "sess-1" {
			t.Fatalf("%s same-backend resolve = %q, want sess-1", typ, got)
		}
		// Cross-backend → no compatible native session (primer path, 6.5).
		if got := ad.ResolveResumeID("sess-1", false); got != "" {
			t.Fatalf("%s cross-backend resolve = %q, want empty", typ, got)
		}
		if !ad.CanSwitchModelOnResume() {
			t.Fatalf("%s CanSwitchModelOnResume = false, want true", typ)
		}
	}
}

// Capability expectations deliberately stand apart from the implementations:
// Claude/Codex and Antigravity (readback after load, appended prompt verified
// against agy 1.5.20) have verified Chuck model-on-resume and primer delivery.
// Unverified providers retain native resume without claiming a new model or
// fresh-session history delivery.
func TestContinuityCapabilityMatrix(t *testing.T) {
	want := map[string]bool{
		"claude-acp": true, "codex-acp": true,
		"opencode-acp": false, "openhands-acp": false, "antigravity-acp": true,
	}
	for _, typ := range Types() {
		verified, ok := want[typ]
		if !ok {
			t.Fatalf("%s lacks an explicit continuity capability expectation", typ)
		}
		ad, _ := For(typ)
		if got := ad.CanSwitchModelOnResume(); got != verified {
			t.Errorf("%s model-on-resume = %v, want %v", typ, got, verified)
		}
		if got := ad.SupportsHistoryPrimer(); got != verified {
			t.Errorf("%s history primer = %v, want %v", typ, got, verified)
		}
		if got := ad.ResolveResumeID("native-session", true); got != "native-session" {
			t.Errorf("%s identity-preserving resume = %q, want native-session", typ, got)
		}
	}
}

// FS-09.A30 / TS-01.R36: the launch-support matrix, stated independently of
// the adapter declarations it checks. Every registered type must appear here so
// a new adapter cannot ship without an explicit row (INV §17).
func TestLaunchSupportMatrix(t *testing.T) {
	none := LaunchSupport{}
	want := map[string]map[string]LaunchSupport{
		"claude-acp": {
			"chat":     {Available: true, Effort: true, Fast: true},
			"terminal": {Available: true, Effort: true},
		},
		"codex-acp": {
			"chat":     {Available: true, Effort: true, Fast: true},
			"terminal": none,
		},
		"opencode-acp":  {"chat": {Available: true}, "terminal": none},
		"openhands-acp": {"chat": {Available: true}, "terminal": none},
		// Chat only: thought level and fast mode lack a verified contract.
		"antigravity-acp": {"chat": {Available: true}, "terminal": none},
	}
	for _, typ := range Types() {
		rows, ok := want[typ]
		if !ok {
			t.Fatalf("registered type %q has no expected launch-support row", typ)
		}
		for _, iface := range []string{"chat", "terminal"} {
			if got := Support(typ, iface); got != rows[iface] {
				t.Errorf("Support(%q, %q) = %+v, want %+v", typ, iface, got, rows[iface])
			}
		}
		if got, want := SupportsTerminal(typ), rows["terminal"].Available; got != want {
			t.Errorf("SupportsTerminal(%q) = %v, want %v", typ, got, want)
		}
		if got, want := SupportsEffort(typ), rows["chat"].Effort || rows["terminal"].Effort; got != want {
			t.Errorf("SupportsEffort(%q) = %v, want %v", typ, got, want)
		}
	}
	if len(want) != len(Types()) {
		t.Fatalf("matrix has %d rows, registry has %d types", len(want), len(Types()))
	}
	for _, c := range [][2]string{{"openai-direct", "chat"}, {"claude-acp", "phone"}, {"claude-acp", ""}} {
		if got := Support(c[0], c[1]); got != none {
			t.Errorf("Support(%q, %q) = %+v, want all false", c[0], c[1], got)
		}
	}
}

// TS-06.R30: with a managed root, the private Node runs the pinned adapter
// entrypoint by absolute path; source builds and other adapters keep PATH.
func TestLaunchCommandUsesManagedNodeAndEntrypoint(t *testing.T) {
	claude, _ := For("claude-acp")
	bin, args := LaunchCommand(claude, "/app/v1/runtime")
	if bin != "/app/v1/runtime/node/bin/node" || len(args) != 1 || args[0] != "/app/v1/runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist/index.js" {
		t.Fatalf("managed claude = %s %v", bin, args)
	}
	if bin, _ := LaunchCommand(claude, ""); bin != "claude-agent-acp" {
		t.Fatalf("source build claude = %s", bin)
	}
	opencode, _ := For("opencode-acp")
	if bin, args := LaunchCommand(opencode, "/app/v1/runtime"); bin != "opencode" || len(args) != 1 || args[0] != "acp" {
		t.Fatalf("opencode = %s %v", bin, args)
	}
}

// TS-04.R115–R116: Antigravity runs `agy acp --process-per-session`, receives
// each additional directory as its own --add-dir, and applies only the model.
func TestAntigravityAdapterLaunchShape(t *testing.T) {
	ad, ok := For("antigravity-acp")
	if !ok {
		t.Fatal("antigravity-acp is not registered")
	}
	if ad.Binary() != "agy" || !reflect.DeepEqual(ad.LaunchArgs(), []string{"acp", "--process-per-session"}) {
		t.Fatalf("launch = %s %v", ad.Binary(), ad.LaunchArgs())
	}
	dp, ok := ad.(DirArgsProvider)
	if !ok {
		t.Fatal("Antigravity does not receive additional directories as arguments")
	}
	if got := dp.DirArgs([]string{"/a", "/b c"}); !reflect.DeepEqual(got, []string{"--add-dir", "/a", "--add-dir", "/b c"}) {
		t.Fatalf("DirArgs = %v", got)
	}
	if model, effort, fast := ad.SessionConfigIDs(); model != "model" || effort != "" || fast != "" {
		t.Fatalf("SessionConfigIDs = %q %q %q", model, effort, fast)
	}
	if ManagedEntrypoint("antigravity-acp") != "" {
		t.Error("Antigravity is installed, never bundled")
	}
}
