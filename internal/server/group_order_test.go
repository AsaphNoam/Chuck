package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/config"
)

// FS-02.A76 / TS-03.R102: the order is replaced whole, survives a settings
// edit and a rename, and refuses bad input without changing anything.
func TestProjectGroupOrder(t *testing.T) {
	srv := testServer(t, true)
	if err := srv.configStore.WriteProject("my-app", config.Project{Title: "App", Cwd: t.TempDir(), AddDirs: []string{}, FollowUpToken: "tok"}); err != nil {
		t.Fatal(err)
	}
	seedRenameAgents(t, srv)
	h := srv.routes()
	send := func(method, path, body string, want int) {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, newLocalRequest(method, path, strings.NewReader(body)))
		if rec.Code != want {
			t.Fatalf("%s %s %s = %d %s, want %d", method, path, body, rec.Code, rec.Body, want)
		}
	}
	order := func(want ...string) {
		t.Helper()
		var projects map[string]struct {
			GroupOrder []string `json:"group_order"`
		}
		if err := json.Unmarshal(doGET(t, h, "/api/projects").Body.Bytes(), &projects); err != nil {
			t.Fatal(err)
		}
		if got := projects["my-app"].GroupOrder; got == nil || !reflect.DeepEqual(got, append([]string{}, want...)) {
			t.Fatalf("group order = %#v, want %q", got, want)
		}
	}
	const path = "/api/projects/my-app/groups/order"
	order()
	send(http.MethodPut, path, `{"groups":["ui"," billing ","auth"]}`, http.StatusOK)
	order("ui", "billing", "auth")
	for _, bad := range []string{`{}`, `{"groups":["a",""]}`, `{"groups":["a"," a"]}`, `{"groups":["a"],"x":1}`, `{"groups":[]} 1`} {
		send(http.MethodPut, path, bad, http.StatusUnprocessableEntity)
	}
	order("ui", "billing", "auth")

	// A settings edit cannot set or drop it.
	cwd, _ := json.Marshal(t.TempDir())
	send(http.MethodPut, "/api/projects/my-app", `{"title":"New","color":[1,2,3],"cwd":`+string(cwd)+`,"group_order":["zzz"]}`, http.StatusOK)
	order("ui", "billing", "auth")

	// Rename keeps the place; a merge keeps the target's.
	send(http.MethodPost, "/api/projects/my-app/groups/rename", `{"group":"billing","to":"money"}`, http.StatusOK)
	order("ui", "money", "auth")
	send(http.MethodPost, "/api/projects/my-app/groups/rename", `{"group":"money","to":"auth"}`, http.StatusOK)
	order("ui", "auth")

	send(http.MethodPut, path, `{"groups":[]}`, http.StatusOK)
	order()
	proj, err := srv.configStore.ReadProject("my-app")
	if err != nil || proj.FollowUpToken != "tok" || proj.Title != "New" {
		t.Fatalf("project after order writes = %+v, %v", proj, err)
	}
	send(http.MethodPut, "/api/projects/missing/groups/order", `{"groups":["a"]}`, http.StatusNotFound)
	proj.Archived = true
	if err := srv.configStore.WriteProject("my-app", proj); err != nil {
		t.Fatal(err)
	}
	send(http.MethodPut, path, `{"groups":["a"]}`, http.StatusConflict)
}
