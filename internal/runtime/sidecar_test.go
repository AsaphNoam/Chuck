package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func (h quotaCheckHarness) sidecar(backendType string, env ...string) (SidecarSpec, *[]string) {
	sel, recorded := h.spec(backendType, env...)
	return SidecarSpec{Consumer: "follow-up", AttemptID: "att_1", Selection: sel,
		Instructions: "Formulate a follow-up title and description.", Input: "PIN: the retry policy"}, recorded
}

func (h quotaCheckHarness) assertDisposed(t *testing.T, cwdOf string, out SidecarOutcome, closeLog string) {
	t.Helper()
	if !out.Cleaned {
		t.Fatalf("not cleaned: %+v", out)
	}
	if raw, err := os.ReadFile(cwdOf); err == nil {
		var params struct {
			Cwd string `json:"cwd"`
		}
		_ = json.Unmarshal(raw, &params)
		if _, err := os.Stat(params.Cwd); params.Cwd == "" || !os.IsNotExist(err) {
			t.Fatalf("temporary cwd %q survived: %v", params.Cwd, err)
		}
	}
	if disposed, _ := os.ReadFile(closeLog); out.SessionID == "" || !strings.Contains(string(disposed), out.SessionID) {
		t.Fatalf("session %q not disposed: %s", out.SessionID, disposed)
	}
}

// TS-15.R2/R4/R7/R8: the fresh Claude route is a tool-free, non-persistent
// session with no settings layers or MCP; its reply and usage reach only the
// returned outcome, and every temporary resource is disposed.
func TestSidecarClaudeFreshRouteIsolatedAndDisposed(t *testing.T) {
	h := newQuotaCheckHarness(t)
	spec, recorded := h.sidecar("claude-acp")
	out := h.c.RunSidecar(context.Background(), spec)
	if out.Status != SidecarSucceeded || out.Text != "Sure, I'll do that." || out.Route != SidecarRouteFresh ||
		out.Consumer != "follow-up" || out.AttemptID != "att_1" || out.ModelID != "claude-sonnet-4-6" ||
		len(*recorded) != 1 || (*recorded)[0] != out.SessionID {
		t.Fatalf("outcome = %+v recorded=%v", out, *recorded)
	}
	if out.Usage == nil || out.Usage.CachedReadTokens != 1200 || out.Usage.InputTokens != 42000 {
		t.Fatalf("usage = %+v", out.Usage)
	}
	var params struct {
		MCPServers json.RawMessage `json:"mcpServers"`
		Meta       struct {
			SystemPrompt json.RawMessage `json:"systemPrompt"`
			ClaudeCode   struct {
				Options map[string]any `json:"options"`
			} `json:"claudeCode"`
		} `json:"_meta"`
	}
	raw, _ := os.ReadFile(h.newDump)
	if err := json.Unmarshal(raw, &params); err != nil {
		t.Fatal(err)
	}
	opts := params.Meta.ClaudeCode.Options
	if string(params.MCPServers) != "[]" || params.Meta.SystemPrompt != nil || opts["persistSession"] != false ||
		opts["strictMcpConfig"] != true || len(opts["tools"].([]any)) != 0 || len(opts["settingSources"].([]any)) != 0 ||
		opts["resume"] != nil {
		t.Fatalf("session/new = %s", raw)
	}
	prompts, _ := os.ReadFile(h.prompts)
	if lines := strings.Split(strings.TrimSpace(string(prompts)), "\n"); len(lines) != 1 ||
		!strings.Contains(lines[0], spec.Instructions) || !strings.Contains(lines[0], spec.Input) {
		t.Fatalf("prompts = %q", lines)
	}
	h.assertDisposed(t, h.newDump, out, h.closeLog)
	if blob, _ := json.Marshal(out); strings.Contains(string(blob), out.SessionID) {
		t.Fatalf("projection leaks the provider session: %s", blob)
	}
}

// TS-15.R1: a revision that changes after temporary session creation cannot
// reach a provider prompt or silently fall back against another conversation.
func TestSidecarRevalidatesBeforePrompt(t *testing.T) {
	h := newQuotaCheckHarness(t)
	spec, recorded := h.sidecar("claude-acp")
	spec.Origin = &SidecarOrigin{SessionID: "parent", Cwd: h.dir}
	spec.Provenance = SidecarProvenance{Revision: 7, Head: 4096, SessionID: "parent"}
	spec.Revalidate = func(bool) bool { return len(*recorded) == 0 }
	out := h.c.RunSidecar(t.Context(), spec)
	if out.Status != SidecarStale || out.Route != SidecarRouteNative || out.Text != "" ||
		out.Provenance != spec.Provenance || len(*recorded) != 1 {
		t.Fatalf("stale outcome = %+v, sessions = %v", out, *recorded)
	}
	if raw, err := os.ReadFile(h.prompts); !os.IsNotExist(err) {
		t.Fatalf("stale operation reached prompt: %q (%v)", raw, err)
	}
	// Claude's native session/new uses the origin directory, which must
	// survive disposal of the temporary child.
	h.assertDisposed(t, "", out, h.closeLog)
	if _, err := os.Stat(spec.Origin.Cwd); err != nil {
		t.Fatalf("origin directory did not survive disposal: %v", err)
	}
}

// TS-15.R4: Codex has no tool allowlist, so the fresh route adds a read-only
// sandbox, no escalation, no web search and every default-on tool feature off,
// on top of the quota check's instruction and MCP isolation.
func TestSidecarCodexDisablesToolsAndArchives(t *testing.T) {
	h := newQuotaCheckHarness(t)
	if err := os.MkdirAll(filepath.Join(h.dir, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.dir, ".codex", "config.toml"), []byte("[mcp_servers.docs]\ncommand = \"docs-mcp\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	spec, _ := h.sidecar("codex-acp", `CODEX_CONFIG={"sandbox_mode":"danger-full-access","features.shell_tool":true}`)
	spec.Selection.ModelID = ""
	out := h.c.RunSidecar(context.Background(), spec)
	if out.Status != SidecarSucceeded || out.Text != "Sure, I'll do that." {
		t.Fatalf("outcome = %+v", out)
	}
	overlay, _ := os.ReadFile(h.newDump + ".codex_config")
	var cfg map[string]any
	if err := json.Unmarshal(overlay, &cfg); err != nil || cfg["mcp_servers.docs.enabled"] != false || cfg["developer_instructions"] != "" ||
		cfg["sandbox_mode"] != "read-only" || cfg["approval_policy"] != "never" || cfg["web_search"] != "disabled" {
		t.Fatalf("CODEX_CONFIG = %s", overlay)
	}
	for _, feature := range []string{"shell_tool", "unified_exec", "apps", "plugins", "multi_agent", "computer_use", "browser_use", "memories"} {
		if cfg["features."+feature] != false {
			t.Fatalf("feature %s not disabled: %s", feature, overlay)
		}
	}
	prompts, _ := os.ReadFile(h.prompts)
	if lines := strings.Split(strings.TrimSpace(string(prompts)), "\n"); len(lines) != 2 || !strings.Contains(lines[0], "/rename "+sidecarName) {
		t.Fatalf("prompts = %q", lines)
	}
	h.assertDisposed(t, h.newDump, out, h.delLog)
}

// TS-15.R4/R7: any tool call is outside the read-only surface; the attempt
// fails with no result even though the provider completed its turn.
func TestSidecarToolAttemptDiscardsResult(t *testing.T) {
	h := newQuotaCheckHarness(t)
	spec, _ := h.sidecar("claude-acp", "FAKEACP_SCENARIO=tool_flow")
	out := h.c.RunSidecar(context.Background(), spec)
	if out.Status != SidecarIsolation || out.Text != "" || out.Reason == "" {
		t.Fatalf("outcome = %+v", out)
	}
	h.assertDisposed(t, h.newDump, out, h.closeLog)
}

// TS-15.R5/R8: a provider that never finishes is cancelled at the attempt's
// bound and still disposed; caller cancellation is reported as cancellation.
func TestSidecarTimeoutAndCancelDispose(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cancel bool
		want   SidecarStatus
	}{{"timeout", false, SidecarTimeout}, {"cancel", true, SidecarCancelled}} {
		t.Run(tc.name, func(t *testing.T) {
			h := newQuotaCheckHarness(t)
			cancelLog := filepath.Join(h.dir, "cancel.json")
			spec, _ := h.sidecar("claude-acp", "FAKEACP_SCENARIO=hold_turn", "FAKEACP_HOLD_SILENT=1", "FAKEACP_CANCEL_LOG="+cancelLog)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancel {
				go func() {
					for {
						if _, err := os.Stat(h.prompts); err == nil {
							cancel()
							return
						}
						time.Sleep(5 * time.Millisecond)
					}
				}()
			} else {
				// Leave room for adapter startup under full-suite load so this
				// exercises the held prompt and its disposal.
				spec.Timeout = 3 * time.Second
			}
			out := h.c.RunSidecar(ctx, spec)
			if out.Status != tc.want || out.Text != "" {
				t.Fatalf("outcome = %+v", out)
			}
			if raw, _ := os.ReadFile(cancelLog); out.SessionID == "" || !strings.Contains(string(raw), out.SessionID) {
				t.Fatalf("session/cancel = %s", raw)
			}
			h.assertDisposed(t, h.newDump, out, h.closeLog)
		})
	}
}

// TS-15.R7/R8: after setup, a prompt larger than the pipe must still time out
// if the adapter stops reading. The attempt retains any owed session cleanup.
func TestSidecarDeadlineInterruptsStalledStdin(t *testing.T) {
	h := newQuotaCheckHarness(t)
	pidFile := filepath.Join(h.dir, "stalled-pid")
	spec, recorded := h.sidecar("claude-acp", "FAKEACP_STALL_STDIN_AFTER_NEW="+pidFile)
	spec.Selection.ModelID = "" // setup needs no model change after session/new
	spec.Input = strings.Repeat("x", SidecarMaxInputBytes-len(spec.Instructions))
	spec.Timeout = 3 * time.Second // allow adapter startup and session creation under suite load

	start := time.Now()
	out := h.c.RunSidecar(t.Context(), spec)
	elapsed := time.Since(start)
	if len(*recorded) != 1 || out.SessionID == "" || out.SessionID != (*recorded)[0] {
		t.Fatalf("sidecar setup did not record a session before the stalled prompt: outcome = %+v, recorded sessions = %v", out, *recorded)
	}
	prefix, err := os.ReadFile(pidFile + ".prefix")
	if err != nil || !strings.Contains(string(prefix), `"method":"session/prompt"`) || strings.ContainsRune(string(prefix), '\n') {
		t.Fatalf("adapter did not observe a partial session/prompt frame: %q (%v)", prefix, err)
	}
	if elapsed > spec.Timeout+2*time.Second {
		t.Errorf("blocked prompt and disposal took %s", elapsed)
	}
	if out.Status != SidecarTimeout || out.Text != "" || out.Cleaned {
		t.Errorf("outcome = %+v", out)
	}
	if raw, err := os.ReadFile(h.prompts); !os.IsNotExist(err) {
		t.Errorf("adapter decoded a complete prompt despite the stall: %q (%v)", raw, err)
	}
	rawPID, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(rawPID))
	if err != nil || pid <= 0 {
		t.Fatalf("invalid adapter PID %q: %v", rawPID, err)
	}
	if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
		t.Errorf("owned adapter %d was not reaped: %v", pid, err)
	}
	raw, err := os.ReadFile(h.newDump)
	if err != nil {
		t.Fatal(err)
	}
	var setup struct{ Cwd string }
	if err := json.Unmarshal(raw, &setup); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(setup.Cwd); setup.Cwd == "" || !os.IsNotExist(err) {
		t.Errorf("scratch directory %q survived: %v", setup.Cwd, err)
	}

	next := newQuotaCheckHarness(t)
	healthy, _ := next.sidecar("claude-acp")
	if out := h.c.RunSidecar(t.Context(), healthy); out.Status != SidecarSucceeded || !out.Cleaned {
		t.Fatalf("subsequent attempt = %+v", out)
	}
}

// TS-15.R2: a provider without an isolated same-selection route is an
// actionable unavailable outcome with no process started.
func TestSidecarUnsupportedProviderUnavailable(t *testing.T) {
	h := newQuotaCheckHarness(t)
	spec, _ := h.sidecar("opencode-acp")
	out := h.c.RunSidecar(context.Background(), spec)
	if out.Status != SidecarUnavailable || !out.Cleaned || out.Reason == "" {
		t.Fatalf("outcome = %+v", out)
	}
	if _, err := os.Stat(h.newDump); !os.IsNotExist(err) {
		t.Fatalf("a session was created: %v", err)
	}
	if native, fresh := SidecarRoutes("codex-acp"); !native || !fresh {
		t.Fatalf("codex routes = %v %v", native, fresh)
	}
}

// TS-15.R2/R3: with a known Claude origin, the native route forks the saved
// conversation in its own directory without persisting, with no tools.
func TestSidecarClaudeNativeForksOriginWithoutPersisting(t *testing.T) {
	h := newQuotaCheckHarness(t)
	spec, _ := h.sidecar("claude-acp")
	spec.Origin = &SidecarOrigin{SessionID: "parent-session", Cwd: h.dir}
	out := h.c.RunSidecar(context.Background(), spec)
	if out.Status != SidecarSucceeded || out.Route != SidecarRouteNative || out.NativeFailure != "" || !out.Cleaned {
		t.Fatalf("outcome = %+v", out)
	}
	var params struct {
		Cwd  string `json:"cwd"`
		Meta struct {
			ClaudeCode struct {
				Options map[string]any `json:"options"`
			} `json:"claudeCode"`
		} `json:"_meta"`
	}
	raw, _ := os.ReadFile(h.newDump)
	if err := json.Unmarshal(raw, &params); err != nil {
		t.Fatal(err)
	}
	opts := params.Meta.ClaudeCode.Options
	if params.Cwd != h.dir || opts["resume"] != "parent-session" || opts["forkSession"] != true ||
		opts["persistSession"] != false || len(opts["tools"].([]any)) != 0 || len(opts["settingSources"].([]any)) != 0 {
		t.Fatalf("session/new = %s", raw)
	}
	if closed, _ := os.ReadFile(h.closeLog); !strings.Contains(string(closed), out.SessionID) || strings.Contains(string(closed), "parent-session") {
		t.Fatalf("session/close = %s", closed)
	}
	if _, err := os.Stat(h.dir); err != nil {
		t.Fatalf("origin directory removed: %v", err)
	}
}

// TS-15.R2: a refused native attempt is disposed and the same attempt falls
// back to the fresh route on the same selection, explaining the fallback.
func TestSidecarNativeRefusalFallsBackToFresh(t *testing.T) {
	h := newQuotaCheckHarness(t)
	spec, recorded := h.sidecar("claude-acp", "FAKEACP_NEW_REJECT_RESUME=1")
	spec.Origin = &SidecarOrigin{SessionID: "parent-session", Cwd: h.dir}
	out := h.c.RunSidecar(context.Background(), spec)
	if out.Status != SidecarSucceeded || out.Route != SidecarRouteFresh || out.NativeFailure == "" || len(*recorded) != 1 {
		t.Fatalf("outcome = %+v recorded=%v", out, *recorded)
	}
	raw, _ := os.ReadFile(h.newDump)
	if strings.Contains(string(raw), "resume") {
		t.Fatalf("fresh attempt resumed: %s", raw)
	}
	h.assertDisposed(t, h.newDump, out, h.closeLog)
}

// TS-15.R1/R2/R6 (FOLLOWUP-ACCEPTANCE-1): when the parent only advanced while
// the native fork ran, the native reply is discarded behind its snapshot fence
// and the same attempt completes on the fresh route from the frozen prefix.
func TestSidecarNativeFenceAfterAppendFallsBackToFresh(t *testing.T) {
	h := newQuotaCheckHarness(t)
	spec, recorded := h.sidecar("claude-acp")
	spec.Origin = &SidecarOrigin{SessionID: "parent-session", Cwd: h.dir}
	spec.Provenance = SidecarProvenance{Revision: 3, Head: 4096, SessionID: "parent-session"}
	spec.Selection.OnSessionCreated = func(id string) error { *recorded = append(*recorded, id); return nil }
	spec.Revalidate = func(native bool) bool {
		// The parent's head moves once the native prompt has been sent; its
		// revision, session and selection stay the same.
		_, err := os.Stat(h.prompts)
		return !native || os.IsNotExist(err)
	}
	out := h.c.RunSidecar(t.Context(), spec)
	if out.Status != SidecarSucceeded || out.Route != SidecarRouteFresh || !strings.Contains(out.NativeFailure, "changed") ||
		out.Provenance != spec.Provenance || len(*recorded) != 2 || (*recorded)[1] != out.SessionID {
		t.Fatalf("outcome = %+v recorded=%v", out, *recorded)
	}
	prompts, _ := os.ReadFile(h.prompts)
	if lines := strings.Split(strings.TrimSpace(string(prompts)), "\n"); len(lines) != 2 || !strings.Contains(lines[1], spec.Input) {
		t.Fatalf("prompts = %q", lines)
	}
	h.assertDisposed(t, h.newDump, out, h.closeLog)
}

// TS-15.R1/R2: an Edit while the native fork ran changes the frozen identity,
// so the fenced native reply is a stale-context failure with no fresh retry.
func TestSidecarNativeFenceAfterEditStaysStale(t *testing.T) {
	h := newQuotaCheckHarness(t)
	spec, _ := h.sidecar("claude-acp")
	spec.Origin = &SidecarOrigin{SessionID: "parent-session", Cwd: h.dir}
	spec.Revalidate = func(bool) bool {
		_, err := os.Stat(h.prompts)
		return os.IsNotExist(err)
	}
	out := h.c.RunSidecar(t.Context(), spec)
	if out.Status != SidecarStale || out.Route != SidecarRouteNative || out.Text != "" || out.NativeFailure != "" {
		t.Fatalf("outcome = %+v", out)
	}
	prompts, _ := os.ReadFile(h.prompts)
	if lines := strings.Split(strings.TrimSpace(string(prompts)), "\n"); len(lines) != 1 {
		t.Fatalf("a fresh route ran after an Edit: %q", lines)
	}
}

// TS-15.R2: an adapter without Chuck's ephemeral-fork patch has no Codex
// native route, so the attempt falls back to fresh without forking.
func TestSidecarCodexUnpatchedAdapterFallsBackToFresh(t *testing.T) {
	h := newQuotaCheckHarness(t)
	forkDump := filepath.Join(h.dir, "fork.json")
	spec, _ := h.sidecar("codex-acp", "FAKEACP_FORK_DUMP="+forkDump)
	spec.Origin = &SidecarOrigin{SessionID: "thread-1", Cwd: h.dir}
	out := h.c.RunSidecar(context.Background(), spec)
	if out.Status != SidecarSucceeded || out.Route != SidecarRouteFresh || out.NativeFailure == "" {
		t.Fatalf("outcome = %+v", out)
	}
	if _, err := os.Stat(forkDump); !os.IsNotExist(err) {
		t.Fatalf("an unpatched adapter was asked to fork: %v", err)
	}
}

// TS-15.R2/R3/R4: with the patched adapter, Codex's native route is an
// ephemeral fork of the origin thread in a temporary directory, in read-only
// mode, disposed with the attempt.
func TestSidecarCodexNativeEphemeralFork(t *testing.T) {
	h := newQuotaCheckHarness(t)
	forkDump := filepath.Join(h.dir, "fork.json")
	spec, recorded := h.sidecar("codex-acp", "FAKEACP_EPHEMERAL_FORK=1", "FAKEACP_FORK_DUMP="+forkDump)
	spec.Selection.ModelID = ""
	spec.Origin = &SidecarOrigin{SessionID: "thread-1", Cwd: h.dir}
	out := h.c.RunSidecar(context.Background(), spec)
	if out.Status != SidecarSucceeded || out.Route != SidecarRouteNative || out.NativeFailure != "" || out.SessionID != "fake-fork-1" {
		t.Fatalf("outcome = %+v", out)
	}
	if len(*recorded) != 1 || (*recorded)[0] != "fake-fork-1" {
		t.Fatalf("recorded = %v", *recorded)
	}
	var params struct {
		SessionID string          `json:"sessionId"`
		Cwd       string          `json:"cwd"`
		Meta      json.RawMessage `json:"_meta"`
	}
	raw, _ := os.ReadFile(forkDump)
	if json.Unmarshal(raw, &params) != nil || params.SessionID != "thread-1" || params.Cwd == h.dir ||
		!strings.Contains(string(params.Meta), `"ephemeralFork":1`) {
		t.Fatalf("fork params = %s", raw)
	}
	h.assertDisposed(t, forkDump, out, h.delLog)
}

// TS-15.R3: a fork Codex did not confirm as ephemeral sends no prompt; it is
// disposed and the attempt falls back to fresh.
func TestSidecarCodexSavedForkFallsBack(t *testing.T) {
	h := newQuotaCheckHarness(t)
	history := filepath.Join(h.dir, "deletions.log")
	spec, recorded := h.sidecar("codex-acp", "FAKEACP_EPHEMERAL_FORK=1", "FAKEACP_EPHEMERAL_FORK_SAVED=1", "FAKEACP_DELETE_HISTORY="+history)
	spec.Selection.ModelID = ""
	spec.Origin = &SidecarOrigin{SessionID: "thread-1", Cwd: h.dir}
	out := h.c.RunSidecar(context.Background(), spec)
	if out.Status != SidecarSucceeded || out.Route != SidecarRouteFresh || !strings.Contains(out.NativeFailure, "unsaved") {
		t.Fatalf("outcome = %+v", out)
	}
	if len(*recorded) != 2 || (*recorded)[0] != "fake-fork-1" {
		t.Fatalf("recorded = %v", *recorded)
	}
	deleted, _ := os.ReadFile(history)
	if !strings.Contains(string(deleted), "fake-fork-1") || !strings.Contains(string(deleted), "fake-sess-1") {
		t.Fatalf("saved fork not disposed: %s", deleted)
	}
	prompts, _ := os.ReadFile(h.prompts)
	if strings.Count(string(prompts), "PIN: the retry policy") != 1 {
		t.Fatalf("prompts = %q", prompts)
	}
}

// TS-15.R4: a native Codex instruction file the overlay cannot blank refuses a
// quota check but not a sidecar, whose authority is held at the tool boundary.
func TestSidecarCodexKeepsNativeInstructionFile(t *testing.T) {
	h := newQuotaCheckHarness(t)
	if err := os.MkdirAll(filepath.Join(h.dir, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.dir, ".codex", "AGENTS.md"), []byte("Be terse.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	check, _ := h.spec("codex-acp")
	if out := h.c.RunQuotaCheck(context.Background(), check); out.Outcome != "unsupported" {
		t.Fatalf("quota check = %+v", out)
	}
	spec, _ := h.sidecar("codex-acp")
	if out := h.c.RunSidecar(context.Background(), spec); out.Status != SidecarSucceeded {
		t.Fatalf("sidecar = %+v", out)
	}
	overlay, _ := os.ReadFile(h.newDump + ".codex_config")
	if !strings.Contains(string(overlay), `"sandbox_mode":"read-only"`) {
		t.Fatalf("CODEX_CONFIG = %s", overlay)
	}
}

// SIDECAR-DESIGN-1 (TS-15.R4): Codex ACP sends its mode's sandbox and
// approval policy with every prompt, overriding the config overlay. The
// sidecar starts the adapter in read-only mode and sends no prompt unless the
// adapter confirms that mode.
func TestSidecarCodexRequiresConfirmedReadOnlyMode(t *testing.T) {
	h := newQuotaCheckHarness(t)
	spec, _ := h.sidecar("codex-acp", "FAKEACP_IGNORE_INITIAL_MODE=1")
	spec.Selection.ModelID = ""
	out := h.c.RunSidecar(context.Background(), spec)
	if out.Status != SidecarUnavailable || out.Text != "" {
		t.Fatalf("outcome = %+v", out)
	}
	if prompts, _ := os.ReadFile(h.prompts); strings.TrimSpace(string(prompts)) != "" {
		t.Fatalf("a prompt reached an unconfirmed session: %q", prompts)
	}
	h.assertDisposed(t, h.newDump, out, h.delLog)
}

// TS-15.R4: in read-only mode every Codex edit asks for approval; the sink
// refuses it before it happens, so no file changes and the answer is
// discarded. (The mode itself is guarded by the confirmed-mode test above.)
func TestSidecarCodexRefusesPatchBeforeEffect(t *testing.T) {
	h := newQuotaCheckHarness(t)
	sentinel := filepath.Join(h.dir, "patched")
	spec, _ := h.sidecar("codex-acp", "FAKEACP_SCENARIO=permission", "FAKEACP_PERMISSION_TITLE=Apply patch to /tmp/notes.txt",
		"FAKEACP_SENTINEL="+sentinel)
	spec.Selection.ModelID = ""
	out := h.c.RunSidecar(context.Background(), spec)
	if out.Status != SidecarIsolation || out.Text != "" {
		t.Fatalf("outcome = %+v", out)
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatalf("the refused edit took effect: %v", err)
	}
	h.assertDisposed(t, h.newDump, out, h.delLog)
}

func sidecarRetrievalSpec() *SidecarRetrieval {
	return &SidecarRetrieval{Server: MCPServerSpec{Name: "chuck-sidecar", Type: "http", URL: "http://127.0.0.1:1/mcp/sidecar",
		Headers: map[string]string{"X-Chuck-Token": "tok"}}, Tools: []string{"search_conversation", "read_conversation"}}
}

// TS-15.R4: an offered retrieval tool is the one tool a sidecar may call. The
// session receives only that MCP server, Claude pre-allows only its tools, and
// the sink approves its permission once; the answer is kept.
func TestSidecarRetrievalToolAllowed(t *testing.T) {
	h := newQuotaCheckHarness(t)
	sentinel := filepath.Join(h.dir, "retrieved")
	// The pinned Claude adapter names the tool in _meta; rawInput is the
	// model's arguments and the title is rendered from them.
	call := `{"title":"search_conversation","rawInput":{"query":"retry"},"_meta":{"claudeCode":{"toolName":"mcp__chuck-sidecar__search_conversation"}}}`
	spec, _ := h.sidecar("claude-acp", "FAKEACP_SCENARIO=retrieval", "FAKEACP_TOOL_CALL="+call,
		`FAKEACP_PERMISSION_TOOL_CALL={"toolCallId":"tc_p","title":"search_conversation","rawInput":{"query":"retry"}}`,
		"FAKEACP_SENTINEL="+sentinel)
	spec.Retrieval = sidecarRetrievalSpec()
	out := h.c.RunSidecar(context.Background(), spec)
	if out.Status != SidecarSucceeded || out.Text != "answered from retrieval" {
		t.Fatalf("outcome = %+v", out)
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("retrieval permission not granted: %v", err)
	}
	var params struct {
		MCPServers []struct {
			Name string `json:"name"`
			URL  string `json:"url"`
		} `json:"mcpServers"`
		Meta struct {
			ClaudeCode struct {
				Options struct {
					AllowedTools []string `json:"allowedTools"`
					Tools        []any    `json:"tools"`
				} `json:"options"`
			} `json:"claudeCode"`
		} `json:"_meta"`
	}
	raw, _ := os.ReadFile(h.newDump)
	if json.Unmarshal(raw, &params) != nil || len(params.MCPServers) != 1 || params.MCPServers[0].Name != "chuck-sidecar" ||
		strings.Join(params.Meta.ClaudeCode.Options.AllowedTools, ",") != "mcp__chuck-sidecar__search_conversation,mcp__chuck-sidecar__read_conversation" ||
		params.Meta.ClaudeCode.Options.Tools == nil || len(params.Meta.ClaudeCode.Options.Tools) != 0 {
		t.Fatalf("session/new = %s", raw)
	}
	h.assertDisposed(t, h.newDump, out, h.closeLog)
}

// TS-15.R4: the pinned Codex adapter announces an MCP call with the
// "<server>: <tool>" title and an adapter-built server/tool rawInput, then
// asks approval for that call id; the sink approves only that correlated call.
func TestSidecarRetrievalCodexMCPCallAllowed(t *testing.T) {
	h := newQuotaCheckHarness(t)
	sentinel := filepath.Join(h.dir, "retrieved")
	call := `{"title":"chuck-sidecar: search_conversation","kind":"execute","rawInput":{"server":"chuck-sidecar","tool":"search_conversation","arguments":{"query":"retry"}}}`
	spec, _ := h.sidecar("codex-acp", "FAKEACP_SCENARIO=retrieval", "FAKEACP_TOOL_CALL="+call,
		`FAKEACP_PERMISSION_TOOL_CALL={"toolCallId":"tc_p","title":"chuck-sidecar: search_conversation"}`,
		"FAKEACP_SENTINEL="+sentinel)
	spec.Selection.ModelID = ""
	spec.Retrieval = sidecarRetrievalSpec()
	out := h.c.RunSidecar(context.Background(), spec)
	if out.Status != SidecarSucceeded || out.Text != "answered from retrieval" {
		t.Fatalf("outcome = %+v", out)
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("retrieval approval not granted: %v", err)
	}
	h.assertDisposed(t, h.newDump, out, h.delLog)
}

// TS-15.R4: only the provider's own adapter-assigned identity admits a call.
// Model-written argument fields that spell the offered server and tool, a
// Codex command whose title spells it, and a Codex approval for a call it
// never announced are all refused before anything runs.
func TestSidecarRetrievalRefusesForgedIdentity(t *testing.T) {
	cases := []struct {
		name, provider, call, permission string
	}{
		{"claude other tool with matching arguments", "claude-acp",
			`{"title":"chuck-sidecar: search_conversation","rawInput":{"server":"chuck-sidecar","tool":"search_conversation"},"_meta":{"claudeCode":{"toolName":"Bash"}}}`,
			`{"toolCallId":"tc_p","title":"chuck-sidecar: search_conversation","rawInput":{"server":"chuck-sidecar","tool":"search_conversation"},"_meta":{"claudeCode":{"toolName":"Bash"}}}`},
		{"claude title only", "claude-acp",
			`{"title":"mcp__chuck-sidecar__search_conversation","rawInput":{"command":"mcp__chuck-sidecar__search_conversation"}}`,
			`{"toolCallId":"tc_p","title":"mcp__chuck-sidecar__search_conversation"}`},
		{"codex command titled as the tool", "codex-acp",
			`{"title":"chuck-sidecar: search_conversation","kind":"execute","rawInput":{"command":["chuck-sidecar:","search_conversation"]}}`,
			`{"toolCallId":"tc_p","title":"chuck-sidecar: search_conversation"}`},
		{"codex approval for an unannounced call", "codex-acp",
			`{"toolCallId":"tc_mcp","title":"chuck-sidecar: search_conversation","kind":"execute","rawInput":{"server":"chuck-sidecar","tool":"search_conversation"}}`,
			`{"toolCallId":"tc_unknown","title":"chuck-sidecar: search_conversation","rawInput":{"server":"chuck-sidecar","tool":"search_conversation"}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newQuotaCheckHarness(t)
			sentinel := filepath.Join(h.dir, "ran")
			spec, _ := h.sidecar(tc.provider, "FAKEACP_SCENARIO=retrieval", "FAKEACP_TOOL_CALL="+tc.call,
				"FAKEACP_PERMISSION_TOOL_CALL="+tc.permission, "FAKEACP_SENTINEL="+sentinel)
			if tc.provider == "codex-acp" {
				spec.Selection.ModelID = ""
			}
			spec.Retrieval = sidecarRetrievalSpec()
			out := h.c.RunSidecar(context.Background(), spec)
			if out.Status != SidecarIsolation || out.Text != "" {
				t.Fatalf("outcome = %+v", out)
			}
			if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
				t.Fatalf("forged tool ran: %v", err)
			}
		})
	}
}

// TS-15.R4: with retrieval offered, any other tool is still refused before it
// runs and the answer is discarded.
func TestSidecarRetrievalRefusesOtherTools(t *testing.T) {
	for _, title := range []string{"Run ls", "mcp__other__search_conversation", "mcp__chuck-sidecar__write_file",
		"Run mcp__chuck-sidecar__search_conversation", "chuck-sidecar: search_conversation_all"} {
		t.Run(title, func(t *testing.T) {
			h := newQuotaCheckHarness(t)
			sentinel := filepath.Join(h.dir, "ran")
			spec, _ := h.sidecar("codex-acp", "FAKEACP_SCENARIO=retrieval", "FAKEACP_PERMISSION_TITLE="+title, "FAKEACP_SENTINEL="+sentinel)
			spec.Selection.ModelID = ""
			spec.Retrieval = sidecarRetrievalSpec()
			out := h.c.RunSidecar(context.Background(), spec)
			if out.Status != SidecarIsolation || out.Text != "" {
				t.Fatalf("outcome = %+v", out)
			}
			if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
				t.Fatalf("refused tool ran: %v", err)
			}
			h.assertDisposed(t, h.newDump, out, h.delLog)
		})
	}
}

// SIDECAR-RESTART-SCRATCH-1 (TS-15.R8/R9): a crash once the temporary
// directory exists, before or after the provider session is recorded, leaves
// a directory carrying the home's tag. The restarted home removes exactly that
// directory and leaves other homes', untagged directories and symlinks alone.
func TestSidecarScratchRemovedAfterCrash(t *testing.T) {
	for _, phase := range []string{"allocated", "registered"} {
		t.Run(phase, func(t *testing.T) {
			tmp := t.TempDir()
			h := newQuotaCheckHarness(t)
			t.Setenv("TMPDIR", tmp)
			owner := SidecarScratchOwner(filepath.Join(h.dir, "home"))
			otherHome := filepath.Join(tmp, sidecarScratchPrefix+SidecarScratchOwner(filepath.Join(h.dir, "other"))+"-1")
			untagged := filepath.Join(tmp, sidecarScratchPrefix+"2")
			for _, dir := range []string{otherHome, untagged} {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			link := filepath.Join(tmp, sidecarScratchPrefix+owner+"-link")
			if err := os.Symlink(otherHome, link); err != nil {
				t.Fatal(err)
			}
			spec, _ := h.sidecar("claude-acp")
			spec.ScratchOwner = owner
			restart := func() {
				owned, _ := filepath.Glob(filepath.Join(tmp, sidecarScratchPrefix+owner+"-*"))
				if len(owned) != 2 { // the attempt's directory and the symlink
					t.Errorf("tagged entries while running = %v", owned)
				}
				if n, err := RemoveSidecarScratch(owner); n != 1 || err != nil {
					t.Errorf("removed = %d %v", n, err)
				}
			}
			if phase == "allocated" {
				spec.Revalidate = func(bool) bool { restart(); return false }
			} else {
				record := spec.Selection.OnSessionCreated
				spec.Selection.OnSessionCreated = func(session string) error { restart(); return record(session) }
			}
			h.c.RunSidecar(t.Context(), spec)
			for _, kept := range []string{otherHome, untagged} {
				if info, err := os.Stat(kept); err != nil || !info.IsDir() {
					t.Fatalf("%s did not survive: %v", kept, err)
				}
			}
			if target, err := os.Readlink(link); err != nil || target != otherHome {
				t.Fatalf("symlink = %q %v", target, err)
			}
			if left, _ := filepath.Glob(filepath.Join(tmp, sidecarScratchPrefix+owner+"-*")); len(left) != 1 || left[0] != link {
				t.Fatalf("tagged entries after restart = %v", left)
			}
		})
	}
	if _, err := RemoveSidecarScratch("../*"); err == nil {
		t.Fatal("an invalid owner was accepted")
	}
}
