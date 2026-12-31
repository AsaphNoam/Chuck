package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestGroupOrderRenameWriteRecovery(t *testing.T) {
	for _, failAt := range []int{1, 2, 3} {
		t.Run(fmt.Sprint(failAt), func(t *testing.T) {
			srv := testServer(t, true)
			agents := seedRenameAgents(t, srv)
			if err := srv.configStore.WriteProject("my-app", config.Project{Title: "App", Cwd: t.TempDir(), GroupOrder: []string{"auth", "billing"}}); err != nil {
				t.Fatal(err)
			}
			writes := 0
			srv.writeProject = func(id string, p config.Project) error {
				writes++
				if failAt == 3 && writes == 1 {
					if err := srv.configStore.WriteProject(id, p); err != nil {
						return err
					}
					return errors.New("staged file durable but transaction aborted")
				}
				if writes == failAt {
					return errors.New("injected write failure")
				}
				return srv.configStore.WriteProject(id, p)
			}
			rec := renameGroupRequest(t, srv, `{"group":"auth","to":"new"}`)
			wantStatus, wantGroup := 200, "new"
			wantOrder := []string{"new", "billing"}
			if failAt != 2 {
				wantStatus, wantGroup = 500, "auth"
				wantOrder = []string{"auth", "billing"}
			}
			if rec.Code != wantStatus {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			if got := groupsOf(t, srv, agents)["a_one"]; got != wantGroup {
				t.Fatalf("membership %q", got)
			}
			// Reopen SQLite as on restart; GET must recover from the durable file.
			reopened, err := state.Open(srv.configStore.Home())
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			original := srv.stateStore
			srv.stateStore = reopened
			defer func() { srv.stateStore = original }()
			var projects map[string]struct {
				GroupOrder []string `json:"group_order"`
			}
			if err := json.Unmarshal(doGET(t, srv.routes(), "/api/projects").Body.Bytes(), &projects); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(projects["my-app"].GroupOrder, wantOrder) {
				t.Fatalf("order: %+v", projects)
			}
			if failAt == 2 {
				for _, action := range []string{"archive", "restore"} {
					rec := httptest.NewRecorder()
					srv.routes().ServeHTTP(rec, newLocalRequest(http.MethodPost, "/api/projects/my-app/"+action, strings.NewReader(`{}`)))
					if rec.Code != 200 {
						t.Fatalf("%s: %d %s", action, rec.Code, rec.Body)
					}
					if !strings.Contains(rec.Body.String(), `"group_order":["new","billing"]`) {
						t.Fatalf("%s lost order: %s", action, rec.Body)
					}
				}
				body := `{"title":"Edited","cwd":` + strconv.Quote(t.TempDir()) + `}`
				rec := httptest.NewRecorder()
				srv.routes().ServeHTTP(rec, newLocalRequest(http.MethodPut, "/api/projects/my-app", strings.NewReader(body)))
				if rec.Code != 200 {
					t.Fatalf("settings: %d %s", rec.Code, rec.Body)
				}
				project, err := srv.configStore.ReadProject("my-app")
				if err != nil || !reflect.DeepEqual(project.GroupOrder, wantOrder) {
					t.Fatalf("settings lost recovered order: %+v %v", project, err)
				}
			}
		})
	}
}

func TestGroupOrderStaleDestination(t *testing.T) {
	for _, order := range [][]string{{"auth", "billing", "gone"}, {"gone", "auth", "billing"}, {"gone", "billing"}} {
		srv := testServer(t, true)
		seedRenameAgents(t, srv)
		if err := srv.configStore.WriteProject("my-app", config.Project{Title: "App", Cwd: t.TempDir(), GroupOrder: order}); err != nil {
			t.Fatal(err)
		}
		if rec := renameGroupRequest(t, srv, `{"group":"auth","to":"gone"}`); rec.Code != 200 {
			t.Fatal(rec.Body)
		}
		p, err := srv.configStore.ReadProject("my-app")
		want := []string{"gone", "billing"}
		if len(order) == 2 {
			want = []string{"billing"}
		}
		if err != nil || !reflect.DeepEqual(p.GroupOrder, want) {
			t.Fatalf("%v -> %v, want %v (%v)", order, p.GroupOrder, want, err)
		}
	}
}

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
	// An existing destination absent from the saved list remains unplaced.
	send(http.MethodPut, path, `{"groups":["auth","ui"]}`, http.StatusOK)
	send(http.MethodPost, "/api/projects/my-app/groups/rename", `{"group":"auth","to":"fresh"}`, http.StatusOK)
	order("fresh", "ui")
	destination, err := srv.stateStore.ReadAgent("a_other_group")
	if err != nil {
		t.Fatal(err)
	}
	destination.Group = "money"
	if err := srv.stateStore.WriteAgent(destination); err != nil {
		t.Fatal(err)
	}
	send(http.MethodPost, "/api/projects/my-app/groups/rename", `{"group":"fresh","to":"money"}`, http.StatusOK)
	order("ui")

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
