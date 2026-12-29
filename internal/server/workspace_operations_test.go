package server

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/agentlife"
	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/pipeline"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// These tests use the workspace owner with SQLite, real Git, and the production
// lifecycle gate. They require neither a Server nor a provider.
func workspaceOperationsFixture(t *testing.T) (*workspaceOperations, *agentlife.Owner) {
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
	gate := agentlife.New(agentlife.Dependencies{})
	return &workspaceOperations{
		configStore: cfg, stateStore: store, log: slog.Default(),
		holdStartCheckout: gate.HoldStartCheckout, beginCheckoutRemoval: gate.BeginCheckoutRemoval,
		readyStartCheckout: gate.ReadyStartCheckout,
		checkCheckoutUsers: func(path, id string) *runtime.APIError {
			return gate.CheckCheckoutUsers(store, path, id)
		},
		publishWorkspace: func(state.PipelineWorkspace) {},
		worktreeLocks:    map[string]*worktreeLock{},
	}, gate
}

func prepareEndedWorkspace(t *testing.T, ops *workspaceOperations, id string) state.PipelineWorkspace {
	t.Helper()
	ws := reserveEndedWorkspace(t, ops, id)
	ws, _, _, ae := ops.ensureRunWorkspace(t.Context(), ws.WorkspaceID)
	if ae != nil {
		t.Fatal(ae)
	}
	return ws
}

func reserveEndedWorkspace(t *testing.T, ops *workspaceOperations, id string) state.PipelineWorkspace {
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
	return ws
}

func TestRunWorkspaceRollbackPreservesUnprovedArtifacts(t *testing.T) {
	tests := []struct {
		name            string
		hook            string
		failPublication bool
		ignoreLocal     bool
		keepLocal       bool
		keepRef         bool
		wantCommit      string
	}{
		{name: "failed add", hook: "echo draft >local.txt\nexit 1\n", keepLocal: true, keepRef: true},
		{name: "ignored output", hook: "echo draft >local.txt\n", failPublication: true, ignoreLocal: true, keepLocal: true, keepRef: true},
		{name: "changed branch", hook: "git -c user.name=Fixture -c user.email=fixture@example.test commit --allow-empty -qm changed\n", failPublication: true, keepRef: true, wantCommit: "changed"},
		{name: "clean checkout", failPublication: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ops, _ := workspaceOperationsFixture(t)
			ws := reserveEndedWorkspace(t, ops, "rollback")
			if tc.ignoreLocal {
				if err := os.WriteFile(filepath.Join(ws.RepoPath, "info", "exclude"), []byte("local.txt\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.hook != "" {
				hooks := t.TempDir()
				gitOutput(t, ws.RepoPath, "config", "core.hooksPath", hooks)
				if err := os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte("#!/bin/sh\n"+tc.hook), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.failPublication {
				if _, err := ops.stateStore.DB().Exec(`CREATE TRIGGER refuse_workspace_ownership BEFORE UPDATE ON pipeline_workspaces
WHEN NEW.owned = 1 BEGIN SELECT RAISE(ABORT, 'injected ownership publication failure'); END`); err != nil {
					t.Fatal(err)
				}
			}
			got, _, _, ae := ops.ensureRunWorkspace(t.Context(), ws.WorkspaceID)
			if ae == nil || got.State != state.PipelineWorkspaceError || got.Owned {
				t.Fatalf("preparation = %+v, %v", got, ae)
			}
			refs := gitOutput(t, ws.RepoPath, "branch", "--list", ws.Branch)
			if tc.keepRef {
				if refs == "" || !strings.Contains(ae.Message, "preserve any changes") {
					t.Errorf("rollback lost branch or recovery guidance: %q, %v", refs, ae)
				}
				if _, err := os.Stat(ws.CheckoutPath); err != nil {
					t.Fatal(err)
				}
			} else if _, err := os.Lstat(ws.CheckoutPath); !os.IsNotExist(err) || refs != "" {
				t.Errorf("clean rollback left checkout or branch: %v, %q", err, refs)
			}
			if tc.keepLocal {
				if data, err := os.ReadFile(filepath.Join(ws.CheckoutPath, "local.txt")); err != nil || string(data) != "draft\n" {
					t.Errorf("rollback lost local file: %q, %v", data, err)
				}
			}
			if tc.wantCommit != "" && gitOutput(t, ws.RepoPath, "log", "-1", "--format=%s", ws.Branch) != tc.wantCommit {
				t.Fatal("rollback lost the hook's commit")
			}
		})
	}
}

func TestRunCheckoutRemovalRefusesDuringAliasedReadiness(t *testing.T) {
	ops, gate := workspaceOperationsFixture(t)
	ws := prepareEndedWorkspace(t, ops, "readiness")
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(ws.CheckoutPath, alias); err != nil {
		t.Fatal(err)
	}
	if !gate.ClaimLifecycle("starter") {
		t.Fatal("claim start")
	}
	defer gate.ReleaseLifecycle("starter")
	if ae := gate.HoldStartCheckout("starter", alias); ae != nil {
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
	// A legacy row can have a cwd without checkout identity or birth proof.
	// Point at the live test process and unlink its recorded alias before reopen.
	if err := ops.stateStore.WriteRunning(state.RunningEntry{
		AgentID: "legacy", PID: os.Getpid(), Interface: "chat", StartedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "legacy-cwd")
	if err := os.Symlink(present.CheckoutPath, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := ops.stateStore.DB().Exec(`INSERT INTO sessions(agent_id, name, role, project, backend, model, interface, cwd, system_prompt, created_at, updated_at)
VALUES ('legacy', '', 'impl', 'other', 'claude', 'sonnet', 'chat', ?, '', '2026-10-29T00:00:00Z', '2026-10-29T00:00:00Z')`, alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(alias); err != nil {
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
	freshGate := agentlife.New(agentlife.Dependencies{})
	ops.beginCheckoutRemoval = freshGate.BeginCheckoutRemoval
	ops.checkCheckoutUsers = func(path, id string) *runtime.APIError {
		return freshGate.CheckCheckoutUsers(reopened, path, id)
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
