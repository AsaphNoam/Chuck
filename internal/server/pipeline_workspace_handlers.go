package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/pipeline"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// Retained pipeline workspace management (TS-12.R15/R16). The routes inherit
// the whole-mux localOnly guard (INV §14); no remote-control or MCP route
// reaches them.

type pipelineWorkspaceList struct {
	Workspaces []state.PipelineWorkspace `json:"workspaces"`
	NextCursor string                    `json:"next_cursor,omitempty"`
}

// pipelineWorkspaceDetail adds the on-demand Git observations to the record.
// Dirty state that could not be read is reported unknown, never clean.
type pipelineWorkspaceDetail struct {
	state.PipelineWorkspace
	Missing     bool   `json:"missing"`
	Dirty       bool   `json:"dirty"`
	DirtyKnown  bool   `json:"dirty_known"`
	Removable   bool   `json:"removable"`
	Blocked     string `json:"blocked,omitempty"`
	SetupOutput string `json:"setup_output,omitempty"`
}

type removeWorkspaceRequest struct {
	Revision           int64 `json:"revision"`
	DirtyKnown         bool  `json:"dirty_known"`
	Dirty              bool  `json:"dirty"`
	AcknowledgeUnknown bool  `json:"acknowledge_unknown"`
}

func (s *Server) handlePipelineWorkspaces(w http.ResponseWriter, r *http.Request) {
	project := r.URL.Query().Get("project")
	if project != "" && !config.ValidSlug(project) {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid project"))
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > pipeline.MaxListPage {
		limit = pipeline.MaxListPage
	}
	items, next, err := s.stateStore.ListPipelineWorkspaces(project, r.URL.Query().Get("cursor"), limit)
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, "pipeline workspaces are unavailable"))
		return
	}
	writeJSON(w, http.StatusOK, pipelineWorkspaceList{Workspaces: items, NextCursor: next})
}

// handlePreviewPipelineWorkspace answers desktop Review with the checkout Start
// would freeze, from Start's own checks and planner; it creates nothing
// (FS-14.R113, TS-09.R61).
func (s *Server) handlePreviewPipelineWorkspace(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Project   string                       `json:"project"`
		Workspace *pipeline.WorkspaceSelection `json:"workspace"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	plan, diagnostics := s.pipelineMgr.PreviewWorkspace(r.Context(), request.Project, request.Workspace)
	if len(diagnostics) > 0 {
		writePipelineValidation(w, diagnostics)
		return
	}
	if plan == nil {
		writeAPIError(w, apiError(runtime.CodeInternal, "workspace planning is unavailable"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"mode": plan.Mode, "cwd": plan.CheckoutPath, "branch": plan.Branch, "base": plan.Base})
}

func (s *Server) handlePipelineWorkspace(w http.ResponseWriter, r *http.Request) {
	ws, ae := s.readWorkspaceParam(r)
	if ae != nil {
		writeAPIError(w, ae)
		return
	}
	writeJSON(w, http.StatusOK, s.workspace.pipelineWorkspaceDetail(r.Context(), ws))
}

func (s *Server) handleRemovePipelineWorkspace(w http.ResponseWriter, r *http.Request) {
	ws, ae := s.readWorkspaceParam(r)
	if ae != nil {
		writeAPIError(w, ae)
		return
	}
	var body removeWorkspaceRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	removed, ae := s.workspace.removeRunWorkspace(r.Context(), ws.WorkspaceID, body)
	if ae != nil {
		writeAPIError(w, ae)
		return
	}
	writeJSON(w, http.StatusOK, s.workspace.pipelineWorkspaceDetail(r.Context(), removed))
}

func (s *Server) readWorkspaceParam(r *http.Request) (state.PipelineWorkspace, *runtime.APIError) {
	id := r.PathValue("id")
	if !config.ValidSlug(id) {
		return state.PipelineWorkspace{}, apiError(runtime.CodeValidation, "invalid workspace id")
	}
	ws, err := s.stateStore.ReadPipelineWorkspace(id)
	if errors.Is(err, state.ErrNotFound) {
		return ws, apiError(runtime.CodeNotFound, "no such pipeline workspace")
	}
	if err != nil {
		return ws, apiError(runtime.CodeInternal, "pipeline workspace is unavailable")
	}
	return ws, nil
}

// publishWorkspace republishes the owning run where its record remains and the
// agents frozen to the workspace, so open run details and agent metadata
// refetch the workspace state (TS-09.R65).
func (s *Server) publishWorkspace(ws state.PipelineWorkspace) {
	if s.pipelineMgr != nil {
		s.pipelineMgr.PublishRun(ws.RunID)
	}
	agents, err := s.stateStore.PipelineWorkspaceAgentIDs(ws.WorkspaceID)
	if err != nil {
		s.log.Warn("pipeline workspace: list agents to republish", "workspace", ws.WorkspaceID, "err", err)
		return
	}
	for _, id := range agents {
		if _, err := s.stateMgr.Touch(id); err != nil {
			s.log.Warn("pipeline workspace: republish agent", "agent", id, "err", err)
		}
	}
}
