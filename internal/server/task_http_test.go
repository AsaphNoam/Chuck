package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/bus"
	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/pipeline"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func decodeTask(t *testing.T, body []byte) state.Task {
	t.Helper()
	var task state.Task
	if err := json.Unmarshal(body, &task); err != nil {
		t.Fatalf("decode task: %v (%s)", err, body)
	}
	return task
}

// FS-16.R1, R5, R12 / TS-03.R28 — a person creates dependent work over the local
// API. A task with no arms is ready at once; one armed on another task waits.
func TestCreateAndReadTasksOverHTTP(t *testing.T) {
	_, ts := wakeTestServer(t)

	resp, body := post(t, ts.URL+"/api/tasks", map[string]any{
		"project": "tmpproj", "display_name": "first", "instruction": "do the first thing",
		"target_kind": "launch", "role": "impl",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d: %s", resp.StatusCode, body)
	}
	first := decodeTask(t, body)
	if first.State != state.TaskReady || first.CreatedByKind != "person" {
		t.Fatalf("created task = %s by %q, want ready and person-created", first.State, first.CreatedByKind)
	}

	resp, body = post(t, ts.URL+"/api/tasks", map[string]any{
		"project": "tmpproj", "display_name": "second", "instruction": "then the second",
		"target_kind": "launch", "role": "impl",
		"arms": []map[string]any{{
			"kind": "work_result", "source_kind": "task", "source_id": first.TaskID,
			"satisfying_outcomes": []string{"success"},
		}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create dependent status = %d: %s", resp.StatusCode, body)
	}
	second := decodeTask(t, body)
	if second.State != state.TaskArmed || len(second.Arms) != 1 {
		t.Fatalf("dependent = %s with %d arms, want armed with one", second.State, len(second.Arms))
	}

	res, err := http.Get(ts.URL + "/api/tasks?project=tmpproj")
	if err != nil {
		t.Fatalf("GET tasks: %v", err)
	}
	defer res.Body.Close()
	var list struct {
		Tasks []taskDetailResponse `json:"tasks"`
	}
	if err := json.NewDecoder(res.Body).Decode(&list); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(list.Tasks) != 2 {
		t.Fatalf("listed %d tasks, want 2", len(list.Tasks))
	}
	for _, task := range list.Tasks {
		if task.Attachments == nil {
			t.Fatalf("attachments serialized as null for %s", task.TaskID)
		}
	}

	res, err = http.Get(ts.URL + "/api/tasks/" + second.TaskID)
	if err != nil {
		t.Fatalf("GET task: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("detail status = %d", res.StatusCode)
	}
}

// FS-16.R15, R20 / TS-03.R3 — every invalid authoring request is a typed error
// in the shared envelope and creates nothing.
func TestCreateTaskRejectionsAreTypedAndAtomic(t *testing.T) {
	srv, ts := wakeTestServer(t)
	_, body := post(t, ts.URL+"/api/tasks", map[string]any{
		"project": "tmpproj", "display_name": "anchor", "instruction": "anchor",
		"target_kind": "launch", "role": "impl",
	})
	anchor := decodeTask(t, body)

	cases := []struct {
		name    string
		request map[string]any
		want    int
	}{
		{"no project", map[string]any{"display_name": "x", "instruction": "x", "target_kind": "launch", "role": "impl"}, 422},
		{"unknown project", map[string]any{"project": "nope", "display_name": "x", "instruction": "x", "target_kind": "launch", "role": "impl"}, 404},
		{"no instruction", map[string]any{"project": "tmpproj", "display_name": "x", "target_kind": "launch", "role": "impl"}, 422},
		{"unknown role", map[string]any{"project": "tmpproj", "display_name": "x", "instruction": "x", "target_kind": "launch", "role": "ghost"}, 404},
		{"unknown target kind", map[string]any{"project": "tmpproj", "display_name": "x", "instruction": "x", "target_kind": "whatever"}, 422},
		{"unknown target agent", map[string]any{"project": "tmpproj", "display_name": "x", "instruction": "x", "target_kind": "agent", "target_agent_id": "a_ghost"}, 404},
		{"unknown context attachment", map[string]any{"project": "tmpproj", "display_name": "x", "instruction": "x", "target_kind": "launch", "role": "impl", "attachments": []map[string]any{{"context_ref_id": "cx_ghost"}}}, 422},
		{"arm with no source", map[string]any{"project": "tmpproj", "display_name": "x", "instruction": "x", "target_kind": "launch", "role": "impl",
			"arms": []map[string]any{{"kind": "work_result", "source_kind": "task", "satisfying_outcomes": []string{"success"}}}}, 422},
		{"arm with an empty outcome set", map[string]any{"project": "tmpproj", "display_name": "x", "instruction": "x", "target_kind": "launch", "role": "impl",
			"arms": []map[string]any{{"kind": "work_result", "source_kind": "task", "source_id": anchor.TaskID}}}, 422},
		{"arm on an unknown task", map[string]any{"project": "tmpproj", "display_name": "x", "instruction": "x", "target_kind": "launch", "role": "impl",
			"arms": []map[string]any{{"kind": "work_result", "source_kind": "task", "source_id": "tk_ghost", "satisfying_outcomes": []string{"success"}}}}, 422},
		{"signal arm with no name", map[string]any{"project": "tmpproj", "display_name": "x", "instruction": "x", "target_kind": "launch", "role": "impl",
			"arms": []map[string]any{{"kind": "signal"}}}, 422},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := post(t, ts.URL+"/api/tasks", tc.request)
			if resp.StatusCode != tc.want {
				t.Fatalf("status = %d, want %d: %s", resp.StatusCode, tc.want, body)
			}
			if code := apiErrorCode(t, body); code == "" {
				t.Fatalf("rejection carried no typed code: %s", body)
			}
		})
	}
	tasks, err := srv.stateStore.ListTasks("tmpproj")
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("rejected creates left %d tasks, want only the anchor", len(tasks))
	}
}

// FS-16.R9 — firing a signal releases every arm waiting on that name in that
// project at that moment, and firing an unwatched name succeeds and changes
// nothing.
func TestUnknownTaskAttachmentUsesContextWording(t *testing.T) {
	_, ts := wakeTestServer(t)
	resp, body := post(t, ts.URL+"/api/tasks", map[string]any{
		"project": "tmpproj", "display_name": "x", "instruction": "x",
		"target_kind": "launch", "role": "impl",
		"attachments": []map[string]any{{"context_ref_id": "cx_ghost"}},
	})
	if resp.StatusCode != 422 {
		t.Fatalf("status = %d: %s", resp.StatusCode, body)
	}
	response := string(body)
	if !strings.Contains(response, `"code":"context_not_found"`) ||
		!strings.Contains(response, `"message":"unknown context reference"`) || strings.Contains(response, "arm") {
		t.Fatalf("attachment refusal = %s", body)
	}
}

func TestFiringASignalReleasesItsArms(t *testing.T) {
	srv, ts := wakeTestServer(t)
	_, body := post(t, ts.URL+"/api/tasks", map[string]any{
		"project": "tmpproj", "display_name": "waiting on ci", "instruction": "ship it",
		"target_kind": "launch", "role": "impl",
		"arms": []map[string]any{{"kind": "signal", "signal_name": "ci-green"}},
	})
	task := decodeTask(t, body)
	if task.State != state.TaskArmed {
		t.Fatalf("signal-armed task = %s, want armed", task.State)
	}

	resp, body := post(t, ts.URL+"/api/signals", map[string]any{"project": "tmpproj", "name": "nobody-waits"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fire unwatched status = %d: %s", resp.StatusCode, body)
	}
	if still, err := srv.stateStore.ReadTask(task.TaskID); err != nil || still.State != state.TaskArmed {
		t.Fatalf("an unwatched signal changed %+v, %v", still, err)
	}

	resp, body = post(t, ts.URL+"/api/signals", map[string]any{"project": "tmpproj", "name": "ci-green"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fire status = %d: %s", resp.StatusCode, body)
	}
	released, err := srv.stateStore.ReadTask(task.TaskID)
	if err != nil {
		t.Fatalf("ReadTask: %v", err)
	}
	if released.State != state.TaskReady {
		t.Fatalf("task = %s after its signal fired, want ready", released.State)
	}

	resp, body = post(t, ts.URL+"/api/signals", map[string]any{"project": "ghost", "name": "ci-green"})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("signal outside a known project = %d: %s", resp.StatusCode, body)
	}
}

// createTaskHTTP creates a task over the API and returns it.
func createTaskHTTP(t *testing.T, ts *httptest.Server, body map[string]any) state.Task {
	t.Helper()
	resp, raw := post(t, ts.URL+"/api/tasks", body)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d: %s", resp.StatusCode, raw)
	}
	return decodeTask(t, raw)
}

func launchTaskBody(name string) map[string]any {
	return map[string]any{
		"project": "tmpproj", "display_name": name, "instruction": "do " + name,
		"target_kind": "launch", "role": "impl",
	}
}

// FS-16.R3, R4 — cancelling is the host's own outcome. It resolves the work,
// releases the runtime the task brought up, and resolves dependents rather than
// leaving them waiting for a result that will never come.
func TestCancellingATaskFinishesItAndReleasesItsRuntime(t *testing.T) {
	srv, ts := wakeTestServer(t)
	task := createTaskHTTP(t, ts, launchTaskBody("cancel me"))
	dependent := createTaskHTTP(t, ts, map[string]any{
		"project": "tmpproj", "display_name": "after", "instruction": "after it succeeds",
		"target_kind": "launch", "role": "impl",
		"arms": []map[string]any{{
			"kind": "work_result", "source_kind": "task", "source_id": task.TaskID,
			"satisfying_outcomes": []string{"success"},
		}},
	})
	srv.dispatchReadyTasks(context.Background())
	running := waitTaskState(t, srv, task.TaskID, state.TaskRunning)

	resp, body := post(t, ts.URL+"/api/tasks/"+task.TaskID+"/cancel", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cancel status = %d: %s", resp.StatusCode, body)
	}
	cancelled := decodeTask(t, body)
	if cancelled.State != state.TaskFinished || cancelled.Outcome != state.OutcomeCancelled {
		t.Fatalf("cancelled task = %s/%s", cancelled.State, cancelled.Outcome)
	}
	if cancelled.OutcomeSource != "" {
		t.Fatalf("cancel recorded a reporter %q; it is host-written", cancelled.OutcomeSource)
	}
	if !cancelled.PendingRelease && cancelled.RuntimeClaim != "" {
		t.Fatalf("cancel dropped the release intent while still holding a claim: %+v", cancelled)
	}
	// The stop follows the commit and cannot be part of it, so the response promises the
	// terminal state and an intent that is either already discharged or standing for
	// recovery to finish (FS-16.R4, TS-10.R19). A cancel that lands while the task's own
	// launch still holds the lifecycle claim gets its stop refused, which is why this
	// asserts the released state rather than reading it off the response: driving the
	// recovery backstop is a no-op once the cancel's own stop has succeeded.
	released := srv.rereadTask(state.Task{TaskID: task.TaskID})
	for deadline := time.Now().Add(15 * time.Second); released.PendingRelease; {
		if time.Now().After(deadline) {
			t.Fatalf("cancel left the release unfinished: %+v", released)
		}
		srv.finishInterruptedRelease(context.Background(), released)
		released = srv.rereadTask(state.Task{TaskID: task.TaskID})
		time.Sleep(20 * time.Millisecond)
	}
	if released.RuntimeClaim != "" {
		t.Fatalf("cancel completed the release but kept the claim: %+v", released)
	}
	waitRunning(t, srv, running.AssignedAgentID, false)

	parked, err := srv.stateStore.ReadTask(dependent.TaskID)
	if err != nil {
		t.Fatalf("ReadTask: %v", err)
	}
	if parked.State != state.TaskDependencyFailed {
		t.Fatalf("dependent = %s after its prerequisite was cancelled, want parked", parked.State)
	}

	// A finished task is terminal.
	resp, body = post(t, ts.URL+"/api/tasks/"+task.TaskID+"/cancel", nil)
	if resp.StatusCode != 422 {
		t.Fatalf("second cancel = %d: %s", resp.StatusCode, body)
	}
}

// FS-16.R22 — a person resolves work whose agent went away, and it is marked
// person-recorded. It is rejected in every state where an agent will report or
// where the work never ran.
func TestAPersonRecordsAResultOnlyWhereNoAgentWill(t *testing.T) {
	srv, ts := wakeTestServer(t)
	armed := createTaskHTTP(t, ts, map[string]any{
		"project": "tmpproj", "display_name": "armed", "instruction": "wait",
		"target_kind": "launch", "role": "impl",
		"arms": []map[string]any{{"kind": "signal", "signal_name": "never"}},
	})
	resp, body := post(t, ts.URL+"/api/tasks/"+armed.TaskID+"/result",
		map[string]any{"outcome": "success", "summary": "no"})
	if resp.StatusCode != 422 {
		t.Fatalf("result on an armed task = %d: %s", resp.StatusCode, body)
	}

	task := createTaskHTTP(t, ts, launchTaskBody("abandoned"))
	srv.dispatchReadyTasks(context.Background())
	running := waitTaskSettled(t, srv, task.TaskID)
	if resp, body := post(t, ts.URL+"/api/sessions/"+running.AssignedAgentID+"/stop", nil); resp.StatusCode != 200 {
		t.Fatalf("stop status = %d: %s", resp.StatusCode, body)
	}
	waitTaskState(t, srv, task.TaskID, state.TaskInterrupted)

	resp, body = post(t, ts.URL+"/api/tasks/"+task.TaskID+"/result",
		map[string]any{"outcome": "blocked", "summary": "needs a person"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("person result = %d: %s", resp.StatusCode, body)
	}
	finished := decodeTask(t, body)
	if finished.State != state.TaskFinished || finished.OutcomeSource != "person" {
		t.Fatalf("person result = %s by %q", finished.State, finished.OutcomeSource)
	}
	if result, err := srv.stateStore.ReadWorkResult(state.SourceTask, task.TaskID); err != nil ||
		result.Outcome != state.OutcomeBlocked {
		t.Fatalf("registered result = %+v, %v", result, err)
	}

	resp, body = post(t, ts.URL+"/api/tasks/"+task.TaskID+"/result",
		map[string]any{"outcome": "success", "summary": "changed my mind"})
	if resp.StatusCode != 422 {
		t.Fatalf("second person result = %d: %s", resp.StatusCode, body)
	}
	if apiErrorCode(t, body) == "" {
		t.Fatalf("rejection carried no code: %s", body)
	}
}

// FS-16.R23, R25 — retry and re-arm repair different things and say so. Retry on
// a task parked by an unsatisfiable arm is refused naming re-arm; re-arming it
// onto an already-satisfied prerequisite makes it ready and it starts.
func TestRetryAndRearmRepairDifferentThings(t *testing.T) {
	srv, ts := wakeTestServer(t)
	failing := createTaskHTTP(t, ts, launchTaskBody("will fail"))
	succeeding := createTaskHTTP(t, ts, launchTaskBody("will succeed"))
	dependent := createTaskHTTP(t, ts, map[string]any{
		"project": "tmpproj", "display_name": "dependent", "instruction": "after success",
		"target_kind": "launch", "role": "impl",
		"arms": []map[string]any{{
			"kind": "work_result", "source_kind": "task", "source_id": failing.TaskID,
			"satisfying_outcomes": []string{"success"},
		}},
	})

	// Both prerequisites run and record opposite outcomes.
	for _, prereq := range []struct {
		task    state.Task
		outcome string
	}{{failing, state.OutcomeFailure}, {succeeding, state.OutcomeSuccess}} {
		running := dispatchUntilTaskState(t, srv, prereq.task.TaskID, state.TaskRunning)
		if _, err := srv.stateStore.RecordAgentTaskResult(prereq.task.TaskID,
			running.AssignedAgentID, running.AssignedGeneration, running.ExecutionHandle,
			state.TaskResult{Outcome: prereq.outcome, Summary: "done"}); err != nil {
			t.Fatalf("RecordAgentTaskResult: %v", err)
		}
		srv.taskProgress.evaluateTaskResult(prereq.task.TaskID)
		srv.dispatchTurnEnd(running.AssignedAgentID, running.AssignedGeneration, "")
	}
	parked, err := srv.stateStore.ReadTask(dependent.TaskID)
	if err != nil {
		t.Fatalf("ReadTask: %v", err)
	}
	if parked.State != state.TaskDependencyFailed {
		t.Fatalf("dependent = %s, want parked", parked.State)
	}

	resp, body := post(t, ts.URL+"/api/tasks/"+dependent.TaskID+"/retry", nil)
	if resp.StatusCode != 422 {
		t.Fatalf("retry on an unsatisfiable park = %d: %s", resp.StatusCode, body)
	}
	var envelope struct {
		Error struct {
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if envelope.Error.Details["code"] != "retry_requires_rearm" {
		t.Fatalf("retry refusal = %v, want it to name re-arm", envelope.Error.Details)
	}

	resp, body = post(t, ts.URL+"/api/tasks/"+dependent.TaskID+"/rearm", map[string]any{
		"arms": []map[string]any{{
			"kind": "work_result", "source_kind": "task", "source_id": succeeding.TaskID,
			"satisfying_outcomes": []string{"success"},
		}},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rearm = %d: %s", resp.StatusCode, body)
	}
	rearmed := decodeTask(t, body)
	if rearmed.State != state.TaskReady {
		t.Fatalf("rearmed onto a satisfied prerequisite = %s, want ready", rearmed.State)
	}
	srv.dispatchReadyTasks(context.Background())
	waitTaskState(t, srv, dependent.TaskID, state.TaskRunning)
}

// FS-16.R23, R25 — retry on an interrupted task restores the full allowance and
// runs it again on the assignee it already had, rather than minting a second one.
func TestRetryRunsAgainOnTheSameAssignee(t *testing.T) {
	srv, ts := wakeTestServer(t)
	task := createTaskHTTP(t, ts, launchTaskBody("interrupted"))
	srv.dispatchReadyTasks(context.Background())
	running := waitTaskState(t, srv, task.TaskID, state.TaskRunning)
	first := running.AssignedAgentID
	deadline := time.Now().Add(2 * time.Second)
	for srv.lifecycleInFlight(first) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if srv.lifecycleInFlight(first) {
		t.Fatal("task start lifecycle claim did not settle")
	}

	if resp, body := post(t, ts.URL+"/api/sessions/"+first+"/stop", nil); resp.StatusCode != 200 {
		t.Fatalf("stop status = %d: %s", resp.StatusCode, body)
	}
	waitTaskState(t, srv, task.TaskID, state.TaskInterrupted)

	if err := srv.stateStore.SetAgentsArchived([]string{first}, true); err != nil {
		t.Fatal(err)
	}
	if resp, body := post(t, ts.URL+"/api/tasks/"+task.TaskID+"/retry", nil); resp.StatusCode != http.StatusUnprocessableEntity ||
		!strings.Contains(string(body), `"target_ineligible"`) ||
		!strings.Contains(string(body), "the agent this task was assigned to is archived") {
		t.Fatalf("retry with archived assignee = %d: %s", resp.StatusCode, body)
	}
	if err := srv.stateStore.SetAgentsArchived([]string{first}, false); err != nil {
		t.Fatal(err)
	}
	resp, body := post(t, ts.URL+"/api/tasks/"+task.TaskID+"/retry", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("retry = %d: %s", resp.StatusCode, body)
	}
	if retried := decodeTask(t, body); retried.State != state.TaskReady || retried.StartAttemptCount != 0 {
		t.Fatalf("retried task = %s after %d attempts, want ready with a full allowance",
			retried.State, retried.StartAttemptCount)
	}
	srv.dispatchReadyTasks(context.Background())
	again := waitTaskState(t, srv, task.TaskID, state.TaskRunning)
	if again.AssignedAgentID != first {
		t.Fatalf("retry ran on %q, want the assignee it already had (%q)", again.AssignedAgentID, first)
	}
	if again.AssignedGeneration == running.AssignedGeneration {
		t.Fatalf("retry reused generation %q, want a new one", again.AssignedGeneration)
	}
	if again.RuntimeClaim != state.ClaimWoke {
		t.Fatalf("retry claim = %q, want %q for an agent it woke", again.RuntimeClaim, state.ClaimWoke)
	}
}

// FS-16.R18 / TS-10.R16 — deletion is refused while a task still owns something
// live, removes only its own rows once it does not, and parks only a dependent
// whose arm was still waiting.
func TestDeletionIsRefusedWhileATaskOwnsARuntime(t *testing.T) {
	srv, ts := wakeTestServer(t)
	task := createTaskHTTP(t, ts, launchTaskBody("busy"))
	satisfied := createTaskHTTP(t, ts, launchTaskBody("finishes first"))
	srv.dispatchReadyTasks(context.Background())
	running := waitTaskState(t, srv, task.TaskID, state.TaskRunning)
	satisfiedRunning := waitTaskState(t, srv, satisfied.TaskID, state.TaskRunning)

	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/tasks/"+task.TaskID, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("DELETE: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("delete of a running task = %d, want 409", resp.StatusCode)
	}
	if _, err := srv.stateStore.ReadTask(task.TaskID); err != nil {
		t.Fatalf("a refused delete removed the task: %v", err)
	}

	// A dependent whose arm the prerequisite already satisfied is untouched by
	// that prerequisite's deletion; one still waiting is parked.
	if _, err := srv.stateStore.RecordAgentTaskResult(satisfied.TaskID,
		satisfiedRunning.AssignedAgentID, satisfiedRunning.AssignedGeneration, satisfiedRunning.ExecutionHandle,
		state.TaskResult{Outcome: state.OutcomeSuccess, Summary: "done"}); err != nil {
		t.Fatalf("RecordAgentTaskResult: %v", err)
	}
	srv.dispatchTurnEnd(satisfiedRunning.AssignedAgentID, satisfiedRunning.AssignedGeneration, "")
	settled := createTaskHTTP(t, ts, map[string]any{
		"project": "tmpproj", "display_name": "already satisfied", "instruction": "go",
		"target_kind": "launch", "role": "impl",
		"arms": []map[string]any{{
			"kind": "work_result", "source_kind": "task", "source_id": satisfied.TaskID,
			"satisfying_outcomes": []string{"success"},
		}},
	})
	if settled.State != state.TaskReady {
		t.Fatalf("a task armed on an already-satisfied prerequisite = %s, want ready", settled.State)
	}
	waiting := createTaskHTTP(t, ts, map[string]any{
		"project": "tmpproj", "display_name": "still waiting", "instruction": "go",
		"target_kind": "launch", "role": "impl",
		"arms": []map[string]any{{
			"kind": "work_result", "source_kind": "task", "source_id": task.TaskID,
			"satisfying_outcomes": []string{"success"},
		}},
	})

	if _, err := srv.stateStore.CancelTask(task.TaskID); err != nil {
		t.Fatalf("CancelTask: %v", err)
	}
	srv.finishInterruptedRelease(context.Background(), srv.rereadTask(state.Task{TaskID: task.TaskID}))
	waitRunning(t, srv, running.AssignedAgentID, false)

	req, _ = http.NewRequest(http.MethodDelete, ts.URL+"/api/tasks/"+task.TaskID, nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("DELETE: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete of a released task = %d, want 204", resp.StatusCode)
	}
	if _, err := srv.stateStore.ReadTask(task.TaskID); err == nil {
		t.Fatal("the task survived its deletion")
	}
	// Its agent, and the dependent its result already satisfied, are untouched.
	if _, err := srv.stateStore.ReadAgent(running.AssignedAgentID); err != nil {
		t.Fatalf("deleting a task deleted its agent: %v", err)
	}
	if still, err := srv.stateStore.ReadTask(settled.TaskID); err != nil || still.State != state.TaskReady {
		t.Fatalf("an unrelated dependent changed: %+v, %v", still, err)
	}
	parked, err := srv.stateStore.ReadTask(waiting.TaskID)
	if err != nil {
		t.Fatalf("ReadTask: %v", err)
	}
	if parked.State != state.TaskDependencyFailed {
		t.Fatalf("a dependent still waiting on the deleted task = %s, want parked", parked.State)
	}
}

// FS-16.R14, FS-02.R44 / TS-10.R11 — deleting a parked task publishes a
// task_update after the commit, so every open view (the dashboard's attention
// count included) refetches instead of keeping the deleted task (INV §1).
func TestDeletingATaskPublishesItsRemoval(t *testing.T) {
	srv := testServer(t, true)
	seedPipelineRun(t, srv, "pr_failed")
	parked := newDependentTask(t, srv, "parked", state.SourcePipelineRun, "pr_failed")
	if err := state.RegisterWorkResultTx(srv.stateStore.DB(), state.WorkResult{SourceKind: state.SourcePipelineRun,
		SourceID: "pr_failed", Outcome: state.OutcomeFailure}, time.Now()); err != nil {
		t.Fatal(err)
	}
	srv.PublishPipelineUpdate(pipeline.PipelineUpdate{RunID: "pr_failed", State: "completed"})
	assertDependencyChainParked(t, srv, parked)

	events, unsubscribe := srv.eventBus.Subscribe()
	defer unsubscribe()
	if rec := doJSON(t, srv.routes(), "DELETE", "/api/tasks/"+parked.TaskID, ``); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	for {
		select {
		case event := <-events:
			data, ok := event.Data.(map[string]any)
			if event.Type == "task_update" && ok && data["task_id"] == parked.TaskID {
				if data["deleted"] != true {
					t.Fatalf("deletion event = %v, want deleted", data)
				}
				return
			}
		case <-time.After(time.Second):
			t.Fatal("deleting a task published no task_update")
		}
	}
}

// FS-16.R24 / TS-10.R20, TS-05.R17 — creator provenance is server-derived and
// durable. An agent may cancel work it created, still may after being stopped
// and resumed, and may not cancel a peer's or a person's work.
func TestAgentCancelAuthorityIsTheRecordedCreator(t *testing.T) {
	srv, ts := wakeTestServer(t)
	creator := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	mine, err := srv.CreateAgentTask(messaging.AgentTaskRequest{
		CreatorAgentID: creator, CreatorGeneration: srv.registry.Generation(creator),
		Project: "tmpproj", DisplayName: "mine", Instruction: "do it", Role: "impl",
	})
	if err != nil {
		t.Fatalf("CreateAgentTask: %v", err)
	}
	if mine.CreatedByKind != "agent" || mine.CreatedByAgentID != creator {
		t.Fatalf("creator = %s/%s, want the calling agent", mine.CreatedByKind, mine.CreatedByAgentID)
	}
	if mine.CreatedByGeneration == "" {
		t.Fatal("the creating generation was not recorded as provenance")
	}

	// A peer cannot cancel it, and the refusal says nothing about its existence.
	_, err = srv.CancelAgentTask(mine.TaskID, "a_someone_else")
	var toolErr *messaging.ToolError
	if !errors.As(err, &toolErr) || toolErr.Code != "task_not_found" {
		t.Fatalf("peer cancel = %v, want task_not_found", err)
	}
	// Neither can an agent cancel a person's work.
	theirs := createTaskHTTP(t, ts, launchTaskBody("person's"))
	if _, err := srv.CancelAgentTask(theirs.TaskID, creator); !errors.As(err, &toolErr) ||
		toolErr.Code != "task_not_found" {
		t.Fatalf("cancelling a person's task = %v, want task_not_found", err)
	}

	// The stable id is the authority, so a new generation is not a new principal:
	// stop the creator and cancel with the same id afterwards.
	if resp, body := post(t, ts.URL+"/api/sessions/"+creator+"/stop", nil); resp.StatusCode != 200 {
		t.Fatalf("stop status = %d: %s", resp.StatusCode, body)
	}
	cancelled, err := srv.CancelAgentTask(mine.TaskID, creator)
	if err != nil {
		t.Fatalf("cancel after a stop: %v", err)
	}
	if cancelled.State != state.TaskFinished || cancelled.Outcome != state.OutcomeCancelled {
		t.Fatalf("cancelled = %s/%s", cancelled.State, cancelled.Outcome)
	}
}

func TestAgentTaskControlUsesCreatorAuthorityAndBoundedList(t *testing.T) {
	srv, ts := wakeTestServer(t)
	creator := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	other := launchAndWaitIdle(t, ts, "reviewer", "tmpproj")
	mine, err := srv.CreateAgentTask(messaging.AgentTaskRequest{
		CreatorAgentID: creator, CreatorGeneration: srv.registry.Generation(creator),
		Project: "tmpproj", DisplayName: "mine", Instruction: "do it", Role: "impl",
	})
	if err != nil {
		t.Fatalf("CreateAgentTask: %v", err)
	}
	if _, err := srv.CreateAgentTask(messaging.AgentTaskRequest{
		CreatorAgentID: other, CreatorGeneration: srv.registry.Generation(other),
		Project: "tmpproj", DisplayName: "theirs", Instruction: "do it", Role: "impl",
	}); err != nil {
		t.Fatalf("CreateAgentTask other: %v", err)
	}
	listed, err := srv.ListAgentTasks(creator, 1)
	if err != nil || len(listed) != 1 || listed[0].TaskID != mine.TaskID {
		t.Fatalf("ListAgentTasks = %+v, %v; want only the creator's bounded task", listed, err)
	}
	read, err := srv.ReadAgentTask(mine.TaskID, creator)
	if err != nil || read.TaskID != mine.TaskID {
		t.Fatalf("ReadAgentTask = %+v, %v", read, err)
	}
	_, unauthorizedErr := srv.ReadAgentTask(mine.TaskID, other)
	_, unknownErr := srv.ReadAgentTask("tk_missing", other)
	var unauthorized, unknown *messaging.ToolError
	if !errors.As(unauthorizedErr, &unauthorized) || !errors.As(unknownErr, &unknown) ||
		unauthorized.Code != unknown.Code || unauthorized.Message != unknown.Message {
		t.Fatalf("unauthorized = %v, unknown = %v", unauthorizedErr, unknownErr)
	}
	arms := []state.TaskArm{{
		Kind: state.ArmSignal, SignalName: "reviewed",
	}}
	events, unsubscribe := srv.eventBus.Subscribe()
	defer unsubscribe()

	_, err = srv.RearmAgentTask(mine.TaskID, other, arms)
	if !errors.As(err, &unauthorized) || unauthorized.Code != "task_not_found" || unauthorized.Message != "No such task." {
		t.Fatalf("unauthorized re-arm = %v, want masked absence", err)
	}
	rearmed, err := srv.RearmAgentTask(mine.TaskID, creator, arms)
	if err != nil || rearmed.State != state.TaskArmed || len(rearmed.Arms) != 1 {
		t.Fatalf("RearmAgentTask = %+v, %v", rearmed, err)
	}
	requireTaskUpdate(t, events, srv, mine.TaskID, state.TaskArmed, "")
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state = ?, attention_reason = ?, assigned_agent_id = 'a_missing' WHERE task_id = ?`,
		state.TaskInterrupted, "agent stopped", mine.TaskID); err != nil {
		t.Fatalf("park task for retry: %v", err)
	}
	_, err = srv.RetryAgentTask(mine.TaskID, other)
	if !errors.As(err, &unauthorized) || unauthorized.Code != "task_not_found" || unauthorized.Message != "No such task." {
		t.Fatalf("unauthorized retry = %v, want masked absence", err)
	}
	_, err = srv.RetryAgentTask(mine.TaskID, creator)
	var ineligible *messaging.ToolError
	if !errors.As(err, &ineligible) || ineligible.Code != "target_ineligible" ||
		ineligible.Message != "the agent this task was assigned to no longer exists" {
		t.Fatalf("retry with missing assignee = %v, want target_ineligible", err)
	}
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET assigned_agent_id = '' WHERE task_id = ?`, mine.TaskID); err != nil {
		t.Fatal(err)
	}
	retried, err := srv.RetryAgentTask(mine.TaskID, creator)
	if err != nil || retried.State != state.TaskReady || len(retried.Arms) != 1 ||
		retried.Arms[0].SignalName != "reviewed" {
		t.Fatalf("RetryAgentTask = %+v, %v", retried, err)
	}
	requireTaskUpdate(t, events, srv, mine.TaskID, state.TaskReady, "")
}

// TS-09.R39/R41/R49, FS-14.R73 — a standing stage owner controls the work its
// stage owns even when it did not create it: the host creates the dedicated
// coordinator, and a replacement owner inherits retained predecessor work.
// Creator-only authority refused the owner exactly the delegation workflow its
// stage requires, while unrelated callers must still be refused.
func TestStandingStageOwnerControlsManagedWorkItDidNotCreate(t *testing.T) {
	srv, ts := wakeTestServer(t)
	owner := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	stranger := launchAndWaitIdle(t, ts, "reviewer", "tmpproj")
	now := time.Now().UTC()
	runID, err := srv.stateStore.NewPipelineRunID()
	if err != nil {
		t.Fatal(err)
	}
	stageTaskID, err := srv.stateStore.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.stateStore.CreatePipelineRun(state.CreatePipelineRunParams{Run: state.PipelineRunRecord{
		RunID: runID, TemplateID: "quality", TemplateSnapshot: json.RawMessage(`{"version":2}`),
		DisplayName: "Quality", Project: "tmpproj", Goal: "ship", Inputs: json.RawMessage(`{}`),
		Assignments: json.RawMessage(`{}`), State: "queued", Revision: 1,
		PendingAction: "dispatch_stage_task", CurrentStageID: "implement", CreatedAt: now, UpdatedAt: now,
	}, RequestID: "managed-control", RequestHash: "hash", InitialStageTask: &state.CreatePipelineStageTaskParams{
		RunID: runID, ExpectedRevision: 1, StageIndex: 0, AttemptNumber: 1, StageID: "implement",
		Task: state.Task{TaskID: stageTaskID, Project: "tmpproj", DisplayName: "Implement",
			Instruction: "implement", TargetKind: state.TargetLaunch, Role: "impl", CreatedByKind: "pipeline"},
		Coordinator: &state.Task{TaskID: "tk_managed", Project: "tmpproj", DisplayName: "Implement coordinator",
			Instruction: "coordinate", TargetKind: state.TargetLaunch, Role: "impl", CreatedByKind: "pipeline_coordinator"},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state = ?, assigned_agent_id = ? WHERE task_id = ?`,
		state.TaskRunning, owner, stageTaskID); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.BindPipelineStageTaskStandingAgent(stageTaskID, owner); err != nil {
		t.Fatal(err)
	}

	read, err := srv.ReadAgentTask("tk_managed", owner)
	if err != nil || read.TaskID != "tk_managed" {
		t.Fatalf("standing owner reading its managed child = %+v, %v", read, err)
	}
	_, unauthorizedErr := srv.ReadAgentTask("tk_managed", stranger)
	_, unknownErr := srv.ReadAgentTask("tk_missing", stranger)
	var unauthorized, unknown *messaging.ToolError
	if !errors.As(unauthorizedErr, &unauthorized) || !errors.As(unknownErr, &unknown) ||
		unauthorized.Code != unknown.Code || unauthorized.Message != unknown.Message {
		t.Fatalf("unauthorized = %v, unknown = %v", unauthorizedErr, unknownErr)
	}
	// The stage task itself is not generic-control surface (TS-09.R41).
	if _, err := srv.ReadAgentTask(stageTaskID, owner); err == nil {
		t.Fatal("the standing stage task was reachable through generic task control")
	}
	cancelled, err := srv.CancelAgentTask("tk_managed", owner)
	if err != nil || cancelled.Outcome != state.OutcomeCancelled {
		t.Fatalf("standing owner cancelling its managed child = %+v, %v", cancelled, err)
	}
}

// TS-09.R17/R40, INV §1/§2 — an accepted stage result moves its run, and that
// run update was discarded at the tool surface, so every connected client kept
// showing the pre-report run until something unrelated happened to publish.
// Deciding a stage report belongs to the plane that owns runs, and that plane
// republishes what the commit changed.
func TestAcceptedStageResultPublishesItsRunUpdate(t *testing.T) {
	srv, ts := wakeTestServer(t)
	owner := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	now := time.Now().UTC()
	runID, err := srv.stateStore.NewPipelineRunID()
	if err != nil {
		t.Fatal(err)
	}
	stageTaskID, err := srv.stateStore.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.stateStore.CreatePipelineRun(state.CreatePipelineRunParams{Run: state.PipelineRunRecord{
		RunID: runID, TemplateID: "quality", TemplateSnapshot: json.RawMessage(`{"version":2}`),
		DisplayName: "Quality", Project: "tmpproj", Goal: "ship", Inputs: json.RawMessage(`{}`),
		Assignments: json.RawMessage(`{}`), State: "queued", Revision: 1,
		PendingAction: "dispatch_stage_task", CurrentStageID: "implement", CreatedAt: now, UpdatedAt: now,
	}, RequestID: "report-publish", RequestHash: "hash", InitialStageTask: &state.CreatePipelineStageTaskParams{
		RunID: runID, ExpectedRevision: 1, StageIndex: 0, AttemptNumber: 1, StageID: "implement",
		Task: state.Task{TaskID: stageTaskID, Project: "tmpproj", DisplayName: "Implement",
			Instruction: "implement", TargetKind: state.TargetLaunch, Role: "impl", CreatedByKind: "pipeline"},
	}}); err != nil {
		t.Fatal(err)
	}
	generation := srv.registry.Generation(owner)
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state = ?, assigned_agent_id = ?, assigned_generation = ?, execution_handle = 'ta_pub' WHERE task_id = ?`,
		state.TaskRunning, owner, generation, stageTaskID); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.BindPipelineStageTaskStandingAgent(stageTaskID, owner); err != nil {
		t.Fatal(err)
	}

	events, unsubscribe := srv.eventBus.Subscribe()
	defer unsubscribe()

	finished, err := srv.ReportAgentTaskResult(messaging.AgentTaskResultRequest{
		AgentID: owner, Generation: generation, ExecutionHandle: "ta_pub",
		Result: state.TaskResult{Outcome: state.OutcomeSuccess, Summary: "stage done", Decision: &state.PipelineDecision{Action: state.DecisionComplete, Reason: "goal met"}},
	})
	if err != nil || finished.Outcome != state.OutcomeSuccess {
		t.Fatalf("ReportAgentTaskResult = %+v, %v", finished, err)
	}

	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-events:
			if ev.Type != "pipeline_update" {
				continue
			}
			encoded, err := json.Marshal(ev.Data)
			if err != nil {
				t.Fatal(err)
			}
			var update pipeline.PipelineUpdate
			if err := json.Unmarshal(encoded, &update); err != nil {
				t.Fatal(err)
			}
			if update.RunID != runID || update.State != "finishing" {
				t.Fatalf("published run update = %+v, want the finishing run this report committed", update)
			}
			// The run is published before the stage task it now carries.
			requireTaskUpdate(t, events, srv, stageTaskID, state.TaskFinished, state.OutcomeSuccess)
			return
		case <-deadline:
			t.Fatal("an accepted stage result published no run update")
		}
	}
}

// TS-10.R11, INV §1 — an accepted ordinary result changes only its own task, and
// nothing else republished it: an open Tasks view kept the running row.
func TestAcceptedOrdinaryResultPublishesItsTask(t *testing.T) {
	srv := testServer(t, true)
	taskID := newLaunchTask(t, srv, "ordinary result").TaskID
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state = ?, assigned_agent_id = 'owner', assigned_generation = 'gen', execution_handle = 'handle' WHERE task_id = ?`,
		state.TaskRunning, taskID); err != nil {
		t.Fatal(err)
	}
	events, unsubscribe := srv.eventBus.Subscribe()
	defer unsubscribe()
	if _, err := srv.ReportAgentTaskResult(messaging.AgentTaskResultRequest{
		AgentID: "owner", Generation: "gen", ExecutionHandle: "handle",
		Result: state.TaskResult{Outcome: state.OutcomeSuccess, Summary: "done"},
	}); err != nil {
		t.Fatal(err)
	}
	requireTaskUpdate(t, events, srv, taskID, state.TaskFinished, state.OutcomeSuccess)
}

// requireTaskUpdate checks the committed transition and its publication.
func requireTaskUpdate(t *testing.T, events <-chan bus.Event, srv *Server, taskID, wantState, wantOutcome string) {
	t.Helper()
	stored, err := srv.stateStore.ReadTask(taskID)
	if err != nil || stored.State != wantState || stored.Outcome != wantOutcome {
		t.Fatalf("stored task = %+v, %v", stored, err)
	}
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-events:
			data, ok := ev.Data.(map[string]any)
			if ev.Type != "task_update" || !ok || data["task_id"] != taskID {
				continue
			}
			if data["state"] != stored.State || data["outcome"] != stored.Outcome || data["revision"] != stored.Revision {
				t.Fatalf("task_update = %+v, want stored %s/%s revision %d", data, stored.State, stored.Outcome, stored.Revision)
			}
			return
		case <-deadline:
			t.Fatalf("transition for %s published no task_update", taskID)
		}
	}
}

// FS-14.R37, INV §1 — the dispatcher's confirmed stage start is the run's
// queued → running boundary. The run stayed QUEUED beside a RUNNING attempt,
// even after a refresh, because nothing moved or republished it.
func TestConfirmedStageStartMovesAndPublishesRunningRun(t *testing.T) {
	srv, ts := wakeTestServer(t)
	owner := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	now := time.Now().UTC()
	runID, err := srv.stateStore.NewPipelineRunID()
	if err != nil {
		t.Fatal(err)
	}
	stageTaskID, err := srv.stateStore.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.stateStore.CreatePipelineRun(state.CreatePipelineRunParams{Run: state.PipelineRunRecord{
		RunID: runID, TemplateID: "quality", TemplateSnapshot: json.RawMessage(`{"version":2}`),
		DisplayName: "Quality", Project: "tmpproj", Goal: "ship", Inputs: json.RawMessage(`{}`),
		Assignments: json.RawMessage(`{}`), State: "queued", Revision: 1,
		PendingAction: "dispatch_stage_task", CurrentStageID: "implement", CreatedAt: now, UpdatedAt: now,
	}, RequestID: "start-publish", RequestHash: "hash", InitialStageTask: &state.CreatePipelineStageTaskParams{
		RunID: runID, ExpectedRevision: 1, StageIndex: 0, AttemptNumber: 1, StageID: "implement",
		Task: state.Task{TaskID: stageTaskID, Project: "tmpproj", DisplayName: "Implement",
			Instruction: "implement", TargetKind: state.TargetLaunch, Role: "impl", CreatedByKind: "pipeline"},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.DB().Exec(`UPDATE tasks SET state = ?, assigned_agent_id = ?, start_attempt_id = 'at_start' WHERE task_id = ?`,
		state.TaskStarting, owner, stageTaskID); err != nil {
		t.Fatal(err)
	}

	events, unsubscribe := srv.eventBus.Subscribe()
	defer unsubscribe()
	srv.confirmTaskStart(state.Task{TaskID: stageTaskID, StartAttemptID: "at_start"})

	run, err := srv.stateStore.ReadPipelineRun(runID)
	if err != nil || run.State != "running" {
		t.Fatalf("run after confirmed start = %s, %v; want running", run.State, err)
	}
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-events:
			if ev.Type != "pipeline_update" {
				continue
			}
			encoded, err := json.Marshal(ev.Data)
			if err != nil {
				t.Fatal(err)
			}
			var update pipeline.PipelineUpdate
			if err := json.Unmarshal(encoded, &update); err != nil {
				t.Fatal(err)
			}
			if update.RunID == runID && update.State == "running" && update.Revision == run.Revision {
				return
			}
		case <-deadline:
			t.Fatal("a confirmed stage start published no running run update")
		}
	}
}

// FS-16.R10 / TS-05.R17 — attaching is not a way to reach context: an agent may
// attach only what it can already read, and the attachment grants the assignee a
// work-derived route rather than a direct share.
func TestAnAgentAttachesOnlyContextItCanRead(t *testing.T) {
	srv, ts := wakeTestServer(t)
	creator := launchAndWaitIdle(t, ts, "impl", "tmpproj")

	_, err := srv.CreateAgentTask(messaging.AgentTaskRequest{
		CreatorAgentID: creator, CreatorGeneration: srv.registry.Generation(creator),
		Project: "tmpproj", DisplayName: "with context", Instruction: "read it", Role: "impl",
		Attachments: []state.TaskAttachment{{ContextRefID: "cx_not_mine", Label: "someone else's"}},
	})
	var toolErr *messaging.ToolError
	if !errors.As(err, &toolErr) || toolErr.Code != "validation" {
		t.Fatalf("attaching unreadable context = %v, want a validation refusal", err)
	}
	tasks, err := srv.stateStore.ListTasks("tmpproj")
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if len(tasks) != 0 {
		t.Fatalf("a refused attachment created %d tasks", len(tasks))
	}
}

// FS-16.A18 (R27–R28) / FS-09.R49, A22 / TS-10.R23 — a launch specification is checked
// when the work is created, with the same field-level error and levels list a
// launch returns, and a rejected create stores nothing.
func TestCreateTaskChecksItsLaunchSpecification(t *testing.T) {
	srv, ts := wakeTestServer(t)

	// The status is whatever a launch already returns for that code: an
	// undeclared level is the field-level `invalid_field`, an unknown backend or
	// model is `validation` (FS-09.A22).
	cases := []struct {
		name     string
		request  map[string]any
		wantCode int
		wantWord string
	}{
		{"undeclared effort", map[string]any{"project": "tmpproj", "display_name": "x", "instruction": "x",
			"target_kind": "launch", "role": "impl", "effort": "ludicrous"}, 400, "ludicrous"},
		{"unknown model", map[string]any{"project": "tmpproj", "display_name": "x", "instruction": "x",
			"target_kind": "launch", "role": "impl", "model": "ghost"}, 422, "unknown model"},
		{"unknown backend", map[string]any{"project": "tmpproj", "display_name": "x", "instruction": "x",
			"target_kind": "launch", "role": "impl", "backend": "ghost"}, 422, "unknown backend"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := post(t, ts.URL+"/api/tasks", tc.request)
			if resp.StatusCode != tc.wantCode {
				t.Fatalf("status = %d, want %d: %s", resp.StatusCode, tc.wantCode, body)
			}
			if code := apiErrorCode(t, body); code == "" {
				t.Fatalf("rejection carried no typed code: %s", body)
			}
			if !strings.Contains(string(body), tc.wantWord) {
				t.Fatalf("rejection did not name the bad field value %q: %s", tc.wantWord, body)
			}
		})
	}

	// The creation-time refusal is the launch's own wording, not a second copy:
	// it lists exactly the levels the selected model declares (FS-09.A22).
	_, body := post(t, ts.URL+"/api/tasks", map[string]any{
		"project": "tmpproj", "display_name": "x", "instruction": "x",
		"target_kind": "launch", "role": "impl", "effort": "ludicrous",
	})
	backends, err := srv.configStore.ReadBackends()
	if err != nil {
		t.Fatalf("ReadBackends: %v", err)
	}
	levels := strings.Join(backends.Backends["claude"].Models["sonnet"].Efforts, ", ")
	if !strings.Contains(string(body), levels) {
		t.Fatalf("refusal did not list the model's levels %q: %s", levels, body)
	}

	// A valid specification is accepted and stores the requested level verbatim,
	// so it stays FS-09.R41's explicit request when the task finally starts.
	resp, created := post(t, ts.URL+"/api/tasks", map[string]any{
		"project": "tmpproj", "display_name": "high work", "instruction": "think hard",
		"target_kind": "launch", "role": "impl", "effort": "high",
	})
	if resp.StatusCode != 200 && resp.StatusCode != 201 {
		t.Fatalf("valid effort was refused: %d %s", resp.StatusCode, created)
	}
	task := decodeTask(t, created)
	stored, err := srv.stateStore.ReadTask(task.TaskID)
	if err != nil {
		t.Fatalf("ReadTask: %v", err)
	}
	if stored.Effort != "high" {
		t.Fatalf("stored effort = %q, want %q", stored.Effort, "high")
	}

	tasks, err := srv.stateStore.ListTasks("tmpproj")
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("rejected creates left %d tasks, want only the accepted one", len(tasks))
	}
}

// FS-16.A18 (R27, R20) — an effort named beside an existing agent target is rejected
// rather than silently dropped: that agent already runs at its session's level.
func TestCreateTaskRejectsAnEffortOnAnExistingAgentTarget(t *testing.T) {
	srv, ts := wakeTestServer(t)
	agentID := launchThenStop(t, srv, ts)

	resp, body := post(t, ts.URL+"/api/tasks", map[string]any{
		"project": "tmpproj", "display_name": "x", "instruction": "x",
		"target_kind": "agent", "target_agent_id": agentID, "effort": "high",
	})
	if resp.StatusCode != 422 {
		t.Fatalf("status = %d, want 422: %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "effort") {
		t.Fatalf("refusal did not name the effort field: %s", body)
	}
	tasks, err := srv.stateStore.ListTasks("tmpproj")
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if len(tasks) != 0 {
		t.Fatalf("a rejected create left %d tasks, want none", len(tasks))
	}
}

// FS-16.A18 (R27–R28) / FS-09.R49 / TS-10.R23 — the agent-facing authoring path runs
// the same creation-time check as the HTTP one, over the same shared seam.
func TestAgentCreatedTaskChecksItsLaunchSpecification(t *testing.T) {
	srv, ts := wakeTestServer(t)
	creator := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	base := func() messaging.AgentTaskRequest {
		return messaging.AgentTaskRequest{
			CreatorAgentID: creator, CreatorGeneration: srv.registry.Generation(creator),
			Project: "tmpproj", DisplayName: "x", Instruction: "do it", Role: "impl",
		}
	}

	accepted, err := func() (state.Task, error) {
		req := base()
		req.Effort = "high"
		return srv.CreateAgentTask(req)
	}()
	if err != nil {
		t.Fatalf("a declared level was refused: %v", err)
	}
	if accepted.Effort != "high" {
		t.Fatalf("stored effort = %q, want %q", accepted.Effort, "high")
	}

	for _, tc := range []struct {
		name    string
		mutate  func(*messaging.AgentTaskRequest)
		wantSub string
	}{
		{"undeclared effort", func(r *messaging.AgentTaskRequest) { r.Effort = "ludicrous" }, "ludicrous"},
		{"unknown model", func(r *messaging.AgentTaskRequest) { r.Model = "ghost" }, "unknown model"},
		{"unknown backend", func(r *messaging.AgentTaskRequest) { r.Backend = "ghost" }, "unknown backend"},
		{"effort with an existing target", func(r *messaging.AgentTaskRequest) {
			r.TargetAgentID, r.Effort = creator, "high"
		}, "effort"},
		// FS-16.A34 (R50) — a group only places a newly launched agent.
		{"group with an existing target", func(r *messaging.AgentTaskRequest) {
			r.TargetAgentID, r.Group = creator, "reviewers"
		}, "group"},
		{"reserved group label", func(r *messaging.AgentTaskRequest) { r.Group = "_ungrouped" }, "group"},
		{"oversized group label", func(r *messaging.AgentTaskRequest) { r.Group = strings.Repeat("g", maxGroupRunes+1) }, "group"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := base()
			tc.mutate(&req)
			_, err := srv.CreateAgentTask(req)
			var toolErr *messaging.ToolError
			if !errors.As(err, &toolErr) {
				t.Fatalf("error = %v, want a typed tool error", err)
			}
			if toolErr.Code != "validation" {
				t.Fatalf("code = %q, want %q", toolErr.Code, "validation")
			}
			if !strings.Contains(toolErr.Message, tc.wantSub) {
				t.Fatalf("message %q did not name %q", toolErr.Message, tc.wantSub)
			}
		})
	}

	tasks, err := srv.stateStore.ListTasks("tmpproj")
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("rejected creates left %d tasks, want only the accepted one", len(tasks))
	}
}

// FS-16.A35/A36 (HTTP and tick) — start_at becomes the task's time arm in
// either accepted form; a past start is refused without writing a task. A start
// first observed ten minutes late parks with Run only on time on, taking its
// dependent with it, and starts marked late with it off.
func TestStartAtArmsTasksAndTheTickSettlesLateStarts(t *testing.T) {
	srv, ts := wakeTestServer(t)
	future := time.Now().Add(time.Hour)

	withStart := func(name, startAt string, onTime *bool) map[string]any {
		body := launchTaskBody(name)
		body["start_at"] = startAt
		if onTime != nil {
			body["run_only_on_time"] = *onTime
		}
		return body
	}
	off := false
	strict := createTaskHTTP(t, ts, withStart("strict", future.Format(time.RFC3339), nil))
	lenient := createTaskHTTP(t, ts, withStart("lenient", future.In(time.Local).Format("2006-01-02T15:04"), &off))
	if strict.State != state.TaskArmed || len(strict.Arms) != 1 || strict.Arms[0].Kind != state.ArmTime || !strict.Arms[0].OnTimeOnly {
		t.Fatalf("strict = %+v", strict)
	}
	if lenient.Arms[0].OnTimeOnly || lenient.Arms[0].DueAt == nil {
		t.Fatalf("lenient arm = %+v", lenient.Arms[0])
	}
	dependent := createTaskHTTP(t, ts, map[string]any{
		"project": "tmpproj", "display_name": "after", "instruction": "after strict",
		"target_kind": "launch", "role": "impl",
		"arms": []map[string]any{{
			"kind": "work_result", "source_kind": "task", "source_id": strict.TaskID,
			"satisfying_outcomes": []string{"success"},
		}},
	})

	resp, body := post(t, ts.URL+"/api/tasks", withStart("past", time.Now().Add(-time.Minute).Format(time.RFC3339), nil))
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(string(body), "invalid_start_time") {
		t.Fatalf("past start = %d: %s", resp.StatusCode, body)
	}
	resp, body = post(t, ts.URL+"/api/tasks", withStart("garbled", "tomorrow at five", nil))
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("garbled start = %d: %s", resp.StatusCode, body)
	}
	tasks, err := srv.stateStore.ListTasks("tmpproj")
	if err != nil || len(tasks) != 3 {
		t.Fatalf("refused creates wrote tasks: %d, %v", len(tasks), err)
	}

	// Chuck was "off" across the start: the instant is first observed ten
	// minutes after it passed.
	if _, err := srv.stateStore.DB().Exec(`UPDATE task_arms SET due_at = ? WHERE kind = 'time'`,
		time.Now().Add(-10*time.Minute).UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	srv.resolveDueTimeArms()

	got, _ := srv.stateStore.ReadTask(strict.TaskID)
	if got.State != state.TaskDependencyFailed || got.AttentionReason != state.MissedStartTimeReason {
		t.Fatalf("strict after missed start = %s %q", got.State, got.AttentionReason)
	}
	if got, _ := srv.stateStore.ReadTask(dependent.TaskID); got.State != state.TaskDependencyFailed {
		t.Fatalf("dependent of a missed start = %s", got.State)
	}
	if got, _ := srv.stateStore.ReadTask(lenient.TaskID); got.State != state.TaskReady || !got.LateStart {
		t.Fatalf("lenient after missed start = %s late=%v", got.State, got.LateStart)
	}
}
