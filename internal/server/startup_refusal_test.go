package server

import (
	"net/http"
	"strings"
	"testing"
)

// ANTIGRAVITY-ERROR-1 (TS-04.R12/R22, INV §8): a peer's startup refusal
// reaches the resume API as bounded guidance naming the stage, never as the
// peer's message or data, and the failed start leaves no registration.
func TestResumeAPIRedactsStartupRefusal(t *testing.T) {
	const marker = "private_marker_5c1"
	srv, ts := wakeTestServer(t)
	id := launchThenStop(t, srv, ts)
	t.Setenv("FAKEACP_LOAD_REJECT_DATA", `{"details":"`+marker+`"}`)
	t.Setenv("FAKEACP_REJECT_MESSAGE", "Internal error: "+marker)

	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/resume", nil)
	if resp.StatusCode == http.StatusOK {
		t.Fatalf("resume succeeded despite a load refusal: %s", body)
	}
	if strings.Contains(string(body), marker) || !strings.Contains(string(body), "refused session/load") {
		t.Fatalf("resume body = %s, want bounded session/load guidance without the peer's text", body)
	}
	waitRunning(t, srv, id, false)
	srv.hookMu.Lock()
	_, tokenLeft := srv.hookTokens[id]
	_, mcpLeft := srv.registrations[id]
	srv.hookMu.Unlock()
	if srv.registry.Owns(id) || tokenLeft || mcpLeft {
		t.Fatalf("failed resume left a registration: owned=%v token=%v mcp=%v", srv.registry.Owns(id), tokenLeft, mcpLeft)
	}
}
