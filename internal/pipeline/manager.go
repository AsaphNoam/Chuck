package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const (
	maxReconcileSteps = 16
	// reconcileBatch bounds periodic recovery work. The task dispatcher owns the
	// timer; a durable pending action remains the retry owner between passes.
	reconcileBatch = 8
	// cleanupPageSize bounds one keyset page of cleanup members. A run's lineage
	// is unbounded, so cleanup pages it rather than loading it whole (INV §16).
	cleanupPageSize = 32
)

type Manager struct {
	store     *state.Store
	templates *TemplateStore
	lifecycle Lifecycle
	publisher Publisher

	locksMu            sync.Mutex
	locks              map[string]*runLock
	attentionMu        sync.Mutex
	pendingPermissions map[string]map[string]pendingPermission
}

// runLock is one run's control mutex plus the count of holders and waiters that
// keeps it in the map.
type runLock struct {
	mu   sync.Mutex
	refs int
}

// pendingPermission is one held permission request or agent question. Questions
// are keyed apart from tool calls so the two id spaces cannot collide.
type pendingPermission struct {
	agentID, generation, toolCallID string
	question                        bool
}

// Run attention reasons for a held gate. A permission takes precedence over a
// question (FS-03.R128).
const (
	reasonAwaitingPermission = "awaiting permission approval"
	reasonAgentQuestion      = "has a question"
)

func NewManager(store *state.Store, templates *TemplateStore, lifecycle Lifecycle, publisher Publisher) *Manager {
	return &Manager{store: store, templates: templates, lifecycle: lifecycle, publisher: publisher, locks: map[string]*runLock{}, pendingPermissions: map[string]map[string]pendingPermission{}}
}

func (m *Manager) Start(ctx context.Context, request StartRequest) (RunDetail, bool, error) {
	requestHash, err := startRequestHash(request)
	if err != nil {
		return RunDetail{}, false, err
	}
	if detail, found, err := m.LookupStart(request); err != nil || found {
		return detail, found, err
	}
	release, err := m.acquireProjectStart(ctx, request.Project)
	if err != nil {
		return RunDetail{}, false, err
	}
	defer release()
	workspaceID, err := m.store.NewPipelineWorkspaceID()
	if err != nil {
		return RunDetail{}, false, err
	}
	record, workspace, startErr := m.validateStart(ctx, &request, workspaceID)
	if startErr != nil {
		return RunDetail{}, false, startErr
	}
	runID, err := m.store.NewPipelineRunID()
	if err != nil {
		return RunDetail{}, false, err
	}
	taskID, err := m.store.NewTaskID()
	if err != nil {
		return RunDetail{}, false, err
	}
	templateJSON, _ := json.Marshal(record.Template)
	inputsJSON, _ := json.Marshal(request.Inputs)
	assignmentsJSON, _ := json.Marshal(request.Assignments)
	now := time.Now().UTC()
	first := record.Template.Stages[0]
	run := state.PipelineRunRecord{
		RunID: runID, TemplateID: request.TemplateID, TemplateSnapshot: templateJSON,
		DisplayName: request.DisplayName, Project: request.Project, Goal: request.Goal,
		Inputs: inputsJSON, Assignments: assignmentsJSON, State: "queued", Revision: 1,
		PendingAction: "dispatch_stage_task", CurrentStageID: first.ID, CreatedAt: now, UpdatedAt: now,
	}
	values := make([]state.PipelineValueRecord, 0, len(request.Inputs))
	for name, value := range request.Inputs {
		values = append(values, state.PipelineValueRecord{RunID: runID, Name: name, Value: value, SourceKind: "run_input", UpdatedAt: now})
	}
	assignment := standingAssignment(request.Assignments, first.ID)
	coordinator, err := m.coordinatorTask(run.Project, run.Goal, taskID, first, request.Assignments[first.ID])
	if err != nil {
		return RunDetail{}, false, err
	}
	assignmentText, assignmentHash := renderAssignment(run, record.Template, first, values, assignmentContext{Coordinator: coordinatorContext(coordinator, first)})
	initial := state.CreatePipelineStageTaskParams{RunID: runID, ExpectedRevision: 1, StageIndex: 0, AttemptNumber: 1, StageID: first.ID, AssignmentDigest: assignmentHash, OutputValues: stageOutputValues(first), Coordinator: coordinator, Task: state.Task{TaskID: taskID, Project: request.Project, DisplayName: first.Title, Instruction: assignmentText, TargetKind: state.TargetLaunch, Role: record.Template.OrchestratorRole, Backend: assignment.Backend, Model: assignment.Model, Effort: assignment.Effort, Fast: assignment.Fast, Group: run.DisplayName, CreatedByKind: "pipeline"}}
	if StageCoordination(first) == CoordinationThinkTank {
		room, err := m.roomStage(ctx, run, first, values, 1, request.Assignments)
		if err != nil {
			return RunDetail{}, false, err
		}
		initial = roomStageParams(initial, run, first, room)
		run.State, run.PendingAction = "running", ""
	}
	if workspace != nil {
		workspace.WorkspaceID, workspace.RunName = workspaceID, run.DisplayName
		if workspace.SelectionDigest, err = Digest(request.Workspace); err != nil {
			return RunDetail{}, false, err
		}
	}
	created, replay, err := m.store.CreatePipelineRun(state.CreatePipelineRunParams{
		Run: run, RequestID: request.RequestID, RequestHash: requestHash, Values: values,
		InitialStageTask: &initial, Workspace: workspace,
	})
	if err != nil {
		if errors.Is(err, state.ErrPipelineRequestConflict) {
			return RunDetail{}, false, controlError("request_conflict", "request_id was already used with different content")
		}
		return RunDetail{}, false, err
	}
	// The run is durable, so the proposal that asked for it is no longer pending.
	// A proposal's request id is its own content-addressed id, so a manual start
	// simply matches no record (FS-14.R33, TS-09.R26).
	m.consumeProposal(request.RequestID)
	m.publish(created)
	detail, err := m.Detail(created.RunID)
	return detail, replay, err
}

// coordinatorTask composes the optional managed child for a dedicated stage. The
// child is told which standing stage task owns it and that its result is
// delivered upward rather than accepted as the stage result (TS-09.R39/R49).
// Its creator provenance stays `pipeline_coordinator`: the standing owner's
// authority over it is derived from the live stage binding, not rewritten
// creation history.
func (m *Manager) coordinatorTask(project, goal, standingTaskID string, stage Stage, assignment RuntimeAssignment) (*state.Task, error) {
	if stage.Coordination != "dedicated" {
		return nil, nil
	}
	id, err := m.store.NewTaskID()
	if err != nil {
		return nil, err
	}
	instruction := fmt.Sprintf("Coordinate pipeline stage %q. Run goal: %s\nStage objective: %s\nYou report upward to the standing stage owner, whose assignment is task %s; it may read, correct, watch and cancel your work. Create and manage durable child work, report your final result with report_task_result, and do not report the pipeline stage itself.", stage.Title, goal, stage.Objective, standingTaskID)
	return &state.Task{TaskID: id, Project: project, DisplayName: stage.Title + " coordinator", Instruction: instruction, TargetKind: state.TargetLaunch, Role: stage.DedicatedRole, Backend: assignment.Backend, Model: assignment.Model, Effort: assignment.Effort, Fast: assignment.Fast, CreatedByKind: "pipeline_coordinator"}, nil
}

// currentStageTask resolves the run's cursor through the one bounded accessor,
// reporting false when the run has no durable stage task yet. Every control path
// used to list every stage attempt and take the last, repeating the cursor
// definition and growing with the run (TS-09.R40, INV §2/§16).
func (m *Manager) currentStageTask(runID string) (state.PipelineStageTask, bool, error) {
	current, err := m.store.LatestPipelineStageTask(runID)
	if errors.Is(err, state.ErrNotFound) {
		return state.PipelineStageTask{}, false, nil
	}
	if err != nil {
		return state.PipelineStageTask{}, false, err
	}
	return current, true, nil
}

// priorStageResults reads the accepted results of this run's earlier stage
// tasks, oldest first, bounded by MaxPriorStageResults. A continuation or
// replacement may start a fresh conversation, so the assignment is the only
// place those findings and their authoritative named sources survive
// (TS-09.R39/R41).
func (m *Manager) priorStageResults(runID, excludeTaskID string) ([]stageResultSummary, error) {
	stages, err := m.store.ListPipelineStageTasks(runID)
	if err != nil {
		return nil, err
	}
	if len(stages) > MaxPriorStageResults {
		stages = stages[len(stages)-MaxPriorStageResults:]
	}
	out := make([]stageResultSummary, 0, len(stages))
	for _, stage := range stages {
		if stage.TaskID == excludeTaskID {
			continue
		}
		task, err := m.store.ReadTask(stage.TaskID)
		if err != nil {
			return nil, err
		}
		if task.Outcome == "" {
			continue
		}
		out = append(out, stageResultSummary{
			StageID: stage.StageID, Attempt: stage.AttemptNumber, Outcome: task.Outcome,
			Summary: task.OutcomeSummary, TaskID: task.TaskID, Outputs: task.Outputs,
		})
	}
	return out, nil
}

// coordinatorContext derives the bounded handoff the standing assignment carries
// for a managed child, or nil when the stage has none.
func coordinatorContext(coordinator *state.Task, stage Stage) *coordinatorHandoff {
	if coordinator == nil {
		return nil
	}
	return &coordinatorHandoff{TaskID: coordinator.TaskID, Role: stage.DedicatedRole, Objective: stage.Objective}
}

// OnStageTaskInterrupted projects an unexpected standing-owner exit onto the
// run without guessing an outcome. Retry remains an explicit operator action.
func (m *Manager) OnStageTaskInterrupted(taskID, attentionReason string) error {
	stage, err := m.store.ReadPipelineStageTaskByTask(taskID)
	if errors.Is(err, state.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	unlock := m.lockRun(stage.RunID)
	defer unlock()
	updated, ok, err := m.pauseInterruptedStage(stage.RunID, taskID, attentionReason)
	if ok {
		m.publish(updated)
		m.notify(updated, "needs_attention")
	}
	return err
}

// pauseInterruptedStage runs under the run lock. The dispatcher can bind a
// confirmed owner without that lock, so a revision conflict calls for a fresh
// decision. The dispatcher also retries any interruption left by a store error.
func (m *Manager) pauseInterruptedStage(runID, taskID, attention string) (state.PipelineRunRecord, bool, error) {
	for range 3 {
		run, err := m.store.ReadPipelineRun(runID)
		if err != nil || (run.State != "running" && run.State != "queued") {
			return run, false, err
		}
		visit, found, err := m.currentStageTask(runID)
		if err != nil || !found || visit.TaskID != taskID || visit.State != "open" {
			return run, false, err
		}
		task, err := m.store.ReadTask(taskID)
		if err != nil || task.State != state.TaskInterrupted {
			return run, false, err
		}
		updated, err := m.store.UpdatePipelineRunCAS(run.RunID, run.Revision, state.PipelineRunUpdate{
			State: "paused", CurrentStageID: visit.StageID, CurrentAgentID: visit.StandingAgentID,
			AttentionReason: attention,
		})
		if !errors.Is(err, state.ErrPipelineConflict) {
			return updated, err == nil, err
		}
	}
	return state.PipelineRunRecord{}, false, state.ErrPipelineConflict
}

// roomStage composes a think_tank stage's room: fresh same-project
// participants and judge from the frozen run slots, plus durable attributed
// stage context (FS-14.R82, TS-14.R19). Nothing launches here; the room engine
// launches the reserved identities after the stage transaction commits.
func (m *Manager) roomStage(ctx context.Context, run state.PipelineRunRecord, stage Stage, values []state.PipelineValueRecord, attempt int, assignments map[string]RuntimeAssignment) (*state.ThinkTankCreate, error) {
	if stage.ThinkTank == nil || len(stage.Outputs) != 1 {
		return nil, controlError("invalid_template", "think_tank stage "+stage.ID+" is not runnable")
	}
	stageContext, err := encodeStageContext(run, stage, values)
	if err != nil {
		return nil, err
	}
	compose := func(role, name string, assignment RuntimeAssignment) (string, error) {
		if m.lifecycle == nil {
			return "", controlError("unavailable", "room launches are unavailable")
		}
		return m.lifecycle.RoomLaunchConfig(ctx, StageExecution{
			RunID: run.RunID, RunName: run.DisplayName, StageID: stage.ID, StageTitle: stage.Title, Role: role,
			Project: run.Project, Backend: assignment.Backend, Model: assignment.Model, Effort: assignment.Effort,
			Fast: assignment.Fast, AgentName: name,
		})
	}
	create := &state.ThinkTankCreate{
		CommandID:     fmt.Sprintf("pipeline:%s:%s:%d", run.RunID, stage.ID, attempt),
		Title:         clipText(stage.Title, MaxTitleRunes),
		Goal:          fmt.Sprintf("Pipeline stage %q of run %q. The stage context carries the run goal, objective and inputs.", clipText(stage.Title, MaxTitleRunes), clipText(run.DisplayName, MaxTitleRunes)),
		OriginProject: run.Project, Openings: stage.ThinkTank.Openings, StageContext: stageContext,
	}
	participantTitle := clipText(strings.TrimSpace(stage.Title), 40)
	for i, p := range stage.ThinkTank.Participants {
		name := fmt.Sprintf("%s · %d", participantTitle, i+1)
		config, err := compose(p.Role, name, assignments[thinkTankParticipantKey(stage.ID, p.ID)])
		if err != nil {
			return nil, err
		}
		create.Members = append(create.Members, state.ThinkTankMember{AgentName: name, Project: run.Project, Cap: p.Limit, MayLeave: p.MayLeave, SetupConfig: config})
	}
	if create.JudgeConfig, err = compose(stage.ThinkTank.JudgeRole, clipText(stage.Title, 40)+" · judge", assignments[thinkTankJudgeKey(stage.ID)]); err != nil {
		return nil, err
	}
	return create, nil
}

// roomStageParams completes stage-task params for a room-backed stage: the
// task names Think Tank execution and carries no runtime (TS-10.R38).
func roomStageParams(p state.CreatePipelineStageTaskParams, run state.PipelineRunRecord, stage Stage, room *state.ThinkTankCreate) state.CreatePipelineStageTaskParams {
	instruction := fmt.Sprintf("Think Tank stage %q: fresh participants deliberate in a pipeline room and a fresh judge synthesizes. The judge's published synthesis becomes output %q.", stage.Title, stage.Outputs[0].Name)
	sum := sha256.Sum256([]byte(instruction + "\n" + room.StageContext))
	p.Task = state.Task{TaskID: p.Task.TaskID, Project: run.Project, DisplayName: stage.Title, Instruction: instruction, CreatedByKind: "pipeline"}
	p.AssignmentDigest, p.Coordinator, p.Room = hex.EncodeToString(sum[:]), nil, room
	p.OutputValues = stageOutputValues(stage)
	return p
}

// encodeStageContext captures the run goal, stage objective, bound inputs and
// the synthesis output contract, refusing rather than truncating oversized
// required context (TS-09.R56).
func encodeStageContext(run state.PipelineRunRecord, stage Stage, values []state.PipelineValueRecord) (string, error) {
	byName := map[string]string{}
	for _, v := range values {
		byName[v.Name] = v.Value
	}
	c := state.ThinkTankStageContext{
		RunID: run.RunID, RunName: run.DisplayName, StageID: stage.ID, StageTitle: stage.Title,
		Goal: run.Goal, Objective: stage.Objective, Inputs: []state.ThinkTankStageInput{},
	}
	for _, in := range stage.Inputs {
		c.Inputs = append(c.Inputs, state.ThinkTankStageInput{Name: in.Name, Value: byName[in.Value]})
	}
	if len(stage.Outputs) == 1 {
		c.Output = state.ThinkTankStageOutput{Name: stage.Outputs[0].Name, Description: stage.Outputs[0].Description, MaxRunes: MaxValueRunes}
	}
	encoded, err := state.EncodeThinkTankStageContext(c)
	if err != nil {
		return "", validationError("stage context is too large", []Diagnostic{{Field: "stages." + stage.ID + ".context", Code: "too_large",
			Message: fmt.Sprintf("the goal, objective and inputs for this Think Tank stage exceed %d bytes", state.ThinkTankMaxStageContextBytes)}})
	}
	return encoded, nil
}

// frozenAssignments decodes the run's complete frozen assignment map,
// including the room slots RunDetail exposes separately.
func frozenAssignments(run state.PipelineRunRecord) map[string]RuntimeAssignment {
	out := map[string]RuntimeAssignment{}
	_ = json.Unmarshal(run.Assignments, &out)
	return out
}

// lastStandingAgent is the run's standing owner from its most recent ordinary
// stage, so ordinary stages after a room stage reuse it (TS-09.R52).
func (m *Manager) lastStandingAgent(runID string) (string, error) {
	stages, err := m.store.ListPipelineStageTasks(runID)
	if err != nil {
		return "", err
	}
	for i := len(stages) - 1; i >= 0; i-- {
		if stages[i].StandingAgentID != "" {
			return stages[i].StandingAgentID, nil
		}
	}
	return "", nil
}

func stageOutputValues(stage Stage) map[string]string {
	out := make(map[string]string, len(stage.Outputs))
	for _, output := range stage.Outputs {
		out[output.Name] = output.Value
	}
	return out
}

// standingAssignment accepts the temporary stage-keyed HTTP shape while v2
// callers move to the explicit standing key. The standing owner is the only
// stage executor; dedicated coordinators are child-task configuration.
func standingAssignment(assignments map[string]RuntimeAssignment, firstStageID string) RuntimeAssignment {
	if a, ok := assignments["standing"]; ok {
		return a
	}
	return assignments[firstStageID]
}

func startRequestHash(request StartRequest) (string, error) {
	request.RequestID = ""
	return Digest(request)
}

// LookupStart resolves an exact idempotent replay without consulting mutable
// templates/config or workspace conflicts. The original frozen run wins.
func (m *Manager) LookupStart(request StartRequest) (RunDetail, bool, error) {
	if strings.TrimSpace(request.RequestID) == "" {
		return RunDetail{}, false, nil
	}
	runID, storedHash, err := m.store.ReadPipelineRequest(request.RequestID)
	if errors.Is(err, state.ErrNotFound) {
		return RunDetail{}, false, nil
	}
	if err != nil {
		return RunDetail{}, false, err
	}
	hash, err := startRequestHash(request)
	if err != nil {
		return RunDetail{}, false, err
	}
	if hash != storedHash {
		return RunDetail{}, false, controlError("request_conflict", "request_id was already used with different content")
	}
	detail, err := m.Detail(runID)
	return detail, true, err
}

func (m *Manager) acquireProjectStart(ctx context.Context, project string) (func(), error) {
	if m.lifecycle == nil {
		return func() {}, nil
	}
	return m.lifecycle.AcquirePipelineStart(ctx, project)
}

func (m *Manager) validateStart(ctx context.Context, request *StartRequest, workspaceID string) (TemplateRecord, *state.PipelineWorkspace, error) {
	// V2 names the standing owner and optional dedicated coordinators directly.
	// Keep one canonical frozen assignment map internally while older local
	// callers finish migrating.
	if request.Assignments == nil {
		request.Assignments = map[string]RuntimeAssignment{}
	}
	if request.Orchestrator.Backend != "" || request.Orchestrator.Model != "" {
		request.Assignments["standing"] = request.Orchestrator
	}
	for stageID, assignment := range request.DedicatedAssignments {
		request.Assignments[stageID] = assignment
	}
	for stageID, slots := range request.ThinkTankAssignments {
		for participantID, assignment := range slots.Participants {
			request.Assignments[thinkTankParticipantKey(stageID, participantID)] = assignment
		}
		request.Assignments[thinkTankJudgeKey(stageID)] = slots.Judge
	}
	diagnostics := []Diagnostic{}
	add := func(field, code, message string) {
		diagnostics = appendBounded(diagnostics, Diagnostic{Field: field, Code: code, Message: message})
	}
	if strings.TrimSpace(request.RequestID) == "" || utf8.RuneCountInString(request.RequestID) > MaxTitleRunes {
		add("request_id", "invalid", "request_id is required and must be at most 120 characters")
	}
	if !config.ValidSlug(request.TemplateID) {
		add("template_id", "invalid_slug", "template_id must be a lowercase slug")
	}
	if !config.ValidSlug(request.Project) {
		add("project", "invalid_slug", "project must be a lowercase slug")
	}
	if strings.TrimSpace(request.Goal) == "" || utf8.RuneCountInString(request.Goal) > MaxGoalRunes {
		add("goal", "invalid", fmt.Sprintf("goal is required and must be at most %d characters", MaxGoalRunes))
	}
	record, err := m.templates.Read(request.TemplateID)
	if err != nil {
		if errors.Is(err, ErrTemplateNotFound) {
			add("template_id", "not_found", "pipeline template does not exist")
			return TemplateRecord{}, nil, validationError("run cannot start", diagnostics)
		}
		return TemplateRecord{}, nil, err
	}
	if !record.Valid {
		diagnostics = append(diagnostics, record.Diagnostics...)
	}
	if request.DisplayName == "" {
		request.DisplayName = record.Template.Title
	}
	if utf8.RuneCountInString(request.DisplayName) > MaxTitleRunes {
		add("display_name", "too_long", fmt.Sprintf("display_name must be at most %d characters", MaxTitleRunes))
	}
	if request.Inputs == nil {
		request.Inputs = map[string]string{}
	}
	declaredInputs := map[string]ValueDecl{}
	for _, input := range record.Template.Inputs {
		declaredInputs[input.Name] = input
		value, ok := request.Inputs[input.Name]
		if input.Required && (!ok || strings.TrimSpace(value) == "") {
			add("inputs."+input.Name, "required", "required run input is missing")
		}
		if utf8.RuneCountInString(value) > MaxValueRunes {
			add("inputs."+input.Name, "too_long", fmt.Sprintf("input must be at most %d characters", MaxValueRunes))
		}
	}
	for name := range request.Inputs {
		if _, ok := declaredInputs[name]; !ok {
			add("inputs."+name, "unknown", "input is not declared by the template")
		}
	}
	if len(record.Template.Stages) > 0 {
		for _, input := range record.Template.Stages[0].Inputs {
			if input.Required && strings.TrimSpace(request.Inputs[input.Value]) == "" {
				add("inputs."+input.Value, "required_for_first_stage", "the first stage requires a non-empty value named "+input.Value)
			}
		}
	}
	for _, stage := range record.Template.Stages {
		if stage.Coordination != "dedicated" {
			continue
		}
		assignment := request.Assignments[stage.ID]
		field := "dedicated_assignments." + stage.ID
		if assignment.Backend == "" || assignment.Model == "" {
			add(field, "required", "a dedicated coordinator requires a configured backend and model")
			continue
		}
		if m.lifecycle != nil {
			if err := m.lifecycle.ValidateStage(ctx, StageExecution{StageID: stage.ID, StageTitle: stage.Title, Role: stage.DedicatedRole, Project: request.Project, Backend: assignment.Backend, Model: assignment.Model, Effort: assignment.Effort, Fast: assignment.Fast}); err != nil {
				add(field, "unavailable", err.Error())
			}
		}
	}
	validateSlot := func(field string, stage Stage, role string, assignment RuntimeAssignment) {
		if assignment.Backend == "" || assignment.Model == "" {
			add(field, "required", "this slot requires a configured backend and model")
			return
		}
		if m.lifecycle != nil {
			if err := m.lifecycle.ValidateStage(ctx, StageExecution{StageID: stage.ID, StageTitle: stage.Title, Role: role, Project: request.Project, Backend: assignment.Backend, Model: assignment.Model, Effort: assignment.Effort, Fast: assignment.Fast}); err != nil {
				add(field, "unavailable", err.Error())
			}
		}
	}
	// Every room slot is explicit; missing and extra slots refuse before side
	// effects (TS-09.R51).
	roomStages := map[string]bool{}
	for _, stage := range record.Template.Stages {
		if StageCoordination(stage) != CoordinationThinkTank || stage.ThinkTank == nil {
			continue
		}
		roomStages[stage.ID] = true
		base := "think_tank_assignments." + stage.ID
		slots := request.ThinkTankAssignments[stage.ID]
		known := map[string]bool{}
		for _, p := range stage.ThinkTank.Participants {
			known[p.ID] = true
			validateSlot(base+".participants."+p.ID, stage, p.Role, slots.Participants[p.ID])
		}
		for participantID := range slots.Participants {
			if !known[participantID] {
				add(base+".participants."+participantID, "unknown", "participant is not declared by the stage")
			}
		}
		validateSlot(base+".judge", stage, stage.ThinkTank.JudgeRole, slots.Judge)
		// Goal, objective and run inputs are known now; a known overflow refuses
		// Start rather than failing the stage later. Produced values are checked
		// before the producing stage's result is accepted (TS-09.R56).
		values := []state.PipelineValueRecord{}
		for name, value := range request.Inputs {
			values = append(values, state.PipelineValueRecord{Name: name, Value: value})
		}
		if _, err := encodeStageContext(state.PipelineRunRecord{Goal: request.Goal, DisplayName: request.DisplayName}, stage, values); err != nil {
			var controlled *ControlError
			if errors.As(err, &controlled) {
				diagnostics = append(diagnostics, controlled.Diagnostics...)
			}
		}
	}
	for stageID := range request.ThinkTankAssignments {
		if !roomStages[stageID] {
			add("think_tank_assignments."+stageID, "unknown", "stage is not a think_tank stage")
		}
	}
	// The standing owner launches on the first ordinary stage; a run of only
	// room stages needs none (TS-09.R52).
	if stage, ok := firstOrdinaryStage(record.Template); ok {
		validateSlot("assignments.standing", stage, record.Template.OrchestratorRole, standingAssignment(request.Assignments, record.Template.Stages[0].ID))
	}
	workspace := m.validateWorkspace(ctx, request, workspaceID, len(diagnostics) == 0, add)
	if len(diagnostics) > 0 {
		return record, nil, validationError("run cannot start", diagnostics)
	}
	return record, workspace, nil
}

// PreviewWorkspace returns the read-only plan Start would freeze for this
// project and selection, through the same checks, so desktop Review shows the
// effective checkout before Start (FS-14.R113, TS-09.R61).
func (m *Manager) PreviewWorkspace(ctx context.Context, project string, selection *WorkspaceSelection) (*state.PipelineWorkspace, []Diagnostic) {
	diagnostics := []Diagnostic{}
	add := func(field, code, message string) {
		diagnostics = append(diagnostics, Diagnostic{Field: field, Code: code, Message: message})
	}
	workspace := m.validateWorkspace(ctx, &StartRequest{Project: project, Workspace: selection}, "", true, add)
	if len(diagnostics) > 0 {
		return nil, diagnostics
	}
	return workspace, nil
}

// validateWorkspace checks the selection's shape and, once everything else is
// valid, asks the lifecycle for the read-only plan Start will freeze. Every new
// run gets a record; omission means the project checkout (TS-09.R61).
func (m *Manager) validateWorkspace(ctx context.Context, request *StartRequest, workspaceID string, plan bool, add func(field, code, message string)) *state.PipelineWorkspace {
	selection := WorkspaceSelection{Mode: state.PipelineWorkspaceModeProject}
	if request.Workspace != nil {
		selection = *request.Workspace
	}
	switch selection.Mode {
	case state.PipelineWorkspaceModeProject:
		if selection.Branch != "" || selection.Base != "" {
			add("workspace", "invalid", "branch and base apply only to a new worktree")
			return nil
		}
	case state.PipelineWorkspaceModeNewWorktree:
		if strings.TrimSpace(selection.Branch) == "" || utf8.RuneCountInString(selection.Branch) > MaxTitleRunes {
			add("workspace.branch", "required", fmt.Sprintf("a new worktree requires a branch of at most %d characters", MaxTitleRunes))
			return nil
		}
		if utf8.RuneCountInString(selection.Base) > MaxTitleRunes {
			add("workspace.base", "too_long", fmt.Sprintf("base must be at most %d characters", MaxTitleRunes))
			return nil
		}
	default:
		add("workspace.mode", "invalid", "workspace mode must be project or new_worktree")
		return nil
	}
	if !plan || m.lifecycle == nil {
		return nil
	}
	workspace, err := m.lifecycle.PlanWorkspace(ctx, workspaceID, request.Project, selection)
	if err != nil {
		add("workspace", "unavailable", err.Error())
		return nil
	}
	return &workspace
}

func (m *Manager) Detail(runID string) (RunDetail, error) {
	run, err := m.store.ReadPipelineRun(runID)
	if err != nil {
		return RunDetail{}, err
	}
	detail := RunDetail{Run: run, Inputs: map[string]string{}, Assignments: map[string]RuntimeAssignment{}, Attempts: []state.PipelineAttemptRecord{}, Values: []state.PipelineValueRecord{}, Diagnostics: []Diagnostic{}}
	if err := json.Unmarshal(run.TemplateSnapshot, &detail.Template); err != nil {
		return RunDetail{}, fmt.Errorf("pipeline: decode template snapshot: %w", err)
	}
	detail.Template = NormalizeTemplate(detail.Template)
	if err := json.Unmarshal(run.Inputs, &detail.Inputs); err != nil {
		return RunDetail{}, fmt.Errorf("pipeline: decode run inputs: %w", err)
	}
	if detail.Inputs == nil {
		detail.Inputs = map[string]string{}
	}
	if err := json.Unmarshal(run.Assignments, &detail.Assignments); err != nil {
		return RunDetail{}, fmt.Errorf("pipeline: decode run assignments: %w", err)
	}
	if detail.Assignments == nil {
		detail.Assignments = map[string]RuntimeAssignment{}
	}
	detail.ThinkTankAssignments = ThinkTankAssignmentsFrom(detail.Template, detail.Assignments)
	for key := range detail.Assignments {
		if strings.HasPrefix(key, "think_tank:") {
			delete(detail.Assignments, key)
		}
	}
	detail.Attempts, err = m.store.ListPipelineAttempts(runID)
	if err != nil {
		return RunDetail{}, err
	}
	detail.Values, err = m.store.ListPipelineValues(runID)
	current, stageErr := m.store.LatestPipelineStageTask(runID)
	if stageErr != nil && !errors.Is(stageErr, state.ErrNotFound) {
		return RunDetail{}, stageErr
	}
	if stageErr == nil {
		detail.Run.CurrentTaskID = current.TaskID
		detail.Run.OrchestratorAgentID = current.StandingAgentID
		detail.Run.CurrentAgentID = current.StandingAgentID
	}
	if reason := m.gateReason(runID, detail.Run.CurrentAgentID); err == nil && reason != "" {
		detail.Run.AttentionReason = reason
	}
	if err == nil {
		workspace, wsErr := m.store.ReadPipelineWorkspaceForRun(runID)
		switch {
		case wsErr == nil:
			detail.Workspace = &workspace
		case !errors.Is(wsErr, state.ErrNotFound):
			err = wsErr
		}
	}
	return detail, err
}

func (m *Manager) List(limit, offset int) ([]RunSummary, error) {
	runs, _, err := m.ListPage(limit, offset)
	return runs, err
}

// ListPage builds the bounded Runs projection without loading per-run attempts
// or values. The exact retained total is returned with the same state snapshot
// as the page for the additive HTTP pagination contract.
func (m *Manager) ListPage(limit, offset int) ([]RunSummary, int, error) {
	if limit <= 0 || limit > MaxListPage {
		limit = MaxListPage
	}
	page, err := m.store.ListPipelineRunPage(limit, offset)
	if err != nil {
		return nil, 0, err
	}
	return m.summarizeRuns(page.Runs), page.Total, nil
}

// ListAttention returns independently bounded Home/push rows so terminal
// history cannot displace an older live or paused run.
func (m *Manager) ListAttention(since time.Time, limit int) ([]RunSummary, error) {
	runs, err := m.store.ListAttentionPipelineRuns(since, limit)
	if err != nil {
		return nil, err
	}
	return m.summarizeRuns(runs), nil
}

func (m *Manager) summarizeRuns(runs []state.PipelineRunRecord) []RunSummary {
	out := make([]RunSummary, 0, len(runs))
	for _, run := range runs {
		if reason := m.gateReason(run.RunID, run.CurrentAgentID); reason != "" {
			run.AttentionReason = reason
		}
		diagnostics := []Diagnostic{}
		stageTitle := run.CurrentStageID
		stageNumber, stageCount := 0, 0
		var snapshot Template
		if err := json.Unmarshal(run.TemplateSnapshot, &snapshot); err != nil {
			// Only the frozen snapshot failed to decode: this projection never
			// reads full run detail, so it must not claim it did (INV §8).
			diagnostics = appendBounded(diagnostics, Diagnostic{Field: "current_stage_title", Code: "frozen_stage_title_unavailable", Message: "frozen template snapshot could not be decoded"})
		} else {
			foundTitle := false
			stageCount = len(snapshot.Stages)
			for i, stage := range snapshot.Stages {
				if stage.ID == run.CurrentStageID {
					stageNumber = i + 1
				}
				if stage.ID == run.CurrentStageID && stage.Title != "" {
					stageTitle = stage.Title
					foundTitle = true
					break
				}
			}
			if !foundTitle && run.CurrentStageID != "" {
				diagnostics = appendBounded(diagnostics, Diagnostic{Field: "current_stage_title", Code: "frozen_stage_title_unavailable", Message: "frozen template snapshot has no current stage title"})
			}
		}
		out = append(out, RunSummary{
			RunID: run.RunID, TemplateID: run.TemplateID, DisplayName: run.DisplayName,
			Project: run.Project, State: run.State, Revision: run.Revision,
			PendingAction: run.PendingAction, CurrentStageID: run.CurrentStageID,
			CurrentStageTitle: stageTitle, StageNumber: stageNumber, StageCount: stageCount,
			CurrentAgentID: run.CurrentAgentID, AttentionReason: run.AttentionReason,
			FinalOutcome: run.FinalOutcome, UpdatedAt: run.UpdatedAt.Format(time.RFC3339Nano),
			Diagnostics: diagnostics,
		})
	}
	return out
}

// gateReason names the attention a run's current agent holds, or "".
func (m *Manager) gateReason(runID, agentID string) string {
	m.attentionMu.Lock()
	defer m.attentionMu.Unlock()
	return gateReasonLocked(m.pendingPermissions[runID], agentID, false)
}

// gateReasonLocked reports the held-gate reason for one agent, or for any agent
// when anyAgent is set.
func gateReasonLocked(requests map[string]pendingPermission, agentID string, anyAgent bool) string {
	reason := ""
	for _, pending := range requests {
		if !anyAgent && pending.agentID != agentID {
			continue
		}
		if !pending.question {
			return reasonAwaitingPermission
		}
		reason = reasonAgentQuestion
	}
	return reason
}

// OnPermissionEvent derives pipeline attention from the current stage agent's
// process-lifetime permission state. It changes no durable run state.
func (m *Manager) OnPermissionEvent(agentID, generation, toolCallID string, pending bool) error {
	return m.onGateEvent(agentID, generation, toolCallID, false, pending)
}

// OnQuestionEvent is OnPermissionEvent for a held agent question (FS-03.R128).
func (m *Manager) OnQuestionEvent(agentID, generation, questionID string, pending bool) error {
	return m.onGateEvent(agentID, generation, questionID, true, pending)
}

func (m *Manager) onGateEvent(agentID, generation, id string, question, pending bool) error {
	key := id
	if question {
		key = "question\x00" + id
	}
	stage, task, err := m.store.PipelineStageTaskForAssignee(agentID, generation)
	if errors.Is(err, state.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	run, err := m.store.ReadPipelineRun(stage.RunID)
	if err != nil {
		return err
	}
	if stage.State != "open" || (task.State != state.TaskStarting && task.State != state.TaskRunning) {
		return nil
	}
	m.attentionMu.Lock()
	requests := m.pendingPermissions[run.RunID]
	wasReason := gateReasonLocked(requests, "", true)
	if pending {
		if requests == nil {
			requests = map[string]pendingPermission{}
			m.pendingPermissions[run.RunID] = requests
		}
		if current, exists := requests[key]; !exists || current.agentID != agentID || current.generation != generation {
			requests[key] = pendingPermission{agentID: agentID, generation: generation, toolCallID: id, question: question}
		}
	} else if current, exists := requests[key]; exists && current.agentID == agentID && current.generation == generation {
		delete(requests, key)
		if len(requests) == 0 {
			delete(m.pendingPermissions, run.RunID)
		}
	}
	reason := gateReasonLocked(requests, "", true)
	m.attentionMu.Unlock()
	if reason == wasReason || m.publisher == nil {
		return nil
	}
	update := PipelineUpdate{RunID: run.RunID, DisplayName: run.DisplayName, Revision: run.Revision, State: run.State, CurrentStageID: run.CurrentStageID, CurrentAgentID: run.CurrentAgentID, AttentionReason: reason, FinalOutcome: run.FinalOutcome}
	m.publisher.PublishPipelineUpdate(update)
	if wasReason == "" {
		m.publisher.PublishPipelineNotification(update, "needs_attention")
	}
	return nil
}

func (m *Manager) ClearPermissionAttention(agentID, generation string) {
	m.attentionMu.Lock()
	for runID, requests := range m.pendingPermissions {
		for toolCallID, pending := range requests {
			if pending.agentID == agentID && pending.generation == generation {
				delete(requests, toolCallID)
			}
		}
		if len(requests) == 0 {
			delete(m.pendingPermissions, runID)
		}
	}
	m.attentionMu.Unlock()
}

func (m *Manager) Startup(ctx context.Context) error {
	if err := m.resetLegacyPipelines(ctx); err != nil {
		return err
	}
	runs, err := m.store.ListActivePipelineRuns()
	if err != nil {
		return err
	}
	for _, run := range runs {
		if !retryableControllerAction(run.PendingAction) || run.ControllerFailures >= state.MaxPipelineControllerFailures {
			continue
		}
		if err := m.Reconcile(ctx, run.RunID); err != nil {
			current, readErr := m.store.ReadPipelineRun(run.RunID)
			if readErr != nil {
				return errors.Join(err, readErr)
			}
			if current.PendingAction != run.PendingAction || current.ControllerFailures >= state.MaxPipelineControllerFailures {
				continue
			}
			// A concurrent owner that bumped the revision re-decides the run
			// (TS-01.R49); only a store failure is fatal to start.
			if recordErr := m.recordReconcileFailure(current, err); recordErr != nil && !errors.Is(recordErr, state.ErrPipelineConflict) {
				return errors.Join(err, recordErr)
			}
			slog.Warn("pipeline: startup reconcile deferred", "run", run.RunID, "action", run.PendingAction, "err", err)
		}
	}
	return nil
}

// ReconcilePending gives durable controller actions the same bounded retry
// owner as task cleanup. It deliberately replays only existing cursor effects:
// a settled stage result is never submitted or launched again.
func (m *Manager) ReconcilePending(ctx context.Context) {
	runs, err := m.store.ListDuePipelineControllerActions(time.Now().UTC(), reconcileBatch)
	if err != nil {
		slog.Warn("pipeline: list pending reconciliation", "err", err)
		return
	}
	for _, run := range runs {
		before := run.Revision
		if err := m.Reconcile(ctx, run.RunID); err != nil {
			_ = m.recordReconcileFailure(run, err)
			slog.Warn("pipeline: deferred reconcile", "run", run.RunID, "action", run.PendingAction, "reason", "reconcile_failed")
		} else if current, readErr := m.store.ReadPipelineRun(run.RunID); readErr == nil && current.Revision == before && current.PendingAction == run.PendingAction {
			// Cleanup can be correctly unfinished. Yield its unchanged action for
			// one dispatcher interval rather than consuming every immediate batch.
			if err := m.store.DeferPipelineControllerAction(current, time.Now().UTC().Add(taskDispatchDelay)); err != nil {
				slog.Warn("pipeline: defer controller action", "run", run.RunID, "action", run.PendingAction, "err", err)
			}
		} else if readErr != nil {
			slog.Warn("pipeline: read reconciled run", "run", run.RunID, "err", readErr)
		}
	}
}

// RecordReconcileFailure gives callbacks that already attempted a controller
// action the same durable retry owner as the periodic dispatcher.
func (m *Manager) RecordReconcileFailure(runID string, cause error) {
	run, err := m.store.ReadPipelineRun(runID)
	if err != nil {
		slog.Warn("pipeline: read run to record controller failure", "run", runID, "err", err)
		return
	}
	if !retryableControllerAction(run.PendingAction) || run.ControllerFailures >= state.MaxPipelineControllerFailures {
		return
	}
	_ = m.recordReconcileFailure(run, cause)
}

func retryableControllerAction(action string) bool {
	switch action {
	case "release_stage_task", "cleanup_run", "activate_replacement":
		return true
	default:
		return false
	}
}

func (m *Manager) recordReconcileFailure(run state.PipelineRunRecord, cause error) error {
	updated, err := m.store.RecordPipelineControllerFailure(run, cause, time.Now().UTC().Add(taskControllerRetryDelay(run.ControllerFailures)))
	if err == nil {
		m.publish(updated)
		if updated.ControllerFailures == state.MaxPipelineControllerFailures {
			m.notify(updated, "needs_attention")
		}
	} else {
		slog.Warn("pipeline: record controller failure", "run", run.RunID, "action", run.PendingAction, "err", err)
	}
	return err
}

const taskDispatchDelay = 2 * time.Second

func taskControllerRetryDelay(failures int) time.Duration {
	delay := 2 * time.Second
	for i := 0; i < failures && delay < time.Minute; i++ {
		delay *= 2
	}
	if delay > time.Minute {
		return time.Minute
	}
	return delay
}

// resetLegacyPipelines is the authorized v1 cutover. It stops recorded legacy
// agents before deleting only runs with no task-stage provenance, then removes
// explicitly versioned v1 template files. A durable checkpoint makes retries
// safe after a crash or filesystem failure.
func (m *Manager) resetLegacyPipelines(ctx context.Context) error {
	run, agents, err := m.store.BeginLegacyPipelineReset()
	if err != nil || !run {
		return err
	}
	if m.lifecycle != nil {
		for _, agentID := range agents {
			if err := m.lifecycle.StopStage(ctx, agentID); err != nil {
				return err
			}
		}
	}
	if err := m.store.RemoveLegacyPipelineRecords(); err != nil {
		return err
	}
	if err := m.templates.ResetVersion1Files(); err != nil {
		return err
	}
	return m.store.CompleteLegacyPipelineReset()
}

// lockRun serializes one run's control transitions and returns its unlock. The
// entry is dropped once the last holder and waiter have released it, so a
// long-lived server does not retain one mutex for every run it has ever started,
// read a control for, or since deleted (INV §16). This is the same refcounted
// pattern the task dispatcher's per-task start lock uses (INV §2).
func (m *Manager) lockRun(runID string) func() {
	m.locksMu.Lock()
	lock := m.locks[runID]
	if lock == nil {
		lock = &runLock{}
		m.locks[runID] = lock
	}
	lock.refs++
	m.locksMu.Unlock()

	lock.mu.Lock()
	return func() {
		lock.mu.Unlock()
		m.locksMu.Lock()
		lock.refs--
		if lock.refs == 0 {
			delete(m.locks, runID)
		}
		m.locksMu.Unlock()
	}
}

// PublishRun republishes a retained run after a change it does not own, such
// as its workspace's preparation or removal (TS-09.R65). A deleted run has no
// update to publish.
func (m *Manager) PublishRun(runID string) {
	if run, err := m.store.ReadPipelineRun(runID); err == nil {
		m.publish(run)
	}
}

func (m *Manager) publish(run state.PipelineRunRecord) {
	if m.publisher == nil {
		return
	}
	m.publisher.PublishPipelineUpdate(PipelineUpdate{RunID: run.RunID, DisplayName: run.DisplayName, Revision: run.Revision, State: run.State, CurrentStageID: run.CurrentStageID, CurrentAgentID: run.CurrentAgentID, AttentionReason: run.AttentionReason, FinalOutcome: run.FinalOutcome})
}

func stageByID(template Template, stageID string) (Stage, bool) {
	for _, stage := range template.Stages {
		if stage.ID == stageID {
			return stage, true
		}
	}
	return Stage{}, false
}
