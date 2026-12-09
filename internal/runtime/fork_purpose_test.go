package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TS-04.R101 / FS-01.A35: the pinned Claude fork answers only an id it never
// registers. The clone opens it through session/load with this generation's
// MCP/directories before configuration and its first prompt.
func TestClaudeForkOpensTheReturnedSessionBeforeConfiguration(t *testing.T) {
	c, spec, dir := forkSpec(t, "FAKEACP_CAPS=1", "FAKEACP_FORK_UNREGISTERED=1")
	loadDump := filepath.Join(dir, "load.json")
	promptLog := filepath.Join(dir, "prompts.log")
	spec.Env = append(spec.Env, "FAKEACP_LOAD_DUMP="+loadDump, "FAKEACP_PROMPT_LOG="+promptLog)
	spec.Effort = "high"
	spec.MCPServers = []MCPServerSpec{{Name: "chuck", URL: "http://127.0.0.1:1/mcp"}}
	ctx := context.Background()
	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = c.Stop(ctx, h.AgentID) })
	if h.SessionID != "fake-fork-1" {
		t.Fatalf("session = %q", h.SessionID)
	}
	raw, err := os.ReadFile(loadDump)
	if err != nil {
		t.Fatalf("fork was not opened by session/load: %v", err)
	}
	var load struct {
		SessionID  string           `json:"sessionId"`
		MCPServers []map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &load); err != nil || load.SessionID != "fake-fork-1" || len(load.MCPServers) != 1 {
		t.Fatalf("load params = %s", raw)
	}
	if err := c.SendPrompt(ctx, h.AgentID, "first clone prompt"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if b, _ := os.ReadFile(promptLog); len(b) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("first prompt never reached a registered session")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A failed open deletes the forked provider session and creates nothing.
func TestClaudeForkOpenFailureDeletesTheFork(t *testing.T) {
	c, spec, dir := forkSpec(t, "FAKEACP_CAPS=1", "FAKEACP_FORK_UNREGISTERED=1",
		`FAKEACP_LOAD_REJECT_DATA={"message":"load refused"}`)
	if _, err := c.Start(context.Background(), spec); err == nil {
		t.Fatal("expected the fork open failure")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "delete.json"))
	if err != nil || !strings.Contains(string(raw), "fake-fork-1") {
		t.Fatalf("delete params = %s (%v)", raw, err)
	}
	if _, err := c.store.ReadRunning(spec.Agent.AgentID); err == nil {
		t.Fatal("failed fork left a running row")
	}
}

// TS-04.R65/R101 (ASRB-3): a Codex fork's process overlay keeps the native
// setup and carries no newly composed persona or bridge; a fresh start of the
// same spec does carry them.
func TestCodexForkProcessCarriesNoNewInstructions(t *testing.T) {
	const overlay = `{"model":"gpt-5.5","developer_instructions":"NATIVE_SENTINEL"}`
	run := func(fork bool) string {
		c, spec, dir := forkSpec(t, "FAKEACP_CAPS=1", "CODEX_CONFIG="+overlay)
		dump := filepath.Join(dir, "codex_config")
		spec.Env = append(spec.Env, "FAKEACP_FORK_ENV_DUMP="+dump, "FAKEACP_NEW_RAW_DUMP="+dump)
		spec.BackendType, spec.ModelID = "codex-acp", "gpt-5.5"
		spec.SystemPrompt, spec.HistoryPrimer = "SYSTEM_SENTINEL", "PRIMER_SENTINEL"
		if !fork {
			spec.Fork = nil
		}
		h, err := c.Start(context.Background(), spec)
		if err != nil {
			t.Fatalf("Start(fork=%t): %v", fork, err)
		}
		_ = c.Stop(context.Background(), h.AgentID)
		name := dump
		if !fork {
			name = dump + ".codex_config"
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if got := run(true); got != overlay {
		t.Fatalf("fork CODEX_CONFIG = %s, want unchanged native overlay", got)
	}
	if got := run(false); !strings.Contains(got, "SYSTEM_SENTINEL") || !strings.Contains(got, "NATIVE_SENTINEL") {
		t.Fatalf("fresh CODEX_CONFIG = %s, want native then Chuck guidance", got)
	}
}

// claudeStartupInputs mirrors Claude ACP 0.115.1's computeSessionFingerprint
// over the members Chuck sends: equal inputs reuse the query a session/fork
// started; any difference makes session/load start a second one.
func claudeStartupInputs(t *testing.T, raw []byte) string {
	t.Helper()
	var p struct {
		Cwd                   string           `json:"cwd"`
		MCPServers            []map[string]any `json:"mcpServers"`
		AdditionalDirectories []string         `json:"additionalDirectories"`
		SystemPrompt          any              `json:"systemPrompt"`
		Meta                  struct {
			SystemPrompt    any      `json:"systemPrompt"`
			AdditionalRoots []string `json:"additionalRoots"`
			ClaudeCode      struct {
				Options map[string]any `json:"options"`
			} `json:"claudeCode"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	dirs := p.AdditionalDirectories
	if dirs == nil {
		dirs = p.Meta.AdditionalRoots
	}
	options := map[string]any{}
	for k, v := range p.Meta.ClaudeCode.Options {
		if k != "resume" { // per-call attach control, excluded by the adapter
			options[k] = v
		}
	}
	out, _ := json.Marshal(map[string]any{"cwd": p.Cwd, "mcpServers": p.MCPServers, "additionalDirectories": dirs,
		"systemPrompt": p.Meta.SystemPrompt, "clientSystemPrompt": p.SystemPrompt, "options": options})
	return string(out)
}

// FS-09.R90, TS-04.R101/R122 (ACP-REFRESH-CLAUDE-FORK-OPEN-1): Claude ACP
// 0.115.1 starts the fork's query inside session/fork, so the fork carries the
// source instructions, MCP registration and settings the replay load sends,
// and the load reuses that query instead of starting a second one.
func TestClaudeForkStartsOnceWithTheLoadStartupInputs(t *testing.T) {
	for _, point := range []bool{false, true} {
		c, spec, dir := forkSpec(t, "FAKEACP_CAPS=1",
			"FAKEACP_AGENT_NAME=@agentclientprotocol/claude-agent-acp", "FAKEACP_AGENT_VERSION=0.115.1")
		loadDump := filepath.Join(dir, "load.json")
		spec.Env = append(spec.Env, "FAKEACP_LOAD_DUMP="+loadDump)
		spec.SystemPrompt = "FROZEN_PERSONA_SENTINEL"
		spec.ModelID = "claude-opus-5-5"
		spec.AddDirs = []string{dir}
		spec.MCPServers = []MCPServerSpec{{Name: "chuck", URL: "http://127.0.0.1:1/mcp"}}
		if point {
			sum := sha256.Sum256([]byte("reply 2"))
			spec.Fork.ForkPoint = &ForkPoint{SessionID: "src-native", MessageID: "msg-2", Fingerprint: "sha256:" + hex.EncodeToString(sum[:])}
		}
		h, err := c.Start(context.Background(), spec)
		if err != nil {
			t.Fatalf("Start(point=%t): %v", point, err)
		}
		_ = c.Stop(context.Background(), h.AgentID)
		fork, _ := os.ReadFile(filepath.Join(dir, "fork.json"))
		load, _ := os.ReadFile(loadDump)
		if got, want := claudeStartupInputs(t, fork), claudeStartupInputs(t, load); got != want {
			t.Fatalf("point=%t: fork startup inputs differ from load\nfork %s\nload %s", point, got, want)
		}
		for _, text := range []string{"FROZEN_PERSONA_SENTINEL", `"chuck"`, "claude-opus-5-5"} {
			if !strings.Contains(string(fork), text) {
				t.Fatalf("point=%t: session/fork omits %s: %s", point, text, fork)
			}
		}
		if point && !strings.Contains(string(fork), `"messageId":"msg-2"`) {
			t.Fatalf("fork point dropped from _meta: %s", fork)
		}
	}
}

// FS-09.R90, TS-04.R121 (ACP-REFRESH-CODEX-FORK-CONFIG-1): a Codex fork point
// replays through session/load, whose response supersedes the fork's. A
// required model the load reports otherwise is set again and, refused, fails
// the clone; a refused Fast falls back to normal speed.
func TestCodexForkPointSettingsFollowTheReplayLoad(t *testing.T) {
	sum := sha256.Sum256([]byte("reply 2"))
	point := &ForkPoint{SessionID: "src-native", MessageID: "msg-2", Fingerprint: "sha256:" + hex.EncodeToString(sum[:])}
	start := func(env ...string) (*ChatRuntime, LaunchSpec) {
		c, spec, _ := forkSpec(t, append([]string{"FAKEACP_CAPS=1", "FAKEACP_INITIAL_OPTIONS=1", "FAKEACP_FAST_OPTION=fast-mode",
			"FAKEACP_AGENT_NAME=@agentclientprotocol/codex-acp", "FAKEACP_AGENT_VERSION=2.13.0"}, env...)...)
		spec.BackendType, spec.ModelID, spec.Fast = "codex-acp", "gpt-5.4-mini", true
		spec.Fork.ForkPoint = point
		return c, spec
	}
	c, spec := start("FAKEACP_LOAD_INITIAL_SKIP=model", `FAKEACP_MODEL_REJECT_DATA={"details":"refused"}`)
	if _, err := c.Start(context.Background(), spec); !errors.Is(err, ErrSettingRejected) {
		t.Fatalf("clone with a refused required model: err = %v, want ErrSettingRejected", err)
	}
	c, spec = start("FAKEACP_LOAD_INITIAL_SKIP=fast-mode", "FAKEACP_CONFIG_REJECT_DATA={}")
	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("clone with a refused Fast: %v", err)
	}
	t.Cleanup(func() { _ = c.Stop(context.Background(), h.AgentID) })
	if h.Fast {
		t.Fatal("clone reports Fast although the load reported it off and the setter was refused")
	}
}
