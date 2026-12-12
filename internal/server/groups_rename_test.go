package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

func renameGroupRequest(t *testing.T, srv *Server, raw string) *httptest.ResponseRecorder {
	t.Helper()
	req := newLocalRequest(http.MethodPost, "/api/projects/my-app/groups/rename", bytes.NewBufferString(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)
	return rec
}

func seedRenameAgents(t *testing.T, srv *Server) []state.Agent {
	t.Helper()
	now := time.Now().UTC()
	agents := []state.Agent{
		{AgentID: "a_one", Project: "my-app", Group: "auth"},
		{AgentID: "a_two", Project: "my-app", Group: " auth "},
		{AgentID: "a_archived", Project: "my-app", Group: "auth", Archived: true},
		{AgentID: "a_other_project", Project: "other-app", Group: "auth"},
		{AgentID: "a_other_group", Project: "my-app", Group: "billing"},
	}
	for _, agent := range agents {
		agent.Name, agent.Role, agent.Backend = agent.AgentID, "implementer", "claude"
		agent.Model, agent.Interface, agent.CreatedAt = "sonnet-4-6", "chat", now
		if err := srv.stateStore.WriteAgent(agent); err != nil {
			t.Fatal(err)
		}
	}
	return agents
}

func groupsOf(t *testing.T, srv *Server, agents []state.Agent) map[string]string {
	t.Helper()
	got := map[string]string{}
	for _, agent := range agents {
		stored, err := srv.stateStore.ReadAgent(agent.AgentID)
		if err != nil {
			t.Fatal(err)
		}
		got[agent.AgentID] = stored.Group
	}
	return got
}

// FS-02.R87 / TS-03.R98: one project's active members move together; the
// same label elsewhere, archived members and other groups keep theirs.
func TestProjectGroupRenameRelabelsOnlyActiveProjectMembers(t *testing.T) {
	srv := testServer(t, true)
	agents := seedRenameAgents(t, srv)
	rec := renameGroupRequest(t, srv, `{"group":"auth","to":"  login  "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("rename status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body groupRenameResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Project != "my-app" || body.Group != "auth" || body.To != "login" || len(body.AgentIDs) != 2 || body.AgentIDs[0] != "a_one" || body.AgentIDs[1] != "a_two" {
		t.Fatalf("rename response = %+v", body)
	}
	want := map[string]string{"a_one": "login", "a_two": "login", "a_archived": "auth", "a_other_project": "auth", "a_other_group": "billing"}
	if got := groupsOf(t, srv, agents); len(got) != len(want) || got["a_one"] != want["a_one"] || got["a_two"] != want["a_two"] || got["a_archived"] != want["a_archived"] || got["a_other_project"] != want["a_other_project"] || got["a_other_group"] != want["a_other_group"] {
		t.Fatalf("groups = %v, want %v", got, want)
	}
}

// Renaming onto an existing label merges the two groups.
func TestProjectGroupRenameMergesIntoExistingLabel(t *testing.T) {
	srv := testServer(t, true)
	agents := seedRenameAgents(t, srv)
	if rec := renameGroupRequest(t, srv, `{"group":"auth","to":"billing"}`); rec.Code != http.StatusOK {
		t.Fatalf("merge status = %d body=%s", rec.Code, rec.Body.String())
	}
	got := groupsOf(t, srv, agents)
	if got["a_one"] != "billing" || got["a_two"] != "billing" || got["a_other_group"] != "billing" {
		t.Fatalf("groups after merge = %v", got)
	}
}

// Contention on one member refuses the whole rename and changes nobody.
func TestProjectGroupRenameConflictChangesNoMember(t *testing.T) {
	srv := testServer(t, true)
	agents := seedRenameAgents(t, srv)
	if !srv.claimLifecycle("a_two") {
		t.Fatal("could not claim a_two")
	}
	rec := renameGroupRequest(t, srv, `{"group":"auth","to":"login"}`)
	srv.releaseLifecycle("a_two")
	if rec.Code != http.StatusConflict {
		t.Fatalf("conflict status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := groupsOf(t, srv, agents); got["a_one"] != "auth" || got["a_two"] != " auth " {
		t.Fatalf("groups after conflict = %v", got)
	}
	// Claims taken before the refusal were released: a retry succeeds.
	if rec := renameGroupRequest(t, srv, `{"group":"auth","to":"login"}`); rec.Code != http.StatusOK {
		t.Fatalf("retry status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestProjectGroupRenameValidation(t *testing.T) {
	srv := testServer(t, true)
	seedRenameAgents(t, srv)
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{`{"group":"auth"}`, 0},
		{`{"group":"auth","to":"x","extra":1}`, 0},
		{`{"group":"","to":"x"}`, 0},
		{`{"group":"auth","to":"  "}`, 0},
		{`{"group":"auth","to":" auth "}`, 0},
		{`{"group":"auth","to":"_ungrouped"}`, 0},
		{`{"group":"missing","to":"x"}`, http.StatusNotFound},
	} {
		rec := renameGroupRequest(t, srv, tc.raw)
		if tc.want == 0 {
			if rec.Code != http.StatusBadRequest && rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("%s status = %d, want validation", tc.raw, rec.Code)
			}
		} else if rec.Code != tc.want {
			t.Fatalf("%s status = %d body=%s, want %d", tc.raw, rec.Code, rec.Body.String(), tc.want)
		}
	}
}
