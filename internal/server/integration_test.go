package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

var (
	fakeBuildOnce sync.Once
	fakeBuildPath string
)

// buildFakeACP compiles the fake ACP CLI (in the runtime package's testdata) for
// the server integration tests.
func buildFakeACP(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	out := filepath.Join(dir, "fakeacp")
	cmd := exec.Command("go", "build", "-o", out, "../runtime/testdata/fakeacp")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fakeacp: %v\n%s", err, b)
	}
	fakeBuildOnce.Do(func() { fakeBuildPath = out })
	return out
}

// sseFrame is one parsed SSE frame.
type sseFrame struct {
	event string
	data  []byte
}

// streamSSE opens the events endpoint and pushes parsed frames to a channel until
// the context is cancelled or the stream ends.
func streamSSE(t *testing.T, ctx context.Context, url string) <-chan sseFrame {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("open SSE: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status = %d", resp.StatusCode)
	}
	out := make(chan sseFrame, 64)
	go func() {
		defer resp.Body.Close()
		defer close(out)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
		var event string
		var data []byte
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				data = []byte(strings.TrimPrefix(line, "data: "))
			case line == "":
				if event != "" {
					select {
					case out <- sseFrame{event: event, data: data}:
					case <-ctx.Done():
						return
					}
				}
				event, data = "", nil
			}
		}
	}()
	return out
}

// waitForEventType reads message frames until one carries an Event of the given
// type, returning the decoded Event.
func waitForEventType(t *testing.T, frames <-chan sseFrame, typ string) runtime.Event {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case f, ok := <-frames:
			if !ok {
				t.Fatalf("SSE closed before %q", typ)
			}
			if f.event != "new_message" {
				continue
			}
			var env struct {
				Data json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(f.data, &env); err != nil {
				continue
			}
			var ev runtime.Event
			if err := json.Unmarshal(env.Data, &ev); err != nil {
				continue
			}
			if ev.Type == typ {
				return ev
			}
		case <-deadline:
			t.Fatalf("timed out waiting for SSE %q", typ)
		}
	}
}

func post(t *testing.T, url string, body any) (*http.Response, []byte) {
	t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(http.MethodPost, url, rdr)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	data := make([]byte, 0)
	buf := bufio.NewReader(resp.Body)
	chunk := make([]byte, 4096)
	for {
		n, err := buf.Read(chunk)
		data = append(data, chunk[:n]...)
		if err != nil {
			break
		}
	}
	return resp, data
}

func TestLiveSessionConfigurationPersistsWithoutRestart(t *testing.T) {
	fake := buildFakeACP(t)
	t.Setenv("FAKEACP_SCENARIO", "stream_text")
	t.Setenv("FAKEACP_FAST_OPTION", "fast-mode")

	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(fake)
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}
	if err := srv.configStore.WriteBackends(config.BackendsConfig{Version: 2, Backends: map[string]config.Backend{
		"codex": {Name: "Codex", Type: "codex-acp", Default: true, DefaultModel: "gpt-5", Models: map[string]config.Model{
			"gpt-5": {Name: "GPT-5", Model: "gpt-5", Efforts: []string{"low", "high"}, DefaultEffort: "high", Fast: true},
		}},
	}}); err != nil {
		t.Fatalf("WriteBackends: %v", err)
	}

	ts := httptest.NewServer(srv.routes())
	defer ts.Close()
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })
	resp, body := post(t, ts.URL+"/api/sessions", map[string]any{"role": "impl", "project": "tmpproj", "backend": "codex", "model": "gpt-5", "effort": "high", "fast": true})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch status = %d: %s", resp.StatusCode, body)
	}
	var launched sessionResponse
	if err := json.Unmarshal(body, &launched); err != nil {
		t.Fatalf("decode launch: %v", err)
	}
	before, err := srv.stateStore.ReadRunning(launched.Agent.AgentID)
	if err != nil {
		t.Fatalf("ReadRunning before apply: %v", err)
	}

	resp, body = post(t, ts.URL+"/api/sessions/"+launched.Agent.AgentID+"/session-config", map[string]any{"effort": "low", "fast": false})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("session config status = %d: %s", resp.StatusCode, body)
	}
	var applied state.Agent
	if err := json.Unmarshal(body, &applied); err != nil {
		t.Fatalf("decode session config: %v", err)
	}
	if applied.Effort != "low" || applied.Fast {
		t.Fatalf("applied identity = effort %q fast %v", applied.Effort, applied.Fast)
	}
	after, err := srv.stateStore.ReadRunning(applied.AgentID)
	if err != nil || before.PID != after.PID || before.SessionID != after.SessionID {
		t.Fatalf("runtime restarted: before=%+v after=%+v err=%v", before, after, err)
	}
	snapshot, err := srv.stateStore.ReadSession(applied.AgentID)
	if err != nil || snapshot.Effort != "low" || snapshot.Fast {
		t.Fatalf("session snapshot = %+v err=%v", snapshot, err)
	}
}

// newLiveConfigServer builds the codex-backed chat server the live
// session-configuration tests below share, and launches one running agent.
func newLiveConfigServer(t *testing.T) (*Server, *httptest.Server, sessionResponse) {
	t.Helper()
	fake := buildFakeACP(t)
	t.Setenv("FAKEACP_SCENARIO", "stream_text")
	t.Setenv("FAKEACP_FAST_OPTION", "fast-mode")

	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(fake)
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}
	if err := srv.configStore.WriteBackends(config.BackendsConfig{Version: 2, Backends: map[string]config.Backend{
		"codex": {Name: "Codex", Type: "codex-acp", Default: true, DefaultModel: "gpt-5", Models: map[string]config.Model{
			"gpt-5": {Name: "GPT-5", Model: "gpt-5", Efforts: []string{"low", "high"}, DefaultEffort: "high", Fast: true},
		}},
	}}); err != nil {
		t.Fatalf("WriteBackends: %v", err)
	}
	ts := httptest.NewServer(srv.routes())
	t.Cleanup(ts.Close)
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })

	resp, body := post(t, ts.URL+"/api/sessions", map[string]any{
		"role": "impl", "project": "tmpproj", "backend": "codex", "model": "gpt-5", "effort": "high",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch status = %d: %s", resp.StatusCode, body)
	}
	var launched sessionResponse
	if err := json.Unmarshal(body, &launched); err != nil {
		t.Fatalf("decode launch: %v", err)
	}
	return srv, ts, launched
}

// TS-03.R37, INV §15 — a combined live change reaches the provider one setting
// at a time, so when the second one fails the first is already live. The route
// must persist what actually applied before reporting the failure; returning a
// total failure left the provider running the new effort while the agent,
// session snapshot, archive, and next resume all recorded the old one.
func TestLiveSessionConfigurationPersistsThePartThatApplied(t *testing.T) {
	t.Setenv("FAKEACP_IGNORE_OPTION", "fast-mode")
	srv, ts, launched := newLiveConfigServer(t)
	id := launched.Agent.AgentID

	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/session-config", map[string]any{"effort": "low", "fast": true})
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d: %s; a provider that reports another value is an upstream fault", resp.StatusCode, body)
	}
	if code := apiErrorCode(t, body); code != runtime.CodeRuntimeStartFailed {
		t.Fatalf("error code = %q, want %q", code, runtime.CodeRuntimeStartFailed)
	}
	agent, err := srv.stateStore.ReadAgent(id)
	if err != nil {
		t.Fatalf("ReadAgent: %v", err)
	}
	if agent.Effort != "low" {
		t.Fatalf("stored effort = %q, want low: it is already live on the provider", agent.Effort)
	}
	if agent.Fast {
		t.Fatal("stored fast mode is on though the provider ignored the call")
	}
	snapshot, err := srv.stateStore.ReadSession(id)
	if err != nil || snapshot.Effort != "low" || snapshot.Fast {
		t.Fatalf("session snapshot = %+v err=%v; resume must restore what really applied", snapshot, err)
	}
}

// TS-01.R16, INV §1/§5 — the live setting change takes the same exclusive
// per-agent claim as stop, resume, and switch runtime. Without it, two changes
// could apply in one order and commit in the other, and a change overlapping a
// switch could write its result against a runtime generation that no longer
// exists.
func TestLiveSessionConfigurationIsSerializedWithLifecycleTransitions(t *testing.T) {
	srv, ts, launched := newLiveConfigServer(t)
	id := launched.Agent.AgentID

	// Stand in for a concurrent stop/resume/switch that already owns the agent.
	if !srv.claimLifecycle(id) {
		t.Fatal("claimLifecycle should succeed on an idle agent")
	}
	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/session-config", map[string]any{"effort": "low"})
	srv.releaseLifecycle(id)

	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("status = %d: %s; want 409 while a lifecycle transition holds the agent", resp.StatusCode, body)
	}
	if code := apiErrorCode(t, body); code != runtime.CodeConflict {
		t.Fatalf("error code = %q, want %q", code, runtime.CodeConflict)
	}
	agent, err := srv.stateStore.ReadAgent(id)
	if err != nil || agent.Effort != "high" {
		t.Fatalf("stored effort = %+v err=%v; a refused change must alter nothing", agent, err)
	}
}

// FS-03.A29 — the agent snapshot the chat header renders from carries the live
// session's fast-mode advertisement, so the header can say "this model does not
// offer it" instead of showing an ordinary off toggle that springs back.
func TestAgentSnapshotProjectsTheLiveFastModeAdvertisement(t *testing.T) {
	srv, _, launched := newLiveConfigServer(t)

	update, err := srv.stateMgr.Touch(launched.Agent.AgentID)
	if err != nil {
		t.Fatalf("Touch: %v", err)
	}
	if !update.FastAvailable {
		t.Fatal("snapshot does not report the advertised fast-mode option")
	}
}

// TestLaunchPromptPermissionFlow drives the full HTTP surface against the fake
// CLI: POST /sessions → /api/events → prompt → permission_request → permission
// approve → sentinel created → turn_end (techspec §10.3, Appendix A).
// FS-03.A3: prompt → permission → approval → durable transcript.
func TestLaunchPromptPermissionFlow(t *testing.T) {
	fake := buildFakeACP(t)
	sentinel := filepath.Join(t.TempDir(), "sentinel")
	t.Setenv("FAKEACP_SCENARIO", "permission")
	t.Setenv("FAKEACP_SENTINEL", sentinel)

	srv := testServer(t, true)
	manualConfig := srv.cfg
	manualConfig.SkipPermissions = false // Exercise manual approval rather than the fresh-install default.
	if err := srv.configStore.WriteConfig(manualConfig); err != nil {
		t.Fatalf("WriteConfig: %v", err)
	}
	srv.registry.Chat().SetCommand(fake)
	// A project whose cwd actually exists (the fake CLI is spawned there).
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}

	ts := httptest.NewServer(srv.routes())
	defer ts.Close()
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })

	// Launch.
	resp, body := post(t, ts.URL+"/api/sessions", map[string]string{"role": "impl", "project": "tmpproj"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch status = %d: %s", resp.StatusCode, body)
	}
	var launched sessionResponse
	json.Unmarshal(body, &launched)
	agentID := launched.Agent.AgentID
	if agentID == "" || launched.Status == nil || launched.Status.State != "idle" {
		t.Fatalf("bad launch response: %s", body)
	}
	if launched.Agent.Name == "" {
		t.Fatal("expected auto-suggested name")
	}

	// Open SSE and wait for the synthetic state_update replay to confirm we are
	// subscribed before prompting.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	frames := streamSSE(t, ctx, ts.URL+"/api/events")
	select {
	case f := <-frames:
		if f.event != "state_update" {
			t.Fatalf("first SSE frame = %q, want state_update", f.event)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no state_update replay")
	}

	// Prompt → permission gate.
	resp, body = post(t, ts.URL+"/api/sessions/"+agentID+"/prompt", map[string]string{"text": "run ls"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("prompt status = %d: %s", resp.StatusCode, body)
	}

	pr := waitForEventType(t, frames, "permission_request")
	var prd runtime.PermissionRequestData
	json.Unmarshal(pr.Data, &prd)
	if fileExists(sentinel) {
		t.Fatal("sentinel exists before approval")
	}

	// Approve.
	resp, body = post(t, ts.URL+"/api/sessions/"+agentID+"/permission",
		map[string]string{"tool_call_id": prd.ToolCallID, "decision": "approve"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("permission status = %d: %s", resp.StatusCode, body)
	}

	waitForEventType(t, frames, "turn_end")
	if !fileExists(sentinel) {
		t.Fatal("sentinel missing after approve — tool did not run")
	}

	resp, body = func() (*http.Response, []byte) {
		r, err := http.Get(ts.URL + "/api/sessions/" + agentID + "/transcript")
		if err != nil {
			t.Fatalf("get transcript: %v", err)
		}
		defer r.Body.Close()
		b := make([]byte, 8192)
		n, _ := r.Body.Read(b)
		return r, b[:n]
	}()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("transcript status = %d: %s", resp.StatusCode, body)
	}
	if !bytes.Contains(body, []byte(`"events"`)) || !bytes.Contains(body, []byte(`"permission_request"`)) || !bytes.Contains(body, []byte(`"permission_resolved"`)) {
		t.Fatalf("transcript body missing retained events: %s", body)
	}
	if _, err := os.Stat(filepath.Join(srv.configStore.Home(), "sessions", agentID, "transcript.ndjson")); err != nil {
		t.Fatalf("persisted transcript missing: %v", err)
	}

	// GET detail reflects the agent.
	resp, body = func() (*http.Response, []byte) {
		r, err := http.Get(ts.URL + "/api/sessions/" + agentID)
		if err != nil {
			t.Fatalf("get session detail: %v", err)
		}
		defer r.Body.Close()
		b := make([]byte, 4096)
		n, _ := r.Body.Read(b)
		return r, b[:n]
	}()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("detail status = %d: %s", resp.StatusCode, body)
	}
}

// FS-03.A4: a fast deny must leave the completed turn idle, never overwrite
// turn_end with the resolved-permission busy status. Exercise two fresh ACP
// agents through the HTTP/SSE path that the composer uses.
func TestPermissionDenyReturnsIdleAfterTurnEnd(t *testing.T) {
	fake := buildFakeACP(t)
	t.Setenv("FAKEACP_SCENARIO", "permission")

	srv := testServer(t, true)
	manualConfig := srv.cfg
	manualConfig.SkipPermissions = false // Exercise manual denial rather than the fresh-install default.
	if err := srv.configStore.WriteConfig(manualConfig); err != nil {
		t.Fatalf("WriteConfig: %v", err)
	}
	srv.registry.Chat().SetCommand(fake)
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}

	ts := httptest.NewServer(srv.routes())
	defer ts.Close()
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	frames := streamSSE(t, ctx, ts.URL+"/api/events")
	select {
	case <-frames: // initial state_update
	case <-time.After(3 * time.Second):
		t.Fatal("no initial state_update")
	}

	for i := 0; i < 2; i++ {
		agentID := launchAndWaitIdle(t, ts, "impl", "tmpproj")
		resp, body := post(t, ts.URL+"/api/sessions/"+agentID+"/prompt", map[string]string{"text": "run ls"})
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("agent %d prompt status = %d: %s", i+1, resp.StatusCode, body)
		}

		pr := waitForEventType(t, frames, "permission_request")
		var prd runtime.PermissionRequestData
		if err := json.Unmarshal(pr.Data, &prd); err != nil {
			t.Fatalf("agent %d permission request: %v", i+1, err)
		}
		resp, body = post(t, ts.URL+"/api/sessions/"+agentID+"/permission", map[string]string{
			"tool_call_id": prd.ToolCallID,
			"decision":     "deny",
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("agent %d deny status = %d: %s", i+1, resp.StatusCode, body)
		}

		waitForEventType(t, frames, "turn_end")
		status, err := srv.stateStore.ReadStatus(agentID)
		if err != nil {
			t.Fatalf("agent %d read status: %v", i+1, err)
		}
		if status.State != "idle" {
			t.Fatalf("agent %d status after denied turn_end = %q, want idle", i+1, status.State)
		}
	}
}

func TestCrashMidTurnPersistsDeliveredTranscript(t *testing.T) {
	fake := buildFakeACP(t)
	t.Setenv("FAKEACP_SCENARIO", "crash_midturn")

	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(fake)
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}

	ts := httptest.NewServer(srv.routes())
	defer ts.Close()
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })

	resp, body := post(t, ts.URL+"/api/sessions", map[string]string{"role": "impl", "project": "tmpproj"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch status = %d: %s", resp.StatusCode, body)
	}
	var launched sessionResponse
	json.Unmarshal(body, &launched)
	agentID := launched.Agent.AgentID

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	frames := streamSSE(t, ctx, ts.URL+"/api/events")
	<-frames // initial state_update replay

	resp, body = post(t, ts.URL+"/api/sessions/"+agentID+"/prompt", map[string]string{"text": "crash"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("prompt status = %d: %s", resp.StatusCode, body)
	}
	waitForEventType(t, frames, "assistant_text")
	waitForEventType(t, frames, "turn_end")

	r, err := http.Get(ts.URL + "/api/sessions/" + agentID + "/transcript")
	if err != nil {
		t.Fatalf("GET transcript: %v", err)
	}
	defer r.Body.Close()
	data := make([]byte, 8192)
	n, _ := r.Body.Read(data)
	body = data[:n]
	if r.StatusCode != http.StatusOK {
		t.Fatalf("transcript status = %d: %s", r.StatusCode, body)
	}
	if !bytes.Contains(body, []byte("about to crash")) {
		t.Fatalf("transcript missing pre-crash delivered text: %s", body)
	}
	if !bytes.Contains(body, []byte(`"type":"user_text"`)) || !bytes.Contains(body, []byte(`"text":"crash"`)) {
		t.Fatalf("transcript missing durable user prompt: %s", body)
	}
	raw, err := os.ReadFile(filepath.Join(srv.configStore.Home(), "sessions", agentID, "transcript.ndjson"))
	if err != nil {
		t.Fatalf("read raw transcript: %v", err)
	}
	if !bytes.Contains(raw, []byte("about to crash")) {
		t.Fatalf("raw transcript missing pre-crash delivered text: %s", raw)
	}
	if !bytes.Contains(raw, []byte(`"type":"user_text"`)) {
		t.Fatalf("raw transcript missing durable user prompt: %s", raw)
	}
}

// TestLaunchValidationErrors covers the §7.7 error envelope on bad input.
func TestLaunchValidationErrors(t *testing.T) {
	srv := testServer(t, true)
	ts := httptest.NewServer(srv.routes())
	defer ts.Close()

	resp, body := post(t, ts.URL+"/api/sessions", map[string]string{"role": "nope", "project": "nope"})
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("unknown role status = %d, want 422: %s", resp.StatusCode, body)
	}
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	json.Unmarshal(body, &env)
	if env.Error.Code != "validation" {
		t.Fatalf("error code = %q, want validation: %s", env.Error.Code, body)
	}

	// Unknown agent control → 404.
	resp, _ = post(t, ts.URL+"/api/sessions/a_missing/prompt", map[string]string{"text": "hi"})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("prompt unknown agent status = %d, want 404", resp.StatusCode)
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// launchAndWaitIdle launches an agent and waits for the idle state_update before returning.
func launchAndWaitIdle(t *testing.T, ts *httptest.Server, role, project string) string {
	t.Helper()
	resp, body := post(t, ts.URL+"/api/sessions", map[string]string{"role": role, "project": project})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch status = %d: %s", resp.StatusCode, body)
	}
	var launched sessionResponse
	json.Unmarshal(body, &launched)
	if launched.Agent.AgentID == "" {
		t.Fatalf("bad launch response: %s", body)
	}
	return launched.Agent.AgentID
}

// TestResumeHappyPath exercises the full stop→resume lifecycle:
//   - agent_id unchanged after resume
//   - running.session_id is different (new ACP session)
//   - GET /transcript?include_meta=true contains prior events + session_meta with resumed_at
//   - resumed:true in resume response (techspec §11.3)
func TestResumeHappyPath(t *testing.T) {
	fake := buildFakeACP(t)
	t.Setenv("FAKEACP_SCENARIO", "stream_text")

	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(fake)
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}

	ts := httptest.NewServer(srv.routes())
	defer ts.Close()
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })

	// 1. Launch and open SSE stream.
	agentID := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	frames := streamSSE(t, ctx, ts.URL+"/api/events")
	select {
	case <-frames:
	case <-time.After(3 * time.Second):
		t.Fatal("no initial state_update")
	}

	// 2. Send a prompt and wait for turn_end so the transcript has events.
	resp, body := post(t, ts.URL+"/api/sessions/"+agentID+"/prompt", map[string]string{"text": "hello"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("prompt status = %d: %s", resp.StatusCode, body)
	}
	waitForEventType(t, frames, "turn_end")

	// 3. Capture first running.session_id from GET /api/sessions.
	firstSessionID := func() string {
		r, err := http.Get(ts.URL + "/api/sessions")
		if err != nil {
			t.Fatalf("get sessions: %v", err)
		}
		defer r.Body.Close()
		var sessions []struct {
			AgentID string `json:"agent_id"`
			Running *struct {
				SessionID string `json:"session_id"`
			} `json:"running,omitempty"`
		}
		json.NewDecoder(r.Body).Decode(&sessions)
		for _, s := range sessions {
			if s.AgentID == agentID && s.Running != nil {
				return s.Running.SessionID
			}
		}
		return ""
	}()
	if firstSessionID == "" {
		t.Fatal("could not get first session_id from /api/sessions")
	}

	// 4. Stop the agent.
	resp, body = post(t, ts.URL+"/api/sessions/"+agentID+"/stop", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stop status = %d: %s", resp.StatusCode, body)
	}

	// 5. Resume.
	resp, body = post(t, ts.URL+"/api/sessions/"+agentID+"/resume", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("resume status = %d: %s", resp.StatusCode, body)
	}
	var resumed struct {
		Agent struct {
			AgentID string `json:"agent_id"`
		} `json:"agent"`
		Running *struct {
			SessionID string `json:"session_id"`
		} `json:"running"`
		Resumed bool `json:"resumed"`
	}
	if err := json.Unmarshal(body, &resumed); err != nil {
		t.Fatalf("resume body JSON: %v", err)
	}
	if resumed.Agent.AgentID != agentID {
		t.Fatalf("resume agent_id = %q, want %q", resumed.Agent.AgentID, agentID)
	}
	if !resumed.Resumed {
		t.Fatal("resume response: resumed = false, want true")
	}
	if resumed.Running == nil || resumed.Running.SessionID == "" {
		t.Fatalf("resume response missing running.session_id: %s", body)
	}
	if resumed.Running.SessionID == firstSessionID {
		t.Fatalf("resume running.session_id = %q, want different from first %q", resumed.Running.SessionID, firstSessionID)
	}

	// 6. GET /transcript?include_meta=true: prior events + new session_meta with resumed_at.
	r, err := http.Get(ts.URL + "/api/sessions/" + agentID + "/transcript?include_meta=true")
	if err != nil {
		t.Fatalf("get transcript with metadata: %v", err)
	}
	defer r.Body.Close()
	var txBody []byte
	buf := make([]byte, 32*1024)
	for {
		n, err := r.Body.Read(buf)
		txBody = append(txBody, buf[:n]...)
		if err != nil {
			break
		}
	}
	if r.StatusCode != http.StatusOK {
		t.Fatalf("transcript status = %d: %s", r.StatusCode, txBody)
	}
	// Should contain two session_meta entries (launch + resume).
	if count := bytes.Count(txBody, []byte(`"session_meta"`)); count < 2 {
		t.Fatalf("transcript has %d session_meta events, want >=2: %s", count, txBody)
	}
	// The resume session_meta must carry resumed_at.
	if !bytes.Contains(txBody, []byte(`"resumed_at"`)) {
		t.Fatalf("transcript missing resumed_at field: %s", txBody)
	}
	// Prior events (assistant_text from the stream_text scenario) must be present.
	if !bytes.Contains(txBody, []byte("Sure")) {
		t.Fatalf("transcript missing pre-stop assistant_text content: %s", txBody)
	}
	// The default chat read and the windowed phone read keep only the resume
	// boundary, so rows the previous runtime owned close on reload (TASK-STOP-6).
	for _, query := range []string{"", "?limit=50"} {
		_, plain := getJSON(t, ts.URL+"/api/sessions/"+agentID+"/transcript"+query)
		var read struct {
			Events []struct {
				Type string          `json:"type"`
				Data json.RawMessage `json:"data"`
			} `json:"events"`
		}
		if err := json.Unmarshal(plain, &read); err != nil {
			t.Fatalf("transcript%s JSON: %v", query, err)
		}
		var markers []string
		for _, ev := range read.Events {
			if ev.Type == "session_meta" {
				markers = append(markers, string(ev.Data))
			}
		}
		if len(markers) != 1 || !strings.HasPrefix(markers[0], `{"resumed_at":"`) || strings.Contains(markers[0], "session_id") {
			t.Fatalf("transcript%s session_meta = %v, want one resumed_at-only marker", query, markers)
		}
	}

	// 7. After resume, send a prompt; seq must continue monotonically past the pre-resume max.
	frames2 := streamSSE(t, ctx, ts.URL+"/api/events")
	select {
	case <-frames2:
	case <-time.After(3 * time.Second):
		t.Fatal("no state_update after resume SSE open")
	}
	resp, body = post(t, ts.URL+"/api/sessions/"+agentID+"/prompt", map[string]string{"text": "hello again"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("post-resume prompt status = %d: %s", resp.StatusCode, body)
	}
	waitForEventType(t, frames2, "turn_end")

	// Read transcript again and verify seq is monotonically increasing.
	r2, err := http.Get(ts.URL + "/api/sessions/" + agentID + "/transcript?include_meta=true")
	if err != nil {
		t.Fatalf("get resumed transcript with metadata: %v", err)
	}
	defer r2.Body.Close()
	var txBody2 []byte
	for {
		n, err := r2.Body.Read(buf)
		txBody2 = append(txBody2, buf[:n]...)
		if err != nil {
			break
		}
	}
	var txResp struct {
		Events []struct {
			Seq int64 `json:"seq"`
		} `json:"events"`
	}
	if err := json.Unmarshal(txBody2, &txResp); err != nil {
		t.Fatalf("transcript JSON: %v", err)
	}
	for i := 1; i < len(txResp.Events); i++ {
		if txResp.Events[i].Seq <= txResp.Events[i-1].Seq {
			t.Fatalf("seq not monotonic at index %d: seq[%d]=%d <= seq[%d]=%d",
				i, i, txResp.Events[i].Seq, i-1, txResp.Events[i-1].Seq)
		}
	}
}

// FS-09.R4/R42: an unchanged resume reuses the effort frozen with the session;
// later catalog edits only affect future launches.
func TestResumeKeepsFrozenEffortAfterCatalogEdit(t *testing.T) {
	fake := buildFakeACP(t)
	t.Setenv("FAKEACP_SCENARIO", "stream_text")

	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(fake)
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}

	ts := httptest.NewServer(srv.routes())
	defer ts.Close()
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })

	resp, body := post(t, ts.URL+"/api/sessions", map[string]string{
		"role": "impl", "project": "tmpproj", "effort": "high",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch status = %d: %s", resp.StatusCode, body)
	}
	var launched sessionResponse
	if err := json.Unmarshal(body, &launched); err != nil {
		t.Fatalf("decode launch: %v", err)
	}
	if resp, body = post(t, ts.URL+"/api/sessions/"+launched.Agent.AgentID+"/stop", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("stop status = %d: %s", resp.StatusCode, body)
	}

	backends, err := srv.configStore.ReadBackends()
	if err != nil {
		t.Fatalf("ReadBackends: %v", err)
	}
	claude := backends.Backends["claude"]
	sonnet := claude.Models["sonnet"]
	sonnet.Efforts = []string{"low"}
	sonnet.DefaultEffort = "low"
	claude.Models["sonnet"] = sonnet
	backends.Backends["claude"] = claude
	if err := srv.configStore.WriteBackends(backends); err != nil {
		t.Fatalf("WriteBackends: %v", err)
	}

	resp, body = post(t, ts.URL+"/api/sessions/"+launched.Agent.AgentID+"/resume", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("resume status = %d, want 200: %s", resp.StatusCode, body)
	}
}

// TestResumeAlreadyRunning returns 409 when the agent is still active.
func TestResumeAlreadyRunning(t *testing.T) {
	fake := buildFakeACP(t)
	t.Setenv("FAKEACP_SCENARIO", "stream_text")

	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(fake)
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}

	ts := httptest.NewServer(srv.routes())
	defer ts.Close()
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })

	agentID := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	// Agent is still running — resume must 409.
	resp, body := post(t, ts.URL+"/api/sessions/"+agentID+"/resume", nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("resume while running: status = %d, want 409: %s", resp.StatusCode, body)
	}
	var errEnv struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	json.Unmarshal(body, &errEnv)
	if errEnv.Error.Code != "conflict" {
		t.Fatalf("error code = %q, want conflict", errEnv.Error.Code)
	}
}

// TestResumeNoPersistedSession returns 422 when there is no sessions row.
func TestResumeNoPersistedSession(t *testing.T) {
	srv := testServer(t, true)

	ts := httptest.NewServer(srv.routes())
	defer ts.Close()

	// Write an agent row but no sessions row.
	if err := srv.stateStore.WriteAgent(mustAgent()); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}

	resp, body := post(t, ts.URL+"/api/sessions/a_nopersist/resume", nil)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("resume no session: status = %d, want 422: %s", resp.StatusCode, body)
	}
	var errEnv struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	json.Unmarshal(body, &errEnv)
	if errEnv.Error.Code != "validation" {
		t.Fatalf("error code = %q, want validation", errEnv.Error.Code)
	}
}

// TestResumeUnknownAgent returns 404 for an unknown agent_id.
func TestResumeUnknownAgent(t *testing.T) {
	srv := testServer(t, true)
	ts := httptest.NewServer(srv.routes())
	defer ts.Close()

	resp, body := post(t, ts.URL+"/api/sessions/a_ghost/resume", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("resume unknown: status = %d, want 404: %s", resp.StatusCode, body)
	}
}

// TestStopIdempotent verifies that stopping an already-stopped (but known)
// agent reads as success, while an unknown id still 404s.
func TestStopIdempotent(t *testing.T) {
	fake := buildFakeACP(t)
	t.Setenv("FAKEACP_SCENARIO", "stream_text")

	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(fake)
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}

	ts := httptest.NewServer(srv.routes())
	defer ts.Close()
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })

	agentID := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	// First stop succeeds.
	resp, body := post(t, ts.URL+"/api/sessions/"+agentID+"/stop", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("first stop status = %d, want 200: %s", resp.StatusCode, body)
	}

	// Repeated stop on the known-but-stopped agent is idempotent success.
	resp, body = post(t, ts.URL+"/api/sessions/"+agentID+"/stop", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("second stop status = %d, want 200 (idempotent): %s", resp.StatusCode, body)
	}
	var stopped struct {
		Stopped bool `json:"stopped"`
	}
	json.Unmarshal(body, &stopped)
	if !stopped.Stopped {
		t.Fatalf("second stop body = %s, want stopped:true", body)
	}

	// Unknown id still 404s.
	resp, _ = post(t, ts.URL+"/api/sessions/a_ghost/stop", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("stop unknown agent status = %d, want 404", resp.StatusCode)
	}
}

func TestStopExpectedGenerationRejectsReplacement(t *testing.T) {
	srv, ts, id := cloneServer(t, nil)
	stop := ts.URL + "/api/sessions/" + id + "/stop"
	currentGeneration := func() string {
		t.Helper()
		for _, update := range srv.eventBus.Snapshot() {
			if update.AgentID == id && update.Running && update.Generation != "" {
				return update.Generation
			}
		}
		t.Fatal("running agent has no published generation")
		return ""
	}
	original := currentGeneration()
	if resp, body := post(t, stop, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("stop original: %d %s", resp.StatusCode, body)
	}
	if resp, body := post(t, ts.URL+"/api/sessions/"+id+"/resume", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("resume: %d %s", resp.StatusCode, body)
	}
	replacement := currentGeneration()
	if replacement == original {
		t.Fatal("resume did not publish a new generation")
	}
	if resp, body := post(t, stop+"?expected_generation="+original, nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("stop original after resume: %d %s", resp.StatusCode, body)
	}
	if got := srv.registry.Generation(id); got != replacement {
		t.Fatalf("stale stop changed the replacement generation to %q", got)
	}
	if resp, body := post(t, stop+"?expected_generation="+replacement, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("stop replacement: %d %s", resp.StatusCode, body)
	}
	if srv.registry.Owns(id) {
		t.Fatal("fresh stop left the replacement running")
	}
}

// TestStopRemovesHookSettings verifies the per-agent hook settings file written
// at launch is deleted on stop, so the registration artifact is not orphaned
// (review fix: shared lifecycle with the messaging MCP registration).
func TestStopRemovesHookSettings(t *testing.T) {
	fake := buildFakeACP(t)
	t.Setenv("FAKEACP_SCENARIO", "stream_text")

	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(fake)
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}

	ts := httptest.NewServer(srv.routes())
	defer ts.Close()
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })

	agentID := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	// The settings file is written at launch regardless of interface.
	settingsPath := filepath.Join(srv.configStore.Home(), "hooks", "agents", agentID+".json")
	if _, err := os.Stat(settingsPath); err != nil {
		t.Fatalf("settings file not written at launch: %v", err)
	}

	resp, body := post(t, ts.URL+"/api/sessions/"+agentID+"/stop", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stop status = %d, want 200: %s", resp.StatusCode, body)
	}
	if _, err := os.Stat(settingsPath); !os.IsNotExist(err) {
		t.Fatalf("settings file still present after stop (err=%v); want removed", err)
	}
}

func mustAgent() state.Agent {
	return state.Agent{
		AgentID: "a_nopersist", Name: "Ghost", Role: "impl", Project: "tmpproj",
		Backend: "claude", Model: "sonnet", Interface: "chat",
		CreatedAt: time.Now(),
	}
}

// TestAvailableCommandsSnapshotEndpoint drives the composer `#` read path end to
// end (TS-03.R24, TS-04.R24, FS-03.A17): a fake ACP session publishes a command
// list on session/new; GET /available-commands returns that live snapshot with
// the advertised names and the optional input hint, including a Codex-style
// `$skill`. The empty replacement case is covered by the runtime unit test.
func TestAvailableCommandsSnapshotEndpoint(t *testing.T) {
	fake := buildFakeACP(t)
	t.Setenv("FAKEACP_SCENARIO", "stream_text")
	t.Setenv("FAKEACP_COMMANDS", `[{"name":"review","description":"Review code","input":{"hint":"branch"}},{"name":"$plan","description":"Plan work"}]`)

	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(fake)
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}

	ts := httptest.NewServer(srv.routes())
	defer ts.Close()
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })

	agentID := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	r, err := http.Get(ts.URL + "/api/sessions/" + agentID + "/available-commands")
	if err != nil {
		t.Fatalf("get available-commands: %v", err)
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", r.StatusCode)
	}
	var resp struct {
		AgentID  string `json:"agent_id"`
		Commands []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			InputHint   string `json:"input_hint"`
		} `json:"commands"`
	}
	if err := json.NewDecoder(r.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Commands) != 2 {
		t.Fatalf("commands = %+v, want 2", resp.Commands)
	}
	if resp.Commands[0].Name != "review" || resp.Commands[0].InputHint != "branch" {
		t.Fatalf("command[0] = %+v, want review/branch", resp.Commands[0])
	}
	if resp.Commands[1].Name != "$plan" {
		t.Fatalf("command[1] = %+v, want $plan", resp.Commands[1])
	}
}
