package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/runtime/terminal"
)

func TestAntigravityTerminalAdmissionMatchesProjection(t *testing.T) {
	srv, desktop, session := antigravityChatServer(t, map[string]string{}, runtime.AntigravityChatQualification{})
	catalog, err := srv.configStore.ReadBackends()
	if err != nil {
		t.Fatal(err)
	}
	second := catalog.Backends["agy-fixture"]
	second.Default = false
	second.Name = "Second Antigravity fixture"
	catalog.Backends["agy-second"] = second
	if err := srv.configStore.WriteBackends(catalog); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	srv.routes().ServeHTTP(w, newLocalRequest(http.MethodGet, "/api/backends", nil))
	var projection backendsResponse
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &projection) != nil {
		t.Fatalf("catalog: %d %s", w.Code, w.Body.String())
	}
	check := func(status int, body []byte, op terminal.Operation, item string) {
		t.Helper()
		verdict := projection.TerminalOperations[item][op]
		if verdict.Available || verdict.Reason == "" || status != http.StatusUnprocessableEntity ||
			apiErrorCode(t, body) != runtime.CodeTerminalUnavailable || !strings.Contains(string(body), verdict.Reason) {
			t.Fatalf("projection and API disagree for %s/%s: %+v %d %s", item, op, verdict, status, body)
		}
	}
	for _, item := range []string{"agy-fixture", "agy-second"} {
		response, body := post(t, desktop.URL+"/api/sessions", map[string]string{
			"role": "impl", "project": "tmpproj", "backend": item, "interface": "terminal", "driver": "tmux",
		})
		check(response.StatusCode, body, terminal.Launch, item)
	}
	id := session.Agent.AgentID
	previous, err := srv.stateStore.ReadRunning(id)
	if err != nil {
		t.Fatal(err)
	}
	url := desktop.URL + "/api/sessions/" + id
	response, body := post(t, url+"/switch-runtime", map[string]string{"interface": "terminal"})
	check(response.StatusCode, body, terminal.ChatToTerminal, "agy-fixture")
	if current, err := srv.stateStore.ReadRunning(id); err != nil || current.Generation != previous.Generation ||
		current.PID != previous.PID || current.HookToken != previous.HookToken {
		t.Fatalf("refused cutover changed the source: %v", err)
	}
	// Model a saved terminal identity from a fixture build. No terminal view
	// or native provider is started to exercise the closed reverse direction.
	a, err := srv.stateStore.ReadAgent(id)
	if err != nil {
		t.Fatal(err)
	}
	a.Interface = "terminal"
	if err := srv.stateStore.WriteAgentRuntimeIdentity(a); err != nil {
		t.Fatal(err)
	}
	response, body = post(t, url+"/switch-runtime", map[string]string{"interface": "chat"})
	check(response.StatusCode, body, terminal.TerminalToChat, "agy-fixture")
	if response, body := post(t, url+"/stop", nil); response.StatusCode != http.StatusOK {
		t.Fatalf("Stop after eligibility loss: %d %s", response.StatusCode, body)
	}
	response, body = post(t, url+"/resume", nil)
	check(response.StatusCode, body, terminal.Resume, "agy-fixture")
	response, body = post(t, url+"/resume", map[string]string{"interface": "chat"})
	check(response.StatusCode, body, terminal.TerminalToChat, "agy-fixture")
}
