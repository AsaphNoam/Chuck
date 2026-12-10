package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
				spec.Timeout = 300 * time.Millisecond
			}
			out := h.c.RunSidecar(ctx, spec)
			if out.Status != tc.want || out.Text != "" {
				t.Fatalf("outcome = %+v", out)
			}
			if raw, _ := os.ReadFile(cancelLog); !strings.Contains(string(raw), out.SessionID) {
				t.Fatalf("session/cancel = %s", raw)
			}
			h.assertDisposed(t, h.newDump, out, h.closeLog)
		})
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
	if native, fresh := SidecarRoutes("claude-acp"); native || !fresh {
		t.Fatalf("claude routes = %v %v", native, fresh)
	}
}
