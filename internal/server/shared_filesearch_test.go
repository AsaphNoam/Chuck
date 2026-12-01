package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
)

type fileSearchBody struct {
	Files       []string     `json:"files"`
	SharedFiles []sharedFile `json:"shared_files"`
}

// sharedSearch issues file-search through the HTTP boundary and requires 200:
// no shared-folder condition may change the response status (TS-03.R96).
func sharedSearch(t *testing.T, h http.Handler, agentID, query string) fileSearchBody {
	t.Helper()
	rec := doGET(t, h, "/api/sessions/"+agentID+"/file-search?q="+url.QueryEscape(query))
	if rec.Code != http.StatusOK {
		t.Fatalf("file-search status = %d body=%s, want 200", rec.Code, rec.Body.String())
	}
	var out fileSearchBody
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.SharedFiles == nil {
		t.Fatalf("shared_files missing or null: %s", rec.Body.String())
	}
	return out
}

// seedSharedSearchAgent seeds a running chat agent in project with cwd.
func seedSharedSearchAgent(t *testing.T, srv *Server, agentID, project, cwd string) {
	t.Helper()
	seedChatSessionWithCwd(t, srv, agentID, cwd)
	agent, err := srv.stateStore.ReadAgent(agentID)
	if err != nil {
		t.Fatal(err)
	}
	agent.Project = project
	if err := srv.stateStore.WriteAgent(agent); err != nil {
		t.Fatal(err)
	}
}

func sharedRels(fs []sharedFile) []string {
	out := []string{}
	for _, f := range fs {
		out = append(out, f.Rel)
	}
	return out
}

// TestFileSearchSharedFiles covers FS-03.A97's server half: newest-first order,
// rel tie-break, query ranking, hidden files, absolute paths, and exclusion of
// folders, symlinks and another project's files (TS-03.R96, INV §2/§14).
func TestFileSearchSharedFiles(t *testing.T) {
	srv, h, root := projectFilesServer(t)
	p1, _ := srv.configStore.ReadProject("p1")
	seedSharedSearchAgent(t, srv, "a_sh", "p1", p1.Cwd)

	got := sharedSearch(t, h, "a_sh", "")
	want := []string{"docs/same.ts", "zz/same.ts", "docs/notes.md", "docs/deep/data.CSV", "Notes.md", ".hidden"}
	if !reflect.DeepEqual(sharedRels(got.SharedFiles), want) {
		t.Fatalf("empty query shared = %v, want %v", sharedRels(got.SharedFiles), want)
	}
	for _, f := range got.SharedFiles {
		if f.Path != filepath.Join(root, filepath.FromSlash(f.Rel)) {
			t.Fatalf("path %q for rel %q, want under %q", f.Path, f.Rel, root)
		}
	}
	if !reflect.DeepEqual(got.Files, []string{"checkout.md"}) {
		t.Fatalf("working-directory files = %v, want unchanged", got.Files)
	}

	// Equal scores fall back to newest first; case-insensitive like R30.
	if rels := sharedRels(sharedSearch(t, h, "a_sh", "NOTES").SharedFiles); !reflect.DeepEqual(rels, []string{"docs/notes.md", "Notes.md"}) {
		t.Fatalf("notes query = %v", rels)
	}
	// A stronger basename match leads a path-only match.
	if rels := sharedRels(sharedSearch(t, h, "a_sh", "d").SharedFiles); len(rels) == 0 || rels[0] != "docs/deep/data.CSV" {
		t.Fatalf("d query = %v, want data.CSV first", rels)
	}
	// The symlinked other-project folder never contributes.
	if rels := sharedRels(sharedSearch(t, h, "a_sh", "secret").SharedFiles); len(rels) != 0 {
		t.Fatalf("secret query = %v, want none", rels)
	}
	// Another project's agent sees only that project's folder.
	seedSharedSearchAgent(t, srv, "a_sh2", "p2", p1.Cwd)
	if rels := sharedRels(sharedSearch(t, h, "a_sh2", "").SharedFiles); !reflect.DeepEqual(rels, []string{"secret.md"}) {
		t.Fatalf("p2 shared = %v", rels)
	}
}

// TestFileSearchSharedFilesUnavailable: a busy slot, a missing root and an
// unknown project leave only the shared group empty (TS-03.R96, FS-03.R32).
func TestFileSearchSharedFilesUnavailable(t *testing.T) {
	srv, h, _ := projectFilesServer(t)
	p1, _ := srv.configStore.ReadProject("p1")
	seedSharedSearchAgent(t, srv, "a_busy", "p1", p1.Cwd)

	for i := 0; i < resourceScanSlots; i++ {
		resourceScans <- struct{}{}
	}
	got := sharedSearch(t, h, "a_busy", "")
	for i := 0; i < resourceScanSlots; i++ {
		<-resourceScans
	}
	if len(got.SharedFiles) != 0 || len(got.Files) != 1 {
		t.Fatalf("busy: shared=%v files=%v", got.SharedFiles, got.Files)
	}

	if err := srv.configStore.WriteProject("p3", config.Project{Title: "p3", Cwd: p1.Cwd}); err != nil {
		t.Fatal(err)
	}
	seedSharedSearchAgent(t, srv, "a_missing_root", "p3", p1.Cwd)
	if got := sharedSearch(t, h, "a_missing_root", ""); len(got.SharedFiles) != 0 || len(got.Files) != 1 {
		t.Fatalf("missing root: %+v", got)
	}

	seedSharedSearchAgent(t, srv, "a_no_project", "gone", p1.Cwd)
	if got := sharedSearch(t, h, "a_no_project", ""); len(got.SharedFiles) != 0 {
		t.Fatalf("unknown project: %+v", got)
	}
}

// TestFileSearchSharedFilesNested: a shared file inside the working directory is
// listed once, under the working-directory results (FS-03.R123).
func TestFileSearchSharedFilesNested(t *testing.T) {
	srv, h, root := projectFilesServer(t)
	seedSharedSearchAgent(t, srv, "a_nest_all", "p1", root)
	if got := sharedSearch(t, h, "a_nest_all", ""); len(got.SharedFiles) != 0 {
		t.Fatalf("cwd at root: shared = %v, want none", sharedRels(got.SharedFiles))
	}
	seedSharedSearchAgent(t, srv, "a_nest_docs", "p1", filepath.Join(root, "docs"))
	want := []string{"zz/same.ts", "Notes.md", ".hidden"}
	if got := sharedSearch(t, h, "a_nest_docs", ""); !reflect.DeepEqual(sharedRels(got.SharedFiles), want) {
		t.Fatalf("cwd at docs: shared = %v, want %v", sharedRels(got.SharedFiles), want)
	}
}

// TestFileSearchSharedFilesCap bounds the group at 50 (TS-03.R96).
func TestFileSearchSharedFilesCap(t *testing.T) {
	srv, h, root := projectFilesServer(t)
	at := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 60; i++ {
		p := filepath.Join(root, "bulk", "f"+strconv.Itoa(i)+".txt")
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, p, "x")
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	p1, _ := srv.configStore.ReadProject("p1")
	seedSharedSearchAgent(t, srv, "a_cap", "p1", p1.Cwd)
	if got := sharedSearch(t, h, "a_cap", ""); len(got.SharedFiles) != fileSearchResultCap {
		t.Fatalf("shared count = %d, want %d", len(got.SharedFiles), fileSearchResultCap)
	}
}
