package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func sendJSON(t *testing.T, h http.Handler, method, path string, body any) (int, []byte) {
	t.Helper()
	var r *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	} else {
		r = bytes.NewReader(nil)
	}
	req := newLocalRequest(method, path, r)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

// followUpServer launches one idle fake-adapter chat in project "fuproj".
func followUpServer(t *testing.T, env map[string]string) (*Server, http.Handler, string, *int) {
	t.Helper()
	fake := buildFakeACP(t)
	prompts := filepath.Join(t.TempDir(), "prompts.log")
	t.Setenv("FAKEACP_SCENARIO", "stream_text")
	t.Setenv("FAKEACP_PROMPT_LOG", prompts)
	t.Setenv("FAKEACP_CAPS", "1") // advertises the session close/delete a sidecar requires
	t.Setenv("FAKEACP_FOLLOW_UP_REPLY", `{"title":"Settle the retry policy","description":"The pin asked about retries; a later turn chose three attempts."}`)
	for k, v := range env {
		t.Setenv(k, v)
	}
	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(fake)
	if err := srv.configStore.WriteProject("fuproj", config.Project{Title: "Follow-ups", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if err := srv.configStore.WriteRole("furole", config.Role{Title: "Follow-up test"}); err != nil {
		t.Fatal(err)
	}
	h := srv.routes()
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })
	resp, body := postJSONHandler(t, h, "/api/sessions", map[string]any{"role": "furole", "project": "fuproj"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch = %d %s", resp.StatusCode, body)
	}
	var launched sessionResponse
	if err := json.Unmarshal(body, &launched); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, srv, launched.Agent.AgentID, "idle")
	count := new(int)
	*count = promptCount(t, prompts)
	return srv, h, launched.Agent.AgentID, count
}

func decodeFollowUp(t *testing.T, body []byte) state.FollowUp {
	t.Helper()
	var f state.FollowUp
	if err := json.Unmarshal(body, &f); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return f
}

func waitFollowUp(t *testing.T, srv *Server, id string, done func(state.FollowUp) bool) state.FollowUp {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		f, err := srv.stateStore.ReadFollowUp(id)
		if err == nil && done(f) {
			return f
		}
		if time.Now().After(deadline) {
			t.Fatalf("follow-up %s never settled: %+v %v", id, f, err)
		}
		srv.dispatchFollowUpGenerations(context.Background())
		time.Sleep(20 * time.Millisecond)
	}
}

// FS-23.A1 / TS-16.R6/R7: a capture is saved and counted immediately, then a
// sidecar formulates it once; the origin chat gets no prompt, wake or event.
func TestFollowUpCaptureFormulatesWithoutTouchingOrigin(t *testing.T) {
	srv, h, agentID, before := followUpServer(t, nil)
	eventsBefore, _ := srv.stateStore.ReadSession(agentID)
	code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{
		"request_id": "cap-1", "origin_agent_id": agentID, "selection": "should retries back off?", "input": "check later",
		"sources": []map[string]any{{"label": "Pinned passage", "kind": "passage", "excerpt": "should retries back off?", "agent_id": agentID, "seq_from": 1, "seq_to": 1}},
	})
	if code != http.StatusCreated {
		t.Fatalf("create = %d %s", code, body)
	}
	f := decodeFollowUp(t, body)
	if f.Generation.State != "pending" || f.Status != "open" || f.CaptureSelection != "should retries back off?" {
		t.Fatalf("captured = %+v", f)
	}
	code, body = sendJSON(t, h, http.MethodGet, "/api/follow-ups?project=fuproj", nil)
	if code != http.StatusOK || !strings.Contains(string(body), `"open_total":1`) {
		t.Fatalf("list = %d %s", code, body)
	}
	// Replaying the capture returns the same item.
	if code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{
		"request_id": "cap-1", "origin_agent_id": agentID, "selection": "should retries back off?", "input": "check later",
		"sources": []map[string]any{{"label": "Pinned passage", "kind": "passage", "excerpt": "should retries back off?", "agent_id": agentID, "seq_from": 1, "seq_to": 1}},
	}); code != http.StatusOK || decodeFollowUp(t, body).ItemID != f.ItemID {
		t.Fatalf("replay = %d %s", code, body)
	}
	done := waitFollowUp(t, srv, f.ItemID, func(f state.FollowUp) bool { return f.Generation.State == "completed" })
	if done.Title != "Settle the retry policy" || done.Revision != 2 || done.Generation.Route != "native" {
		t.Fatalf("formulated = %+v", done)
	}
	// The sidecar prompt went to a temporary process; the origin received none.
	sidecarPrompts := 1
	if got := promptCount(t, os.Getenv("FAKEACP_PROMPT_LOG")); got != *before+sidecarPrompts {
		t.Fatalf("prompts = %d, want %d (origin untouched)", got, *before+sidecarPrompts)
	}
	eventsAfter, _ := srv.stateStore.ReadSession(agentID)
	if eventsAfter.LastSeq != eventsBefore.LastSeq {
		t.Fatalf("origin transcript changed: %d -> %d", eventsBefore.LastSeq, eventsAfter.LastSeq)
	}
	if agents, err := srv.stateStore.ListAgents(); err != nil || len(agents) != 1 {
		t.Fatalf("agents = %d %v; a sidecar must not register as an agent", len(agents), err)
	}
}

// TS-16.R5/R8: an operator edit during formulation supersedes it; the delayed
// result cannot overwrite the edit, and a stale edit conflicts with the
// current item in its details.
func TestFollowUpEditDuringFormulationWins(t *testing.T) {
	hold := filepath.Join(t.TempDir(), "release")
	srv, h, agentID, _ := followUpServer(t, map[string]string{"FAKEACP_FOLLOW_UP_HOLD": hold})
	_, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "cap-1", "origin_agent_id": agentID, "input": "rough thought"})
	f := decodeFollowUp(t, body)
	running := waitFollowUp(t, srv, f.ItemID, func(f state.FollowUp) bool { return f.Generation.State == "running" })
	code, body := sendJSON(t, h, http.MethodPatch, "/api/follow-ups/"+f.ItemID, map[string]any{"request_id": "e1", "expected_revision": running.Revision, "title": "Mine"})
	if code != http.StatusOK {
		t.Fatalf("edit = %d %s", code, body)
	}
	_ = os.WriteFile(hold, []byte("go"), 0o600)
	time.Sleep(300 * time.Millisecond)
	got, _ := srv.stateStore.ReadFollowUp(f.ItemID)
	if got.Title != "Mine" || got.Generation.State != "superseded" {
		t.Fatalf("after delayed result = %+v", got)
	}
	code, body = sendJSON(t, h, http.MethodPatch, "/api/follow-ups/"+f.ItemID, map[string]any{"request_id": "e2", "expected_revision": 1, "title": "Stale"})
	if code != http.StatusConflict || !strings.Contains(string(body), `"Mine"`) {
		t.Fatalf("stale edit = %d %s", code, body)
	}
}

// TS-16.R1/R4: a recreated project with the same slug gets a new collection;
// the old one stays readable to the operator by collection id, and an item ID
// cannot be read through another project's agent scope.
func TestFollowUpProjectRecreationKeepsCollectionsApart(t *testing.T) {
	srv, h, agentID, _ := followUpServer(t, nil)
	_, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "cap-1", "origin_agent_id": agentID, "input": "old"})
	old := decodeFollowUp(t, body)
	if err := srv.configStore.DeleteProject("fuproj"); err != nil {
		t.Fatal(err)
	}
	if err := srv.configStore.WriteProject("fuproj", config.Project{Title: "Recreated", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	code, body := sendJSON(t, h, http.MethodGet, "/api/follow-ups?project=fuproj", nil)
	if code != http.StatusOK || strings.Contains(string(body), old.ItemID) {
		t.Fatalf("recreated project sees old items: %d %s", code, body)
	}
	code, body = sendJSON(t, h, http.MethodGet, "/api/follow-ups?collection="+old.CollectionID, nil)
	if code != http.StatusOK || !strings.Contains(string(body), old.ItemID) {
		t.Fatalf("retained collection = %d %s", code, body)
	}
	// The old origin stays bound to its retained collection.
	if c, err := srv.followUpCollectionForAgent(agentID); err != nil || c.CollectionID != old.CollectionID {
		t.Fatalf("origin binding = %+v %v", c, err)
	}
	// Agents launched in the recreated project cannot read the old item.
	newAgent := state.Agent{AgentID: "a_new01", Name: "New", Project: "fuproj", Backend: "claude", Interface: "chat", CreatedAt: time.Now().UTC().Add(time.Second)}
	if err := srv.stateStore.WriteAgent(newAgent); err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.followUpItem(followUpCaller{AgentID: "a_new01"}, old.ItemID); err == nil {
		t.Fatal("agent in recreated project read an old item")
	}
}

// FS-23.R6 / TS-16.R5: an agent creates a finished item with no provider
// work; its stale update returns a typed conflict carrying the current item.
func TestFollowUpAgentToolsFinishedItemsAndConflict(t *testing.T) {
	srv, _, agentID, before := followUpServer(t, nil)
	created, replay, err := srv.AgentCreateFollowUp(agentID, messaging.AgentFollowUpCreate{RequestID: "a1", Title: "Check retries", Description: "Decide the policy."})
	if err != nil || replay {
		t.Fatalf("create = %v %v", err, replay)
	}
	f := created.(state.FollowUp)
	if f.Generation.State != "none" || f.CreatedBy != "agent:"+agentID || f.Title != "Check retries" {
		t.Fatalf("agent item = %+v", f)
	}
	if _, _, err := srv.AgentCreateFollowUp(agentID, messaging.AgentFollowUpCreate{RequestID: "a2", Title: "", Description: "x"}); err == nil {
		t.Fatal("agent created an item without a title")
	}
	resolved := "resolved"
	if _, _, err := srv.AgentUpdateFollowUp(agentID, f.ItemID, messaging.AgentFollowUpUpdate{RequestID: "u1", ExpectedRevision: 1, Status: resolved}); err != nil {
		t.Fatal(err)
	}
	_, _, err = srv.AgentUpdateFollowUp(agentID, f.ItemID, messaging.AgentFollowUpUpdate{RequestID: "u2", ExpectedRevision: 1, Status: "open"})
	fe, ok := err.(*messaging.FollowUpError)
	if !ok || fe.Code != "follow_up_conflict" || fe.Current.(state.FollowUp).Status != "resolved" {
		t.Fatalf("stale update = %#v", err)
	}
	srv.dispatchFollowUpGenerations(context.Background())
	time.Sleep(100 * time.Millisecond)
	if got := promptCount(t, os.Getenv("FAKEACP_PROMPT_LOG")); got != *before {
		t.Fatalf("agent-authored item caused provider work: %d prompts", got-*before)
	}
	page, err := srv.AgentListFollowUps(agentID, "resolved", "", 10)
	if err != nil || len(page.(map[string]any)["items"].([]state.FollowUp)) != 1 {
		t.Fatalf("list = %+v %v", page, err)
	}
}
