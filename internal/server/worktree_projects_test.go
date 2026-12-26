package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// FS-04.A25 / FS-04.R45: base_branch and setup_command round-trip through the
// project CRUD surface exactly like every other field.
func TestProjectBaseBranchAndSetupCommandRoundTrip(t *testing.T) {
	srv := testServer(t, false)
	h := srv.routes()

	rec := doRequest(t, h, http.MethodPost, "/api/projects", map[string]any{
		"project":       "billing",
		"title":         "Billing",
		"cwd":           "/tmp",
		"base_branch":   " develop ",
		"setup_command": " npm ci ",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST status = %d body=%s, want 201", rec.Code, rec.Body)
	}
	var created projectResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if created.BaseBranch != "develop" || created.SetupCommand != "npm ci" {
		t.Fatalf("created = %+v, want trimmed develop/npm ci", created)
	}

	stored, err := srv.configStore.ReadProject("billing")
	if err != nil {
		t.Fatalf("ReadProject: %v", err)
	}
	if stored.BaseBranch != "develop" || stored.SetupCommand != "npm ci" {
		t.Fatalf("stored = %+v", stored)
	}

	rec = doRequest(t, h, http.MethodPut, "/api/projects/billing", map[string]any{
		"title":         "Billing",
		"cwd":           "/tmp",
		"base_branch":   "main",
		"setup_command": "",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d body=%s, want 200", rec.Code, rec.Body)
	}
	stored, err = srv.configStore.ReadProject("billing")
	if err != nil {
		t.Fatalf("ReadProject after PUT: %v", err)
	}
	if stored.BaseBranch != "main" || stored.SetupCommand != "" {
		t.Fatalf("stored after PUT = %+v", stored)
	}
}

// FS-04.A25: a project file written before these fields existed stays valid,
// reads as empty, and a save that does not touch them leaves the rest intact.
func TestLegacyProjectFileWithoutWorktreeFields(t *testing.T) {
	srv := testServer(t, false)
	h := srv.routes()

	legacy := []byte(`{"title":"Legacy","color":[10,20,30],"cwd":"/tmp","add_dirs":[],"context_prompt":"keep me","archived":false}`)
	path := filepath.Join(srv.configStore.Home(), "projects", "legacy.json")
	if err := os.WriteFile(path, legacy, 0o600); err != nil {
		t.Fatalf("write legacy project: %v", err)
	}

	stored, err := srv.configStore.ReadProject("legacy")
	if err != nil {
		t.Fatalf("ReadProject: %v", err)
	}
	if stored.BaseBranch != "" || stored.SetupCommand != "" {
		t.Fatalf("legacy project = %+v, want empty worktree fields", stored)
	}

	rec := doRequest(t, h, http.MethodPut, "/api/projects/legacy", map[string]any{
		"title":          "Legacy",
		"color":          [3]int{10, 20, 30},
		"cwd":            "/tmp",
		"context_prompt": "keep me",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d body=%s, want 200", rec.Code, rec.Body)
	}
	saved, err := srv.configStore.ReadProject("legacy")
	if err != nil {
		t.Fatalf("ReadProject after PUT: %v", err)
	}
	want := config.Project{Title: "Legacy", Color: [3]int{10, 20, 30}, Cwd: "/tmp", AddDirs: []string{}, ContextPrompt: "keep me"}
	if saved.Title != want.Title || saved.Cwd != want.Cwd || saved.ContextPrompt != want.ContextPrompt ||
		saved.Color != want.Color || saved.BaseBranch != "" || saved.SetupCommand != "" {
		t.Fatalf("saved = %+v, want %+v", saved, want)
	}
}

// ---- Worktree fork, recreation, and deletion (FS-19) ----

// newWorktreeTestRepo makes a real one-commit Git repository and returns its
// path. The whole feature is Git behavior, so these cases run against the
// installed binary rather than a stub.
func newWorktreeTestRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatalf("write README: %v", err)
	}
	run("add", "README.md")
	run("commit", "-m", "initial")
	return dir
}

// seedWorktreeSource writes a project whose cwd is repo and returns the server.
func seedWorktreeSource(t *testing.T, srv *Server, id, repo string, project config.Project) {
	t.Helper()
	project.Title = project.Title + ""
	project.Cwd = repo
	if project.AddDirs == nil {
		project.AddDirs = []string{}
	}
	if err := srv.configStore.WriteProject(id, project); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
}

func forkProject(t *testing.T, srv *Server, sourceID string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	return doRequest(t, srv.routes(), http.MethodPost, "/api/projects/"+sourceID+"/worktree-fork", body)
}

// FS-19.A1 / A7: the fork creates branch + owned checkout + a project copying
// the source fields, the checkout is real, and two sibling forks off the same
// base get distinct branches and checkouts.
func TestWorktreeForkCreatesBranchCheckoutAndProject(t *testing.T) {
	repo := newWorktreeTestRepo(t)
	srv := testServer(t, false)
	seedWorktreeSource(t, srv, "app", repo, config.Project{
		Title: "App", Color: [3]int{10, 20, 30}, ContextPrompt: "shared context",
		AddDirs: []string{"/tmp/extra"},
	})

	rec := forkProject(t, srv, "app", map[string]any{"title": "App fork one", "branch": "chuck/fork-one"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("fork status = %d body=%s, want 201", rec.Code, rec.Body)
	}
	var first forkResult
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil {
		t.Fatalf("decode fork: %v", err)
	}
	if first.Branch != "chuck/fork-one" || first.Base != "main" {
		t.Fatalf("fork = %+v, want branch chuck/fork-one off main", first)
	}
	// The copied fields come from the source; only the cwd differs.
	fork, err := srv.configStore.ReadProject(first.Project.ProjectID)
	if err != nil {
		t.Fatalf("ReadProject(fork): %v", err)
	}
	if fork.Color != [3]int{10, 20, 30} || fork.ContextPrompt != "shared context" ||
		len(fork.AddDirs) != 1 || fork.AddDirs[0] != "/tmp/extra" {
		t.Fatalf("fork project = %+v, want the source's color, prompt, and add_dirs", fork)
	}
	if _, err := os.Stat(filepath.Join(fork.Cwd, "README.md")); err != nil {
		t.Fatalf("checkout content missing: %v", err)
	}
	want, err := srv.configStore.WorktreePath(first.Project.ProjectID)
	if err != nil {
		t.Fatalf("WorktreePath: %v", err)
	}
	if fork.Cwd != want {
		t.Fatalf("fork cwd = %q, want the owned location %q", fork.Cwd, want)
	}
	// Ownership is recorded, and the response already carries the branch so the
	// new card can render it without a second round trip (FS-02.R60).
	row, owned := srv.workspace.ownedWorktree(first.Project.ProjectID)
	if !owned || row.Branch != "chuck/fork-one" || row.RepoPath == "" {
		t.Fatalf("ownership row = %+v owned=%v", row, owned)
	}
	if first.Project.Worktree == nil || first.Project.Worktree.Branch != "chuck/fork-one" {
		t.Fatalf("fork response worktree = %+v", first.Project.Worktree)
	}

	// A sibling fork branches off the same base, not off the first fork.
	rec = forkProject(t, srv, "app", map[string]any{"title": "App fork two", "branch": "chuck/fork-two"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("second fork status = %d body=%s, want 201", rec.Code, rec.Body)
	}
	var second forkResult
	if err := json.Unmarshal(rec.Body.Bytes(), &second); err != nil {
		t.Fatalf("decode second fork: %v", err)
	}
	if second.Base != "main" {
		t.Fatalf("second fork base = %q, want main", second.Base)
	}
	if second.Project.Cwd == first.Project.Cwd {
		t.Fatalf("sibling forks share a checkout: %q", second.Project.Cwd)
	}
}

// FS-19.R11: forking a worktree project still branches off the effective base,
// not off the source project's own branch.
func TestWorktreeForkOfAForkUsesTheEffectiveBase(t *testing.T) {
	repo := newWorktreeTestRepo(t)
	srv := testServer(t, false)
	seedWorktreeSource(t, srv, "app", repo, config.Project{Title: "App"})

	rec := forkProject(t, srv, "app", map[string]any{"title": "First", "branch": "chuck/first"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("fork status = %d body=%s", rec.Code, rec.Body)
	}
	var first forkResult
	_ = json.Unmarshal(rec.Body.Bytes(), &first)

	rec = forkProject(t, srv, first.Project.ProjectID, map[string]any{"title": "Second", "branch": "chuck/second"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("nested fork status = %d body=%s", rec.Code, rec.Body)
	}
	var second forkResult
	_ = json.Unmarshal(rec.Body.Bytes(), &second)
	if second.Base != "main" {
		t.Fatalf("nested fork base = %q, want main (never the source's own branch)", second.Base)
	}
}

// FS-19.R7/R8/R11: a nested fork records the shared Git directory, not its
// disposable parent checkout, so it can still recreate and delete itself after
// the parent has been removed.
func TestWorktreeNestedForkSurvivesParentCheckoutDeletion(t *testing.T) {
	repo := newWorktreeTestRepo(t)
	srv := testServer(t, false)
	seedWorktreeSource(t, srv, "app", repo, config.Project{Title: "App"})

	rec := forkProject(t, srv, "app", map[string]any{"title": "First", "branch": "chuck/first"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("first fork status = %d body=%s", rec.Code, rec.Body)
	}
	var first forkResult
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil {
		t.Fatalf("decode first fork: %v", err)
	}

	rec = forkProject(t, srv, first.Project.ProjectID, map[string]any{"title": "Second", "branch": "chuck/second"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("nested fork status = %d body=%s", rec.Code, rec.Body)
	}
	var second forkResult
	if err := json.Unmarshal(rec.Body.Bytes(), &second); err != nil {
		t.Fatalf("decode nested fork: %v", err)
	}
	row, owned := srv.workspace.ownedWorktree(second.Project.ProjectID)
	if !owned || !sameCheckoutPath(row.RepoPath, filepath.Join(repo, ".git")) {
		t.Fatalf("nested ownership row = %+v, want the shared Git directory", row)
	}

	// This is the explicit, consented parent-checkout deletion from FS-19.R8.
	rec = doRequest(t, srv.routes(), http.MethodPost, "/api/projects/"+first.Project.ProjectID+"/archive",
		map[string]any{"delete_checkout": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("archive parent status = %d body=%s", rec.Code, rec.Body)
	}
	if isExistingDir(first.Project.Cwd) {
		t.Fatal("consented parent archive left its checkout in place")
	}

	if err := os.RemoveAll(second.Project.Cwd); err != nil {
		t.Fatalf("remove nested checkout out of band: %v", err)
	}
	recreated, _, ae := srv.workspace.ensureWorktreeCheckout(t.Context(), second.Project.ProjectID, second.Project.Cwd)
	if ae != nil || !recreated {
		t.Fatalf("recreate nested checkout recreated=%v error=%v", recreated, ae)
	}
	rec = doRequest(t, srv.routes(), http.MethodPost, "/api/projects/"+second.Project.ProjectID+"/archive",
		map[string]any{"delete_checkout": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("archive nested project status = %d body=%s", rec.Code, rec.Body)
	}
	if isExistingDir(second.Project.Cwd) {
		t.Fatal("consented nested archive left its checkout in place")
	}
}

// FS-19.A2 / R3: a failing setup command still yields a launchable project and
// a visible warning carrying the captured output.
func TestWorktreeForkFailingSetupStillCreatesTheProject(t *testing.T) {
	repo := newWorktreeTestRepo(t)
	srv := testServer(t, false)
	seedWorktreeSource(t, srv, "app", repo, config.Project{
		Title: "App", SetupCommand: "echo bootstrapping; exit 3",
	})

	rec := forkProject(t, srv, "app", map[string]any{"title": "Fork", "branch": "chuck/setup-fails"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("fork status = %d body=%s, want 201", rec.Code, rec.Body)
	}
	var result forkResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode fork: %v", err)
	}
	if !strings.Contains(result.Warning, "setup command failed") || !strings.Contains(result.Warning, "bootstrapping") {
		t.Fatalf("warning = %q, want the failure and its captured output", result.Warning)
	}
	if _, err := srv.configStore.ReadProject(result.Project.ProjectID); err != nil {
		t.Fatalf("project was undone by a failing setup: %v", err)
	}
	if !isExistingDir(result.Project.Cwd) {
		t.Fatal("checkout was undone by a failing setup")
	}
	// The outcome survives the request on the ownership row (TS-12.R5).
	row, _ := srv.workspace.ownedWorktree(result.Project.ProjectID)
	if row.SetupOK == nil || *row.SetupOK {
		t.Fatalf("setup_ok = %v, want false", row.SetupOK)
	}
}

// TS-12.R5: setup output is streamed into a 64 KiB UTF-8 tail while the
// command runs, so a verbose bootstrap cannot first accumulate in memory.
func TestWorktreeSetupOutputKeepsBoundedUTF8Tail(t *testing.T) {
	repo := newWorktreeTestRepo(t)
	srv := testServer(t, false)
	seedWorktreeSource(t, srv, "app", repo, config.Project{
		Title: "App", SetupCommand: "printf '%070000d' 0; printf ' €tail'; exit 3",
	})

	rec := forkProject(t, srv, "app", map[string]any{"title": "Fork", "branch": "chuck/large-setup-output"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("fork status = %d body=%s", rec.Code, rec.Body)
	}
	var result forkResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode fork: %v", err)
	}
	row, owned := srv.workspace.ownedWorktree(result.Project.ProjectID)
	if !owned {
		t.Fatal("setup result has no ownership row")
	}
	if len(row.SetupOutput) != setupOutputLimit {
		t.Fatalf("stored setup output is %d bytes, want %d-byte tail", len(row.SetupOutput), setupOutputLimit)
	}
	if !utf8.ValidString(row.SetupOutput) {
		t.Fatalf("stored setup output is not valid UTF-8: %q", row.SetupOutput[:32])
	}
	if !strings.HasSuffix(row.SetupOutput, " €tail") {
		t.Fatalf("stored setup tail = %q, want final UTF-8 marker", row.SetupOutput[len(row.SetupOutput)-32:])
	}
}

// FS-19.A6 / R9 / R10: a non-repo project offers no fork, and a colliding
// branch fails actionably leaving no project, branch, or directory behind.
func TestWorktreeForkRejectionsLeaveNothingBehind(t *testing.T) {
	repo := newWorktreeTestRepo(t)
	srv := testServer(t, false)
	seedWorktreeSource(t, srv, "app", repo, config.Project{Title: "App"})
	seedWorktreeSource(t, srv, "plain", t.TempDir(), config.Project{Title: "Plain"})

	rec := forkProject(t, srv, "plain", map[string]any{"title": "Nope", "branch": "chuck/nope"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("non-repo fork status = %d body=%s, want 422", rec.Code, rec.Body)
	}
	if body := rec.Body.String(); !strings.Contains(body, `project \"Plain\" is not inside`) || strings.Contains(body, `\"plain\"`) {
		t.Fatalf("non-repo body = %s", rec.Body)
	}

	rec = forkProject(t, srv, "app", map[string]any{"title": "Taken", "branch": "chuck/taken"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("first fork status = %d body=%s", rec.Code, rec.Body)
	}
	before, err := srv.configStore.ListProjects()
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}

	rec = forkProject(t, srv, "app", map[string]any{"title": "Taken again", "branch": "chuck/taken"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("colliding fork status = %d body=%s, want 422", rec.Code, rec.Body)
	}
	after, err := srv.configStore.ListProjects()
	if err != nil {
		t.Fatalf("ListProjects after: %v", err)
	}
	if len(after) != len(before) {
		t.Fatalf("colliding fork left %d projects, want %d", len(after), len(before))
	}
	entries, err := os.ReadDir(srv.configStore.WorktreesRoot())
	if err != nil {
		t.Fatalf("ReadDir worktrees: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("worktrees root holds %d entries, want only the successful fork", len(entries))
	}
}

// An archived source cannot be forked (FS-19.R9, TS-12 §3).
func TestWorktreeForkRejectsArchivedSource(t *testing.T) {
	repo := newWorktreeTestRepo(t)
	srv := testServer(t, false)
	seedWorktreeSource(t, srv, "app", repo, config.Project{Title: "App", Archived: true})

	rec := forkProject(t, srv, "app", map[string]any{"title": "Fork", "branch": "chuck/x"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d body=%s, want 422", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "archived") {
		t.Fatalf("body = %s", rec.Body)
	}
}

// FS-19.A3 / R7, TS-12.R4: with the owned checkout deleted out of band, the
// shared start step recreates it on the recorded branch and re-runs setup; with
// the branch also gone the start fails with an actionable error and creates
// nothing.
func TestWorktreeCheckoutRecreationAndMissingBranch(t *testing.T) {
	repo := newWorktreeTestRepo(t)
	srv := testServer(t, false)
	seedWorktreeSource(t, srv, "app", repo, config.Project{
		Title: "App", SetupCommand: "echo setup-ran > setup-marker.txt",
	})

	rec := forkProject(t, srv, "app", map[string]any{"title": "Fork", "branch": "chuck/recreate"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("fork status = %d body=%s", rec.Code, rec.Body)
	}
	var result forkResult
	_ = json.Unmarshal(rec.Body.Bytes(), &result)
	forkID, checkout := result.Project.ProjectID, result.Project.Cwd

	if err := os.RemoveAll(checkout); err != nil {
		t.Fatalf("RemoveAll: %v", err)
	}
	recreated, warning, ae := srv.workspace.ensureWorktreeCheckout(t.Context(), forkID, checkout)
	if ae != nil {
		t.Fatalf("ensureWorktreeCheckout: %v", ae)
	}
	if !recreated {
		t.Fatal("recreation was not reported")
	}
	if warning != "" {
		t.Fatalf("warning = %q, want none for a succeeding setup", warning)
	}
	if _, err := os.Stat(filepath.Join(checkout, "README.md")); err != nil {
		t.Fatalf("recreated checkout content missing: %v", err)
	}
	// Setup ran again inside the fresh checkout (FS-19.R7).
	if _, err := os.Stat(filepath.Join(checkout, "setup-marker.txt")); err != nil {
		t.Fatalf("setup did not re-run on recreation: %v", err)
	}
	// A present checkout is left completely alone.
	recreated, _, ae = srv.workspace.ensureWorktreeCheckout(t.Context(), forkID, checkout)
	if ae != nil || recreated {
		t.Fatalf("second call recreated=%v ae=%v, want a no-op", recreated, ae)
	}

	// Branch gone as well: the start fails and never substitutes the base.
	if err := os.RemoveAll(checkout); err != nil {
		t.Fatalf("RemoveAll: %v", err)
	}
	git := srv.workspace.worktreeGit()
	if err := git.PruneWorktrees(t.Context(), repo); err != nil {
		t.Fatalf("PruneWorktrees: %v", err)
	}
	if err := git.DeleteBranch(t.Context(), repo, "chuck/recreate"); err != nil {
		t.Fatalf("DeleteBranch: %v", err)
	}
	_, _, ae = srv.workspace.ensureWorktreeCheckout(t.Context(), forkID, checkout)
	if ae == nil {
		t.Fatal("start succeeded with the recorded branch deleted")
	}
	if !strings.Contains(ae.Message, "chuck/recreate") {
		t.Fatalf("error = %q, want it to name the missing branch", ae.Message)
	}
	if isExistingDir(checkout) {
		t.Fatal("a failed start created a checkout")
	}
}

// CR-A3-1 / FS-19.R7: a directory reusing the owned checkout path is not the
// project's checkout unless it belongs to the recorded repository. A foreign
// repository's worktree refuses a frozen Resume, a plain directory refuses the
// shared start step, and neither is repaired or deleted.
func TestOwnedCheckoutPathReuseIsRefused(t *testing.T) {
	repo := newWorktreeTestRepo(t)
	foreign := newWorktreeTestRepo(t)
	fake := buildFakeACP(t)
	t.Setenv("FAKEACP_SCENARIO", "stream_text")
	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(fake)
	seedWorktreeSource(t, srv, "app", repo, config.Project{Title: "App"})
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl"}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}
	rec := forkProject(t, srv, "app", map[string]any{"title": "Fork", "branch": "chuck/reuse"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("fork status = %d body=%s", rec.Code, rec.Body)
	}
	var result forkResult
	_ = json.Unmarshal(rec.Body.Bytes(), &result)
	forkID, checkout := result.Project.ProjectID, result.Project.Cwd

	ts := httptest.NewServer(srv.routes())
	defer ts.Close()
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })
	agentID := launchAndWaitIdle(t, ts, "impl", forkID)
	if resp, body := post(t, ts.URL+"/api/sessions/"+agentID+"/stop", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("stop status = %d: %s", resp.StatusCode, body)
	}

	if err := os.RemoveAll(checkout); err != nil {
		t.Fatalf("RemoveAll: %v", err)
	}
	if out, err := exec.Command("git", "-C", foreign, "worktree", "add", "-b", "other", checkout).CombinedOutput(); err != nil {
		t.Fatalf("foreign worktree add: %v\n%s", err, out)
	}
	resp, body := post(t, ts.URL+"/api/sessions/"+agentID+"/resume", nil)
	if resp.StatusCode == http.StatusOK || !strings.Contains(string(body), "no longer a checkout") {
		t.Fatalf("resume into a foreign repository = %d %s, want refusal", resp.StatusCode, body)
	}
	if out, err := exec.Command("git", "-C", checkout, "branch", "--show-current").Output(); err != nil || strings.TrimSpace(string(out)) != "other" {
		t.Fatalf("foreign checkout was altered: branch=%q err=%v", out, err)
	}

	if err := exec.Command("git", "-C", foreign, "worktree", "remove", "--force", checkout).Run(); err != nil {
		t.Fatalf("remove foreign worktree: %v", err)
	}
	if err := os.MkdirAll(checkout, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	marker := filepath.Join(checkout, "keep.txt")
	if err := os.WriteFile(marker, []byte("mine\n"), 0o600); err != nil {
		t.Fatalf("write marker: %v", err)
	}
	if _, _, ae := srv.workspace.ensureWorktreeCheckout(t.Context(), forkID, checkout); ae == nil {
		t.Fatal("a plain directory at the owned path was accepted as the checkout")
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("plain directory contents were touched: %v", err)
	}
}

// A project that owns nothing keeps the plain missing-directory error, so an
// ordinary misconfigured project is still diagnosable (INV §2 — one step, same
// message).
func TestEnsureWorktreeCheckoutOnUnownedProject(t *testing.T) {
	srv := testServer(t, false)
	_, _, ae := srv.workspace.ensureWorktreeCheckout(t.Context(), "plain", "/no/such/dir")
	if ae == nil || !strings.Contains(ae.Message, "does not exist") {
		t.Fatalf("ae = %v, want the missing-directory error", ae)
	}
}

// FS-19.A4 / R8, TS-12.R7: archiving with consent removes the checkout and its
// registration while the branch and commits survive; declining keeps it.
func TestArchiveDeletesCheckoutOnlyWithConsent(t *testing.T) {
	repo := newWorktreeTestRepo(t)
	srv := testServer(t, false)
	seedWorktreeSource(t, srv, "app", repo, config.Project{Title: "App"})

	rec := forkProject(t, srv, "app", map[string]any{"title": "Fork", "branch": "chuck/archive-me"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("fork status = %d body=%s", rec.Code, rec.Body)
	}
	var result forkResult
	_ = json.Unmarshal(rec.Body.Bytes(), &result)
	forkID, checkout := result.Project.ProjectID, result.Project.Cwd

	// Declining keeps the checkout: the absent field never deletes.
	rec = doRequest(t, srv.routes(), http.MethodPost, "/api/projects/"+forkID+"/archive", map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("archive status = %d body=%s", rec.Code, rec.Body)
	}
	if !isExistingDir(checkout) {
		t.Fatal("archiving without consent deleted the checkout")
	}
	if _, owned := srv.workspace.ownedWorktree(forkID); !owned {
		t.Fatal("ownership row was dropped without consent")
	}

	rec = doRequest(t, srv.routes(), http.MethodPost, "/api/projects/"+forkID+"/restore", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("restore status = %d body=%s", rec.Code, rec.Body)
	}
	rec = doRequest(t, srv.routes(), http.MethodPost, "/api/projects/"+forkID+"/archive",
		map[string]any{"delete_checkout": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("consented archive status = %d body=%s", rec.Code, rec.Body)
	}
	var archived archiveProjectActionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &archived); err != nil {
		t.Fatalf("decode archive: %v", err)
	}
	if !archived.CheckoutDeleted || archived.CheckoutWarning != "" {
		t.Fatalf("archive response = %+v, want a clean deletion", archived)
	}
	if isExistingDir(checkout) {
		t.Fatal("consented archive left the checkout in place")
	}
	if _, owned := srv.workspace.ownedWorktree(forkID); owned {
		t.Fatal("ownership row survived the deletion")
	}
	// The branch and its commits survive in the source repository.
	exists, err := srv.workspace.worktreeGit().BranchExists(t.Context(), repo, "chuck/archive-me")
	if err != nil {
		t.Fatalf("BranchExists: %v", err)
	}
	if !exists {
		t.Fatal("the branch was deleted along with its checkout")
	}
}

// FS-19.A5 / R4: a project whose cwd is a worktree Chuck did not create is
// external — no ownership row, no deletion, and consent is a no-op.
func TestExternalCheckoutIsNeverDeleted(t *testing.T) {
	repo := newWorktreeTestRepo(t)
	srv := testServer(t, false)
	external := filepath.Join(t.TempDir(), "user-worktree")
	if err := srv.workspace.worktreeGit().AddWorktree(t.Context(), repo, external, "mine", "main"); err != nil {
		t.Fatalf("AddWorktree: %v", err)
	}
	seedWorktreeSource(t, srv, "ext", external, config.Project{Title: "External"})

	if _, owned := srv.workspace.ownedWorktree("ext"); owned {
		t.Fatal("an external checkout was recorded as owned")
	}
	rec := doRequest(t, srv.routes(), http.MethodPost, "/api/projects/ext/archive",
		map[string]any{"delete_checkout": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("archive status = %d body=%s", rec.Code, rec.Body)
	}
	var archived archiveProjectActionResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &archived)
	if archived.CheckoutDeleted {
		t.Fatal("consent deleted an external checkout")
	}
	if !isExistingDir(external) {
		t.Fatal("the external checkout was removed")
	}

	rec = doRequest(t, srv.routes(), http.MethodDelete, "/api/projects/ext?delete_checkout=true", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d body=%s, want 204", rec.Code, rec.Body)
	}
	if !isExistingDir(external) {
		t.Fatal("deleting the project removed the external checkout")
	}
}

func TestForceDeleteRefusesOwnedCheckoutWhileAgentRuns(t *testing.T) {
	repo := newWorktreeTestRepo(t)
	srv := testServer(t, false)
	seedWorktreeSource(t, srv, "app", repo, config.Project{Title: "App"})
	rec := forkProject(t, srv, "app", map[string]any{"title": "Busy fork", "branch": "chuck/busy"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("fork status = %d body=%s", rec.Code, rec.Body)
	}
	var result forkResult
	_ = json.Unmarshal(rec.Body.Bytes(), &result)
	seedRunningAgentWithProject(t, srv, result.Project.ProjectID)
	rec = doRequest(t, srv.routes(), http.MethodDelete, "/api/projects/"+result.Project.ProjectID+"?force=true&delete_checkout=true", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("delete status = %d body=%s, want 409", rec.Code, rec.Body)
	}
	if !isExistingDir(result.Project.Cwd) {
		t.Fatal("force delete removed a running agent's checkout")
	}
}

func TestProjectCheckoutRemovalRefusesAliasedStart(t *testing.T) {
	repo := newWorktreeTestRepo(t)
	srv := testServer(t, false)
	seedWorktreeSource(t, srv, "app", repo, config.Project{Title: "App"})
	rec := forkProject(t, srv, "app", map[string]any{"title": "Busy fork", "branch": "chuck/alias"})
	var result forkResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); rec.Code != http.StatusCreated || err != nil {
		t.Fatalf("fork = %d %s (%v)", rec.Code, rec.Body, err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(result.Project.Cwd, alias); err != nil {
		t.Fatal(err)
	}
	if !srv.claimLifecycle("ordinary") {
		t.Fatal("claim ordinary start")
	}
	defer srv.releaseLifecycle("ordinary")
	if _, ae := srv.workspace.resolveStartCheckout(t.Context(), "ordinary", "app", "", alias); ae != nil {
		t.Fatal(ae)
	}
	rec = doRequest(t, srv.routes(), http.MethodPost, "/api/projects/"+result.Project.ProjectID+"/archive",
		map[string]any{"delete_checkout": true, "dirty_known": true})
	var archived archiveProjectActionResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &archived); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("archive = %d %s (%v)", rec.Code, rec.Body, err)
	}
	if archived.CheckoutDeleted || !strings.Contains(archived.CheckoutWarning, "still running") {
		t.Fatalf("archive did not refuse checkout deletion: %+v", archived)
	}
	if _, err := os.Stat(filepath.Join(result.Project.Cwd, "README.md")); err != nil {
		t.Fatalf("checkout content lost: %v", err)
	}
}

func TestArchiveRechecksCleanCheckoutBeforeDeletion(t *testing.T) {
	repo := newWorktreeTestRepo(t)
	srv := testServer(t, false)
	seedWorktreeSource(t, srv, "app", repo, config.Project{Title: "App"})
	rec := forkProject(t, srv, "app", map[string]any{"title": "Race fork", "branch": "chuck/race"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("fork status = %d body=%s", rec.Code, rec.Body)
	}
	var result forkResult
	_ = json.Unmarshal(rec.Body.Bytes(), &result)
	if err := os.WriteFile(filepath.Join(result.Project.Cwd, "late.txt"), []byte("late\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec = doRequest(t, srv.routes(), http.MethodPost, "/api/projects/"+result.Project.ProjectID+"/archive", map[string]any{
		"delete_checkout": true, "dirty_known": true, "dirty": false,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("archive status = %d body=%s", rec.Code, rec.Body)
	}
	var archived archiveProjectActionResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &archived)
	if archived.CheckoutDeleted || !strings.Contains(archived.CheckoutWarning, "gained uncommitted changes") {
		t.Fatalf("archive response = %+v, want freshness refusal", archived)
	}
	if !isExistingDir(result.Project.Cwd) {
		t.Fatal("freshness refusal removed checkout")
	}
}

func TestWorktreeStatusSurfacesOwnershipStoreFailure(t *testing.T) {
	srv := testServer(t, false)
	seedWorktreeSource(t, srv, "app", t.TempDir(), config.Project{Title: "App"})
	if err := srv.stateStore.Close(); err != nil {
		t.Fatal(err)
	}
	rec := doRequest(t, srv.routes(), http.MethodGet, "/api/projects/app/worktree", nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d body=%s, want 500", rec.Code, rec.Body)
	}
}

// TS-12 §3 / R6: the status endpoint answers ownership, branch, base, and a
// dirty state that is known rather than assumed, and the projects list carries
// the cheap enrichment.
func TestWorktreeStatusAndListEnrichment(t *testing.T) {
	repo := newWorktreeTestRepo(t)
	srv := testServer(t, false)
	seedWorktreeSource(t, srv, "app", repo, config.Project{Title: "App"})
	h := srv.routes()

	rec := doGET(t, h, "/api/projects/app/worktree")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body)
	}
	var source worktreeStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &source); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if source.Owned || !source.RepoBacked || source.Base != "main" {
		t.Fatalf("source status = %+v, want repo-backed, unowned, base main", source)
	}

	rec = forkProject(t, srv, "app", map[string]any{"title": "Fork", "branch": "chuck/status"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("fork status = %d body=%s", rec.Code, rec.Body)
	}
	var result forkResult
	_ = json.Unmarshal(rec.Body.Bytes(), &result)
	forkID := result.Project.ProjectID

	rec = doGET(t, h, "/api/projects/"+forkID+"/worktree")
	var forked worktreeStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &forked); err != nil {
		t.Fatalf("decode fork status: %v", err)
	}
	if !forked.Owned || forked.Branch != "chuck/status" {
		t.Fatalf("fork status = %+v", forked)
	}
	if !forked.DirtyKnown || forked.Dirty {
		t.Fatalf("fresh checkout dirty=%v known=%v, want a known-clean answer", forked.Dirty, forked.DirtyKnown)
	}
	if err := os.WriteFile(filepath.Join(result.Project.Cwd, "wip.txt"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write wip: %v", err)
	}
	rec = doGET(t, h, "/api/projects/"+forkID+"/worktree")
	_ = json.Unmarshal(rec.Body.Bytes(), &forked)
	if !forked.DirtyKnown || !forked.Dirty {
		t.Fatalf("dirty checkout reported dirty=%v known=%v", forked.Dirty, forked.DirtyKnown)
	}

	rec = doGET(t, h, "/api/projects")
	var list map[string]projectResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if entry := list["app"]; !entry.RepoBacked || entry.Worktree != nil {
		t.Fatalf("source list entry = %+v, want repo-backed and unowned", entry)
	}
	if entry := list[forkID]; entry.Worktree == nil || entry.Worktree.Branch != "chuck/status" {
		t.Fatalf("fork list entry = %+v", entry)
	}
}

// TS-12.R4 / INV §5: two starts observing the same missing checkout must not
// both run `git worktree add` at that path. Exactly one owns recreation; the
// others wait for the same readiness result.
func TestConcurrentCheckoutRecreationClaimsOnce(t *testing.T) {
	repo := newWorktreeTestRepo(t)
	srv := testServer(t, false)
	seedWorktreeSource(t, srv, "app", repo, config.Project{Title: "App"})

	rec := forkProject(t, srv, "app", map[string]any{"title": "Fork", "branch": "chuck/race"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("fork status = %d body=%s", rec.Code, rec.Body)
	}
	var result forkResult
	_ = json.Unmarshal(rec.Body.Bytes(), &result)
	forkID, checkout := result.Project.ProjectID, result.Project.Cwd

	if err := os.RemoveAll(checkout); err != nil {
		t.Fatalf("RemoveAll: %v", err)
	}

	const starts = 4
	// Hold admission until every caller has joined the same readiness cohort.
	_, releaseClaim, err := srv.workspace.claimWorktreeRecreate(t.Context(), forkID)
	if err != nil {
		t.Fatal(err)
	}
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		creates  int
		failures []string
	)
	start := make(chan struct{})
	for i := 0; i < starts; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			recreated, _, ae := srv.workspace.ensureWorktreeCheckout(context.Background(), forkID, checkout)
			mu.Lock()
			defer mu.Unlock()
			if ae != nil {
				failures = append(failures, ae.Message)
				return
			}
			if recreated {
				creates++
			}
		}()
	}
	close(start)
	deadline := time.Now().Add(5 * time.Second)
	for {
		srv.workspace.worktreeMu.Lock()
		joined := srv.workspace.worktreeLocks[forkID].refs == starts+1
		srv.workspace.worktreeMu.Unlock()
		if joined || time.Now().After(deadline) {
			releaseClaim()
			if !joined {
				t.Fatal("starts did not join readiness claim")
			}
			break
		}
		time.Sleep(time.Millisecond)
	}
	wg.Wait()

	if len(failures) > 0 {
		t.Fatalf("concurrent starts failed: %v", failures)
	}
	if creates != starts {
		t.Fatalf("recreation-ready starts = %d, want %d", creates, starts)
	}
	if _, err := os.Stat(filepath.Join(checkout, "README.md")); err != nil {
		t.Fatalf("checkout missing after the race: %v", err)
	}
}

// FS-19.R3/R7, TS-12.R4/R5: a start that arrives after git has created the
// checkout still joins the setup owner. A canceled waiter leaves that owner
// running, and later waiters receive the owner's setup warning.
func TestCheckoutReadinessBracketsDirectoryCreationAndSharesSetupResult(t *testing.T) {
	repo := newWorktreeTestRepo(t)
	srv := testServer(t, false)
	seedWorktreeSource(t, srv, "app", repo, config.Project{Title: "App"})
	rec := forkProject(t, srv, "app", map[string]any{"title": "Fork", "branch": "chuck/readiness"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("fork status = %d body=%s", rec.Code, rec.Body)
	}
	var result forkResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode fork: %v", err)
	}
	forkID, checkout := result.Project.ProjectID, result.Project.Cwd
	marker := filepath.Join(checkout, "setup-started")
	release := filepath.Join(checkout, "setup-release")
	project, err := srv.configStore.ReadProject(forkID)
	if err != nil {
		t.Fatal(err)
	}
	project.SetupCommand = "printf started > setup-started; while [ ! -f setup-release ]; do sleep 0.01; done; echo setup-failed >&2; exit 3"
	if err := srv.configStore.WriteProject(forkID, project); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(checkout); err != nil {
		t.Fatal(err)
	}

	type outcome struct {
		recreated bool
		warning   string
		ae        *runtime.APIError
	}
	ownerCtx, cancelOwner := context.WithCancel(context.Background())
	t.Cleanup(func() {
		_ = os.WriteFile(release, nil, 0o600)
		cancelOwner()
	})
	ownerDone := make(chan outcome, 1)
	go func() {
		recreated, warning, ae := srv.workspace.ensureWorktreeCheckout(ownerCtx, forkID, checkout)
		ownerDone <- outcome{recreated: recreated, warning: warning, ae: ae}
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("setup did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}

	waitCtx, cancel := context.WithCancel(context.Background())
	waiterDone := make(chan outcome, 1)
	go func() {
		recreated, warning, ae := srv.workspace.ensureWorktreeCheckout(waitCtx, forkID, checkout)
		waiterDone <- outcome{recreated: recreated, warning: warning, ae: ae}
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case got := <-waiterDone:
		if got.ae == nil || !strings.Contains(got.ae.Message, "context canceled") {
			t.Fatalf("canceled waiter = %+v, want context cancellation", got)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled waiter remained blocked")
	}
	select {
	case got := <-ownerDone:
		t.Fatalf("owner completed before setup release: %+v", got)
	default:
	}

	laterDone := make(chan outcome, 1)
	go func() {
		recreated, warning, ae := srv.workspace.ensureWorktreeCheckout(context.Background(), forkID, checkout)
		laterDone <- outcome{recreated: recreated, warning: warning, ae: ae}
	}()
	select {
	case got := <-laterDone:
		t.Fatalf("later waiter crossed unfinished setup: %+v", got)
	case <-time.After(50 * time.Millisecond):
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	await := func(done <-chan outcome) outcome {
		t.Helper()
		select {
		case got := <-done:
			return got
		case <-time.After(5 * time.Second):
			t.Fatal("start did not complete after setup release")
			return outcome{}
		}
	}
	owner := await(ownerDone)
	later := await(laterDone)
	if owner.ae != nil || !owner.recreated || !strings.Contains(owner.warning, "setup command failed") {
		t.Fatalf("owner = %+v, want recreation warning", owner)
	}
	if later.ae != nil || !later.recreated || !strings.Contains(later.warning, "setup command failed") {
		t.Fatalf("later waiter = %+v, want shared setup warning", later)
	}
}

// TS-12.R11 (ASRA-4): cancellation or the deadline ends the whole setup tree,
// and a descendant holding the inherited output pipes cannot keep the setup
// (and the recreation request waiting on it) open beyond the drain bound.
func TestProjectSetupContainsDescendantsOnCancelAndDeadline(t *testing.T) {
	for _, tc := range []struct {
		name string
		want string
	}{
		{name: "cancel", want: "setup command canceled"},
		{name: "parent deadline", want: "parent deadline exceeded"},
		{name: "setup limit", want: "setup command timed out after 200ms"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := testServer(t, false)
			dir := t.TempDir()
			pidFile := filepath.Join(dir, "child.pid")
			if err := srv.configStore.WriteProject("app", config.Project{Title: "App", Cwd: dir, AddDirs: []string{},
				SetupCommand: "sleep 30 & echo $! > " + pidFile + "; wait"}); err != nil {
				t.Fatal(err)
			}
			if err := srv.stateStore.InsertProjectWorktree(state.ProjectWorktree{
				Project: "app", RepoPath: "/repo", Branch: "app", CheckoutPath: dir,
			}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.name == "setup limit" {
				old := setupTimeout
				setupTimeout = 200 * time.Millisecond
				t.Cleanup(func() { setupTimeout = old })
			} else if tc.name == "parent deadline" {
				var deadlineCancel context.CancelFunc
				ctx, deadlineCancel = context.WithTimeout(ctx, 200*time.Millisecond)
				defer deadlineCancel()
			} else {
				time.AfterFunc(200*time.Millisecond, cancel)
			}

			start := time.Now()
			warning := srv.workspace.runProjectSetup(ctx, "app", dir)
			if elapsed := time.Since(start); elapsed > 3*time.Second {
				t.Fatalf("setup returned after %s; descendant held it open", elapsed)
			}
			if !strings.Contains(warning, tc.want) {
				t.Fatalf("warning = %q, want %q", warning, tc.want)
			}
			if tc.name != "setup limit" && strings.Contains(warning, "timed out") {
				t.Fatalf("warning misreports setup limit: %q", warning)
			}
			row, err := srv.stateStore.ReadProjectWorktree("app")
			if err != nil {
				t.Fatal(err)
			}
			if row.SetupOK == nil || *row.SetupOK || !strings.Contains(row.SetupOutput, tc.want) {
				t.Fatalf("want stored failure containing %q, got %+v", tc.want, row)
			}
			raw, err := os.ReadFile(pidFile)
			if err != nil {
				t.Fatalf("read descendant pid: %v", err)
			}
			child, err := strconv.Atoi(strings.TrimSpace(string(raw)))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })
			deadline := time.Now().Add(2 * time.Second)
			for syscall.Kill(child, 0) == nil {
				if time.Now().After(deadline) {
					t.Fatal("setup descendant survived cancellation")
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
}

// TS-12.R11: a setup that exits while a background descendant still holds its
// output returns within the drain bound instead of waiting for that child.
func TestProjectSetupBoundsInheritedOutputDrain(t *testing.T) {
	srv := testServer(t, false)
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	if err := srv.configStore.WriteProject("app", config.Project{Title: "App", Cwd: dir, AddDirs: []string{},
		SetupCommand: "sleep 30 & echo $! > " + pidFile + "; exit 0"}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	srv.workspace.runProjectSetup(context.Background(), "app", dir)
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("setup returned after %s; inherited pipe held it open", elapsed)
	}
	if raw, err := os.ReadFile(pidFile); err == nil {
		if child, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
			_ = syscall.Kill(child, syscall.SIGKILL)
		}
	}
}
