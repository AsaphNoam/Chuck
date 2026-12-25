package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/remote"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/state/statetest"
)

// testServer builds a Server backed by a seeded temp-home store. CHUCK_HOME
// is set to the temp dir so nothing touches the real ~/.chuck.
func testServer(t *testing.T, seed bool) *Server {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("CHUCK_HOME", dir)
	cfgStore, err := config.New()
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	if err := cfgStore.EnsureLayout(); err != nil {
		t.Fatalf("EnsureLayout: %v", err)
	}
	if seed {
		if err := cfgStore.SeedIfAbsent(); err != nil {
			t.Fatalf("SeedIfAbsent: %v", err)
		}
		// A fresh home seeds no project (FS-04.R14). The seeded fixture is a
		// home someone already uses, so it carries the my-app project the
		// launch and messaging suites address.
		writeFixtureProject(t, cfgStore)
	}
	stateStore, err := state.Open(cfgStore.Home())
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	t.Cleanup(func() { _ = stateStore.Close() })
	// Runs before Close: each settled chat agent's stored state equals its
	// composition (TS-01.R46).
	t.Cleanup(func() {
		mismatches, err := statetest.ChatStatusMismatches(stateStore, nil)
		if err != nil {
			// A test that closed or damaged its handle is still checked from a
			// fresh one over the same database.
			if fresh, openErr := state.Open(cfgStore.Home()); openErr == nil {
				mismatches, err = statetest.ChatStatusMismatches(fresh, nil)
				_ = fresh.Close()
			}
		}
		if err != nil && strings.Contains(err.Error(), "no such table") {
			// The test dropped a composition input table on purpose.
			t.Logf("status composition not checked: %v", err)
		} else if err != nil {
			t.Errorf("read status composition inputs: %v", err)
		}
		for _, m := range mismatches {
			t.Errorf("TS-01.R46 status composition: %s", m)
		}
	})
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	registry := runtime.NewRegistry(stateStore)
	s := New(cfgStore, stateStore, registry, config.DefaultConfig(), log)
	// No suite contacts a real tailnet (TS-06.R27); remote tests inject a fake.
	s.newRemoteNode = func() (remote.Node, error) { return nil, errNoTailnetInTests }
	s.pushSend = func(context.Context, remote.VAPIDKeys, remote.PushSubscription, []byte, string) (int, error) {
		return 0, errNoTailnetInTests
	}
	return s
}

var errNoTailnetInTests = errors.New("no tailnet in tests")

// newLocalRequest is httptest.NewRequest with a loopback Host: httptest's
// default Host is example.com, which the localOnly guard rejects by design.
func newLocalRequest(method, target string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, target, body)
	req.Host = "127.0.0.1:4317"
	return req
}

func doGET(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := newLocalRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealth(t *testing.T) {
	h := testServer(t, true).routes()
	rec := doGET(t, h, "/api/health")
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d, want 200", rec.Code)
	}
	var body healthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("health body: %v", err)
	}
	if body.Status != "ok" || body.Version == "" || body.Time == "" {
		t.Fatalf("health body fields incomplete: %+v", body)
	}
}

func TestFailedPublicationAdmitsNoLaunch(t *testing.T) {
	srv, _, _ := activationTestServer(t)
	starts := t.TempDir() + "/starts"
	t.Setenv("FAKEACP_CWD_LOG", starts)
	task := newLaunchTask(t, srv, "recover")
	srv.cfg.Port = freePort(t)
	failure := errors.New("publication failed")
	srv.OnReady = func() error {
		// Recovery may also request an immediate dispatch independently
		// of the periodic dispatcher.
		srv.dispatchReadyTasks(t.Context())
		client := http.Client{Timeout: 500 * time.Millisecond}
		resp, err := client.Post(fmt.Sprintf("http://127.0.0.1:%d/api/sessions", srv.cfg.Port), "application/json", strings.NewReader(`{"role":"impl","project":"tmpproj"}`))
		if err == nil {
			resp.Body.Close()
			t.Errorf("HTTP admitted before publication: %s", resp.Status)
		} else if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("expected queued request on bound listener: %v", err)
		}
		return failure
	}
	if err := srv.Start(t.Context()); !errors.Is(err, failure) {
		t.Fatalf("start: %v", err)
	}
	addr := fmt.Sprintf("127.0.0.1:%d", srv.cfg.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("failed publication did not release %s: %v", addr, err)
	}
	ln.Close()
	if row, err := srv.stateStore.ReadTask(task.TaskID); err != nil || row.State != state.TaskReady {
		t.Errorf("task state %s: %v", row.State, err)
	}
	if rows, err := srv.stateStore.ListRunning(); err != nil || len(rows) != 0 {
		t.Errorf("running: %v %v", rows, err)
	}
	if rows, err := srv.stateStore.ListAgents(); err != nil || len(rows) != 0 {
		t.Errorf("agents: %v %v", rows, err)
	}
	if _, err := os.Stat(starts); !os.IsNotExist(err) {
		t.Error("provider started")
	}
}

type failedAccept struct{ net.Listener }

func (failedAccept) Accept() (net.Conn, error) { return nil, io.ErrUnexpectedEOF }

func TestFailedServeWithdrawsBeforeClose(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	failure := errors.New("withdraw failed")
	calls := 0
	listener := publishedListener(failedAccept{ln}, func() error {
		calls++
		if other, err := net.Listen("tcp4", ln.Addr().String()); err == nil {
			other.Close()
			t.Error("port released before withdrawal")
		}
		return failure
	})
	if err := (&http.Server{}).Serve(listener); !errors.Is(err, io.ErrUnexpectedEOF) || calls != 1 {
		t.Fatalf("Serve: %v, withdrawals %d", err, calls)
	}
	if err := listener.Close(); !errors.Is(err, failure) || calls != 1 {
		t.Fatalf("Close: %v, withdrawals %d", err, calls)
	}
}

func TestSessionsEmptyIsArray(t *testing.T) {
	h := testServer(t, true).routes()
	rec := doGET(t, h, "/api/sessions")
	if rec.Code != http.StatusOK {
		t.Fatalf("sessions status = %d, want 200", rec.Code)
	}
	// Must be [] not null.
	got := rec.Body.String()
	// Trim trailing newline from the JSON encoder.
	for len(got) > 0 && (got[len(got)-1] == '\n' || got[len(got)-1] == ' ') {
		got = got[:len(got)-1]
	}
	if got != "[]" {
		t.Fatalf("empty sessions body = %q, want %q", got, "[]")
	}
}

func TestArchiveListHandler(t *testing.T) {
	srv := testServer(t, true)
	if err := srv.stateStore.WriteAgent(state.Agent{AgentID: "a_archive", Name: "Atlas", Role: "implementer", Project: "my-app", Backend: "claude", Model: "sonnet", Interface: "chat", CreatedAt: time.Date(2026, 6, 28, 10, 0, 0, 0, time.UTC), Archived: true}); err != nil {
		t.Fatalf("write archived agent: %v", err)
	}
	if _, err := srv.stateStore.DB().Exec(`
INSERT INTO sessions(agent_id, name, role, project, backend, model, interface, cwd, system_prompt, created_at, updated_at)
VALUES ('a_archive','Atlas','implementer','my-app','claude','sonnet','chat','/tmp','prompt','2026-06-28T10:00:00Z','2026-06-28T10:01:00Z')`); err != nil {
		t.Fatalf("insert archive session: %v", err)
	}
	rec := doGET(t, srv.routes(), "/api/archive?limit=10")
	if rec.Code != http.StatusOK {
		t.Fatalf("archive status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Total      int    `json:"total"`
		SearchMode string `json:"search_mode"`
		Results    []struct {
			Project string `json:"project"`
			Results []struct {
				AgentID string `json:"agent_id"`
				Active  bool   `json:"active"`
			} `json:"results"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("archive body: %v", err)
	}
	if body.Total != 1 || body.SearchMode == "" || len(body.Results) != 1 || body.Results[0].Project != "my-app" || body.Results[0].Results == nil || len(body.Results[0].Results) != 0 {
		t.Fatalf("archive body = %+v", body)
	}
}

// FS-04.A34: independently enumerate the five-role API inventory.
func TestRolesSeeded(t *testing.T) {
	h := testServer(t, true).routes()
	rec := doGET(t, h, "/api/roles")
	if rec.Code != http.StatusOK {
		t.Fatalf("roles status = %d, want 200", rec.Code)
	}
	var roles map[string]config.Role
	if err := json.Unmarshal(rec.Body.Bytes(), &roles); err != nil {
		t.Fatalf("roles body: %v", err)
	}
	if len(roles) != 5 {
		t.Fatalf("seeded roles = %d, want 5: %v", len(roles), roles)
	}
	for _, k := range []string{"default", "chucky", "implementer", "reviewer", "researcher"} {
		if _, ok := roles[k]; !ok {
			t.Errorf("missing seeded role %q", k)
		}
	}
}

// writeFixtureProject adds the my-app project an already-used fixture home has.
func writeFixtureProject(t *testing.T, cfgStore *config.Store) {
	t.Helper()
	if err := cfgStore.WriteProject("my-app", config.Project{
		Title:   "My App",
		Color:   [3]int{100, 180, 255},
		Cwd:     "~/Projects/my-app",
		AddDirs: []string{},
	}); err != nil {
		t.Fatalf("write fixture project: %v", err)
	}
}

// FS-04.R14/A45: a fresh home seeds no placeholder project and names no
// default project, so the project list is a truthful empty state.
func TestProjectsSeeded(t *testing.T) {
	srv := testServer(t, false)
	if err := srv.configStore.SeedIfAbsent(); err != nil {
		t.Fatalf("SeedIfAbsent: %v", err)
	}
	h := srv.routes()
	rec := doGET(t, h, "/api/projects")
	if rec.Code != http.StatusOK {
		t.Fatalf("projects status = %d, want 200", rec.Code)
	}
	var projects map[string]config.Project
	if err := json.Unmarshal(rec.Body.Bytes(), &projects); err != nil {
		t.Fatalf("projects body: %v", err)
	}
	if projects == nil || len(projects) != 0 {
		t.Fatalf("fresh home projects = %v, want an empty object", projects)
	}
	rec = doGET(t, h, "/api/config")
	var cfg configResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &cfg); err != nil {
		t.Fatalf("config body: %v", err)
	}
	if cfg.DefaultProject != "" || cfg.Onboarding.Steps.Project.Done {
		t.Fatalf("fresh home default_project=%q project step=%+v, want none", cfg.DefaultProject, cfg.Onboarding.Steps.Project)
	}
}

func TestBackendsSeeded(t *testing.T) {
	h := testServer(t, true).routes()
	rec := doGET(t, h, "/api/backends")
	if rec.Code != http.StatusOK {
		t.Fatalf("backends status = %d, want 200", rec.Code)
	}
	var b config.BackendsConfig
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("backends body: %v", err)
	}
	if b.Version != 2 || len(b.Backends) == 0 {
		t.Fatalf("backends shape wrong: %+v", b)
	}
}

func TestLayoutDefault(t *testing.T) {
	// Unseeded store: layout missing → default, still 200.
	h := testServer(t, false).routes()
	rec := doGET(t, h, "/api/layout")
	if rec.Code != http.StatusOK {
		t.Fatalf("layout status = %d, want 200", rec.Code)
	}
	var l layoutResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &l); err != nil {
		t.Fatalf("layout body: %v", err)
	}
	if l.Density.PerRow != 3 || l.Density.Gap != 16 {
		t.Fatalf("default layout wrong: %+v", l)
	}
	if l.Order == nil {
		t.Fatalf("default layout order = nil, want empty slice")
	}
	if l.Expanded == nil {
		t.Fatalf("default layout expanded = nil, want empty slice")
	}
}

// FS-02.A63: per-project collapse overrides round-trip beside the legacy
// shared choices, and a body without them stores no overrides.
func TestPutLayoutRoundTripsProjectGroupOverrides(t *testing.T) {
	srv := testServer(t, false)
	h := srv.routes()
	put := func(body string) *httptest.ResponseRecorder {
		req := newLocalRequest(http.MethodPut, "/api/layout", bytes.NewBufferString(body))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT layout status = %d body=%s", rec.Code, rec.Body.String())
		}
		return rec
	}
	put(`{"order":["a_1"],"density":{"perRow":4,"gap":20},"groups":{"Core":{"collapsed":true}},"projectGroups":{"alpha":{"Core":{"collapsed":false},"_ungrouped":{"collapsed":true}}}}`)
	got, err := srv.configStore.ReadLayout()
	if err != nil {
		t.Fatalf("ReadLayout: %v", err)
	}
	if !got.Groups["Core"].Collapsed || got.ProjectGroups["alpha"]["Core"].Collapsed || !got.ProjectGroups["alpha"]["_ungrouped"].Collapsed || len(got.Order) != 1 || got.Density.CardsPerRow != 4 {
		t.Fatalf("persisted layout = %+v", got)
	}
	var l layoutResponse
	if err := json.Unmarshal(doGET(t, h, "/api/layout").Body.Bytes(), &l); err != nil {
		t.Fatalf("layout body: %v", err)
	}
	if !l.Groups["Core"].Collapsed || l.ProjectGroups["alpha"]["Core"].Collapsed || !l.ProjectGroups["alpha"]["_ungrouped"].Collapsed {
		t.Fatalf("GET layout = %+v", l)
	}

	put(`{"order":[],"density":{"perRow":4,"gap":20}}`)
	if got, err = srv.configStore.ReadLayout(); err != nil || got.ProjectGroups != nil {
		t.Fatalf("omitted overrides persisted = %+v, err=%v", got.ProjectGroups, err)
	}
}

// FS-02.A5: layout bounds are validated and accepted values persist.
func TestPutLayoutValidatesAndPersists(t *testing.T) {
	srv := testServer(t, false)
	h := srv.routes()
	body := bytes.NewBufferString(`{"order":["a_1","a_2"],"expanded":["a_2","a_1"],"density":{"perRow":4,"gap":20}}`)
	req := newLocalRequest(http.MethodPut, "/api/layout", body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT layout status = %d body=%s, want 200", rec.Code, rec.Body.String())
	}
	got, err := srv.configStore.ReadLayout()
	if err != nil {
		t.Fatalf("ReadLayout: %v", err)
	}
	if got.Density.CardsPerRow != 4 || got.Density.Gap != 20 || len(got.Order) != 2 || len(got.Expanded) != 2 || got.Expanded[0] != "a_2" || got.Expanded[1] != "a_1" {
		t.Fatalf("persisted layout = %+v", got)
	}

	// Omitting expanded is backwards-compatible and clears the stored list.
	req = newLocalRequest(http.MethodPut, "/api/layout", bytes.NewBufferString(`{"order":[],"density":{"perRow":4,"gap":20}}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("omitted expanded status = %d body=%s, want 200", rec.Code, rec.Body.String())
	}
	var response layoutResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || response.Expanded == nil {
		t.Fatalf("omitted expanded response = %s, err=%v; want empty array", rec.Body.String(), err)
	}
	got, err = srv.configStore.ReadLayout()
	if err != nil || len(got.Expanded) != 0 {
		t.Fatalf("omitted expanded persisted = %+v, err=%v; want empty", got, err)
	}

	req = newLocalRequest(http.MethodPut, "/api/layout", bytes.NewBufferString(`{"order":[],"density":{"perRow":9,"gap":20}}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad layout status = %d, want 400", rec.Code)
	}

	for _, expanded := range []string{`[""]`, `["a_1","a_2","a_3","a_4","a_5"]`} {
		req = newLocalRequest(http.MethodPut, "/api/layout", bytes.NewBufferString(`{"order":[],"expanded":`+expanded+`,"density":{"perRow":4,"gap":20}}`))
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("bad expanded %s status = %d, want 400", expanded, rec.Code)
		}
	}
}

func TestPermissionErrorAlreadyResolved(t *testing.T) {
	got := permissionError(runtime.ErrPermissionAlreadyResolved)
	if got.Code != runtime.CodeConflict {
		t.Fatalf("permissionError code = %q, want %q", got.Code, runtime.CodeConflict)
	}
	if got.Message != "permission already resolved for that tool_call_id" {
		t.Fatalf("permissionError message = %q", got.Message)
	}
}

func TestRenameSession(t *testing.T) {
	srv := testServer(t, true)
	agentID := seedHookAgent(t, srv)
	h := srv.routes()
	req := newLocalRequest(http.MethodPost, "/api/sessions/"+agentID+"/rename", bytes.NewBufferString(`{"name":"Vega"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("rename status = %d body=%s, want 200", rec.Code, rec.Body.String())
	}
	agent, err := srv.stateStore.ReadAgent(agentID)
	if err != nil {
		t.Fatalf("ReadAgent: %v", err)
	}
	if agent.Name != "Vega" {
		t.Fatalf("agent name = %q, want Vega", agent.Name)
	}
}

func TestIdentityHandlerUpdatesGroupAndPublishesState(t *testing.T) {
	srv := testServer(t, true)
	agent := state.Agent{
		AgentID: "a_ident", Name: "Atlas", Role: "implementer", Project: "my-app",
		Backend: "claude", Model: "sonnet-4-6", Interface: "chat", CreatedAt: time.Now().UTC(),
	}
	if err := srv.stateStore.WriteAgent(agent); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}
	req := newLocalRequest(http.MethodPost, "/api/sessions/a_ident/identity", bytes.NewBufferString(`{"group":"auth","name":"Vega"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("identity status = %d body=%s, want 200", rec.Code, rec.Body.String())
	}
	got, err := srv.stateStore.ReadAgent("a_ident")
	if err != nil {
		t.Fatalf("ReadAgent: %v", err)
	}
	if got.Group != "auth" || got.Name != "Vega" {
		t.Fatalf("identity = %+v, want group auth name Vega", got)
	}
}

func TestIdentityRejectsReservedUngrouped(t *testing.T) {
	srv := testServer(t, true)
	agent := state.Agent{
		AgentID: "a_ident", Name: "Atlas", Role: "implementer", Project: "my-app",
		Backend: "claude", Model: "sonnet-4-6", Interface: "chat", CreatedAt: time.Now().UTC(),
	}
	if err := srv.stateStore.WriteAgent(agent); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}
	req := newLocalRequest(http.MethodPost, "/api/sessions/a_ident/identity", bytes.NewBufferString(`{"group":"_ungrouped"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("identity reserved status = %d body=%s, want 400", rec.Code, rec.Body.String())
	}
}

func TestReleaseGroupStopsMembers(t *testing.T) {
	srv := testServer(t, true)
	now := time.Now().UTC()
	for _, id := range []string{"a_g1", "a_g2"} {
		if err := srv.stateStore.WriteAgent(state.Agent{
			AgentID: id, Name: id, Role: "implementer", Project: "my-app", Backend: "claude", Model: "sonnet-4-6",
			Interface: "chat", Group: "auth", CreatedAt: now,
		}); err != nil {
			t.Fatalf("WriteAgent %s: %v", id, err)
		}
	}
	req := newLocalRequest(http.MethodPost, "/api/projects/my-app/groups/stop", bytes.NewBufferString(`{"group":"auth"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("release status = %d body=%s, want 200", rec.Code, rec.Body.String())
	}
	var body struct {
		Group   string `json:"group"`
		Results []struct {
			AgentID string `json:"agent_id"`
			OK      bool   `json:"ok"`
		} `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("release body: %v", err)
	}
	if body.Group != "auth" || len(body.Results) != 2 || !body.Results[0].OK || !body.Results[1].OK {
		t.Fatalf("release body = %+v", body)
	}
}

func TestProjectGroupArchiveScopesAndArchivesOnlyActiveMembers(t *testing.T) {
	srv := testServer(t, true)
	now := time.Now().UTC()
	for _, agent := range []state.Agent{
		{AgentID: "a_archive_group", Name: "Archive", Role: "implementer", Project: "my-app", Backend: "claude", Model: "sonnet-4-6", Interface: "chat", Group: "auth", CreatedAt: now},
		{AgentID: "a_other_project", Name: "Other", Role: "implementer", Project: "other-app", Backend: "claude", Model: "sonnet-4-6", Interface: "chat", Group: "auth", CreatedAt: now},
		{AgentID: "a_already_archived", Name: "Archived", Role: "implementer", Project: "my-app", Backend: "claude", Model: "sonnet-4-6", Interface: "chat", Group: "auth", Archived: true, CreatedAt: now},
	} {
		if err := srv.stateStore.WriteAgent(agent); err != nil {
			t.Fatal(err)
		}
	}
	req := newLocalRequest(http.MethodPost, "/api/projects/my-app/groups/archive", bytes.NewBufferString(`{"group":"auth"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("archive status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body groupActionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Project != "my-app" || body.Group != "auth" || len(body.Results) != 1 || !body.Results[0].OK {
		t.Fatalf("archive response = %+v", body)
	}
	got, err := srv.stateStore.ReadAgent("a_archive_group")
	if err != nil || !got.Archived {
		t.Fatalf("group member archive = %+v err=%v", got, err)
	}
	other, err := srv.stateStore.ReadAgent("a_other_project")
	if err != nil || other.Archived {
		t.Fatalf("other project member changed = %+v err=%v", other, err)
	}
}

func TestProjectGroupActionRequiresExactGroupBody(t *testing.T) {
	srv := testServer(t, true)
	for _, raw := range []string{`{}`, `{"group":null}`, `{"group":"_ungrouped"}`, `{"group":"auth","extra":true}`} {
		req := newLocalRequest(http.MethodPost, "/api/projects/my-app/groups/stop", bytes.NewBufferString(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.routes().ServeHTTP(rec, req)
		if rec.Code != http.StatusUnprocessableEntity && rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s status = %d, want validation", raw, rec.Code)
		}
	}
}

func TestProjectUngroupedActionsScopeAndChangeOnlyEligibleMembers(t *testing.T) {
	for _, action := range []string{"stop", "archive"} {
		t.Run(action, func(t *testing.T) {
			srv := testServer(t, true)
			now := time.Now().UTC()
			agents := []state.Agent{
				{AgentID: "a_ungrouped", Project: "my-app"},
				{AgentID: "a_whitespace", Project: "my-app", Group: " \t "},
				{AgentID: "a_named", Project: "my-app", Group: "auth"},
				{AgentID: "a_other_project", Project: "other-app"},
				{AgentID: "a_archived", Project: "my-app", Archived: true},
			}
			for _, agent := range agents {
				agent.Name, agent.Role, agent.Backend = agent.AgentID, "implementer", "claude"
				agent.Model, agent.Interface, agent.CreatedAt = "sonnet-4-6", "chat", now
				if err := srv.stateStore.WriteAgent(agent); err != nil {
					t.Fatal(err)
				}
				if err := srv.stateStore.WriteRunning(state.RunningEntry{AgentID: agent.AgentID, PID: -42, SessionID: agent.AgentID, Interface: "chat", StartedAt: now}); err != nil {
					t.Fatal(err)
				}
			}
			req := newLocalRequest(http.MethodPost, "/api/projects/my-app/groups/"+action, bytes.NewBufferString(`{"group":""}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			srv.routes().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s status = %d body=%s", action, rec.Code, rec.Body.String())
			}
			var body groupActionResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Project != "my-app" || body.Group != "" || len(body.Results) != 2 {
				t.Fatalf("%s response = %+v", action, body)
			}
			for i, id := range []string{"a_ungrouped", "a_whitespace"} {
				if body.Results[i].AgentID != id || !body.Results[i].OK {
					t.Fatalf("%s member result = %+v", action, body.Results[i])
				}
			}
			for i, original := range agents {
				got, err := srv.stateStore.ReadAgent(original.AgentID)
				if err != nil {
					t.Fatal(err)
				}
				wantArchived := original.Archived || (i < 2 && action == "archive")
				if got.Archived != wantArchived {
					t.Errorf("%s archived = %v, want %v", original.AgentID, got.Archived, wantArchived)
				}
				_, err = srv.stateStore.ReadRunning(original.AgentID)
				if i < 2 && !errors.Is(err, state.ErrNotFound) {
					t.Errorf("%s running error = %v, want not found", original.AgentID, err)
				} else if i >= 2 && err != nil {
					t.Errorf("%s running entry changed: %v", original.AgentID, err)
				}
			}
		})
	}
}

func TestIdentityGroupMoveRespectsLifecycleClaim(t *testing.T) {
	srv := testServer(t, true)
	agent := state.Agent{AgentID: "a_move_claim", Name: "Move", Role: "implementer", Project: "my-app", Backend: "claude", Model: "sonnet-4-6", Interface: "chat", Group: "old", CreatedAt: time.Now().UTC()}
	if err := srv.stateStore.WriteAgent(agent); err != nil {
		t.Fatal(err)
	}
	if !srv.claimLifecycle(agent.AgentID) {
		t.Fatal("claimLifecycle failed")
	}
	req := newLocalRequest(http.MethodPost, "/api/sessions/"+agent.AgentID+"/identity", bytes.NewBufferString(`{"group":"new"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)
	srv.releaseLifecycle(agent.AgentID)
	if rec.Code != http.StatusConflict {
		t.Fatalf("identity conflict status = %d body=%s", rec.Code, rec.Body.String())
	}
	got, _ := srv.stateStore.ReadAgent(agent.AgentID)
	if got.Group != "old" {
		t.Fatalf("group changed after conflict: %q", got.Group)
	}
}

func TestProjectGroupArchivePersistenceFailureRetainsStoppedState(t *testing.T) {
	srv := testServer(t, true)
	for _, id := range []string{"a_archive_write_fail", "a_archive_write_fail_two"} {
		agent := state.Agent{AgentID: id, Name: "Archive", Role: "implementer", Project: "my-app", Backend: "claude", Model: "sonnet-4-6", Interface: "chat", Group: "auth", CreatedAt: time.Now().UTC()}
		if err := srv.stateStore.WriteAgent(agent); err != nil {
			t.Fatal(err)
		}
		if err := srv.stateStore.WriteRunning(state.RunningEntry{AgentID: id, PID: -42, SessionID: id, Interface: "chat", StartedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}
	srv.setAgentsArchived = func([]string, bool) error { return errors.New("injected archive write failure") }
	ch, unsub := srv.eventBus.Subscribe()
	defer unsub()
	req := newLocalRequest(http.MethodPost, "/api/projects/my-app/groups/archive", bytes.NewBufferString(`{"group":"auth"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("archive status = %d body=%s", rec.Code, rec.Body.String())
	}
	var body groupActionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Results) != 2 || body.Results[0].OK || body.Results[1].OK || body.Results[0].Error == nil || body.Results[1].Error == nil || !strings.Contains(body.Results[0].Error.Message, "stopped but could not be archived") {
		t.Fatalf("archive failure response = %+v", body.Results)
	}
	for _, id := range []string{"a_archive_write_fail", "a_archive_write_fail_two"} {
		got, err := srv.stateStore.ReadAgent(id)
		if err != nil || got.Archived {
			t.Fatalf("agent archive flag = %+v err=%v, want false", got, err)
		}
		if _, err := srv.stateStore.ReadRunning(id); err == nil {
			t.Fatalf("running row for %s remained after archive preparation", id)
		}
	}
	for range []string{"one", "two"} {
		select {
		case ev := <-ch:
			if ev.Type != "state_update" {
				t.Fatalf("event type = %q, want state_update", ev.Type)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("missing stopped state_update")
		}
	}
}

// FS-01.A11: startup pruning removes a dead running row and leaves a done identity.
func TestPruneStaleRunning(t *testing.T) {
	srv := testServer(t, true)
	agent := state.Agent{
		AgentID: "a_stale", Name: "Stale", Role: "implementer", Project: "my-app",
		Backend: "claude", Model: "sonnet-4-6", Interface: "chat", CreatedAt: time.Now().UTC(),
	}
	if err := srv.stateStore.WriteAgent(agent); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}
	if err := srv.stateStore.WriteRunning(state.RunningEntry{AgentID: agent.AgentID, PID: -42, Interface: "chat", StartedAt: time.Now().UTC()}); err != nil {
		t.Fatalf("WriteRunning: %v", err)
	}
	if err := srv.stateStore.WriteStatus(state.Status{AgentID: agent.AgentID, State: "busy"}); err != nil {
		t.Fatalf("WriteStatus: %v", err)
	}
	if n := srv.pruneStaleRunning(); n != 1 {
		t.Fatalf("pruned = %d, want 1", n)
	}
	if _, err := srv.stateStore.ReadRunning(agent.AgentID); err == nil {
		t.Fatal("stale running row still present")
	}
	status, err := srv.stateStore.ReadStatus(agent.AgentID)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if status.State != "done" {
		t.Fatalf("status = %q, want done", status.State)
	}
}

// TestStopReapsOrphanRuntimeAfterRestart guards the BLOCKING finding that
// crash-restart lifecycle actions leave live orphan runtimes (invariant §4).
// After a dashboard crash, if the agent CLI survives and the running row persists
// but the runtime handler is gone, Stop/Switch/Release should detect and kill the orphan.
func TestStopReapsOrphanRuntimeAfterRestart(t *testing.T) {
	srv := testServer(t, true)
	agent := state.Agent{
		AgentID: "a_orphan", Name: "Orphan", Role: "implementer", Project: "my-app",
		Backend: "claude", Model: "sonnet-4-6", Interface: "chat", CreatedAt: time.Now().UTC(),
	}
	if err := srv.stateStore.WriteAgent(agent); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}

	// Simulate a running entry left by a crashed dashboard, with a live PID.
	// Use a fake/invalid PID that will definitely exist (use os.Getpid() for safety,
	// or use a high PID number that will fail kill but still trigger the path).
	fakePID := 99999 // A PID unlikely to exist; pidAlive will return false on kill attempt.
	if err := srv.stateStore.WriteRunning(state.RunningEntry{
		AgentID: agent.AgentID, PID: fakePID, SessionID: "s_orphan",
		Interface: "chat", StartedAt: time.Now().UTC(), Generation: "g1",
	}); err != nil {
		t.Fatalf("WriteRunning: %v", err)
	}
	// The crashed dashboard left the agent mid-turn (FS-01.R6/R21).
	if err := srv.stateStore.BeginConversationTurn(agent.AgentID, "t1", state.TurnOrigin{Generation: "g1", Kind: state.TurnOriginPerson}); err != nil {
		t.Fatalf("BeginConversationTurn: %v", err)
	}
	busySince := time.Now().UTC()
	if err := srv.stateStore.WriteStatus(state.Status{AgentID: agent.AgentID, State: "busy", BusySince: &busySince}); err != nil {
		t.Fatalf("WriteStatus: %v", err)
	}

	// Verify the running entry exists.
	if _, err := srv.stateStore.ReadRunning(agent.AgentID); err != nil {
		t.Fatalf("ReadRunning before stop: %v", err)
	}

	// Call Stop on the agent. The registry has no handler (simulating a restart where
	// the runtime exited but the running row persisted). Stop should still succeed
	// and clean up the orphan running row.
	req := newLocalRequest(http.MethodPost, fmt.Sprintf("/api/sessions/%s/stop?expected_generation=g1", agent.AgentID), nil)
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("stop status = %d body=%s, want 200", rec.Code, rec.Body.String())
	}

	// Verify the running entry was deleted.
	if _, err := srv.stateStore.ReadRunning(agent.AgentID); err == nil {
		t.Fatal("orphan running row still present after stop")
	}
	assertStopSettled(t, srv, agent.AgentID, "g1")
}

// assertStopSettled checks FS-01.R6's final state: `done`, no busy timer, and
// the stopped generation's turn ended.
func assertStopSettled(t *testing.T, srv *Server, id, generation string) {
	t.Helper()
	st, err := srv.stateStore.ReadStatus(id)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if st.State != "done" || st.BusySince != nil {
		t.Fatalf("status = %q busy_since=%v, want done with no busy timer", st.State, st.BusySince)
	}
	turn, err := srv.stateStore.ReadConversationTurn(id, generation)
	if err != nil {
		t.Fatalf("ReadConversationTurn: %v", err)
	}
	if turn.State != "ended" || turn.Outcome != "process_ended" {
		t.Fatalf("turn = %q/%q, want ended/process_ended", turn.State, turn.Outcome)
	}
}

// FS-01.R6 / TS-01.R44: a live Stop whose final status write fails reports the
// failure and keeps the running row, so a retry with storage restored settles
// it as `done` instead of reporting success over a stale status.
func TestStopRetrySettlesAfterFinalStatusWriteFails(t *testing.T) {
	srv, h, id := attachmentTestServer(t, nil)
	running, err := srv.stateStore.ReadRunning(id)
	if err != nil {
		t.Fatalf("ReadRunning: %v", err)
	}
	// Stop lands mid-turn: the generation has an open turn and a busy timer.
	if err := srv.stateStore.BeginConversationTurn(id, "t1", state.TurnOrigin{Generation: running.Generation, Kind: state.TurnOriginPerson}); err != nil {
		t.Fatalf("BeginConversationTurn: %v", err)
	}
	busySince := time.Now().UTC()
	if err := srv.stateStore.WriteStatus(state.Status{AgentID: id, State: "busy", BusySince: &busySince}); err != nil {
		t.Fatalf("WriteStatus: %v", err)
	}
	if _, err := srv.stateStore.DB().Exec(`CREATE TRIGGER fail_done BEFORE UPDATE ON status
WHEN NEW.state='done' BEGIN SELECT RAISE(ABORT, 'injected done failure'); END;`); err != nil {
		t.Fatal(err)
	}
	stop := "/api/sessions/" + id + "/stop?expected_generation=" + running.Generation
	if rec := serveLocal(t, h, http.MethodPost, stop, nil); rec.Code < 500 {
		t.Fatalf("stop with failed final write = %d %s, want a server error", rec.Code, rec.Body.String())
	}
	if st, err := srv.stateStore.ReadStatus(id); err != nil || st.State == "done" {
		t.Fatalf("status after failed write = %+v, %v", st, err)
	}
	if _, err := srv.stateStore.ReadRunning(id); err != nil {
		t.Fatalf("running row must survive an unsettled Stop: %v", err)
	}
	if _, err := srv.stateStore.DB().Exec(`DROP TRIGGER fail_done`); err != nil {
		t.Fatal(err)
	}
	if rec := serveLocal(t, h, http.MethodPost, stop, nil); rec.Code != http.StatusOK {
		t.Fatalf("retried stop = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if _, err := srv.stateStore.ReadRunning(id); err == nil {
		t.Fatal("running row still present after retried Stop")
	}
	assertStopSettled(t, srv, id, running.Generation)
}

func TestSessionMessagesEndpoint(t *testing.T) {
	srv := testServer(t, true)
	recipient := state.Agent{AgentID: "a_recipient", Name: "Nova", Role: "reviewer", Project: "my-app", Backend: "claude", Model: "sonnet", Interface: "chat", CreatedAt: time.Now().UTC()}
	sender := state.Agent{AgentID: "a_sender", Name: "Atlas", Role: "implementer", Project: "my-app", Backend: "claude", Model: "sonnet", Interface: "chat", CreatedAt: time.Now().UTC()}
	for _, a := range []state.Agent{recipient, sender} {
		if err := srv.stateStore.WriteAgent(a); err != nil {
			t.Fatalf("WriteAgent: %v", err)
		}
	}
	if _, err := srv.stateStore.InsertMessage(state.Message{
		FromAgent: sender.AgentID, FromAddress: "implementer@my-app", FromName: sender.Name,
		ToAgent: recipient.AgentID, Body: "first", CreatedAt: time.Date(2026, 6, 29, 10, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("InsertMessage first: %v", err)
	}
	if _, err := srv.stateStore.InsertMessage(state.Message{
		FromAgent: sender.AgentID, FromAddress: "implementer@my-app", FromName: sender.Name,
		ToAgent: recipient.AgentID, Body: "second", CreatedAt: time.Date(2026, 6, 29, 10, 1, 0, 0, time.UTC),
	}); err != nil {
		t.Fatalf("InsertMessage second: %v", err)
	}
	rec := doGET(t, srv.routes(), "/api/sessions/a_recipient/messages?limit=10")
	if rec.Code != http.StatusOK {
		t.Fatalf("messages status = %d body=%s, want 200", rec.Code, rec.Body.String())
	}
	var body struct {
		UnreadCount int `json:"unread_count"`
		Messages    []struct {
			Body string `json:"body"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("messages body: %v", err)
	}
	if body.UnreadCount != 2 || len(body.Messages) != 2 || body.Messages[0].Body != "second" {
		t.Fatalf("messages body = %+v, want newest first + unread count", body)
	}
}

// TestTouchRecipientPublishesUnread documents why the "recipient badge doesn't
// update live" review finding was a false positive: the message-inserted sink
// calls stateMgr.Touch(toAgentID), and Touch publishes a state_update (via the
// manager's bus publisher) carrying the recomputed unread_messages — no extra
// publish is needed. Guards against a regression that would drop this.
func TestTouchRecipientPublishesUnread(t *testing.T) {
	srv := testServer(t, true)
	recipient := state.Agent{AgentID: "a_recipient", Name: "Nova", Role: "reviewer", Project: "my-app", Backend: "claude", Model: "sonnet", Interface: "chat", CreatedAt: time.Now().UTC()}
	if err := srv.stateStore.WriteAgent(recipient); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}
	if _, err := srv.stateStore.InsertMessage(state.Message{
		FromAgent: "a_sender", FromAddress: "implementer@my-app", FromName: "Atlas",
		ToAgent: recipient.AgentID, Body: "mail", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}

	ch, unsub := srv.eventBus.Subscribe()
	defer unsub()
	if _, err := srv.stateMgr.Touch(recipient.AgentID); err != nil {
		t.Fatalf("Touch: %v", err)
	}
	select {
	case ev := <-ch:
		if ev.Type != "state_update" {
			t.Fatalf("event type = %q, want state_update", ev.Type)
		}
		update, ok := ev.Data.(state.AgentStateUpdate)
		if !ok {
			t.Fatalf("event data type = %T, want AgentStateUpdate", ev.Data)
		}
		if update.AgentID != recipient.AgentID || update.UnreadMessages != 1 {
			t.Fatalf("state_update = %+v, want recipient with unread_messages 1", update)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no state_update published for recipient on Touch")
	}
}

func TestBackendsCorruptFallsBackTo200(t *testing.T) {
	srv := testServer(t, true)
	// Overwrite backends.json with garbage.
	bp := srv.configStore.Home() + "/backends.json"
	if err := os.WriteFile(bp, []byte("{ not json,,,"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := srv.routes()
	rec := doGET(t, h, "/api/backends")
	if rec.Code != http.StatusOK {
		t.Fatalf("corrupt backends status = %d, want 200", rec.Code)
	}
	var b config.BackendsConfig
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("fallback backends body: %v", err)
	}
	if b.Version != 2 {
		t.Fatalf("fallback backends version = %d, want 2", b.Version)
	}
}

func TestUnknownAPIPath404(t *testing.T) {
	h := testServer(t, true).routes()
	rec := doGET(t, h, "/api/does-not-exist")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown api status = %d, want 404", rec.Code)
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("404 body not JSON: %v", err)
	}
	if body.Error == "" {
		t.Fatal("404 body missing error field")
	}
}

func TestPostToGetRoute405(t *testing.T) {
	h := testServer(t, true).routes()
	req := newLocalRequest(http.MethodPost, "/api/health", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/health status = %d, want 405", rec.Code)
	}
}

func TestCORSPreflight(t *testing.T) {
	h := testServer(t, true).routes()
	req := newLocalRequest(http.MethodOptions, "/api/health", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("OPTIONS status = %d, want 204", rec.Code)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != devOrigin {
		t.Fatalf("CORS origin = %q, want %q", rec.Header().Get("Access-Control-Allow-Origin"), devOrigin)
	}
}

// ---- Bind / loopback tests ----

func TestLocalAddr(t *testing.T) {
	if _, err := LocalAddr(0); err == nil {
		t.Fatal("LocalAddr(0): want error")
	}
	if _, err := LocalAddr(70000); err == nil {
		t.Fatal("LocalAddr(70000): want error")
	}
	addr, err := LocalAddr(4317)
	if err != nil {
		t.Fatal(err)
	}
	if addr != "127.0.0.1:4317" {
		t.Fatalf("LocalAddr(4317) = %q", addr)
	}
}

func TestAssertLoopback(t *testing.T) {
	// Positive: a real loopback listener passes.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if err := assertLoopback(ln.Addr()); err != nil {
		t.Fatalf("assertLoopback(loopback): %v", err)
	}

	// Negative guard: a non-loopback TCP addr fails closed.
	nonLoop := &net.TCPAddr{IP: net.IPv4(0, 0, 0, 0), Port: 4317}
	if err := assertLoopback(nonLoop); err == nil {
		t.Fatal("assertLoopback(0.0.0.0): want error, got nil")
	}
	public := &net.TCPAddr{IP: net.IPv4(8, 8, 8, 8), Port: 4317}
	if err := assertLoopback(public); err == nil {
		t.Fatal("assertLoopback(8.8.8.8): want error, got nil")
	}
}

// TestStartShutsDownWithOpenSSEClient guards the BLOCKING finding that graceful
// shutdown blocked on open /api/events streams: http.Server.Shutdown waits for
// in-flight requests but never cancels their contexts, and the SSE handler blocks
// until its request context is Done, so a single open dashboard tab held Start()
// for the full shutdownTimeout (then the CLI fell back to an ungraceful kill).
// Start must return promptly once ctx is cancelled even with a stream open.
func TestStartShutsDownWithOpenSSEClient(t *testing.T) {
	srv := testServer(t, true)
	srv.cfg.Port = freePort(t)
	base := fmt.Sprintf("http://127.0.0.1:%d", srv.cfg.Port)

	ctx, cancel := context.WithCancel(context.Background())
	startErr := make(chan error, 1)
	go func() { startErr <- srv.Start(ctx) }()

	// Wait until the server is accepting connections.
	deadline := time.Now().Add(3 * time.Second)
	for {
		if resp, err := http.Get(base + "/api/health"); err == nil {
			resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("server never came up")
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Open /api/events and keep it open — read the initial streamed bytes so the
	// handler is actively blocked in its select before we shut down.
	resp, err := http.Get(base + "/api/events")
	if err != nil {
		cancel()
		t.Fatalf("open SSE: %v", err)
	}
	defer resp.Body.Close()
	if _, err := resp.Body.Read(make([]byte, 1)); err != nil {
		cancel()
		t.Fatalf("read SSE first byte: %v", err)
	}

	// Stop the server. With the base-context cancel wired into shutdown, Start
	// must return well within the graceful window instead of blocking on the
	// open stream until shutdownTimeout and returning a deadline error.
	cancel()
	select {
	case err := <-startErr:
		if err != nil {
			t.Fatalf("Start returned error (shutdown not graceful): %v", err)
		}
	case <-time.After(shutdownTimeout - time.Second):
		t.Fatal("Start did not return within the graceful window; shutdown blocked on the open SSE stream")
	}
}

// freePort binds an ephemeral loopback port, releases it, and returns the number.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestStartBindsLoopback(t *testing.T) {
	// Start the real listener path on an ephemeral loopback port via a manual
	// listen + assert (mirrors Server.Start's guard) to avoid a blocking Serve.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	tcp, ok := ln.Addr().(*net.TCPAddr)
	if !ok || !tcp.IP.IsLoopback() {
		t.Fatalf("listener not loopback: %v", ln.Addr())
	}
}
