package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/pipeline"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// Pipeline run workspaces (FS-14.R91–R96, TS-09.R61–R63, TS-12.R12–R15). Git
// work stays here, above internal/worktree; the pipeline controller only stores
// the plan this file returns.

// PlanWorkspace resolves a run's selection without creating anything. Project
// mode freezes the project's current checkout; new-worktree mode resolves the
// repository, base commit and branch the later preparation will use.
// PlanWorkspace connects the pipeline manager to the workspace owner.
func (s *Server) PlanWorkspace(ctx context.Context, workspaceID, projectID string, selection pipeline.WorkspaceSelection) (state.PipelineWorkspace, error) {
	return s.workspace.planWorkspace(ctx, workspaceID, projectID, selection)
}

func (s *workspaceOperations) planWorkspace(ctx context.Context, workspaceID, projectID string, selection pipeline.WorkspaceSelection) (state.PipelineWorkspace, error) {
	project, err := s.configStore.ReadProject(projectID)
	if err != nil {
		return state.PipelineWorkspace{}, errors.New("this project is no longer configured")
	}
	cwd, err := config.ExpandTilde(project.Cwd)
	if err != nil {
		return state.PipelineWorkspace{}, fmt.Errorf("bad project cwd: %v", err)
	}
	plan := state.PipelineWorkspace{Project: projectID, ProjectName: project.Title, Mode: selection.Mode}
	if selection.Mode != state.PipelineWorkspaceModeNewWorktree {
		plan.CheckoutPath, plan.State = cwd, state.PipelineWorkspaceReady
		row, owned, err := s.readOwnedWorktree(projectID)
		if err != nil {
			return state.PipelineWorkspace{}, fmt.Errorf("cannot read project checkout ownership: %w", err)
		}
		if owned && sameCheckoutPath(row.CheckoutPath, cwd) {
			plan.Branch = row.Branch
		}
		return plan, nil
	}

	branch := strings.TrimSpace(selection.Branch)
	if ae := validateBranchName(branch); ae != nil {
		return state.PipelineWorkspace{}, errors.New(ae.Message)
	}
	git := s.worktreeGit()
	inside, err := git.IsInsideWorkTree(ctx, cwd)
	if err != nil {
		return state.PipelineWorkspace{}, errors.New(gitUnavailableMessage(err))
	}
	if !inside {
		return state.PipelineWorkspace{}, errors.New(notGitWorkTreeMessage(project) + "; use the project checkout")
	}
	repo, err := git.CommonDir(ctx, cwd)
	if err != nil {
		return state.PipelineWorkspace{}, fmt.Errorf("cannot read the repository anchor: %v", err)
	}
	base := strings.TrimSpace(selection.Base)
	if base == "" {
		resolved, ae := s.effectiveBase(ctx, project, cwd)
		if ae != nil {
			return state.PipelineWorkspace{}, errors.New(ae.Message)
		}
		base = resolved
	}
	commit, err := git.ResolveCommit(ctx, repo, base)
	if err != nil {
		return state.PipelineWorkspace{}, fmt.Errorf("base %q does not resolve to a commit in %s", base, repo)
	}
	if exists, err := git.BranchExists(ctx, repo, branch); err != nil {
		return state.PipelineWorkspace{}, fmt.Errorf("cannot check branch: %v", err)
	} else if exists {
		return state.PipelineWorkspace{}, fmt.Errorf("branch %q already exists; choose a new branch name", branch)
	}
	plan.RepoPath, plan.Base, plan.BaseCommit, plan.Branch = repo, base, commit, branch
	plan.SetupCommand, plan.State = project.SetupCommand, state.PipelineWorkspacePreparing
	if workspaceID != "" {
		if plan.CheckoutPath, err = s.configStore.PipelineWorktreePath(workspaceID); err != nil {
			return state.PipelineWorkspace{}, err
		}
	}
	return plan, nil
}

// targetWorkspaceMismatch is the bounded refusal for run work aimed at an agent
// in another checkout, with both recoveries (FS-14.R95, TS-09.R63).
const targetWorkspaceMismatch = "that agent works in a different checkout than this pipeline run; launch a new agent for this run by naming a role, or choose an agent in the run's checkout"

// runWorkspaceClaimKey shares the per-checkout recreation claim with project
// worktrees. Project ids are slugs, so the prefix cannot collide with one.
func runWorkspaceClaimKey(workspaceID string) string { return "pipeline-workspace:" + workspaceID }

// ensureRunWorkspace is the one readiness step for a run workspace (TS-12.R13/
// R14). Under the workspace claim it prepares a new checkout, resumes an
// interrupted preparation, verifies an existing one or recreates an owned
// checkout lost out of band. A removed workspace is never recreated.
func (s *workspaceOperations) ensureRunWorkspace(ctx context.Context, workspaceID string) (w state.PipelineWorkspace, recreated bool, warning string, ae *runtime.APIError) {
	_, release, err := s.claimWorktreeRecreate(ctx, runWorkspaceClaimKey(workspaceID))
	if err != nil {
		return w, false, "", apiError(runtime.CodeInternal, "wait for pipeline workspace: "+err.Error())
	}
	defer release()
	// Fail closed: a known binding whose record cannot be read never falls
	// back to the project checkout (TS-09.R62).
	w, err = s.stateStore.ReadPipelineWorkspace(workspaceID)
	if err != nil {
		return w, false, "", apiError(runtime.CodeInternal, fmt.Sprintf("read pipeline workspace %s: %v", workspaceID, err))
	}
	switch w.State {
	case state.PipelineWorkspaceRemoving, state.PipelineWorkspaceRemoved:
		return w, false, "", apiError(runtime.CodeValidation, fmt.Sprintf(
			"the checkout for pipeline run %q was removed; Chuck will not recreate it. Branch %q and its commits remain in %s — check it out yourself, or start a new run",
			w.RunName, w.Branch, w.RepoPath))
	}
	if w.Mode != state.PipelineWorkspaceModeNewWorktree {
		recreated, warning, ae = s.ensureWorktreeCheckout(ctx, w.Project, w.CheckoutPath)
		return w, recreated, warning, ae
	}
	if !w.Owned {
		return s.prepareRunWorkspace(ctx, w)
	}
	if isExistingDir(w.CheckoutPath) {
		if ae := s.verifyRunCheckout(ctx, w); ae != nil {
			return w, false, "", ae
		}
	} else {
		if ae := s.recreateRunCheckout(ctx, w); ae != nil {
			return w, false, "", ae
		}
		if ae := s.verifyRunCheckout(ctx, w); ae != nil {
			return w, false, "", ae
		}
		recreated = true
	}
	// An owned checkout still `preparing` was interrupted between ownership and
	// setup; finish setup under this claim before anything starts in it.
	if recreated || w.State != state.PipelineWorkspaceReady {
		warning = s.runWorkspaceSetup(ctx, w)
		if w, err = s.stateStore.UpdatePipelineWorkspace(w.WorkspaceID, state.PipelineWorkspaceUpdate{State: state.PipelineWorkspaceReady}, state.PipelineWorkspacePreparing, state.PipelineWorkspaceReady, state.PipelineWorkspaceError); err != nil {
			return w, recreated, warning, apiError(runtime.CodeInternal, "record pipeline workspace ready: "+err.Error())
		}
	}
	return w, recreated, warning, nil
}

// prepareRunWorkspace creates the run's branch and checkout. Ownership commits
// only after Git created and verified both; any earlier failure removes only
// what this attempt created and records an actionable error (TS-12.R13).
func (s *workspaceOperations) prepareRunWorkspace(ctx context.Context, w state.PipelineWorkspace) (state.PipelineWorkspace, bool, string, *runtime.APIError) {
	fail := func(message string) (state.PipelineWorkspace, bool, string, *runtime.APIError) {
		if updated, err := s.stateStore.UpdatePipelineWorkspace(w.WorkspaceID, state.PipelineWorkspaceUpdate{State: state.PipelineWorkspaceError, Error: message}, state.PipelineWorkspacePreparing, state.PipelineWorkspaceError); err == nil {
			w = updated
			s.publishWorkspace(w)
		} else {
			s.log.Error("pipeline workspace: record preparation error", "workspace", w.WorkspaceID, "err", err)
		}
		return w, false, "", apiError(runtime.CodeValidation, message)
	}
	path, err := s.configStore.EnsurePipelineWorktreeRoot(w.WorkspaceID)
	if err != nil {
		return fail("cannot prepare the worktree directory: " + err.Error())
	}
	if !sameCheckoutPath(path, w.CheckoutPath) {
		return fail(fmt.Sprintf("recorded checkout %q is not the owned location %q", w.CheckoutPath, path))
	}
	// Anything already at the path or branch was not recorded as created by
	// Chuck; recovery never guesses ownership or adopts it.
	if _, err := os.Lstat(path); err == nil {
		return fail(fmt.Sprintf("%s already exists but Chuck did not record creating it; move it aside, then retry the stage", path))
	} else if !os.IsNotExist(err) {
		return fail("cannot check the worktree destination: " + err.Error())
	}
	git := s.worktreeGit()
	if exists, err := git.BranchExists(ctx, w.RepoPath, w.Branch); err != nil {
		return fail("cannot check branch: " + err.Error())
	} else if exists {
		return fail(fmt.Sprintf("branch %q already exists in %s; start a new run with another branch name", w.Branch, w.RepoPath))
	}
	if err := git.CreateBranch(ctx, w.RepoPath, w.Branch, w.BaseCommit); err != nil {
		return fail("cannot create branch: " + err.Error())
	}
	if err := git.AddWorktreeExisting(ctx, w.RepoPath, path, w.Branch); err != nil {
		return fail(s.rollbackRunWorkspace(w, nil, "cannot create the worktree: "+err.Error()))
	}
	created, err := os.Lstat(path)
	if err != nil || !created.IsDir() {
		return fail(s.rollbackRunWorkspace(w, nil, "cannot identify the new worktree directory"))
	}
	if ae := s.verifyRunCheckout(ctx, w); ae != nil {
		return fail(s.rollbackRunWorkspace(w, nil, ae.Message))
	}
	owned, err := s.stateStore.UpdatePipelineWorkspace(w.WorkspaceID, state.PipelineWorkspaceUpdate{State: state.PipelineWorkspacePreparing, Owned: true}, state.PipelineWorkspacePreparing, state.PipelineWorkspaceError)
	if err != nil {
		message := "record pipeline workspace ownership: " + err.Error()
		// The update can commit before its result read fails. Only a confirmed
		// unowned row permits pre-ownership cleanup.
		current, readErr := s.stateStore.ReadPipelineWorkspace(w.WorkspaceID)
		if readErr != nil || current.Owned {
			return fail(retainedRunWorkspace(w, message, "could not confirm that ownership was unpublished"))
		}
		return fail(s.rollbackRunWorkspace(w, created, message))
	}
	warning := s.runWorkspaceSetup(ctx, owned)
	ready, err := s.stateStore.UpdatePipelineWorkspace(w.WorkspaceID, state.PipelineWorkspaceUpdate{State: state.PipelineWorkspaceReady}, state.PipelineWorkspacePreparing)
	if err != nil {
		return owned, false, warning, apiError(runtime.CodeInternal, "record pipeline workspace ready: "+err.Error())
	}
	s.publishWorkspace(ready)
	return ready, false, warning, nil
}

// rollbackRunWorkspace undoes this attempt's checkout and still-unchanged
// branch, returning the message to record. A branch that moved is kept.
func (s *workspaceOperations) rollbackRunWorkspace(w state.PipelineWorkspace, created os.FileInfo, message string) string {
	ctx, cancel := context.WithTimeout(context.Background(), mutateCleanupTimeout)
	defer cancel()
	git := s.worktreeGit()
	if current, err := os.Lstat(w.CheckoutPath); err == nil {
		if created == nil || !os.SameFile(created, current) || s.verifyRunCheckout(ctx, w) != nil {
			return retainedRunWorkspace(w, message, "could not verify the checkout came from this attempt")
		}
		head, err := git.ResolveCommit(ctx, w.CheckoutPath, "HEAD")
		if err != nil || head != w.BaseCommit {
			return retainedRunWorkspace(w, message, "could not verify the checkout is still at the base commit")
		}
		if err := git.RemoveUnchangedWorktree(ctx, w.RepoPath, w.CheckoutPath); err != nil {
			return retainedRunWorkspace(w, message, err.Error())
		}
	} else if !os.IsNotExist(err) {
		return retainedRunWorkspace(w, message, err.Error())
	}
	entries, err := git.ListWorktrees(ctx, w.RepoPath)
	if err != nil {
		return retainedRunWorkspace(w, message, err.Error())
	}
	for _, entry := range entries {
		if entry.Branch == w.Branch || sameCheckoutPath(entry.Path, w.CheckoutPath) {
			return retainedRunWorkspace(w, message, "a worktree registration remains")
		}
	}
	if err := git.DeleteBranchAtCommit(ctx, w.RepoPath, w.Branch, w.BaseCommit); err != nil {
		return retainedRunWorkspace(w, message, "could not remove the unchanged branch: "+err.Error())
	}
	return message
}

func retainedRunWorkspace(w state.PipelineWorkspace, message, reason string) string {
	return fmt.Sprintf("%s; cleanup stopped (%s). Inspect %s and branch %q in %s, preserve any changes, then start a new run with a different branch name",
		message, reason, w.CheckoutPath, w.Branch, w.RepoPath)
}

// verifyRunCheckout requires the recorded path, repository, branch and Git's
// own worktree registration to agree before ownership, launch, setup or
// removal (TS-12.R14/R15). Mismatched contents are never repaired or removed.
func (s *workspaceOperations) verifyRunCheckout(ctx context.Context, w state.PipelineWorkspace) *runtime.APIError {
	mismatch := func(detail string) *runtime.APIError {
		return apiError(runtime.CodeValidation, fmt.Sprintf(
			"the checkout for pipeline run %q at %s is not branch %q of %s (%s) — move that directory aside so Chuck can recreate it",
			w.RunName, w.CheckoutPath, w.Branch, w.RepoPath, detail))
	}
	if err := s.configStore.ValidatePipelineWorktreePath(w.WorkspaceID, w.CheckoutPath); err != nil {
		return mismatch(err.Error())
	}
	git := s.worktreeGit()
	repo, err := git.CommonDir(ctx, w.CheckoutPath)
	if err != nil || !sameCheckoutPath(repo, w.RepoPath) {
		return mismatch("different repository")
	}
	if branch, err := git.CurrentBranch(ctx, w.CheckoutPath); err != nil || branch != w.Branch {
		return mismatch("different branch")
	}
	// A checkout whose registration names another path can be pruned by Git
	// and its metadata invalidated while work runs in it.
	entries, err := git.ListWorktrees(ctx, w.RepoPath)
	if err != nil {
		return mismatch("worktree registrations unreadable: " + err.Error())
	}
	for _, entry := range entries {
		if sameCheckoutPath(entry.Path, w.CheckoutPath) && entry.Branch == w.Branch {
			return nil
		}
	}
	return mismatch("Git registers this worktree at another path")
}

// recreateRunCheckout restores an owned checkout lost out of band from its
// recorded branch; a missing branch fails without substituting another.
func (s *workspaceOperations) recreateRunCheckout(ctx context.Context, w state.PipelineWorkspace) *runtime.APIError {
	if _, err := os.Lstat(w.CheckoutPath); err == nil {
		return apiError(runtime.CodeValidation, fmt.Sprintf(
			"%s is not the checkout for pipeline run %q — move it aside so Chuck can recreate branch %q", w.CheckoutPath, w.RunName, w.Branch))
	}
	git := s.worktreeGit()
	exists, err := git.BranchExists(ctx, w.RepoPath, w.Branch)
	if err != nil {
		return apiError(runtime.CodeValidation, fmt.Sprintf("cannot read repository %q: %v", w.RepoPath, err))
	}
	if !exists {
		return apiError(runtime.CodeValidation, fmt.Sprintf(
			"the checkout for pipeline run %q is missing and its branch %q no longer exists in %s — recreate the branch to continue",
			w.RunName, w.Branch, w.RepoPath))
	}
	if _, err := s.configStore.EnsurePipelineWorktreeRoot(w.WorkspaceID); err != nil {
		return apiError(runtime.CodeValidation, "cannot prepare the worktree directory: "+err.Error())
	}
	if err := git.PruneWorktrees(ctx, w.RepoPath); err != nil {
		s.log.Warn("pipeline workspace: prune before recreate", "workspace", w.WorkspaceID, "err", err)
	}
	if err := git.AddWorktreeExisting(ctx, w.RepoPath, w.CheckoutPath, w.Branch); err != nil {
		return apiError(runtime.CodeValidation, fmt.Sprintf("cannot recreate the checkout on branch %q: %v", w.Branch, err))
	}
	return nil
}

// runWorkspaceSetup runs the setup command frozen at Start, recording its
// bounded outcome on the workspace (TS-12.R5/R12).
func (s *workspaceOperations) runWorkspaceSetup(ctx context.Context, w state.PipelineWorkspace) string {
	return s.runSetupCommand(ctx, w.SetupCommand, w.CheckoutPath, func(ok bool, output string) error {
		return s.stateStore.RecordPipelineWorkspaceSetup(w.WorkspaceID, ok, output)
	})
}

// startCheckout is what the shared readiness seam resolved for one start.
type startCheckout struct {
	Location  checkoutLocation
	Cwd       string
	Recreated bool
	Branch    string
	Warning   string
}

// resolveStartCheckout is the one readiness seam launch, resume and switch
// share (TS-12.R14, INV §2). A run workspace goes through ensureRunWorkspace;
// a fresh launch passes an empty cwd and receives the workspace's, while
// resume/switch pass their frozen cwd, which must still match. Everything else
// keeps the project-keyed resolver.
//
// Before readiness, the claimed start records the checkout it enters, whatever
// its binding, so a removal either sees this start or this start sees the
// removal (TS-12.R15). The record lasts until agentID's lifecycle claim ends.
func (s *workspaceOperations) resolveStartCheckout(ctx context.Context, agentID, projectID, workspaceID, cwd string) (startCheckout, *runtime.APIError) {
	holdPath := cwd
	if workspaceID != "" {
		w, err := s.stateStore.ReadPipelineWorkspace(workspaceID)
		if err != nil {
			return startCheckout{}, apiError(runtime.CodeInternal, fmt.Sprintf("read pipeline workspace %s: %v", workspaceID, err))
		}
		holdPath = w.CheckoutPath
	}
	if ae := s.holdStartCheckout(agentID, holdPath); ae != nil {
		return startCheckout{}, ae
	}
	if workspaceID == "" {
		recreated, warning, ae := s.ensureWorktreeCheckout(ctx, projectID, cwd)
		if ae != nil {
			return startCheckout{}, ae
		}
		out := startCheckout{Cwd: cwd, Recreated: recreated, Warning: warning}
		if recreated {
			row, _ := s.ownedWorktree(projectID)
			out.Branch = row.Branch
		}
		out.Location, ae = s.readyStartCheckout(agentID, cwd)
		return out, ae
	}
	w, recreated, warning, ae := s.ensureRunWorkspace(ctx, workspaceID)
	if ae != nil {
		return startCheckout{}, ae
	}
	if cwd == "" {
		cwd = w.CheckoutPath
	}
	if w.Project != projectID || !sameCheckoutPath(w.CheckoutPath, cwd) {
		return startCheckout{}, apiError(runtime.CodeValidation, fmt.Sprintf(
			"this agent's checkout %s does not match pipeline workspace %s", cwd, workspaceID))
	}
	location, ae := s.readyStartCheckout(agentID, cwd)
	return startCheckout{Cwd: cwd, Location: location, Recreated: recreated, Branch: w.Branch, Warning: warning}, ae
}

// pipelineWorkspaceDetail runs the on-demand observations for one workspace.
func (s *workspaceOperations) pipelineWorkspaceDetail(ctx context.Context, ws state.PipelineWorkspace) pipelineWorkspaceDetail {
	out := pipelineWorkspaceDetail{PipelineWorkspace: ws}
	if ws.SetupOK != nil && !*ws.SetupOK {
		out.SetupOutput = clipSetupOutput(ws.SetupOutput)
	}
	if ws.Mode != state.PipelineWorkspaceModeNewWorktree || ws.State == state.PipelineWorkspaceRemoved {
		out.Blocked = removalBlockedReason(ws)
		return out
	}
	if _, err := os.Lstat(ws.CheckoutPath); os.IsNotExist(err) {
		// A missing checkout holds nothing to lose.
		out.Missing, out.DirtyKnown = true, true
	} else if isExistingDir(ws.CheckoutPath) {
		if dirty, err := s.worktreeGit().IsDirty(ctx, ws.CheckoutPath); err == nil {
			out.Dirty, out.DirtyKnown = dirty, true
		}
	}
	if ae := s.workspaceRemovable(ws); ae != nil {
		out.Blocked = ae.Message
	} else {
		out.Removable = true
	}
	return out
}

func removalBlockedReason(ws state.PipelineWorkspace) string {
	if ws.State == state.PipelineWorkspaceRemoved {
		return "this checkout was already removed"
	}
	return "this run used an existing checkout; Chuck removes only checkouts it created for a run"
}

// workspaceRemovable is the removal eligibility rule: a Chuck-created checkout
// whose run has ended (or was deleted after ending), with no conversation or
// task start still using it (TS-12.R15).
func (s *workspaceOperations) workspaceRemovable(ws state.PipelineWorkspace) *runtime.APIError {
	if ws.Mode != state.PipelineWorkspaceModeNewWorktree || !ws.Owned {
		return apiError(runtime.CodeValidation, removalBlockedReason(ws))
	}
	run, err := s.stateStore.ReadPipelineRun(ws.RunID)
	switch {
	case errors.Is(err, state.ErrNotFound):
		if !ws.RemovalEligible {
			return apiError(runtime.CodeConflict, "the run's end could not be confirmed")
		}
	case err != nil:
		return apiError(runtime.CodeInternal, "read pipeline run: "+err.Error())
	case run.State != "completed" && run.State != "stopped":
		return apiError(runtime.CodeConflict, "the run has not ended; stop or finish it before removing its checkout")
	default:
		starting, err := s.stateStore.PipelineRunHasStartingTasks(ws.RunID)
		if err != nil {
			return apiError(runtime.CodeInternal, err.Error())
		}
		if starting {
			return apiError(runtime.CodeConflict, "a run task is still starting in this checkout")
		}
	}
	return s.checkCheckoutUsers(ws.CheckoutPath, ws.WorkspaceID)
}

// removeRunWorkspace is the explicit, consented removal (TS-12.R15). Under the
// workspace claim it re-checks eligibility, the disclosed dirty state and the
// checkout's identity, persists `removing` before the Git removal, and commits
// the `removed` tombstone after it. The branch and its commits are kept.
func (s *workspaceOperations) removeRunWorkspace(ctx context.Context, workspaceID string, consent removeWorkspaceRequest) (state.PipelineWorkspace, *runtime.APIError) {
	ws, err := s.stateStore.ReadPipelineWorkspace(workspaceID)
	if err != nil {
		return ws, apiError(runtime.CodeInternal, "read pipeline workspace: "+err.Error())
	}
	if ws.State == state.PipelineWorkspaceRemoved {
		return ws, nil
	}
	if consent.Revision != ws.Revision {
		return ws, apiError(runtime.CodeConflict, "the checkout changed since it was reviewed; review it again")
	}
	// Reserve before waiting for the workspace claim. A start may hold that
	// claim during readiness and must cause an immediate removal refusal.
	done, ae := s.beginCheckoutRemoval(ws.CheckoutPath)
	if ae != nil {
		return ws, ae
	}
	defer done()
	_, release, err := s.claimWorktreeRecreate(ctx, runWorkspaceClaimKey(workspaceID))
	if err != nil {
		return ws, apiError(runtime.CodeInternal, "wait for pipeline workspace: "+err.Error())
	}
	defer release()
	ws, err = s.stateStore.ReadPipelineWorkspace(workspaceID)
	if err != nil {
		return ws, apiError(runtime.CodeInternal, "read pipeline workspace: "+err.Error())
	}
	if ws.State == state.PipelineWorkspaceRemoved {
		return ws, nil
	}
	if consent.Revision != ws.Revision {
		return ws, apiError(runtime.CodeConflict, "the checkout changed since it was reviewed; review it again")
	}
	if ae := s.workspaceRemovable(ws); ae != nil {
		return ws, ae
	}
	if !consent.DirtyKnown && !consent.AcknowledgeUnknown {
		return ws, apiError(runtime.CodeValidation, "uncommitted changes could not be checked; acknowledge that unknown changes may be lost")
	}
	present := !s.runCheckoutMissing(ws)
	if present {
		if ae := s.verifyRunCheckout(ctx, ws); ae != nil {
			return ws, ae
		}
		// A checkout disclosed as clean is rechecked; one that became dirty or
		// unreadable needs fresh consent (R7's clean-to-dirty rule).
		if consent.DirtyKnown && !consent.Dirty {
			dirty, err := s.worktreeGit().IsDirty(ctx, ws.CheckoutPath)
			if err != nil {
				return ws, apiError(runtime.CodeConflict, "uncommitted changes can no longer be checked; review the checkout again")
			}
			if dirty {
				return ws, apiError(runtime.CodeConflict, "the checkout gained uncommitted changes after review; review them and confirm again")
			}
		}
	}
	prior := ws.State
	ws, err = s.stateStore.UpdatePipelineWorkspace(ws.WorkspaceID, state.PipelineWorkspaceUpdate{State: state.PipelineWorkspaceRemoving}, prior)
	if err != nil {
		return ws, apiError(runtime.CodeConflict, "the checkout changed while removing; review it again")
	}
	if present {
		if err := s.worktreeGit().RemoveWorktree(ctx, ws.RepoPath, ws.CheckoutPath); err != nil {
			message := "remove checkout: " + err.Error()
			if reverted, rerr := s.stateStore.UpdatePipelineWorkspace(ws.WorkspaceID, state.PipelineWorkspaceUpdate{State: prior, Error: message}, state.PipelineWorkspaceRemoving); rerr == nil {
				ws = reverted
			}
			s.publishWorkspace(ws)
			return ws, apiError(runtime.CodeInternal, message)
		}
	}
	ws, err = s.stateStore.UpdatePipelineWorkspace(ws.WorkspaceID, state.PipelineWorkspaceUpdate{State: state.PipelineWorkspaceRemoved}, state.PipelineWorkspaceRemoving)
	if err != nil {
		return ws, apiError(runtime.CodeInternal, "record checkout removal: "+err.Error())
	}
	s.publishWorkspace(ws)
	return ws, nil
}

// reconcileRemovingWorkspaces finishes removals a restart interrupted: a
// checkout already gone becomes removed; one still present needs fresh
// validation and consent, so it returns to ready (TS-12.R15).
func (s *workspaceOperations) reconcileRemovingWorkspaces() {
	afterID := ""
	for {
		items, err := s.stateStore.ListPipelineWorkspacesInStateAfter(state.PipelineWorkspaceRemoving, afterID, pipeline.MaxListPage)
		if err != nil {
			s.log.Warn("pipeline workspace: list interrupted removals", "err", err)
			return
		}
		for _, ws := range items {
			afterID = ws.WorkspaceID
			next := state.PipelineWorkspaceUpdate{State: state.PipelineWorkspaceRemoved}
			if !s.runCheckoutMissing(ws) {
				next = state.PipelineWorkspaceUpdate{State: state.PipelineWorkspaceReady, Error: "removal was interrupted; review the checkout and remove it again"}
			}
			if _, err := s.stateStore.UpdatePipelineWorkspace(ws.WorkspaceID, next, state.PipelineWorkspaceRemoving); err != nil {
				s.log.Warn("pipeline workspace: reconcile removal", "workspace", ws.WorkspaceID, "err", err)
			}
		}
		if len(items) < pipeline.MaxListPage {
			return
		}
	}
}

// runCheckoutMissing requires absence in the recorded owned namespace.
// A symlinked parent, replacement file, or unreadable path isn't proof.
func (s *workspaceOperations) runCheckoutMissing(ws state.PipelineWorkspace) bool {
	return errors.Is(s.configStore.ValidatePipelineWorktreePath(ws.WorkspaceID, ws.CheckoutPath), os.ErrNotExist)
}
