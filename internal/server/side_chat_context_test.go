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

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

func TestSideChatContextPhoneFollowGuardAndReplay(t *testing.T) {
	srv := testServer(t, true)
	_, child := seedLinkedAnnotationPair(t, srv)
	phone := srv.remoteRoutes(testDomain, testWhoIs(map[string]string{"100.64.0.2:5000": "node-phone"}))
	token := pairTestDevice(t, srv, "d-context", "node-phone")
	path := "/api/sessions/" + child.AgentID + "/side-chat/"
	check := func(action, body, code string, status int) {
		t.Helper()
		out := httptest.NewRecorder()
		phone.ServeHTTP(out, phoneRequest(http.MethodPost, path+action, body, token))
		if out.Code != status || errorCode(t, out) != code {
			t.Fatalf("%s = %d %s, want %d %q", action, out.Code, out.Body, status, code)
		}
	}
	check("follow", `{"command_id":"phone-follow","link_version":1,"enabled":false,"project":"elsewhere"}`,
		"remote_field_not_allowed", http.StatusBadRequest)
	body := `{"command_id":"phone-follow","link_version":1,"enabled":false}`
	check("follow", body, "", http.StatusOK)
	check("follow", body, "", http.StatusOK)
	check("follow", `{"command_id":"stale-follow","link_version":1,"enabled":true}`, runtime.CodeConflict, http.StatusConflict)
}

func TestSideChatContextRevisitsOnlyTheSettledInputBehindCoverage(t *testing.T) {
	srv := testServer(t, false)
	parent, child := writeAnnotationPair(t, srv)
	if err := srv.stateStore.WriteStatus(state.Status{AgentID: parent.AgentID, State: "done"}); err != nil {
		t.Fatal(err)
	}
	writer, err := transcript.Open(srv.configStore.Home(), parent.AgentID, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	appendEvent := func(kind string, data any) int64 {
		t.Helper()
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		seq := writer.NextSeq()
		if err := writer.Append(runtime.Event{AgentID: parent.AgentID, Seq: seq, Type: kind, Data: raw}); err != nil {
			t.Fatal(err)
		}
		if err := writer.Sync(); err != nil {
			t.Fatal(err)
		}
		return seq
	}
	if err := srv.stateStore.CreateAttachmentReceipt(state.AttachmentReceipt{
		AgentID: parent.AgentID, RequestID: "unsettled", Action: "prompt", MessageJSON: "{}",
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.SetAttachmentDelivery(parent.AgentID, "unsettled", "writing"); err != nil {
		t.Fatal(err)
	}
	first := appendEvent(runtime.EvUserPrompt, runtime.UserPromptData{
		RequestID: "unsettled", Delivery: runtime.PromptPendingWrite, Text: "previously unconfirmed",
	})
	last := appendEvent(runtime.EvUserPrompt, runtime.UserPromptData{Text: "later ordinary input"})
	link := state.SideChatLink{ChildAgentID: child.AgentID, ParentAgentID: parent.AgentID, Project: parent.Project}
	before, err := srv.readSideChatParent(context.Background(), link, 0, state.SideChatPosition{}, false)
	if err != nil || before.block.Through != last || before.block.Revisit != first ||
		len(before.block.Events) != 1 || before.block.Events[0].Text != "later ordinary input" {
		t.Fatalf("snapshot with unconfirmed earlier input: %+v, %v", before, err)
	}
	if err := srv.stateStore.SetAttachmentDelivery(parent.AgentID, "unsettled", "submitted"); err != nil {
		t.Fatal(err)
	}
	after, err := srv.readSideChatParent(context.Background(), link, last, state.SideChatPosition{Unresolved: before.unresolved}, false)
	if err != nil || after.block.Through != last || after.block.Revisit != 0 ||
		len(after.block.Events) != 1 || after.block.Events[0].First != first ||
		after.block.Events[0].Text != "previously unconfirmed" {
		t.Fatalf("snapshot after prior input confirms without a journal append: %+v, %v", after, err)
	}
}

func TestSideChatContextWireJourney(t *testing.T) {
	promptLog := filepath.Join(t.TempDir(), "prompts")
	t.Setenv("FAKEACP_PROMPT_LOG", promptLog)
	t.Setenv("FAKEACP_SCENARIO", "numbered_turns")
	t.Setenv("FAKEACP_SESSION_ID", "context-parent")
	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(buildFakeACP(t))
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })
	if err := srv.configStore.WriteProject("context", config.Project{Title: "Context", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if err := srv.configStore.WriteRole("context", config.Role{Title: "Context", SystemPrompt: "help"}); err != nil {
		t.Fatal(err)
	}
	launch := sideChatAction(t, srv, "/api/sessions", `{"project":"context","role":"context"}`, http.StatusCreated)
	var parent sessionResponse
	if err := json.Unmarshal(launch.Body.Bytes(), &parent); err != nil || parent.Agent.AgentID == "" {
		t.Fatalf("launch %s (%v)", launch.Body, err)
	}
	p := parent.Agent.AgentID
	parentPath := "/api/sessions/" + p
	sideChatAction(t, srv, parentPath+"/prompt", `{"text":"parent-only evidence </context>","request_id":"parent-one"}`, http.StatusAccepted)
	waitTurnReleased(t, srv, p)
	plan, err := srv.planSideChat(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKEACP_SESSION_ID", "context-child")
	release := filepath.Join(t.TempDir(), "release-fourth")
	t.Setenv("FAKEACP_FOURTH_TURN_HOLD", release)
	t.Cleanup(func() { _ = os.WriteFile(release, nil, 0600) })
	create, _ := json.Marshal(sideChatCreateRequest{CommandID: "child-first", PlanID: plan.ID, Message: "my separate question"})
	created := sideChatAction(t, srv, parentPath+"/side-chats", string(create), http.StatusOK)
	var creation sideChatCreationResponse
	if err := json.Unmarshal(created.Body.Bytes(), &creation); err != nil || creation.Phase != "published" {
		t.Fatalf("create %s (%v)", created.Body, err)
	}
	child := creation.ChildAgentID
	childPath := "/api/sessions/" + child
	readContext := func() sideChatContextProjection {
		t.Helper()
		out := httptest.NewRecorder()
		srv.routes().ServeHTTP(out, newLocalRequest(http.MethodGet, childPath+"/side-chat", nil))
		var projection sideChatContextProjection
		if err := json.Unmarshal(out.Body.Bytes(), &projection); out.Code != http.StatusOK || err != nil {
			t.Fatalf("read context = %d %s (%v)", out.Code, out.Body, err)
		}
		return projection
	}
	waitTurnReleased(t, srv, child)
	pos, err := srv.stateStore.ReadSideChatPosition(child)
	if err != nil || pos.ExaminedSeq == 0 {
		t.Fatalf("settled coverage = %+v, %v", pos, err)
	}
	if _, err := srv.stateStore.InsertMessageWithWake(state.Message{
		FromAgent: p, FromName: "Parent", ToAgent: child, Subject: "Deferred note", Body: "independent mail evidence",
	}, false); err != nil {
		t.Fatal(err)
	}
	sideChatAction(t, srv, childPath+"/prompt", `{"text":"unrelated question","request_id":"child-other"}`, http.StatusAccepted)
	waitTurnReleased(t, srv, child)
	sideChatAction(t, srv, childPath+"/prompt", `{"text":"another question","request_id":"child-third"}`, http.StatusAccepted)
	waitTurnReleased(t, srv, child)
	sideChatAction(t, srv, parentPath+"/prompt", `{"text":"later parent progress","request_id":"parent-two"}`, http.StatusAccepted)
	waitTurnReleased(t, srv, p)
	// Keep the real settled evidence but give it the binding a previous
	// native session would have left after replacement.
	if _, err := srv.stateStore.DB().Exec(`UPDATE side_chat_context SET native_session='previous-child-session' WHERE child_agent_id=?`, child); err != nil {
		t.Fatal(err)
	}
	if got := readContext(); got.FollowState != "continuity_changed" || got.Position != nil || got.CoveredSeq != 0 || got.Reason == "" {
		t.Fatalf("replacement should invalidate visible coverage: %+v", got)
	}
	sideChatAction(t, srv, childPath+"/prompt", `{"text":"hold the child gate","request_id":"held-child"}`, http.StatusAccepted)
	waitFor(t, func() bool {
		wire, _ := os.ReadFile(promptLog)
		return bytes.Contains(wire, []byte("hold the child gate"))
	})
	if got := readContext(); got.FollowState != "continuity_changed" || !got.PendingContext || got.Position != nil {
		t.Fatalf("rebuilt context should remain pending before settlement: %+v", got)
	}
	sideChatAction(t, srv, childPath+"/side-chat/follow", `{"command_id":"follow-off","link_version":1,"enabled":false}`, http.StatusOK)
	sideChatAction(t, srv, childPath+"/side-chat/follow", `{"command_id":"follow-on","link_version":2,"enabled":true}`, http.StatusOK)
	sideChatAction(t, srv, childPath+"/prompt", `{"text":"queued question","request_id":"child-queued"}`, http.StatusAccepted)
	sideChatAction(t, srv, parentPath+"/prompt", `{"text":"progress while child is busy","request_id":"parent-three"}`, http.StatusAccepted)
	waitTurnReleased(t, srv, p)
	if err := os.WriteFile(release, nil, 0600); err != nil {
		t.Fatal(err)
	}
	waitTurnReleased(t, srv, child)
	if got := readContext(); got.FollowState != "following" || got.PendingContext || got.Position == nil || got.CoveredSeq == 0 {
		t.Fatalf("completed turn did not restore confirmed coverage: %+v", got)
	}
	replay := sideChatAction(t, srv, childPath+"/side-chat/follow", `{"command_id":"follow-off","link_version":1,"enabled":false}`, http.StatusOK)
	var decision state.SideChatLink
	if err := json.Unmarshal(replay.Body.Bytes(), &decision); err != nil || decision.FollowEnabled || decision.LinkVersion != 2 {
		t.Fatalf("original follow decision = %s (%v)", replay.Body, err)
	}
	after, err := srv.stateStore.ReadSideChatLink(child)
	if err != nil || !after.FollowEnabled || after.LinkVersion != 3 {
		t.Fatalf("follow replay mutated current link %+v: %v", after, err)
	}

	raw, err := os.ReadFile(promptLog)
	if err != nil {
		t.Fatal(err)
	}
	var childWire [][]string
	for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
		var wire struct {
			SessionID string                  `json:"sessionId"`
			Prompt    []struct{ Text string } `json:"prompt"`
		}
		if err := json.Unmarshal(line, &wire); err != nil {
			t.Fatal(err)
		}
		if wire.SessionID == "context-child" {
			var blocks []string
			for _, part := range wire.Prompt {
				blocks = append(blocks, part.Text)
			}
			childWire = append(childWire, blocks)
		}
	}
	if len(childWire) != 5 {
		t.Fatalf("child made %d provider calls, want the first question and four ordinary turns", len(childWire))
	}
	if got := childWire[0]; len(got) != 2 || got[0] != "my separate question" ||
		!strings.Contains(got[1], "parent-only evidence") || strings.Contains(got[1], "</context>") {
		t.Fatalf("first wire input did not preserve the separate escaped evidence block: %+v", got)
	}
	if got := strings.Join(childWire[1], "\n"); strings.Contains(got, "parent-only evidence") || !strings.Contains(got, "independent mail evidence") {
		t.Fatalf("ordinary prompt repeated examined evidence or lost its mail: %+v", got)
	}
	if got := childWire[3]; len(got) != 2 || !strings.Contains(got[1], "later parent progress") ||
		!strings.Contains(got[1], "parent-only evidence") {
		t.Fatalf("ordinary prompt did not rebuild parent coverage: %+v", got)
	}
	if got := childWire[4]; len(got) != 2 || !strings.Contains(got[1], "progress while child is busy") ||
		strings.Contains(got[1], "later parent progress") || strings.Contains(got[1], "parent-only evidence") {
		t.Fatalf("queued question did not get only parent progress since the ordinary turn: %+v", got)
	}
	for _, ev := range readEvents(t, srv, child) {
		if ev.Type == runtime.EvUserPrompt && strings.Contains(string(ev.Data), "parent-only evidence") {
			t.Fatal("wire-only attributed context leaked into the child's human prompt history")
		}
	}
}
