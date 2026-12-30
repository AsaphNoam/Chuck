package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/state"
)

func seedLinkedAnnotationPair(t *testing.T, srv *Server) (state.Agent, state.Agent) {
	t.Helper()
	parent, child := writeAnnotationPair(t, srv)
	for _, agent := range []*state.Agent{&parent, &child} {
		agent.Group = "original"
		if err := srv.stateStore.WriteAgent(*agent); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := srv.stateStore.DB().Exec(`INSERT INTO side_chat_links
 (child_agent_id,parent_agent_id,project,route,parent_revision,covered_seq,source_seq)
 VALUES (?,?,?,'transcript',0,0,0)`, child.AgentID, parent.AgentID, parent.Project); err != nil {
		t.Fatal(err)
	}
	return parent, child
}

func sideChatAction(t *testing.T, srv *Server, path, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	req := newLocalRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)
	if rec.Code != status {
		t.Fatalf("%s = %d, want %d: %s", path, rec.Code, status, rec.Body.String())
	}
	return rec
}

func markSideChatFixtureStopped(t *testing.T, srv *Server, child string) {
	t.Helper()
	if err := srv.stateStore.DeleteRunning(child); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.WriteStatus(state.Status{AgentID: child, State: "done"}); err != nil {
		t.Fatal(err)
	}
}

func TestSideChatMembershipRetainsArchivedChildThroughGroupAndPromotion(t *testing.T) {
	srv := testServer(t, false)
	parent, child := seedLinkedAnnotationPair(t, srv)
	markSideChatFixtureStopped(t, srv, child.AgentID)
	parentPath, childPath := "/api/sessions/"+parent.AgentID, "/api/sessions/"+child.AgentID
	sideChatAction(t, srv, childPath+"/identity", `{"group":"independent"}`, http.StatusConflict)
	sideChatAction(t, srv, parentPath+"/archive", "", http.StatusConflict)
	sideChatAction(t, srv, childPath+"/archive", "", http.StatusOK)
	sideChatAction(t, srv, parentPath+"/switch-runtime", `{"interface":"terminal"}`, http.StatusConflict)
	sideChatAction(t, srv, parentPath+"/resume", `{"interface":"terminal"}`, http.StatusConflict)
	sideChatAction(t, srv, "/api/projects/demo/groups/rename", `{"group":"original","to":"renamed"}`, http.StatusOK)
	assertGroup := func(want string) {
		t.Helper()
		got, err := srv.stateStore.ReadAgent(child.AgentID)
		if err != nil || got.Group != want || !got.Archived {
			t.Fatalf("archived child = %+v, %v, want group %q", got, err, want)
		}
	}
	assertGroup("renamed")
	sideChatAction(t, srv, parentPath+"/identity", `{"group":""}`, http.StatusOK)
	assertGroup("")
	sideChatAction(t, srv, parentPath+"/archive", "", http.StatusOK)
	sideChatAction(t, srv, childPath+"/restore", "", http.StatusConflict)
	sideChatAction(t, srv, parentPath+"/restore", "", http.StatusOK)
	promote := `{"command_id":"promote-1","link_version":1}`
	first := sideChatAction(t, srv, childPath+"/side-chat/promote", promote, http.StatusOK)
	var origin state.SideChatLink
	if err := json.Unmarshal(first.Body.Bytes(), &origin); err != nil || origin.Active || origin.FollowEnabled ||
		origin.ParentAgentID != parent.AgentID || origin.ChildAgentID != child.AgentID || origin.LinkVersion != 2 {
		t.Fatalf("promoted origin = %+v, err=%v", origin, err)
	}
	sideChatAction(t, srv, parentPath+"/identity", `{"group":"after-promotion"}`, http.StatusOK)
	assertGroup("")
	replay := sideChatAction(t, srv, childPath+"/side-chat/promote", promote, http.StatusOK)
	if replay.Body.String() != first.Body.String() {
		t.Fatalf("promotion replay changed: %s", replay.Body.String())
	}
	sideChatAction(t, srv, childPath+"/side-chat/promote", `{"command_id":"promote-1","link_version":2}`, http.StatusConflict)
}

func TestSideChatAnnotationRejectsStaleSelectionAndReplaysAfterPromotion(t *testing.T) {
	srv := testServer(t, false)
	parent, child := seedLinkedAnnotationPair(t, srv)
	path := "/api/sessions/" + parent.AgentID + "/annotations"
	body := `{"command_id":"notes","annotations":[{"seq":5,"excerpt":"source excerpt","instruction":"Check this"}],
		"target":{"kind":"agent","agent_id":"` + child.AgentID + `","link_version":1}}`
	stale := strings.Replace(body, `"link_version":1`, `"link_version":2`, 1)
	sideChatAction(t, srv, path, stale, http.StatusConflict)
	if _, err := srv.stateStore.AnnotationReceipt(parent.AgentID, "notes"); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("stale annotation retained a receipt: %v", err)
	}
	first := sideChatAction(t, srv, path, body, http.StatusAccepted)
	sideChatAction(t, srv, "/api/sessions/"+child.AgentID+"/side-chat/promote",
		`{"command_id":"promote-notes","link_version":1}`, http.StatusOK)
	remote := srv.remoteRoutes(testDomain, testWhoIs(map[string]string{"100.64.0.2:5000": "n"}))
	token := pairTestDevice(t, srv, "d1", "n")
	replay := httptest.NewRecorder()
	remote.ServeHTTP(replay, phoneRequest(http.MethodPost, path, body, token))
	if replay.Code != http.StatusAccepted || first.Body.String() != replay.Body.String() {
		t.Fatalf("paired annotation replay = %d %s, want %s", replay.Code, replay.Body.String(), first.Body.String())
	}
	receipt, err := srv.stateStore.AnnotationReceipt(parent.AgentID, "notes")
	if err != nil || receipt.SourceSeq != 0 || receipt.EffectID == "" || receipt.TargetAgentID != child.AgentID {
		t.Fatalf("annotation receipt = %+v, %v", receipt, err)
	}
	mail, err := srv.stateStore.ListMessages(child.AgentID, false, 10)
	if err != nil || len(mail) != 1 || mail[0].FromAgent != "user" || !strings.Contains(mail[0].Body, "Check this") {
		t.Fatalf("recipient mail = %+v, %v", mail, err)
	}
}

func TestSideChatGroupArchiveRechecksScopeAndRetainsParentAfterChildFailure(t *testing.T) {
	srv := testServer(t, false)
	parent, child := seedLinkedAnnotationPair(t, srv)
	markSideChatFixtureStopped(t, srv, child.AgentID)
	path := "/api/projects/demo/groups/archive"
	sideChatAction(t, srv, path, `{"group":"original","expected_agent_ids":["a_source"]}`, http.StatusConflict)
	if _, err := srv.stateStore.DB().Exec(`CREATE TRIGGER test_fail_child_archive BEFORE UPDATE OF archived ON agents
 WHEN NEW.agent_id='a_target' AND NEW.archived=1 BEGIN SELECT RAISE(FAIL,'injected archive failure'); END`); err != nil {
		t.Fatal(err)
	}
	scope := `{"group":"original","expected_agent_ids":["a_source","a_target"]}`
	failed := sideChatAction(t, srv, path, scope, http.StatusOK)
	var outcome groupActionResponse
	if err := json.Unmarshal(failed.Body.Bytes(), &outcome); err != nil {
		t.Fatal(err)
	}
	if len(outcome.Results) != 2 || outcome.Results[0].OK || outcome.Results[1].OK ||
		outcome.Results[0].Error == nil || outcome.Results[0].Error.Code != "conflict" {
		t.Fatalf("group archive results = %+v, want the child failure and blocked parent", outcome.Results)
	}
	if _, err := srv.stateStore.DB().Exec(`DROP TRIGGER test_fail_child_archive`); err != nil {
		t.Fatal(err)
	}
	sideChatAction(t, srv, path, scope, http.StatusOK)
	for _, id := range []string{parent.AgentID, child.AgentID} {
		agent, err := srv.stateStore.ReadAgent(id)
		if err != nil || !agent.Archived {
			t.Fatalf("agent %s after retry = %+v, %v", id, agent, err)
		}
	}
}

func TestSideChatCreationAnnotationAdoptsRetainedBatchOnce(t *testing.T) {
	srv := testServer(t, false)
	parent, child := seedLinkedAnnotationPair(t, srv)
	const command = "first-notes"
	input, ae := prepareSideChatCreationAnnotation(json.RawMessage(`{
		"annotations":[{"anchor_kind":"file","path":"main.go","excerpt":"package main","instruction":"Check the package"}],
		"omit_source_record":false
	}`), command)
	if ae != nil {
		t.Fatal(ae)
	}
	for range 2 {
		if ae := srv.deliverSideChatCreationAnnotation(t.Context(), parent.AgentID, child.AgentID, input); ae != nil {
			t.Fatal(ae)
		}
	}
	receipt, err := srv.stateStore.AnnotationReceipt(parent.AgentID, "side-chat:"+command)
	if err != nil || receipt.SourceSeq == 0 || receipt.EffectID == "" || receipt.TargetAgentID != child.AgentID {
		t.Fatalf("adopted annotation = %+v, %v", receipt, err)
	}
	mail, err := srv.stateStore.ListMessages(child.AgentID, false, 10)
	if err != nil || len(mail) != 1 || !strings.Contains(mail[0].Body, "Check the package") ||
		!strings.Contains(mail[0].Body, "main.go") {
		t.Fatalf("recipient mail = %+v, %v", mail, err)
	}
}
