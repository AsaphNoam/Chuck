package credcheck

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/backend/providerauth"
	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/config"
)

func TestMergeEnv(t *testing.T) {
	// Model env overrides backend env on conflict; backend keys survive.
	merged := MergeEnv(
		map[string]string{"A": "backend", "B": "backend"},
		map[string]string{"B": "model", "C": "model"},
	)
	if merged["A"] != "backend" {
		t.Errorf("A = %q, want backend", merged["A"])
	}
	if merged["B"] != "model" {
		t.Errorf("B = %q, want model (model wins)", merged["B"])
	}
	if merged["C"] != "model" {
		t.Errorf("C = %q, want model", merged["C"])
	}
}

func TestMergeEnvEmpty(t *testing.T) {
	if got := MergeEnv(nil, nil); len(got) != 0 {
		t.Errorf("nil+nil merge = %v, want empty", got)
	}
	if got := MergeEnv(map[string]string{"X": "1"}, nil); got["X"] != "1" {
		t.Errorf("X = %q, want 1", got["X"])
	}
}

// mockProber implements Prober for testing.
type mockProber struct {
	result CredResult
}

func (m mockProber) Check(_ context.Context, _ config.Backend, _ config.Model, _ map[string]string) CredResult {
	return m.result
}

func TestCheckDispatchUnknownType(t *testing.T) {
	bk := config.Backend{Type: "unknown-acp"}
	result := Check(context.Background(), bk, config.Model{}, nil)
	if result.Status != "skipped" {
		t.Errorf("unknown type status = %q, want skipped", result.Status)
	}
}

func TestCheckWithMockProber(t *testing.T) {
	// Temporarily register a mock for a fake backend type.
	orig := probers
	defer func() { probers = orig }()

	probers = map[string]Prober{
		"test-acp": mockProber{result: CredResult{Status: "ok"}},
	}
	bk := config.Backend{Type: "test-acp"}
	result := Check(context.Background(), bk, config.Model{}, nil)
	if result.Status != "ok" {
		t.Errorf("status = %q, want ok", result.Status)
	}
}

// fakeCLI writes an executable stub at dir/<name> so lookPath resolves it.
func fakeCLI(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write fake %s: %v", name, err)
	}
	return p
}

func TestOpenCodeProber(t *testing.T) {
	home := t.TempDir()
	cli := fakeCLI(t, t.TempDir(), "opencode")

	// No CLI on PATH → skipped (cli_not_installed).
	if r := (opencodeProber{}).Check(context.Background(), config.Backend{}, config.Model{}, map[string]string{"OPENCODE_PATH": filepath.Join(home, "nope"), "HOME": home}); r.Status != "skipped" || r.Detail != "cli_not_installed" {
		t.Fatalf("missing cli = %+v, want skipped/cli_not_installed", r)
	}

	base := map[string]string{"OPENCODE_PATH": cli, "HOME": home}
	// CLI present but no auth.json and no provider key → skipped (not_logged_in).
	if r := (opencodeProber{}).Check(context.Background(), config.Backend{}, config.Model{}, base); r.Status != "skipped" || r.Detail != "not_logged_in" {
		t.Fatalf("no auth = %+v, want skipped/not_logged_in", r)
	}
	// Provider API key in env → ok.
	withKey := map[string]string{"OPENCODE_PATH": cli, "HOME": home, "ANTHROPIC_API_KEY": "sk-x"}
	if r := (opencodeProber{}).Check(context.Background(), config.Backend{}, config.Model{}, withKey); r.Status != "ok" {
		t.Fatalf("provider key = %+v, want ok", r)
	}
	// CLI-side auth.json present → ok (even without an env key).
	authDir := filepath.Join(home, ".local", "share", "opencode")
	if err := os.MkdirAll(authDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(authDir, "auth.json"), []byte("{}"), 0o644); err != nil {
		t.Fatalf("write auth.json: %v", err)
	}
	if r := (opencodeProber{}).Check(context.Background(), config.Backend{}, config.Model{}, base); r.Status != "ok" {
		t.Fatalf("auth.json = %+v, want ok", r)
	}
}

func TestClaudeProberRetriesWithoutNoColor(t *testing.T) {
	dir := t.TempDir()
	cliPath := filepath.Join(dir, "claude")
	script := `#!/bin/sh
if [ "$1" = "auth" ] && [ "$2" = "status" ] && [ "$3" = "--no-color" ]; then
  echo "error: unknown option '--no-color'" >&2
  exit 1
fi
if [ "$1" = "auth" ] && [ "$2" = "status" ]; then
  echo "logged in"
  exit 0
fi
echo "unexpected args: $@" >&2
exit 2
`
	if err := os.WriteFile(cliPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake claude: %v", err)
	}
	isolateProviderPath(t, dir)

	result := claudeProber{}.Check(
		context.Background(),
		config.Backend{},
		config.Model{},
		map[string]string{},
	)
	if result.Status != "ok" {
		t.Fatalf("status = %q, want ok (detail=%q)", result.Status, result.Detail)
	}
}

// Optional-flag rejection wording varies across compatible bundled Claude
// versions (FS-04.A14, FS-09.A5, TS-04.R15, INV §12).
func TestClaudeProberRetriesWithoutNoColorOnUnknownFlag(t *testing.T) {
	dir := t.TempDir()
	cliPath := filepath.Join(dir, "claude")
	script := `#!/bin/sh
if [ "$1" = "auth" ] && [ "$2" = "status" ] && [ "$3" = "--no-color" ]; then
  echo "unknown flag: --no-color" >&2
  exit 1
fi
if [ "$1" = "auth" ] && [ "$2" = "status" ]; then
  echo "logged in"
  exit 0
fi
echo "unexpected args: $@" >&2
exit 2
`
	if err := os.WriteFile(cliPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake claude: %v", err)
	}
	isolateProviderPath(t, dir)

	result := claudeProber{}.Check(
		context.Background(),
		config.Backend{},
		config.Model{},
		map[string]string{},
	)
	if result.Status != "ok" {
		t.Fatalf("status = %q, want ok (detail=%q)", result.Status, result.Detail)
	}
}

func TestRejectsNoColorFlagRequiresFlagAndUnsupportedVocabulary(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want bool
	}{
		{name: "unknown option", out: "error: unknown option '--no-color'", want: true},
		{name: "unknown flag", out: "unknown flag: --no-color", want: true},
		{name: "unrecognized option", out: "unrecognized option '--no-color'", want: true},
		{name: "go flag wording", out: "flag provided but not defined: -no-color", want: true},
		{name: "unexpected argument", out: "error: unexpected argument '--no-color' found", want: true},
		{name: "different unknown flag", out: "unknown flag: --verbose", want: false},
		{name: "unrelated status failure", out: "authentication failed while parsing --no-color output", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := rejectsNoColorFlag([]byte(tt.out)); got != tt.want {
				t.Fatalf("rejectsNoColorFlag(%q) = %v, want %v", tt.out, got, tt.want)
			}
		})
	}
}

// Status-check failures return only bounded vocabulary; raw CLI output and
// account identity never cross the API boundary (TS-04.R15, INV §8/§12).
func TestClaudeProberReturnsOnlyBoundedErrorOutput(t *testing.T) {
	dir := t.TempDir()
	cliPath := filepath.Join(dir, "claude")
	script := `#!/bin/sh
if [ "$1" = "auth" ] && [ "$2" = "status" ]; then
  echo "status call failed for user user@example.com with long raw diagnostic output that should never be exposed" >&2
  exit 1
fi
echo "unexpected args: $@" >&2
exit 2
`
	if err := os.WriteFile(cliPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake claude: %v", err)
	}
	isolateProviderPath(t, dir)

	result := claudeProber{}.Check(
		context.Background(),
		config.Backend{},
		config.Model{},
		map[string]string{},
	)
	if result.Status != "skipped" {
		t.Fatalf("status = %q, want skipped", result.Status)
	}
	if result.Detail != "status_check_failed" {
		t.Errorf("detail = %q, want status_check_failed: account identity and raw output must not cross the API boundary", result.Detail)
	}
}

// fakeCodexCLI installs a fake `codex` on PATH whose `login status` prints out
// and exits with code. It records every invocation so a test can prove no
// interactive login was ever started (FS-09.A13).
func fakeCodexCLI(t *testing.T, out string, code int) (calls string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")
	script := fmt.Sprintf(`#!/bin/sh
[ "$1" = "fixture-warmup" ] && exit 0
echo "$@" >> %q
cat >/dev/null 2>&1 &
if [ "$1" = "login" ] && [ "$2" = "status" ]; then
  echo %q
  exit %d
fi
echo "unexpected args: $@" >&2
exit 2
`, log, out, code)
	path := filepath.Join(dir, "codex")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake codex: %v", err)
	}
	// macOS assesses a new executable on its first run and serializes those
	// assessments machine-wide. Under load that alone outlasts the prober's
	// two-second deadline, so pay it here, before the probe under test. The
	// warm-up exits before the call log, which still records only probe calls.
	if out, err := exec.Command(path, "fixture-warmup").CombinedOutput(); err != nil {
		t.Fatalf("warm fake codex: %v: %s", err, out)
	}
	isolateProviderPath(t, dir)
	return log
}

// isolateProviderPath makes dir the only place the shared resolver can find a
// provider: no ambient executable override, no developer install fallbacks.
func isolateProviderPath(t *testing.T, dir string) {
	t.Helper()
	t.Setenv(providerexec.RuntimeRootEnv, "")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CODE_EXECUTABLE", "")
	t.Setenv("CODEX_PATH", "")
	prev := providerexec.SystemDirs
	providerexec.SystemDirs = nil
	t.Cleanup(func() { providerexec.SystemDirs = prev })
}

func readCalls(t *testing.T, log string) string {
	t.Helper()
	b, err := os.ReadFile(log)
	if err != nil {
		return ""
	}
	return string(b)
}

// A ChatGPT-signed-in Codex has no OPENAI_API_KEY at all; native sign-in alone
// must be sufficient readiness, and the provider's status text (which names the
// account) must not reach the result (FS-09.R34/A13, TS-04.R15).
func TestCodexProberAcceptsNativeLoginWithoutAPIKey(t *testing.T) {
	log := fakeCodexCLI(t, "Logged in using ChatGPT", 0)

	result := codexProber{}.Check(context.Background(), config.Backend{}, config.Model{}, map[string]string{})

	if result.Status != "ok" {
		t.Fatalf("status = %q, want ok (detail=%q)", result.Status, result.Detail)
	}
	if result.Detail != "" {
		t.Errorf("detail = %q, want empty: raw provider status must not cross the API boundary", result.Detail)
	}
	if calls := readCalls(t, log); !strings.Contains(calls, "login status") {
		t.Errorf("probe argv = %q, want a non-interactive 'login status'", calls)
	} else if strings.Contains(calls, "login\n") {
		t.Errorf("probe started an interactive login: %q", calls)
	}
}

// "The CLI says nobody is signed in" is actionable; it must not be reported as
// the generic no-key skip that hides the real next step.
func TestCodexProberReportsNativeNotLoggedIn(t *testing.T) {
	fakeCodexCLI(t, "Not logged in", 1)

	result := codexProber{}.Check(context.Background(), config.Backend{}, config.Model{}, map[string]string{})

	if result.Status != "failed" || result.Detail != "not_logged_in" {
		t.Fatalf("result = %+v, want failed/not_logged_in", result)
	}
}

// An uninterrogable CLI is not a verdict about the user's credentials (INV §12).
func TestCodexProberSkipsWhenCLIAbsentAndNoKey(t *testing.T) {
	isolateProviderPath(t, t.TempDir())

	result := codexProber{}.Check(context.Background(), config.Backend{}, config.Model{}, map[string]string{})

	if result.Status != "skipped" || result.Detail != "no_api_key" {
		t.Fatalf("result = %+v, want skipped/no_api_key", result)
	}
}

// Native sign-in and an API key are independent paths: an unsigned-in CLI with a
// working key is still ready (FS-09.R34).
func TestCodexProberFallsBackToAPIKeyWhenNotSignedIn(t *testing.T) {
	fakeCodexCLI(t, "Not logged in", 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	result := codexProber{}.Check(context.Background(), config.Backend{}, config.Model{}, map[string]string{
		"OPENAI_API_KEY":  "sk-test",
		"OPENAI_BASE_URL": srv.URL,
	})

	if result.Status != "ok" {
		t.Fatalf("status = %q, want ok (detail=%q)", result.Status, result.Detail)
	}
}

// A hung Codex CLI must not consume the entire context deadline; the API-key
// fallback must still have time to run (TS-04.R15, INV §12, FS-09.R34).
func TestCodexProberAPIKeyFallbackAfterHungCLI(t *testing.T) {
	dir := t.TempDir()
	cliPath := filepath.Join(dir, "codex")
	script := `#!/bin/sh
if [ "$1" = "login" ] && [ "$2" = "status" ]; then
  sleep 15 &
  wait
fi
exit 1
`
	if err := os.WriteFile(cliPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake codex: %v", err)
	}
	isolateProviderPath(t, dir)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), DefaultTimeout)
	defer cancel()
	result := codexProber{}.Check(ctx, config.Backend{}, config.Model{}, map[string]string{
		"OPENAI_API_KEY":  "sk-test",
		"OPENAI_BASE_URL": srv.URL,
	})

	if result.Status != "ok" {
		t.Fatalf("status = %q, want ok despite hung CLI (detail=%q)", result.Status, result.Detail)
	}
}

// A CLI that exits zero but leaves a child holding its output has not failed
// its status check; unrecognized output stays skipped (INV §12).
func TestClaudeProberLeftoverChildIsNotAFailure(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\nsleep 15 &\necho 'unrecognized wording'\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake claude: %v", err)
	}
	isolateProviderPath(t, dir)

	ctx, cancel := context.WithTimeout(context.Background(), DefaultTimeout)
	defer cancel()
	result := claudeProber{}.Check(ctx, config.Backend{}, config.Model{}, nil)
	if result.Status != "skipped" || result.Detail != "status_check_unavailable" {
		t.Fatalf("result = %+v, want skipped/status_check_unavailable", result)
	}
}

// Readiness needs a successful command that states the sign-in. Help and
// diagnostics repeat the same words, and "not logged in" contains "logged in"
// (TS-04.R15, INV §12).
func TestClassifyNativeOutput(t *testing.T) {
	for _, tc := range []struct {
		out       string
		succeeded bool
		want      nativeOutcome
	}{
		{"Not logged in", true, nativeNotLoggedIn},
		{"not authenticated", true, nativeNotLoggedIn},
		{"Not logged in", false, nativeNotLoggedIn},
		{"Error: You are not logged in. Run login.", false, nativeNotLoggedIn},
		{"Logged in using ChatGPT", true, nativeReady},
		{"warning: old config\n✓ You are logged in as someone", true, nativeReady},
		{"Logged in using ChatGPT", false, nativeUnavailable},
		{"Failed to determine whether you are logged in", false, nativeUnavailable},
		{"Failed to determine whether you are logged in", true, nativeUnavailable},
		{"Show whether you are logged in", true, nativeUnavailable},
		{"Usage: codex login status\n  logged in state is printed", true, nativeUnavailable},
		{"Prints a message when you are not logged in", true, nativeUnavailable},
		{"unknown command 'status'; try login when not logged in", false, nativeUnavailable},
		{"totally unrecognized wording", true, nativeUnavailable},
	} {
		if got := classifyNativeOutput([]byte(tc.out), tc.succeeded); got != tc.want {
			t.Errorf("classify(%q, %t) = %v, want %v", tc.out, tc.succeeded, got, tc.want)
		}
	}
}

// FS-09.R104: a Codex too old for `login status` needs an update, while its
// configured API key remains an independent path.
func TestCodexProberReportsIncompatibleCLI(t *testing.T) {
	for _, out := range []string{"unknown command 'status'", "error: unrecognized subcommand 'status'"} {
		fakeCodexCLI(t, out, 2)
		if got := (codexProber{}).Check(t.Context(), config.Backend{}, config.Model{}, map[string]string{}); got != (CredResult{Status: "skipped", Detail: "cli_incompatible"}) {
			t.Errorf("%q = %+v, want skipped/cli_incompatible", out, got)
		}
	}
	accepts := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer accepts.Close()
	env := map[string]string{"OPENAI_API_KEY": "sk-test", "OPENAI_BASE_URL": accepts.URL}
	if got := (codexProber{}).Check(t.Context(), config.Backend{}, config.Model{}, env); got.Status != "ok" {
		t.Errorf("accepted key with an old CLI = %+v, want ok", got)
	}
}

func TestCodexSignedInTextNeedsASuccessfulExit(t *testing.T) {
	fakeCodexCLI(t, "Logged in using ChatGPT", 1)
	if got := (codexProber{}).Check(t.Context(), config.Backend{}, config.Model{}, map[string]string{}); got.Status != "skipped" {
		t.Errorf("signed-in text with exit 1 = %+v, want skipped", got)
	}
}

func TestClaudeSignedInJSONNeedsASuccessfulExit(t *testing.T) {
	p, _ := providerauth.ForBackendType("claude-acp")
	for _, tc := range []struct{ json, want string }{
		{`{"loggedIn":true}`, "status_check_failed"},
		{`{"loggedIn":false,"apiKeySource":"apiKeyHelper"}`, "status_check_failed"},
		{`{"loggedIn":false}`, "not_logged_in"},
	} {
		path := filepath.Join(t.TempDir(), "claude")
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho '"+tc.json+"'\nexit 2\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if got := NativeSignIn(t.Context(), p, path, os.Environ()); got.Detail != tc.want {
			t.Errorf("%s with exit 2 = %+v, want %s", tc.json, got, tc.want)
		}
	}
}

// INV §16: the deadline alone does not bound memory, and a positive prefix of
// an oversized reply is not a status answer.
func TestNativeStatusOutputIsBounded(t *testing.T) {
	p, _ := providerauth.ForBackendType("codex-acp")
	path := filepath.Join(t.TempDir(), "codex")
	script := "#!/bin/sh\necho 'Logged in using ChatGPT'\n/usr/bin/head -c 4194304 /dev/zero\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	outcome, out, err := probeNativeLogin(t.Context(), path, p, os.Environ())
	if outcome != nativeUnavailable || err != nil || len(out) != 0 {
		t.Fatalf("oversized status = %v, %d bytes kept, %v", outcome, len(out), err)
	}
}

// J2: an installed adapter too old to accept the status argv is incompatible,
// not un-credentialed. INV §12 requires an un-interrogable tool to report
// skipped, because a wrongly failed gate sends the operator to repair
// credentials that are fine (FS-04.A14, TS-04.R15).
func TestClaudeProberReportsIncompatibleCLIAsSkipped(t *testing.T) {
	dir := t.TempDir()
	cliPath := filepath.Join(dir, "claude")
	script := `#!/bin/sh
echo "error: unknown option status" >&2
exit 2
`
	if err := os.WriteFile(cliPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake claude: %v", err)
	}
	isolateProviderPath(t, dir)

	result := claudeProber{}.Check(
		context.Background(),
		config.Backend{},
		config.Model{},
		map[string]string{},
	)
	if result.Status != "skipped" {
		t.Fatalf("status = %q, want skipped (detail=%q)", result.Status, result.Detail)
	}
	if result.Detail != "cli_incompatible" {
		t.Errorf("detail = %q, want cli_incompatible", result.Detail)
	}
}

// FS-09.A42, TS-04.R71: readiness asks the executable launch would select for
// the same backend/model, and a missing one is installation guidance, never a
// credential verdict.
func TestClaudeProberUsesTheSelectedExecutable(t *testing.T) {
	dir := t.TempDir()
	root := t.TempDir()
	t.Setenv(providerexec.RuntimeRootEnv, root)
	bundle := filepath.Join(root, "node_modules", ".bin", "claude")
	if err := os.MkdirAll(filepath.Dir(bundle), 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "called")
	t.Setenv("BUNDLE_MARKER", marker)
	if err := os.WriteFile(bundle, []byte("#!/bin/sh\n: > \"$BUNDLE_MARKER\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Error("inherited Claude bundle ran")
		}
	})
	isolateProviderPath(t, dir)
	write := func(name, out string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho \""+out+"\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("claude", "Not logged in")
	modelExe := write("claude-model", "Logged in")
	be := config.Backend{Type: "claude-acp", Env: map[string]string{}}
	if r := (claudeProber{}).Check(context.Background(), be, config.Model{}, nil); r.Status != "failed" || r.Detail != "not_logged_in" {
		t.Fatalf("discovered claude = %+v", r)
	}
	model := config.Model{Env: map[string]string{"CLAUDE_CODE_EXECUTABLE": modelExe}}
	if r := (claudeProber{}).Check(context.Background(), be, model, nil); r.Status != "ok" {
		t.Fatalf("model-selected claude = %+v", r)
	}
	if r := (claudeProber{}).Check(context.Background(), config.Backend{}, config.Model{Env: map[string]string{"CLAUDE_CODE_EXECUTABLE": "/missing/claude"}}, nil); r.Status != "skipped" || r.Detail != "cli_invalid" {
		t.Fatalf("missing claude = %+v", r)
	}
}
