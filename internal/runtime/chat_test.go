package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/backend"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// FS-18.A16: current chat/terminal metadata encodes the resolved choice explicitly.
func TestNewSessionMetaAwarenessAlwaysEncodesResolvedChoice(t *testing.T) {
	for name, choice := range map[string]*bool{
		"legacy default": nil,
		"explicit true":  func() *bool { v := true; return &v }(),
		"explicit false": func() *bool { v := false; return &v }(),
	} {
		t.Run(name, func(t *testing.T) {
			meta := NewSessionMeta(LaunchSpec{ChuckAware: choice}, "session")
			if meta.ChuckAware == nil {
				t.Fatal("session metadata omitted resolved awareness pointer")
			}
			want := choice == nil || *choice
			if *meta.ChuckAware != want {
				t.Fatalf("resolved awareness = %v, want %v", *meta.ChuckAware, want)
			}
			raw, err := json.Marshal(meta)
			if err != nil {
				t.Fatalf("marshal metadata: %v", err)
			}
			var decoded map[string]any
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Fatalf("decode metadata: %v", err)
			}
			if decoded["chuck_aware"] != want {
				t.Fatalf("encoded chuck_aware = %v, want %v", decoded["chuck_aware"], want)
			}
		})
	}
}

// newChatTest builds a ChatRuntime wired to the fake CLI plus a temp state store
// pre-seeded with an agent identity row (FK target for running/status).
func newChatTest(t *testing.T, scenario string) (*ChatRuntime, LaunchSpec) {
	t.Helper()
	return newChatTestWithCommand(t, scenario, buildFakeACP(t))
}

func newChatTestWithCommand(t *testing.T, scenario, bin string) (*ChatRuntime, LaunchSpec) {
	t.Helper()
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	agent := state.Agent{
		AgentID: "a_test01", Name: "Atlas", Role: "implementer",
		Project: "my-app", Backend: "claude", Model: "sonnet-4-6",
		Interface: "chat", CreatedAt: time.Now().UTC(),
	}
	if err := st.WriteAgent(agent); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}

	c := NewChatRuntime(st)
	c.command = bin
	// Registered after st.Close, so it runs first: once the test is done, every
	// settled chat agent's stored state equals its composition (TS-01.R46).
	t.Cleanup(func() { assertChatStatusComposed(t, c) })

	spec := LaunchSpec{
		Agent:       agent,
		Cwd:         t.TempDir(),
		BackendType: "claude-acp",
		ModelID:     "claude-sonnet-4-6",
		Env:         []string{"FAKEACP_SCENARIO=" + scenario, "HOME=" + t.TempDir()},
		// Production launches always carry a generation; with one, every turn
		// writes the durable row the composition check reads (TS-01.R46).
		Generation: "g_test",
	}
	return c, spec
}

// drainTurn collects events from ch until a turn_end (or timeout).
func drainTurn(t *testing.T, ch <-chan Event) []Event {
	t.Helper()
	return drainTurnWithin(t, ch, 3*time.Second)
}

// drainTurnWithin is drainTurn for a turn whose frame is large enough that the
// default budget would measure the host's speed rather than the behavior.
func drainTurnWithin(t *testing.T, ch <-chan Event, limit time.Duration) []Event {
	t.Helper()
	var got []Event
	deadline := time.After(limit)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return got
			}
			got = append(got, ev)
			if ev.Type == EvTurnEnd {
				return got
			}
		case <-deadline:
			t.Fatalf("timed out; collected %d events", len(got))
		}
	}
}

// TS-04.R103, PERR-4 — a new Codex conversation is explicitly named before its
// first model prompt, so the adapter starts no background title-model turn;
// the local rename leaves no transcript trace. Claude sessions are untouched.
func TestChatCodexNamesNewSessionBeforeFirstPrompt(t *testing.T) {
	for _, backend := range []string{"codex-acp", "claude-acp"} {
		t.Run(backend, func(t *testing.T) {
			c, spec := newChatTest(t, "stream_text")
			promptLog := filepath.Join(t.TempDir(), "prompts.log")
			spec.BackendType = backend
			spec.Agent.Name = "Atlas \n Two"
			spec.Env = append(spec.Env, "FAKEACP_PROMPT_LOG="+promptLog)
			h, err := c.Start(context.Background(), spec)
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			t.Cleanup(func() { _ = c.Stop(context.Background(), h.AgentID) })
			ch, unsub, _ := c.Subscribe(h.AgentID)
			defer unsub()
			if err := c.SendPrompt(context.Background(), h.AgentID, "hello"); err != nil {
				t.Fatal(err)
			}
			for _, ev := range drainTurn(t, ch) {
				if ev.Type == EvAssistantText && strings.Contains(string(ev.Data), "Atlas") {
					t.Fatalf("local rename reached the transcript: %s", ev.Data)
				}
			}
			raw, err := os.ReadFile(promptLog)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			renamed := len(lines) == 2 && strings.Contains(lines[0], `"text":"/rename Atlas Two"`) && strings.Contains(lines[1], "hello")
			if want := backend == "codex-acp"; renamed != want || !want && len(lines) != 1 {
				t.Fatalf("prompts = %q; want rename-first %v", lines, want)
			}
		})
	}
}

// TestChatCodexBackendEndToEnd exercises the codex-acp backend through the chat
// runtime end-to-end: launch → prompt → stream → stop → native resume. The
// per-backend adapter (binary/env/resume) is the only difference from claude;
// here the fakeacp command override stands in for the real codex-acp CLI (the
// credentialed live Codex run is gated, like the Phase 1 real-CLI acceptance).
func TestChatCodexBackendEndToEnd(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	ctx := context.Background()
	spec.BackendType = "codex-acp"
	spec.Agent.Backend = "codex"
	spec.ModelID = "gpt-5.5"

	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatalf("codex Start: %v", err)
	}
	if st, err := c.store.ReadStatus(h.AgentID); err != nil || st.State != "idle" {
		t.Fatalf("post-start status = %+v err=%v, want idle", st, err)
	}

	ch, unsub, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if err := c.SendPrompt(ctx, h.AgentID, "hello codex"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	evs := drainTurn(t, ch)
	if evs[len(evs)-1].Type != EvTurnEnd {
		t.Fatalf("codex turn last event = %q, want turn_end", evs[len(evs)-1].Type)
	}
	var texts int
	for _, e := range evs {
		if e.Type == EvAssistantText {
			texts++
		}
	}
	if texts < 1 {
		t.Fatalf("codex turn produced no assistant text")
	}
	unsub()

	if err := c.Stop(ctx, h.AgentID); err != nil {
		t.Fatalf("codex Stop: %v", err)
	}
	if _, err := c.store.ReadRunning(h.AgentID); err == nil {
		t.Fatalf("running row should be gone after Stop")
	}

	// Native resume: same agent_id, fresh running row.
	spec.LastSessionID = h.SessionID
	rh, err := c.Resume(ctx, spec, h.SessionID)
	if err != nil {
		t.Fatalf("codex Resume: %v", err)
	}
	t.Cleanup(func() { c.Stop(ctx, rh.AgentID) })
	if rh.AgentID != h.AgentID {
		t.Fatalf("resume agent_id = %q, want %q (stable)", rh.AgentID, h.AgentID)
	}
	if _, err := c.store.ReadRunning(rh.AgentID); err != nil {
		t.Fatalf("running row missing after resume: %v", err)
	}
}

// TestOpenCodeChatE2E exercises the Phase 7 backend
// through the chat runtime end-to-end (launch → prompt → stream → stop → native
// resume). Like the codex e2e, fakeacp stands in for the real CLI (the
// credentialed live run is gated, §7.4); the only difference from claude is the
// per-backend adapter, so a green run proves the adapter rides the shared
// runtime with no runtime branch.
func TestOpenCodeChatE2E(t *testing.T) {
	runNewBackendChatE2E(t, "opencode-acp", "opencode", "anthropic/claude-sonnet-4-5")
}

func runNewBackendChatE2E(t *testing.T, backendType, backendID, modelID string) {
	t.Helper()
	c, spec := newChatTest(t, "stream_text")
	ctx := context.Background()
	spec.BackendType = backendType
	spec.Agent.Backend = backendID
	spec.ModelID = modelID

	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatalf("%s Start: %v", backendType, err)
	}
	if st, err := c.store.ReadStatus(h.AgentID); err != nil || st.State != "idle" {
		t.Fatalf("%s post-start status = %+v err=%v, want idle", backendType, st, err)
	}

	ch, unsub, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if err := c.SendPrompt(ctx, h.AgentID, "hello"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	evs := drainTurn(t, ch)
	if evs[len(evs)-1].Type != EvTurnEnd {
		t.Fatalf("%s turn last event = %q, want turn_end", backendType, evs[len(evs)-1].Type)
	}
	var texts int
	for _, e := range evs {
		if e.Type == EvAssistantText {
			texts++
		}
	}
	if texts < 1 {
		t.Fatalf("%s turn produced no assistant text", backendType)
	}
	unsub()

	if err := c.Stop(ctx, h.AgentID); err != nil {
		t.Fatalf("%s Stop: %v", backendType, err)
	}
	if _, err := c.store.ReadRunning(h.AgentID); err == nil {
		t.Fatalf("running row should be gone after Stop")
	}

	// Native resume: same agent_id, fresh running row.
	spec.LastSessionID = h.SessionID
	rh, err := c.Resume(ctx, spec, h.SessionID)
	if err != nil {
		t.Fatalf("%s Resume: %v", backendType, err)
	}
	t.Cleanup(func() { c.Stop(ctx, rh.AgentID) })
	if rh.AgentID != h.AgentID {
		t.Fatalf("%s resume agent_id = %q, want %q (stable)", backendType, rh.AgentID, h.AgentID)
	}
	if _, err := c.store.ReadRunning(rh.AgentID); err != nil {
		t.Fatalf("%s running row missing after resume: %v", backendType, err)
	}
}

// TestSkipPermissionsEnvOpenCode proves the yolo mapping reaches the spawned
// process env: OpenCode gets OPENCODE_CONFIG_CONTENT only when skip=true, and a
// shell value never survives. Asserted on the real
// exec.Cmd spawnCmd builds, so the adapter→runtime wiring is covered end to end.
func TestSkipPermissionsEnvOpenCode(t *testing.T) {
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	c := NewChatRuntime(st)

	hasEnv := func(env []string, key string) (string, bool) {
		for _, kv := range env {
			if strings.HasPrefix(kv, key+"=") {
				return strings.TrimPrefix(kv, key+"="), true
			}
		}
		return "", false
	}

	ocAd, _ := backend.For("opencode-acp")
	base := LaunchSpec{Cwd: t.TempDir(), ModelID: "anthropic/claude-sonnet-4-5", Env: []string{"HOME=/x"}}

	// skip=false → no OPENCODE_CONFIG_CONTENT.
	cmd, err := c.spawnCmd(ocAd, base)
	if err != nil {
		t.Fatalf("spawn openCode: %v", err)
	}
	if _, ok := hasEnv(cmd.Env, "OPENCODE_CONFIG_CONTENT"); ok {
		t.Fatal("opencode skip=false must not set OPENCODE_CONFIG_CONTENT")
	}
	// skip=true → yolo config injected.
	yolo := base
	yolo.SkipPerms = true
	cmd, err = c.spawnCmd(ocAd, yolo)
	if err != nil {
		t.Fatalf("spawn openCode skip=true: %v", err)
	}
	v, ok := hasEnv(cmd.Env, "OPENCODE_CONFIG_CONTENT")
	if !ok || !strings.Contains(v, `"permission"`) {
		t.Fatalf("opencode skip=true OPENCODE_CONFIG_CONTENT = %q, want a permission config", v)
	}

	// A shell OPENCODE_CONFIG_CONTENT is stripped so the adapter value is the
	// single authoritative one, and skip=false leaves none at all.
	leak := yolo
	leak.Env = []string{"HOME=/x", "OPENCODE_CONFIG_CONTENT=shell-leak"}
	cmd, err = c.spawnCmd(ocAd, leak)
	if err != nil {
		t.Fatalf("spawn openCode with shell config: %v", err)
	}
	var values []string
	for _, kv := range cmd.Env {
		if strings.HasPrefix(kv, "OPENCODE_CONFIG_CONTENT=") {
			values = append(values, kv)
		}
	}
	if len(values) != 1 || strings.Contains(values[0], "shell-leak") {
		t.Fatalf("opencode OPENCODE_CONFIG_CONTENT = %v, want only the adapter value", values)
	}
	leak.SkipPerms = false
	cmd, err = c.spawnCmd(ocAd, leak)
	if err != nil {
		t.Fatalf("spawn openCode skip=false with shell config: %v", err)
	}
	if got, ok := hasEnv(cmd.Env, "OPENCODE_CONFIG_CONTENT"); ok {
		t.Fatalf("opencode skip=false kept shell OPENCODE_CONFIG_CONTENT = %q", got)
	}
}

// FS-09.A11 / TS-04.R14: codex-acp does not accept ACP systemPrompt. Its
// documented per-process CODEX_CONFIG overlay must preserve user config while
// carrying the frozen Chuck role/project prompt for both Start and Resume.
func TestCodexDeveloperInstructionsEnv(t *testing.T) {
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	c := NewChatRuntime(st)
	ad, ok := backend.For("codex-acp")
	if !ok {
		t.Fatal("codex adapter missing")
	}

	base := LaunchSpec{
		Cwd:                t.TempDir(),
		BackendType:        "codex-acp",
		ProviderExecutable: filepath.Join(t.TempDir(), "codex"),
		SystemPrompt:       "Project context\n\nAct as reviewer.",
		Env: []string{
			"HOME=/x",
			`CODEX_CONFIG={"model":"gpt-5.5","developer_instructions":"Keep commits small."}`,
		},
	}
	hasEnv := func(env []string, key string) (string, bool) {
		for _, kv := range env {
			if strings.HasPrefix(kv, key+"=") {
				return strings.TrimPrefix(kv, key+"="), true
			}
		}
		return "", false
	}
	assertPrompt := func(spec LaunchSpec) {
		t.Helper()
		cmd, err := c.spawnCmd(ad, spec)
		if err != nil {
			t.Fatalf("spawn Codex: %v", err)
		}
		env, err := codexLaunchEnv(cmd.Env, spec)
		if err != nil {
			t.Fatalf("Codex launch env: %v", err)
		}
		raw, ok := hasEnv(env, "CODEX_CONFIG")
		if !ok {
			t.Fatal("CODEX_CONFIG missing")
		}
		var config map[string]any
		if err := json.Unmarshal([]byte(raw), &config); err != nil {
			t.Fatalf("CODEX_CONFIG is not JSON: %v", err)
		}
		if config["model"] != "gpt-5.5" {
			t.Fatalf("model = %#v, want preserved value", config["model"])
		}
		wantPrompt := "Keep commits small.\n\n" + spec.StartSystemPrompt()
		if got := config["developer_instructions"]; got != wantPrompt {
			t.Fatalf("developer_instructions = %#v", got)
		}
	}

	assertPrompt(base)
	resume := base
	resume.RuntimeSystemPrompt = "Project context\n\nAct as reviewer.\n\nPrior-turn primer."
	assertPrompt(resume)
}

// FS-09.R43/R44, TS-04.R20/R21: a codex-acp start refreshes its dedicated
// CODEX_HOME profile from the personal Codex setup immediately before its
// process starts.
func TestSpawnPinsTheSelectedProviderAfterEnvironmentComposition(t *testing.T) {
	for _, tc := range []struct{ backend, key string }{
		{"claude-acp", "CLAUDE_CODE_EXECUTABLE"},
		{"codex-acp", "CODEX_PATH"},
	} {
		t.Run(tc.backend, func(t *testing.T) {
			ad, _ := backend.For(tc.backend)
			c := NewChatRuntime(nil)
			spec := LaunchSpec{Cwd: t.TempDir(), RuntimeEnv: []string{tc.key + "=/private/provider"}}
			var ae *APIError
			if _, err := c.spawnCmd(ad, spec); !errors.As(err, &ae) || ae.Code != CodeProviderExecutableMissing {
				t.Fatalf("spawn without selected executable: %v", err)
			}
			spec.ProviderExecutable = filepath.Join(t.TempDir(), "external-provider")
			cmd, err := c.spawnCmd(ad, spec)
			if err != nil {
				t.Fatal(err)
			}
			if selected := envValue(cmd.Env, tc.key); selected != spec.ProviderExecutable {
				t.Fatalf("spawn selected %q, want %q", selected, spec.ProviderExecutable)
			}
		})
	}
}

func TestCodexSpawnRefreshesProfile(t *testing.T) {
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	c := NewChatRuntime(st)
	c.command = "/bin/sh"
	c.cmdArgs = []string{"-c", "exit 0"}
	ad, _ := backend.For("codex-acp")

	personal := filepath.Join(t.TempDir(), "codex")
	if err := os.MkdirAll(personal, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(personal, "config.toml"), []byte("model = \"x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", personal)

	profile := filepath.Join(t.TempDir(), "codex")
	spec := LaunchSpec{
		Cwd:         t.TempDir(),
		BackendType: "codex-acp",
		Env:         []string{"HOME=/x", "CODEX_HOME=" + profile},
	}
	cmd, err := c.spawnCmd(ad, spec)
	if err != nil {
		t.Fatalf("spawnCmd: %v", err)
	}
	if got := envValue(cmd.Env, "CODEX_HOME"); got != profile {
		t.Fatalf("child CODEX_HOME = %q, want %q", got, profile)
	}
	if err := c.startCmd(cmd, &spec); err != nil {
		t.Fatalf("startCmd: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("wait: %v", err)
	}
	if _, err := os.Stat(filepath.Join(profile, "config.toml")); err != nil {
		t.Fatalf("profile setup not refreshed before process start: %v", err)
	}
}

func TestCodexDeveloperInstructionsRejectInvalidConfig(t *testing.T) {
	c := NewChatRuntime(nil)
	c.command = "/bin/sh"
	c.cmdArgs = []string{"-c", "exit 0"}
	ad, _ := backend.For("codex-acp")
	for name, config := range map[string]string{
		"malformed JSON":                "{not-json",
		"non-object":                    "[]",
		"non-string instructions value": `{"developer_instructions":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			spec := LaunchSpec{
				Cwd:          t.TempDir(),
				BackendType:  "codex-acp",
				SystemPrompt: "Act as reviewer.",
				Env:          []string{"CODEX_CONFIG=" + config},
			}
			cmd, err := c.spawnCmd(ad, spec)
			if err != nil {
				t.Fatalf("spawnCmd: %v", err)
			}
			err = c.startCmd(cmd, &spec)
			if err == nil || strings.Contains(err.Error(), config) {
				t.Fatalf("start error = %v, want bounded invalid CODEX_CONFIG error", err)
			}
			if cmd.Process != nil {
				t.Fatal("Codex child started despite invalid CODEX_CONFIG")
			}
		})
	}
}

func TestChatStreamText(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	ctx := context.Background()

	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(ctx, h.AgentID) })

	if h.SessionID != "fake-sess-1" {
		t.Fatalf("sessionID = %q, want fake-sess-1", h.SessionID)
	}
	// After Start: running row + idle status row.
	if st, err := c.store.ReadStatus(h.AgentID); err != nil || st.State != "idle" {
		t.Fatalf("post-start status = %+v err=%v, want idle", st, err)
	}
	if _, err := c.store.ReadRunning(h.AgentID); err != nil {
		t.Fatalf("running row missing: %v", err)
	}

	ch, unsub, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer unsub()

	if err := c.SendPrompt(ctx, h.AgentID, "hello"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	if budget, err := c.store.CurrentTurnBudget(h.AgentID, 15); err != nil || budget.TurnID != "t_000000000001" || budget.Remaining != 15 {
		t.Fatalf("turn budget after SendPrompt = %+v err=%v, want fresh t_000000000001", budget, err)
	}
	// SendPrompt writes busy synchronously before returning.
	if st, _ := c.store.ReadStatus(h.AgentID); st.State != "busy" {
		t.Fatalf("mid-turn status = %q, want busy", st.State)
	}

	evs := drainTurn(t, ch)
	var texts int
	var userPrompts int
	var seqs []int64
	for _, e := range evs {
		seqs = append(seqs, e.Seq)
		if e.Type == EvAssistantText {
			texts++
		}
		if e.Type == EvUserPrompt {
			var prompt UserPromptData
			if err := json.Unmarshal(e.Data, &prompt); err != nil || prompt.Text != "hello" {
				t.Fatalf("user prompt event = %+v err=%v, want accepted prompt", prompt, err)
			}
			userPrompts++
		}
	}
	if userPrompts != 1 {
		t.Fatalf("want one durable user_text event, got %d", userPrompts)
	}
	if texts < 2 {
		t.Fatalf("want >=2 assistant_text deltas (incremental), got %d", texts)
	}
	if evs[len(evs)-1].Type != EvTurnEnd {
		t.Fatalf("last event = %q, want turn_end", evs[len(evs)-1].Type)
	}
	// Seq is monotonic starting at 1.
	for i, s := range seqs {
		if s != int64(i+1) {
			t.Fatalf("seq[%d] = %d, want %d (monotonic from 1)", i, s, i+1)
		}
	}

	// turn_end payload carries context_pct = 44000/200000 from the fake
	// adapter's real-shaped usage_update notification.
	var td TurnEndData
	json.Unmarshal(evs[len(evs)-1].Data, &td)
	if td.ContextPct < 0.219 || td.ContextPct > 0.221 {
		t.Fatalf("context_pct = %v, want ~0.22", td.ContextPct)
	}
	if td.ContextCounts == nil || *td.ContextCounts != (state.ContextCounts{ContextUsed: 44000, ContextSize: 200000}) {
		t.Fatalf("turn_end counts = %+v, want 44000/200000", td.ContextCounts)
	}

	// After the turn: idle, busy_since cleared, context_pct and pair written.
	final, _ := c.store.ReadStatus(h.AgentID)
	if final.State != "idle" || final.BusySince != nil {
		t.Fatalf("post-turn status = %+v, want idle + nil busy_since", final)
	}
	if final.ContextPct < 0.219 || final.ContextPct > 0.221 {
		t.Fatalf("post-turn context_pct = %v, want ~0.22", final.ContextPct)
	}
	if final.ContextCounts == nil || *final.ContextCounts != (state.ContextCounts{ContextUsed: 44000, ContextSize: 200000}) {
		t.Fatalf("post-turn counts = %+v, want 44000/200000", final.ContextCounts)
	}
	if final.LastTrace != "Stop" {
		t.Fatalf("post-turn last_trace = %q, want Stop", final.LastTrace)
	}
}

// TestUsageUpdateRepublishesContextPctMidTurn proves a mid-turn usage_update
// republishes context_pct through the durable status row immediately, rather
// than waiting for the next tool/status event or turn_end (TS-04.R25, INV
// §1). The fake adapter emits usage_update, then a marker chunk, then blocks
// on a hold file so the turn stays open while the test observes the status
// row.
func TestUsageUpdateRepublishesContextPctMidTurn(t *testing.T) {
	c, spec := newChatTest(t, "context_mid_turn")
	holdFile := filepath.Join(t.TempDir(), "hold")
	spec.Env = append(spec.Env, "FAKEACP_HOLD_FILE="+holdFile)
	ctx := context.Background()

	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		_ = os.WriteFile(holdFile, []byte("go"), 0o644)
		c.Stop(ctx, h.AgentID)
	})

	ch, unsub, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer unsub()

	if err := c.SendPrompt(ctx, h.AgentID, "hello"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}

	// Wait for the marker chunk fakeacp emits right after usage_update. ACP
	// notifications are processed in order on one read loop, so observing
	// this chunk proves the usage_update was already applied.
	deadline := time.After(5 * time.Second)
	found := false
	for !found {
		select {
		case ev := <-ch:
			if ev.Type == EvAssistantText {
				var d AssistantTextData
				if err := json.Unmarshal(ev.Data, &d); err == nil && d.Delta == "usage applied" {
					found = true
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for post-usage_update marker chunk")
		}
	}

	// The scenario is blocked on the hold file, so the turn is still open.
	// The status row must already carry the fresh context_pct.
	st, err := c.store.ReadStatus(h.AgentID)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if st.State != "busy" {
		t.Fatalf("mid-turn state = %q, want busy (turn should still be open)", st.State)
	}
	if st.ContextPct < 0.74 || st.ContextPct > 0.76 {
		t.Fatalf("mid-turn context_pct = %v, want ~0.75 (republished before turn_end)", st.ContextPct)
	}
	if st.ContextCounts == nil || *st.ContextCounts != (state.ContextCounts{ContextUsed: 150000, ContextSize: 200000}) {
		t.Fatalf("mid-turn counts = %+v, want 150000/200000 republished with the percentage", st.ContextCounts)
	}

	// Release the hold so the turn can finish cleanly.
	if err := os.WriteFile(holdFile, []byte("go"), 0o644); err != nil {
		t.Fatalf("write hold file: %v", err)
	}
	drainTurn(t, ch)
}

func TestChatToolFlow(t *testing.T) {
	c, spec := newChatTest(t, "tool_flow")
	ctx := context.Background()

	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(ctx, h.AgentID) })

	ch, unsub, _ := c.Subscribe(h.AgentID)
	defer unsub()

	if err := c.SendPrompt(ctx, h.AgentID, "edit the file"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	evs := drainTurn(t, ch)

	var call *ToolCallData
	var result *ToolResultData
	var diff *DiffData
	for _, e := range evs {
		switch e.Type {
		case EvToolCall:
			var d ToolCallData
			json.Unmarshal(e.Data, &d)
			call = &d
		case EvToolResult:
			var d ToolResultData
			json.Unmarshal(e.Data, &d)
			result = &d
		case EvDiff:
			var d DiffData
			json.Unmarshal(e.Data, &d)
			diff = &d
		}
	}
	if call == nil || result == nil || diff == nil {
		t.Fatalf("missing events: call=%v result=%v diff=%v", call, result, diff)
	}
	// All three correlate by tool_call_id.
	if call.ToolCallID != "tc_1" || result.ToolCallID != "tc_1" || diff.ToolCallID != "tc_1" {
		t.Fatalf("tool_call_id mismatch: %q %q %q", call.ToolCallID, result.ToolCallID, diff.ToolCallID)
	}
	if call.Name != "edit" || call.Title != "Edit main.go" {
		t.Fatalf("tool_call name/title = %q/%q", call.Name, call.Title)
	}
	if result.Status != "completed" {
		t.Fatalf("tool_result status = %q, want completed", result.Status)
	}
	if diff.Path != "main.go" || diff.NewText != "b" {
		t.Fatalf("diff = %+v", diff)
	}
}

func TestChatBackendGate(t *testing.T) {
	c := NewChatRuntime(nil)
	// Keep this deterministic on developer machines that have codex-acp installed:
	// the test needs a spawn failure before the nil store is ever reached.
	c.SetCommand(filepath.Join(t.TempDir(), "missing-acp"))
	if _, err := c.Start(context.Background(), LaunchSpec{BackendType: "codex-acp"}); err == nil {
		t.Fatal("codex-acp Start should error")
	}
}

// TestStartProtocolVersionMismatch verifies Start fails (not just warns) when
// the adapter negotiates an ACP protocol version outside the pinned range.
func TestStartProtocolVersionMismatch(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.Env = append(spec.Env, "FAKEACP_PROTO_VERSION=99")

	_, err := c.Start(context.Background(), spec)
	if err == nil {
		t.Fatal("Start should fail on incompatible protocol version")
	}
	if !errors.Is(err, ErrProtocolVersion) {
		t.Fatalf("err = %v, want ErrProtocolVersion", err)
	}
}

func TestStartClaudeInitializeExitReturnsSafeGuidance(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.Env = append(spec.Env, "FAKEACP_INIT_STDERR=EMFILE: too many open files at /private/account/token-secret")

	_, err := c.Start(context.Background(), spec)
	if err == nil {
		t.Fatal("Start should fail when the adapter exits during initialize")
	}
	message := err.Error()
	for _, want := range []string{"Claude initialize failed", "could not open required files"} {
		if !strings.Contains(message, want) {
			t.Fatalf("error = %q, want %q", message, want)
		}
	}
	for _, leaked := range []string{"transport closed", "token-secret", "/private/account"} {
		if strings.Contains(message, leaked) {
			t.Fatalf("error = %q, leaked %q", message, leaked)
		}
	}
	if _, lookupErr := c.lookup(spec.Agent.AgentID); !errors.Is(lookupErr, ErrNoHandle) {
		t.Fatalf("lookup after failed startup = %v, want ErrNoHandle", lookupErr)
	}
}

func TestResumeClaudeInitializeTimeoutIsBounded(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	c.startupCallTimeout = 50 * time.Millisecond
	spec.Env = append(spec.Env, "FAKEACP_INIT_HANG=1")

	started := time.Now()
	_, err := c.Resume(context.Background(), spec, "prior-session-id")
	if err == nil {
		t.Fatal("Resume should fail when initialize never answers")
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("Resume returned after %s, want bounded startup", elapsed)
	}
	message := err.Error()
	if !strings.Contains(message, "Claude initialize timed out") {
		t.Fatalf("error = %q, want Claude initialize timeout guidance", message)
	}
	if _, lookupErr := c.lookup(spec.Agent.AgentID); !errors.Is(lookupErr, ErrNoHandle) {
		t.Fatalf("lookup after failed resume = %v, want ErrNoHandle", lookupErr)
	}
}

// TestResumeSessionLoadAppliesMCP guards the BLOCKING finding that a successful
// session/load resume must still carry the freshly-minted MCP registration that
// Phase 5 messaging depends on — not only the session/new fallback path.
func TestResumeSessionLoadAppliesMCP(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	ctx := context.Background()

	dump := filepath.Join(t.TempDir(), "load_params.json")
	spec.Env = append(spec.Env, "FAKEACP_LOAD_DUMP="+dump)
	spec.HookToken = "tok-123"
	spec.MCPServers = []MCPServerSpec{{
		Name:    "chuck-messaging",
		Command: "/usr/bin/chuck",
		Args:    []string{"mcp-stdio", "--agent", spec.Agent.AgentID, "--token", "tok-123"},
		Env:     []string{"X=1"},
	}}
	spec.LastContextPct = 0.06
	spec.LastContext = &state.ContextCounts{ContextUsed: 12345, ContextSize: 200000}

	h, err := c.Resume(ctx, spec, "prior-session-id")
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	t.Cleanup(func() { c.Stop(ctx, h.AgentID) })

	// fakeacp's session/load succeeds → resumed via the load path.
	if h.SessionID != "fake-sess-loaded" {
		t.Fatalf("sessionID = %q, want fake-sess-loaded (load path)", h.SessionID)
	}
	// Resume restores the last-known percentage and exact pair together
	// (TS-02.R39).
	if st, err := c.store.ReadStatus(h.AgentID); err != nil || st.ContextPct != 0.06 ||
		st.ContextCounts == nil || *st.ContextCounts != *spec.LastContext {
		t.Fatalf("resumed status = %+v err %v, want restored 0.06 with 12345/200000", st, err)
	}

	raw, err := os.ReadFile(dump)
	if err != nil {
		t.Fatalf("read load-params dump (session/load not invoked?): %v", err)
	}
	var params struct {
		SessionID  string `json:"sessionId"`
		Cwd        string `json:"cwd"`
		MCPServers []struct {
			Name string `json:"name"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		t.Fatalf("unmarshal load params: %v\n%s", err, raw)
	}
	if params.SessionID != "prior-session-id" {
		t.Fatalf("load sessionId = %q, want prior-session-id", params.SessionID)
	}
	if len(params.MCPServers) != 1 || params.MCPServers[0].Name != "chuck-messaging" {
		t.Fatalf("load mcpServers = %+v, want the fresh messaging server", params.MCPServers)
	}
}

// Reproduction for the 2026-09-30 Claude model-switch finding: the pinned
// adapter restores the transcript's previous model on session/load. Chuck
// must explicitly apply the newly selected model after that load succeeds; the
// _meta option used to construct the resumed SDK query is not sufficient.
func TestResumeClaudeAppliesRequestedModelAfterSessionLoad(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	ctx := context.Background()
	configLog := filepath.Join(t.TempDir(), "config.ndjson")
	spec.ModelID = "opus"
	spec.Env = append(spec.Env, "FAKEACP_CONFIG_LOG="+configLog)

	h, err := c.Resume(ctx, spec, "prior-sonnet-session")
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	t.Cleanup(func() { c.Stop(ctx, h.AgentID) })

	raw, err := os.ReadFile(configLog)
	if err != nil {
		t.Fatalf("read config log (model setting not invoked?): %v", err)
	}
	var call struct {
		ConfigID string `json:"configId"`
		Value    string `json:"value"`
	}
	if err := json.Unmarshal([]byte(strings.Split(strings.TrimSpace(string(raw)), "\n")[0]), &call); err != nil {
		t.Fatalf("unmarshal config call: %v\n%s", err, raw)
	}
	if call.ConfigID != "model" || call.Value != "opus" {
		t.Fatalf("first config call = %+v, want configId=model value=opus", call)
	}
}

// Regression for the confirmed resume-history finding: ACP session/load does
// not return a new sessionId. The requested id remains authoritative, so an
// empty success result must be treated as ownership of that id — never mistaken
// for load failure and fallen through to session/new, which would abandon the
// provider conversation history (FS-01.R10, FS-03.R13, TS-04.R22, INV §11).
func TestResumeSuccessfulLoadWithoutSessionIDKeepsPriorSession(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	ctx := context.Background()
	newDump := filepath.Join(t.TempDir(), "new_params.json")
	spec.Env = append(spec.Env, "FAKEACP_LOAD_EMPTY=1", "FAKEACP_NEW_DUMP="+newDump)

	h, err := c.Resume(ctx, spec, "prior-session-id")
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	t.Cleanup(func() { c.Stop(ctx, h.AgentID) })

	if h.SessionID != "prior-session-id" {
		t.Fatalf("sessionID = %q, want loaded prior-session-id", h.SessionID)
	}
	if _, statErr := os.Stat(newDump); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("session/new was invoked after a successful load (stat err = %v); resume must keep the prior session", statErr)
	}
}

// Regression for BR-3: an adapter may restore provider-native context by
// replaying prior session/update frames during session/load. Those frames are
// conversation Chuck already holds, so waking a stopped agent must publish
// only the new prompt and its turn — never republish history as live activity
// that drags an open transcript through old work (FS-03.R3/R35, TS-04.R50,
// INV §1, INV §11).
func TestResumeSuppressesProviderHistoryReplay(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	history := recordHistory(c)
	ctx := context.Background()
	spec.Env = append(spec.Env, "FAKEACP_LOAD_HISTORY=3")

	var sinkMu sync.Mutex
	var published []Event
	c.SetEventSink(func(obs Observation) {
		ev := obs.Event
		sinkMu.Lock()
		published = append(published, ev)
		sinkMu.Unlock()
	})

	h, err := c.Resume(ctx, spec, "prior-session-id")
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	t.Cleanup(func() { c.Stop(ctx, h.AgentID) })

	// The resume boundary marker is the only thing a wake may publish before the
	// person's prompt is even accepted.
	sinkMu.Lock()
	afterResume := append([]Event{}, published...)
	sinkMu.Unlock()
	for _, ev := range afterResume {
		if ev.Type != EvSessionMeta {
			t.Fatalf("resume published %q before any prompt; provider history replay must not cross the runtime boundary", ev.Type)
		}
	}

	ch, unsub, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer unsub()
	if err := c.SendPrompt(ctx, h.AgentID, "what next?"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	evs := drainTurn(t, ch)
	if len(evs) == 0 || evs[len(evs)-1].Type != EvTurnEnd {
		t.Fatalf("wake turn = %+v, want it to end in turn_end", evs)
	}
	if evs[0].Type != EvUserPrompt {
		t.Fatalf("wake turn first event = %q, want the new user message", evs[0].Type)
	}
	// The provider still answers with its restored context: the turn runs
	// normally even though Chuck recorded none of the replay.
	var texts int
	for _, ev := range evs {
		if ev.Type == EvAssistantText {
			texts++
		}
	}
	if texts == 0 {
		t.Fatalf("wake turn produced no assistant text: %+v", evs)
	}

	for _, ev := range history() {
		if strings.Contains(string(ev.Data), "replayed answer") || strings.Contains(string(ev.Data), "history-tool-") {
			t.Fatalf("replayed history entered the transcript as %q: %s", ev.Type, ev.Data)
		}
	}
}

// TestChatEffortPostSessionApplied guards FS-09.A15/R40: for a claude-acp chat
// agent the resolved effort is delivered by a post-session
// `session/set_config_option` call carrying the adapter's option id and value.
func TestChatEffortPostSessionApplied(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	ctx := context.Background()

	dump := filepath.Join(t.TempDir(), "effort_params.json")
	spec.Effort = "high"
	spec.Env = append(spec.Env, "FAKEACP_EFFORT_DUMP="+dump)

	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(ctx, h.AgentID) })

	raw, err := os.ReadFile(dump)
	if err != nil {
		t.Fatalf("read effort dump (set_config_option not invoked?): %v", err)
	}
	var params struct {
		SessionID string `json:"sessionId"`
		ConfigID  string `json:"configId"`
		Value     string `json:"value"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		t.Fatalf("unmarshal effort params: %v\n%s", err, raw)
	}
	if params.SessionID != h.SessionID {
		t.Fatalf("effort sessionId = %q, want %q", params.SessionID, h.SessionID)
	}
	if params.ConfigID != "effort" || params.Value != "high" {
		t.Fatalf("effort params = %+v, want configId=effort value=high", params)
	}
}

func TestCodexSessionConfigurationIsOrderedAndFastIsApplied(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.BackendType = "codex-acp"
	spec.ModelID = "gpt-5.4-mini"
	spec.Effort = "high"
	spec.Fast = true
	logPath := filepath.Join(t.TempDir(), "config.ndjson")
	spec.Env = append(spec.Env, "FAKEACP_FAST_OPTION=fast-mode", "FAKEACP_CONFIG_LOG="+logPath)
	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })
	if !h.Fast {
		t.Fatal("fast mode was not reported as applied")
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var call struct {
			ConfigID string `json:"configId"`
		}
		if err := json.Unmarshal([]byte(line), &call); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, call.ConfigID)
	}
	if got := strings.Join(ids, ","); got != "model,reasoning_effort,fast-mode" {
		t.Fatalf("configuration order = %s", got)
	}
}

// configCallIDs is the configId of each logged session/set_config_option call.
func configCallIDs(t *testing.T, logPath string) []string {
	t.Helper()
	raw, err := os.ReadFile(logPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var call struct {
			ConfigID string `json:"configId"`
		}
		if err := json.Unmarshal([]byte(line), &call); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, call.ConfigID)
	}
	return ids
}

// TS-04.R121, FS-09.R90 — a peer advertising initial options receives model,
// effort and Fast on the setup request in that order. Values its response
// confirms need no post-session call; a skipped value still takes the bounded
// configure/readback path; a refused Fast keeps its normal-speed fallback; a
// peer without the advertisement gets no configOptions at all.
func TestInitialSessionOptionsSkipOnlyConfirmedValues(t *testing.T) {
	for _, tc := range []struct {
		name        string
		env         []string
		wantInitial string
		wantCalls   string
		wantFast    bool
	}{
		{"all confirmed", []string{"FAKEACP_INITIAL_OPTIONS=1"},
			`[{"configId":"model","value":"gpt-5.4-mini"},{"configId":"reasoning_effort","value":"high"},{"configId":"fast-mode","value":"on"}]`, "", true},
		{"skipped model is configured after setup", []string{"FAKEACP_INITIAL_OPTIONS=1", "FAKEACP_INITIAL_SKIP=model"},
			`[{"configId":"model","value":"gpt-5.4-mini"},{"configId":"reasoning_effort","value":"high"},{"configId":"fast-mode","value":"on"}]`, "model", true},
		{"refused fast falls back to normal speed", []string{"FAKEACP_INITIAL_OPTIONS=1", "FAKEACP_INITIAL_SKIP=fast-mode", "FAKEACP_CONFIG_REJECT_DATA={}"},
			`[{"configId":"model","value":"gpt-5.4-mini"},{"configId":"reasoning_effort","value":"high"},{"configId":"fast-mode","value":"on"}]`, "fast-mode", false},
		{"no advertisement", nil, "null", "model,reasoning_effort,fast-mode", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, spec := newChatTest(t, "stream_text")
			spec.BackendType = "codex-acp"
			spec.ModelID = "gpt-5.4-mini"
			spec.Effort = "high"
			spec.Fast = true
			dir := t.TempDir()
			initialLog, configLog := filepath.Join(dir, "initial.ndjson"), filepath.Join(dir, "config.ndjson")
			spec.Env = append(spec.Env, append([]string{"FAKEACP_FAST_OPTION=fast-mode",
				"FAKEACP_INITIAL_LOG=" + initialLog, "FAKEACP_CONFIG_LOG=" + configLog}, tc.env...)...)
			h, err := c.Start(context.Background(), spec)
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })
			raw, _ := os.ReadFile(initialLog)
			if got := strings.TrimSpace(string(raw)); got != tc.wantInitial {
				t.Fatalf("setup configOptions = %s, want %s", got, tc.wantInitial)
			}
			if got := strings.Join(configCallIDs(t, configLog), ","); got != tc.wantCalls {
				t.Fatalf("post-session configuration = %q, want %q", got, tc.wantCalls)
			}
			if h.Fast != tc.wantFast {
				t.Fatalf("fast applied = %v, want %v", h.Fast, tc.wantFast)
			}
		})
	}
}

// TS-04.R121 — native resume carries the same initial settings on session/load.
func TestInitialSessionOptionsOnResume(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.BackendType = "codex-acp"
	spec.ModelID = "gpt-5.4-mini"
	dir := t.TempDir()
	initialLog, configLog := filepath.Join(dir, "initial.ndjson"), filepath.Join(dir, "config.ndjson")
	spec.Env = append(spec.Env, "FAKEACP_INITIAL_OPTIONS=1", "FAKEACP_INITIAL_LOG="+initialLog, "FAKEACP_CONFIG_LOG="+configLog)
	h, err := c.Resume(context.Background(), spec, "prior-session-id")
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })
	raw, _ := os.ReadFile(initialLog)
	if got := strings.TrimSpace(string(raw)); got != `[{"configId":"model","value":"gpt-5.4-mini"}]` {
		t.Fatalf("session/load configOptions = %s", got)
	}
	if calls := configCallIDs(t, configLog); len(calls) != 0 {
		t.Fatalf("confirmed resume still configured %v", calls)
	}
}

// TS-04.R121 — a required model the peer skipped at setup and then refuses
// still fails before any prompt, exactly as without initial options.
func TestInitialSessionOptionsKeepRequiredModelFailClosed(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.ModelID = "claude-opus-5-5"
	spec.Env = append(spec.Env, "FAKEACP_INITIAL_OPTIONS=1", "FAKEACP_INITIAL_SKIP=model", `FAKEACP_MODEL_REJECT_DATA={"details":"secret_marker"}`)
	if _, err := c.Start(context.Background(), spec); !errors.Is(err, ErrSettingRejected) {
		t.Fatalf("Start error = %v, want ErrSettingRejected", err)
	}
}

func TestSetSessionConfigAppliesWithoutRestartingTheChatRuntime(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.BackendType = "codex-acp"
	spec.ModelID = "gpt-5.4-mini"
	logPath := filepath.Join(t.TempDir(), "config.ndjson")
	spec.Env = append(spec.Env, "FAKEACP_FAST_OPTION=fast-mode", "FAKEACP_CONFIG_LOG="+logPath)
	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })

	effort := "high"
	fast := true
	change, err := c.SetSessionConfig(context.Background(), h.AgentID, &effort, &fast)
	if err != nil {
		t.Fatalf("SetSessionConfig: %v", err)
	}
	if change.Effort != effort || !change.EffortApplied || !change.Fast || !change.FastApplied {
		t.Fatalf("applied settings = %+v; want effort high and fast on", change)
	}
	if current, err := c.store.ReadRunning(h.AgentID); err != nil || current.PID != h.Pid || current.SessionID != h.SessionID {
		t.Fatalf("running identity changed: %+v err=%v", current, err)
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var call struct {
			ConfigID string `json:"configId"`
		}
		if err := json.Unmarshal([]byte(line), &call); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, call.ConfigID)
	}
	if got := strings.Join(ids, ","); got != "model,reasoning_effort,fast-mode" {
		t.Fatalf("configuration calls = %s", got)
	}
}

// FS-09.A26, TS-04.R46/R47, INV §12 — applying the model rebuilds what the
// session offers, so the runtime must consult the option list the peer returned
// rather than the one it read before the model was set. Live-confirmed against
// claude-agent-acp 0.59.0: after setting the model, the effort and fast options
// disappear and a later call is refused with `Unknown config option`. Against
// the pre-fix runtime this passed silently, because the set-option response was
// discarded and the stale advertisement still listed effort.
func TestSessionConfigurationRereadsTheOptionListAfterAModelChange(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.BackendType = "codex-acp"
	spec.ModelID = "gpt-5.4-mini"
	spec.Effort = "high"
	spec.Env = append(spec.Env, "FAKEACP_MODEL_DROPS=reasoning_effort")

	_, err := c.Start(context.Background(), spec)
	if !errors.Is(err, ErrSettingUnavailable) {
		t.Fatalf("Start error = %v, want ErrSettingUnavailable once the model removes the effort option", err)
	}
	if _, err := c.store.ReadRunning(spec.Agent.AgentID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("running row = %v, want ErrNotFound: effort is fail-closed", err)
	}
}

// TS-04.R46, INV §1/§11 — an explicit empty configOptions array is the
// peer's rebuilt full set, not an omitted update. The next required setting
// must therefore be rejected as unavailable without sending another call.
func TestSessionConfigurationReplacesTheOptionListWithExplicitEmpty(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.BackendType = "codex-acp"
	spec.ModelID = "gpt-5.4-mini"
	spec.Effort = "high"
	logPath := filepath.Join(t.TempDir(), "config.log")
	spec.Env = append(spec.Env,
		"FAKEACP_CONFIG_LOG="+logPath,
		"FAKEACP_MODEL_DROPS=model,effort,reasoning_effort",
	)

	_, err := c.Start(context.Background(), spec)
	if !errors.Is(err, ErrSettingUnavailable) {
		t.Fatalf("Start error = %v, want ErrSettingUnavailable after the peer empties its option list", err)
	}
	raw, readErr := os.ReadFile(logPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if calls := strings.Count(strings.TrimSpace(string(raw)), "\n") + 1; calls != 1 {
		t.Fatalf("configuration calls = %d, want only the model call", calls)
	}
}

// FS-09.R79/A48, TS-04.R82 — Claude 0.85.1 refuses a model through a
// PreModelSwitch hook or its managed allow/deny lists as a bare `Internal
// error`. The launch is rejected with the provider's policy reason, sends one
// model call (no substitute), and reports nothing else from the payload.
func TestModelPolicyRefusalReportsTheProviderReason(t *testing.T) {
	for _, tc := range []struct {
		name, details, want string
	}{
		{"hook veto", "Model switch blocked by a PreModelSwitch hook: Opus is reserved for release work\n(policy ref req_secret_marker)",
			"a model-switch policy hook blocked it: Opus is reserved for release work (policy ref req_secret_marker)"},
		{"denied model", "Invalid value for config option model: claude-opus-5-5 req_secret_marker",
			"the provider's model policy does not allow it"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, spec := newChatTest(t, "stream_text")
			spec.ModelID = "claude-opus-5-5"
			logPath := filepath.Join(t.TempDir(), "config.log")
			data, _ := json.Marshal(map[string]string{"details": tc.details})
			spec.Env = append(spec.Env, "FAKEACP_MODEL_REJECT_DATA="+string(data), "FAKEACP_CONFIG_LOG="+logPath)

			_, err := c.Start(context.Background(), spec)
			if !errors.Is(err, ErrSettingRejected) || errors.Is(err, ErrProviderIncompatible) {
				t.Fatalf("Start error = %v, want a plain rejected setting", err)
			}
			msg := err.Error()
			if !strings.Contains(msg, `model "claude-opus-5-5": `+tc.want) {
				t.Fatalf("error %q missing reason %q", msg, tc.want)
			}
			if strings.Contains(msg, "Internal error") || (tc.name == "denied model" && strings.Contains(msg, "req_secret_marker")) {
				t.Fatalf("error %q leaks provider payload", msg)
			}
			raw, _ := os.ReadFile(logPath)
			if calls := strings.Count(strings.TrimSpace(string(raw)), "\n") + 1; calls != 1 {
				t.Fatalf("configuration calls = %d, want only the refused model call", calls)
			}
		})
	}
}

const claudeTooOldData = `API Error: 400 {"type":"error","error":{"type":"invalid_request_error","message":"Claude Code 2.1.257 does not support this model; version 2.1.280 or newer is required. Run 'claude update', or update the Claude desktop app, then try again.","details":{"error_code":"claude_code_version_too_old"}},"request_id":"req_secret_marker"}`

// TS-04.R9/R76, FS-09.R77, INV §8 — the Claude adapter reports a model its
// Claude Code is too old for as a bare `Internal error`, with the provider's
// message only in the error data. The launch names both versions and the
// repair for the selected source, is typed as an incompatibility, and does not
// echo the rest of the provider payload.
func TestModelRejectionReportsAnOutdatedSelectedClaude(t *testing.T) {
	data, _ := json.Marshal(map[string]string{"details": claudeTooOldData})
	for _, tc := range []struct {
		source, exe string
		want        []string
	}{
		{source: "backend", exe: "/opt/tools/claude", want: []string{"update the Claude Code at /opt/tools/claude"}},
		{source: "detected", exe: "/Users/me/.local/bin/claude", want: []string{"update the Claude Code at /Users/me/.local/bin/claude"}},
	} {
		c, spec := newChatTest(t, "stream_text")
		spec.ModelID = "claude-opus-5-5"
		spec.ProviderSource, spec.ProviderExecutable = tc.source, tc.exe
		spec.Env = append(spec.Env, "FAKEACP_MODEL_REJECT_DATA="+string(data))

		_, err := c.Start(context.Background(), spec)
		if !errors.Is(err, ErrSettingRejected) || !errors.Is(err, ErrProviderIncompatible) {
			t.Fatalf("%s: Start error = %v, want a rejected, incompatible provider", tc.source, err)
		}
		msg := err.Error()
		for _, want := range append(tc.want, "Claude Code is 2.1.257", "Claude Code 2.1.280 or newer") {
			if !strings.Contains(msg, want) {
				t.Errorf("%s: error %q missing %q", tc.source, msg, want)
			}
		}
		for _, leaked := range []string{"req_secret_marker", "Internal error", "desktop app"} {
			if strings.Contains(msg, leaked) {
				t.Errorf("%s: error %q leaks %q", tc.source, msg, leaked)
			}
		}
	}
}

// FS-09.R70/A47, TS-04.R76 — a recognized provider incompatibility on
// session/load fails the resume instead of silently starting a fresh session.
func TestResumeProviderIncompatibilityDoesNotReplaceTheSession(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	newDump := filepath.Join(t.TempDir(), "new_params.json")
	data, _ := json.Marshal(map[string]string{"details": claudeTooOldData})
	spec.Env = append(spec.Env, "FAKEACP_LOAD_REJECT_DATA="+string(data), "FAKEACP_NEW_DUMP="+newDump)
	spec.ProviderSource = "backend"
	spec.ProviderExecutable = "/opt/tools/claude"

	_, err := c.Resume(context.Background(), spec, "prior-session-id")
	if !errors.Is(err, ErrProviderIncompatible) {
		t.Fatalf("Resume error = %v, want ErrProviderIncompatible", err)
	}
	// The selected source travels with the typed error (TS-04.R76).
	var tooOld *ProviderTooOldError
	if !errors.As(err, &tooOld) || tooOld.Source != "backend" || !strings.Contains(err.Error(), "update the Claude Code at /opt/tools/claude") {
		t.Fatalf("Resume error = %v, want the selected path and its repair", err)
	}
	if _, statErr := os.Stat(newDump); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("session/new replaced the conversation after a provider incompatibility")
	}
}

func TestResumeLoadRefusalIsBoundToAdapter(t *testing.T) {
	for _, kind := range backend.Types() {
		t.Run(kind, func(t *testing.T) {
			c, spec := newChatTest(t, "stream_text")
			spec.BackendType = kind
			if kind == "claude-acp" {
				spec.ProviderSource = "bundled"
			}
			newDump := filepath.Join(t.TempDir(), "new.json")
			spec.Env = append(spec.Env, "FAKEACP_NEW_DUMP="+newDump, "FAKEACP_ANTIGRAVITY=1",
				`FAKEACP_LOAD_REJECT_DATA={"details":"error: unknown option '--initialize-fields=settings'"}`)

			handle, err := c.Resume(t.Context(), spec, "prior-session-id")
			if handle != nil || err == nil {
				t.Fatalf("refused Load returned handle %v and error %v", handle, err)
			}
			if kind == "claude-acp" {
				var tooOld *ProviderTooOldError
				if !errors.As(err, &tooOld) || tooOld.Source != "bundled" {
					t.Fatalf("Load error = %v, want bundled Claude incompatibility", err)
				}
			} else {
				var refusal *startupRefusal
				if errors.Is(err, ErrProviderIncompatible) || !errors.As(err, &refusal) ||
					!strings.Contains(err.Error(), "refused session/load") || strings.Contains(err.Error(), "initialize-fields") {
					t.Fatalf("Load error = %v, want safe session/load refusal for %s", err, kind)
				}
			}
			if _, err := os.Stat(newDump); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("refused Load unexpectedly sent New: %v", err)
			}
		})
	}
}

func TestResumeLoadTransportFailureKeepsStartupGuidance(t *testing.T) {
	for _, tc := range []struct{ name, env, want string }{
		{"timeout", "FAKEACP_LOAD_HANG=1", "Claude session/load timed out"},
		{"exit", "FAKEACP_LOAD_EXIT=1", "Claude session/load failed: the adapter exited before responding; run `chuck auth claude`"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, spec := newChatTest(t, "stream_text")
			const sessionID = "prior-session-id"
			loadDump := filepath.Join(t.TempDir(), "load.json")
			spec.Env = append(spec.Env, tc.env, "FAKEACP_LOAD_DUMP="+loadDump)

			var err error
			if tc.name == "timeout" {
				// Initialize with the normal budget, then shorten only the Load call.
				as, _, prepareErr := c.prepareChatProcess(t.Context(), &spec, contextReading{}, true)
				if prepareErr != nil {
					t.Fatalf("prepare chat: %v", prepareErr)
				}
				t.Cleanup(as.shutdown)
				loadCtx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
				defer cancel()
				_, _, err = c.openLoadedChat(loadCtx, as, spec, sessionID)
			} else {
				_, err = c.Resume(t.Context(), spec, sessionID)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load error = %v, want guidance containing %q", err, tc.want)
			}
			raw, err := os.ReadFile(loadDump)
			if err != nil {
				t.Fatalf("read peer Load receipt: %v", err)
			}
			var request struct {
				SessionID string `json:"sessionId"`
			}
			if err := json.Unmarshal(raw, &request); err != nil || request.SessionID != sessionID {
				t.Fatalf("peer Load receipt = %s, error = %v, want session %q", raw, err, sessionID)
			}
		})
	}
}

// TS-06.R37, TS-04.R76 — Claude ACP 0.115.1 refuses a selected Claude Code
// older than 2.1.328 at session setup (claude-cli.js outdatedCliError). The
// start is a typed incompatibility naming the evidenced minimum and the
// selected source's repair, without the executable path or provider text.
func TestOutdatedClaudeExecutableIsIncompatible(t *testing.T) {
	const adapterMessage = "The Claude Code that CLAUDE_CODE_EXECUTABLE names (/Users/me/old/claude) is too old: it cannot take a session's MCP servers and settings over stdin. Update it to 2.1.328 or newer, or unset CLAUDE_CODE_EXECUTABLE to use the Claude Code that comes with the adapter."
	for _, tc := range []struct {
		name, details, have string
	}{
		{"mcp over stdin", "This Claude Code (version 2.1.323) is too old to read MCP servers over stdin, update it", "2.1.323"},
		{"settings over stdin", "error: unknown option '--initialize-fields=settings'", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, spec := newChatTest(t, "stream_text")
			data, _ := json.Marshal(map[string]string{"details": tc.details})
			spec.ProviderSource, spec.ProviderExecutable = "detected", "/Users/me/old/claude"
			spec.Env = append(spec.Env, "FAKEACP_NEW_REJECT_DATA="+string(data), "FAKEACP_REJECT_MESSAGE="+adapterMessage)

			_, err := c.Start(context.Background(), spec)
			var tooOld *ProviderTooOldError
			if !errors.As(err, &tooOld) || !errors.Is(err, ErrProviderIncompatible) {
				t.Fatalf("Start error = %v, want a typed provider incompatibility", err)
			}
			if tooOld.Need != "2.1.328" || tooOld.Have != tc.have || tooOld.Source != "detected" {
				t.Fatalf("incompatibility = %+v", tooOld)
			}
			msg := err.Error()
			if !strings.Contains(msg, "Claude Code 2.1.328 or newer") || !strings.Contains(msg, "update the Claude Code at /Users/me/old/claude") {
				t.Fatalf("error %q lacks the minimum or the source repair", msg)
			}
			for _, leaked := range []string{"stdin", "initialize-fields", "CLAUDE_CODE_EXECUTABLE"} {
				if strings.Contains(msg, leaked) {
					t.Errorf("error %q leaks %q", msg, leaked)
				}
			}
		})
	}
}

func TestCodexAppServerStartupFailureRequiresExplicitEvidence(t *testing.T) {
	const explicit = "error: unrecognized subcommand 'app-server'"
	const generic = "failed to start app-server: private failure detail"
	for _, tc := range []struct {
		name         string
		stderr       string
		incompatible bool
	}{
		{"explicit", explicit, true},
		{"generic", generic, false},
	} {
		check := func(t *testing.T, err error) {
			t.Helper()
			var unavailable *CodexAppServerUnavailableError
			if errors.As(err, &unavailable) != tc.incompatible || errors.Is(err, ErrProviderIncompatible) != tc.incompatible {
				t.Fatalf("initialize error = %v, want incompatibility = %t", err, tc.incompatible)
			}
			if err == nil || strings.Contains(err.Error(), tc.stderr) || strings.Contains(err.Error(), "private failure detail") {
				t.Fatalf("unexpected initialize diagnostic: %v", err)
			}
			if unavailable != nil {
				if unavailable.Source != "backend" || !strings.Contains(err.Error(), "Update Codex") {
					t.Fatalf("incompatibility source = %q, error = %v", unavailable.Source, err)
				}
			} else if !strings.Contains(err.Error(), "adapter exited before responding") {
				t.Fatalf("initialize error = %v, want generic adapter exit guidance", err)
			}
		}
		t.Run(tc.name+"/EOF", func(t *testing.T) {
			c, spec := newChatTestWithCommand(t, "", "/bin/sh")
			spec.BackendType, spec.ProviderSource = "codex-acp", "backend"
			// Consume initialize before closing stdout so its write succeeds.
			// Stderr can still be active when the transport observes EOF.
			c.SetCommand("/bin/sh", "-c", `IFS= read -r frame || exit 2; exec 1>&-; printf '%s\n' "$1" >&2; exit 1`, "fixture", tc.stderr)
			_, err := c.Resume(t.Context(), spec, "previous-codex-session")
			check(t, err)
		})
		t.Run(tc.name+"/broken_pipe", func(t *testing.T) {
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = writer.Close() })
			if err := reader.Close(); err != nil {
				t.Fatal(err)
			}
			// With the read end closed and no transport read loop, initialize
			// must see EPIPE before it can observe stdout EOF.
			if _, err := writer.Write([]byte("probe")); !errors.Is(err, syscall.EPIPE) {
				t.Fatalf("fixture write = %v, want EPIPE", err)
			}
			as := &agentState{
				cmd:           &exec.Cmd{},
				stderr:        newRingBuffer(16 * 1024),
				stderrDone:    make(chan struct{}),
				transport:     NewTransport(writer, nil, nil),
				startupPolicy: chatStartupPolicyFor("codex-acp"),
			}
			as.drainStderr(strings.NewReader(tc.stderr))
			c := &ChatRuntime{}
			spec := LaunchSpec{BackendType: "codex-acp", ProviderSource: "backend"}
			check(t, c.initializeChat(t.Context(), as, &spec))
		})
	}
}

// INV §8 — unrecognized provider data on a rejected setting is not surfaced.
func TestModelRejectionWithUnrecognizedDataStaysGeneric(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.ModelID = "claude-opus-5-5"
	spec.Env = append(spec.Env, `FAKEACP_MODEL_REJECT_DATA={"details":"secret_marker"}`)

	_, err := c.Start(context.Background(), spec)
	if !errors.Is(err, ErrSettingRejected) || strings.Contains(err.Error(), "secret_marker") {
		t.Fatalf("Start error = %v, want a generic ErrSettingRejected", err)
	}
}

// TS-04.R85, R12, INV §8 — a live-process prompt failure keeps the transcript
// safe and logs one correlated diagnostic naming agent, backend, operation, RPC
// code and data key names, without the raw data or prompt text.
func TestPromptFailureLogsBoundedDiagnostic(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	c, spec := newChatTest(t, "stream_text")
	spec.Generation = "g"
	spec.Env = append(spec.Env, `FAKEACP_PROMPT_REJECT_DATA={"details":"secret_marker","errorKind":"prompt_marker"}`, "FAKEACP_PROMPT_REJECT_MESSAGE=Internal error: prompt_marker")
	quotaMu, quotaCalls := recordQuotaSettlement(c)
	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	ch, unsub, _ := c.Subscribe(h.AgentID)
	defer unsub()
	if _, err := c.store.InsertMessage(state.Message{
		FromAgent: "a_sender", FromAddress: "reviewer@test", FromName: "Nova",
		ToAgent: h.AgentID, Subject: "Review", Body: "Please review.", Wake: true,
	}); err != nil {
		t.Fatal(err)
	}

	if err := c.SendPrompt(context.Background(), h.AgentID, "prompt_marker"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	// The mail was supplied inline with this prompt, so its receipt is at stake.
	var notice NoticeData
	if err := json.Unmarshal(waitForEvent(t, ch, EvNotice).Data, &notice); err != nil {
		t.Fatal(err)
	}
	if m := notice.Mail; m == nil || m.StartsTurn == nil || *m.StartsTurn {
		t.Fatalf("mail notice = %+v, want mail accompanying a prompt", notice)
	}
	var ed ErrorData
	_ = json.Unmarshal(waitForEvent(t, ch, EvError).Data, &ed)
	if ed.Message != "Internal error: prompt_marker" || ed.Fatal {
		t.Fatalf("transcript error = %+v, want the non-fatal peer message only", ed)
	}
	// FS-03.A92: status, the turn row, quota settlement and the inline-mail
	// receipt all agree with this one emitted turn end.
	end := waitForEvent(t, ch, EvTurnEnd)
	waitTurnSettled(t, c, h.AgentID)
	outcome, data, err := DecodeTurnEnd(end)
	if err != nil || outcome != TurnFailed || data.StopReason != "error" || data.ProcessEnded {
		t.Fatalf("turn end = %v %+v err=%v, want failed", outcome, data, err)
	}
	if status, _ := c.store.ReadStatus(h.AgentID); status.State != "error" || status.Detail != "turn failed" {
		t.Fatalf("status = %q/%q, want error/turn failed", status.State, status.Detail)
	}
	if row, err := c.store.ReadConversationTurn(h.AgentID, "g"); err != nil || row.TurnID != end.TurnID || row.State != "ended" || row.Outcome != "failed" {
		t.Fatalf("turn row = %+v err=%v, want %s ended failed", row, err, end.TurnID)
	}
	quotaMu.Lock()
	if len(*quotaCalls) != 1 || (*quotaCalls)[0].turnID != end.TurnID || (*quotaCalls)[0].successful || (*quotaCalls)[0].quota != nil {
		t.Errorf("quota settlement = %+v, want one unsuccessful non-quota settlement for %s", *quotaCalls, end.TurnID)
	}
	quotaMu.Unlock()
	if unread, err := c.store.UnreadCount(h.AgentID); err != nil || unread != 1 {
		t.Fatalf("unread after the failed turn = %d, %v; want the inline mail still unread", unread, err)
	}

	line := logs.String()
	for _, want := range []string{"provider prompt failed", "agent=a_test01", "backend=claude-acp",
		"operation=session/prompt", "rpc_code=-32603", "data_keys=\"[details errorKind]\""} {
		if !strings.Contains(line, want) {
			t.Fatalf("diagnostic %q missing %q", line, want)
		}
	}
	if strings.Contains(line, "secret_marker") || strings.Contains(line, "prompt_marker") {
		t.Fatalf("diagnostic leaked provider data or prompt text: %q", line)
	}
}

// TS-04.R85, PERR-3 — a terminal failure carried by a successful prompt result
// logs exactly one correlated diagnostic with safe typed fields, never the
// provider's failure text or the prompt.
func TestTerminalResultFailureLogsBoundedDiagnostic(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	failure := `{"id":"turn-429:error","revision":2,"category":"limit","severity":"error","title":"secret_marker","actions":["retry"]}`
	c, h, ch, _ := startQuotaTestAgent(t, "stream_text", "FAKEACP_FAILURE_RESULT="+failure)
	if err := c.SendPrompt(context.Background(), h.AgentID, "prompt_marker"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	drainTurn(t, ch)

	line := logs.String()
	if n := strings.Count(line, "provider turn failed"); n != 1 {
		t.Fatalf("diagnostics = %d in %q; want one", n, line)
	}
	for _, want := range []string{"agent=a_test01", "backend=", "turn=t_000000000001", "operation=session/prompt",
		"failure_id=turn-429:error", "revision=2", "category=limit", "severity=error", "quota=false"} {
		if !strings.Contains(line, want) {
			t.Fatalf("diagnostic %q missing %q", line, want)
		}
	}
	if strings.Contains(line, "secret_marker") || strings.Contains(line, "prompt_marker") {
		t.Fatalf("diagnostic leaked provider text or prompt: %q", line)
	}
}

// FS-09.A27, INV §12 — a peer that answers success while its own rebuilt option
// list reports a different effective value has ignored the setting. That is the
// exact silent failure BR-1 shipped for Codex model delivery, so the RPC
// envelope alone must not be accepted as proof the setting took.
func TestSessionConfigurationRejectsAnAcceptedButIgnoredSetting(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.BackendType = "codex-acp"
	spec.ModelID = "gpt-5.4-mini"
	spec.Env = append(spec.Env, "FAKEACP_IGNORE_OPTION=model")

	_, err := c.Start(context.Background(), spec)
	if !errors.Is(err, ErrSettingIgnored) {
		t.Fatalf("Start error = %v, want ErrSettingIgnored when the peer reports another model", err)
	}
}

// FS-09.R46, INV §12 — the Claude adapter answers a full model id with the alias
// row that resolves to it. That listed row stands in for an unlisted request;
// a listed request reported as another row, or another backend, stays ignored.
func TestClaudeModelAliasRowHonorsAFullModelID(t *testing.T) {
	for _, tc := range []struct {
		backend, model string
		wantIgnored    bool
	}{
		{"claude-acp", "claude-opus-5-5", false},
		{"claude-acp", "default", true},
		{"codex-acp", "claude-opus-5-5", true},
	} {
		c, spec := newChatTest(t, "stream_text")
		spec.BackendType, spec.ModelID = tc.backend, tc.model
		spec.Env = append(spec.Env, "FAKEACP_MODEL_ALIAS=opus")

		_, err := c.Start(context.Background(), spec)
		if got := errors.Is(err, ErrSettingIgnored); got != tc.wantIgnored || (!tc.wantIgnored && err != nil) {
			t.Fatalf("%s %s: Start error = %v, want ignored=%v", tc.backend, tc.model, err, tc.wantIgnored)
		}
	}
}

// FS-09.A24, FS-03.A29 — a launch requesting fast mode on a session that does
// not advertise it still starts, records fast mode off, and records that the
// session never offered it so the chat header can say so (FS-03.R46) instead of
// showing an ordinary off toggle.
func TestFastModeRequestedButNotAdvertisedRunsNormallyAndRecordsUnavailable(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.Fast = true // no FAKEACP_FAST_OPTION: the session advertises no fast option

	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })
	if h.Fast {
		t.Fatal("fast mode reported as applied though the session never advertised it")
	}
	running, err := c.store.ReadRunning(h.AgentID)
	if err != nil {
		t.Fatalf("ReadRunning: %v", err)
	}
	if running.FastAvailable {
		t.Fatal("running row claims fast mode is available on a session that did not advertise it")
	}
}

// FS-09.A24 — the same launch against a session that does advertise the option
// applies it and records the advertisement, so the header renders a live toggle.
func TestFastModeAdvertisedIsAppliedAndRecordedAvailable(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.Fast = true
	spec.Env = append(spec.Env, "FAKEACP_FAST_OPTION=fast")

	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })
	if !h.Fast {
		t.Fatal("fast mode was advertised but not applied")
	}
	running, err := c.store.ReadRunning(h.AgentID)
	if err != nil {
		t.Fatalf("ReadRunning: %v", err)
	}
	if !running.FastAvailable {
		t.Fatal("running row does not record the session's fast-mode advertisement")
	}
}

// INV §22, TS-04.R54 (CODEX-FAST-1) — a slow-turn report must be able to tell
// whether fast mode was sent and what the adapter read back for that turn: an
// explicit match, a contradicting value, or no value at all. The readback is
// adapter evidence only, so it is logged as such and never as the served tier.
func TestTurnLogsFastModeSentAndAdapterReadback(t *testing.T) {
	for _, tc := range []struct{ name, env, readback string }{
		{"confirmed", "", "on"},
		{"contradicted", "FAKEACP_IGNORE_OPTION=fast-mode", "off"},
		{"unreported", "FAKEACP_UNREPORTED_OPTION=fast-mode", "unreported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			prev := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(prev) })

			c, spec := newChatTest(t, "stream_text")
			spec.BackendType = "codex-acp"
			spec.ModelID = "gpt-5.4-mini"
			spec.Fast = true
			spec.Env = append(spec.Env, "FAKEACP_FAST_OPTION=fast-mode")
			if tc.env != "" {
				spec.Env = append(spec.Env, tc.env)
			}
			h, err := c.Start(context.Background(), spec)
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })
			ch, unsub, _ := c.Subscribe(h.AgentID)
			defer unsub()
			if err := c.SendPrompt(context.Background(), h.AgentID, "hello"); err != nil {
				t.Fatalf("SendPrompt: %v", err)
			}
			waitForEvent(t, ch, EvTurnEnd)

			out := logs.String()
			want := "sent=on adapter_readback=" + tc.readback
			for _, msg := range []string{"fast mode", "turn fast mode"} {
				if !strings.Contains(out, `msg="runtime: `+msg) {
					t.Fatalf("no %q log line in:\n%s", msg, out)
				}
			}
			turnLine := ""
			for _, line := range strings.Split(out, "\n") {
				if strings.Contains(line, `msg="runtime: turn fast mode"`) {
					turnLine = line
				}
			}
			if !strings.Contains(turnLine, want) || !strings.Contains(turnLine, "turn=") {
				t.Fatalf("turn line = %q, want it to carry the turn and %q", turnLine, want)
			}
			if !strings.Contains(out, "path=session_start "+want) {
				t.Fatalf("session-start line does not carry %q:\n%s", want, out)
			}

			// The live toggle reports through the same line, with its own path.
			fast := true
			_, _ = c.SetSessionConfig(context.Background(), h.AgentID, nil, &fast)
			if !strings.Contains(logs.String(), "path=live "+want) {
				t.Fatalf("live toggle line does not carry %q:\n%s", want, logs.String())
			}
			if tc.name != "confirmed" {
				return
			}
			// A live change to off is what the next turn reports as sent.
			fast = false
			if _, err := c.SetSessionConfig(context.Background(), h.AgentID, nil, &fast); err != nil {
				t.Fatalf("SetSessionConfig off: %v", err)
			}
			logs.Reset()
			if err := c.SendPrompt(context.Background(), h.AgentID, "again"); err != nil {
				t.Fatalf("SendPrompt: %v", err)
			}
			waitForEvent(t, ch, EvTurnEnd)
			if !strings.Contains(logs.String(), "sent=off adapter_readback=off") {
				t.Fatalf("second turn does not report the live off:\n%s", logs.String())
			}
		})
	}
}

// FS-03.A28/A30, INV §15 — a combined live change applies its settings one at a
// time, so a fast-mode failure after a successful effort must still report the
// effort that really applied. Reporting the whole request as a no-op left the
// provider running the new effort while every durable record kept the old one.
func TestSetSessionConfigReportsTheSettingsThatAppliedBeforeAFailure(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.BackendType = "codex-acp"
	spec.ModelID = "gpt-5.4-mini"
	spec.Env = append(spec.Env, "FAKEACP_FAST_OPTION=fast-mode", "FAKEACP_IGNORE_OPTION=fast-mode")

	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })

	effort, fast := "high", true
	change, err := c.SetSessionConfig(context.Background(), h.AgentID, &effort, &fast)
	if err == nil {
		t.Fatal("SetSessionConfig should fail when the provider ignores fast mode")
	}
	if !change.EffortApplied || change.Effort != "high" {
		t.Fatalf("change = %+v; the effort that reached the provider must still be reported", change)
	}
	if change.FastApplied {
		t.Fatalf("change = %+v; fast mode must not be reported as applied", change)
	}
	if !change.FastAvailable {
		t.Fatalf("change = %+v; the option is still advertised, so the header must keep its live toggle", change)
	}
}

// ASRC-1, TS-03.R37, INV §5 — a provider that streams a frame before answering
// a live setting must not stall the reader. Holding the agent lock across the
// call blocked the frame's dispatch, so the reply was never read and the change
// failed at its deadline while the turn froze.
func TestSetSessionConfigDoesNotStallTheReaderOnAFrameBeforeTheReply(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.BackendType = "codex-acp"
	spec.ModelID = "gpt-5.4-mini"
	spec.Env = append(spec.Env, "FAKEACP_FAST_OPTION=fast-mode", "FAKEACP_CONFIG_CHUNK_FIRST=1")
	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	effort, fast := "high", true
	change, err := c.SetSessionConfig(ctx, h.AgentID, &effort, &fast)
	if err != nil {
		t.Fatalf("SetSessionConfig: %v", err)
	}
	if !change.EffortApplied || !change.FastApplied || !change.Fast || !change.FastAvailable {
		t.Fatalf("change = %+v; want both settings confirmed", change)
	}
}

// ASRC-1, TS-03.R37 — a reply that never arrives is unconfirmed, not a
// rejection: the provider may already run the new value. The call is bounded
// even for a caller without a deadline and releases the agent for other work.
func TestSetSessionConfigReportsAMissingReplyAsUnconfirmed(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.Env = append(spec.Env, "FAKEACP_CONFIG_NO_REPLY=1")
	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })
	defer func(d time.Duration) { sessionConfigTimeout = d }(sessionConfigTimeout)
	sessionConfigTimeout = 200 * time.Millisecond

	effort := "high"
	change, err := c.SetSessionConfig(context.Background(), h.AgentID, &effort, nil)
	if !errors.Is(err, ErrSettingUnconfirmed) || errors.Is(err, ErrSettingRejected) {
		t.Fatalf("SetSessionConfig error = %v, want ErrSettingUnconfirmed only", err)
	}
	// A live session keeps the Stop and Resume repair (STARTUP-CONFIG-ERROR-1).
	if !strings.Contains(err.Error(), "Stop and Resume") {
		t.Fatalf("SetSessionConfig error = %q, want the Stop and Resume repair", err)
	}
	if change.EffortApplied {
		t.Fatalf("change = %+v; an unconfirmed effort is not reported as applied", change)
	}
	if ok, err := c.Cancel(context.Background(), h.AgentID); err != nil || ok {
		t.Fatalf("Cancel on an idle agent = %v, %v; the agent must stay controllable", ok, err)
	}
}

// FS-03.A29, TS-03.R37 — the live path keeps fast mode fail-open: an
// unadvertised speed tier resolves to off rather than erroring, and reports that
// it is unavailable so the header explains why the toggle did not move.
func TestSetSessionConfigResolvesUnavailableFastModeToOff(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	h, err := c.Start(context.Background(), spec) // no fast option advertised
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })

	fast := true
	change, err := c.SetSessionConfig(context.Background(), h.AgentID, nil, &fast)
	if err != nil {
		t.Fatalf("SetSessionConfig: %v", err)
	}
	if change.Fast || !change.FastApplied || change.FastAvailable {
		t.Fatalf("change = %+v; want fast resolved to off and reported unavailable", change)
	}
}

// TS-03.R37 — effort stays fail-closed on the live path and names the reason the
// route maps to its own envelope code.
func TestSetSessionConfigRejectsAnUnavailableEffort(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.Env = append(spec.Env, "FAKEACP_MISSING_OPTION=effort")
	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })

	effort := "high"
	change, err := c.SetSessionConfig(context.Background(), h.AgentID, &effort, nil)
	if !errors.Is(err, ErrSettingUnavailable) {
		t.Fatalf("SetSessionConfig error = %v, want ErrSettingUnavailable", err)
	}
	if change.EffortApplied {
		t.Fatalf("change = %+v; nothing reached the provider", change)
	}
}

// TestChatEffortPostSessionFailureLeavesNoAgent guards FS-09.A15's teardown
// clause: a rejected post-session effort option fails the launch and registers
// no running agent (the option precedes WriteRunning, so nothing survives).
func TestChatEffortPostSessionFailureLeavesNoAgent(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	ctx := context.Background()

	spec.Effort = "high"
	spec.Env = append(spec.Env, "FAKEACP_EFFORT_FAIL=1")

	if _, err := c.Start(ctx, spec); err == nil {
		t.Fatal("Start should fail when the effort option is rejected")
	}
	if _, err := c.store.ReadRunning(spec.Agent.AgentID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("running row after failed effort = %v, want ErrNotFound (no agent registered)", err)
	}
}

func TestStartActivationInjectsInlineMailTurn(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	dump := filepath.Join(t.TempDir(), "prompt.json")
	spec.Env = append(spec.Env, "FAKEACP_PROMPT_DUMP="+dump)
	ctx := context.Background()

	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(ctx, h.AgentID) })
	ch, unsub, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer unsub()
	if _, err := c.store.InsertMessage(state.Message{
		FromAgent: "a_sender", FromAddress: "reviewer@test", FromName: "Nova",
		ToAgent: h.AgentID, Subject: "Review", Body: "Please review the durable result.",
	}); err != nil {
		t.Fatal(err)
	}
	started, err := c.StartActivation(ctx, h.AgentID, "mail", func(turnID string) error {
		return c.store.BeginConversationTurn(h.AgentID, turnID, state.TurnOrigin{})
	})
	if err != nil || !started {
		t.Fatalf("StartActivation = %v, %v; want started", started, err)
	}
	if budget, err := c.store.CurrentTurnBudget(h.AgentID, 15); err != nil || budget.TurnID != "t_000000000001" || budget.Inbound != 1 || budget.Remaining != 14 {
		t.Fatalf("turn budget after inline mail = %+v err=%v, want one inbound charge", budget, err)
	}
	events := drainTurn(t, ch)
	if unread, err := c.store.UnreadCount(h.AgentID); err != nil || unread != 0 {
		t.Fatalf("unread after confirmed inline receipt = %d, %v; want 0", unread, err)
	}
	// FS-06.R38 — the recipient transcript names the mail that caused the turn.
	var notice NoticeData
	for _, ev := range events {
		if ev.Type == EvNotice {
			if err := json.Unmarshal(ev.Data, &notice); err != nil {
				t.Fatal(err)
			}
		}
	}
	if notice.Title != "Mail from Nova" || notice.Description != "Nova: Review" || strings.Contains(notice.Description, "durable result") {
		t.Fatalf("mail notice = %+v, want sender and subject without body", notice)
	}
	// FS-06.R45 — the notice keeps a display-only copy of exactly what the turn received.
	if m := notice.Mail; m == nil || m.Direction != "received" || m.StartsTurn == nil || !*m.StartsTurn || len(m.Messages) != 1 ||
		m.Messages[0].Body != "Please review the durable result." || m.Messages[0].FromName != "Nova" ||
		m.Messages[0].FromAddress != "reviewer@test" || !m.Messages[0].Wake || m.Messages[0].MessageID == "" || m.Truncated {
		t.Fatalf("mail detail = %+v, want the received message", notice.Mail)
	}

	raw, err := os.ReadFile(dump)
	if err != nil {
		t.Fatalf("read prompt dump: %v", err)
	}
	if !strings.Contains(string(raw), "Please review the durable result.") || strings.Contains(string(raw), "Call the check_messages") {
		t.Fatalf("nudge prompt = %s, want inline peer mail without a mandatory mailbox fetch", raw)
	}
	final, err := c.store.ReadStatus(h.AgentID)
	if err != nil {
		t.Fatalf("ReadStatus final: %v", err)
	}
	if final.State != "idle" {
		t.Fatalf("final status = %+v, want idle", final)
	}
}

// FS-06.R30/R33, TS-01.R33 — a waking opportunity is only ever created by waking
// mail, so once its waking source is consumed the opportunity is stale even when
// deferred mail is still unread. Gating on "any inline mail" started a provider
// turn purely to deliver an FYI that deliberately asked not to wake anyone. The
// deferred row must survive for the next turn that genuinely exists, and the
// in-memory turn gate must be released.
func TestStartActivationRetiresDeferredOnlyMailOpportunity(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	dump := filepath.Join(t.TempDir(), "prompt.json")
	spec.Env = append(spec.Env, "FAKEACP_PROMPT_DUMP="+dump)
	ctx := context.Background()

	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(ctx, h.AgentID) })
	ch, unsub, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer unsub()
	if _, err := c.store.InsertMessageWithWake(state.Message{
		FromAgent: "a_sender", FromAddress: "reviewer@test", FromName: "Nova",
		ToAgent: h.AgentID, Subject: "FYI", Body: "Deferred background note.",
	}, false); err != nil {
		t.Fatal(err)
	}
	started, err := c.StartActivation(ctx, h.AgentID, "mail", func(turnID string) error {
		return c.store.BeginConversationTurn(h.AgentID, turnID, state.TurnOrigin{})
	})
	if err != nil || started {
		t.Fatalf("StartActivation with deferred-only mail = %v, %v; want no turn", started, err)
	}
	if _, err := os.ReadFile(dump); err == nil {
		t.Fatal("a provider prompt was sent for deferred-only mail")
	}
	if unread, err := c.store.UnreadCount(h.AgentID); err != nil || unread != 1 {
		t.Fatalf("unread after retired opportunity = %d, %v; want the deferred row retained", unread, err)
	}

	// The turn gate is released, so genuine waking mail still starts a turn and
	// carries the retained deferred row with it.
	if _, err := c.store.InsertMessage(state.Message{
		FromAgent: "a_sender", FromAddress: "reviewer@test", FromName: "Nova",
		ToAgent: h.AgentID, Subject: "Review", Body: "Please review the durable result.",
	}); err != nil {
		t.Fatal(err)
	}
	started, err = c.StartActivation(ctx, h.AgentID, "mail", func(turnID string) error {
		return c.store.BeginConversationTurn(h.AgentID, turnID, state.TurnOrigin{})
	})
	if err != nil || !started {
		t.Fatalf("StartActivation after waking mail = %v, %v; want started (turn gate leaked)", started, err)
	}
	_ = drainTurn(t, ch)
	raw, err := os.ReadFile(dump)
	if err != nil {
		t.Fatalf("read prompt dump: %v", err)
	}
	if !strings.Contains(string(raw), "Please review the durable result.") || !strings.Contains(string(raw), "Deferred background note.") {
		t.Fatalf("waking prompt = %s, want both the waking message and the retained deferred row", raw)
	}
}

// Shutdown must not let the server exit before the transcript records its
// clean close; otherwise the next start shows a false history-gap notice.
func TestStopAllWaitsForCleanTranscriptClose(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	c.StopAll(context.Background())
	select {
	case <-as.persistenceDone:
	default:
		t.Fatal("StopAll returned before the transcript close was recorded")
	}
	as.mu.Lock()
	closed := as.journalClosed
	as.mu.Unlock()
	if !closed {
		t.Fatal("journal not closed")
	}
}

type blockedCloseWriter struct {
	recordingWriter
	closing chan struct{}
	release chan struct{}
}

func (w *blockedCloseWriter) Close() error {
	close(w.closing)
	<-w.release
	return nil
}

func TestStopCannotReportSuccessWhileJournalIsClosing(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	writer := &blockedCloseWriter{closing: make(chan struct{}), release: make(chan struct{})}
	c.SetPersistence(t.TempDir(), func(string, string, *SessionMetaData) (TranscriptWriter, error) {
		return writer, nil
	}, &removalIndexer{})
	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		close(writer.release)
		select {
		case <-as.persistenceDone:
		case <-time.After(StopGrace):
			t.Error("transcript did not close after release")
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), StopGrace)
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- c.Stop(ctx, h.AgentID) }()
	select {
	case <-writer.closing:
	case <-ctx.Done():
		t.Fatal("stop did not begin closing the transcript")
	}
	cancel()
	if err := <-stopped; !errors.Is(err, ErrStopJournalPending) || !errors.Is(err, context.Canceled) {
		t.Fatalf("stop with journal still closing = %v, want pending journal cancellation", err)
	}
}

// A cleanup stop claims the runtime without changing its idle/error status, so
// StartActivation must honor the same stopping gate as every other turn path:
// waking mail cannot run a turn on a runtime being removed (TS-10.R19).
func TestStartActivationRefusesStoppingRuntime(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	dump := filepath.Join(t.TempDir(), "prompt.json")
	spec.Env = append(spec.Env, "FAKEACP_PROMPT_DUMP="+dump)
	ctx := context.Background()

	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(ctx, h.AgentID) })
	if _, err := c.store.InsertMessage(state.Message{
		FromAgent: "a_sender", FromAddress: "reviewer@test", FromName: "Nova",
		ToAgent: h.AgentID, Subject: "Review", Body: "Please review the durable result.",
	}); err != nil {
		t.Fatal(err)
	}
	if !c.claimIdleStop(h.AgentID, "") {
		t.Fatal("idle runtime did not admit cleanup stop")
	}
	called := false
	started, err := c.StartActivation(ctx, h.AgentID, "mail", func(string) error {
		called = true
		return nil
	})
	if err != nil || started || called {
		t.Fatalf("StartActivation on stopping runtime = %v, %v (before called %v); want refused", started, err, called)
	}
	if _, err := os.ReadFile(dump); err == nil {
		t.Fatal("a provider prompt was sent to a stopping runtime")
	}
}

// TS-01.R46, INV §5 — a mail wake whose waking message was already read never
// reaches the provider. Its turn row must not read as a provider refusal, or a
// later recomposition (a permission resolved outside a turn) shows the healthy
// agent as errored.
func TestStaleMailWakeComposesIdle(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.Generation = "g"
	ctx := context.Background()
	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(ctx, h.AgentID) })
	started, err := c.StartActivation(ctx, h.AgentID, "mail", func(turnID string) error {
		return c.store.BeginConversationTurn(h.AgentID, turnID, state.TurnOrigin{Generation: "g"})
	})
	if err != nil || started {
		t.Fatalf("stale mail wake = %v, %v; want not started", started, err)
	}
	turn, err := c.store.ReadConversationTurn(h.AgentID, "g")
	if err != nil {
		t.Fatal(err)
	}
	if got := state.ComposeChatStatus(state.ChatProcessLive, turn, false); got != "idle" {
		t.Fatalf("stale wake turn %q/%q composes to %q, want idle", turn.State, turn.Outcome, got)
	}
}

// TS-01.R21 / INV §15 — the ordinary busy turn state commits before the provider
// frame. StartActivation used to discard the status write's error and prompt the
// model anyway, so a store failure left durable and UI state `idle` while the
// mail turn was running. The failure must surface, send nothing, and release the
// in-memory turn gate — the caller's already-committed attempted boundary is what
// keeps mail from being replayed.
func TestStartActivationStatusWriteFailureSendsNoPrompt(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	log := filepath.Join(t.TempDir(), "prompts.log")
	spec.Env = append(spec.Env, "FAKEACP_PROMPT_LOG="+log)
	ctx := context.Background()

	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(ctx, h.AgentID) })
	if _, err := c.store.InsertMessage(state.Message{
		FromAgent: "a_sender", FromAddress: "reviewer@test", FromName: "Nova",
		ToAgent: h.AgentID, Body: "status-boundary mail",
	}); err != nil {
		t.Fatal(err)
	}

	// Fail status writes only; reads keep working, so the activation reaches the
	// write instead of being turned away by the idle gate above it.
	if _, err := c.store.DB().Exec(`
CREATE TRIGGER inject_status_write_failure BEFORE INSERT ON status
BEGIN SELECT RAISE(ABORT, 'injected status write failure'); END`); err != nil {
		t.Fatalf("install status trigger: %v", err)
	}

	before := 0
	started, err := c.StartActivation(ctx, h.AgentID, "mail", func(turnID string) error {
		before++
		return c.store.BeginConversationTurn(h.AgentID, turnID, state.TurnOrigin{})
	})
	if started || err == nil {
		t.Fatalf("StartActivation = %v, %v; want not started with the status error surfaced", started, err)
	}
	if before != 1 {
		t.Fatalf("attempt boundary ran %d times, want exactly once", before)
	}

	// No provider frame may have been written for the failed activation.
	if raw, rerr := os.ReadFile(log); rerr == nil && len(raw) > 0 {
		t.Fatalf("provider prompt sent despite status write failure: %s", raw)
	}

	// The in-memory turn gate must be free again, otherwise the agent is wedged
	// for the rest of its life over a transient store failure.
	if _, err := c.store.DB().Exec(`DROP TRIGGER inject_status_write_failure`); err != nil {
		t.Fatalf("drop status trigger: %v", err)
	}
	started, err = c.StartActivation(ctx, h.AgentID, "mail", func(turnID string) error {
		return c.store.BeginConversationTurn(h.AgentID, turnID, state.TurnOrigin{})
	})
	if err != nil || !started {
		t.Fatalf("StartActivation after recovery = %v, %v; want started (turn gate leaked)", started, err)
	}
}

// TS-10.R5 / FS-16.R26 (INV §2) — the instruction and status a host-owned turn
// carries come from the kind's row in the code-owned registry, not from a literal
// at the call site and never from the caller. A kind with no row cannot start, so
// an unregistered kind fails loudly instead of prompting the model with mail's
// instruction, and it leaves the turn gate free for the real turn behind it.
func TestStartActivationRefusesAKindWithNoRegisteredContract(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	dump := filepath.Join(t.TempDir(), "prompt.json")
	spec.Env = append(spec.Env, "FAKEACP_PROMPT_DUMP="+dump)
	ctx := context.Background()

	h, err := c.Start(ctx, spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(ctx, h.AgentID) })
	if _, err := c.store.InsertMessage(state.Message{
		FromAgent: "a_sender", FromAddress: "reviewer@test", FromName: "Nova",
		ToAgent: h.AgentID, Body: "registered-kind mail",
	}); err != nil {
		t.Fatal(err)
	}

	called := false
	started, err := c.StartActivation(ctx, h.AgentID, "not-a-registered-kind", func(string) error {
		called = true
		return nil
	})
	if started || err == nil {
		t.Fatalf("StartActivation for an unregistered kind = %v, %v; want a refusal", started, err)
	}
	if called {
		t.Fatal("an unregistered kind ran its pre-side-effect callback")
	}
	if _, statErr := os.Stat(dump); statErr == nil {
		t.Fatal("an unregistered kind sent a provider prompt")
	}

	// The gate is untouched, so mail still activates behind the refusal and gets
	// its own registered instruction.
	ch, unsub, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer unsub()
	started, err = c.StartActivation(ctx, h.AgentID, "mail", func(turnID string) error {
		return c.store.BeginConversationTurn(h.AgentID, turnID, state.TurnOrigin{})
	})
	if err != nil || !started {
		t.Fatalf("StartActivation after the refusal = %v, %v; want started (turn gate leaked)", started, err)
	}
	_ = drainTurn(t, ch)

	mail, ok := LookupActivationKind("mail")
	if !ok {
		t.Fatal("mail has no registered activation contract")
	}
	raw, err := os.ReadFile(dump)
	if err != nil {
		t.Fatalf("read prompt dump: %v", err)
	}
	if !strings.Contains(string(raw), mail.Instruction) {
		t.Fatalf("prompt = %s, want the registered instruction %q", raw, mail.Instruction)
	}

	// FS-16.R26 — dependent work has its own row. An agent told to check its
	// messages would do exactly that and never find its task, so the two kinds
	// must not share an instruction or a status.
	dependency, ok := LookupActivationKind("dependency")
	if !ok {
		t.Fatal("dependency has no registered activation contract")
	}
	if dependency.Instruction == mail.Instruction || dependency.StatusDetail == mail.StatusDetail {
		t.Fatalf("dependency inherited mail's contract: %+v", dependency)
	}
	// FS-16.R60: its prompt is the inline assignment, never a fixed lookup.
	if dependency.Instruction != "" {
		t.Fatalf("dependency instruction = %q, want none: the task turn preparer supplies the assignment",
			dependency.Instruction)
	}
}

// TS-10.R64 / FS-16.A43: the task binds before the provider sees the prompt,
// so an immediate tool callback finds a confirmed execution; a refused binding
// sends nothing and leaves the turn not started.
func TestTaskTurnConfirmsBeforeProviderAndRefusalSendsNothing(t *testing.T) {
	for _, refuse := range []bool{false, true} {
		t.Run(fmt.Sprintf("refuse=%v", refuse), func(t *testing.T) {
			c, spec := newChatTest(t, "stream_text")
			spec.Generation = "g"
			ctx := context.Background()
			dump := filepath.Join(t.TempDir(), "prompt.json")
			spec.Env = append(spec.Env, "FAKEACP_PROMPT_DUMP="+dump)
			var gotGeneration, gotTurn string
			confirmed := false
			c.SetTaskTurnPreparer(func(_, generation, turnID string, launched bool) (TaskTurn, error) {
				gotGeneration, gotTurn = generation, turnID
				return TaskTurn{Prompt: "assigned text", Confirm: func() error {
					if _, err := os.Stat(dump); !os.IsNotExist(err) {
						t.Errorf("provider saw the prompt before confirmation: %v", err)
					}
					confirmed = true
					if refuse {
						return errors.New("stale attempt")
					}
					return nil
				}}, nil
			})
			h, err := c.Start(ctx, spec)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { c.Stop(ctx, h.AgentID) })
			act, err := c.store.EnsurePendingDependencyActivation(h.AgentID, "tk_confirm")
			if err != nil {
				t.Fatal(err)
			}
			token, ok, err := c.store.ClaimActivation(state.ActivationKindDependency, act.ActivationID)
			if err != nil || !ok {
				t.Fatalf("claim activation = %v %v", ok, err)
			}
			var claimed string
			started, err := c.StartActivation(ctx, h.AgentID, state.ActivationKindDependency, func(turnID string) error {
				claimed = turnID
				_, err := c.store.AttemptActivation(state.ActivationKindDependency, act.ActivationID, token, turnID, "g")
				return err
			})
			if !confirmed || gotGeneration != "g" || gotTurn == "" || gotTurn != claimed {
				t.Fatalf("confirm=%v generation=%q turn=%q claimed=%q started=%v err=%v", confirmed, gotGeneration, gotTurn, claimed, started, err)
			}
			if refuse {
				if started || err == nil {
					t.Fatalf("refused binding = %v, %v; want not started with its error", started, err)
				}
				time.Sleep(100 * time.Millisecond)
				if _, statErr := os.Stat(dump); !os.IsNotExist(statErr) {
					t.Fatalf("a refused binding reached the provider: %v", statErr)
				}
				return
			}
			if !started || err != nil {
				t.Fatalf("activation = %v, %v", started, err)
			}
			var raw []byte
			for deadline := time.Now().Add(5 * time.Second); len(raw) == 0 && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
				raw, _ = os.ReadFile(dump)
			}
			if !strings.Contains(string(raw), `"assigned text"`) {
				t.Fatalf("provider prompt = %s, want the prepared assignment", raw)
			}
		})
	}
}

// TS-10.R64 / INV §24: a dependency activation with no installed preparer
// refuses its turn rather than sending an assignment nobody built or bound.
func TestDependencyActivationWithoutPreparerSendsNothing(t *testing.T) {
	c, spec := newChatTest(t, "stream_text")
	spec.Generation = "g"
	ctx := context.Background()
	dump := filepath.Join(t.TempDir(), "prompt.json")
	spec.Env = append(spec.Env, "FAKEACP_PROMPT_DUMP="+dump)
	if _, err := c.Start(ctx, spec); err != nil {
		t.Fatal(err)
	}
	started, err := c.StartActivation(ctx, spec.Agent.AgentID, state.ActivationKindDependency, func(string) error { return nil })
	if started || !errors.Is(err, errNoTaskPreparer) {
		t.Fatalf("activation = %v, %v; want refused for no preparer", started, err)
	}
	if _, statErr := os.Stat(dump); !os.IsNotExist(statErr) {
		t.Fatalf("a prompt reached the provider: %v", statErr)
	}
}
