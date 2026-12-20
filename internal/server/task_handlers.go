package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/contextref"
	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// Bounded authoring limits for dependent work (FS-16.R15). They exist so one
// request cannot create a graph or an assignment the rest of the plane has to
// carry forever, not to express a product opinion about how work is organized.
const (
	maxTaskNameRunes        = 200
	maxTaskInstructionRunes = 16000
	maxTaskArms             = 32
	maxTaskAttachments      = 32
	maxSignalNameRunes      = 200
)

type createTaskRequest struct {
	Project     string `json:"project"`
	DisplayName string `json:"display_name"`
	Instruction string `json:"instruction"`

	TargetKind    string `json:"target_kind"`
	TargetAgentID string `json:"target_agent_id,omitempty"`
	Role          string `json:"role,omitempty"`
	Backend       string `json:"backend,omitempty"`
	Model         string `json:"model,omitempty"`
	Effort        string `json:"effort,omitempty"`
	Fast          bool   `json:"fast"`

	Arms        []createArmRequest        `json:"arms,omitempty"`
	Attachments []createAttachmentRequest `json:"attachments,omitempty"`

	// StartAt adds the task's one time arm; RunOnlyOnTime defaults to true
	// (FS-16.R51–R52, TS-10.R60).
	StartAt       string `json:"start_at,omitempty"`
	RunOnlyOnTime *bool  `json:"run_only_on_time,omitempty"`
}

type createArmRequest struct {
	Kind               string   `json:"kind"`
	SourceKind         string   `json:"source_kind,omitempty"`
	SourceID           string   `json:"source_id,omitempty"`
	SatisfyingOutcomes []string `json:"satisfying_outcomes,omitempty"`
	SignalName         string   `json:"signal_name,omitempty"`
}

type createAttachmentRequest struct {
	ContextRefID string `json:"context_ref_id"`
	Label        string `json:"label,omitempty"`
	Description  string `json:"description,omitempty"`
}

// handleCreateTask implements POST /api/tasks (TS-03.R28, FS-16.R12). A person
// creating work over the local API is the creator of record; an agent creating
// one does it through its own scoped tool, never by naming itself here
// (FS-16.R24).
func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	var req createTaskRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	task, ae := s.composeTask(req)
	if ae != nil {
		writeAPIError(w, ae)
		return
	}
	created, err := s.stateStore.CreateTaskWithAttachments(task, taskAttachments(req.Attachments), "")
	if err != nil {
		s.writeTaskError(w, err)
		return
	}
	s.publishTaskUpdate(created)
	detail, err := s.taskDetail(created)
	if err != nil {
		s.writeTaskError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, detail)
}

// composeTask validates everything that is not a graph property; the graph
// checks themselves run inside the insert transaction, where a concurrent writer
// cannot slip past them (TS-10.R9).
func (s *Server) composeTask(req createTaskRequest) (state.Task, *runtime.APIError) {
	project := strings.TrimSpace(req.Project)
	if project == "" {
		return state.Task{}, apiError(runtime.CodeValidation, "project is required")
	}
	if _, err := s.configStore.ReadProject(project); errors.Is(err, config.ErrNotFound) {
		return state.Task{}, apiError(runtime.CodeNotFound, "unknown project: "+project)
	} else if err != nil {
		s.log.Error("read task project", "project", project, "err", err)
		return state.Task{}, apiError(runtime.CodeInternal, "The task operation could not be completed.")
	}
	name := strings.TrimSpace(req.DisplayName)
	if name == "" || utf8.RuneCountInString(name) > maxTaskNameRunes {
		return state.Task{}, apiError(runtime.CodeValidation, "display_name is required and bounded")
	}
	instruction := strings.TrimSpace(req.Instruction)
	if instruction == "" || utf8.RuneCountInString(instruction) > maxTaskInstructionRunes {
		return state.Task{}, apiError(runtime.CodeValidation, "instruction is required and bounded")
	}
	if len(req.Arms) > maxTaskArms {
		return state.Task{}, apiError(runtime.CodeValidation, "too many prerequisites")
	}
	if len(req.Attachments) > maxTaskAttachments {
		return state.Task{}, apiError(runtime.CodeValidation, "too many attachments")
	}
	if ae := validateTaskAttachments(req.Attachments); ae != nil {
		return state.Task{}, ae
	}

	task := state.Task{
		Project: project, DisplayName: name, Instruction: instruction,
		TargetKind: req.TargetKind, CreatedByKind: "person",
	}
	switch req.TargetKind {
	case state.TargetAgent:
		agent, err := s.stateStore.ReadAgent(req.TargetAgentID)
		if errors.Is(err, state.ErrNotFound) {
			return state.Task{}, apiError(runtime.CodeNotFound, "unknown target agent")
		} else if err != nil {
			s.log.Error("read task target agent", "agent", req.TargetAgentID, "err", err)
			return state.Task{}, apiError(runtime.CodeInternal, "The task operation could not be completed.")
		}
		// A target that could never execute the work is rejected at authoring time
		// rather than parked later (FS-16.R2, R15).
		if agent.Project != project {
			return state.Task{}, apiError(runtime.CodeValidation, "target agent is in another project")
		}
		if agent.Interface != "chat" {
			return state.Task{}, apiError(runtime.CodeValidation, "target agent runs a terminal interface and cannot execute work")
		}
		if agent.Archived {
			return state.Task{}, apiError(runtime.CodeValidation, "target agent is archived")
		}
		if ae := rejectLiveSettingsOnExistingTarget(req.Effort, req.Fast); ae != nil {
			return state.Task{}, ae
		}
		task.TargetAgentID = agent.AgentID
	case state.TargetLaunch:
		if strings.TrimSpace(req.Role) == "" {
			return state.Task{}, apiError(runtime.CodeValidation, "role is required for a launch target")
		}
		if _, err := s.configStore.ReadRole(req.Role); errors.Is(err, config.ErrNotFound) {
			return state.Task{}, apiError(runtime.CodeNotFound, "unknown role: "+req.Role)
		} else if err != nil {
			s.log.Error("read task role", "role", req.Role, "err", err)
			return state.Task{}, apiError(runtime.CodeInternal, "The task operation could not be completed.")
		}
		if ae := s.validateTaskLaunchSpec(req.Backend, req.Model, req.Effort, req.Fast); ae != nil {
			return state.Task{}, ae
		}
		// The requested effort is stored verbatim, not the level it resolves to
		// today: it is FS-09.R41's explicit request, which must still beat a bound
		// source's override whenever the task actually starts (FS-16.R27).
		task.Role, task.Backend, task.Model, task.Effort, task.Fast = req.Role, req.Backend, req.Model, req.Effort, req.Fast
	default:
		return state.Task{}, apiError(runtime.CodeValidation, "target_kind must be agent or launch")
	}

	arms, ae := composeTaskArms(req.Arms, req.StartAt, req.RunOnlyOnTime)
	if ae != nil {
		return state.Task{}, ae
	}
	task.Arms = arms

	id, err := s.stateStore.NewTaskID()
	if err != nil {
		return state.Task{}, apiError(runtime.CodeInternal, "mint task id: "+err.Error())
	}
	task.TaskID = id
	return task, nil
}

func composeTaskArms(requested []createArmRequest, startAt string, runOnlyOnTime *bool) ([]state.TaskArm, *runtime.APIError) {
	arms := make([]state.TaskArm, 0, len(requested)+1)
	for _, arm := range requested {
		arms = append(arms, state.TaskArm{
			Kind: arm.Kind, SourceKind: arm.SourceKind, SourceID: arm.SourceID,
			SatisfyingOutcomes: arm.SatisfyingOutcomes, SignalName: strings.TrimSpace(arm.SignalName),
		})
	}
	timeArm, ae := startTimeArm(startAt, runOnlyOnTime)
	if ae != nil {
		return nil, ae
	}
	if timeArm != nil {
		arms = append(arms, *timeArm)
	}
	if ae := validateTaskArmSet(arms); ae != nil {
		return nil, ae
	}
	return arms, nil
}

// validateTaskArmSet is the one check of an arm set's shape and vocabulary,
// shared by the HTTP surface and the agent-facing tool so the two cannot accept
// different graphs (INV §2). The graph properties themselves — cycles, unknown
// and cross-project sources — are checked inside the write transaction.
func validateTaskArmSet(arms []state.TaskArm) *runtime.APIError {
	if len(arms) > maxTaskArms {
		return apiError(runtime.CodeValidation, "too many prerequisites")
	}
	for _, arm := range arms {
		switch arm.Kind {
		case state.ArmTime:
			// A time arm is only ever composed from start_at, which carries its
			// instant; one named in the arm list has none.
			if arm.DueAt == nil {
				return apiError(runtime.CodeValidation, "use start_at for a start time")
			}
		case state.ArmSignal:
			if arm.SignalName == "" || utf8.RuneCountInString(arm.SignalName) > maxSignalNameRunes {
				return apiError(runtime.CodeValidation, "signal_name is required and bounded")
			}
		case state.ArmWorkResult:
			if arm.SourceKind != state.SourceTask && arm.SourceKind != state.SourcePipelineRun {
				return apiError(runtime.CodeValidation, "source_kind must be task or pipeline_run")
			}
			if strings.TrimSpace(arm.SourceID) == "" {
				return apiError(runtime.CodeValidation, "source_id is required")
			}
			if len(arm.SatisfyingOutcomes) == 0 {
				return apiError(runtime.CodeValidation, "satisfying_outcomes is required")
			}
			for _, outcome := range arm.SatisfyingOutcomes {
				if !state.AgentReportableOutcome(outcome) && outcome != state.OutcomeCancelled {
					return apiError(runtime.CodeValidation, "unknown outcome: "+outcome)
				}
			}
		default:
			return apiError(runtime.CodeValidation, "arm kind must be work_result or signal")
		}
	}
	return nil
}

func taskAttachments(requested []createAttachmentRequest) []state.TaskAttachment {
	out := make([]state.TaskAttachment, 0, len(requested))
	for _, a := range requested {
		out = append(out, state.TaskAttachment{
			ContextRefID: a.ContextRefID, Label: a.Label, Description: a.Description,
		})
	}
	return out
}

func validateTaskAttachments(attachments []createAttachmentRequest) *runtime.APIError {
	for _, attachment := range attachments {
		if strings.TrimSpace(attachment.ContextRefID) == "" {
			return apiError(runtime.CodeValidation, "context_ref_id is required")
		}
		if utf8.RuneCountInString(attachment.Label) > contextref.MaxLabelRunes {
			return apiError(runtime.CodeValidation, "attachment label is too long")
		}
		if utf8.RuneCountInString(attachment.Description) > contextref.MaxDescriptionRunes {
			return apiError(runtime.CodeValidation, "attachment description is too long")
		}
	}
	return nil
}

// handleTasks implements GET /api/tasks?project= (TS-03.R28, FS-16.R14).
func (s *Server) handleTasks(w http.ResponseWriter, r *http.Request) {
	project := r.URL.Query().Get("project")
	if project == "" {
		writeAPIError(w, apiError(runtime.CodeValidation, "project is required"))
		return
	}
	tasks, err := s.stateStore.ListTasks(project)
	if err != nil {
		s.writeTaskError(w, err)
		return
	}
	details := make([]taskDetailResponse, 0, len(tasks))
	for _, task := range tasks {
		detail, err := s.taskDetail(task)
		if err != nil {
			s.writeTaskError(w, err)
			return
		}
		details = append(details, detail)
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": details})
}

// handleTaskDetail implements GET /api/tasks/{id}.
func (s *Server) handleTaskDetail(w http.ResponseWriter, r *http.Request) {
	task, err := s.stateStore.ReadTask(r.PathValue("id"))
	if err != nil {
		s.writeTaskError(w, err)
		return
	}
	detail, err := s.taskDetail(task)
	if err != nil {
		s.writeTaskError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

type fireSignalRequest struct {
	Project string `json:"project"`
	Name    string `json:"name"`
}

// handleFireSignal implements POST /api/signals (FS-16.R9). A signal is not a
// stored object: firing a name no arm is waiting on succeeds and changes
// nothing, and firing one outside the caller's project reaches nothing.
func (s *Server) handleFireSignal(w http.ResponseWriter, r *http.Request) {
	var req fireSignalRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	name := strings.TrimSpace(req.Name)
	if req.Project == "" || name == "" || utf8.RuneCountInString(name) > maxSignalNameRunes {
		writeAPIError(w, apiError(runtime.CodeValidation, "project and a bounded signal name are required"))
		return
	}
	if _, err := s.configStore.ReadProject(req.Project); err != nil {
		writeAPIError(w, apiError(runtime.CodeNotFound, "unknown project: "+req.Project))
		return
	}
	released, err := s.stateStore.FireSignal(req.Project, name)
	if err != nil {
		s.writeTaskError(w, err)
		return
	}
	for _, task := range released {
		s.publishTaskUpdate(task)
	}
	writeJSON(w, http.StatusOK, map[string]any{"released": len(released)})
}

type taskDetailResponse struct {
	state.Task
	Attachments           []state.TaskAttachment `json:"attachments"`
	WaitingForRuntimeSlot bool                   `json:"waiting_for_runtime_slot,omitempty"`
	// Room is present for a room-backed Think Tank stage task (FS-16.R48).
	Room *taskRoomWire `json:"room,omitempty"`
}

// taskRoomWire names a room-backed stage task's execution source and links.
type taskRoomWire struct {
	RoomID         string `json:"room_id"`
	RunID          string `json:"run_id"`
	StageID        string `json:"stage_id"`
	Phase          string `json:"phase"`
	JudgeStatus    string `json:"judge_status"`
	SourceEntrySeq int64  `json:"source_entry_seq,omitempty"`
}

func (s *Server) taskDetail(task state.Task) (taskDetailResponse, error) {
	attachments, err := s.stateStore.ListTaskAttachments(task.TaskID)
	if err != nil {
		return taskDetailResponse{}, err
	}
	out := taskDetailResponse{Task: task, Attachments: attachments}
	if task.TargetKind == state.TargetThinkTank {
		s.projectRoomTask(&out)
	} else if task.State == state.TaskReady {
		out.WaitingForRuntimeSlot, err = s.stateStore.TaskWaitingForRuntimeSlot(task, s.taskConcurrencyBudget())
		if err != nil {
			return taskDetailResponse{}, err
		}
	}
	return out, nil
}

// projectRoomTask derives an unfinished room-backed task's state and reason
// from its room and run through the shared room phase (TS-10.R38). A finished
// task keeps its durable outcome.
func (s *Server) projectRoomTask(out *taskDetailResponse) {
	stage, err := s.stateStore.ReadPipelineStageTaskByTask(out.TaskID)
	if err != nil || stage.RoomID == "" {
		return
	}
	wire := &taskRoomWire{RoomID: stage.RoomID, RunID: stage.RunID, StageID: stage.StageID, SourceEntrySeq: stage.SourceEntrySeq}
	out.Room = wire
	room, err := s.stateStore.ReadThinkTank(stage.RoomID)
	if err != nil {
		return
	}
	wire.Phase, wire.JudgeStatus = room.Room.Phase, room.Room.JudgeStatus
	if out.State == state.TaskFinished {
		return
	}
	run, err := s.stateStore.ReadPipelineRun(stage.RunID)
	if err != nil {
		return
	}
	projected, reason := roomTaskState(room.Room, run)
	out.State, out.AttentionReason = projected, reason
}

// roomTaskState maps room phase onto task vocabulary (TS-10.R38).
func roomTaskState(room state.ThinkTank, run state.PipelineRunRecord) (string, string) {
	switch {
	case run.PendingAction == "accept_room_output":
		return state.TaskInterrupted, run.AttentionReason
	case room.JudgeStatus == state.ThinkTankJudgeCompleted:
		return state.TaskWaiting, "Accepting judge output"
	case room.JudgeStatus == state.ThinkTankJudgeFailed:
		return state.TaskInterrupted, "Think Tank judge failed: " + room.JudgeError
	case room.Hold != "":
		return state.TaskInterrupted, room.Hold
	case room.Control == state.ThinkTankPaused:
		return state.TaskWaiting, "Think Tank paused"
	}
	return state.TaskRunning, ""
}

// publishTaskUpdate publishes after the authoritative commit, never before, and
// carries only the bounded fields a client needs to decide whether to refetch
// (TS-10.R11, TS-03.R28).
func (s *Server) publishTaskUpdate(task state.Task) {
	s.eventBus.Publish("task_update", nil, map[string]any{
		"task_id":          task.TaskID,
		"revision":         task.Revision,
		"state":            task.State,
		"outcome":          task.Outcome,
		"attention_reason": task.AttentionReason,
	})
	// Starting admission already published the assignment. Running
	// confirmation can execute inside the runtime's turn lock.
	if task.State == state.TaskRunning {
		return
	}
	id := task.AssignedAgentID
	if id == "" {
		id = task.TargetAgentID
	}
	if id != "" {
		if snap, err := s.stateStore.ReadSession(id); err == nil && snap.RuntimeCapabilities.AntigravityHistory != nil {
			s.touchState(id)
		}
	}
}

// writeTaskError maps the state layer's typed refusals onto the shared envelope
// (TS-03.R3, FS-16.R20).
func (s *Server) writeTaskError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, state.ErrNotFound):
		writeAPIError(w, apiError(runtime.CodeNotFound, "no such task"))
	case errors.Is(err, state.ErrTaskCycle):
		ae := apiError(runtime.CodeValidation, err.Error())
		ae.Details = map[string]any{"code": "dependency_cycle"}
		writeAPIError(w, ae)
	case errors.Is(err, state.ErrTaskArmSource):
		ae := apiError(runtime.CodeValidation, err.Error())
		ae.Details = map[string]any{"code": "unusable_source"}
		writeAPIError(w, ae)
	case errors.Is(err, state.ErrTaskStartTime):
		ae := apiError(runtime.CodeValidation, err.Error())
		ae.Details = map[string]any{"code": "invalid_start_time"}
		writeAPIError(w, ae)
	case errors.Is(err, state.ErrTaskAttachmentReference):
		ae := apiError(runtime.CodeValidation, "unknown context reference")
		ae.Details = map[string]any{"code": "context_not_found"}
		writeAPIError(w, ae)
	case errors.Is(err, state.ErrTaskConflict):
		writeAPIError(w, apiError(runtime.CodeConflict, "the task changed while this request was in flight"))
	case errors.Is(err, state.ErrTaskHoldsRuntime):
		ae := apiError(runtime.CodeConflict, err.Error())
		ae.Details = map[string]any{"code": "task_holds_runtime"}
		writeAPIError(w, ae)
	case errors.Is(err, state.ErrRetryRequiresRearm):
		ae := apiError(runtime.CodeValidation, err.Error())
		ae.Details = map[string]any{"code": "retry_requires_rearm"}
		writeAPIError(w, ae)
	case errors.Is(err, state.ErrTaskNotRetryable), errors.Is(err, state.ErrTaskNotRearmable),
		errors.Is(err, state.ErrTaskNotReportable):
		ae := apiError(runtime.CodeValidation, err.Error())
		ae.Details = map[string]any{"code": "invalid_state"}
		writeAPIError(w, ae)
	case errors.Is(err, state.ErrInvalidOutcome):
		ae := apiError(runtime.CodeValidation, err.Error())
		ae.Details = map[string]any{"code": "invalid_outcome"}
		writeAPIError(w, ae)
	case errors.Is(err, state.ErrInvalidReportFields):
		writeAPIError(w, apiError(runtime.CodeValidation, err.Error()))
	default:
		s.log.Error("task API operation failed", "err", err)
		writeAPIError(w, apiError(runtime.CodeInternal, "The task operation could not be completed."))
	}
}

// handleCancelTask implements POST /api/tasks/{id}/cancel (FS-16.R3, R20).
func (s *Server) handleCancelTask(w http.ResponseWriter, r *http.Request) {
	unlock := s.lockTaskStart(r.PathValue("id"))
	task, err := s.stateStore.CancelTask(r.PathValue("id"))
	if err != nil {
		unlock()
		s.writeTaskError(w, err)
		return
	}
	unlock()
	// A cancel has no reporting turn to wait for, so the stop follows its commit
	// immediately (TS-10.R19).
	s.finishInterruptedRelease(r.Context(), task)
	s.evaluateTaskResult(task.TaskID)
	s.publishTaskUpdate(task)
	detail, err := s.taskDetail(s.rereadTask(task))
	if err != nil {
		s.writeTaskError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

type personResultRequest struct {
	Outcome string `json:"outcome"`
	Summary string `json:"summary"`
	Details string `json:"details,omitempty"`
}

// refusePipelineStageTask keeps generic result, cancel, retry, re-arm and delete
// controls from bypassing a stage's pipeline (and room) authority: a person
// cannot mark a stage passed or settle it outside the run controls, and a
// retained run keeps its stage tasks (FS-14.R67/R73/A42, FS-16.R48, TS-10.R38).
// A task's target kind and stage association are written with the task and
// never change, so this pre-read cannot race, and a refusal writes nothing.
func (s *Server) refusePipelineStageTask(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if task, err := s.stateStore.ReadTask(id); err == nil && task.TargetKind == state.TargetThinkTank {
			writeAPIError(w, apiError(runtime.CodeConflict, "this Think Tank stage task is managed by its pipeline run and room; use their controls"))
			return
		}
		if _, err := s.stateStore.ReadPipelineStageTaskByTask(id); err == nil {
			ae := apiError(runtime.CodeConflict, "this stage task is managed by its pipeline run; only its orchestrator's report settles it. Use the run's Continue, Retry, Replace orchestrator or Stop controls")
			ae.Details = map[string]any{"code": "pipeline_stage_task"}
			writeAPIError(w, ae)
			return
		}
		next(w, r)
	}
}

// handleRecordTaskResult implements POST /api/tasks/{id}/result (FS-16.R22). It
// is the only non-cancelling way to resolve work whose agent went away, and it
// is marked person-recorded so it is never mistaken for an agent's own report.
func (s *Server) handleRecordTaskResult(w http.ResponseWriter, r *http.Request) {
	var req personResultRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	task, err := s.stateStore.RecordPersonTaskResult(r.PathValue("id"), state.TaskResult{
		Outcome: req.Outcome, Summary: req.Summary, Details: req.Details,
	})
	if err != nil {
		s.writeTaskError(w, err)
		return
	}
	s.finishInterruptedRelease(r.Context(), task)
	s.evaluateTaskResult(task.TaskID)
	s.publishTaskUpdate(task)
	detail, err := s.taskDetail(s.rereadTask(task))
	if err != nil {
		s.writeTaskError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// handleRetryTask implements POST /api/tasks/{id}/retry (FS-16.R23, R25).
func (s *Server) handleRetryTask(w http.ResponseWriter, r *http.Request) {
	existing, err := s.stateStore.ReadTask(r.PathValue("id"))
	if err != nil {
		s.writeTaskError(w, err)
		return
	}
	// Retry acts on the assignee the task already has, so an assignee that has
	// since gone is a typed refusal rather than a start that will fail three
	// times: the work is restarted by creating a new task (FS-16.R23).
	if ae := s.retryAssigneeGate(existing); ae != nil {
		writeAPIError(w, ae)
		return
	}
	task, err := s.stateStore.RetryTask(existing.TaskID)
	if err != nil {
		s.writeTaskError(w, err)
		return
	}
	s.publishTaskUpdate(task)
	detail, err := s.taskDetail(task)
	if err != nil {
		s.writeTaskError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) retryAssigneeGate(task state.Task) *runtime.APIError {
	target := task.AssignedAgentID
	if target == "" {
		target = task.TargetAgentID
	}
	if target == "" {
		return nil
	}
	agent, err := s.stateStore.ReadAgent(target)
	if err != nil {
		ae := apiError(runtime.CodeValidation, "the agent this task was assigned to no longer exists")
		ae.Details = map[string]any{"code": "target_ineligible"}
		return ae
	}
	if agent.Archived {
		ae := apiError(runtime.CodeValidation, "the agent this task was assigned to is archived")
		ae.Details = map[string]any{"code": "target_ineligible"}
		return ae
	}
	return nil
}

type rearmRequest struct {
	Arms          []createArmRequest `json:"arms"`
	StartAt       string             `json:"start_at,omitempty"`
	RunOnlyOnTime *bool              `json:"run_only_on_time,omitempty"`
}

// handleRearmTask implements POST /api/tasks/{id}/rearm (FS-16.R23).
func (s *Server) handleRearmTask(w http.ResponseWriter, r *http.Request) {
	var req rearmRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
		return
	}
	if len(req.Arms) > maxTaskArms {
		writeAPIError(w, apiError(runtime.CodeValidation, "too many prerequisites"))
		return
	}
	arms, ae := composeTaskArms(req.Arms, req.StartAt, req.RunOnlyOnTime)
	if ae != nil {
		writeAPIError(w, ae)
		return
	}
	task, err := s.stateStore.RearmTask(r.PathValue("id"), arms)
	if err != nil {
		s.writeTaskError(w, err)
		return
	}
	s.publishTaskUpdate(task)
	detail, err := s.taskDetail(task)
	if err != nil {
		s.writeTaskError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// handleDeleteTask implements DELETE /api/tasks/{id} (FS-16.R18).
func (s *Server) handleDeleteTask(w http.ResponseWriter, r *http.Request) {
	parked, err := s.stateStore.DeleteTask(r.PathValue("id"))
	if err != nil {
		s.writeTaskError(w, err)
		return
	}
	// The deleted task has no record left to carry a revision; its removal is
	// still a change every open view must refetch (TS-10.R11, INV §1).
	s.eventBus.Publish("task_update", nil, map[string]any{"task_id": r.PathValue("id"), "deleted": true})
	for _, dependent := range parked {
		s.publishTaskUpdate(dependent)
		s.propagateTaskFailure(dependent)
	}
	s.notifyTaskWaiters(r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

// rereadTask re-reads a task after an effect that may have changed it, falling
// back to what the caller already holds.
func (s *Server) rereadTask(task state.Task) state.Task {
	if fresh, err := s.stateStore.ReadTask(task.TaskID); err == nil {
		return fresh
	}
	return task
}

// validateTaskLaunchSpec checks a launch specification against the catalog when
// the work is created, so an unknown backend, an unknown model, or an effort the
// selected model does not declare is named to whoever asked for it instead of
// silently spending all three start attempts later (FS-16.R28, FS-09.R49). It
// resolves the install defaults for an omitted field through the same seam
// launch composition selects with, and adds no second copy of either rule
// (TS-10.R23, INV §2).
//
// The check is advisory by construction: the catalog stays editable while a task
// sits armed, so the authoritative check remains the one inside launch
// composition, which cannot be bypassed.
func (s *Server) validateTaskLaunchSpec(backendID, modelID, effort string, fast bool) *runtime.APIError {
	backends, err := s.readBackendsOrDefault()
	if err != nil {
		s.log.Error("read backends for task launch spec", "err", err)
		return apiError(runtime.CodeInternal, "The task operation could not be completed.")
	}
	target, _, ae := resolveLaunchSpec(backends, backendID, modelID, effort)
	if ae != nil {
		return ae
	}
	if err := config.ValidateModelFast(target.Backend, target.Model, fast); err != nil {
		return apiError(runtime.CodeInvalidField, err.Error())
	}
	return nil
}

// taskSpecToolError maps a launch-specification refusal onto the agent-facing
// vocabulary. A catalog the server could not read is not a malformed request, so
// it stays an ordinary error rather than telling the caller its specification
// was invalid.
func taskSpecToolError(ae *runtime.APIError) error {
	if ae.Code == runtime.CodeInternal {
		return errors.New(ae.Message)
	}
	return &messaging.ToolError{Code: "validation", Message: ae.Message}
}

// rejectEffortOnExistingTarget refuses an effort named alongside an existing
// agent target. That agent is already running at the level frozen into its
// session and this plane adds no way to change it mid-task, so the request is
// rejected rather than silently dropped (FS-16.R27, R20).
func rejectLiveSettingsOnExistingTarget(effort string, fast bool) *runtime.APIError {
	if strings.TrimSpace(effort) != "" {
		return apiError(runtime.CodeValidation, "effort applies only to a launch target; the target agent already runs at its session's level")
	}
	if fast {
		return apiError(runtime.CodeValidation, "fast mode applies only to a launch target; the target agent already runs at its session's setting")
	}
	return nil
}

// CreateAgentTask creates a task on behalf of a token-bound agent (FS-16.R12,
// R24, TS-10.R20). It shares every validation the HTTP surface uses; what
// differs is only where the facts come from. The creator, its generation, and
// the project are the session's, so no tool argument can name another creator
// or reach into another project.
func (s *Server) CreateAgentTask(req messaging.AgentTaskRequest) (state.Task, error) {
	task, err := s.composeAgentTask(req)
	if err != nil {
		return state.Task{}, err
	}
	id, err := s.stateStore.NewTaskID()
	if err != nil {
		return state.Task{}, err
	}
	task.TaskID = id
	created, err := s.stateStore.CreateTaskWithAttachments(task, req.Attachments, req.CreatorAgentID)
	if errors.Is(err, state.ErrTaskRunClosed) {
		return state.Task{}, &messaging.ToolError{Code: "invalid_state", Message: "the governing pipeline stage is closing and cannot accept new work"}
	}
	if errors.Is(err, state.ErrTaskTargetWorkspace) {
		return state.Task{}, &messaging.ToolError{Code: "target_ineligible", Message: targetWorkspaceMismatch}
	}
	if err != nil {
		return state.Task{}, err
	}
	s.publishTaskUpdate(created)
	return created, nil
}

// composeAgentTask is every check an agent's task or schedule template passes
// before it is written, so create_task and create_schedule cannot accept
// different targets (FS-16.R56, INV §2).
func (s *Server) composeAgentTask(req messaging.AgentTaskRequest) (state.Task, error) {
	task := state.Task{
		Project: req.Project, DisplayName: strings.TrimSpace(req.DisplayName),
		Instruction:   strings.TrimSpace(req.Instruction),
		Arms:          req.Arms,
		CreatedByKind: "agent", CreatedByAgentID: req.CreatorAgentID,
		CreatedByGeneration: req.CreatorGeneration,
	}
	if task.DisplayName == "" || utf8.RuneCountInString(task.DisplayName) > maxTaskNameRunes {
		return state.Task{}, &messaging.ToolError{Code: "validation", Message: "display_name is required and bounded"}
	}
	if task.Instruction == "" || utf8.RuneCountInString(task.Instruction) > maxTaskInstructionRunes {
		return state.Task{}, &messaging.ToolError{Code: "validation", Message: "instruction is required and bounded"}
	}
	timeArm, ae := startTimeArm(req.StartAt, req.RunOnlyOnTime)
	if ae != nil {
		return state.Task{}, &messaging.ToolError{Code: "validation", Message: ae.Message}
	}
	if timeArm != nil {
		task.Arms = append(append([]state.TaskArm{}, task.Arms...), *timeArm)
	}
	if ae := validateTaskArmSet(task.Arms); ae != nil {
		return state.Task{}, &messaging.ToolError{Code: "validation", Message: ae.Message}
	}
	if req.TargetAgentID != "" {
		agent, err := s.stateStore.ReadAgent(req.TargetAgentID)
		if err != nil {
			return state.Task{}, &messaging.ToolError{Code: "target_ineligible", Message: "that agent cannot be assigned work"}
		}
		if agent.Project != req.Project || agent.Interface != "chat" || agent.Archived {
			return state.Task{}, &messaging.ToolError{Code: "target_ineligible", Message: "that agent cannot be assigned work"}
		}
		if ae := rejectLiveSettingsOnExistingTarget(req.Effort, req.Fast); ae != nil {
			return state.Task{}, &messaging.ToolError{Code: "validation", Message: ae.Message}
		}
		if strings.TrimSpace(req.Group) != "" {
			return state.Task{}, &messaging.ToolError{Code: "validation", Message: "group applies only to a newly launched agent"}
		}
		task.TargetKind, task.TargetAgentID = state.TargetAgent, agent.AgentID
	} else {
		role := strings.TrimSpace(req.Role)
		if role == "" {
			return state.Task{}, &messaging.ToolError{Code: "validation", Message: "name a target agent or a role to launch"}
		}
		if _, err := s.configStore.ReadRole(role); err != nil {
			return state.Task{}, &messaging.ToolError{Code: "validation", Message: "unknown role: " + role}
		}
		if ae := s.validateTaskLaunchSpec(req.Backend, req.Model, req.Effort, req.Fast); ae != nil {
			return state.Task{}, taskSpecToolError(ae)
		}
		task.TargetKind, task.Role, task.Backend, task.Model = state.TargetLaunch, role, req.Backend, req.Model
		group, ae := normalizeGroup(req.Group)
		if ae != nil {
			return state.Task{}, &messaging.ToolError{Code: "validation", Message: ae.Message}
		}
		task.Effort = req.Effort
		task.Fast = req.Fast
		task.Group = group
	}
	if len(req.Attachments) > maxTaskAttachments {
		return state.Task{}, &messaging.ToolError{Code: "validation", Message: "too many attachments"}
	}
	for _, attachment := range req.Attachments {
		if utf8.RuneCountInString(attachment.Label) > contextref.MaxLabelRunes || utf8.RuneCountInString(attachment.Description) > contextref.MaxDescriptionRunes || strings.TrimSpace(attachment.ContextRefID) == "" {
			return state.Task{}, &messaging.ToolError{Code: "validation", Message: "task attachment is invalid"}
		}
	}
	// Attaching is not a way to reach context: a caller may only attach what it
	// can already read, and the attachment grants the assignee a work-derived
	// route rather than synthesizing a direct grant (TS-05.R17, FS-16.R10).
	for _, attachment := range req.Attachments {
		authorized, err := s.stateStore.ContextReadAuthorized(attachment.ContextRefID, req.CreatorAgentID)
		if err != nil {
			return state.Task{}, err
		}
		if !authorized {
			return state.Task{}, &messaging.ToolError{
				Code: "validation", Message: "you cannot read " + attachment.ContextRefID,
			}
		}
	}
	return task, nil
}

// ReportAgentTaskResult records the caller's result for its own assignment. This
// plane decides whether that assignment is a pipeline stage, because it is the
// plane that owns runs; `internal/messaging` keeps identity and tool shape
// (TS-09.R40, INV §2).
//
// State acceptance stays one atomic transaction. What happens after the commit
// belongs here: an accepted stage result moved its run, and a boundary that
// leaves derived state behind must republish it, or every client keeps showing
// the pre-report run until something else happens to publish (TS-09.R17,
// INV §1). The reported task itself is republished on both branches, so an open
// Tasks view leaves its running row (TS-10.R11).
func (s *Server) ReportAgentTaskResult(req messaging.AgentTaskResultRequest) (state.Task, error) {
	var task state.Task
	var err error
	if req.StrictReports {
		task, err = s.stateStore.TaskForAgentExecution(req.AgentID, req.Generation, req.ExecutionHandle)
	} else {
		task, err = s.stateStore.AssignedTask(req.AgentID)
	}
	if errors.Is(err, state.ErrNotFound) {
		return state.Task{}, &messaging.ToolError{Code: "not_assigned", Message: "You have no assigned task to report on."}
	}
	if err != nil {
		return state.Task{}, err
	}
	stage, stageErr := s.stateStore.ReadPipelineStageTaskByTask(task.TaskID)
	if errors.Is(stageErr, state.ErrNotFound) {
		if req.Result.Decision != nil {
			return state.Task{}, &messaging.ToolError{Code: "validation", Message: "pipeline_decision applies only to a pipeline stage assignment; report this task without it."}
		}
		var finished state.Task
		if req.StrictReports {
			err = s.registry.Chat().WithTaskReportTurn(req.AgentID, req.Generation, req.ExecutionTurn, func() error {
				var recordErr error
				finished, recordErr = s.stateStore.RecordBoundAgentTaskResult(task.TaskID, req.AgentID, req.Generation, req.ExecutionHandle, req.ExecutionTurn, req.Result)
				return recordErr
			})
			if errors.Is(err, runtime.ErrTaskReportTurn) {
				return state.Task{}, &messaging.ToolError{Code: "stale_assignment", Message: "Report with the execution_handle and execution_turn from the inline assignment that owns this turn."}
			}
		} else {
			finished, err = s.stateStore.RecordAgentTaskResult(task.TaskID, req.AgentID, req.Generation, req.ExecutionHandle, req.Result)
		}
		if err != nil {
			return state.Task{}, err
		}
		s.publishTaskUpdate(finished)
		return finished, nil
	}
	if stageErr != nil {
		return state.Task{}, stageErr
	}
	run, err := s.stateStore.ReadPipelineRun(stage.RunID)
	if err != nil {
		return state.Task{}, err
	}
	updated, err := s.stateStore.AcceptPipelineStageTaskResult(task.TaskID, req.AgentID, req.Generation, req.ExecutionHandle, run.Revision, req.Result)
	if err != nil {
		code := "internal"
		var refusal *state.StageResultRefusal
		var decision *state.DecisionError
		switch {
		case errors.As(err, &refusal):
			code = refusal.Code
			err = &messaging.ToolError{Code: code, Message: refusal.Message}
		case errors.As(err, &decision):
			code = "invalid_decision"
		case errors.Is(err, state.ErrThinkTankOutputRefused):
			code = "validation"
			err = &messaging.ToolError{Code: code, Message: strings.TrimPrefix(err.Error(), state.ErrThinkTankOutputRefused.Error()+": ")}
		case errors.Is(err, state.ErrInvalidOutcome):
			code = "invalid_outcome"
		case errors.Is(err, state.ErrInvalidReportFields):
			code = "validation"
		case errors.Is(err, state.ErrNotFound):
			code = "task_not_found"
		}
		s.log.Warn("pipeline stage task result refused", "run_id", run.RunID, "task_id", task.TaskID,
			"agent_id", req.AgentID, "generation", req.Generation, "code", code)
		return state.Task{}, err
	}
	s.publishPipelineRun(updated)
	finished, err := s.stateStore.ReadTask(task.TaskID)
	if err != nil {
		return state.Task{}, err
	}
	s.publishTaskUpdate(finished)
	return finished, nil
}

// CancelAgentTask cancels a task the calling agent created. Authority is the
// durably recorded creator id, so a stopped-and-resumed agent keeps it, and a
// task it did not create is refused with the same answer an unknown task gets:
// a caller must not be able to probe for work it does not own (FS-16.R24,
// TS-05.R14, R17).
func (s *Server) CancelAgentTask(taskID, creatorAgentID string) (state.Task, error) {
	unlock := s.lockTaskStart(taskID)
	if _, err := s.agentOwnedTask(taskID, creatorAgentID); err != nil {
		unlock()
		return state.Task{}, err
	}
	task, err := s.stateStore.CancelTask(taskID)
	if err != nil {
		unlock()
		return state.Task{}, err
	}
	unlock()
	s.finishInterruptedRelease(context.Background(), task)
	s.evaluateTaskResult(task.TaskID)
	s.publishTaskUpdate(task)
	return s.rereadTask(task), nil
}

// ListAgentTasks returns only the caller's own work. The project is derived
// from the durable agent record, never accepted from an MCP argument.
func (s *Server) ListAgentTasks(creatorAgentID string, limit int) ([]state.Task, error) {
	creator, err := s.stateStore.ReadAgent(creatorAgentID)
	if err != nil {
		return nil, err
	}
	return s.stateStore.ListTasksCreatedBy(creator.Project, creatorAgentID, limit)
}

// agentOwnedTask keeps unknown and unauthorized task ids indistinguishable on
// every agent-scoped control operation.
//
// Authority is either immutable creation provenance or the live standing-owner
// binding of the pipeline run that owns this task. The second is not a
// convenience: a dedicated coordinator is created by the host and a replacement
// standing owner inherits retained work it never created, so a creator-only test
// refuses the owner the exact delegation workflow its stage requires of it
// (TS-09.R37/R39/R41/R49, FS-14.R73).
func (s *Server) agentOwnedTask(taskID, callerAgentID string) (state.Task, error) {
	task, err := s.stateStore.ReadTask(taskID)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return state.Task{}, &messaging.ToolError{Code: "task_not_found", Message: "No such task."}
		}
		return state.Task{}, err
	}
	if task.CreatedByKind == "agent" && task.CreatedByAgentID == callerAgentID {
		return task, nil
	}
	managed, err := s.stateStore.AgentManagesPipelineWork(callerAgentID, taskID)
	if err != nil {
		return state.Task{}, err
	}
	if !managed {
		return state.Task{}, &messaging.ToolError{Code: "task_not_found", Message: "No such task."}
	}
	return task, nil
}

func (s *Server) ReadAgentTask(taskID, creatorAgentID string) (state.Task, error) {
	return s.agentOwnedTask(taskID, creatorAgentID)
}

func (s *Server) RetryAgentTask(taskID, creatorAgentID string) (state.Task, error) {
	existing, err := s.agentOwnedTask(taskID, creatorAgentID)
	if err != nil {
		return state.Task{}, err
	}
	if ae := s.retryAssigneeGate(existing); ae != nil {
		return state.Task{}, &messaging.ToolError{Code: "target_ineligible", Message: ae.Message}
	}
	task, err := s.stateStore.RetryTask(taskID)
	if err != nil {
		return state.Task{}, err
	}
	s.publishTaskUpdate(task)
	return task, nil
}

func (s *Server) RearmAgentTask(taskID, creatorAgentID string, arms []state.TaskArm) (state.Task, error) {
	if _, err := s.agentOwnedTask(taskID, creatorAgentID); err != nil {
		return state.Task{}, err
	}
	task, err := s.stateStore.RearmTask(taskID, arms)
	if err != nil {
		return state.Task{}, err
	}
	s.publishTaskUpdate(task)
	return task, nil
}
