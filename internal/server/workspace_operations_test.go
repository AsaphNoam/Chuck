package server

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/pipeline"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// These tests use the workspace owner with SQLite, real Git, and the production
// lifecycle gate. They require neither a Server nor a provider.
func workspaceOperationsFixture(t *testing.T) (*workspaceOperations, *lifecycleGate) {
	t.Helper()
	cfg := config.NewWithHome(t.TempDir())
	if err := cfg.EnsureLayout(); err != nil {
		t.Fatal(err)
	}
	repo := newWorktreeTestRepo(t)
	if err := cfg.WriteProject("repo", config.Project{Title: "Repo", Cwd: repo, AddDirs: []string{}}); err != nil {
		t.Fatal(err)
	}
	store, err := state.Open(cfg.Home())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	gate := newLifecycleGate()
	return &workspaceOperations{
		configStore: cfg, stateStore: store, log: slog.Default(),
		holdStartCheckout: gate.holdStartCheckout, beginCheckoutRemoval: gate.beginCheckoutRemoval,
		checkCheckoutUsers: func(path, id string) *runtime.APIError {
			return gate.checkCheckoutUsers(store, path, id)
		},
		publishWorkspace: func(state.PipelineWorkspace) {},
		worktreeLocks:    map[string]*worktreeLock{},
	}, &gate
}

func prepareEndedWorkspace(t *testing.T, ops *workspaceOperations, id string) state.PipelineWorkspace {
	t.Helper()
	ws, err := ops.planWorkspace(t.Context(), id, "repo", pipeline.WorkspaceSelection{
		Mode: state.PipelineWorkspaceModeNewWorktree, Branch: id,
	})
	if err != nil {
		t.Fatal(err)
	}
	ws.WorkspaceID = id
	if _, _, err := ops.stateStore.CreatePipelineRun(state.CreatePipelineRunParams{
		Run:       state.PipelineRunRecord{RunID: id, DisplayName: id, Project: "repo", State: "stopped"},
		RequestID: id, RequestHash: id, Workspace: &ws,
	}); err != nil {
		t.Fatal(err)
	}
	ws, _, _, ae := ops.ensureRunWorkspace(t.Context(), id)
	if ae != nil {
		t.Fatal(ae)
	}
	return ws
}

func TestRunCheckoutRemovalRefusesDuringAliasedReadiness(t *testing.T) {
	ops, gate := workspaceOperationsFixture(t)
	ws := prepareEndedWorkspace(t, ops, "readiness")
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(ws.CheckoutPath, alias); err != nil {
		t.Fatal(err)
	}
	if !gate.claimLifecycle("starter") {
		t.Fatal("claim start")
	}
	defer gate.releaseLifecycle("starter")
	if ae := gate.holdStartCheckout("starter", alias); ae != nil {
		t.Fatal(ae)
	}
	_, release, err := ops.claimWorktreeRecreate(t.Context(), runWorkspaceClaimKey(ws.WorkspaceID))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	// The original order waits for readiness and times out instead of refusing.
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, ae := ops.removeRunWorkspace(ctx, ws.WorkspaceID, removeWorkspaceRequest{Revision: ws.Revision, DirtyKnown: true})
	if ae == nil || ae.Code != runtime.CodeConflict || ctx.Err() != nil {
		t.Fatalf("aliased readiness removal = %v, context = %v", ae, ctx.Err())
	}
}

func TestWorkspaceRemovalAfterRestartRequiresProcessProofAndFreshConsent(t *testing.T) {
	ops, _ := workspaceOperationsFixture(t)
	present := prepareEndedWorkspace(t, ops, "present")
	absent := prepareEndedWorkspace(t, ops, "absent")
	markRemoving := func(ws state.PipelineWorkspace) state.PipelineWorkspace {
		t.Helper()
		row, err := ops.stateStore.UpdatePipelineWorkspace(ws.WorkspaceID, state.PipelineWorkspaceUpdate{
			State: state.PipelineWorkspaceRemoving,
		}, state.PipelineWorkspaceReady)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	present, absent = markRemoving(present), markRemoving(absent)
	if err := ops.worktreeGit().RemoveWorktree(t.Context(), absent.RepoPath, absent.CheckoutPath); err != nil {
		t.Fatal(err)
	}
	if err := ops.stateStore.WriteAgent(state.Agent{AgentID: "legacy", Project: "other", Interface: "chat"}); err != nil {
		t.Fatal(err)
	}
	// A legacy running record may have no session or birth proof. Point at
	// this test process, so neither absence nor a reused PID can explain it.
	if err := ops.stateStore.WriteRunning(state.RunningEntry{
		AgentID: "legacy", PID: os.Getpid(), Interface: "chat", StartedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	if err := ops.stateStore.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := state.Open(ops.configStore.Home())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	ops.stateStore = reopened
	freshGate := newLifecycleGate()
	ops.beginCheckoutRemoval = freshGate.beginCheckoutRemoval
	ops.checkCheckoutUsers = func(path, id string) *runtime.APIError {
		return freshGate.checkCheckoutUsers(reopened, path, id)
	}
	ops.reconcileRemovingWorkspaces()
	removed, err := reopened.ReadPipelineWorkspace(absent.WorkspaceID)
	if err != nil || removed.State != state.PipelineWorkspaceRemoved {
		t.Fatalf("absent checkout after restart = %+v, %v", removed, err)
	}
	ready, err := reopened.ReadPipelineWorkspace(present.WorkspaceID)
	if err != nil || ready.State != state.PipelineWorkspaceReady || ready.Revision <= present.Revision {
		t.Fatalf("present checkout after restart = %+v, %v", ready, err)
	}
	consent := removeWorkspaceRequest{Revision: present.Revision, DirtyKnown: true}
	if _, ae := ops.removeRunWorkspace(t.Context(), ready.WorkspaceID, consent); ae == nil ||
		ae.Code != runtime.CodeConflict || !strings.Contains(ae.Message, "since it was reviewed") {
		t.Fatalf("stale consent after restart = %v", ae)
	}
	consent.Revision = ready.Revision
	if _, ae := ops.removeRunWorkspace(t.Context(), ready.WorkspaceID, consent); ae == nil ||
		ae.Code != runtime.CodeConflict || !strings.Contains(ae.Message, "checkout could not be verified") {
		t.Fatalf("removal with uncertain process = %v", ae)
	}
	if data, err := os.ReadFile(filepath.Join(ready.CheckoutPath, "README.md")); err != nil || string(data) != "hello\n" {
		t.Fatalf("retained checkout content = %q, %v", data, err)
	}
	blocked, err := reopened.ReadPipelineWorkspace(ready.WorkspaceID)
	if err != nil || blocked.Revision != ready.Revision || blocked.State != state.PipelineWorkspaceReady {
		t.Fatalf("refusal mutated the record: %+v, %v", blocked, err)
	}

	// Check an unpublished terminal view separately. It still belongs to
	// lifecycle recovery even when it never committed a running row.
	if err := reopened.DeleteRunning("legacy"); err != nil {
		t.Fatal(err)
	}
	if err := reopened.ReserveTerminalStart("terminal", "gen", "tmux", "view", true, nil); err != nil {
		t.Fatal(err)
	}
	if _, ae := ops.removeRunWorkspace(t.Context(), ready.WorkspaceID, consent); ae == nil ||
		ae.Code != runtime.CodeConflict || !strings.Contains(ae.Message, "checkout could not be verified") {
		t.Fatalf("removal with unresolved terminal start = %v", ae)
	}
	if err := reopened.DeleteTerminalStart("terminal", "gen"); err != nil {
		t.Fatal(err)
	}
	// The failed attempts must have released the lifecycle reservation.
	if removed, ae := ops.removeRunWorkspace(t.Context(), ready.WorkspaceID, consent); ae != nil ||
		removed.State != state.PipelineWorkspaceRemoved {
		t.Fatalf("freshly consented removal = %+v, %v", removed, ae)
	}
	if head := gitOutput(t, ready.RepoPath, "rev-parse", "--verify", ready.Branch); head != ready.BaseCommit {
		t.Fatalf("kept branch points to %q, want %q", head, ready.BaseCommit)
	}
	if run, err := reopened.ReadPipelineRun(ready.RunID); err != nil || run.State != "stopped" {
		t.Fatalf("retained run = %+v, %v", run, err)
	}
}

func TestWorkspaceRemovalRecoveryDoesNotFollowSymlinkedParent(t *testing.T) {
	ops, _ := workspaceOperationsFixture(t)
	ws := prepareEndedWorkspace(t, ops, "changed")
	if _, err := ops.stateStore.UpdatePipelineWorkspace(ws.WorkspaceID, state.PipelineWorkspaceUpdate{
		State: state.PipelineWorkspaceRemoving,
	}, state.PipelineWorkspaceReady); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Dir(ws.CheckoutPath)
	saved := parent + "-saved"
	if err := os.Rename(parent, saved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), parent); err != nil {
		t.Fatal(err)
	}
	ops.reconcileRemovingWorkspaces()
	ready, err := ops.stateStore.ReadPipelineWorkspace(ws.WorkspaceID)
	if err != nil || ready.State != state.PipelineWorkspaceReady {
		t.Fatalf("altered checkout namespace was taken as proof of removal: %+v, %v", ready, err)
	}
	if _, ae := ops.removeRunWorkspace(t.Context(), ready.WorkspaceID, removeWorkspaceRequest{
		Revision: ready.Revision, DirtyKnown: true,
	}); ae == nil || !strings.Contains(ae.Message, "symlink") {
		t.Fatalf("unsafe checkout namespace accepted: %v", ae)
	}
	if _, err := os.Stat(filepath.Join(saved, filepath.Base(ws.CheckoutPath), "README.md")); err != nil {
		t.Fatalf("original checkout lost: %v", err)
	}
}
