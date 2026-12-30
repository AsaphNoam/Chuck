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
	check("status", `{"command_id":"phone-status","link_version":1}`, runtime.CodeConflict, http.StatusConflict)
}

func TestSideChatCancelledStatusSurvivesLinkChanges(t *testing.T) {
	for _, action := range []string{"follow", "promote"} {
		t.Run(action, func(t *testing.T) {
			srv := testServer(t, true)
			_, child := seedLinkedAnnotationPair(t, srv)
			link, err := srv.stateStore.ReadSideChatLink(child.AgentID)
			if err != nil {
				t.Fatal(err)
			}
			_, scheduled, err := srv.stateStore.ReserveSideChatStatus(link, "queued-check", "1", "status_queued", "{}", state.SideChatStatusResult{})
			if err != nil || !scheduled {
				t.Fatalf("reserve unsent Status = %v, %v", scheduled, err)
			}
			path := "/api/sessions/" + child.AgentID + "/side-chat"
			body := `{"command_id":"promote","link_version":1}`
			if action == "follow" {
				body = `{"command_id":"off","link_version":1,"enabled":false}`
			}
			assertCancelled := func(response *httptest.ResponseRecorder) {
				t.Helper()
				var projection sideChatContextProjection
				if err := json.Unmarshal(response.Body.Bytes(), &projection); err != nil || response.Code != http.StatusOK ||
					projection.Status == nil || projection.Status.Phase != "cancelled" ||
					projection.Status.RequestID != "status_queued" || projection.PendingStatus != "" {
					t.Fatalf("expected visible cancellation: %d %s (%v)", response.Code, response.Body, err)
				}
			}
			assertCancelled(sideChatAction(t, srv, path+"/"+action, body, http.StatusOK))
			phone := srv.remoteRoutes(testDomain, testWhoIs(map[string]string{"100.64.0.2:5000": "node-phone"}))
			token := pairTestDevice(t, srv, "d-context", "node-phone")
			read := httptest.NewRecorder()
			phone.ServeHTTP(read, phoneRequest(http.MethodGet, path, "", token))
			assertCancelled(read)
			receipt, err := srv.stateStore.AttachmentReceipt(child.AgentID, "status_queued")
			if err != nil || receipt.Delivery != "released" {
				t.Fatalf("unsent Status receipt = %+v, %v", receipt, err)
			}
		})
	}
}

func TestSideChatClaimedStatusRemainsVisibleThroughPromotion(t *testing.T) {
	srv := testServer(t, true)
	_, child := seedLinkedAnnotationPair(t, srv)
	link, err := srv.stateStore.ReadSideChatLink(child.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	const request, generation, turn = "status_claimed", "fixture-generation", "fixture-turn"
	const evidence = "2026-12-30T12:00:00Z"
	_, scheduled, err := srv.stateStore.ReserveSideChatStatus(link, "claim-status", "1", request, "{}", state.SideChatStatusResult{})
	if err != nil || !scheduled {
		t.Fatalf("reserve Status: %v, %v", scheduled, err)
	}
	running, err := srv.stateStore.ReadRunning(child.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	running.Generation, running.SessionID = generation, "fixture-native"
	if err := srv.stateStore.WriteRunning(running); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.BeginConversationTurn(child.AgentID, turn, state.TurnOrigin{Generation: generation, Kind: state.TurnOriginPerson, ID: request}); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.PrepareSideChatContext(state.SideChatContextTurn{
		SideChatPosition: state.SideChatPosition{NativeSession: running.SessionID, ObservedAt: evidence},
		Child:            child.AgentID, Generation: generation, Turn: turn, RequestID: request, LinkVersion: 1, StatusCheck: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.ClaimSideChatContext(child.AgentID, generation, turn); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.SetAttachmentDelivery(child.AgentID, request, "submitted"); err != nil {
		t.Fatal(err)
	}
	path := "/api/sessions/" + child.AgentID + "/side-chat"
	promoted := sideChatAction(t, srv, path+"/promote", `{"command_id":"promote","link_version":1}`, http.StatusOK)
	var projection sideChatContextProjection
	if err := json.Unmarshal(promoted.Body.Bytes(), &projection); err != nil || projection.PendingStatus != "" ||
		projection.Status == nil || projection.Status.Phase != "running" || projection.Status.RequestID != request {
		t.Fatalf("claimed check should run after promotion: %s (%v)", promoted.Body, err)
	}
	if err := srv.stateStore.EndConversationTurn(child.AgentID, state.TurnEnd{Generation: generation, TurnID: turn, Outcome: "completed"}); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.SetSideChatStatusResult(child.AgentID, request, state.SideChatStatusResult{
		Phase: "completed", RequestID: request, AnswerSeq: 13, ObservedAt: evidence,
	}); err != nil {
		t.Fatal(err)
	}
	read := httptest.NewRecorder()
	srv.routes().ServeHTTP(read, newLocalRequest(http.MethodGet, path, nil))
	projection = sideChatContextProjection{}
	if err := json.Unmarshal(read.Body.Bytes(), &projection); err != nil || read.Code != http.StatusOK ||
		projection.Status == nil || projection.Status.AnswerSeq != 13 || projection.Status.ObservedAt != evidence {
		t.Fatalf("historical answer and evidence time should survive promotion: %d %s (%v)", read.Code, read.Body, err)
	}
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

func TestSideChatContextStatusWireJourney(t *testing.T) {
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
	plan, err := srv.planSideChat(context.Background(), p, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKEACP_SESSION_ID", "context-child")
	release := filepath.Join(t.TempDir(), "release-fourth")
	t.Setenv("FAKEACP_FOURTH_TURN_HOLD", release)
	t.Cleanup(func() { _ = os.WriteFile(release, nil, 0600) })
	create, _ := json.Marshal(sideChatCreateRequest{CommandID: "child-first", PlanID: plan.ID, Route: "transcript", Message: "my separate question"})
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
	version := "1"
	status := func(command string) state.SideChatStatusResult {
		t.Helper()
		wire := sideChatAction(t, srv, childPath+"/side-chat/status", `{"command_id":"`+command+`","link_version":`+version+`}`, http.StatusOK)
		var result state.SideChatStatusResult
		if err := json.Unmarshal(wire.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	initial := status("status-one")
	if initial.Phase != "pending" || initial.RequestID == "" {
		t.Fatalf("initial Status = %+v", initial)
	}
	waitTurnReleased(t, srv, child)
	answer := status("status-one")
	if answer.Phase != "completed" || answer.AnswerSeq == 0 {
		t.Fatalf("same-command Status = %+v", answer)
	}
	if unread, err := srv.stateStore.UnreadCount(child); err != nil || unread != 1 {
		t.Fatalf("Status consumed unrelated mail: unread = %d, %v", unread, err)
	}
	sideChatAction(t, srv, childPath+"/prompt", `{"text":"unrelated question","request_id":"child-other"}`, http.StatusAccepted)
	waitTurnReleased(t, srv, child)
	if again := status("status-two"); again.Phase != "reused" || again.AnswerSeq != answer.AnswerSeq {
		t.Fatalf("Status after an ordinary turn = %+v, want answer at %d", again, answer.AnswerSeq)
	}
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
	pending := status("status-three")
	if pending.Phase != "pending" || pending.RequestID == initial.RequestID {
		t.Fatalf("changed parent Status = %+v", pending)
	}
	if shared := status("status-four"); shared != pending {
		t.Fatalf("concurrent Status = %+v, want the same queued check %+v", shared, pending)
	}
	sideChatAction(t, srv, childPath+"/side-chat/cancel-status", `{"command_id":"cancel-queued","link_version":1,"request_id":"`+pending.RequestID+`"}`, http.StatusOK)
	if cancelled := status("status-four"); cancelled.Phase != "cancelled" {
		t.Fatalf("queued Status replay after Cancel = %+v", cancelled)
	}
	pendingAgain := status("status-five")
	if pendingAgain.Phase != "pending" || pendingAgain.RequestID == pending.RequestID {
		t.Fatalf("new check after cancelled Status = %+v", pendingAgain)
	}
	waitFor(t, func() bool {
		wire, _ := os.ReadFile(promptLog)
		return bytes.Contains(wire, []byte("hold the child gate"))
	})
	if got := readContext(); got.FollowState != "continuity_changed" || !got.PendingContext || got.Position != nil {
		t.Fatalf("rebuilt context should remain pending before settlement: %+v", got)
	}
	sideChatAction(t, srv, childPath+"/side-chat/follow", `{"command_id":"follow-off","link_version":1,"enabled":false}`, http.StatusOK)
	if got := readContext(); got.Status == nil || got.Status.Phase != "cancelled" || got.Status.RequestID != pendingAgain.RequestID {
		t.Fatalf("follow-off lost the queued cancellation: %+v", got)
	}
	sideChatAction(t, srv, childPath+"/side-chat/follow", `{"command_id":"follow-on","link_version":2,"enabled":true}`, http.StatusOK)
	version = "3"
	if next := status("status-six"); next.Phase != "pending" || next.RequestID == pendingAgain.RequestID {
		t.Fatalf("subsequent Status should get a fresh request: %+v", next)
	}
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
		t.Fatalf("child made %d provider calls, want first, Status, two ordinary turns and changed-parent Status", len(childWire))
	}
	if got := childWire[0]; len(got) != 2 || got[0] != "my separate question" ||
		!strings.Contains(got[1], "parent-only evidence") || strings.Contains(got[1], "</context>") {
		t.Fatalf("first wire input did not preserve the separate escaped evidence block: %+v", got)
	}
	if got := childWire[2]; len(got) != 2 || strings.Contains(got[1], "parent-only evidence") {
		t.Fatalf("ordinary prompt got already examined evidence: %+v", got)
	}
	if strings.Contains(strings.Join(childWire[1], "\n"), "independent mail evidence") ||
		!strings.Contains(strings.Join(childWire[2], "\n"), "independent mail evidence") {
		t.Fatal("only the ordinary prompt should carry the deferred mail")
	}
	if got := childWire[3]; len(got) != 2 || !strings.Contains(got[1], "later parent progress") ||
		!strings.Contains(got[1], "parent-only evidence") {
		t.Fatalf("ordinary prompt did not rebuild parent coverage: %+v", got)
	}
	if got := childWire[4]; len(got) != 2 || !strings.Contains(got[1], "progress while child is busy") ||
		strings.Contains(got[1], "later parent progress") || strings.Contains(got[1], "parent-only evidence") {
		t.Fatalf("queued Status did not get only parent progress since the ordinary turn: %+v", got)
	}
	for _, ev := range readEvents(t, srv, child) {
		if ev.Type == runtime.EvUserPrompt && strings.Contains(string(ev.Data), "parent-only evidence") {
			t.Fatal("wire-only attributed context leaked into the child's human prompt history")
		}
	}
}
