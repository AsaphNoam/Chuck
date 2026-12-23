package messaging

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// assignTask creates a task already assigned to agentID in the given state, the
// way the dispatcher's reservation and confirmation leave it.
func assignTask(t *testing.T, st *state.Store, agentID, name, instruction, taskState string) state.Task {
	t.Helper()
	id, err := st.NewTaskID()
	if err != nil {
		t.Fatalf("NewTaskID: %v", err)
	}
	task, err := st.CreateTaskWithAttachments(state.Task{
		TaskID: id, Project: "my-app", DisplayName: name, Instruction: instruction,
		TargetKind: state.TargetAgent, TargetAgentID: agentID, CreatedByKind: "person",
	}, nil, "")

	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if _, err := st.DB().Exec(`
UPDATE tasks SET assigned_agent_id = ?, assigned_generation = ?, runtime_claim = ?, state = ?
WHERE task_id = ?`, agentID, "gen-"+agentID, state.ClaimBorrowed, taskState, task.TaskID); err != nil {
		t.Fatalf("assign task: %v", err)
	}
	read, err := st.ReadTask(task.TaskID)
	if err != nil {
		t.Fatalf("ReadTask: %v", err)
	}
	return read
}

// FS-16.R11 / TS-10.R13 — an assigned agent reads its instruction and its
// attached reference ids in one bounded call, without scanning the global
// direct-share list. Identity comes from the session token: the tool takes no
// task id, so no caller can name another agent's work.
func TestGetAssignedTaskAnswersTheCallersOwnAssignment(t *testing.T) {
	f := newContextFixture(t)
	liveAgent(t, f.store, "a_impl", "Atlas", "implementer", "my-app")
	liveAgent(t, f.store, "a_other", "Nova", "reviewer", "my-app")
	f.srv.RegisterSession("tok-impl", "a_impl", "gen-a_impl")
	f.srv.RegisterSession("tok-other", "a_other", "gen-a_other")

	task := assignTask(t, f.store, "a_impl", "migrate the schema", "write migration 19", state.TaskRunning)
	if _, err := f.store.DB().Exec(`
INSERT INTO task_attachments(task_id, context_ref_id, label, description, created_at)
VALUES(?, ?, ?, ?, ?)`, task.TaskID, "cx_review", "the review thread", "what to fix",
		time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("attach: %v", err)
	}

	impl := connect(t, f.srv, "tok-impl")
	res, isErr := call(t, impl, "get_assigned_task", map[string]any{})
	if isErr || res["ok"] != true || res["assigned"] != true {
		t.Fatalf("get_assigned_task = %v", res)
	}
	if res["task_id"] != task.TaskID || res["instruction"] != "write migration 19" {
		t.Fatalf("assignment = %v, want the caller's own task", res)
	}
	attachments, ok := res["attachments"].([]any)
	if !ok || len(attachments) != 1 {
		t.Fatalf("attachments = %v, want one", res["attachments"])
	}
	first, _ := attachments[0].(map[string]any)
	if first["context_ref_id"] != "cx_review" || first["label"] != "the review thread" {
		t.Fatalf("attachment = %v, want the reference id with this task's own label", first)
	}

	// The other agent has no assignment, which is an honest answer rather than an
	// error, and it cannot see the first agent's task at all.
	other := connect(t, f.srv, "tok-other")
	res, isErr = call(t, other, "get_assigned_task", map[string]any{})
	if isErr || res["ok"] != true || res["assigned"] != false {
		t.Fatalf("unassigned caller = %v, want ok with assigned=false", res)
	}
	if _, present := res["instruction"]; present {
		t.Fatalf("an unassigned caller was told about %v", res)
	}
}

// TS-10.R4 — the assignment is readable while the task is still starting: the
// agent is told to read it during the very turn that confirms the start.
func TestGetAssignedTaskAnswersDuringAStart(t *testing.T) {
	f := newContextFixture(t)
	liveAgent(t, f.store, "a_impl", "Atlas", "implementer", "my-app")
	f.srv.RegisterSession("tok-impl", "a_impl", "gen-a_impl")
	assignTask(t, f.store, "a_impl", "starting work", "begin now", state.TaskStarting)

	res, isErr := call(t, connect(t, f.srv, "tok-impl"), "get_assigned_task", map[string]any{})
	if isErr || res["assigned"] != true || res["state"] != state.TaskStarting {
		t.Fatalf("get_assigned_task during a start = %v", res)
	}
}

// TS-05.R14 — an unregistered token is not a caller, so a revoked session reads
// nothing.
func TestGetAssignedTaskRefusesAnUnknownSession(t *testing.T) {
	f := newContextFixture(t)
	liveAgent(t, f.store, "a_impl", "Atlas", "implementer", "my-app")
	assignTask(t, f.store, "a_impl", "work", "do it", state.TaskRunning)

	res, isErr := call(t, connect(t, f.srv, "tok-nobody"), "get_assigned_task", map[string]any{})
	if !isErr || res["error"] != "session_unknown" {
		t.Fatalf("unknown session = %v, want session_unknown", res)
	}
}

func TestWaitForTasksReturnsChangesOrPersistsYield(t *testing.T) {
	f := newContextFixture(t)
	liveAgent(t, f.store, "a_impl", "Atlas", "implementer", "my-app")
	f.srv.RegisterSession("tok-impl", "a_impl", "gen-a_impl")
	owner := assignTask(t, f.store, "a_impl", "coordinate", "wait for child", state.TaskRunning)
	if _, err := f.store.DB().Exec(`UPDATE tasks SET execution_handle = ? WHERE task_id = ?`, "exec-1", owner.TaskID); err != nil {
		t.Fatal(err)
	}
	childID, err := f.store.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	child, err := f.store.CreateTaskWithAttachments(state.Task{TaskID: childID, Project: "my-app", DisplayName: "child", Instruction: "do work", TargetKind: state.TargetLaunch, Role: "impl", CreatedByKind: "agent", CreatedByAgentID: "a_impl"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}

	impl := connect(t, f.srv, "tok-impl")
	result, isErr := call(t, impl, "wait_for_tasks", map[string]any{"execution_handle": "exec-1", "tasks": []any{map[string]any{"task_id": child.TaskID, "after_revision": 0}}})
	if isErr || result["yielding"] != false {
		t.Fatalf("already changed wait = %v", result)
	}
	result, isErr = call(t, impl, "wait_for_tasks", map[string]any{"execution_handle": "exec-1", "tasks": []any{map[string]any{"task_id": child.TaskID, "after_revision": child.Revision}}})
	if isErr || result["ok"] != true || result["yielding"] != true {
		t.Fatalf("wait result = %v", result)
	}
	waiting, err := f.store.ReadTask(owner.TaskID)
	if err != nil || !waiting.PendingYield {
		t.Fatalf("pending yield = %+v err %v", waiting, err)
	}
}

// FS-16.R30/R32, TS-10.R29/R53 (ASRE-1) — after a yielded wait resumes, the
// assignment read names which watched child changed, at what revision and with
// what outcome. Another agent's assignment read never carries that context.
func TestResumedAssignmentReadExposesObservedChanges(t *testing.T) {
	f := newContextFixture(t)
	liveAgent(t, f.store, "a_impl", "Atlas", "implementer", "my-app")
	liveAgent(t, f.store, "a_other", "Nova", "reviewer", "my-app")
	f.srv.RegisterSession("tok-impl", "a_impl", "gen-a_impl")
	f.srv.RegisterSession("tok-other", "a_other", "gen-a_other")
	owner := assignTask(t, f.store, "a_impl", "coordinate", "wait for child", state.TaskRunning)
	assignTask(t, f.store, "a_other", "unrelated", "other work", state.TaskRunning)
	if _, err := f.store.DB().Exec(`UPDATE tasks SET execution_handle = ? WHERE task_id = ?`, "exec-1", owner.TaskID); err != nil {
		t.Fatal(err)
	}
	childID, err := f.store.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	child, err := f.store.CreateTaskWithAttachments(state.Task{TaskID: childID, Project: "my-app", DisplayName: "child", Instruction: "do work", TargetKind: state.TargetLaunch, Role: "impl", CreatedByKind: "agent", CreatedByAgentID: "a_impl"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}

	impl := connect(t, f.srv, "tok-impl")
	if result, isErr := call(t, impl, "wait_for_tasks", map[string]any{"execution_handle": "exec-1", "tasks": []any{map[string]any{"task_id": child.TaskID, "after_revision": child.Revision}}}); isErr || result["yielding"] != true {
		t.Fatalf("wait = %v", result)
	}
	if _, err := f.store.DB().Exec(`UPDATE tasks SET state = ?, assigned_agent_id = 'a_child', assigned_generation = 'gc', runtime_claim = ? WHERE task_id = ?`, state.TaskRunning, state.ClaimBorrowed, child.TaskID); err != nil {
		t.Fatal(err)
	}
	done, err := f.store.RecordPersonTaskResult(child.TaskID, state.TaskResult{Outcome: state.OutcomeFailure, Summary: "tests broke"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.NotifyTaskWaiters(child.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.CompleteTaskYield(owner.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _, err := f.store.AdmitReadyTask(owner.TaskID, state.TaskReservation{AttemptID: "att-2", AgentID: "a_impl", Generation: "gen-a_impl", Claim: state.ClaimBorrowed}, 4); err != nil || !ok {
		t.Fatalf("admit = ok %v err %v", ok, err)
	}
	if _, ok, err := f.store.ConfirmTaskStart(owner.TaskID, "att-2"); err != nil || !ok {
		t.Fatalf("confirm = ok %v err %v", ok, err)
	}

	res, isErr := call(t, impl, "get_assigned_task", map[string]any{})
	if isErr || res["task_id"] != owner.TaskID {
		t.Fatalf("resumed assignment = %v", res)
	}
	observed, _ := res["observed_changes"].([]any)
	if len(observed) != 1 {
		t.Fatalf("observed_changes = %v, want the failed child", res["observed_changes"])
	}
	change, _ := observed[0].(map[string]any)
	if change["task_id"] != child.TaskID || change["revision"] != float64(done.Revision) ||
		change["outcome"] != state.OutcomeFailure || change["summary"] != "tests broke" || change["changed"] != true {
		t.Fatalf("observed change = %v, want child %s revision %d failure", change, child.TaskID, done.Revision)
	}

	other, isErr := call(t, connect(t, f.srv, "tok-other"), "get_assigned_task", map[string]any{})
	if isErr || other["assigned"] != true {
		t.Fatalf("other assignment = %v", other)
	}
	if got, _ := other["observed_changes"].([]any); len(got) != 0 {
		t.Fatalf("another agent read observed changes %v", got)
	}
}

// FS-16.R3, R20 / TS-10.R7 — an agent records the authoritative outcome for its
// own assignment. The vocabulary is the one a pipeline stage report accepts, the
// caller is the session token, and a second report is refused because a recorded
// result is immutable.
func TestReportTaskResultRecordsTheCallersOwnOutcome(t *testing.T) {
	f := newContextFixture(t)
	liveAgent(t, f.store, "a_impl", "Atlas", "implementer", "my-app")
	f.srv.RegisterSession("tok-impl", "a_impl", "gen-a_impl")
	task := assignTask(t, f.store, "a_impl", "migrate", "write migration 19", state.TaskRunning)
	f.srv.SetTaskControl(&storeTaskControl{store: f.store})

	recorded := ""
	f.srv.SetTaskResultSink(func(taskID string) { recorded = taskID })

	impl := connect(t, f.srv, "tok-impl")
	res, isErr := call(t, impl, "report_task_result", map[string]any{
		"outcome": "success", "summary": "migration 19 is in",
	})
	if isErr || res["ok"] != true || res["outcome"] != state.OutcomeSuccess {
		t.Fatalf("report_task_result = %v", res)
	}
	if recorded != task.TaskID {
		t.Fatalf("arm evaluation was notified about %q, want %q", recorded, task.TaskID)
	}
	finished, err := f.store.ReadTask(task.TaskID)
	if err != nil {
		t.Fatalf("ReadTask: %v", err)
	}
	if finished.State != state.TaskFinished || finished.OutcomeSource != "agent" {
		t.Fatalf("task = %s recorded by %q, want finished by the agent", finished.State, finished.OutcomeSource)
	}
	// The claim is still held: the release waits for this turn to end, so the
	// reporting agent always receives the response above (TS-10.R19).
	if !finished.PendingRelease || finished.RuntimeClaim == "" {
		t.Fatalf("result released the runtime inside the tool call: %+v", finished)
	}
	// The outcome is registered for arms to read, keyed to the task.
	if result, err := f.store.ReadWorkResult(state.SourceTask, task.TaskID); err != nil ||
		result.Outcome != state.OutcomeSuccess {
		t.Fatalf("registered result = %+v, %v", result, err)
	}

	res, isErr = call(t, impl, "report_task_result", map[string]any{
		"outcome": "failure", "summary": "actually no",
	})
	if !isErr || res["error"] != "not_assigned" {
		t.Fatalf("second report = %v, want a refusal", res)
	}
}

// FS-16.R20 / TS-05.R14 — a caller cannot report for work it does not hold, and
// every rejection mutates nothing.
func TestReportTaskResultRefusesWorkTheCallerDoesNotHold(t *testing.T) {
	f := newContextFixture(t)
	liveAgent(t, f.store, "a_impl", "Atlas", "implementer", "my-app")
	liveAgent(t, f.store, "a_other", "Nova", "reviewer", "my-app")
	f.srv.RegisterSession("tok-impl", "a_impl", "gen-a_impl")
	// A stale session: the same agent, an earlier generation than the assignment.
	f.srv.RegisterSession("tok-stale", "a_impl", "gen-old")
	f.srv.RegisterSession("tok-other", "a_other", "gen-a_other")
	task := assignTask(t, f.store, "a_impl", "migrate", "write migration 19", state.TaskRunning)
	f.srv.SetTaskControl(&storeTaskControl{store: f.store})

	cases := []struct {
		name, token, outcome, summary, wantErr string
	}{
		{"another agent", "tok-other", "success", "done", "not_assigned"},
		{"an earlier generation", "tok-stale", "success", "done", "not_assigned"},
		{"a host-only outcome", "tok-impl", "cancelled", "done", "invalid_outcome"},
		{"an outcome outside the vocabulary", "tok-impl", "finished", "done", "invalid_outcome"},
		{"no summary", "tok-impl", "success", "  ", "validation"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, isErr := call(t, connect(t, f.srv, tc.token), "report_task_result", map[string]any{
				"outcome": tc.outcome, "summary": tc.summary,
			})
			if !isErr || res["error"] != tc.wantErr {
				t.Fatalf("report = %v, want %s", res, tc.wantErr)
			}
		})
	}
	unchanged, err := f.store.ReadTask(task.TaskID)
	if err != nil {
		t.Fatalf("ReadTask: %v", err)
	}
	if unchanged.State != state.TaskRunning || unchanged.Outcome != "" {
		t.Fatalf("a refused report changed the task: %+v", unchanged)
	}
	if _, err := f.store.ReadWorkResult(state.SourceTask, task.TaskID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("a refused report registered a result: %v", err)
	}
}

// stubTaskControl records what the tools hand the control plane, so the tool's
// own contract — identity, resolution, shape — is tested without a server.
// storeTaskControl stands in for the server's control plane where a tool-shape
// test needs the real store effects of an ordinary task result. It implements
// only the report path; the pipeline stage branch is a run decision this package
// deliberately no longer makes, and is covered where that plane lives.
type storeTaskControl struct {
	stubTaskControl
	store *state.Store
}

func (c *storeTaskControl) ReportAgentTaskResult(req AgentTaskResultRequest) (state.Task, error) {
	task, err := c.store.AssignedTask(req.AgentID)
	if errors.Is(err, state.ErrNotFound) {
		return state.Task{}, &ToolError{Code: "not_assigned", Message: "You have no assigned task to report on."}
	}
	if err != nil {
		return state.Task{}, err
	}
	return c.store.RecordAgentTaskResult(task.TaskID, req.AgentID, req.Generation, req.ExecutionHandle, req.Result)
}

type stubTaskControl struct {
	created   AgentTaskRequest
	cancelled struct{ taskID, creator string }
	listed    struct {
		creator string
		limit   int
	}
	read    struct{ taskID, creator string }
	retried struct{ taskID, creator string }
	rearmed struct {
		taskID, creator string
		arms            []state.TaskArm
	}
	reported AgentTaskResultRequest
	schedule AgentScheduleRequest
	// scheduleOps records each pause/resume/delete as "op schedule_id creator".
	scheduleOps []string
	err         error
}

func (s *stubTaskControl) CreateAgentSchedule(req AgentScheduleRequest) (state.TaskSchedule, error) {
	s.schedule = req
	if s.err != nil {
		return state.TaskSchedule{}, s.err
	}
	return state.TaskSchedule{ScheduleID: "sc_new", State: state.ScheduleActive, RuleText: "Daily at 9:00 AM"}, nil
}

func (s *stubTaskControl) scheduleOp(op, id, creator string) (state.TaskSchedule, error) {
	s.scheduleOps = append(s.scheduleOps, op+" "+id+" "+creator)
	if s.err != nil {
		return state.TaskSchedule{}, s.err
	}
	return state.TaskSchedule{ScheduleID: id, State: state.SchedulePaused}, nil
}

func (s *stubTaskControl) PauseAgentSchedule(id, creator string) (state.TaskSchedule, error) {
	return s.scheduleOp("pause", id, creator)
}

func (s *stubTaskControl) ResumeAgentSchedule(id, creator string) (state.TaskSchedule, error) {
	return s.scheduleOp("resume", id, creator)
}

func (s *stubTaskControl) DeleteAgentSchedule(id, creator string) error {
	_, err := s.scheduleOp("delete", id, creator)
	return err
}

func (s *stubTaskControl) ReportAgentTaskResult(req AgentTaskResultRequest) (state.Task, error) {
	s.reported = req
	if s.err != nil {
		return state.Task{}, s.err
	}
	return state.Task{TaskID: "tk_reported", State: state.TaskFinished, Outcome: req.Result.Outcome}, nil
}

func (s *stubTaskControl) CreateAgentTask(req AgentTaskRequest) (state.Task, error) {
	s.created = req
	if s.err != nil {
		return state.Task{}, s.err
	}
	return state.Task{TaskID: "tk_new", State: state.TaskArmed}, nil
}

func (s *stubTaskControl) CancelAgentTask(taskID, creatorAgentID string) (state.Task, error) {
	s.cancelled.taskID, s.cancelled.creator = taskID, creatorAgentID
	if s.err != nil {
		return state.Task{}, s.err
	}
	return state.Task{TaskID: taskID, State: state.TaskFinished, Outcome: state.OutcomeCancelled}, nil
}

func (s *stubTaskControl) ListAgentTasks(creatorAgentID string, limit int) ([]state.Task, error) {
	s.listed.creator, s.listed.limit = creatorAgentID, limit
	if s.err != nil {
		return nil, s.err
	}
	return []state.Task{{TaskID: "tk_new", State: state.TaskArmed}}, nil
}

func (s *stubTaskControl) ReadAgentTask(taskID, creatorAgentID string) (state.Task, error) {
	s.read.taskID, s.read.creator = taskID, creatorAgentID
	if s.err != nil {
		return state.Task{}, s.err
	}
	return state.Task{TaskID: taskID, State: state.TaskArmed}, nil
}

func (s *stubTaskControl) RetryAgentTask(taskID, creatorAgentID string) (state.Task, error) {
	s.retried.taskID, s.retried.creator = taskID, creatorAgentID
	if s.err != nil {
		return state.Task{}, s.err
	}
	return state.Task{TaskID: taskID, State: state.TaskReady}, nil
}

func (s *stubTaskControl) RearmAgentTask(taskID, creatorAgentID string, arms []state.TaskArm) (state.Task, error) {
	s.rearmed.taskID, s.rearmed.creator, s.rearmed.arms = taskID, creatorAgentID, arms
	if s.err != nil {
		return state.Task{}, s.err
	}
	return state.Task{TaskID: taskID, State: state.TaskArmed, Arms: arms}, nil
}

// FS-16.R12, R24 / TS-05.R17 — an agent creates work without a person in the
// loop. The creator, its generation, and the project come from the session
// token, and the target is the friendly selector coordination already resolves.
func TestCreateTaskDerivesItsCreatorAndResolvesItsTarget(t *testing.T) {
	f := newContextFixture(t)
	liveAgent(t, f.store, "a_impl", "Atlas", "implementer", "my-app")
	liveAgent(t, f.store, "a_rev", "Nova", "reviewer", "my-app")
	f.srv.RegisterSession("tok-impl", "a_impl", "gen-a_impl")
	f.srv.SetAddressableAgents(func() ([]state.LiveAgent, error) {
		return f.store.AddressableAgents()
	})
	control := &stubTaskControl{}
	f.srv.SetTaskControl(control)

	impl := connect(t, f.srv, "tok-impl")
	res, isErr := call(t, impl, "create_task", map[string]any{
		"display_name": "review the migration", "instruction": "check migration 19",
		"to": "reviewer@my-app",
		"arms": []map[string]any{{
			"kind": "work_result", "source_kind": "task", "source_id": "tk_first",
			"satisfying_outcomes": []string{"success"},
		}},
	})
	if isErr || res["ok"] != true || res["task_id"] != "tk_new" {
		t.Fatalf("create_task = %v", res)
	}
	got := control.created
	if got.CreatorAgentID != "a_impl" || got.CreatorGeneration != "gen-a_impl" {
		t.Fatalf("creator = %q/%q, want the session's", got.CreatorAgentID, got.CreatorGeneration)
	}
	if got.Project != "my-app" {
		t.Fatalf("project = %q, want the creator's own", got.Project)
	}
	if got.TargetAgentID != "a_rev" {
		t.Fatalf("target = %q, want the resolved reviewer", got.TargetAgentID)
	}
	if len(got.Arms) != 1 || got.Arms[0].SourceID != "tk_first" {
		t.Fatalf("arms = %+v", got.Arms)
	}
	if got.StartAt != "" || got.RunOnlyOnTime != nil {
		t.Fatalf("start without start_at = %q/%v", got.StartAt, got.RunOnlyOnTime)
	}

	// FS-16.R51–R52 — the one-time start reaches the control plane unparsed,
	// with an explicit Run only on time kept distinct from an omitted one.
	res, isErr = call(t, impl, "create_task", map[string]any{
		"display_name": "at five", "instruction": "x", "to": "reviewer@my-app",
		"start_at": "2026-10-23T17:30", "run_only_on_time": false,
	})
	if isErr || res["ok"] != true {
		t.Fatalf("create_task with start_at = %v", res)
	}
	if got := control.created; got.StartAt != "2026-10-23T17:30" || got.RunOnlyOnTime == nil || *got.RunOnlyOnTime {
		t.Fatalf("start = %q/%v", got.StartAt, got.RunOnlyOnTime)
	}

	res, isErr = call(t, impl, "create_task", map[string]any{
		"display_name": "x", "instruction": "x", "to": "nobody@my-app",
	})
	if !isErr || res["error"] != "recipient_not_found" {
		t.Fatalf("unknown target = %v", res)
	}
}

// FS-16.R24 / TS-05.R14 — cancel authority is the durably recorded creator, and
// a task the caller did not create is refused with the same answer an unknown
// task gets, so no caller can probe for work it does not own.
func TestCancelTaskAsksTheControlPlaneWhoCreatedIt(t *testing.T) {
	f := newContextFixture(t)
	liveAgent(t, f.store, "a_impl", "Atlas", "implementer", "my-app")
	f.srv.RegisterSession("tok-impl", "a_impl", "gen-a_impl")
	control := &stubTaskControl{}
	f.srv.SetTaskControl(control)

	impl := connect(t, f.srv, "tok-impl")
	res, isErr := call(t, impl, "cancel_task", map[string]any{"task_id": "tk_mine"})
	if isErr || res["outcome"] != state.OutcomeCancelled {
		t.Fatalf("cancel_task = %v", res)
	}
	if control.cancelled.taskID != "tk_mine" || control.cancelled.creator != "a_impl" {
		t.Fatalf("cancel asked about %+v, want the caller's own identity", control.cancelled)
	}

	control.err = &ToolError{Code: "task_not_found", Message: "No such task."}
	res, isErr = call(t, impl, "cancel_task", map[string]any{"task_id": "tk_theirs"})
	if !isErr || res["error"] != "task_not_found" || res["message"] != "No such task." {
		t.Fatalf("cancelling another creator's task = %v", res)
	}
}

func TestTaskControlToolsDeriveCreatorAndBoundTheList(t *testing.T) {
	f := newContextFixture(t)
	liveAgent(t, f.store, "a_impl", "Atlas", "implementer", "my-app")
	f.srv.RegisterSession("tok-impl", "a_impl", "gen-a_impl")
	control := &stubTaskControl{}
	f.srv.SetTaskControl(control)
	impl := connect(t, f.srv, "tok-impl")

	res, isErr := call(t, impl, "list_tasks", map[string]any{})
	if isErr || res["ok"] != true || control.listed.creator != "a_impl" || control.listed.limit != 25 {
		t.Fatalf("default list = %v, control = %+v", res, control.listed)
	}
	res, isErr = call(t, impl, "list_tasks", map[string]any{"limit": 101})
	if !isErr || res["error"] != "validation" {
		t.Fatalf("oversized list = %v", res)
	}

	res, isErr = call(t, impl, "get_task", map[string]any{"task_id": "tk_mine"})
	if isErr || res["ok"] != true || control.read.taskID != "tk_mine" || control.read.creator != "a_impl" {
		t.Fatalf("get_task = %v, control = %+v", res, control.read)
	}
	res, isErr = call(t, impl, "retry_task", map[string]any{"task_id": "tk_mine"})
	if isErr || res["task"].(map[string]any)["state"] != state.TaskReady || control.retried.creator != "a_impl" {
		t.Fatalf("retry_task = %v, control = %+v", res, control.retried)
	}
	res, isErr = call(t, impl, "rearm_task", map[string]any{"task_id": "tk_mine", "arms": []map[string]any{{
		"kind": "signal", "signal_name": "reviewed",
	}}})
	if isErr || len(control.rearmed.arms) != 1 || control.rearmed.arms[0].SignalName != "reviewed" || control.rearmed.creator != "a_impl" {
		t.Fatalf("rearm_task = %v, control = %+v", res, control.rearmed)
	}

	control.err = &ToolError{Code: "task_not_found", Message: "No such task."}
	unknown, unknownErr := call(t, impl, "get_task", map[string]any{"task_id": "tk_unknown"})
	unauthorized, unauthorizedErr := call(t, impl, "get_task", map[string]any{"task_id": "tk_other"})
	if !unknownErr || !unauthorizedErr || unknown["error"] != unauthorized["error"] || unknown["message"] != unauthorized["message"] {
		t.Fatalf("unknown = %v, unauthorized = %v", unknown, unauthorized)
	}
}

// FS-16.R10, R11 / TS-10.R12 — an assignee reads a task's attached reference
// through a work-derived route: no direct grant is created, the route survives
// the task finishing, it does not depend on the global share list, and deleting
// the task ends it while leaving the canonical reference intact.
func TestAnAssigneeReadsAttachedContextWithoutAGrant(t *testing.T) {
	f := newContextFixture(t)
	liveAgent(t, f.store, "a_owner", "Atlas", "implementer", "my-app")
	liveAgent(t, f.store, "a_worker", "Nova", "reviewer", "my-app")
	f.transcriptEvents(t, "a_owner",
		contextEvent(t, runtime.EvUserPrompt, runtime.UserPromptData{Text: "assess the migration"}),
		contextEvent(t, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "the migration is forward-only"}),
	)
	f.srv.RegisterSession("tok-owner", "a_owner", "gen-owner")
	f.srv.RegisterSession("tok-worker", "a_worker", "gen-a_worker")

	// The owner shares with itself only to mint a canonical reference; the worker
	// is deliberately given no grant.
	owner := connect(t, f.srv, "tok-owner")
	shared, isErr := call(t, owner, "share_context", map[string]any{
		"to": "implementer@my-app", "source": "current_turn", "label": "migration analysis",
	})
	if isErr || shared["ok"] != true {
		t.Fatalf("share_context: %v", shared)
	}
	refID, _ := shared["context_ref_id"].(string)

	worker := connect(t, f.srv, "tok-worker")
	if res, isErr := call(t, worker, "read_context_link", map[string]any{"context_ref_id": refID}); !isErr {
		t.Fatalf("an unrelated agent read the reference: %v", res)
	}

	task := assignTask(t, f.store, "a_worker", "review", "read the analysis", state.TaskRunning)
	if _, err := f.store.DB().Exec(`UPDATE tasks SET started_at = ? WHERE task_id = ?`,
		time.Now().UTC().Format(time.RFC3339), task.TaskID); err != nil {
		t.Fatalf("confirm start: %v", err)
	}
	if err := f.store.AttachTaskContext(task.TaskID, []state.TaskAttachment{
		{ContextRefID: refID, Label: "what to review"},
	}); err != nil {
		t.Fatalf("AttachTaskContext: %v", err)
	}

	res, isErr := call(t, worker, "read_context_link", map[string]any{"context_ref_id": refID})
	if isErr || res["ok"] == false {
		t.Fatalf("assignee read = %v", res)
	}
	if text, _ := res["text"].(string); !strings.Contains(text, "forward-only") {
		t.Fatalf("read text = %q, want the shared span", text)
	}
	// The attachment created no grant, so the worker's own list stays empty.
	list, isErr := call(t, worker, "list_context_links", nil)
	if isErr || len(list["links"].([]any)) != 0 {
		t.Fatalf("attachment appeared on the global share list: %v", list)
	}

	// A terminal outcome does not revoke the route.
	if _, err := f.store.DB().Exec(`UPDATE tasks SET state = ? WHERE task_id = ?`,
		state.TaskFinished, task.TaskID); err != nil {
		t.Fatalf("finish: %v", err)
	}
	if res, isErr := call(t, worker, "read_context_link", map[string]any{"context_ref_id": refID}); isErr {
		t.Fatalf("finishing the task revoked its route: %v", res)
	}

	// Deleting the task ends the route and leaves the reference itself alone.
	if _, err := f.store.DeleteTask(task.TaskID); err != nil {
		t.Fatalf("DeleteTask: %v", err)
	}
	if res, isErr := call(t, worker, "read_context_link", map[string]any{"context_ref_id": refID}); !isErr {
		t.Fatalf("the route outlived its task: %v", res)
	}
	if res, isErr := call(t, owner, "read_context_link", map[string]any{"context_ref_id": refID}); isErr {
		t.Fatalf("deleting a task disturbed the canonical reference: %v", res)
	}
}

// FS-16.A18 (R27) / TS-10 §3 — the scoped tool offers a reasoning effort beside role,
// backend, and model, and hands it to the control plane that validates it.
func TestCreateTaskCarriesTheRequestedEffort(t *testing.T) {
	f := newContextFixture(t)
	liveAgent(t, f.store, "a_impl", "Atlas", "implementer", "my-app")
	f.srv.RegisterSession("tok-impl", "a_impl", "gen-a_impl")
	control := &stubTaskControl{}
	f.srv.SetTaskControl(control)

	impl := connect(t, f.srv, "tok-impl")
	res, isErr := call(t, impl, "create_task", map[string]any{
		"display_name": "think hard", "instruction": "reason about it",
		"role": "implementer", "backend": "claude", "model": "opus", "effort": "high",
		"group": "reviewers",
	})
	if isErr || res["ok"] != true {
		t.Fatalf("create_task = %v", res)
	}
	if got := control.created; got.Effort != "high" || got.Backend != "claude" || got.Model != "opus" {
		t.Fatalf("launch specification = %q/%q/%q, want claude/opus/high", got.Backend, got.Model, got.Effort)
	}
	// FS-16.A34 (R50) — the dashboard group reaches the task control plane.
	if got := control.created.Group; got != "reviewers" {
		t.Fatalf("group = %q, want reviewers", got)
	}
}

// FS-16.A39 (tool part) — create_schedule resolves its target like create_task
// and passes the rule through; pause, resume and delete name the caller as
// creator, and the control plane's not-creator refusal is the stable code.
func TestScheduleToolsCarryTheCallerAsCreator(t *testing.T) {
	f := newContextFixture(t)
	liveAgent(t, f.store, "a_impl", "Atlas", "implementer", "my-app")
	liveAgent(t, f.store, "a_rev", "Nova", "reviewer", "my-app")
	f.srv.RegisterSession("tok-impl", "a_impl", "gen-a_impl")
	f.srv.SetAddressableAgents(func() ([]state.LiveAgent, error) {
		return f.store.AddressableAgents()
	})
	control := &stubTaskControl{}
	f.srv.SetTaskControl(control)
	impl := connect(t, f.srv, "tok-impl")

	res, isErr := call(t, impl, "create_schedule", map[string]any{
		"display_name": "weekly review", "instruction": "review open PRs", "to": "reviewer@my-app",
		"rule": map[string]any{"start_date": "2026-11-01", "times": []string{"09:00"}, "frequency": "weekly",
			"weekdays": []string{"sun"}, "end_kind": "count", "end_count": 3},
		"run_only_on_time": false,
	})
	if isErr || res["ok"] != true || res["schedule_id"] != "sc_new" || res["rule"] != "Daily at 9:00 AM" {
		t.Fatalf("create_schedule = %v", res)
	}
	got := control.schedule
	if got.Template.CreatorAgentID != "a_impl" || got.Template.Project != "my-app" || got.Template.TargetAgentID != "a_rev" {
		t.Fatalf("template = %+v", got.Template)
	}
	if got.Rule.Frequency != "weekly" || got.Rule.EndCount != 3 || got.RunOnlyOnTime == nil || *got.RunOnlyOnTime {
		t.Fatalf("rule = %+v run_only_on_time=%v", got.Rule, got.RunOnlyOnTime)
	}

	for _, tool := range []string{"pause_schedule", "resume_schedule", "delete_schedule"} {
		if res, isErr := call(t, impl, tool, map[string]any{"schedule_id": "sc_7"}); isErr || res["ok"] != true {
			t.Fatalf("%s = %v", tool, res)
		}
	}
	if want := []string{"pause sc_7 a_impl", "resume sc_7 a_impl", "delete sc_7 a_impl"}; strings.Join(control.scheduleOps, ",") != strings.Join(want, ",") {
		t.Fatalf("ops = %v", control.scheduleOps)
	}

	control.err = ErrScheduleNotCreator
	res, isErr = call(t, impl, "pause_schedule", map[string]any{"schedule_id": "sc_other"})
	if !isErr || res["error"] != "not_creator" {
		t.Fatalf("not creator = %v", res)
	}
}
