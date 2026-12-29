package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

func antigravityChatServer(t *testing.T, env map[string]string, proof runtime.AntigravityChatQualification, prepare ...func(*Server)) (*Server, *httptest.Server, sessionResponse) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	srv := testServer(t, true)
	for _, fn := range prepare {
		fn(srv)
	}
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
	configured := config.BackendsConfig{Version: 2, Backends: map[string]config.Backend{
		"agy-fixture": {
			Type: "antigravity-acp", Name: "Antigravity fixture", Default: true, DefaultModel: "flash", Env: env,
			Models: map[string]config.Model{"flash": {Name: "Flash", Model: "gemini-3.8-flash"}},
		},
	},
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
	srv.cfg.Port = ts.Listener.Addr().(*net.TCPAddr).Port
	t.Cleanup(ts.Close)
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })
	res, raw := post(t, ts.URL+"/api/sessions", map[string]string{"role": "impl", "project": "tmpproj", "backend": "agy-fixture"})
	var session sessionResponse
	if res.StatusCode != http.StatusCreated || json.Unmarshal(raw, &session) != nil || session.Running == nil {
		t.Fatalf("launch = %d %s", res.StatusCode, raw)
	}
	return srv, ts, session
}

func TestAntigravityChatPairedPhoneStopsOnlyTheBoundTarget(t *testing.T) {
	log := filepath.Join(t.TempDir(), "stop.log")
	srv, desktop, session := antigravityChatServer(t, map[string]string{
		"FAKEACP_SCENARIO": "task_flow", "FAKEACP_STOP_LOG": log,
	}, runtime.AntigravityChatQualification{Stop: true})
	id := session.Agent.AgentID
	res, raw := post(t, desktop.URL+"/api/sessions/"+id+"/prompt", map[string]string{"text": "start fixture command"})
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("prompt = %d %s", res.StatusCode, raw)
	}
	waitFor(t, func() bool {
		return slices.ContainsFunc(readEvents(t, srv, id), func(event runtime.Event) bool {
			return event.Type == runtime.EvTurnEnd
		})
	})
	phone := srv.remoteRoutes(testDomain, testWhoIs(map[string]string{"100.64.0.2:5000": "fixture-phone"}))
	token := pairTestDevice(t, srv, "fixture-phone", "fixture-phone")
	path := "/api/sessions/" + id + "/background-task-stop"
	gen := srv.registry.Generation(id)
	send := func(token, body string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		phone.ServeHTTP(w, phoneRequest(http.MethodPost, path, body, token))
		if w.Code != want {
			t.Fatalf("phone Stop = %d, want %d: %s", w.Code, want, w.Body)
		}
	}
	current := `{"task_id":"task_1","generation":"` + gen + `"}`
	send("", current, http.StatusUnauthorized)
	send(token, `{"task_id":"task_1","generation":"prior"}`, http.StatusNotFound)
	send(token, `{"task_id":"task_1"}`, http.StatusNotFound)
	send(token, `{"task_id":"task_1","generation":"`+gen+`","sessionId":"overridden"}`, http.StatusBadRequest)
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatalf("refused phone action reached ACP: %v", err)
	}
	send(token, current, http.StatusAccepted)
	send(token, current, http.StatusNotFound)
	wire, err := os.ReadFile(log)
	if err != nil || strings.Count(string(wire), "\n") != 1 {
		t.Fatalf("target did not settle exactly once: %q %v", wire, err)
	}
}

type terminalSyncFaultWriter struct {
	*transcript.Writer
	terminal bool
}

func (w *terminalSyncFaultWriter) Append(e runtime.Event) error {
	if antigravityFixtureTaskState(e) == "stopped" {
		w.terminal = true
	}
	return w.Writer.Append(e)
}

func (w *terminalSyncFaultWriter) Sync() error {
	if w.terminal {
		w.terminal = false
		return errors.New("fixture task terminal sync failure")
	}
	return w.Writer.Sync()
}

func antigravityFixtureTaskState(event runtime.Event) string {
	var data runtime.BackgroundTaskData
	if event.Type == runtime.EvBackgroundTaskState && json.Unmarshal(event.Data, &data) == nil && data.TaskID == "task_1" {
		return data.State
	}
	return ""
}

func TestAntigravityChatTerminalSyncFailurePreservesReloadProjection(t *testing.T) {
	srv, desktop, session := antigravityChatServer(t, map[string]string{
		"FAKEACP_SCENARIO": "task_flow",
	}, runtime.AntigravityChatQualification{Stop: true}, func(srv *Server) {
		srv.registry.SetPersistence(srv.configStore.Home(), func(home, id string, meta *runtime.SessionMetaData) (runtime.TranscriptWriter, error) {
			writer, err := transcript.Open(home, id, meta)
			if err != nil {
				return nil, err
			}
			return &terminalSyncFaultWriter{Writer: writer}, nil
		}, srv.indexer)
	})
	id := session.Agent.AgentID
	path := "/api/sessions/" + id
	res, raw := post(t, desktop.URL+path+"/prompt", map[string]string{"text": "start fixture command"})
	if res.StatusCode != http.StatusAccepted {
		t.Fatalf("prompt = %d %s", res.StatusCode, raw)
	}
	waitFor(t, func() bool {
		return slices.ContainsFunc(readEvents(t, srv, id), func(event runtime.Event) bool { return event.Type == runtime.EvTurnEnd })
	})
	res, raw = post(t, desktop.URL+path+"/background-task-stop",
		map[string]string{"task_id": "task_1", "generation": srv.registry.Generation(id)})
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("Stop after sync failure = %d %s", res.StatusCode, raw)
	}
	disk, err := transcript.ReadFile(srv.configStore.Home(), id, transcript.ReadOptions{Raw: true})
	if err != nil || !slices.ContainsFunc(disk, func(e runtime.Event) bool { return antigravityFixtureTaskState(e) == "stopped" }) {
		t.Fatalf("fixture did not write a complete unconfirmed terminal record: %v", err)
	}
	phone := srv.remoteRoutes(testDomain, testWhoIs(map[string]string{"100.64.0.2:5000": "fixture-phone"}))
	token := pairTestDevice(t, srv, "fixture-phone", "fixture-phone")
	check := func(label string) {
		t.Helper()
		for _, surface := range []struct {
			name    string
			handler http.Handler
			request *http.Request
		}{
			{"desktop", srv.routes(), newLocalRequest(http.MethodGet, path+"/transcript", nil)},
			{"paired phone", phone, phoneRequest(http.MethodGet, path+"/transcript", "", token)},
		} {
			response := httptest.NewRecorder()
			surface.handler.ServeHTTP(response, surface.request)
			var body struct{ Events []runtime.Event }
			if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &body) != nil {
				t.Fatalf("%s %s transcript = %d %s", label, surface.name, response.Code, response.Body.String())
			}
			var states []string
			for _, event := range body.Events {
				if value := antigravityFixtureTaskState(event); value != "" {
					states = append(states, value)
				}
			}
			if !slices.Equal(states, []string{"running"}) {
				t.Errorf("%s %s task states = %v, want only the committed running state", label, surface.name, states)
			}
		}
	}
	check("live")
	if err := srv.registry.Stop(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	check("after detach")
}

func TestAntigravityChatOrdinaryReportRetainsOriginThroughApproval(t *testing.T) {
	dir := t.TempDir()
	fresh, load := filepath.Join(dir, "new.json"), filepath.Join(dir, "load.json")
	srv, ts, session := antigravityChatServer(t, map[string]string{
		"FAKEACP_AGY_REPORT_DIR": dir, "FAKEACP_NEW_RAW_DUMP": fresh, "FAKEACP_LOAD_DUMP": load,
	},
		runtime.AntigravityChatQualification{Reports: true})
	agent := session.Agent.AgentID
	generation := srv.registry.Generation(agent)
	token := antigravityChatWireToken(t, fresh, ts.URL)
	identity, ok := srv.messaging.LookupSession(token)
	if !ok || !identity.StrictReports || identity.Generation != generation {
		t.Fatalf("registration = %+v", identity)
	}
	cs := connectContextMCP(t, ts, token)
	list, err := cs.ListTools(t.Context(), nil)
	if err != nil || len(list.Tools) != len(srv.messaging.ToolNames()) {
		t.Fatalf("fixture did not receive the scoped tool inventory: %v", err)
	}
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
	if _, err := srv.stateStore.CancelTask(dependent.TaskID); err != nil {
		t.Fatal(err)
	}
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

	// Retain the post-commit boundary with the result reply and dependent
	// notification both held. The restarted owner must discover both debts.
	interrupted := start("exit at ordinary approval")
	process, err := srv.stateStore.ReadRunning(agent)
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.StopRecordedProcess(process.PID, process.ProcessBirth, runtime.StopGrace); err != nil {
		t.Fatal(err)
	}
	waitTaskState(t, srv, interrupted.TaskID, state.TaskInterrupted)
	waitFor(t, func() bool {
		_, known := srv.messaging.LookupSession(token)
		return !known && !srv.registry.Owns(agent)
	})
	noResult(interrupted)
	if _, err := os.Stat(path(interrupted)); !os.IsNotExist(err) {
		t.Fatalf("interrupted tool crossed approval: %v", err)
	}
	waking := newAgentTask(t, srv, agent, "recover committed result")
	waiter := newDependentTask(t, srv, "wait for recovered result", state.SourceTask, waking.TaskID)
	srv.dispatchReadyTasks(t.Context())
	woken := waitTaskState(t, srv, waking.TaskID, state.TaskRunning)
	waitPermission()
	if woken.AssignedGeneration == generation || woken.RuntimeClaim != state.ClaimWoke {
		t.Fatalf("wake did not bind a new generation: %+v", woken)
	}
	wokenToken := antigravityChatWireToken(t, load, ts.URL)
	if wokenToken == token {
		t.Fatal("wake reused the old scoped registration")
	}
	if _, known := srv.messaging.LookupSession(token); known {
		t.Fatal("old MCP registration survived Stop")
	}
	wokenMCP := connectContextMCP(t, ts, wokenToken)
	wokenTools, err := wokenMCP.ListTools(t.Context(), nil)
	if err != nil || len(wokenTools.Tools) != len(list.Tools) {
		t.Fatalf("wake dropped the scoped tool inventory: %v", err)
	}
	wakeArgs := approved(woken)
	committed := make(chan struct{})
	reply := make(chan struct{})
	releaseReply := sync.OnceFunc(func() { close(reply) })
	defer releaseReply()
	srv.messaging.SetTaskResultSink(func(string) {
		close(committed)
		<-reply
	})
	callCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := wokenMCP.CallTool(callCtx, &mcp.CallToolParams{Name: "report_task_result", Arguments: wakeArgs})
		result <- err
	}()
	select {
	case <-committed:
	case <-time.After(5 * time.Second):
		t.Fatal("report never committed")
	}
	cancel()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("cancelled MCP caller received a reply")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("MCP cancellation did not return")
	}
	releaseReply()
	pending, err := srv.stateStore.ReadTask(woken.TaskID)
	if err != nil || !pending.PendingRelease || pending.Outcome != state.OutcomeSuccess {
		t.Fatalf("lost reply left no durable result and release: %+v %v", pending, err)
	}
	waitTaskState(t, srv, waiter.TaskID, state.TaskArmed)
	srv.registry.SetEventSink(nil)
	srv.registry.Shutdown(t.Context())
	srv.execution.TeardownAgentRegistration(agent, "")
	reopened, err := state.Open(srv.configStore.Home())
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	restarted := New(srv.configStore, reopened, runtime.NewRegistry(reopened), srv.cfg, srv.log)
	if err := restarted.tasks.RecoverTasks(t.Context()); err != nil {
		t.Fatal(err)
	}
	recovered, err := reopened.ReadTask(woken.TaskID)
	if err != nil || recovered.PendingRelease || recovered.Outcome != state.OutcomeSuccess || recovered.State != state.TaskFinished {
		t.Fatalf("restart did not preserve the one committed result and finish release: %+v %v", recovered, err)
	}
	wokenDependent, err := reopened.ReadTask(waiter.TaskID)
	if err != nil || wokenDependent.State != state.TaskReady {
		t.Fatalf("restart did not release the dependent from the durable result: %+v %v", wokenDependent, err)
	}
}

func antigravityChatWireToken(t *testing.T, file, serverURL string) string {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var frame struct {
		Servers []struct {
			Name, Type, URL string
			Headers         []struct{ Name, Value string }
		} `json:"mcpServers"`
	}
	if json.Unmarshal(raw, &frame) != nil || len(frame.Servers) != 1 {
		t.Fatal("want exactly one scoped server in the provider session request")
	}
	server := frame.Servers[0]
	if server.Name != messagingMCPName || server.Type != "http" || server.URL != serverURL+"/mcp" {
		t.Fatal("invalid scoped server in provider session request")
	}
	for _, header := range server.Headers {
		if header.Name == messaging.TokenHeader && header.Value != "" {
			return header.Value
		}
	}
	t.Fatal("scoped server was sent without a token")
	return ""
}
