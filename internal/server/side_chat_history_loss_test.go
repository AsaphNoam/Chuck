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
	"github.com/AsaphNoam/Chuck/internal/state"
)

// A stopped parent's journal that no longer reaches its indexed history is
// lost evidence. It must never look like an empty or unchanged parent.
func TestSideChatRefusesLostParentHistory(t *testing.T) {
	for _, fault := range []struct {
		name string
		keep func(raw []byte) []byte
	}{
		{"missing", nil},
		{"first record only", func(raw []byte) []byte { return raw[:bytes.IndexByte(raw, '\n')+1] }},
		{"last record lost", func(raw []byte) []byte {
			return raw[:bytes.LastIndexByte(raw[:len(raw)-1], '\n')+1]
		}},
	} {
		t.Run(fault.name, func(t *testing.T) {
			promptLog := filepath.Join(t.TempDir(), "prompts")
			t.Setenv("FAKEACP_PROMPT_LOG", promptLog)
			t.Setenv("FAKEACP_SCENARIO", "numbered_turns")
			t.Setenv("FAKEACP_SESSION_ID", "loss-parent")
			srv := testServer(t, true)
			srv.registry.Chat().SetCommand(buildFakeACP(t))
			t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })
			if err := srv.configStore.WriteProject("loss", config.Project{Title: "Loss", Cwd: t.TempDir()}); err != nil {
				t.Fatal(err)
			}
			if err := srv.configStore.WriteRole("loss", config.Role{Title: "Loss", SystemPrompt: "help"}); err != nil {
				t.Fatal(err)
			}
			launch := sideChatAction(t, srv, "/api/sessions", `{"project":"loss","role":"loss"}`, http.StatusCreated)
			var parent sessionResponse
			if err := json.Unmarshal(launch.Body.Bytes(), &parent); err != nil {
				t.Fatal(err)
			}
			p := parent.Agent.AgentID
			parentPath := "/api/sessions/" + p
			sideChatAction(t, srv, parentPath+"/prompt", `{"text":"parent-only evidence","request_id":"parent-one"}`, http.StatusAccepted)
			waitTurnReleased(t, srv, p)
			sideChatAction(t, srv, parentPath+"/stop", "", http.StatusOK)

			journal := filepath.Join(srv.configStore.Home(), "sessions", p, "transcript.ndjson")
			intact, err := os.ReadFile(journal)
			if err != nil {
				t.Fatal(err)
			}
			lose := func() {
				t.Helper()
				if fault.keep == nil {
					err = os.Remove(journal)
				} else {
					err = os.WriteFile(journal, fault.keep(intact), 0o600)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			restore := func() {
				t.Helper()
				if err := os.WriteFile(journal, intact, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			get := func(path string, into any) {
				t.Helper()
				out := httptest.NewRecorder()
				srv.routes().ServeHTTP(out, newLocalRequest(http.MethodGet, path, nil))
				if err := json.Unmarshal(out.Body.Bytes(), into); err != nil || out.Code != http.StatusOK {
					t.Fatalf("GET %s = %d %s (%v)", path, out.Code, out.Body, err)
				}
			}
			calls := func() int {
				raw, _ := os.ReadFile(promptLog)
				return bytes.Count(raw, []byte(`"loss-child"`))
			}

			// Loss between the offer and the submit refuses before a child exists.
			var plan sideChatPlan
			get(parentPath+"/side-chats/preflight", &plan)
			if !plan.Transcript.Available {
				t.Fatalf("intact parent was not offered: %+v", plan.Transcript)
			}
			create, _ := json.Marshal(sideChatCreateRequest{CommandID: "child-first", PlanID: plan.ID, Route: "transcript", Message: "my question"})
			lose()
			var lost sideChatPlan
			get(parentPath+"/side-chats/preflight", &lost)
			if lost.Transcript.Available || lost.Native.Available || !strings.Contains(lost.Transcript.Reason, "history") {
				t.Fatalf("lost history was offered: %+v", lost)
			}
			refused := sideChatAction(t, srv, parentPath+"/side-chats", string(create), http.StatusConflict)
			if !strings.Contains(refused.Body.String(), "creation_not_accepted") {
				t.Fatalf("refusal kept the command: %s", refused.Body)
			}
			restore()

			t.Setenv("FAKEACP_SESSION_ID", "loss-child")
			created := sideChatAction(t, srv, parentPath+"/side-chats", string(create), http.StatusOK)
			var creation sideChatCreationResponse
			if err := json.Unmarshal(created.Body.Bytes(), &creation); err != nil || creation.Phase != "published" {
				t.Fatalf("create after restore: %s (%v)", created.Body, err)
			}
			child := creation.ChildAgentID
			childPath := "/api/sessions/" + child
			waitTurnReleased(t, srv, child)
			wire, _ := os.ReadFile(promptLog)
			if calls() != 1 || strings.Count(string(wire), "parent-only evidence") != 2 {
				t.Fatalf("first child input lacked restored evidence: %s", wire)
			}
			status := func(command string, code int) state.SideChatStatusResult {
				t.Helper()
				out := sideChatAction(t, srv, childPath+"/side-chat/status", `{"command_id":"`+command+`","link_version":1}`, code)
				var result state.SideChatStatusResult
				_ = json.Unmarshal(out.Body.Bytes(), &result)
				return result
			}
			status("status-one", http.StatusOK)
			waitTurnReleased(t, srv, child)
			answer := status("status-one", http.StatusOK)
			if answer.Phase != "completed" || answer.AnswerSeq == 0 {
				t.Fatalf("first Status = %+v", answer)
			}

			lose()
			before := calls()
			var link sideChatContextProjection
			get(childPath+"/side-chat", &link)
			if link.FollowState != "unavailable" || link.CoveredSeq == 0 || link.Reason == "" {
				t.Fatalf("loss was not surfaced with the last reliable point: %+v", link)
			}
			status("status-lost", http.StatusConflict)
			sideChatAction(t, srv, childPath+"/prompt", `{"text":"while lost","request_id":"while-lost"}`, http.StatusConflict)
			if calls() != before {
				t.Fatal("provider was called with lost parent evidence")
			}
			// Coverage cannot vouch for parent activity the child never received.
			uncovered, err := srv.stateStore.ReadSideChatLink(child)
			if err != nil {
				t.Fatal(err)
			}
			uncovered.CoveredSeq = 0
			if view, err := srv.readSideChatParent(context.Background(), uncovered, 0, state.SideChatPosition{}, false); err == nil {
				t.Fatalf("lost uncovered history read as evidence through %d, fresh %v", view.block.Through, view.fresh)
			}
			restore()
			get(childPath+"/side-chat", &link)
			if link.FollowState != "following" {
				t.Fatalf("restored history stayed unavailable: %+v", link)
			}
			if again := status("status-restored", http.StatusOK); again.Phase != "reused" || again.AnswerSeq != answer.AnswerSeq {
				t.Fatalf("Status after restore = %+v", again)
			}
			sideChatAction(t, srv, childPath+"/prompt", `{"text":"while lost","request_id":"while-lost"}`, http.StatusAccepted)
			waitTurnReleased(t, srv, child)
			if calls() != before+1 {
				t.Fatalf("retried input made %d calls, want one", calls()-before)
			}
		})
	}
}
