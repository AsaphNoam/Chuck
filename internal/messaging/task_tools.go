package messaging

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// --- get_assigned_task (FS-16.R11, TS-10.R13) ---

// outAttachment is one attached context reference as the assignee sees it: the
// canonical id it can read plus this task's own presentation for it. It carries
// no content and no grant (FS-16.R10).
type outAttachment struct {
	ContextRefID string `json:"context_ref_id"`
	Label        string `json:"label,omitempty"`
	Description  string `json:"description,omitempty"`
}

// handleGetAssignedTask answers the caller's own assignment. The caller is the
// session token's agent, never a tool argument, and the query is by assignment,
// so there is no task id to name and no other agent's work to reach (TS-05.R14).
func (s *Server) handleGetAssignedTask(_ context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
	identity, ok := s.caller(req)
	if !ok {
		return sessionUnknown()
	}
	task, err := s.store.AssignedTask(identity.AgentID)
	if errors.Is(err, state.ErrNotFound) {
		// Not an error: an agent may be asked and honestly have nothing assigned.
		return jsonResult(map[string]any{"ok": true, "assigned": false})
	}
	if err != nil {
		s.log.Debug("read assigned task failed", "agent", identity.AgentID, "err", err)
		return errResult(map[string]any{
			"ok": false, "error": "internal", "message": "Could not read your assignment.",
		})
	}
	if identity.StrictReports && (task.AssignedGeneration != identity.Generation || task.State != state.TaskRunning ||
		task.ExecutionHandle == "" || task.ExecutionTurn == "" || task.PendingRelease || task.PendingYield) {
		return jsonResult(map[string]any{"ok": true, "assigned": false})
	}
	response, err := s.AssignmentContext(task)
	if err != nil {
		s.log.Debug("read assignment context failed", "task", task.TaskID, "err", err)
		return errResult(map[string]any{
			"ok": false, "error": "internal", "message": "Could not read your assignment.",
		})
	}
	response["ok"] = true
	response["assigned"] = true
	response["instruction"] = task.Instruction
	response["state"] = task.State
	if identity.StrictReports {
		response["execution_turn"] = task.ExecutionTurn
		if _, stage := response["pipeline"]; !stage {
			response["report_contract"] = OriginatingReportContract
		}
	}
	return jsonResult(response)
}

// AssignmentContext is the one assignment projection: the explicit lookup above
// and the inline assignment a task turn carries both read it, so neither can
// drift on attachments, wait changes or pipeline facts (FS-16.R60, TS-10.R63,
// INV §2). It holds no instruction; each caller places that itself.
func (s *Server) AssignmentContext(task state.Task) (map[string]any, error) {
	attachments, err := s.store.ListTaskAttachments(task.TaskID)
	if err != nil {
		return nil, fmt.Errorf("list task attachments: %w", err)
	}
	out := make([]outAttachment, 0, len(attachments))
	for _, a := range attachments {
		out = append(out, outAttachment{
			ContextRefID: a.ContextRefID, Label: a.Label, Description: a.Description,
		})
	}
	// The watched work behind a wait continuation. It is keyed by the
	// assignment, so no other agent's watches are reachable (TS-10.R29/R53).
	observed, err := s.store.TaskContinuationContext(task.TaskID)
	if err != nil {
		return nil, fmt.Errorf("read continuation context: %w", err)
	}
	projection := map[string]any{
		"observed_changes": observed,
		"task_id":          task.TaskID,
		"display_name":     task.DisplayName,
		"execution_handle": task.ExecutionHandle,
		"attachments":      out,
	}
	// A pipeline stage assignment also gets the current code-owned contract,
	// separate from its historical instruction text (TS-09.R71).
	if pipeline, err := s.store.PipelineAssignmentContext(task.TaskID); err == nil {
		projection["pipeline"] = pipeline
		projection["pipeline_contract"] = PipelineDecisionContract
	} else if !errors.Is(err, state.ErrNotFound) {
		return nil, fmt.Errorf("read pipeline assignment context: %w", err)
	}
	return projection, nil
}

// PipelineDecisionContract is how a run owner ends a stage visit. It is
// code-owned so a live assignment created under older instructions still
// finishes under the current contract (FS-14.R97–R99, TS-09.R66/R71).
const PipelineDecisionContract = "You own this pipeline run's goal. pipeline.steps is the usual plan, not a fixed script. " +
	"End this step with report_task_result and, when useful, pipeline_decision: " +
	"{action:\"next\", stage_id, reason} runs any listed step next — the usual next step, a repeat, a revisit (for example Fix after Review found defects, then Review again) — and omitting the decision on success takes the usual next step; " +
	"{action:\"complete\", reason, required_checks} ends the run successfully and is required at the plan's end; required_checks maps every step marked required (required_for_completion or approval_after_success) to its accepted successful task id, which may be this task; " +
	"{action:\"needs_input\", question, reason} pauses for a concrete question only the person can answer. " +
	"Skip a step only when it is unnecessary and say why. A failed or blocked report without a decision hands the evidence back to you for recovery; it does not end the run. " +
	"An ordinary message from the person is an instruction or correction, never approval of a permission request or checkpoint. A refused decision leaves this assignment open: correct it and report again."

// --- wait_for_tasks (FS-16.R30, TS-10.R27-R29) ---

type waitTaskObservation struct {
	TaskID        string `json:"task_id" jsonschema:"a readable task created by this assignee"`
	AfterRevision int    `json:"after_revision" jsonschema:"last task revision already observed"`
}

type waitForTasksArgs struct {
	ExecutionHandle string                `json:"execution_handle" jsonschema:"execution handle from your current assignment"`
	Tasks           []waitTaskObservation `json:"tasks" jsonschema:"one to 64 task revisions to watch"`
}

func (s *Server) handleWaitForTasks(_ context.Context, req *mcp.CallToolRequest, input waitForTasksArgs) (*mcp.CallToolResult, any, error) {
	identity, ok := s.caller(req)
	if !ok {
		return sessionUnknown()
	}
	observations := make([]state.TaskWaitObservation, 0, len(input.Tasks))
	for _, item := range input.Tasks {
		observations = append(observations, state.TaskWaitObservation{TaskID: item.TaskID, AfterRevision: item.AfterRevision})
	}
	s.mu.RLock()
	wait := s.registerTaskWait
	s.mu.RUnlock()
	if wait == nil {
		wait = s.store.WaitForTasks
	}
	changes, task, err := wait(identity.AgentID, identity.Generation, input.ExecutionHandle, observations)
	switch {
	case errors.Is(err, state.ErrTaskWaitConflict):
		return errResult(map[string]any{"ok": false, "error": "wait_conflict", "message": "The assignment or execution handle is stale, the wait set is invalid, or it includes this task."})
	case errors.Is(err, state.ErrTaskWaitScope), errors.Is(err, state.ErrNotFound):
		return errResult(map[string]any{"ok": false, "error": "not_found", "message": "One or more watched tasks are unavailable to this assignment."})
	case err != nil:
		s.log.Debug("register task wait failed", "agent", identity.AgentID, "err", err)
		return errResult(map[string]any{"ok": false, "error": "internal", "message": "Could not register the task wait."})
	}
	return jsonResult(map[string]any{"ok": true, "yielding": task.PendingYield, "changes": changes, "wait_version": task.WaitVersion})
}

// --- report_task_result (FS-16.R3, R20, TS-04.R29) ---

const OriginatingReportContract = "Include execution_handle and execution_turn from the inline assignment that started this turn in report_task_result. Keep that exact pair on the invocation through ordinary approval. If it is refused as stale, do not retry that result with a later assignment's values."

type reportTaskArgs struct {
	Outcome string            `json:"outcome" jsonschema:"success, failure, or blocked"`
	Summary string            `json:"summary" jsonschema:"bounded human-readable result summary"`
	Details string            `json:"details,omitempty" jsonschema:"optional bounded result details"`
	Outputs map[string]string `json:"outputs,omitempty" jsonschema:"optional declared named outputs"`
	// ExecutionHandle names the execution this result belongs to. A pipeline
	// stage result requires it; an ordinary task result may omit it, and any
	// handle supplied must match the current execution (TS-09.R40, TS-10.R28).
	ExecutionHandle string `json:"execution_handle,omitempty" jsonschema:"execution handle from your current assignment; required for a pipeline stage result"`
	ExecutionTurn   string `json:"execution_turn,omitempty" jsonschema:"originating execution_turn from the inline assignment; required with execution_handle for qualified Antigravity ordinary reports"`
	// PipelineDecision is the run owner's judgment for a pipeline stage
	// result; ordinary task reports omit it (TS-09.R66).
	PipelineDecision *pipelineDecisionArgs `json:"pipeline_decision,omitempty" jsonschema:"pipeline stage results only: what the run does next. Omit on success to take the usual next step; the plan's last step requires action complete"`
}

type pipelineDecisionArgs struct {
	Action         string            `json:"action" jsonschema:"next (run a listed step, including a repeat or revisit), complete (the goal is met), or needs_input (ask the person a question)"`
	StageID        string            `json:"stage_id,omitempty" jsonschema:"next only: a step id from your assignment's pipeline.steps"`
	Reason         string            `json:"reason" jsonschema:"why this is the right next step"`
	Question       string            `json:"question,omitempty" jsonschema:"needs_input only: the concrete question the person must answer"`
	RequiredChecks map[string]string `json:"required_checks,omitempty" jsonschema:"complete only: for every required step, the id of its accepted successful task (this task for the current step)"`
}

// handleReportTaskResult records the caller's own result for its own assignment.
// There is no task id argument and no reporter argument: both are the session
// token's, so no caller can report for work it does not hold (TS-05.R14).
//
// Deciding whether this assignment is a pipeline stage — and publishing what an
// accepted stage result did to its run — belongs to the control plane that owns
// runs, not to this tool surface. This package keeps identity and tool shape
// (TS-09.R40, INV §1/§2).
func (s *Server) handleReportTaskResult(_ context.Context, req *mcp.CallToolRequest, input reportTaskArgs) (*mcp.CallToolResult, any, error) {
	identity, ok := s.caller(req)
	if !ok {
		return sessionUnknown()
	}
	control := s.taskControl()
	if control == nil {
		return errResult(map[string]any{"ok": false, "error": "internal", "message": "Task control plane is unavailable."})
	}
	var decision *state.PipelineDecision
	if d := input.PipelineDecision; d != nil {
		decision = &state.PipelineDecision{Action: d.Action, StageID: d.StageID, Reason: d.Reason, Question: d.Question, RequiredChecks: d.RequiredChecks}
	}
	finished, err := control.ReportAgentTaskResult(AgentTaskResultRequest{
		AgentID: identity.AgentID, Generation: identity.Generation,
		ExecutionHandle: strings.TrimSpace(input.ExecutionHandle),
		ExecutionTurn:   input.ExecutionTurn, StrictReports: identity.StrictReports,
		Result: state.TaskResult{
			Outcome: input.Outcome, Summary: input.Summary,
			Details: input.Details, Outputs: input.Outputs, Decision: decision,
		},
	})
	var toolErr *ToolError
	if errors.As(err, &toolErr) {
		return errResult(map[string]any{"ok": false, "error": toolErr.Code, "message": toolErr.Message})
	}
	// A refused decision leaves the assignment actionable; the message names
	// the correction (TS-09.R68).
	var decisionErr *state.DecisionError
	if errors.As(err, &decisionErr) {
		return errResult(map[string]any{"ok": false, "error": "invalid_decision", "message": decisionErr.Message})
	}
	switch {
	case errors.Is(err, state.ErrInvalidOutcome):
		return errResult(map[string]any{
			"ok": false, "error": "invalid_outcome",
			"message": "outcome must be success, failure, or blocked.",
		})
	case errors.Is(err, state.ErrInvalidReportFields):
		return errResult(map[string]any{
			"ok": false, "error": "validation",
			"message": "A summary is required and report fields must fit their documented limits.",
		})
	case errors.Is(err, state.ErrTaskNotAssigned):
		return errResult(map[string]any{
			"ok": false, "error": "not_assigned",
			"message": "This assignment belongs to another agent or to an earlier session.",
		})
	case errors.Is(err, state.ErrWorkResultRecorded), errors.Is(err, state.ErrTaskNotReportable):
		return errResult(map[string]any{
			"ok": false, "error": "already_reported",
			"message": "This task already has a recorded result.",
		})
	case errors.Is(err, state.ErrNotFound):
		return errResult(map[string]any{
			"ok": false, "error": "task_not_found", "message": "No such task.",
		})
	case err != nil:
		s.log.Debug("record task result failed", "agent", identity.AgentID, "err", err)
		return errResult(map[string]any{"ok": false, "error": "internal", "message": "Could not record your result."})
	}
	// The runtime claim is released and the agent stopped at this turn's end, not
	// here: stopping now would cut off the response this call is returning
	// (TS-10.R19).
	s.taskResultRecorded(finished.TaskID)
	return jsonResult(map[string]any{
		"ok": true, "task_id": finished.TaskID, "outcome": finished.Outcome, "state": finished.State,
	})
}

// --- create_task and cancel_task (FS-16.R12, R24, TS-04.R29) ---

// ToolError is a refusal carrying one of the stable outcome codes the task tools
// return. The control plane raises it so the code is decided by whoever knows
// why the refusal happened, not re-derived here from a message.
type ToolError struct {
	Code    string
	Message string
}

func (e *ToolError) Error() string { return e.Message }

// AgentTaskRequest is one agent-created task after identity and target
// resolution. Every field the caller may not decide — the creator, its
// generation, the project — is filled here from the session, never from an
// argument (TS-05.R17, FS-16.R24).
type AgentTaskRequest struct {
	CreatorAgentID    string
	CreatorGeneration string
	Project           string
	DisplayName       string
	Instruction       string
	// TargetAgentID is the resolved existing agent, or empty for a launch target.
	TargetAgentID string
	Role          string
	Backend       string
	Model         string
	Effort        string
	Fast          bool
	Group         string
	Arms          []state.TaskArm
	Attachments   []state.TaskAttachment
	// StartAt and RunOnlyOnTime are the unparsed one-time start; the control
	// plane resolves them exactly as its HTTP surface does (TS-10.R56).
	StartAt       string
	RunOnlyOnTime *bool
}

// AgentTaskResultRequest is one agent-reported result after identity
// resolution. The reporter and its generation are the session token's, never
// arguments; the execution handle is the caller's and is matched durably.
type AgentTaskResultRequest struct {
	AgentID         string
	Generation      string
	ExecutionHandle string
	ExecutionTurn   string
	StrictReports   bool
	Result          state.TaskResult
}

// TaskControl is the control plane behind the agent-facing task tools. This
// package owns identity, resolution, and tool shape; validating a target and
// committing the record stay with the plane that owns them.
type TaskControl interface {
	CreateAgentTask(req AgentTaskRequest) (state.Task, error)
	ReportAgentTaskResult(req AgentTaskResultRequest) (state.Task, error)
	CancelAgentTask(taskID, creatorAgentID string) (state.Task, error)
	ListAgentTasks(creatorAgentID string, limit int) ([]state.Task, error)
	ReadAgentTask(taskID, creatorAgentID string) (state.Task, error)
	RetryAgentTask(taskID, creatorAgentID string) (state.Task, error)
	RearmAgentTask(taskID, creatorAgentID string, arms []state.TaskArm) (state.Task, error)
	CreateAgentSchedule(req AgentScheduleRequest) (state.TaskSchedule, error)
	PauseAgentSchedule(scheduleID, creatorAgentID string) (state.TaskSchedule, error)
	ResumeAgentSchedule(scheduleID, creatorAgentID string) (state.TaskSchedule, error)
	DeleteAgentSchedule(scheduleID, creatorAgentID string) error
}

// TaskWaitRegistration records the authenticated assignment's watch and yield.
type TaskWaitRegistration func(agentID, generation, executionHandle string, observations []state.TaskWaitObservation) ([]state.TaskWaitChange, state.Task, error)

func (s *Server) SetTaskWaitRegistration(register TaskWaitRegistration) {
	s.mu.Lock()
	s.registerTaskWait = register
	s.mu.Unlock()
}

// SetTaskControl wires the task tools to the control plane.
func (s *Server) SetTaskControl(control TaskControl) {
	s.mu.Lock()
	s.tasks = control
	s.mu.Unlock()
}

func (s *Server) taskControl() TaskControl {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tasks
}

type createTaskArgs struct {
	DisplayName string `json:"display_name" jsonschema:"short name for the work"`
	Instruction string `json:"instruction" jsonschema:"what the assigned agent should do"`
	// To is the same friendly recipient selector a message uses: role@project, an
	// agent name, or an agent_id. Omit it to have Chuck launch a new agent.
	To      string           `json:"to,omitempty" jsonschema:"existing agent to assign: role@project, name, or agent_id; omit to launch a new agent"`
	Role    string           `json:"role,omitempty" jsonschema:"role for a new agent when no target is named"`
	Backend string           `json:"backend,omitempty" jsonschema:"optional backend for a new agent"`
	Model   string           `json:"model,omitempty" jsonschema:"optional model for a new agent"`
	Effort  string           `json:"effort,omitempty" jsonschema:"optional reasoning effort for a new agent; must be a level the chosen model declares"`
	Fast    bool             `json:"fast,omitempty" jsonschema:"request fast mode for a new agent; the chosen model must declare it"`
	Group   string           `json:"group,omitempty" jsonschema:"optional project dashboard group for a new agent; a new label creates the group; at most 256 characters"`
	Arms    []createArmInput `json:"arms,omitempty" jsonschema:"prerequisites that must all be satisfied before this starts"`
	// Attachments are context_ref_ids you can already read; the assignee reads
	// them through its own assignment, not through a share to it.
	Attachments []createAttachmentInput `json:"attachments,omitempty" jsonschema:"context references to attach for the assignee"`
	StartAt     string                  `json:"start_at,omitempty" jsonschema:"optional start time: RFC 3339, or YYYY-MM-DDTHH:MM in the local time of the computer running Chuck; must be in the future"`
	// RunOnlyOnTime is a pointer so an omitted value keeps the default of true.
	RunOnlyOnTime *bool `json:"run_only_on_time,omitempty" jsonschema:"default true: if Chuck was off or asleep at start_at, park the task instead of starting it late"`
}

type createAttachmentInput struct {
	ContextRefID string `json:"context_ref_id" jsonschema:"a context_ref_id you can read"`
	Label        string `json:"label,omitempty" jsonschema:"short label for the assignee"`
	Description  string `json:"description,omitempty" jsonschema:"why this context matters to the work"`
}

type createArmInput struct {
	Kind               string   `json:"kind" jsonschema:"work_result or signal; use start_at for a start time"`
	SourceKind         string   `json:"source_kind,omitempty" jsonschema:"task or pipeline_run"`
	SourceID           string   `json:"source_id,omitempty" jsonschema:"the prerequisite task or pipeline run id"`
	SatisfyingOutcomes []string `json:"satisfying_outcomes,omitempty" jsonschema:"outcomes of the prerequisite that satisfy this arm"`
	SignalName         string   `json:"signal_name,omitempty" jsonschema:"project-scoped signal name to wait for"`
}

// handleCreateTask lets an agent cause work to start without a person in the
// loop, which is the point of expressing orchestration as control state rather
// than prose. The creator, its generation, and the project come from the session
// token; the target is a friendly selector resolved server-side against durable
// identities, exactly as a message recipient is (FS-16.R12, R24).
func (s *Server) handleCreateTask(_ context.Context, req *mcp.CallToolRequest, input createTaskArgs) (*mcp.CallToolResult, any, error) {
	if _, ok := s.caller(req); !ok {
		return sessionUnknown()
	}
	control := s.taskControl()
	if control == nil {
		return errResult(map[string]any{"ok": false, "error": "internal", "message": "Task control plane is unavailable."})
	}
	request, refusal := s.agentTaskRequest(req, input)
	if refusal != nil {
		return refusal()
	}
	task, err := control.CreateAgentTask(request)
	if err != nil {
		return taskToolError(err)
	}
	return jsonResult(map[string]any{
		"ok": true, "task_id": task.TaskID, "state": task.State,
	})
}

// agentTaskRequest resolves the caller's identity and friendly target into the
// request create_task and create_schedule both send, so the two tools cannot
// resolve a selector differently (FS-16.R56, INV §2). A non-nil refusal is the
// tool result to return instead.
func (s *Server) agentTaskRequest(req *mcp.CallToolRequest, input createTaskArgs) (AgentTaskRequest, func() (*mcp.CallToolResult, any, error)) {
	identity, ok := s.caller(req)
	if !ok {
		return AgentTaskRequest{}, sessionUnknown
	}
	refuse := func(v map[string]any) func() (*mcp.CallToolResult, any, error) {
		return func() (*mcp.CallToolResult, any, error) { return errResult(v) }
	}
	unavailable := func(err error) func() (*mcp.CallToolResult, any, error) {
		return func() (*mcp.CallToolResult, any, error) { return storeUnavailable(err) }
	}
	creator, err := s.store.ReadAgent(identity.AgentID)
	if err != nil {
		return AgentTaskRequest{}, unavailable(err)
	}
	request := AgentTaskRequest{
		CreatorAgentID: creator.AgentID, CreatorGeneration: identity.Generation,
		Project: creator.Project, DisplayName: input.DisplayName, Instruction: input.Instruction,
		Role: input.Role, Backend: input.Backend, Model: input.Model, Effort: input.Effort, Fast: input.Fast,
		Group: input.Group,
	}
	if strings.TrimSpace(input.To) != "" {
		addressable, err := s.addressableAgents()
		if err != nil {
			return AgentTaskRequest{}, unavailable(err)
		}
		toID, candidates, err := state.ResolveRecipient(addressable, input.To)
		if err != nil {
			var ambiguous *state.AmbiguousError
			switch {
			case errors.As(err, &ambiguous):
				return AgentTaskRequest{}, refuse(map[string]any{"ok": false, "error": "ambiguous_recipient",
					"message":    fmt.Sprintf("Multiple agents match %q; name an agent_id.", input.To),
					"candidates": ambiguous.Candidates})
			case errors.Is(err, state.ErrRecipientNotFound):
				return AgentTaskRequest{}, refuse(map[string]any{"ok": false, "error": "recipient_not_found",
					"message":    fmt.Sprintf("No agent matches %q.", input.To),
					"candidates": candidates})
			default:
				return AgentTaskRequest{}, unavailable(err)
			}
		}
		request.TargetAgentID = toID
	}
	for _, arm := range input.Arms {
		request.Arms = append(request.Arms, state.TaskArm{
			Kind: arm.Kind, SourceKind: arm.SourceKind, SourceID: arm.SourceID,
			SatisfyingOutcomes: arm.SatisfyingOutcomes, SignalName: arm.SignalName,
		})
	}
	for _, attachment := range input.Attachments {
		request.Attachments = append(request.Attachments, state.TaskAttachment{
			ContextRefID: attachment.ContextRefID, Label: attachment.Label,
			Description: attachment.Description,
		})
	}
	request.StartAt, request.RunOnlyOnTime = input.StartAt, input.RunOnlyOnTime
	return request, nil
}

type cancelTaskArgs struct {
	TaskID string `json:"task_id" jsonschema:"the id of a task you created"`
}

// handleCancelTask cancels a task the caller created. Authority is the durably
// recorded creator id, so a stopped-and-resumed agent keeps it and a new
// generation is not a new principal; a task a person created can never be
// cancelled here (FS-16.R24, TS-10.R20).
func (s *Server) handleCancelTask(_ context.Context, req *mcp.CallToolRequest, input cancelTaskArgs) (*mcp.CallToolResult, any, error) {
	identity, ok := s.caller(req)
	if !ok {
		return sessionUnknown()
	}
	control := s.taskControl()
	if control == nil {
		return errResult(map[string]any{"ok": false, "error": "internal", "message": "Task control plane is unavailable."})
	}
	task, err := control.CancelAgentTask(input.TaskID, identity.AgentID)
	if err != nil {
		return taskToolError(err)
	}
	return jsonResult(map[string]any{
		"ok": true, "task_id": task.TaskID, "state": task.State, "outcome": task.Outcome,
	})
}

const (
	defaultTaskListLimit = 25
	maxTaskListLimit     = 100
)

type listTasksArgs struct {
	Limit int `json:"limit,omitempty" jsonschema:"maximum tasks to return; defaults to 25 and cannot exceed 100"`
}

func (s *Server) handleListTasks(_ context.Context, req *mcp.CallToolRequest, input listTasksArgs) (*mcp.CallToolResult, any, error) {
	identity, ok := s.caller(req)
	if !ok {
		return sessionUnknown()
	}
	limit := input.Limit
	if limit == 0 {
		limit = defaultTaskListLimit
	}
	if limit < 0 || limit > maxTaskListLimit {
		return errResult(map[string]any{"ok": false, "error": "validation", "message": "limit must be between 1 and 100."})
	}
	control := s.taskControl()
	if control == nil {
		return errResult(map[string]any{"ok": false, "error": "internal", "message": "Task control plane is unavailable."})
	}
	tasks, err := control.ListAgentTasks(identity.AgentID, limit)
	if err != nil {
		return taskToolError(err)
	}
	return jsonResult(map[string]any{"ok": true, "tasks": tasks})
}

type getTaskArgs struct {
	TaskID string `json:"task_id" jsonschema:"the id of a task you created"`
}

func (s *Server) handleGetTask(_ context.Context, req *mcp.CallToolRequest, input getTaskArgs) (*mcp.CallToolResult, any, error) {
	identity, ok := s.caller(req)
	if !ok {
		return sessionUnknown()
	}
	control := s.taskControl()
	if control == nil {
		return errResult(map[string]any{"ok": false, "error": "internal", "message": "Task control plane is unavailable."})
	}
	task, err := control.ReadAgentTask(input.TaskID, identity.AgentID)
	if err != nil {
		return taskToolError(err)
	}
	return jsonResult(map[string]any{"ok": true, "task": task})
}

type retryTaskArgs struct {
	TaskID string `json:"task_id" jsonschema:"the id of an eligible task you created"`
}

func (s *Server) handleRetryTask(_ context.Context, req *mcp.CallToolRequest, input retryTaskArgs) (*mcp.CallToolResult, any, error) {
	identity, ok := s.caller(req)
	if !ok {
		return sessionUnknown()
	}
	control := s.taskControl()
	if control == nil {
		return errResult(map[string]any{"ok": false, "error": "internal", "message": "Task control plane is unavailable."})
	}
	task, err := control.RetryAgentTask(input.TaskID, identity.AgentID)
	if err != nil {
		return taskToolError(err)
	}
	return jsonResult(map[string]any{"ok": true, "task": task})
}

type rearmTaskArgs struct {
	TaskID string           `json:"task_id" jsonschema:"the id of a task you created"`
	Arms   []createArmInput `json:"arms" jsonschema:"replacement prerequisites; at most 32"`
}

func (s *Server) handleRearmTask(_ context.Context, req *mcp.CallToolRequest, input rearmTaskArgs) (*mcp.CallToolResult, any, error) {
	identity, ok := s.caller(req)
	if !ok {
		return sessionUnknown()
	}
	if len(input.Arms) > 32 {
		return errResult(map[string]any{"ok": false, "error": "validation", "message": "too many prerequisites"})
	}
	arms := make([]state.TaskArm, 0, len(input.Arms))
	for _, arm := range input.Arms {
		arms = append(arms, state.TaskArm{Kind: arm.Kind, SourceKind: arm.SourceKind, SourceID: arm.SourceID,
			SatisfyingOutcomes: arm.SatisfyingOutcomes, SignalName: arm.SignalName})
	}
	control := s.taskControl()
	if control == nil {
		return errResult(map[string]any{"ok": false, "error": "internal", "message": "Task control plane is unavailable."})
	}
	task, err := control.RearmAgentTask(input.TaskID, identity.AgentID, arms)
	if err != nil {
		return taskToolError(err)
	}
	return jsonResult(map[string]any{"ok": true, "task": task})
}

// taskToolError maps the control plane's refusals onto stable outcome codes. An
// unauthorized task and an unknown one are deliberately indistinguishable, so a
// caller cannot probe for tasks it does not own (TS-05.R14).
func taskToolError(err error) (*mcp.CallToolResult, any, error) {
	var toolErr *ToolError
	if errors.As(err, &toolErr) {
		return errResult(map[string]any{"ok": false, "error": toolErr.Code, "message": toolErr.Message})
	}
	switch {
	case errors.Is(err, state.ErrTaskCycle):
		return errResult(map[string]any{"ok": false, "error": "dependency_cycle",
			"message": "These prerequisites would make the task graph cyclic."})
	case errors.Is(err, state.ErrTaskArmSource), errors.Is(err, state.ErrTaskStartTime):
		return errResult(map[string]any{"ok": false, "error": "validation", "message": err.Error()})
	case errors.Is(err, state.ErrTaskNotAssigned):
		return errResult(map[string]any{"ok": false, "error": "validation", "message": "You cannot read that context reference."})
	case errors.Is(err, state.ErrNotFound):
		return errResult(map[string]any{"ok": false, "error": "task_not_found", "message": "No such task."})
	case errors.Is(err, state.ErrTaskNotReportable):
		return errResult(map[string]any{"ok": false, "error": "invalid_state",
			"message": "This task cannot be cancelled in its current state."})
	}
	return errResult(map[string]any{"ok": false, "error": "internal", "message": "The task could not be recorded."})
}
