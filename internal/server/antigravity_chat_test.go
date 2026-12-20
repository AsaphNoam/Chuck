package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func antigravityChatServer(t *testing.T, env map[string]string, proof runtime.AntigravityChatQualification) (*Server, *httptest.Server, sessionResponse) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	srv := testServer(t, true)
	fake := buildFakeACP(t)
	binary, err := os.ReadFile(fake)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(binary)
	agy := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(agy, binary, 0o700); err != nil {
		t.Fatal(err)
	}
	env["PATH"] = filepath.Dir(agy) + ":/usr/bin:/bin"
	env["FAKEACP_ANTIGRAVITY"] = "1"
	env["FAKEACP_AGY_CHAT"] = "1"
	env["FAKEACP_CAPS"] = "1"
	configured := config.DefaultBackends()
	configured.Backends["agy-fixture"] = config.Backend{
		Type: "antigravity-acp", Name: "Antigravity fixture", DefaultModel: "flash", Env: env,
		Models: map[string]config.Model{"flash": {Name: "Flash", Model: "gemini-3.8-flash"}},
	}
	if err := srv.configStore.WriteBackends(configured); err != nil {
		t.Fatal(err)
	}
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Fixture", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	skip := false
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Fixture", SystemPrompt: "Use the isolated fixture.", SkipPermissions: &skip}); err != nil {
		t.Fatal(err)
	}
	proof.Contract = "fake-acp-chat-v1"
	srv.registry.Chat().SetAntigravityChatQualifier(func(path string, args, env []string) runtime.AntigravityChatQualification {
		if path == agy && len(args) > 0 && args[0] == "acp" && slices.Contains(env, "HOME="+home) {
			if data, err := os.ReadFile(path); err == nil && sha256.Sum256(data) == digest {
				return proof
			}
		}
		return runtime.AntigravityChatQualification{}
	})
	ts := httptest.NewServer(srv.routes())
	t.Cleanup(ts.Close)
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })
	res, raw := post(t, ts.URL+"/api/sessions", map[string]string{"role": "impl", "project": "tmpproj", "backend": "agy-fixture"})
	var session sessionResponse
	if res.StatusCode != http.StatusCreated || json.Unmarshal(raw, &session) != nil || session.Running == nil {
		t.Fatalf("launch = %d %s", res.StatusCode, raw)
	}
	return srv, ts, session
}

func TestAntigravityChatOrdinaryReportRetainsOriginThroughApproval(t *testing.T) {
	dir := t.TempDir()
	srv, ts, session := antigravityChatServer(t, map[string]string{"FAKEACP_AGY_REPORT_DIR": dir},
		runtime.AntigravityChatQualification{Reports: true})
	agent := session.Agent.AgentID
	generation := srv.registry.Generation(agent)
	token := readMessagingToken(t, srv, agent)
	identity, ok := srv.messaging.LookupSession(token)
	if !ok || !identity.StrictReports || identity.Generation != generation {
		t.Fatalf("registration = %+v", identity)
	}
	cs := connectContextMCP(t, ts, token)
	waitPermission := func() {
		t.Helper()
		waitStatus(t, srv, agent, "waiting_input")
	}
	decide := func(decision string) {
		t.Helper()
		res, raw := post(t, ts.URL+"/api/sessions/"+agent+"/permission", map[string]string{"tool_call_id": "agy_report", "decision": decision})
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s = %d %s", decision, res.StatusCode, raw)
		}
	}
	start := func(name string) state.Task {
		t.Helper()
		task := newAgentTask(t, srv, agent, name)
		srv.dispatchReadyTasks(t.Context())
		running := waitTaskState(t, srv, task.TaskID, state.TaskRunning)
		waitPermission()
		if running.AssignedGeneration != generation || running.ExecutionTurn == "" || running.RuntimeClaim != state.ClaimBorrowed {
			t.Fatalf("assignment = %+v", running)
		}
		return running
	}
	path := func(task state.Task) string { return filepath.Join(dir, task.TaskID+"-"+task.ExecutionTurn) }
	approved := func(task state.Task) map[string]any {
		t.Helper()
		decide("approve")
		file := path(task)
		var args map[string]any
		waitFor(t, func() bool {
			raw, err := os.ReadFile(file)
			return err == nil && json.Unmarshal(raw, &args) == nil
		})
		if args["execution_handle"] != task.ExecutionHandle || args["execution_turn"] != task.ExecutionTurn {
			t.Fatalf("provider retained the wrong execution: %v", args)
		}
		return args
	}
	cancelTask := func(task state.Task) {
		t.Helper()
		res, raw := post(t, ts.URL+"/api/tasks/"+task.TaskID+"/cancel", nil)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("cancel = %d %s", res.StatusCode, raw)
		}
		waitTurnReleased(t, srv, agent)
	}
	noResult := func(task state.Task) {
		t.Helper()
		if result, err := srv.stateStore.ReadWorkResult(state.SourceTask, task.TaskID); !errors.Is(err, state.ErrNotFound) {
			t.Fatalf("unexpected result for %s: %+v %v", task.TaskID, result, err)
		}
		got, err := srv.stateStore.ReadTask(task.TaskID)
		if err != nil || got.PendingRelease || got.State == state.TaskFinished || got.Outcome == "success" {
			t.Fatalf("unexpected settlement for %s: %+v %v", task.TaskID, got, err)
		}
	}
	refuse := func(args map[string]any, task state.Task) {
		t.Helper()
		if body, isError := callContextTool(t, cs, "report_task_result", args); !isError {
			t.Fatalf("unexpected acceptance: %v", body)
		}
		noResult(task)
	}

	denied := start("denied")
	decide("deny")
	waitTurnReleased(t, srv, agent)
	if _, err := os.Stat(path(denied)); !os.IsNotExist(err) {
		t.Fatalf("denied tool crossed approval: %v", err)
	}
	noResult(denied)
	cancelTask(denied)
	cancelled := start("cancel at approval")
	cancelTask(cancelled)
	if _, err := os.Stat(path(cancelled)); !os.IsNotExist(err) {
		t.Fatalf("cancelled tool crossed approval: %v", err)
	}

	original := start("original")
	originalDependent := newDependentTask(t, srv, "wait for original", state.SourceTask, original.TaskID)
	stale := approved(original)
	cancelTask(original)
	if body, isError := callContextTool(t, cs, "report_task_result", stale); !isError {
		t.Fatalf("cancelled report accepted: %v", body)
	}
	if result, err := srv.stateStore.ReadWorkResult(state.SourceTask, original.TaskID); err != nil || result.Outcome != state.OutcomeCancelled {
		t.Fatalf("report replaced the cancellation: %+v %v", result, err)
	}
	waitTaskState(t, srv, originalDependent.TaskID, state.TaskDependencyFailed)
	next := start("replacement")
	dependent := newDependentTask(t, srv, "wait for replacement", state.SourceTask, next.TaskID)
	refuse(stale, next)
	refuse(map[string]any{"outcome": "success", "summary": "unbound"}, next)
	refuse(map[string]any{"outcome": "success", "summary": "mismatched", "execution_handle": next.ExecutionHandle, "execution_turn": original.ExecutionTurn}, next)
	previous := approved(next)
	if err := os.WriteFile(path(next)+".finish", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitTurnReleased(t, srv, agent)
	if err := srv.registry.ContinueSettledChat(agent, generation, func(string) (string, error) { return "Continue fixture work", nil }); err != nil {
		t.Fatal(err)
	}
	waitPermission()
	current, err := srv.stateStore.ReadTask(next.TaskID)
	if err != nil || current.ExecutionHandle != next.ExecutionHandle || current.ExecutionTurn == next.ExecutionTurn {
		t.Fatalf("continuation did not claim a new turn: %+v %v", current, err)
	}
	refuse(previous, current)
	waitTaskState(t, srv, dependent.TaskID, state.TaskArmed)
	args := approved(current)
	if body, isError := callContextTool(t, cs, "report_task_result", args); isError || body["ok"] != true {
		t.Fatalf("current report: %v", body)
	}
	finished, err := srv.stateStore.ReadTask(current.TaskID)
	if err != nil || finished.State != state.TaskFinished || !finished.PendingRelease || finished.Outcome != "success" {
		t.Fatalf("result and release were not committed together: %+v %v", finished, err)
	}
	if work, err := srv.stateStore.ReadWorkResult(state.SourceTask, current.TaskID); err != nil || work.Outcome != "success" {
		t.Fatalf("work result = %+v %v", work, err)
	}
	waitTaskState(t, srv, dependent.TaskID, state.TaskReady)
	if body, isError := callContextTool(t, cs, "report_task_result", args); !isError {
		t.Fatalf("repeat accepted: %v", body)
	}
	if err := os.WriteFile(path(current)+".finish", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitTurnReleased(t, srv, agent)
	waitFor(t, func() bool {
		task, err := srv.stateStore.ReadTask(current.TaskID)
		return err == nil && !task.PendingRelease
	})
	if live := srv.registry.Generation(agent); live != generation {
		t.Fatalf("borrowed agent was released with its task: %q", live)
	}
}
