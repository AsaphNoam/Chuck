package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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

// pauseAfterSelection holds every rename after the lifecycle claims and before
// the revalidation for its store write.
func pauseAfterSelection(t *testing.T, srv *Server, claimed []string, requests []string, during func()) []*httptest.ResponseRecorder {
	t.Helper()
	results := make([]chan *httptest.ResponseRecorder, len(requests))
	reached := make(chan struct{}, len(requests))
	release := make(chan struct{})
	srv.beforeGroupRenameLeases = func() {
		reached <- struct{}{}
		<-release
	}
	defer func() { srv.beforeGroupRenameLeases = nil }()
	for i, raw := range requests {
		results[i] = make(chan *httptest.ResponseRecorder, 1)
		go func(out chan *httptest.ResponseRecorder, raw string) { out <- renameGroupRequest(t, srv, raw) }(results[i], raw)
	}
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	atBarrier := true
	for range requests {
		select {
		case <-reached:
		case <-timer.C:
			atBarrier = false
		}
		if !atBarrier {
			break
		}
	}
	for _, id := range claimed {
		atBarrier = atBarrier && srv.lifecycleInFlight(id)
	}
	if atBarrier && during != nil {
		during()
	}
	close(release)
	recs := make([]*httptest.ResponseRecorder, len(requests))
	for i := range results {
		recs[i] = <-results[i]
	}
	if !atBarrier {
		t.Fatalf("renames did not reach the store write together: %v", recs)
	}
	return recs
}

func assertConflictCode(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	var body struct {
		Error struct{ Code string } `json:"error"`
	}
	if rec.Code != http.StatusConflict || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Error.Code != "conflict" {
		t.Fatalf("status = %d body=%s, want conflict", rec.Code, rec.Body.String())
	}
}

// GROUP-RENAME-1: auth→billing and billing→auth claim disjoint members. Either
// serial order leaves one merged group, so the second write must refuse.
func TestProjectGroupRenameConcurrentSwapLeavesOneGroup(t *testing.T) {
	srv := testServer(t, true)
	agents := seedRenameAgents(t, srv)
	recs := pauseAfterSelection(t, srv, []string{"a_one", "a_two", "a_other_group"},
		[]string{`{"group":"auth","to":"billing"}`, `{"group":"billing","to":"auth"}`}, nil)
	ok, refused := 0, 0
	for _, rec := range recs {
		if rec.Code == http.StatusOK {
			ok++
		} else {
			assertConflictCode(t, rec)
			refused++
		}
	}
	got := groupsOf(t, srv, agents)
	one, two, other := strings.TrimSpace(got["a_one"]), strings.TrimSpace(got["a_two"]), strings.TrimSpace(got["a_other_group"])
	if ok != 1 || refused != 1 || one != two || one != other {
		t.Fatalf("ok=%d refused=%d groups=%v, want one merged group", ok, refused, got)
	}
}

// GROUP-RENAME-1: an agent that joins the source group after selection makes
// the rename a conflict that changes nobody, rather than leaving it behind.
func TestProjectGroupRenameRefusesMemberJoinedAfterSelection(t *testing.T) {
	srv := testServer(t, true)
	agents := seedRenameAgents(t, srv)
	joined := state.Agent{AgentID: "a_joined", Name: "a_joined", Role: "implementer", Project: "my-app", Backend: "claude", Model: "sonnet-4-6", Interface: "chat", CreatedAt: time.Now().UTC(), Group: "auth"}
	recs := pauseAfterSelection(t, srv, []string{"a_one", "a_two"}, []string{`{"group":"auth","to":"login"}`}, func() {
		if err := srv.stateStore.WriteAgent(joined); err != nil {
			t.Error(err)
		}
	})
	assertConflictCode(t, recs[0])
	got := groupsOf(t, srv, append(agents, joined))
	if got["a_one"] != "auth" || got["a_two"] != " auth " || got["a_joined"] != "auth" {
		t.Fatalf("groups after refused rename = %v", got)
	}
}

// GROUP-RENAME-2: input after the one request object is a validation error
// that changes nobody.
func TestProjectGroupRenameRejectsTrailingInput(t *testing.T) {
	srv := testServer(t, true)
	agents := seedRenameAgents(t, srv)
	for _, raw := range []string{`{"group":"auth","to":"billing"}{}`, `{"group":"auth","to":"billing"} x`, `{"group":"auth","to":"billing"}[]`} {
		rec := renameGroupRequest(t, srv, raw)
		var body struct {
			Error struct{ Code string } `json:"error"`
		}
		if json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Error.Code != "validation" {
			t.Fatalf("%s: status %d body %s, want validation", raw, rec.Code, rec.Body.String())
		}
		if got := groupsOf(t, srv, agents); got["a_one"] != "auth" || got["a_two"] != " auth " || got["a_other_group"] != "billing" {
			t.Fatalf("%s changed membership: %v", raw, got)
		}
	}
	// Trailing whitespace is still one value.
	if rec := renameGroupRequest(t, srv, "{\"group\":\"auth\",\"to\":\"login\"}\n "); rec.Code != http.StatusOK {
		t.Fatalf("trailing whitespace status = %d body=%s", rec.Code, rec.Body.String())
	}
}
