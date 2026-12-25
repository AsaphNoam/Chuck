package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/hooks"
	persistindex "github.com/AsaphNoam/Chuck/internal/index"
	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/runtime/terminal"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// switchTestServer launches a server wired to the fake ACP CLI (chat) and the
// "cat" PTY command (terminal), with a real project/role, and returns the live
// httptest server.
func switchTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	fake := buildFakeACP(t)
	t.Setenv("FAKEACP_SCENARIO", "stream_text")

	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(fake)
	// Harmless PTY process that must OUTLIVE the request under test: launchArgv
	// appends spec.ExtraArgs (claude's `--settings <path>`) to the fixture command,
	// and a bare `cat` given a readable file argument prints it and exits within
	// milliseconds — the exit watcher then deletes the running row, so assertions
	// on that row raced the watcher and failed on loaded CI runners. `sh -c 'exec
	// cat'` swallows the extra args as positional parameters and leaves cat reading
	// the PTY, so the agent stays live for the whole test.
	srv.terminal.SetCommand("/bin/sh", "-c", "exec cat")
	srv.terminal.SetInitialIdleDelay(10 * time.Millisecond)
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}
	ts := httptest.NewServer(srv.routes())
	t.Cleanup(ts.Close)
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })
	return srv, ts
}

func runningSessionID(t *testing.T, srv *Server, id string) string {
	t.Helper()
	r, err := srv.stateStore.ReadRunning(id)
	if err != nil {
		t.Fatalf("ReadRunning(%s): %v", id, err)
	}
	return r.SessionID
}

func waitForStatus(t *testing.T, srv *Server, id, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st, err := srv.stateStore.ReadStatus(id)
		if err == nil && st.State == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st, err := srv.stateStore.ReadStatus(id); err == nil {
		t.Fatalf("status = %q, want %q", st.State, want)
	}
	t.Fatalf("status %q not reached", want)
}

// Same-backend model swap keeps the agent_id and the persisted transcript while
// the runtime continues under a fresh native session (techspec §5.1, F7).
func TestSwitchRuntimeModelSwapSameBackend(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	first := runningSessionID(t, srv, id)

	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"model": "opus"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("switch status = %d: %s", resp.StatusCode, body)
	}
	var sr switchRuntimeResponse
	if err := json.Unmarshal(body, &sr); err != nil {
		t.Fatalf("switch body: %v", err)
	}
	if sr.AgentID != id {
		t.Fatalf("agent_id changed: %s != %s", sr.AgentID, id)
	}
	if sr.Model != "opus" || sr.Backend != "claude" || sr.Interface != "chat" {
		t.Fatalf("identity not as expected: %+v", sr)
	}
	if sr.HistoryHandoff != "native_resume" {
		t.Fatalf("history_handoff = %q, want native_resume", sr.HistoryHandoff)
	}
	// Identity row persisted the new model; a fresh native session is running.
	if a, _ := srv.stateStore.ReadAgent(id); a.Model != "opus" {
		t.Fatalf("identity model = %q, want opus", a.Model)
	}
	if second := runningSessionID(t, srv, id); second == "" || second == first {
		t.Fatalf("expected a new session_id (was %q, now %q)", first, second)
	}
}

// TS-01.R16 (INV §4/§5) — a runtime switch takes the same exclusive lifecycle
// claim as resume and stop, so a stop (and, by the same claim, a mail wake or
// explicit resume) landing inside the switch's stop→resume window loses the claim
// and returns 409 instead of tearing down the switch's freshly minted registration.
// Before the claim, acquireSwitch excluded only a second switch and acquireAgentStart
// was a counting lease, so the transient switch window was wakeable and a racing
// transition could revoke the winner's token/MCP/hook-settings (the §4 drift the
// wake-on-message claim targeted, reachable through switch).
func TestSwitchTakesLifecycleClaim(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	// Make the target resume stall so the switch is provably mid-flight while the
	// concurrent stop lands.
	srv.registry.Chat().SetCommand(slowACP(t, "1", 0))

	type result struct {
		status int
		body   string
	}
	switched := make(chan result, 1)
	go func() {
		resp, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"model": "opus"})
		switched <- result{resp.StatusCode, string(body)}
	}()
	waitLifecycleClaim(t, srv, id)

	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/stop", nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("stop during switch = %d, want 409: %s", resp.StatusCode, body)
	}

	got := <-switched
	if got.status != http.StatusOK {
		t.Fatalf("switch status = %d, want 200: %s", got.status, got.body)
	}
	waitRunning(t, srv, id, true)
	srv.hookMu.Lock()
	token := srv.hookTokens[id]
	_, mcpOK := srv.registrations[id]
	srv.hookMu.Unlock()
	if token == "" || !mcpOK {
		t.Fatalf("switch registration torn down by the racing stop: token=%q mcp=%v", token, mcpOK)
	}
	settingsPath := filepath.Join(hooks.Dir(srv.configStore.Home()), "agents", id+".json")
	if _, err := os.Stat(settingsPath); err != nil {
		t.Fatalf("hook-settings file removed by the racing stop: %v", err)
	}
}

// chat → terminal interface swap on the same agent: the terminal runtime takes
// over, records its tty/driver in the running row, and status goes hook-driven
// (techspec §5.2). The transcript/identity survive the swap.
func TestSwitchRuntimeChatToTerminal(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"interface": "terminal"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("switch status = %d: %s", resp.StatusCode, body)
	}
	var sr switchRuntimeResponse
	json.Unmarshal(body, &sr)
	if sr.Interface != "terminal" {
		t.Fatalf("interface = %q, want terminal", sr.Interface)
	}
	run, err := srv.stateStore.ReadRunning(id)
	if err != nil {
		t.Fatalf("ReadRunning: %v", err)
	}
	if run.Interface != "terminal" || run.Driver != "xterm" || run.TTY == "" {
		t.Fatalf("running row not terminal/xterm/tty: %+v", run)
	}
	if a, _ := srv.stateStore.ReadAgent(id); a.Interface != "terminal" {
		t.Fatalf("identity interface = %q, want terminal", a.Interface)
	}
}

// Backend swap starts a fresh native session, injects a primer, records a
// backend_switch marker, and keeps the same Chuck agent/archive log
// (techspec §5.3, §8.1).
func TestSwitchRuntimeBackendSwapUsesPrimer(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/prompt", map[string]string{"text": "say hello"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("prompt status = %d: %s", resp.StatusCode, body)
	}
	waitForStatus(t, srv, id, "idle")

	summarized := false
	srv.primerSummarizer = func(_ context.Context, req primerSummaryRequest) (string, error) {
		summarized = true
		if req.Target != "codex/gpt-5.5" || req.Backend != "codex-acp" || req.Model != "gpt-5.5" {
			t.Fatalf("summary target = %+v", req)
		}
		return "Earlier assistant helped with setup.", nil
	}

	resp, body = post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"backend": "codex", "model": "gpt-5.5"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("switch status = %d: %s", resp.StatusCode, body)
	}
	var sr switchRuntimeResponse
	if err := json.Unmarshal(body, &sr); err != nil {
		t.Fatalf("switch body: %v", err)
	}
	if sr.AgentID != id || sr.Backend != "codex" || sr.Model != "gpt-5.5" || sr.HistoryHandoff != "primer" {
		t.Fatalf("unexpected switch response: %+v", sr)
	}
	if summarized {
		t.Fatal("summarizer should not be called when only the last tail turns exist")
	}
	if a, _ := srv.stateStore.ReadAgent(id); a.Backend != "codex" || a.Model != "gpt-5.5" {
		t.Fatalf("identity not switched: %+v", a)
	}
	events, err := transcript.ReadFile(srv.configStore.Home(), id, transcript.ReadOptions{IncludeMeta: true})
	if err != nil {
		t.Fatalf("read transcript: %v", err)
	}
	if !hasBackendSwitchMarker(events, "claude/sonnet", "codex/gpt-5.5") {
		t.Fatalf("missing backend_switch marker in transcript: %+v", events)
	}

	resp, body = post(t, ts.URL+"/api/sessions/"+id+"/prompt", map[string]string{"text": "continue"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("post-switch prompt status = %d: %s", resp.StatusCode, body)
	}
	waitForStatus(t, srv, id, "idle")
	assertUniqueIncreasingSeqs(t, srv, id)

	// ASRD-1: the reverse handoff followed by a first prompt keeps one sequence space.
	resp, body = post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"backend": "claude", "model": "sonnet"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reverse switch status = %d: %s", resp.StatusCode, body)
	}
	resp, body = post(t, ts.URL+"/api/sessions/"+id+"/prompt", map[string]string{"text": "and back"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("post-reverse prompt status = %d: %s", resp.StatusCode, body)
	}
	waitForStatus(t, srv, id, "idle")
	assertUniqueIncreasingSeqs(t, srv, id)
}

// assertUniqueIncreasingSeqs pins TS-02.R8's monotonic identity in the durable
// log: every sequenced record is unique and in increasing file order.
func assertUniqueIncreasingSeqs(t *testing.T, srv *Server, id string) {
	t.Helper()
	events, err := transcript.ReadFile(srv.configStore.Home(), id, transcript.ReadOptions{})
	if err != nil {
		t.Fatalf("read transcript: %v", err)
	}
	var last int64
	for _, ev := range events {
		if ev.Seq <= last {
			t.Fatalf("seq %d (%s) after %d: durable sequences must be unique and increasing", ev.Seq, ev.Type, last)
		}
		last = ev.Seq
	}
}

// FS-01.A8: unverified history delivery is refused before stopping the source.
func TestSwitchRejectsUnverifiedHistoryPrimer(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	before := runningSessionID(t, srv, id)

	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"backend": "opencode", "model": "sonnet-4-5"})
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("switch status = %d: %s", resp.StatusCode, body)
	}
	if a, _ := srv.stateStore.ReadAgent(id); a.Backend != "claude" || a.Model != "sonnet" {
		t.Fatalf("refused switch changed identity: %+v", a)
	}
	events, err := transcript.ReadFile(srv.configStore.Home(), id, transcript.ReadOptions{IncludeMeta: true})
	if err != nil {
		t.Fatalf("read transcript: %v", err)
	}
	if hasBackendSwitchMarker(events, "claude/sonnet", "opencode/sonnet-4-5") || runningSessionID(t, srv, id) != before {
		t.Fatal("refused switch changed native history")
	}
}

// Regression (review fix): the backend-swap history primer belongs to the new
// native context — it must NOT bake into the frozen
// sessions.system_prompt snapshot, and two successive primer switches must not
// stack primers (each primes from the clean pre-primer base). Before the fix,
// switch.go overwrote spec.SystemPrompt with the primer, which flowed to
// UpsertSessionMeta (system_prompt=excluded) and permanently reframed the frozen
// snapshot; the next switch then read the already-primed prompt as its base.
func TestSwitchRuntimePrimerKeepsFrozenSystemPrompt(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	// The frozen snapshot at launch is joinSystemPrompt(project.ContextPrompt="",
	// role "impl".SystemPrompt="be helpful", project-resources instruction): it leads
	// with the role persona and carries the shared-resources instruction (FS-11.R3).
	original, err := srv.stateStore.ReadSession(id)
	if err != nil {
		t.Fatalf("ReadSession(original): %v", err)
	}
	if !strings.HasPrefix(original.SystemPrompt, "be helpful") ||
		!strings.Contains(original.SystemPrompt, "Shared project resources:") {
		t.Fatalf("unexpected original system_prompt: %q", original.SystemPrompt)
	}

	const primerMark = "Chuck backend-switch history primer."

	// Switch #1: claude → codex is a cross-backend swap → primer path.
	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"backend": "codex", "model": "gpt-5.5"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("switch#1 status = %d: %s", resp.StatusCode, body)
	}
	var sr switchRuntimeResponse
	if err := json.Unmarshal(body, &sr); err != nil {
		t.Fatalf("switch#1 body: %v", err)
	}
	if sr.HistoryHandoff != "primer" {
		t.Fatalf("switch#1 history_handoff = %q, want primer", sr.HistoryHandoff)
	}

	// The persisted (frozen) snapshot must be unchanged — no primer text.
	afterFirst, err := srv.stateStore.ReadSession(id)
	if err != nil {
		t.Fatalf("ReadSession(after#1): %v", err)
	}
	if afterFirst.SystemPrompt != original.SystemPrompt {
		t.Fatalf("frozen system_prompt mutated after primer switch:\n got: %q\nwant: %q", afterFirst.SystemPrompt, original.SystemPrompt)
	}
	if strings.Contains(afterFirst.SystemPrompt, primerMark) {
		t.Fatalf("primer text leaked into frozen system_prompt: %q", afterFirst.SystemPrompt)
	}

	// Switch #2: codex → claude is again cross-backend → primer path. If the frozen
	// snapshot had absorbed the first primer, this switch would prime primer-on-
	// primer; with the fix it primes from the clean base and the snapshot stays clean.
	resp, body = post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"backend": "claude", "model": "sonnet"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("switch#2 status = %d: %s", resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, &sr); err != nil {
		t.Fatalf("switch#2 body: %v", err)
	}
	if sr.HistoryHandoff != "primer" {
		t.Fatalf("switch#2 history_handoff = %q, want primer", sr.HistoryHandoff)
	}

	afterSecond, err := srv.stateStore.ReadSession(id)
	if err != nil {
		t.Fatalf("ReadSession(after#2): %v", err)
	}
	if afterSecond.SystemPrompt != original.SystemPrompt {
		t.Fatalf("frozen system_prompt mutated after second primer switch:\n got: %q\nwant: %q", afterSecond.SystemPrompt, original.SystemPrompt)
	}
	if strings.Contains(afterSecond.SystemPrompt, primerMark) {
		t.Fatalf("primer text leaked into frozen system_prompt after two switches: %q", afterSecond.SystemPrompt)
	}
	// And the primer is never stacked: the base a switch primes from is the frozen
	// snapshot, so it can carry at most one primer marker — never two.
	if n := strings.Count(afterSecond.SystemPrompt, primerMark); n != 0 {
		t.Fatalf("primer marker count in frozen snapshot = %d, want 0", n)
	}
}

// Regression (review fix): a chat→terminal switch must leave the TARGET's hook
// settings file present and the TARGET's MCP token usable after the 200 — the
// old-artifact cleanup must run before the target spec is composed, not after.
func TestSwitchRuntimeKeepsTargetRegistration(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"interface": "terminal"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("switch status = %d: %s", resp.StatusCode, body)
	}

	// The per-agent hook settings file the terminal CLI is pointed at must exist
	// (terminal agents launch with `--settings <path>`; deleting it breaks hooks).
	settingsPath := filepath.Join(srv.configStore.Home(), "hooks", "agents", id+".json")
	if _, err := os.Stat(settingsPath); err != nil {
		t.Fatalf("target hook settings file missing after switch: %v", err)
	}

	// The MCP token written into the target's config file must still authenticate
	// (the cleanup must not have revoked the freshly-registered token).
	token := readMessagingToken(t, srv, id)
	if got, ok := srv.messaging.Lookup(token); !ok || got != id {
		t.Fatalf("target MCP token not usable: lookup(%q) = (%q, %v), want (%q, true)", token, got, ok, id)
	}
}

// Regression (review fix): an agent CRASH (unsolicited process exit) must tear
// down its registration artifacts, not just registry ownership. Before the fix
// only registry.forget ran on the crash path, so the hook token + MCP session +
// on-disk mcp/hook files leaked — leaving a spoofable messaging identity a
// lingering child could still send/check as.
func TestCrashTearsDownAgentRegistration(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	token := readMessagingToken(t, srv, id)
	if got, ok := srv.messaging.Lookup(token); !ok || got != id {
		t.Fatalf("precondition: token should resolve to %s, got (%q,%v)", id, got, ok)
	}
	mcpPath := filepath.Join(srv.configStore.Home(), "mcp", id+".mcp.json")
	hookPath := filepath.Join(srv.configStore.Home(), "hooks", "agents", id+".json")
	if _, err := os.Stat(mcpPath); err != nil {
		t.Fatalf("precondition mcp file: %v", err)
	}
	if _, err := os.Stat(hookPath); err != nil {
		t.Fatalf("precondition hook file: %v", err)
	}

	run, err := srv.stateStore.ReadRunning(id)
	if err != nil || run.PID <= 0 {
		t.Fatalf("ReadRunning for pid: %+v err=%v", run, err)
	}

	// Simulate a crash: hard-kill the agent process outside stop/switch.
	if err := syscall.Kill(run.PID, syscall.SIGKILL); err != nil {
		t.Fatalf("kill agent pid %d: %v", run.PID, err)
	}

	// The crash exit path (onExit → teardownAgentRegistration) must revoke the
	// token and remove the on-disk artifacts.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, ok := srv.messaging.Lookup(token)
		_, mcpErr := os.Stat(mcpPath)
		_, hookErr := os.Stat(hookPath)
		if !ok && os.IsNotExist(mcpErr) && os.IsNotExist(hookErr) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_, ok := srv.messaging.Lookup(token)
	_, mcpErr := os.Stat(mcpPath)
	_, hookErr := os.Stat(hookPath)
	t.Fatalf("registration not torn down after crash: tokenResolves=%v mcpStat=%v hookStat=%v", ok, mcpErr, hookErr)
}

// TS-01.R16 / TS-04.R7 (INV §4/§5) — a delayed crash callback for launch N
// must not tear down the agent-keyed registration owned by live launch N+1.
// The held claim models N+1's resume window; before the fix the old callback
// ignored that claim and immediately removed N+1's hook token, MCP identity, and
// hook-settings file.
func TestStaleCrashKeepsResumedRegistration(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	currentGeneration := srv.registry.Generation(id)
	if currentGeneration == "" {
		t.Fatal("precondition: live launch has no generation")
	}
	token := readMessagingToken(t, srv, id)
	mcpPath := filepath.Join(srv.configStore.Home(), "mcp", id+".mcp.json")
	hookPath := filepath.Join(srv.configStore.Home(), "hooks", "agents", id+".json")

	if !srv.claimLifecycle(id) {
		t.Fatal("precondition: could not hold resume lifecycle claim")
	}
	exited := make(chan struct{})
	go func() {
		srv.handleAgentExit(id, "g_stale", "process_exit", runtime.TurnUnknown)
		close(exited)
	}()
	select {
	case <-exited:
		t.Fatal("stale crash teardown did not wait for the resume lifecycle claim")
	case <-time.After(50 * time.Millisecond):
	}
	srv.releaseLifecycle(id)
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("stale crash teardown did not finish after lifecycle release")
	}

	if got := srv.registry.Generation(id); got != currentGeneration {
		t.Fatalf("live generation changed: got %q, want %q", got, currentGeneration)
	}
	if got, ok := srv.messaging.Lookup(token); !ok || got != id {
		t.Fatalf("resumed MCP token was revoked: lookup(%q) = (%q, %v)", token, got, ok)
	}
	if _, err := os.Stat(mcpPath); err != nil {
		t.Fatalf("resumed MCP file removed: %v", err)
	}
	if _, err := os.Stat(hookPath); err != nil {
		t.Fatalf("resumed hook settings removed: %v", err)
	}
}

// readMessagingToken extracts the X-Chuck-Token from the agent's persisted
// MCP config file.
func readMessagingToken(t *testing.T, srv *Server, id string) string {
	t.Helper()
	path := filepath.Join(srv.configStore.Home(), "mcp", id+".mcp.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read mcp config %q: %v", path, err)
	}
	var cfg struct {
		MCPServers map[string]struct {
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("parse mcp config: %v", err)
	}
	entry, ok := cfg.MCPServers[messagingMCPName]
	if !ok {
		t.Fatalf("mcp config missing %q entry: %s", messagingMCPName, data)
	}
	return entry.Headers[messaging.TokenHeader]
}

func hasBackendSwitchMarker(events []runtime.Event, from, to string) bool {
	for _, ev := range events {
		if ev.Type != runtime.EvBackendSwitch {
			continue
		}
		var d runtime.BackendSwitchData
		if json.Unmarshal(ev.Data, &d) == nil && d.From == from && d.To == to && d.At != "" {
			return true
		}
	}
	return false
}

// Regression (review fix): archive-resume of a terminal agent must work. A chat
// agent switched to terminal then stopped has a persisted snapshot whose frozen
// interface is still "chat"; resume must honor the LIVE identity (terminal) and
// relaunch under the terminal runtime, recording a terminal running row with
// tty/driver — not return the old 501 guard.
func TestResumeTerminalAgent(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	// Switch chat → terminal so the live identity row is terminal.
	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"interface": "terminal"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("switch status = %d: %s", resp.StatusCode, body)
	}

	// Stop the terminal agent (archive resume is for inactive sessions).
	resp, body = post(t, ts.URL+"/api/sessions/"+id+"/stop", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stop status = %d: %s", resp.StatusCode, body)
	}

	// Resume must succeed (no longer 501) and relaunch under the terminal runtime.
	resp, body = post(t, ts.URL+"/api/sessions/"+id+"/resume", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("terminal resume status = %d, want 200: %s", resp.StatusCode, body)
	}
	run, err := srv.stateStore.ReadRunning(id)
	if err != nil {
		t.Fatalf("ReadRunning after resume: %v", err)
	}
	if run.Interface != "terminal" || run.Driver != "xterm" || run.TTY == "" {
		t.Fatalf("resumed running row not terminal/xterm/tty: %+v", run)
	}
}

// ASRB-1 / FS-07.R25: the native conversation reported by a fresh terminal's
// SessionStart becomes durable at that hook, survives Stop, and Resume reopens
// it. A terminal whose conversation ID was never recorded refuses Resume
// instead of silently starting a different conversation.
func TestTerminalSessionStartSurvivesStopForResume(t *testing.T) {
	srv, ts := switchTestServer(t)
	resp, body := post(t, ts.URL+"/api/sessions", map[string]string{"role": "impl", "project": "tmpproj", "interface": "terminal"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("terminal launch = %d %s", resp.StatusCode, body)
	}
	var launched sessionResponse
	if err := json.Unmarshal(body, &launched); err != nil {
		t.Fatal(err)
	}
	id := launched.Agent.AgentID
	srv.hookMu.Lock()
	token := srv.hookTokens[id]
	srv.hookMu.Unlock()

	if rec := postHook(t, srv.routes(), `{"agent_id":"`+id+`","event":"SessionStart","state":"idle","session_id":"native-sentinel"}`, token); rec.Code != http.StatusNoContent {
		t.Fatalf("SessionStart = %d %s", rec.Code, rec.Body)
	}
	if resp, body := post(t, ts.URL+"/api/sessions/"+id+"/stop", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("stop = %d %s", resp.StatusCode, body)
	}
	if snap, err := srv.stateStore.ReadSession(id); err != nil || snap.LastSessionID != "native-sentinel" {
		t.Fatalf("saved native id = %q, %v; want native-sentinel", snap.LastSessionID, err)
	}
	if resp, body := post(t, ts.URL+"/api/sessions/"+id+"/resume", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("resume = %d %s", resp.StatusCode, body)
	}
	if run, err := srv.stateStore.ReadRunning(id); err != nil || run.SessionID != "native-sentinel" {
		t.Fatalf("resumed running = %+v, %v; want the recorded conversation", run, err)
	}

	// A legacy terminal stopped before any SessionStart has no ID to reopen.
	if resp, body := post(t, ts.URL+"/api/sessions/"+id+"/stop", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("second stop = %d %s", resp.StatusCode, body)
	}
	if _, err := srv.stateStore.DB().Exec(`UPDATE sessions SET last_session_id = '' WHERE agent_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	resp, body = post(t, ts.URL+"/api/sessions/"+id+"/resume", nil)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(body), "never recorded") {
		t.Fatalf("resume without native id = %d %s, want 409 refusal", resp.StatusCode, body)
	}
	if srv.registry.Owns(id) {
		t.Fatal("refused resume started a fresh conversation")
	}
}

// Regression (review fix): both the resume and switch-runtime LaunchSpec
// composers must re-resolve role/project-derived fields (skip_permissions,
// add_dirs) from current config — the frozen snapshot doesn't persist them, so
// without this a skip_permissions=true / multi-dir agent silently loses
// auto-approval and its extra directories after any stop→resume or switch.
func TestResumeAndSwitchCarryRoleAndProjectFields(t *testing.T) {
	srv, ts := switchTestServer(t)

	// Re-declare the role with skip_permissions=true and the project with an add_dir.
	skip := true
	cwd := t.TempDir()
	extra := t.TempDir()
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful", SkipPermissions: &skip}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: cwd, AddDirs: []string{extra}}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}

	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	agent, err := srv.stateStore.ReadAgent(id)
	if err != nil {
		t.Fatalf("ReadAgent: %v", err)
	}
	snap, err := srv.stateStore.ReadSession(id)
	if err != nil {
		t.Fatalf("ReadSession: %v", err)
	}
	backends, err := srv.configStore.ReadBackends()
	if err != nil {
		t.Fatalf("ReadBackends: %v", err)
	}
	be := backends.Backends[agent.Backend]
	model := be.Models[agent.Model]

	// Resume spec.
	rspec, ae := srv.composeResumeSpec(agent, snap, be, model)
	if ae != nil {
		t.Fatalf("composeResumeSpec: %s", ae.Message)
	}
	if !rspec.SkipPerms {
		t.Errorf("resume spec SkipPerms = false, want true (role skip_permissions=true)")
	}
	if !containsStr(rspec.AddDirs, extra) {
		t.Errorf("resume spec AddDirs = %v, missing %q", rspec.AddDirs, extra)
	}

	// Switch spec (target == current identity; only the carried fields matter here).
	sspec, ae := srv.composeSwitchSpec(agent, "")
	if ae != nil {
		t.Fatalf("composeSwitchSpec: %s", ae.Message)
	}
	if !sspec.SkipPerms {
		t.Errorf("switch spec SkipPerms = false, want true")
	}
	if !containsStr(sspec.AddDirs, extra) {
		t.Errorf("switch spec AddDirs = %v, missing %q", sspec.AddDirs, extra)
	}
}

// TestResumeAndSwitchUseFrozenSkipAndAddDirs guards the BLOCKING finding that
// resume/switch re-read skip_permissions and add_dirs from the LIVE role/project
// files instead of the frozen snapshot. Per techspec §12.4 (and the master-PRD
// invariant that a running agent's spec is frozen, edits affecting future
// launches only), a role/project edit AFTER launch must NOT change a later
// resume's permission policy or accessible directories.
func TestResumeAndSwitchUseFrozenSkipAndAddDirs(t *testing.T) {
	srv, ts := switchTestServer(t)

	// Launch with role skip_permissions=true and a project add_dir.
	skipTrue := true
	cwd := t.TempDir()
	extra := t.TempDir()
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful", SkipPermissions: &skipTrue}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: cwd, AddDirs: []string{extra}}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	// Confirm the frozen snapshot captured the composed values at launch.
	snap, err := srv.stateStore.ReadSession(id)
	if err != nil {
		t.Fatalf("ReadSession: %v", err)
	}
	if !snap.SkipPermissions {
		t.Fatalf("frozen snapshot SkipPermissions = false, want true")
	}
	if !containsStr(snap.AddDirs, extra) {
		t.Fatalf("frozen snapshot AddDirs = %v, missing %q", snap.AddDirs, extra)
	}

	// Now EDIT the config after launch: role flips to skip=false, project drops
	// the add_dir. A frozen resume/switch must ignore these edits.
	skipFalse := false
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful", SkipPermissions: &skipFalse}); err != nil {
		t.Fatalf("WriteRole edit: %v", err)
	}
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: cwd, AddDirs: nil}); err != nil {
		t.Fatalf("WriteProject edit: %v", err)
	}

	agent, err := srv.stateStore.ReadAgent(id)
	if err != nil {
		t.Fatalf("ReadAgent: %v", err)
	}
	backends, err := srv.configStore.ReadBackends()
	if err != nil {
		t.Fatalf("ReadBackends: %v", err)
	}
	be := backends.Backends[agent.Backend]
	model := be.Models[agent.Model]

	rspec, ae := srv.composeResumeSpec(agent, snap, be, model)
	if ae != nil {
		t.Fatalf("composeResumeSpec: %s", ae.Message)
	}
	if !rspec.SkipPerms {
		t.Errorf("resume spec SkipPerms = false after role edit; must stay frozen true")
	}
	if !containsStr(rspec.AddDirs, extra) {
		t.Errorf("resume spec AddDirs = %v after project edit; must stay frozen with %q", rspec.AddDirs, extra)
	}

	sspec, ae := srv.composeSwitchSpec(agent, "")
	if ae != nil {
		t.Fatalf("composeSwitchSpec: %s", ae.Message)
	}
	if !sspec.SkipPerms {
		t.Errorf("switch spec SkipPerms = false after role edit; must stay frozen true")
	}
	if !containsStr(sspec.AddDirs, extra) {
		t.Errorf("switch spec AddDirs = %v after project edit; must stay frozen with %q", sspec.AddDirs, extra)
	}
}

// TestCodexTerminalRejected guards the BLOCKING §6 finding: a codex terminal
// agent has no verified hook-registration path (its status never flows) and its
// CLI flags differ from claude's, so launching/switching to it silently produces
// a statusless agent that drops the composed spec. Both the launch and switch
// paths must reject it with 422 terminal_unavailable rather than land it.
func TestCodexTerminalRejected(t *testing.T) {
	_, ts := switchTestServer(t)

	// Launch: interface=terminal + backend=codex → 422 terminal_unavailable.
	resp, body := post(t, ts.URL+"/api/sessions", map[string]string{
		"role": "impl", "project": "tmpproj", "interface": "terminal", "backend": "codex", "model": "gpt-5.5",
	})
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("launch codex terminal status = %d, want 422: %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "terminal_unavailable") {
		t.Fatalf("launch codex terminal error = %s, want terminal_unavailable", body)
	}

	// Switch: a live chat agent switched to codex terminal → same 422.
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	resp, body = post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{
		"interface": "terminal", "backend": "codex", "model": "gpt-5.5",
	})
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("switch to codex terminal status = %d, want 422: %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "terminal_unavailable") {
		t.Fatalf("switch codex terminal error = %s, want terminal_unavailable", body)
	}
}

// TestNewBackendTerminalRejected extends the §6 capability-honesty gate to the
// Phase 7 backend: opencode has no verified interactive-CLI hook
// path, so a terminal launch/switch/resume must be rejected with 422
// terminal_unavailable rather than land a statusless agent. All three composers
// share the terminalSupported helper, so this guards their common gate.
func TestNewBackendTerminalRejected(t *testing.T) {
	srv, ts := switchTestServer(t)

	for _, backendID := range []string{"opencode"} {
		// Launch: interface=terminal + new backend → 422 terminal_unavailable.
		resp, body := post(t, ts.URL+"/api/sessions", map[string]string{
			"role": "impl", "project": "tmpproj", "interface": "terminal", "backend": backendID,
		})
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("launch %s terminal status = %d, want 422: %s", backendID, resp.StatusCode, body)
		}
		if !strings.Contains(string(body), "terminal_unavailable") {
			t.Fatalf("launch %s terminal error = %s, want terminal_unavailable", backendID, body)
		}

		// Switch: a live chat agent switched to the new backend's terminal → same 422.
		// Pass the target backend's own model key ("sonnet-4-5"): switch validation
		// checks the model against the target backend before the terminal gate.
		id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
		resp, body = post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{
			"interface": "terminal", "backend": backendID, "model": "sonnet-4-5",
		})
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("switch to %s terminal status = %d, want 422: %s", backendID, resp.StatusCode, body)
		}
		if !strings.Contains(string(body), "terminal_unavailable") {
			t.Fatalf("switch %s terminal error = %s, want terminal_unavailable", backendID, body)
		}
	}

	// Resume: composeResumeSpec is the third composer; a terminal-interface resume
	// on a new backend (e.g. via an override) must be rejected before touching any
	// registration. Exercise it directly (a snapshot need not exist to reach the
	// gate, which is the first check).
	for _, backendType := range []string{"opencode-acp"} {
		agent := state.Agent{AgentID: "a_res01", Interface: "terminal"}
		be := config.Backend{Type: backendType}
		_, ae := srv.composeResumeSpec(agent, state.SessionSnapshot{}, be, config.Model{})
		if ae == nil || ae.Code != string(runtime.CodeTerminalUnavailable) {
			t.Fatalf("resume %s terminal composer = %+v, want terminal_unavailable", backendType, ae)
		}
	}
}

// TestTerminalDriverUnavailableRejected covers the 6.7 capability-probe wiring:
// an explicit terminal driver the host does not advertise (iterm2 off macOS) is
// rejected with 422 terminal_unavailable AND a non-empty reason for the UI, on
// both the launch and switch paths (§3.5). The default xterm driver is never
// affected (it is always available).
func TestTerminalDriverUnavailableRejected(t *testing.T) {
	_, ts := switchTestServer(t)

	// iTerm2 is the spec's example (unavailable off macOS). On the rare host where
	// it IS available, fall back to a name that is never advertised so the test
	// stays host-independent.
	driver := "iterm2"
	if terminal.Probe().DriverAvailable("iterm2") {
		driver = "definitely-not-a-real-driver"
	}

	assertTerminalUnavailable := func(t *testing.T, body []byte, where string) {
		t.Helper()
		var env struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &env); err != nil {
			t.Fatalf("%s: bad error envelope %s: %v", where, body, err)
		}
		if env.Error.Code != "terminal_unavailable" {
			t.Fatalf("%s: error code = %q, want terminal_unavailable (%s)", where, env.Error.Code, body)
		}
		if strings.TrimSpace(env.Error.Message) == "" {
			t.Fatalf("%s: terminal_unavailable must carry a reason (%s)", where, body)
		}
	}

	// Launch: interface=terminal + unavailable driver → 422 + reason.
	resp, body := post(t, ts.URL+"/api/sessions", map[string]string{
		"role": "impl", "project": "tmpproj", "interface": "terminal", "driver": driver,
	})
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("launch unavailable-driver status = %d, want 422: %s", resp.StatusCode, body)
	}
	assertTerminalUnavailable(t, body, "launch")

	// Switch: a live chat agent → terminal with the unavailable driver → same 422
	// (rejected before any teardown, so the agent stays a live chat agent).
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	resp, body = post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{
		"interface": "terminal", "driver": driver,
	})
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("switch unavailable-driver status = %d, want 422: %s", resp.StatusCode, body)
	}
	assertTerminalUnavailable(t, body, "switch")
}

func containsStr(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

// no_change: a switch that equals the current state is rejected 400.
func TestSwitchRuntimeNoChange(t *testing.T) {
	_, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"interface": "chat"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("no_change status = %d: %s", resp.StatusCode, body)
	}
}

// ASRC-4 / TS-01.R16: a manual launch holds its new agent's lifecycle claim
// through the handshake, so a Stop arriving mid-handshake conflicts instead of
// reading the launching sentinel as "stopped" and revoking the registration.
func TestStopDuringLaunchHandshakeKeepsRegistration(t *testing.T) {
	srv, ts := switchTestServer(t)
	dir := t.TempDir()
	dump, release := filepath.Join(dir, "new.json"), filepath.Join(dir, "release")
	t.Setenv("FAKEACP_NEW_DUMP", dump)
	t.Setenv("FAKEACP_NEW_HOLD_FILE", release)

	launched := make(chan int, 1)
	go func() {
		resp, _ := post(t, ts.URL+"/api/sessions", map[string]string{"role": "impl", "project": "tmpproj"})
		launched <- resp.StatusCode
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(dump); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("launch never reached session/new")
		}
		time.Sleep(5 * time.Millisecond)
	}
	agents, err := srv.stateStore.ListAgents()
	if err != nil || len(agents) != 1 {
		t.Fatalf("in-flight agent = %v, %v", agents, err)
	}
	id := agents[0].AgentID

	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/stop", nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("stop during handshake = %d %s, want 409", resp.StatusCode, body)
	}
	if err := os.WriteFile(release, []byte("go"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := <-launched; code != http.StatusCreated {
		t.Fatalf("launch = %d, want 201", code)
	}
	srv.hookMu.Lock()
	_, tokenKept := srv.hookTokens[id]
	srv.hookMu.Unlock()
	if !tokenKept || !srv.registry.Owns(id) {
		t.Fatalf("launch registration lost: token=%v owned=%v", tokenKept, srv.registry.Owns(id))
	}
}

func TestRoomLaunchHandshakeFencesStopAndArchive(t *testing.T) {
	for _, action := range []string{"stop", "archive"} {
		t.Run(action, func(t *testing.T) {
			srv, ts := switchTestServer(t)
			dir := t.TempDir()
			dump, release := filepath.Join(dir, "new.json"), filepath.Join(dir, "release")
			t.Setenv("FAKEACP_NEW_DUMP", dump)
			t.Setenv("FAKEACP_NEW_HOLD_FILE", release)
			id := "a_room_handshake"
			done := make(chan string, 1)
			go func() {
				_, msg := srv.launchReservedThinkTankAgent(context.Background(), id, `{"role":"impl","project":"tmpproj"}`, roomPlacement{Group: "Room"}, "")
				done <- msg
			}()
			deadline := time.Now().Add(10 * time.Second)
			for {
				if _, err := os.Stat(dump); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("room launch never reached session/new")
				}
				time.Sleep(5 * time.Millisecond)
			}
			resp, body := post(t, ts.URL+"/api/sessions/"+id+"/"+action, nil)
			if resp.StatusCode != http.StatusConflict {
				t.Fatalf("%s during room handshake = %d %s", action, resp.StatusCode, body)
			}
			if err := os.WriteFile(release, []byte("go"), 0o600); err != nil {
				t.Fatal(err)
			}
			if msg := <-done; msg != "" {
				t.Fatalf("room launch: %s", msg)
			}
			srv.hookMu.Lock()
			_, tokenKept := srv.hookTokens[id]
			srv.hookMu.Unlock()
			if !tokenKept || !srv.registry.Owns(id) {
				t.Fatalf("registration lost: token=%v owned=%v", tokenKept, srv.registry.Owns(id))
			}
		})
	}
}

// FS-01.R21/R54: after a restart, an orphan whose live PID lacks process proof
// is neither signaled nor joined by a second runtime. Stop and Switch refuse
// with an actionable conflict and keep the orphan row.
func TestUnverifiedOrphanRefusesStopAndSwitch(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	if err := srv.registry.Stop(context.Background(), id); err != nil {
		t.Fatalf("simulate restart: %v", err)
	}
	cmd := exec.Command("sleep", "60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-exited })
	legacy := state.RunningEntry{AgentID: id, PID: cmd.Process.Pid, SessionID: "legacy", Interface: "chat", StartedAt: time.Now().UTC()}
	if err := srv.stateStore.WriteRunning(legacy); err != nil {
		t.Fatal(err)
	}

	for _, call := range []struct {
		path string
		body any
	}{
		{"/stop", nil},
		{"/switch-runtime", map[string]string{"model": "opus"}},
		{"/switch-runtime", map[string]string{"interface": "terminal"}},
	} {
		resp, body := post(t, ts.URL+"/api/sessions/"+id+call.path, call.body)
		if resp.StatusCode != http.StatusConflict || !strings.Contains(string(body), "stop it manually") {
			t.Fatalf("%s = %d %s, want actionable 409", call.path, resp.StatusCode, body)
		}
		select {
		case <-exited:
			t.Fatalf("%s signaled an unverified process", call.path)
		default:
		}
		if row, err := srv.stateStore.ReadRunning(id); err != nil || row.SessionID != "legacy" {
			t.Fatalf("%s did not keep the orphan row: %+v %v", call.path, row, err)
		}
		if srv.registry.Owns(id) {
			t.Fatalf("%s started a second runtime beside the orphan", call.path)
		}
		if _, err := srv.stateStore.TerminalSwitch(id); !errors.Is(err, state.ErrNotFound) {
			t.Errorf("%s left a recovery checkpoint after an ownership refusal: %v", call.path, err)
		}
	}
}

// Rollback: when the target runtime fails to start after the old one is stopped,
// the previous runtime is restored, the identity is reverted, and the response is
// 500 switch_failed_rolled_back (techspec §5.4).
func TestSwitchRuntimeRollbackOnResumeFailure(t *testing.T) {
	// The fake chat peer restores the exact requested native ID (TS-04.R135).
	t.Setenv("FAKEACP_LOAD_EMPTY", "1")
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	// Make the terminal target fail to launch: a non-existent PTY binary.
	srv.terminal.SetCommand("/nonexistent/chuck-no-such-binary")

	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"interface": "terminal"})
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("rollback status = %d, want 500: %s", resp.StatusCode, body)
	}
	var env struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	json.Unmarshal(body, &env)
	if env.Error.Code != "switch_failed_rolled_back" {
		t.Fatalf("error code = %q, want switch_failed_rolled_back (%s)", env.Error.Code, body)
	}
	// Identity reverted to chat and the previous runtime is live again.
	if a, _ := srv.stateStore.ReadAgent(id); a.Interface != "chat" {
		t.Fatalf("identity not reverted: interface = %q", a.Interface)
	}
	run, err := srv.stateStore.ReadRunning(id)
	if err != nil {
		t.Fatalf("previous runtime not restored (no running row): %v", err)
	}
	if run.Interface != "chat" {
		t.Fatalf("restored running interface = %q, want chat", run.Interface)
	}
}

// The database rejects the applied identity only once the target has a running
// row. Capture its PID before the refusal so a replacement row cannot hide a
// leaked target process.
func TestSwitchStopsStartedTargetBeforeRollback(t *testing.T) {
	// The fake chat peer restores the exact requested native ID (TS-04.R135).
	t.Setenv("FAKEACP_LOAD_EMPTY", "1")
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	oldMCPToken := readMessagingToken(t, srv, id)
	installAppliedIdentityFailure(t, srv, "NEW.interface = 'terminal'")

	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"interface": "terminal"})
	if code := apiErrorCode(t, body); resp.StatusCode != http.StatusInternalServerError || code != runtime.CodeSwitchFailedRolledBack {
		t.Fatalf("switch = %d: %s", resp.StatusCode, body)
	}
	assertFailedStartStopped(t, srv)
	run, err := srv.stateStore.ReadRunning(id)
	if err != nil || run.Interface != "chat" || srv.registry.Generation(id) != run.Generation {
		t.Fatalf("previous runtime was not restored: %+v, %v", run, err)
	}
	if _, ok := srv.messaging.Lookup(oldMCPToken); ok {
		t.Fatal("old MCP token survived Switch")
	}
	if got, ok := srv.messaging.Lookup(readMessagingToken(t, srv, id)); !ok || got != id {
		t.Fatal("restored MCP token is unusable")
	}
}

func TestSwitchPreparationFailureRestoresPreviousRuntime(t *testing.T) {
	for _, stage := range []string{"model provenance", "target identity"} {
		t.Run(stage, func(t *testing.T) {
			srv, ts := switchTestServer(t)
			id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
			previousToken := readMessagingToken(t, srv, id)
			request := map[string]string{"backend": "codex", "model": "gpt-5.5"}
			var wantMessage string
			switch stage {
			case "model provenance":
				if _, err := srv.stateStore.DB().Exec("UPDATE sessions SET launch_config_json = 'null' WHERE agent_id = ?", id); err != nil {
					t.Fatal(err)
				}
				wantMessage = "record model choice"
			case "target identity":
				if _, err := srv.stateStore.DB().Exec(`
CREATE TRIGGER reject_target_identity BEFORE UPDATE ON agents WHEN NEW.backend = 'codex'
BEGIN SELECT RAISE(FAIL, 'target identity unavailable'); END;`); err != nil {
					t.Fatal(err)
				}
				wantMessage = "persist identity"
			}

			resp, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", request)
			if resp.StatusCode != http.StatusInternalServerError || apiErrorCode(t, body) != runtime.CodeSwitchFailedRolledBack ||
				!strings.Contains(string(body), wantMessage) {
				t.Fatalf("switch = %d: %s", resp.StatusCode, body)
			}
			if a, err := srv.stateStore.ReadAgent(id); err != nil || a.Backend != "claude" {
				t.Fatalf("previous identity was not restored: %+v, %v", a, err)
			}
			if _, ok := srv.messaging.Lookup(previousToken); ok {
				t.Fatal("old MCP token survived Switch")
			}
			if got, ok := srv.messaging.Lookup(readMessagingToken(t, srv, id)); !ok || got != id {
				t.Fatal("restored MCP token is unusable")
			}
		})
	}
}

type switchRecordingTerminal struct {
	*terminal.Runtime
	store    *state.Store
	restored runtime.LaunchSpec
	cancels  atomic.Int32
}

func (r *switchRecordingTerminal) Cancel(ctx context.Context, id string) (bool, error) {
	r.cancels.Add(1)
	return r.Runtime.Cancel(ctx, id)
}

func (r *switchRecordingTerminal) Resume(ctx context.Context, spec runtime.LaunchSpec, id string) (*runtime.Handle, error) {
	r.restored = spec
	// Keep the process and view in the isolated PTY regardless of the driver
	// requested by the lifecycle owner. The fixture observes that request here.
	spec.Driver = "xterm"
	h, err := r.Runtime.Resume(ctx, spec, id)
	if err != nil {
		return nil, err
	}
	row, err := r.store.ReadRunning(spec.Agent.AgentID)
	if err != nil {
		return nil, err
	}
	row.Driver = r.restored.Driver
	return h, r.store.WriteRunning(row)
}

func TestSwitchRollbackRestoresRecordedTerminalDriver(t *testing.T) {
	srv, ts := switchTestServer(t)
	probe := filepath.Join(t.TempDir(), "tmux")
	if err := os.WriteFile(probe, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Dir(probe)+string(os.PathListSeparator)+os.Getenv("PATH"))
	rec := &switchRecordingTerminal{Runtime: srv.terminal, store: srv.stateStore}
	srv.registry.SetTerminalRuntime(rec)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	url := ts.URL + "/api/sessions/" + id + "/switch-runtime"
	if resp, body := post(t, url, map[string]string{"interface": "terminal"}); resp.StatusCode != http.StatusOK {
		t.Fatalf("fixture switch: %d %s", resp.StatusCode, body)
	}
	previous, err := srv.stateStore.ReadRunning(id)
	if err != nil {
		t.Fatal(err)
	}
	previous.Driver = "tmux"
	if err := srv.stateStore.WriteRunning(previous); err != nil {
		t.Fatal(err)
	}
	installAppliedIdentityFailure(t, srv, "NEW.interface = 'chat'")
	resp, body := post(t, url, map[string]string{"interface": "chat"})
	if resp.StatusCode != http.StatusInternalServerError || apiErrorCode(t, body) != runtime.CodeSwitchFailedRolledBack ||
		!strings.Contains(string(body), "applied identity unavailable") {
		t.Fatalf("switch: %d %s", resp.StatusCode, body)
	}
	if rec.cancels.Load() != 0 {
		t.Error("Switch sent a separate interrupt to the terminal source before Stop")
	}
	if rec.restored.Driver != "tmux" || rec.restored.LastSessionID != previous.SessionID ||
		rec.restored.Generation == previous.Generation || rec.restored.HookToken == previous.HookToken {
		t.Fatal("rollback did not request the recorded driver and native identity with fresh ownership")
	}
}

func TestRecoverInterruptedTerminalSwitchRestoresFrozenSourceWithoutWake(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	source, err := srv.stateStore.ReadAgent(id)
	if err != nil {
		t.Fatal(err)
	}
	previous, err := srv.stateStore.ReadRunning(id)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := srv.stateStore.ReadSession(id)
	if err != nil {
		t.Fatal(err)
	}
	checkpoint := state.TerminalSwitchCheckpoint{Source: source, Snapshot: snap, Generation: previous.Generation}
	if err := srv.stateStore.SaveTerminalSwitch(checkpoint); err != nil {
		t.Fatal(err)
	}
	if err := srv.recoverTerminalSwitch(id); err != nil {
		t.Fatal(err)
	}
	if running, err := srv.stateStore.ReadRunning(id); err != nil || running.PID != previous.PID {
		t.Fatalf("early recovery disturbed the source: %v", err)
	}
	url := ts.URL + "/api/sessions/" + id
	if resp, body := post(t, url+"/switch-runtime", map[string]string{"interface": "terminal"}); resp.StatusCode != http.StatusOK {
		t.Fatalf("fixture switch: %d %s", resp.StatusCode, body)
	}
	if resp, body := post(t, url+"/stop", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("fixture Stop: %d %s", resp.StatusCode, body)
	}
	// The target already changed archive metadata before interruption.
	if err := srv.stateStore.SaveTerminalSwitch(checkpoint); err != nil {
		t.Fatal(err)
	}
	if resp, body := post(t, url+"/resume", nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("Resume passed pending switch recovery: %d %s", resp.StatusCode, body)
	}
	srv.recoverIncompleteLaunches()
	restored, err := srv.stateStore.ReadSession(id)
	if err != nil || restored.Interface != "chat" || restored.TerminalDriver != "" || restored.LastSessionID != snap.LastSessionID {
		t.Fatalf("interrupted cutover lost source history: %+v %v", restored, err)
	}
	if _, err := srv.stateStore.ReadRunning(id); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("recovery implicitly woke the source: %v", err)
	}
	if _, err := srv.stateStore.TerminalSwitch(id); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("settled checkpoint fenced later recovery: %v", err)
	}
}

func TestFailedSwitchRollbackTearsDownStartedRuntime(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	srv.terminal.SetCommand("/nonexistent/chuck-no-such-binary")
	installAppliedIdentityFailure(t, srv, "NEW.interface = 'chat'")

	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"interface": "terminal"})
	if code := apiErrorCode(t, body); resp.StatusCode != http.StatusInternalServerError || code != runtime.CodeSwitchFailed {
		t.Fatalf("switch = %d: %s", resp.StatusCode, body)
	}
	assertFailedStartStopped(t, srv)
	assertNoStartRegistration(t, srv, id)
	if status, err := srv.stateStore.ReadStatus(id); err != nil || status.State != "error" {
		t.Fatalf("failed rollback status = %+v, %v", status, err)
	}
}

// SW-START-1: the target wrote its session snapshot, its applied identity was
// refused, and the previous runtime then failed to load. The stopped agent must
// keep the selection and native session it had before the Switch, now and
// after a restart (FS-01.R10/R26, TS-01.R43).
func TestFailedSwitchRollbackKeepsPreviousNativeSession(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	// The fake provider names every new session alike; give the previous
	// conversation an ID the target cannot produce.
	for _, q := range []string{
		"UPDATE sessions SET last_session_id = 'native-before' WHERE agent_id = ?",
		"UPDATE running SET session_id = 'native-before' WHERE agent_id = ?",
	} {
		if _, err := srv.stateStore.DB().Exec(q, id); err != nil {
			t.Fatal(err)
		}
	}
	before, err := srv.stateStore.ReadSession(id)
	if err != nil || before.Backend != "claude" || before.LastSessionID != "native-before" {
		t.Fatalf("snapshot before Switch = %+v, %v", before, err)
	}
	installAppliedIdentityFailure(t, srv, "NEW.backend = 'codex'")
	// Only the rollback loads a native session; the target starts a new one.
	t.Setenv("FAKEACP_LOAD_REJECT_DATA", `{"message":"load refused"}`)

	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"backend": "codex", "model": "gpt-5.5"})
	if code := apiErrorCode(t, body); resp.StatusCode != http.StatusInternalServerError || code != runtime.CodeSwitchFailed {
		t.Fatalf("switch = %d: %s", resp.StatusCode, body)
	}
	assertFailedStartStopped(t, srv)
	assertNoStartRegistration(t, srv, id)
	ftsMode, err := state.DetectSessionsFTS(srv.stateStore.DB())
	if err != nil {
		t.Fatal(err)
	}
	assertSelection := func(when string) {
		t.Helper()
		agent, err := srv.stateStore.ReadAgent(id)
		if err != nil || agent.Backend != "claude" || agent.Model != before.Model {
			t.Fatalf("%s: identity = %+v, %v", when, agent, err)
		}
		snap, err := srv.stateStore.ReadSession(id)
		if err != nil || snap.Backend != "claude" || snap.Model != before.Model || snap.LastSessionID != before.LastSessionID {
			t.Fatalf("%s: snapshot backend/model/session = %q/%q/%q, %v; want claude/%q/%q",
				when, snap.Backend, snap.Model, snap.LastSessionID, err, before.Model, before.LastSessionID)
		}
		if snap.HistoryPrimer != before.HistoryPrimer || string(snap.LaunchConfig) != string(before.LaunchConfig) {
			t.Fatalf("%s: target metadata survived: primer %q, launch config %s", when, snap.HistoryPrimer, snap.LaunchConfig)
		}
		// Archive search reads the metadata document, where this build has one.
		if ftsMode != state.SessionsFTSUnavailable {
			var indexed string
			err := srv.stateStore.DB().QueryRow(`SELECT backend FROM sessions_fts WHERE agent_id = ? AND document_id = 'metadata'`, id).Scan(&indexed)
			if err != nil || indexed != "claude" {
				t.Fatalf("%s: search metadata backend = %q, %v; want claude", when, indexed, err)
			}
		}
	}
	assertSelection("after failed rollback")
	srv.recoverIncompleteLaunches()
	assertSelection("after restart recovery")
	// The transcript rebuilds the row; its newest session record must agree.
	if err := persistindex.Reindex(srv.configStore.Home(), srv.stateStore.DB()); err != nil {
		t.Fatalf("reindex: %v", err)
	}
	srv.recoverIncompleteLaunches()
	assertSelection("after reindex and restart recovery")
}

// TS-01.R43: a target that was refused its applied identity and then could not
// be stopped keeps its records, and Switch starts nothing in its place.
func TestSwitchRefusedTargetStopStartsNoReplacement(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	installAppliedIdentityFailure(t, srv, "NEW.backend = 'codex'")
	// The source's own Stop settles; only the refused target's cannot.
	if _, err := srv.stateStore.DB().Exec(`CREATE TRIGGER fail_target_stop BEFORE UPDATE ON status
WHEN NEW.state = 'done' AND EXISTS (SELECT 1 FROM rejected_start)
BEGIN SELECT RAISE(ABORT, 'injected done failure'); END;`); err != nil {
		t.Fatal(err)
	}

	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"backend": "codex", "model": "gpt-5.5"})
	if code := apiErrorCode(t, body); resp.StatusCode != http.StatusInternalServerError || code != runtime.CodeSwitchFailed ||
		!strings.Contains(string(body), "stop failed target") {
		t.Fatalf("switch = %d: %s", resp.StatusCode, body)
	}
	var targetPID int
	if err := srv.stateStore.DB().QueryRow("SELECT pid FROM rejected_start").Scan(&targetPID); err != nil {
		t.Fatal(err)
	}
	run, err := srv.stateStore.ReadRunning(id)
	if err != nil || run.PID != targetPID {
		t.Fatalf("running row = %+v, %v; want the unsettled target %d", run, err, targetPID)
	}
	if srv.registry.Owns(id) {
		t.Fatal("Switch started a replacement beside the unsettled target")
	}
	if agent, err := srv.stateStore.ReadAgent(id); err != nil || agent.Backend != "codex" {
		t.Fatalf("identity = %+v, %v; want the retained target", agent, err)
	}
	if status, err := srv.stateStore.ReadStatus(id); err != nil || status.State != "error" {
		t.Fatalf("status = %+v, %v; want the failed Switch", status, err)
	}
	// The kept row is the retry's handle: a later Stop settles it.
	if _, err := srv.stateStore.DB().Exec(`DROP TRIGGER fail_target_stop`); err != nil {
		t.Fatal(err)
	}
	if resp, body := post(t, ts.URL+"/api/sessions/"+id+"/stop", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("retried stop = %d: %s", resp.StatusCode, body)
	}
	waitRunning(t, srv, id, false)
}

func TestLaunchRegistrationFailureTearsDown(t *testing.T) {
	for _, stage := range []string{"mcp config", "hook settings", "initial identity", "runtime start", "applied identity"} {
		t.Run(stage, func(t *testing.T) {
			srv, _ := switchTestServer(t)
			const id = "registration-test"
			wantMessage := ""
			switch stage {
			case "mcp config":
				path := filepath.Join(srv.configStore.Home(), "mcp", id+".mcp.json")
				if err := os.MkdirAll(path, 0o700); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Remove(path) })
				wantMessage = "write mcp config"
			case "hook settings":
				path := filepath.Join(hooks.Dir(srv.configStore.Home()), "agents", id+".json")
				if err := os.MkdirAll(path, 0o700); err != nil {
					t.Fatal(err)
				}
				wantMessage = "hooks: write settings"
			case "initial identity":
				if _, err := srv.stateStore.DB().Exec(`
CREATE TRIGGER reject_initial_identity BEFORE INSERT ON agents
BEGIN SELECT RAISE(FAIL, 'initial identity unavailable'); END;`); err != nil {
					t.Fatal(err)
				}
				wantMessage = "initial identity unavailable"
			case "runtime start":
				srv.registry.Chat().SetCommand("/nonexistent/chuck-no-such-binary")
				wantMessage = "chuck-no-such-binary"
			case "applied identity":
				installAppliedIdentityFailure(t, srv, "1")
				wantMessage = "applied identity unavailable"
			}
			_, ae := srv.launchClaimed(context.Background(), launchRequest{Role: "impl", Project: "tmpproj"}, launchOptions{AgentID: id})
			if ae == nil || !strings.Contains(ae.Message, wantMessage) {
				t.Fatalf("launch error = %v, want %q", ae, wantMessage)
			}
			if stage == "mcp config" {
				// The directory is the fault fixture, not a written MCP config.
				if err := os.Remove(filepath.Join(srv.configStore.Home(), "mcp", id+".mcp.json")); err != nil {
					t.Fatal(err)
				}
			}
			if stage == "applied identity" {
				assertFailedStartStopped(t, srv)
			}
			assertNoStartRegistration(t, srv, id)
			// FS-01.R28: a refused launch leaves nothing a retry could duplicate.
			if _, err := srv.stateStore.ReadAgent(id); !errors.Is(err, state.ErrNotFound) {
				t.Fatalf("failed launch kept its identity: %v", err)
			}
			if _, err := srv.stateStore.ReadSession(id); !errors.Is(err, state.ErrNotFound) {
				t.Fatalf("failed launch kept an archive session: %v", err)
			}
			if _, err := os.Stat(filepath.Join(srv.configStore.Home(), "sessions", id, transcript.LogFileName)); !os.IsNotExist(err) {
				t.Fatalf("failed launch kept its transcript: %v", err)
			}
		})
	}
}

func TestResumeAppliedIdentityFailureTearsDown(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchThenStop(t, srv, ts)
	installAppliedIdentityFailure(t, srv, "1")

	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/resume", nil)
	if resp.StatusCode != http.StatusInternalServerError || !strings.Contains(string(body), "applied identity unavailable") {
		t.Fatalf("resume = %d: %s", resp.StatusCode, body)
	}
	assertFailedStartStopped(t, srv)
	assertNoStartRegistration(t, srv, id)
}

func installAppliedIdentityFailure(t *testing.T, srv *Server, condition string) {
	t.Helper()
	if _, err := srv.stateStore.DB().Exec(`
CREATE TABLE rejected_start (pid INTEGER NOT NULL);
CREATE TRIGGER reject_applied_identity BEFORE UPDATE ON agents
WHEN (` + condition + `) AND EXISTS (SELECT 1 FROM running WHERE agent_id = NEW.agent_id)
BEGIN
  INSERT INTO rejected_start SELECT pid FROM running WHERE agent_id = NEW.agent_id;
  SELECT RAISE(FAIL, 'applied identity unavailable');
END;`); err != nil {
		t.Fatal(err)
	}
}

func assertFailedStartStopped(t *testing.T, srv *Server) {
	t.Helper()
	var pid int
	if err := srv.stateStore.DB().QueryRow("SELECT pid FROM rejected_start").Scan(&pid); err != nil || pid <= 0 {
		t.Fatalf("failed start did not reach the applied identity write: pid=%d, %v", pid, err)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("failed start left process %d behind: %v", pid, err)
	}
}

func assertNoStartRegistration(t *testing.T, srv *Server, id string) {
	t.Helper()
	waitRunning(t, srv, id, false)
	if srv.registry.Generation(id) != "" {
		t.Fatal("failed start retained registry ownership")
	}
	for _, path := range []string{
		filepath.Join(hooks.Dir(srv.configStore.Home()), "agents", id+".json"),
		filepath.Join(srv.configStore.Home(), "mcp", id+".mcp.json"),
	} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("registration artifact %s survived failed start: %v", path, err)
		}
	}
	srv.hookMu.Lock()
	_, tokenLeft := srv.hookTokens[id]
	_, mcpLeft := srv.registrations[id]
	srv.hookMu.Unlock()
	if tokenLeft || mcpLeft {
		t.Fatalf("registration survived failed start: hook=%v mcp=%v", tokenLeft, mcpLeft)
	}
}

// INV §4/§15, FS-09.R44: a newly unsafe personal Codex setup is detected
// before a switch tears down an already working Codex runtime. The live agent
// and its registrations therefore remain usable rather than relying on a
// rollback that would hit the same rejected profile refresh.
func TestSwitchCodexProfileFailurePreservesWorkingRuntime(t *testing.T) {
	personal := filepath.Join(t.TempDir(), "personal-codex")
	if err := os.MkdirAll(personal, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(personal, "config.toml"), []byte("model = \"gpt\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", personal)
	srv, ts := switchTestServer(t)
	resp, body := post(t, ts.URL+"/api/sessions", map[string]string{
		"role": "impl", "project": "tmpproj", "backend": "codex", "model": "gpt-5.5",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("codex launch status = %d: %s", resp.StatusCode, body)
	}
	var launched sessionResponse
	if err := json.Unmarshal(body, &launched); err != nil {
		t.Fatal(err)
	}
	id := launched.Agent.AgentID
	before, err := srv.stateStore.ReadRunning(id)
	if err != nil {
		t.Fatalf("read running before rejected switch: %v", err)
	}
	settingsPath := filepath.Join(hooks.Dir(srv.configStore.Home()), "agents", id+".json")
	if _, err := os.Stat(settingsPath); err != nil {
		t.Fatalf("working Codex hook settings missing before switch: %v", err)
	}

	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(personal, "skills"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(personal, "skills", "unsafe")); err != nil {
		t.Fatal(err)
	}

	resp, body = post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"backend": "claude", "model": "sonnet"})
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("unsafe Codex switch status = %d, want 500: %s", resp.StatusCode, body)
	}
	after, err := srv.stateStore.ReadRunning(id)
	if err != nil {
		t.Fatalf("working Codex runtime was stopped after rejected switch: %v", err)
	}
	if after.SessionID != before.SessionID {
		t.Fatalf("running Codex runtime changed after rejected switch: before=%+v after=%+v", before, after)
	}
	if agent, err := srv.stateStore.ReadAgent(id); err != nil || agent.Backend != "codex" {
		t.Fatalf("agent identity changed after rejected switch: agent=%+v err=%v", agent, err)
	}
	if _, err := os.Stat(settingsPath); err != nil {
		t.Fatalf("working Codex registration was removed after rejected switch: %v", err)
	}
}

// Regression (review fix, ADVISORY): a failed resume must tear down ALL
// registration artifacts — including the hook-settings file that composeResumeSpec
// writes — not just the token + MCP session. Otherwise a resume that fails after
// composeResumeSpec leaves an orphaned {home}/hooks/agents/{id}.json behind.
func TestResumeFailureRemovesHookSettings(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	// Switch chat → terminal so resume relaunches under the terminal runtime,
	// then stop (archive resume is for inactive sessions).
	if resp, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"interface": "terminal"}); resp.StatusCode != http.StatusOK {
		t.Fatalf("switch status = %d: %s", resp.StatusCode, body)
	}
	if resp, body := post(t, ts.URL+"/api/sessions/"+id+"/stop", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("stop status = %d: %s", resp.StatusCode, body)
	}

	// Make the terminal target fail to launch so the resume-failure path runs.
	srv.terminal.SetCommand("/nonexistent/chuck-no-such-binary")

	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/resume", nil)
	if resp.StatusCode == http.StatusOK {
		t.Fatalf("resume unexpectedly succeeded: %s", body)
	}
	assertNoStartRegistration(t, srv, id)
}
