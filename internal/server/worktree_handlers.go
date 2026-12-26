package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// forkResult reports what the fork created.
type forkResult struct {
	Project projectResponse `json:"project"`
	Branch  string          `json:"branch"`
	Base    string          `json:"base"`
	Warning string          `json:"warning,omitempty"`
}

// enrichProjectResponse adds the read-only worktree fields to a project
// payload. Ownership comes from the database and repo-backedness from the
// memoized probe, so enriching a whole list spawns no subprocess per project
// (TS-12.R6). Ownership rows are read once by the list caller and passed in;
// a nil map makes this a single-project lookup.
func (s *Server) enrichProjectResponse(ctx context.Context, resp projectResponse, owned map[string]state.ProjectWorktree) projectResponse {
	cwd, err := config.ExpandTilde(resp.Cwd)
	if err == nil {
		resp.RepoBacked = s.workspace.repoBacked(ctx, cwd)
	}
	if owned == nil {
		if row, ok := s.workspace.ownedWorktree(resp.ProjectID); ok {
			resp.Worktree = &worktreeSummary{Owned: true, Branch: row.Branch}
		}
		return resp
	}
	if row, ok := owned[resp.ProjectID]; ok {
		resp.Worktree = &worktreeSummary{Owned: true, Branch: row.Branch}
	}
	return resp
}

// invalidateProjectRepoBacked drops the memoized answer for a project's stored
// cwd, expanding it first because the cache is keyed by the expanded path.
func (s *Server) invalidateProjectRepoBacked(cwd string) {
	if expanded, err := config.ExpandTilde(cwd); err == nil {
		s.workspace.invalidateRepoBacked(expanded)
	}
}

// The worktree-project HTTP surface (TS-03.R33, TS-12 §3). Both routes inherit
// the whole-mux localOnly guard like every other API route (INV §14).

// handleWorktreeFork implements POST /api/projects/{project}/worktree-fork.
// Success is 201 with the created project; Git and validation failures are 422
// with the specific reason, and an archived source is rejected.
func (s *Server) handleWorktreeFork(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("project")
	if !config.ValidSlug(id) {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid project"))
		return
	}
	var body forkRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	result, ae := s.workspace.worktreeFork(r.Context(), id, body)
	if ae != nil {
		writeAPIError(w, ae)
		return
	}
	project := s.toProjectResponse(result.projectID, result.project, nil)
	writeJSON(w, http.StatusCreated, forkResult{
		Project: s.enrichProjectResponse(r.Context(), project, nil),
		Branch:  result.branch,
		Base:    result.base,
		Warning: result.warning,
	})
}

// handleWorktreeStatus implements GET /api/projects/{project}/worktree. It is
// the on-demand endpoint that feeds the fork form and the archive dialog, and
// the only place the expensive checks (dirty state, base detection) run.
func (s *Server) handleWorktreeStatus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("project")
	if !config.ValidSlug(id) {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid project"))
		return
	}
	project, err := s.configStore.ReadProject(id)
	if err != nil {
		if errors.Is(err, config.ErrNotFound) {
			writeAPIError(w, apiError(runtime.CodeNotFound, "no such project: "+id))
			return
		}
		writeAPIError(w, apiError(runtime.CodeInternal, err.Error()))
		return
	}
	status, err := s.workspace.worktreeStatus(r.Context(), id, project)
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, "read worktree status: "+err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, status)
}
