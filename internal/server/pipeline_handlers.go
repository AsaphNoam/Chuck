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

func (s *Server) handlePipelineTemplates(w http.ResponseWriter, _ *http.Request) {
	records, err := s.pipelineTemplates.List()
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeInternal, "pipeline templates are unavailable"))
		return
	}
	writeJSON(w, http.StatusOK, records)
}

func (s *Server) handlePipelineProposals(w http.ResponseWriter, _ *http.Request) {
	proposals, err := s.pipelineMgr.ListProposals()
	if err != nil {
		writePipelineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, proposals)
}

// handleDeclinePipelineProposal and handleDeletePipelineProposal are the two
// halves of a deliberate removal: Reject withdraws the offer, and Delete removes
// the record it left behind (FS-14.R49). Neither takes a body, because a decline
// carries no reason and neither action touches a template, a run, or an agent.
func (s *Server) handleDeclinePipelineProposal(w http.ResponseWriter, r *http.Request) {
	proposal, err := s.pipelineMgr.DeclineProposal(r.PathValue("id"))
	if err != nil {
		writePipelineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, proposal)
}

func (s *Server) handleDeletePipelineProposal(w http.ResponseWriter, r *http.Request) {
	if err := s.pipelineMgr.DeleteProposal(r.PathValue("id")); err != nil {
		writePipelineError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePipelineTemplate(w http.ResponseWriter, r *http.Request) {
	record, err := s.pipelineTemplates.Read(r.PathValue("id"))
	if err != nil {
		writePipelineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, record)
}

type pipelineTemplateRequest struct {
	ID       string            `json:"id"`
	Template pipeline.Template `json:"template"`
}

func (s *Server) handleValidatePipelineTemplate(w http.ResponseWriter, r *http.Request) {
	var request pipelineTemplateRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	record := s.pipelineTemplates.Validate(request.ID, request.Template)
	writeJSON(w, http.StatusOK, record)
}

func (s *Server) handleCreatePipelineTemplate(w http.ResponseWriter, r *http.Request) {
	var request pipelineTemplateRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	record, err := s.pipelineTemplates.Create(request.ID, request.Template)
	if err != nil {
		writePipelineError(w, err)
		return
	}
	if !record.Valid {
		writePipelineValidation(w, record.Diagnostics)
		return
	}
	s.pipelineMgr.ConsumeTemplateProposal(record.ID, record.Template)
	writeJSON(w, http.StatusCreated, record)
}

func (s *Server) handleUpdatePipelineTemplate(w http.ResponseWriter, r *http.Request) {
	var template pipeline.Template
	if err := json.NewDecoder(r.Body).Decode(&template); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	record, err := s.pipelineTemplates.Update(r.PathValue("id"), template)
	if err != nil {
		writePipelineError(w, err)
		return
	}
	if !record.Valid {
		writePipelineValidation(w, record.Diagnostics)
		return
	}
	// The exact proposed draft is now saved, so its approval offer is consumed.
	s.pipelineMgr.ConsumeTemplateProposal(record.ID, record.Template)
	writeJSON(w, http.StatusOK, record)
}

func (s *Server) handleDeletePipelineTemplate(w http.ResponseWriter, r *http.Request) {
	if err := s.pipelineTemplates.Delete(r.PathValue("id")); err != nil {
		writePipelineError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePipelineRuns(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	runs, total, err := s.pipelineMgr.ListPage(limit, offset)
	if err != nil {
		writePipelineError(w, err)
		return
	}
	w.Header().Set("X-Total-Count", strconv.Itoa(total))
	writeJSON(w, http.StatusOK, runs)
}

func (s *Server) handlePipelineRun(w http.ResponseWriter, r *http.Request) {
	detail, err := s.pipelineMgr.Detail(r.PathValue("id"))
	if err != nil {
		writePipelineError(w, err)
		return
	}
	response, err := s.pipelineRunResponse(detail)
	if err != nil {
		writePipelineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) pipelineRunResponse(detail pipeline.RunDetail) (pipelineRunDetailResponse, error) {
	stageTasks, controls, err := s.pipelineTaskRunProjection(detail)
	if err != nil {
		return pipelineRunDetailResponse{}, err
	}
	orchestrator := detail.Assignments["standing"]
	dedicated := map[string]pipeline.RuntimeAssignment{}
	for stageID, assignment := range detail.Assignments {
		if stageID != "standing" {
			dedicated[stageID] = assignment
		}
	}
	return pipelineRunDetailResponse{
		RunDetail:            detail,
		Orchestrator:         orchestrator,
		DedicatedAssignments: dedicated,
		StageTasks:           stageTasks,
		Controls:             controls,
	}, nil
}

type startPipelineRequest struct {
	pipeline.StartRequest
	AcknowledgeSharedWorkspace bool `json:"acknowledge_shared_workspace"`
}

func (s *Server) handleStartPipelineRun(w http.ResponseWriter, r *http.Request) {
	var request startPipelineRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	if detail, replay, err := s.pipelineMgr.LookupStart(request.StartRequest); err != nil {
		writePipelineError(w, err)
		return
	} else if replay {
		response, projectionErr := s.pipelineRunResponse(detail)
		if projectionErr != nil {
			writePipelineError(w, projectionErr)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"run": response, "replay": true, "workspace_conflicts": []workspaceConflict{}})
		return
	}
	conflicts, err := s.pipelineWorkspaceConflicts(request.Project, request.Workspace)
	if err != nil {
		writePipelineError(w, err)
		return
	}
	if len(conflicts) > 0 && !request.AcknowledgeSharedWorkspace {
		ae := apiError(runtime.CodeConflict, "another active agent or pipeline run shares this project; review the conflicts and confirm the shared workspace")
		ae.Details = map[string]any{"code": "shared_workspace_confirmation_required", "conflicts": conflicts}
		writeAPIError(w, ae)
		return
	}
	detail, replay, err := s.pipelineMgr.Start(r.Context(), request.StartRequest)
	if err != nil {
		writePipelineError(w, err)
		return
	}
	status := http.StatusCreated
	if replay {
		status = http.StatusOK
	} else {
		// The task dispatcher is the sole launch authority. Kick it after the
		// durable start transaction so normal ticker latency is not part of a run
		// start, while the periodic sweep remains the recovery path.
		s.dispatchReadyTasks(r.Context())
	}
	response, err := s.pipelineRunResponse(detail)
	if err != nil {
		writePipelineError(w, err)
		return
	}
	writeJSON(w, status, map[string]any{"run": response, "replay": replay, "workspace_conflicts": conflicts})
}

type pipelineControlRequest struct {
	Revision int64  `json:"revision"`
	Input    string `json:"input,omitempty"`
}

func (s *Server) handleContinuePipelineRun(w http.ResponseWriter, r *http.Request) {
	var request pipelineControlRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	detail, err := s.pipelineMgr.Continue(r.Context(), r.PathValue("id"), request.Revision, request.Input)
	if err != nil {
		writePipelineError(w, err)
		return
	}
	s.dispatchReadyTasks(r.Context())
	s.writePipelineRunResponse(w, detail)
}

func (s *Server) handleRetryPipelineRun(w http.ResponseWriter, r *http.Request) {
	var request pipelineControlRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	detail, err := s.pipelineMgr.Retry(r.Context(), r.PathValue("id"), request.Revision)
	if err != nil {
		writePipelineError(w, err)
		return
	}
	s.dispatchReadyTasks(r.Context())
	s.writePipelineRunResponse(w, detail)
}

type pipelineReplaceRequest struct {
	Revision     int64                      `json:"revision"`
	Orchestrator pipeline.RuntimeAssignment `json:"orchestrator"`
}

func (s *Server) handleReplacePipelineRun(w http.ResponseWriter, r *http.Request) {
	var request pipelineReplaceRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	detail, err := s.pipelineMgr.Replace(r.Context(), r.PathValue("id"), request.Revision, request.Orchestrator)
	if err != nil {
		writePipelineError(w, err)
		return
	}
	s.dispatchReadyTasks(r.Context())
	s.writePipelineRunResponse(w, detail)
}

// pipelineCleanupPage bounds one keyset page of a run's cleanup members. A run's
// lineage is unbounded, so these sweeps page it rather than loading it whole
// (TS-09.R42, INV §16).
const pipelineCleanupPage = 32

// eachPipelineCleanupMember visits every task a run's cleanup owns, one bounded
// page at a time. The cursor is the last task id seen, so a member the callback
// mutates cannot shift the page under it.
func (s *Server) eachPipelineCleanupMember(runID string, visit func(state.Task) error) error {
	after := ""
	for {
		tasks, err := s.stateStore.ListPipelineCleanupMembers(runID, "", "", after, pipelineCleanupPage)
		if err != nil {
			return err
		}
		for _, task := range tasks {
			after = task.TaskID
			if err := visit(task); err != nil {
				return err
			}
		}
		if len(tasks) < pipelineCleanupPage {
			return nil
		}
	}
}

func (s *Server) handleRepairPipelineCleanup(w http.ResponseWriter, r *http.Request) {
	var request pipelineControlRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	runID := r.PathValue("id")
	detail, err := s.pipelineMgr.RepairCleanup(r.Context(), runID, request.Revision, func() error {
		return s.eachPipelineCleanupMember(runID, func(task state.Task) error {
			if !task.CleanupUnsafe {
				return nil
			}
			repaired, repairErr := s.stateStore.RepairTaskCleanup(task.TaskID)
			if repairErr != nil {
				return repairErr
			}
			s.finishTaskCleanup(r.Context(), repaired)
			return nil
		})
	})
	if err != nil {
		writePipelineError(w, err)
		return
	}
	s.writePipelineRunResponse(w, detail)
}

func (s *Server) handleStopPipelineRun(w http.ResponseWriter, r *http.Request) {
	var request pipelineControlRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	detail, err := s.pipelineMgr.Stop(r.Context(), r.PathValue("id"), request.Revision)
	if err != nil {
		writePipelineError(w, err)
		return
	}
	if detail.Run.State == "stopping" && detail.Run.PendingAction == "cleanup_run" {
		if err := s.eachPipelineCleanupMember(detail.Run.RunID, func(task state.Task) error {
			if task.State == state.TaskFinished {
				return nil
			}
			cancelled, cancelErr := s.stateStore.CancelTask(task.TaskID)
			if cancelErr != nil {
				return cancelErr
			}
			s.finishInterruptedRelease(r.Context(), cancelled)
			s.publishTaskUpdate(cancelled)
			return nil
		}); err != nil {
			writePipelineError(w, err)
			return
		}
		latest, readErr := s.pipelineMgr.Detail(detail.Run.RunID)
		if readErr != nil {
			writePipelineError(w, readErr)
			return
		}
		if finished, finishErr := s.pipelineMgr.FinishStopCleanup(detail.Run.RunID, latest.Run.Revision); finishErr == nil {
			detail = finished
		} else {
			// A retained release/yield intent is durable; the run honestly remains
			// stopping for the dispatcher/recovery sweep instead of claiming success.
			detail = latest
		}
	}
	s.writePipelineRunResponse(w, detail)
}

func (s *Server) writePipelineRunResponse(w http.ResponseWriter, detail pipeline.RunDetail) {
	response, err := s.pipelineRunResponse(detail)
	if err != nil {
		writePipelineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleDeletePipelineRun(w http.ResponseWriter, r *http.Request) {
	if err := s.pipelineMgr.Delete(r.PathValue("id")); err != nil {
		writePipelineError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type workspaceConflict struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// pipelineWorkspaceConflicts is the advisory shared-checkout check. It compares
// effective checkouts, so a run that creates its own worktree conflicts with
// nothing and agents or runs in other checkouts of the project do not count
// (TS-09.R61). An unreadable checkout counts as shared rather than hiding work.
func (s *Server) pipelineWorkspaceConflicts(project string, selection *pipeline.WorkspaceSelection) ([]workspaceConflict, error) {
	out := []workspaceConflict{}
	if selection != nil && selection.Mode == state.PipelineWorkspaceModeNewWorktree {
		return out, nil
	}
	checkout := ""
	if p, err := s.configStore.ReadProject(project); err == nil {
		checkout, _ = config.ExpandTilde(p.Cwd)
	}
	shares := func(cwd string) bool { return checkout == "" || cwd == "" || sameCheckoutPath(cwd, checkout) }
	running, err := s.stateStore.ListRunning()
	if err != nil {
		return nil, err
	}
	for _, entry := range running {
		agent, err := s.stateStore.ReadAgent(entry.AgentID)
		if err != nil || agent.Project != project {
			continue
		}
		snap, _ := s.stateStore.ReadSession(agent.AgentID)
		if shares(snap.Cwd) {
			out = append(out, workspaceConflict{Kind: "agent", ID: agent.AgentID, Name: agent.Name})
		}
	}
	runs, err := s.stateStore.ListActivePipelineRuns()
	if err != nil {
		return nil, err
	}
	for _, run := range runs {
		if run.Project != project {
			continue
		}
		cwd := ""
		if w, err := s.stateStore.ReadPipelineWorkspaceForRun(run.RunID); err == nil {
			cwd = w.CheckoutPath
		} else if errors.Is(err, state.ErrNotFound) {
			cwd = checkout
		}
		if shares(cwd) {
			out = append(out, workspaceConflict{Kind: "run", ID: run.RunID, Name: run.DisplayName})
		}
	}
	return out, nil
}

func writePipelineValidation(w http.ResponseWriter, diagnostics []pipeline.Diagnostic) {
	ae := apiError(runtime.CodeValidation, "pipeline validation failed")
	ae.Details = map[string]any{"diagnostics": diagnostics}
	writeAPIError(w, ae)
}

// proposalClaimLoss keeps each refusal reason and the sentence that explains it
// in one place, so a code cannot exist without a statement or gain one that
// contradicts it (INV §2, INV §8).
func proposalClaimLoss(err error) (code, message string) {
	switch {
	case errors.Is(err, state.ErrPipelineProposalConsumed):
		return "consumed", "an approval already committed this proposal"
	case errors.Is(err, state.ErrPipelineProposalDeclined):
		return "already_declined", "this proposal was already rejected"
	default:
		return "not_declined", "reject this proposal before deleting it"
	}
}

func writePipelineError(w http.ResponseWriter, err error) {
	writeAPIError(w, pipelineAPIError(err))
}

func pipelineAPIError(err error) *runtime.APIError {
	var controlled *pipeline.ControlError
	var gate *pipeline.ProjectGateError
	var existing *runtime.APIError
	switch {
	case errors.As(err, &existing):
		return existing
	case errors.As(err, &gate):
		return apiError(gate.Code, gate.Message)
	case errors.As(err, &controlled):
		code := runtime.CodeValidation
		if controlled.Code == "revision_conflict" || controlled.Code == "request_conflict" || controlled.Code == "stale_assignment" || controlled.Code == "invalid_state" || controlled.Code == "room_recovery_required" {
			code = runtime.CodeConflict
		}
		ae := apiError(code, controlled.Message)
		ae.Details = map[string]any{"pipeline_code": controlled.Code, "diagnostics": controlled.Diagnostics}
		return ae
	case errors.Is(err, pipeline.ErrTemplateNotFound), errors.Is(err, state.ErrNotFound):
		return apiError(runtime.CodeNotFound, "pipeline resource not found")
	case errors.Is(err, state.ErrPipelineProposalConsumed),
		errors.Is(err, state.ErrPipelineProposalDeclined),
		errors.Is(err, state.ErrPipelineProposalNotDeclined):
		// A lost proposal claim reports the state the record is actually in, so
		// the surface can explain what happened and refresh rather than retry
		// blind (TS-03.R36, FS-14.R57).
		code, message := proposalClaimLoss(err)
		ae := apiError(runtime.CodeConflict, message)
		ae.Details = map[string]any{"pipeline_code": code}
		return ae
	case errors.Is(err, pipeline.ErrTemplateExists), errors.Is(err, state.ErrPipelineActive), errors.Is(err, state.ErrPipelineConflict), errors.Is(err, state.ErrPipelineStageConflict), errors.Is(err, state.ErrPipelineRequestConflict):
		return apiError(runtime.CodeConflict, "pipeline operation conflicts with current state")
	default:
		return apiError(runtime.CodeInternal, "pipeline operation failed")
	}
}
