package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/config"
	rt "github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func writeProviderExe(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func setBackendProvider(t *testing.T, srv *Server, id, mode string, env map[string]string) {
	t.Helper()
	backends, err := srv.configStore.ReadBackends()
	if err != nil {
		t.Fatal(err)
	}
	be := backends.Backends[id]
	be.ProviderMode = mode
	be.Env = env
	backends.Backends[id] = be
	if err := srv.configStore.WriteBackends(backends); err != nil {
		t.Fatal(err)
	}
}

// FS-09.A37/A45, TS-04.R71/R75: every lifecycle composer — launch, terminal,
// pipeline launch, resume, wake/continuation, switch — pins the adapter (and
// the Claude terminal argv) to the one shared installed selection.
func TestProviderSelectionReachesEveryLifecycleComposer(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	agent, _ := srv.stateStore.ReadAgent(id)
	snap, _ := srv.stateStore.ReadSession(id)
	terminalAgent, terminalSnap := agent, snap
	terminalAgent.Interface, terminalSnap.Interface = "terminal", "terminal"

	backendExe := writeProviderExe(t, filepath.Join(t.TempDir(), "claude"))
	setBackendProvider(t, srv, agent.Backend, "", map[string]string{"CLAUDE_CODE_EXECUTABLE": backendExe})

	composers := []struct {
		name    string
		compose func(t *testing.T) (rt.LaunchSpec, *rt.APIError)
	}{
		{"launch", func(t *testing.T) (rt.LaunchSpec, *rt.APIError) {
			spec, _, ae := srv.composeLaunch(t.Context(), launchRequest{Role: "impl", Project: "tmpproj"})
			return spec, ae
		}},
		{"terminal launch", func(t *testing.T) (rt.LaunchSpec, *rt.APIError) {
			spec, _, ae := srv.composeLaunch(t.Context(), launchRequest{Role: "impl", Project: "tmpproj", Interface: "terminal"})
			return spec, ae
		}},
		{"pipeline launch", func(t *testing.T) (rt.LaunchSpec, *rt.APIError) {
			spec, _, ae := srv.composeLaunchWithOptions(t.Context(), launchRequest{Role: "impl", Project: "tmpproj", Interface: "chat"}, launchOptions{Generation: "gen_stage"})
			return spec, ae
		}},
		{"resume", func(t *testing.T) (rt.LaunchSpec, *rt.APIError) {
			be, model := currentBackend(t, srv, agent.Backend, agent.Model)
			return srv.composeResumeSpec(agent, snap, be, model)
		}},
		{"terminal resume", func(t *testing.T) (rt.LaunchSpec, *rt.APIError) {
			be, model := currentBackend(t, srv, agent.Backend, agent.Model)
			return srv.composeResumeSpec(terminalAgent, terminalSnap, be, model)
		}},
		{"wake/continuation", func(t *testing.T) (rt.LaunchSpec, *rt.APIError) {
			be, model := currentBackend(t, srv, agent.Backend, agent.Model)
			return srv.composeResumeSpecWithGeneration(agent, snap, be, model, "gen_continue")
		}},
		{"switch", func(t *testing.T) (rt.LaunchSpec, *rt.APIError) {
			return srv.composeSwitchSpec(agent, "")
		}},
		{"terminal switch", func(t *testing.T) (rt.LaunchSpec, *rt.APIError) {
			return srv.composeSwitchSpec(terminalAgent, "")
		}},
	}
	for _, c := range composers {
		t.Run(c.name, func(t *testing.T) {
			spec, ae := c.compose(t)
			spec = mustCompose(t, spec, ae)
			if got := envValue(spec.StartEnv(), "CLAUDE_CODE_EXECUTABLE"); got != backendExe {
				t.Errorf("adapter executable = %q, want %q", got, backendExe)
			}
			if spec.ProviderExecutable != backendExe {
				t.Errorf("terminal executable = %q, want %q", spec.ProviderExecutable, backendExe)
			}
		})
	}
	be, _ := currentBackend(t, srv, agent.Backend, agent.Model)
	if be.Env["CLAUDE_CODE_EXECUTABLE"] != backendExe {
		t.Fatalf("stored override changed: %v", be.Env)
	}
}

func currentBackend(t *testing.T, srv *Server, backendID, modelID string) (config.Backend, config.Model) {
	t.Helper()
	backends, err := srv.configStore.ReadBackends()
	if err != nil {
		t.Fatal(err)
	}
	be := backends.Backends[backendID]
	return be, be.Models[modelID]
}

// FS-09.A38/A47: a missing provider fails launch before any registration, a
// switch before stopping the working runtime, and a resume without replacing
// the conversation.
func TestMissingProviderFailsBeforeSideEffects(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	agent, _ := srv.stateStore.ReadAgent(id)
	before, _ := srv.stateStore.ReadSession(id)
	sessionBefore := runningSessionID(t, srv, id)

	setBackendProvider(t, srv, agent.Backend, "", map[string]string{"CLAUDE_CODE_EXECUTABLE": "/missing/claude"})

	if _, _, ae := srv.composeLaunch(t.Context(), launchRequest{Role: "impl", Project: "tmpproj"}); ae == nil || ae.Code != rt.CodeProviderExecutableMissing || ae.HTTPStatus() != 422 {
		t.Fatalf("launch error = %+v", ae)
	}
	if ae := srv.validateSwitchTarget(agent); ae == nil || ae.Code != rt.CodeProviderExecutableMissing {
		t.Fatalf("switch pre-stop validation = %+v", ae)
	}
	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"model": agent.Model, "interface": "terminal"})
	if resp.StatusCode != 422 || apiErrorCode(t, body) != rt.CodeProviderExecutableMissing {
		t.Fatalf("switch = %d %s", resp.StatusCode, body)
	}
	if got := runningSessionID(t, srv, id); got != sessionBefore {
		t.Fatalf("working runtime was replaced: %q -> %q", sessionBefore, got)
	}

	be, model := currentBackend(t, srv, agent.Backend, agent.Model)
	if _, ae := srv.composeResumeSpec(agent, before, be, model); ae == nil || ae.Code != rt.CodeProviderExecutableMissing || ae.Details["source"] != "backend" {
		t.Fatalf("resume error = %+v", ae)
	}
	after, _ := srv.stateStore.ReadSession(id)
	if after.LastSessionID != before.LastSessionID {
		t.Fatalf("native identity changed: %q -> %q", before.LastSessionID, after.LastSessionID)
	}
}

func TestRequiredProviderSettingRefusalAllowsLaunchAndResumeRetry(t *testing.T) {
	srv, ts := switchTestServer(t)
	launch := ts.URL + "/api/sessions"
	req := map[string]string{"role": "impl", "project": "tmpproj", "effort": "high"}
	assertRefusal := func(url string, body any) {
		t.Helper()
		resp, raw := post(t, url, body)
		if resp.StatusCode != http.StatusUnprocessableEntity || apiErrorCode(t, raw) != rt.CodeProviderSettingRefused || !strings.Contains(string(raw), "effort") {
			t.Fatalf("setting refusal = %d %s", resp.StatusCode, raw)
		}
	}

	t.Setenv("FAKEACP_MISSING_OPTION", "effort")
	assertRefusal(launch, req)
	if agents, err := srv.stateStore.ListAgents(); err != nil || len(agents) != 0 {
		t.Fatalf("failed launch left agents: %v, %v", agents, err)
	}

	t.Setenv("FAKEACP_MISSING_OPTION", "")
	resp, raw := post(t, launch, req)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch retry = %d %s", resp.StatusCode, raw)
	}
	var launched sessionResponse
	if err := json.Unmarshal(raw, &launched); err != nil || launched.Agent.AgentID == "" {
		t.Fatalf("launch retry response = %s, %v", raw, err)
	}
	id := launched.Agent.AgentID
	if resp, raw := post(t, launch+"/"+id+"/stop", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("stop = %d %s", resp.StatusCode, raw)
	}
	before, err := srv.stateStore.ReadSession(id)
	if err != nil || before.LastSessionID == "" {
		t.Fatalf("pre-resume session = %+v, %v", before, err)
	}

	t.Setenv("FAKEACP_MISSING_OPTION", "effort")
	resume := launch + "/" + id + "/resume"
	assertRefusal(resume, nil)
	after, err := srv.stateStore.ReadSession(id)
	if err != nil || after.LastSessionID != before.LastSessionID || srv.registry.Owns(id) {
		t.Fatalf("refused resume changed session: %+v, %v", after, err)
	}

	task := newAgentTask(t, srv, id, "retry effort")
	parked := dispatchUntilTaskState(t, srv, task.TaskID, state.TaskDependencyFailed)
	if !strings.Contains(parked.AttentionReason, "effort") || !strings.Contains(parked.AttentionReason, "backend") {
		t.Fatalf("stopped task wake lost the setting refusal: %+v", parked)
	}

	t.Setenv("FAKEACP_MISSING_OPTION", "")
	if resp, raw := post(t, resume, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("resume retry = %d %s", resp.StatusCode, raw)
	}
}

// FS-09.R74/A43, TS-04.R76: a phone launch that hits a missing provider gets
// the typed code and desktop Settings guidance, but no executable path.
func TestRemoteProviderErrorsRedactPaths(t *testing.T) {
	s := testServer(t, true)
	if err := s.configStore.WriteProject("my-app", config.Project{Title: "App", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if err := s.configStore.WriteRole("impl", config.Role{Title: "Impl"}); err != nil {
		t.Fatal(err)
	}
	backends, _ := s.configStore.ReadBackends()
	id := s.defaultBackendIDFor(t, backends)
	setBackendProvider(t, s, id, "", map[string]string{"CLAUDE_CODE_EXECUTABLE": "/Users/secret/bin/claude"})
	h := s.remoteRoutes(testDomain, testWhoIs(map[string]string{"100.64.0.2:5000": "n"}))
	token := pairTestDevice(t, s, "d1", "n")

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, phoneRequest(http.MethodPost, "/api/sessions", `{"role":"impl","project":"my-app"}`, token))
	if rec.Code != 422 || errorCode(t, rec) != rt.CodeProviderExecutableMissing {
		t.Fatalf("phone launch = %d %s", rec.Code, rec.Body)
	}
	if body := rec.Body.String(); strings.Contains(body, "/Users/secret") || !strings.Contains(body, "Fix or clear the override in Chuck Settings on the "+hostNoun) {
		t.Fatalf("phone error leaked a path or lacks guidance: %s", body)
	}
	// The desktop route keeps the path for repair.
	ts := httptest.NewServer(s.routes())
	t.Cleanup(ts.Close)
	_, body := post(t, ts.URL+"/api/sessions", map[string]string{"role": "impl", "project": "my-app"})
	if !strings.Contains(string(body), "/Users/secret/bin/claude") {
		t.Fatalf("desktop error lost the path: %s", body)
	}
}

// TS-04.R76, FS-09.R77: a too-old Claude keeps its selected source through
// the desktop envelope and the phone rewrite, which names that source's repair
// without the desktop path.
func TestProviderIncompatibleErrorCarriesSource(t *testing.T) {
	for _, tc := range []struct {
		source, phone string
	}{
		{"detected", "Claude Code on the HOST is 2.1.100; this request needs 2.1.300 or newer. Update Claude Code on the HOST, then retry."},
		{"backend", "Claude Code on the HOST is 2.1.100; this request needs 2.1.300 or newer. Update Claude Code on the HOST, then retry."},
	} {
		tooOld := &rt.ProviderTooOldError{Have: "2.1.100", Need: "2.1.300", Source: tc.source}
		ae := providerIncompatibleError(fmt.Errorf("%w; update the Claude Code at /Users/secret/bin/claude, then retry", tooOld))
		if ae.Details["source"] != tc.source {
			t.Fatalf("%s: desktop details = %v", tc.source, ae.Details)
		}
		desktop, err := json.Marshal(map[string]any{"error": ae})
		if err != nil {
			t.Fatal(err)
		}
		phone := string(remoteProviderError(desktop))
		if !strings.Contains(phone, strings.ReplaceAll(tc.phone, "HOST", hostNoun)) || !strings.Contains(phone, `"source":"`+tc.source+`"`) || strings.Contains(phone, "/Users/secret") {
			t.Fatalf("%s: phone error = %s", tc.source, phone)
		}
	}
}

func (s *Server) defaultBackendIDFor(t *testing.T, b config.BackendsConfig) string {
	t.Helper()
	for id, be := range b.Backends {
		if be.Default {
			if be.Type != "claude-acp" {
				t.Skipf("default backend is %s", be.Type)
			}
			return id
		}
	}
	t.Fatal("no default backend")
	return ""
}

func TestMountFailurePreservesAdapterRepair(t *testing.T) {
	p, _ := providerexec.AdapterForBackendType("antigravity-acp")
	const problem = "Check /proc/self/mounts inside Ubuntu and retry."
	ae := providerSelectionError(providerexec.Selection{Provider: p, Source: providerexec.SourceDetected, State: providerexec.StateInvalid, Problem: problem})
	if ae == nil || ae.Code != rt.CodeProviderExecutableInvalid || ae.Message != problem || ae.Details["source"] != providerexec.SourceDetected {
		t.Fatalf("mount failure: %+v", ae)
	}
}

// TS-04.R115: Antigravity launches the executable the shared discovery finds,
// including ~/.local/bin under a sparse PATH; a missing install is a typed,
// pre-side-effect error that names agy and its sign-in.
func TestAntigravityLaunchLayerResolvesAgy(t *testing.T) {
	saved := providerexec.SystemDirs
	providerexec.SystemDirs = nil
	t.Cleanup(func() { providerexec.SystemDirs = saved })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin")
	starter, _ := config.StarterBackend("antigravity-acp")
	model := starter.Models[starter.DefaultModel]

	_, _, ae := providerLaunchLayer(starter, model)
	if ae == nil || ae.Code != rt.CodeProviderExecutableMissing || !strings.Contains(ae.Message, "`agy`") {
		t.Fatalf("missing agy = %+v, want provider_executable_missing naming agy", ae)
	}

	exe := writeProviderExe(t, filepath.Join(home, ".local", "bin", "agy"))
	env, sel, ae := providerLaunchLayer(starter, model)
	if ae != nil || sel.Path != exe || len(env) != 0 {
		t.Fatalf("layer = %v sel=%+v err=%+v, want the installed agy and no env override", env, sel, ae)
	}
}
