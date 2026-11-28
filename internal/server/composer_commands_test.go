package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// liveTerminalRuntime owns a running non-chat agent without spawning a
// terminal; only the lifecycle calls a launch makes are implemented.
type liveTerminalRuntime struct{ runtime.Runtime }

func (liveTerminalRuntime) Start(_ context.Context, spec runtime.LaunchSpec) (*runtime.Handle, error) {
	return &runtime.Handle{AgentID: spec.Agent.AgentID}, nil
}

func (liveTerminalRuntime) Stop(context.Context, string) error { return nil }

type composerCommandsBody struct {
	AgentID     string                `json:"agent_id"`
	Commands    []runtime.CommandItem `json:"commands"`
	InlineNames *bool                 `json:"inline_names"`
}

func decodeComposerCommands(t *testing.T, rec *httptest.ResponseRecorder) composerCommandsBody {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s, want 200", rec.Code, rec.Body)
	}
	var body composerCommandsBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
	if body.Commands == nil {
		t.Fatalf("commands must be an array, got %s", rec.Body)
	}
	return body
}

func commandNames(items []runtime.CommandItem) []string {
	out := []string{}
	for _, c := range items {
		out = append(out, c.Name)
	}
	return out
}

// TestComposerCommandProjection covers the adapter matrix of the opt-in
// composer projection, including adapters without inline names (TS-03.R95).
func TestComposerCommandProjection(t *testing.T) {
	mixed := []runtime.CommandItem{{Name: "help"}, {Name: "$review", Description: "Review"}, {Name: "$"}, {Name: "init"}}
	cases := []struct {
		adapter string
		want    []string
		inline  bool
	}{
		{"codex-acp", []string{"$review"}, true},
		{"claude-acp", []string{"help", "$review", "$", "init"}, true},
		{"opencode-acp", []string{"help", "$review", "$", "init"}, false},
		{"", []string{"help", "$review", "$", "init"}, false},
	}
	for _, tc := range cases {
		got, inline := composerCommands(tc.adapter, mixed)
		if !reflect.DeepEqual(commandNames(got), tc.want) || inline != tc.inline {
			t.Errorf("%s: %v inline=%v, want %v inline=%v", tc.adapter, commandNames(got), inline, tc.want, tc.inline)
		}
	}
	if got, inline := composerCommands("codex-acp", []runtime.CommandItem{{Name: "help"}}); got == nil || len(got) != 0 || !inline {
		t.Fatalf("codex without skills = %#v inline=%v, want empty array with inline names", got, inline)
	}
}

// TestComposerCommandsThroughBothListeners drives live fake ACP snapshots
// through the loopback and paired-phone routes: a custom Codex backend ID
// projects to skills only, Claude keeps its combined list, the unqualified GET
// is unchanged, and the phone receives the same projection and typed errors
// while workspace search stays refused (TS-03.R95, TS-13.R32, FS-20.R57).
func TestComposerCommandsThroughBothListeners(t *testing.T) {
	fake := buildFakeACP(t)
	t.Setenv("FAKEACP_SCENARIO", "stream_text")
	t.Setenv("FAKEACP_COMMANDS", `[{"name":"help","description":"Help"},{"name":"$review","description":"Review code","input":{"hint":"branch"}}]`)

	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(fake)
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}
	if err := srv.configStore.WriteBackends(config.BackendsConfig{Version: 2, Backends: map[string]config.Backend{
		"my-codex": {Name: "My Codex", Type: "codex-acp", Default: true, DefaultModel: "gpt-5", Models: map[string]config.Model{
			"gpt-5": {Name: "GPT-5", Model: "gpt-5"},
		}},
		"claude": {Name: "Claude", Type: "claude-acp", DefaultModel: "sonnet", Models: map[string]config.Model{
			"sonnet": {Name: "Sonnet", Model: "sonnet"},
		}},
	}}); err != nil {
		t.Fatalf("WriteBackends: %v", err)
	}
	ts := httptest.NewServer(srv.routes())
	t.Cleanup(ts.Close)
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })

	launch := func(backend, model string) string {
		t.Helper()
		resp, body := post(t, ts.URL+"/api/sessions", map[string]any{"role": "impl", "project": "tmpproj", "backend": backend, "model": model})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("launch %s status = %d: %s", backend, resp.StatusCode, body)
		}
		var launched sessionResponse
		if err := json.Unmarshal(body, &launched); err != nil {
			t.Fatalf("decode launch: %v", err)
		}
		return launched.Agent.AgentID
	}
	codexID := launch("my-codex", "gpt-5")
	claudeID := launch("claude", "sonnet")

	local := srv.routes()
	phone := srv.remoteRoutes(testDomain, testWhoIs(map[string]string{"100.64.0.2:5000": "n"}))
	token := pairTestDevice(t, srv, "d1", "n")
	viaPhone := func(path, tok string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		phone.ServeHTTP(rec, phoneRequest(http.MethodGet, path, "", tok))
		return rec
	}

	plain := decodeComposerCommands(t, doGET(t, local, "/api/sessions/"+codexID+"/available-commands"))
	if !reflect.DeepEqual(commandNames(plain.Commands), []string{"help", "$review"}) || plain.InlineNames != nil {
		t.Fatalf("unqualified codex = %+v, want full snapshot without inline_names", plain)
	}

	for name, h := range map[string]func(string) *httptest.ResponseRecorder{
		"loopback": func(p string) *httptest.ResponseRecorder { return doGET(t, local, p) },
		"phone":    func(p string) *httptest.ResponseRecorder { return viaPhone(p, token) },
	} {
		codex := decodeComposerCommands(t, h("/api/sessions/"+codexID+"/available-commands?purpose=composer"))
		if !reflect.DeepEqual(commandNames(codex.Commands), []string{"$review"}) || codex.InlineNames == nil || !*codex.InlineNames ||
			codex.Commands[0].Description != "Review code" || codex.Commands[0].InputHint != "branch" || codex.AgentID != codexID {
			t.Fatalf("%s codex composer = %+v", name, codex)
		}
		claude := decodeComposerCommands(t, h("/api/sessions/"+claudeID+"/available-commands?purpose=composer"))
		if !reflect.DeepEqual(commandNames(claude.Commands), []string{"help", "$review"}) || claude.InlineNames == nil || !*claude.InlineNames {
			t.Fatalf("%s claude composer = %+v", name, claude)
		}
		if rec := h("/api/sessions/a_missing/available-commands?purpose=composer"); rec.Code != http.StatusNotFound {
			t.Fatalf("%s unknown agent = %d %s", name, rec.Code, rec.Body)
		}
	}

	// A Codex snapshot without skills projects to an empty list.
	t.Setenv("FAKEACP_COMMANDS", `[{"name":"help","description":"Help"}]`)
	emptyID := launch("my-codex", "gpt-5")
	empty := decodeComposerCommands(t, viaPhone("/api/sessions/"+emptyID+"/available-commands?purpose=composer", token))
	if len(empty.Commands) != 0 || empty.InlineNames == nil || !*empty.InlineNames {
		t.Fatalf("codex without skills = %+v", empty)
	}

	// Unpaired and revoked phones are refused before the handler.
	if rec := viaPhone("/api/sessions/"+codexID+"/available-commands?purpose=composer", ""); rec.Code != http.StatusUnauthorized || errorCode(t, rec) != codeRemoteUnpaired {
		t.Fatalf("unpaired = %d %s", rec.Code, rec.Body)
	}
	revoked := pairTestDevice(t, srv, "d2", "n")
	if err := srv.stateStore.DeleteRemoteDevice("d2"); err != nil {
		t.Fatal(err)
	}
	if rec := viaPhone("/api/sessions/"+codexID+"/available-commands?purpose=composer", revoked); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked = %d %s", rec.Code, rec.Body)
	}

	// Workspace search stays off the phone.
	if rec := viaPhone("/api/sessions/"+codexID+"/file-search?q=main", token); errorCode(t, rec) != codeRemoteRouteNotAvailable {
		t.Fatalf("phone file-search = %d %s, want route refusal", rec.Code, rec.Body)
	}

	// A running non-chat agent keeps the shared typed conflict on the phone (SKILL-NAMES-2).
	srv.registry.SetTerminalRuntime(liveTerminalRuntime{})
	term := state.Agent{AgentID: "a_term", Name: "T", Role: "impl", Project: "tmpproj", Backend: "claude",
		Model: "sonnet", Interface: "terminal", CreatedAt: time.Now().UTC()}
	if err := srv.stateStore.WriteAgent(term); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}
	if _, err := srv.registry.Launch(context.Background(), runtime.LaunchSpec{Agent: term, Generation: "g1"}); err != nil {
		t.Fatalf("launch terminal: %v", err)
	}
	if rec := viaPhone("/api/sessions/a_term/available-commands?purpose=composer", token); rec.Code != http.StatusConflict || errorCode(t, rec) != runtime.CodeConflict {
		t.Fatalf("phone non-chat agent = %d %s, want typed conflict", rec.Code, rec.Body)
	}

	// A stopped agent keeps the shared typed error on the phone.
	if resp, body := post(t, ts.URL+"/api/sessions/"+claudeID+"/stop", map[string]any{}); resp.StatusCode != http.StatusOK {
		t.Fatalf("stop status = %d: %s", resp.StatusCode, body)
	}
	if rec := viaPhone("/api/sessions/"+claudeID+"/available-commands?purpose=composer", token); rec.Code != http.StatusConflict || errorCode(t, rec) != runtime.CodeAgentNotRunning {
		t.Fatalf("stopped agent = %d %s", rec.Code, rec.Body)
	}
}
