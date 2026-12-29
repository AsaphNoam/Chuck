package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

type antigravityHistoryFixture struct {
	srv                         *Server
	ts                          *httptest.Server
	dir, cwd, extra, executable string
	qualify                     func(string, []string, []string) runtime.AntigravityHistoryQualification
}

func newAntigravityHistoryFixture(t *testing.T, routes state.AntigravityHistoryRoutes) antigravityHistoryFixture {
	t.Helper()
	fake := buildFakeACP(t)
	home, dir, checkout, extra := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	cwd := filepath.Join(t.TempDir(), "checkout-alias")
	if err := os.Symlink(checkout, cwd); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	executable := filepath.Join(filepath.Dir(fake), "agy")
	image, err := os.ReadFile(fake)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(fake, executable); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(image)
	srv := testServer(t, true)
	catalog := config.DefaultBackends()
	catalog.Backends["agy-fixture"] = config.Backend{
		Type: antigravityHistoryBackend, Name: "Antigravity fixture", DefaultModel: "pro",
		Env:    map[string]string{"PATH": filepath.Dir(executable) + ":/usr/bin:/bin", "FAKEACP_AGY_HISTORY": dir},
		Models: map[string]config.Model{"pro": {Name: "Pro", Model: "native-pro"}},
	}
	if err := srv.configStore.WriteBackends(catalog); err != nil {
		t.Fatal(err)
	}
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Fixture", Cwd: cwd, AddDirs: []string{extra}}); err != nil {
		t.Fatal(err)
	}
	ordinaryApproval := false
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "frozen fixture persona", SkipPermissions: &ordinaryApproval}); err != nil {
		t.Fatal(err)
	}
	qualify := func(path string, args, env []string) runtime.AntigravityHistoryQualification {
		if path != executable || len(args) < 2 || args[0] != "acp" || args[1] != "--process-per-session" ||
			!slices.Contains(env, "FAKEACP_AGY_HISTORY="+dir) || !slices.Contains(env, "HOME="+home) {
			return runtime.AntigravityHistoryQualification{}
		}
		current, err := os.ReadFile(path)
		if err != nil || sha256.Sum256(current) != digest {
			return runtime.AntigravityHistoryQualification{}
		}
		return runtime.AntigravityHistoryQualification{Routes: routes, Scope: "isolated-fixture-account", ReadBack: true}
	}
	srv.registry.Chat().SetAntigravityHistoryQualifier(qualify)
	ts := httptest.NewServer(srv.routes())
	t.Cleanup(ts.Close)
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })
	return antigravityHistoryFixture{srv: srv, ts: ts, dir: dir, cwd: cwd, extra: extra, executable: executable, qualify: qualify}
}

func (f antigravityHistoryFixture) launch(t *testing.T) sessionResponse {
	t.Helper()
	resp, raw := post(t, f.ts.URL+"/api/sessions", map[string]string{"role": "impl", "project": "tmpproj", "backend": "agy-fixture"})
	var out sessionResponse
	if resp.StatusCode != http.StatusCreated || json.Unmarshal(raw, &out) != nil || out.Running == nil {
		t.Fatalf("launch = %d %s", resp.StatusCode, raw)
	}
	return out
}

func (f antigravityHistoryFixture) mode(t *testing.T, mode string) {
	t.Helper()
	tmp, err := os.CreateTemp(f.dir, "mode-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.WriteString(mode)
	if err := errors.Join(writeErr, tmp.Close()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(f.dir, "mode")); err != nil {
		t.Fatal(err)
	}
}

func (f antigravityHistoryFixture) call(t *testing.T, id, route string, body any, status int) []byte {
	t.Helper()
	resp, raw := post(t, f.ts.URL+"/api/sessions/"+id+"/"+route, body)
	if resp.StatusCode != status {
		t.Fatalf("%s = %d, want %d: %s", route, resp.StatusCode, status, raw)
	}
	return raw
}

func (f antigravityHistoryFixture) prompt(t *testing.T, id, text string) runtime.Event {
	t.Helper()
	f.call(t, id, "prompt", map[string]string{"text": text}, http.StatusAccepted)
	waitTurnReleased(t, f.srv, id)
	events := readEvents(t, f.srv, id)
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type == runtime.EvTurnEnd && events[i].ActivityID == "" {
			return events[i]
		}
	}
	t.Fatal("turn did not settle")
	return runtime.Event{}
}

func (f antigravityHistoryFixture) wire(t *testing.T, method string) []json.RawMessage {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.dir, "wire"))
	if err != nil {
		t.Fatal(err)
	}
	var matches []json.RawMessage
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var frame struct {
			Method string
			Params json.RawMessage
		}
		if err := json.Unmarshal(line, &frame); err != nil {
			t.Fatal(err)
		}
		if frame.Method == method {
			matches = append(matches, frame.Params)
		}
	}
	return matches
}

func assertAntigravityForkWire(t *testing.T, raw json.RawMessage, sessionID string, historical bool) {
	t.Helper()
	var request struct {
		SessionID string          `json:"sessionId"`
		Cursor    string          `json:"cursorId"`
		AddDirs   json.RawMessage `json:"additionalDirectories"`
		Meta      struct {
			Antigravity struct {
				SystemPrompt struct {
					Append string `json:"append"`
				} `json:"systemPrompt"`
			} `json:"antigravity"`
			History struct {
				Version  int                              `json:"version"`
				Attempt  string                           `json:"attemptId"`
				Boundary runtime.CompleteHistoryBoundary  `json:"expectedBoundary"`
				Head     *runtime.CompleteHistoryBoundary `json:"expectedHead"`
			} `json:"chuckHistory"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(raw, &request); err != nil {
		t.Fatal(err)
	}
	proof := request.Meta.History
	if request.SessionID != sessionID || request.AddDirs != nil ||
		!strings.Contains(request.Meta.Antigravity.SystemPrompt.Append, "frozen fixture persona") ||
		proof.Version != 1 || proof.Attempt == "" || !proof.Boundary.Valid(sessionID) {
		t.Fatalf("fork lost the source identity, frozen prompt or boundary proof: %s", raw)
	}
	if historical {
		if !strings.HasPrefix(request.Cursor, "before-") || proof.Head != nil {
			t.Fatalf("historical fork did not use the cursor proof: %s", raw)
		}
	} else if request.Cursor != "" || proof.Head == nil || *proof.Head != proof.Boundary {
		t.Fatalf("head fork did not bind to the source head: %s", raw)
	}
}

func TestAntigravityHistoryHeadFork(t *testing.T) {
	f := newAntigravityHistoryFixture(t, state.AntigravityHistoryRoutes{Binding: "head-fixture", HeadFork: true})
	launched := f.launch(t)
	id := launched.Agent.AgentID
	head := f.prompt(t, id, "source-only history")
	if state, err := f.srv.stateMgr.Touch(id); err != nil || !state.Clone.Available || state.RuntimeCapabilities.AntigravityHistory.FirstEdit {
		t.Fatalf("head-only state = %+v (%v)", state, err)
	}
	first, _ := lastRootPrompt(t, readEvents(t, f.srv, id))
	f.call(t, id, "edit-last", editRequest{RequestID: "head-only", MessageSeq: first.Seq, Text: "should stay unsent"}, http.StatusUnprocessableEntity)
	raw := f.call(t, id, "clone", cloneRequest{}, http.StatusCreated)
	var child cloneResponse
	if json.Unmarshal(raw, &child) != nil || child.Running == nil || child.Running.SessionID == launched.Running.SessionID ||
		child.ForkedFromSeq != head.Seq || child.ForkedFromAgentID != id {
		t.Fatalf("child = %s", raw)
	}
	copied := readEvents(t, f.srv, child.Agent.AgentID)
	if len(copied) == 0 || copied[len(copied)-1].Type != runtime.EvForkBoundary {
		t.Fatalf("missing child lineage: %+v", copied)
	}
	forks, loads := f.wire(t, "session/fork"), f.wire(t, "session/load")
	news := f.wire(t, "session/new")
	if len(forks) != 1 || len(loads) != 1 || len(news) != 1 {
		t.Fatalf("setup counts = fork %d load %d new %d", len(forks), len(loads), len(news))
	}
	assertAntigravityForkWire(t, forks[0], launched.Running.SessionID, false)
	type setup struct {
		Cwd string
		MCP []json.RawMessage `json:"mcpServers"`
	}
	var source, fork, opened setup
	_ = json.Unmarshal(news[0], &source)
	_ = json.Unmarshal(forks[0], &fork)
	_ = json.Unmarshal(loads[0], &opened)
	if source.Cwd != f.cwd || fork.Cwd != f.cwd || opened.Cwd != f.cwd {
		t.Fatalf("wire cwd new=%q fork=%q load=%q, want %q", source.Cwd, fork.Cwd, opened.Cwd, f.cwd)
	}
	if len(opened.MCP) != 1 || len(fork.MCP) != 1 || len(source.MCP) != 1 ||
		!bytes.Equal(fork.MCP[0], opened.MCP[0]) || bytes.Equal(source.MCP[0], opened.MCP[0]) ||
		!bytes.Contains(loads[0], []byte("frozen fixture persona")) {
		t.Fatal("child was not opened with the frozen setup and fresh MCP registration")
	}
	f.call(t, id, "stop", nil, http.StatusOK)
	f.call(t, id, "clone", cloneRequest{ThroughSeq: head.Seq}, http.StatusCreated)
	if len(f.wire(t, "session/fork")) != 2 {
		t.Fatal("stopped Fork from here did not use the shared head route")
	}
	f.mode(t, "ordinary-approval")
	childID := child.Agent.AgentID
	f.call(t, childID, "prompt", map[string]string{"text": "continue the independent child"}, http.StatusAccepted)
	waitStatus(t, f.srv, childID, "waiting_input")
	if fileExists(filepath.Join(f.dir, "ordinary-approval")) {
		t.Fatal("the child automatically approved an ordinary tool")
	}
	f.call(t, childID, "permission", map[string]string{"tool_call_id": "ordinary-tool", "decision": "approve"}, http.StatusOK)
	waitTurnReleased(t, f.srv, childID)
	if raw, err := os.ReadFile(filepath.Join(f.dir, "ordinary-approval")); err != nil || !bytes.Contains(raw, []byte(`"optionId":"allow"`)) {
		t.Fatalf("child approval was not delivered within its own native session: %s (%v)", raw, err)
	}
}

func TestAntigravityHistoryUnqualifiedAndRollback(t *testing.T) {
	t.Run("advertisement alone", func(t *testing.T) {
		f := newAntigravityHistoryFixture(t, state.AntigravityHistoryRoutes{})
		id := f.launch(t).Agent.AgentID
		head := f.prompt(t, id, "unqualified")
		f.call(t, id, "clone", cloneRequest{}, http.StatusUnprocessableEntity)
		f.call(t, id, "clone", cloneRequest{ThroughSeq: head.Seq}, http.StatusUnprocessableEntity)
		if len(f.wire(t, "session/fork")) != 0 {
			t.Fatal("advertisement reached fork")
		}
	})
	t.Run("failed candidate", func(t *testing.T) {
		f := newAntigravityHistoryFixture(t, state.AntigravityHistoryRoutes{Binding: "head-fixture", HeadFork: true})
		source := f.launch(t)
		id := source.Agent.AgentID
		f.prompt(t, id, "source survives")
		for _, mode := range []string{"echo-source", "refuse-load", "refuse-registration", "refuse-model"} {
			f.mode(t, mode)
			rec := httptest.NewRecorder()
			f.srv.routes().ServeHTTP(rec, newLocalRequest(http.MethodPost, "/api/sessions/"+id+"/clone", nil))
			if rec.Code < 400 {
				t.Fatalf("%s published a child: %d %s", mode, rec.Code, rec.Body)
			}
		}
		agents, err := f.srv.stateStore.ListAgents()
		if err != nil || len(agents) != 1 || len(f.wire(t, "session/delete")) != 3 {
			t.Fatalf("rollback agents=%+v err=%v", agents, err)
		}
		if _, err := os.Stat(filepath.Join(f.dir, source.Running.SessionID+".json")); err != nil {
			t.Fatalf("source native history was removed: %v", err)
		}
	})
}

func TestAntigravityHistoryForkFenceAndLostReply(t *testing.T) {
	f := newAntigravityHistoryFixture(t, state.AntigravityHistoryRoutes{Binding: "head-fixture", HeadFork: true})
	source := f.launch(t)
	id := source.Agent.AgentID
	f.prompt(t, id, "source stays frozen")
	f.mode(t, "hold-fork")
	done := make(chan int, 1)
	go func() {
		rec := httptest.NewRecorder()
		f.srv.routes().ServeHTTP(rec, newLocalRequest(http.MethodPost, "/api/sessions/"+id+"/clone", nil))
		done <- rec.Code
	}()
	for deadline := time.Now().Add(5 * time.Second); !fileExists(filepath.Join(f.dir, "fork-held")); {
		if time.Now().After(deadline) {
			t.Fatal("fork did not reach the native fence")
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.call(t, id, "prompt", map[string]string{"text": "racing send"}, http.StatusConflict)
	f.mode(t, "lose-fork-reply")
	if got := <-done; got != http.StatusUnprocessableEntity {
		t.Fatalf("lost fork response = %d", got)
	}
	attempt, err := f.srv.stateStore.ReadAntigravityFork(id)
	if err != nil || attempt.Attempt == "" || attempt.ChildSession != "" || len(f.wire(t, "session/prompt")) != 1 {
		t.Fatalf("unsettled fork = %+v, err = %v", attempt, err)
	}
	childID := "child-" + attempt.Attempt
	var child struct {
		ID, Source, Attempt string
	}
	raw, err := os.ReadFile(filepath.Join(f.dir, childID+".json"))
	if err != nil || json.Unmarshal(raw, &child) != nil || child.ID != childID ||
		child.Source != source.Running.SessionID || child.Attempt != attempt.Attempt {
		t.Fatalf("peer did not allocate the correlated child: %s (%v)", raw, err)
	}
	exitAttempt, err := os.ReadFile(filepath.Join(f.dir, "fork-exiting"))
	if err != nil || string(exitAttempt) != attempt.Attempt || len(f.wire(t, "session/load")) != 0 {
		t.Fatalf("peer did not exit before replying to fork %s: marker=%q (%v)", attempt.Attempt, exitAttempt, err)
	}
	f.mode(t, "refuse-lookup")
	f = f.restart(t)
	f.call(t, id, "clone", nil, http.StatusUnprocessableEntity)
	if len(f.wire(t, "session/fork")) != 1 {
		t.Fatal("unresolved attempt admitted another fork")
	}
	f.mode(t, "")
	f.call(t, id, "clone", nil, http.StatusCreated)
	if len(f.wire(t, "session/fork")) != 2 || len(f.wire(t, "session/delete")) != 1 ||
		fileExists(filepath.Join(f.dir, childID+".json")) {
		t.Fatal("retry failed to reconcile and dispose the exact lost child")
	}
}

func TestAntigravityHistoryWithdrawalAndFailedHeads(t *testing.T) {
	f := newAntigravityHistoryFixture(t, state.AntigravityHistoryRoutes{Binding: "head-fixture", HeadFork: true, FirstEdit: true})
	id := f.launch(t).Agent.AgentID
	f.prompt(t, id, "successful first head")
	for _, mode := range []string{"failed-turn", "cancelled-turn"} {
		f.mode(t, mode)
		failed := f.prompt(t, id, mode)
		f.call(t, id, "clone", nil, http.StatusUnprocessableEntity)
		f.call(t, id, "clone", cloneRequest{ThroughSeq: failed.Seq}, http.StatusUnprocessableEntity)
	}
	f.mode(t, "withdraw-head")
	head := f.prompt(t, id, "advertisement withdrawn")
	view, err := f.srv.stateMgr.Touch(id)
	if err != nil || view.Clone.Available || !view.RuntimeCapabilities.AntigravityHistory.FirstEdit {
		t.Fatalf("withdrawal affected the wrong route: %+v %v", view.RuntimeCapabilities, err)
	}
	f.call(t, id, "clone", cloneRequest{ThroughSeq: head.Seq}, http.StatusUnprocessableEntity)
	if len(f.wire(t, "session/fork")) != 0 {
		t.Fatal("failed head or withdrawn support reached native fork")
	}
}

// FS-09.A62: a failed head does not take away a separately proved earlier cut.
func TestAntigravityHistoryEarlierForkAfterFailedHead(t *testing.T) {
	f := newAntigravityHistoryFixture(t, state.AntigravityHistoryRoutes{Binding: "all-forks", HeadFork: true, HistoricalFork: true})
	id := f.launch(t).Agent.AgentID
	selected := f.prompt(t, id, "Keep this turn")
	f.prompt(t, id, "Exclude this turn")
	f.mode(t, "failed-turn")
	f.prompt(t, id, "The head fails")
	f.mode(t, "")
	view, err := f.srv.stateMgr.Touch(id)
	if err != nil || view.Clone.Available || view.Clone.Reason != state.AntigravityBoundaryUnavailable ||
		view.Clone.Historical == nil || !view.Clone.Historical.Available {
		t.Fatalf("independent head and earlier Fork decisions: %+v (%v)", view.Clone, err)
	}
	f.call(t, id, "clone", nil, http.StatusUnprocessableEntity)
	if len(f.wire(t, "session/fork")) != 0 {
		t.Fatal("refused head reached native fork")
	}
	f.call(t, id, "clone", cloneRequest{ThroughSeq: selected.Seq}, http.StatusCreated)
}

// FS-09.A62: task ownership disables the dashboard actions and rejects direct requests.
func TestAntigravityHistoryTaskOwnerAffordances(t *testing.T) {
	f := newAntigravityHistoryFixture(t, state.AntigravityHistoryRoutes{Binding: "task-owner", HeadFork: true, HistoricalFork: true, FirstEdit: true})
	id := f.launch(t).Agent.AgentID
	f.prompt(t, id, "An otherwise editable message")
	first, _ := lastRootPrompt(t, readEvents(t, f.srv, id))
	task := newAgentTask(t, f.srv, id, "assigned work")
	reservation := state.TaskReservation{AgentID: id, Generation: f.srv.registry.Generation(id), AttemptID: "history-task", Claim: state.ClaimBorrowed}
	admitted, ok, _, err := f.srv.stateStore.AdmitReadyTask(task.TaskID, reservation, 8)
	if err != nil || !ok {
		t.Fatalf("admit task: %t, %v", ok, err)
	}
	f.srv.publishTaskUpdate(admitted)
	if _, ok, err := f.srv.stateStore.ConfirmTaskStart(task.TaskID, reservation.AttemptID); err != nil || !ok {
		t.Fatalf("confirm task: %t, %v", ok, err)
	}
	view := antigravityDashboardState(t, f, id)
	if view.Clone.Available || view.Edit.Available || view.Clone.Historical == nil || view.Clone.Historical.Available ||
		view.Clone.Reason != state.EditReasonTask || view.Clone.Historical.Reason != view.Clone.Reason || view.Edit.Reason != view.Clone.Reason {
		t.Fatalf("projected Clone %+v, Edit %+v", view.Clone, view.Edit)
	}
	clone := f.call(t, id, "clone", nil, http.StatusUnprocessableEntity)
	edit := f.call(t, id, "edit-last", editRequest{RequestID: "owned-edit", MessageSeq: first.Seq, Text: "Must wait"}, http.StatusUnprocessableEntity)
	if !strings.Contains(string(clone), view.Clone.Reason) || !strings.Contains(string(edit), view.Edit.Reason) ||
		len(f.wire(t, "session/fork")) != 0 || len(f.wire(t, "session/new")) != 1 || len(f.wire(t, "session/prompt")) != 1 {
		t.Fatalf("task-owned admission disagrees with the projection or changed provider history: %s %s", clone, edit)
	}
	_, updates, _, unsub := f.srv.eventBus.SubscribeWithSnapshot()
	defer unsub()
	resp, body := post(t, f.ts.URL+"/api/tasks/"+task.TaskID+"/cancel", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cancel borrowed task: %d %s", resp.StatusCode, body)
	}
	timer := time.NewTimer(4 * time.Second)
	defer timer.Stop()
	for {
		select {
		case event := <-updates:
			view, ok := event.Data.(state.AgentStateUpdate)
			if ok && view.AgentID == id && view.Clone.Available && view.Edit.Available {
				f.call(t, id, "clone", nil, http.StatusCreated)
				return
			}
		case <-timer.C:
			t.Fatal("the task release did not republish available Clone and Edit actions")
		}
	}
}

func antigravityDashboardState(t *testing.T, f antigravityHistoryFixture, id string) state.AgentStateUpdate {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	for frame := range streamSSE(t, ctx, f.ts.URL+"/api/events") {
		if frame.event != "state_update" {
			continue
		}
		var event struct {
			Data state.AgentStateUpdate `json:"data"`
		}
		if err := json.Unmarshal(frame.data, &event); err != nil {
			t.Fatal(err)
		}
		if event.Data.AgentID == id {
			return event.Data
		}
	}
	t.Fatal("agent missing from dashboard hydration")
	return state.AgentStateUpdate{}
}

func TestAntigravityHistoryStoppedExecutableReplacement(t *testing.T) {
	f := newAntigravityHistoryFixture(t, state.AntigravityHistoryRoutes{Binding: "head-fixture", HeadFork: true, HistoricalFork: true, FirstEdit: true})
	id := f.launch(t).Agent.AgentID
	f.prompt(t, id, "stopped after success")
	first, _ := lastRootPrompt(t, readEvents(t, f.srv, id))
	f.call(t, id, "stop", nil, http.StatusOK)
	// Move the signed binary aside and back. Rewriting it in place lets macOS
	// kill the restored copy with an invalid code signature.
	original := f.executable + ".original"
	if err := os.Rename(f.executable, original); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.executable, []byte("#!/bin/sh\nexit 8\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	view := antigravityDashboardState(t, f, id)
	if view.Clone.Available || view.Clone.Reason != state.AntigravityResumeRequired ||
		view.Clone.Historical == nil || view.Clone.Historical.Reason != view.Clone.Reason ||
		view.Edit.Available || view.Edit.Reason != view.Clone.Reason {
		t.Fatalf("stopped dashboard trusted the replaced binary: %+v", view.Clone)
	}
	clone := f.call(t, id, "clone", nil, http.StatusUnprocessableEntity)
	edit := f.call(t, id, "edit-last", editRequest{RequestID: "stale-edit", MessageSeq: first.Seq, Text: "Must wait"}, http.StatusUnprocessableEntity)
	if !strings.Contains(string(clone), view.Clone.Reason) || !strings.Contains(string(edit), view.Edit.Reason) ||
		len(f.wire(t, "initialize")) != 1 || len(f.wire(t, "session/fork")) != 0 {
		t.Fatalf("stale submissions must give Resume guidance without waking: %s %s", clone, edit)
	}
	if err := os.Rename(original, f.executable); err != nil {
		t.Fatal(err)
	}
	f.call(t, id, "resume", nil, http.StatusOK)
	f.call(t, id, "clone", nil, http.StatusCreated)
}

// FS-09.A62: restart disposes only the acknowledged private allocation, and
// retains the exact obligation if the provider first refuses cleanup.
func TestAntigravityHistoryInterruptedFirstEdit(t *testing.T) {
	f := newAntigravityHistoryFixture(t, state.AntigravityHistoryRoutes{Binding: "first-edit", FirstEdit: true})
	src := f.launch(t)
	id, original := src.Agent.AgentID, src.Running.SessionID
	f.prompt(t, id, "Keep the original")
	first, _ := lastRootPrompt(t, readEvents(t, f.srv, id))
	req := editRequest{RequestID: "interrupted", MessageSeq: first.Seq, Text: "Recover the draft"}
	plan, msg, snap, ae := f.srv.validateEdit(src.Agent, req)
	if ae != nil {
		t.Fatal(ae)
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.stateStore.CreateEdit(state.EditTransition{
		AgentID: id, RequestID: req.RequestID, MessageSeq: req.MessageSeq,
		MessageJSON: string(raw), OldSession: original,
	}); err != nil {
		t.Fatal(err)
	}
	if !f.srv.claimLifecycle(id) {
		t.Fatal("could not claim first Edit preparation")
	}
	candidate, err := f.srv.prepareEditCandidate(context.Background(), src.Agent, snap, plan)
	f.srv.releaseLifecycle(id)
	candidateFile := filepath.Join(f.dir, candidate+".json")
	if err != nil || candidate == original || !fileExists(candidateFile) {
		t.Fatalf("failed to stage the private candidate: %q (%v)", candidate, err)
	}
	f.mode(t, "refuse-edit-cleanup")
	f = f.restart(t)
	pending, err := f.srv.stateStore.OpenEdit(id)
	if err != nil || pending.RequestID != req.RequestID || pending.Phase != state.EditPreparing || !fileExists(candidateFile) ||
		!strings.Contains(pending.Reason, "cleanup") || len(f.wire(t, "session/delete")) != 1 {
		t.Fatalf("refused cleanup lost the outstanding Edit: %+v (%v)", pending, err)
	}
	resume := f.call(t, id, "resume", nil, http.StatusConflict)
	switchRuntime := f.call(t, id, "switch-runtime", map[string]string{"interface": "terminal"}, http.StatusConflict)
	if !strings.Contains(string(resume), "cleanup") || !strings.Contains(string(switchRuntime), "cleanup") {
		t.Fatalf("pending cleanup must fence lifecycle changes with recovery guidance: %s %s", resume, switchRuntime)
	}
	// Model a newer selection already committed by an older Chuck build.
	newer := snap
	newer.LastSessionID = "newer-selection"
	if err := f.srv.stateStore.RestoreSwitchSource(src.Agent, newer); err != nil {
		t.Fatal(err)
	}
	f.mode(t, "")
	f = f.restart(t)
	current, err := f.srv.stateStore.ReadSession(id)
	if err != nil || current.LastSessionID != newer.LastSessionID || len(f.wire(t, "session/delete")) != 1 {
		t.Fatalf("cleanup overwrote a newer selection or sent a delete under it: %+v (%v)", current, err)
	}
	if err := f.srv.stateStore.RestoreSwitchSource(src.Agent, snap); err != nil {
		t.Fatal(err)
	}
	f = f.restart(t)
	active, err := f.srv.stateStore.ReadSession(id)
	if err != nil || active.LastSessionID != original || !fileExists(filepath.Join(f.dir, original+".json")) {
		t.Fatalf("restart changed the source conversation: %+v (%v)", active, err)
	}
	recovery, err := f.srv.stateStore.EditRecovery(id)
	if err != nil || recovery == nil || recovery.Text != req.Text || fileExists(candidateFile) ||
		len(f.wire(t, "session/delete")) != 2 || len(f.wire(t, "session/load")) != 0 ||
		len(f.wire(t, "session/new")) != 2 || len(f.wire(t, "session/prompt")) != 1 {
		t.Fatalf("restart failed to dispose of the candidate privately and release the draft: %+v (%v)", recovery, err)
	}
	f.call(t, id, "resume", nil, http.StatusOK)
}

func TestAntigravityHistoryFirstEdit(t *testing.T) {
	f := newAntigravityHistoryFixture(t, state.AntigravityHistoryRoutes{Binding: "fresh-fixture", FirstEdit: true})
	source := f.launch(t)
	id := source.Agent.AgentID
	part := uploadPart{field: "asset1", name: "kept.txt", data: []byte("retained attachment bytes")}
	resp, raw := postAttachmentMessage(t, f.srv.routes(), "/api/sessions/"+id+"/prompt",
		messageMetadata(t, "source", "original first message", part), part)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("seed attachment = %d %s", resp.StatusCode, raw)
	}
	waitTurnReleased(t, f.srv, id)
	first, _ := lastRootPrompt(t, readEvents(t, f.srv, id))
	f.call(t, id, "clone", nil, http.StatusUnprocessableEntity)
	request := editRequest{RequestID: "edit-refused", MessageSeq: first.Seq, Text: "recover my first edit"}
	f.mode(t, "refuse-fresh")
	f.call(t, id, "edit-last", request, http.StatusAccepted)
	done := waitEdit(t, f.srv, id, request.RequestID, settled)
	if done.Phase != state.EditAborted || len(f.wire(t, "session/prompt")) != 1 {
		t.Fatalf("refused candidate = %+v", done)
	}
	recovery, err := f.srv.stateStore.EditRecovery(id)
	if err != nil || recovery == nil || recovery.Text != request.Text {
		t.Fatalf("recovery = %+v %v", recovery, err)
	}
	waitTurnReleased(t, f.srv, id)
	f.mode(t, "")
	request.RequestID, request.Text = "edit-first", "revised original"
	f.call(t, id, "edit-last", request, http.StatusAccepted)
	done = waitEdit(t, f.srv, id, request.RequestID, settled)
	waitHistoryEditReleased(t, f.srv, id)
	f.call(t, id, "edit-last", request, http.StatusAccepted)
	now, err := f.srv.stateStore.ReadSession(id)
	if err != nil || now.LastSessionID == source.Running.SessionID || done.Revision != 1 ||
		len(f.wire(t, "session/fork")) != 0 || len(f.wire(t, "_session/rewind")) != 0 {
		t.Fatalf("first edit = %+v (session %q, err %v)", done, now.LastSessionID, err)
	}
	prompts := f.wire(t, "session/prompt")
	if len(prompts) != 2 || !bytes.Contains(prompts[1], []byte("revised original")) || !bytes.Contains(prompts[1], []byte("kept.txt")) {
		t.Fatalf("replacement or attachment missing: %s", prompts)
	}
	var data runtime.UserPromptData
	active, _ := lastRootPrompt(t, readEvents(t, f.srv, id))
	_ = json.Unmarshal(active.Data, &data)
	if data.Text != request.Text || len(data.Attachments) != 1 || data.Attachments[0].ID != decodeAttachmentAcceptance(t, raw).Attachments[0].ID {
		t.Fatalf("revised history failed to retain the original attachment: %+v", data)
	}
}

func TestAntigravityHistoryFirstEditRechecksDispatchedPeer(t *testing.T) {
	f := newAntigravityHistoryFixture(t, state.AntigravityHistoryRoutes{Binding: "fresh-fixture", FirstEdit: true})
	id := f.launch(t).Agent.AgentID
	f.prompt(t, id, "first")
	first, _ := lastRootPrompt(t, readEvents(t, f.srv, id))
	f.mode(t, "no-fork")
	request := editRequest{RequestID: "edit-no-fork", MessageSeq: first.Seq, Text: "keep my changed text"}
	f.call(t, id, "edit-last", request, http.StatusAccepted)
	done := waitEdit(t, f.srv, id, request.RequestID, settled)
	if done.Phase != state.EditAborted || len(f.wire(t, "session/new")) != 1 || len(f.wire(t, "session/prompt")) != 1 {
		t.Fatalf("withdrawn fork prerequisite reached candidate setup: %+v", done)
	}
}

func TestAntigravityHistoryEarlierForkProvesExactCut(t *testing.T) {
	f := newAntigravityHistoryFixture(t, state.AntigravityHistoryRoutes{Binding: "historical-fixture", HistoricalFork: true})
	source := f.launch(t)
	id := source.Agent.AgentID
	f.prompt(t, id, "retained neighbor")
	selected := f.prompt(t, id, "selected turn")
	head := f.prompt(t, id, "excluded neighbor")
	view, err := f.srv.stateMgr.Touch(id)
	if err != nil || view.Clone.Available || view.Clone.Historical == nil || !view.Clone.Historical.Available {
		t.Fatalf("historical-only projection = %+v, %v", view.Clone, err)
	}
	f.call(t, id, "clone", cloneRequest{ThroughSeq: head.Seq}, http.StatusUnprocessableEntity)
	latest, _ := lastRootPrompt(t, readEvents(t, f.srv, id))
	f.call(t, id, "edit-last", editRequest{RequestID: "historical-only", MessageSeq: latest.Seq, Text: "should stay unsent"}, http.StatusUnprocessableEntity)
	if len(f.wire(t, "session/fork")) != 0 || len(f.wire(t, "_session/rewind")) != 0 {
		t.Fatal("head fork or rewind used historical qualification")
	}
	if err := f.srv.configStore.WriteProject("tmpproj", config.Project{Title: "Changed project", Cwd: t.TempDir(), AddDirs: []string{t.TempDir()}}); err != nil {
		t.Fatal(err)
	}
	through := cloneRequest{ThroughSeq: selected.Seq}
	for _, mode := range []string{"early", "late"} {
		f.mode(t, mode)
		f.call(t, id, "clone", through, http.StatusUnprocessableEntity)
	}
	f.mode(t, "")
	var child cloneResponse
	raw := f.call(t, id, "clone", through, http.StatusCreated)
	if json.Unmarshal(raw, &child) != nil || child.Running == nil || child.ForkedFromSeq != selected.Seq {
		t.Fatalf("historical fork = %s", raw)
	}
	native, err := os.ReadFile(filepath.Join(f.dir, child.Running.SessionID+".json"))
	var retained struct {
		Turns []struct{ Input, ToolTail string }
	}
	if err != nil || json.Unmarshal(native, &retained) != nil || len(retained.Turns) != 2 ||
		retained.Turns[0].Input != "retained neighbor" || retained.Turns[1].Input != "selected turn" || retained.Turns[1].ToolTail == "" {
		t.Fatalf("provider retained the wrong history: %s (%v)", native, err)
	}
	childSnap, err := f.srv.stateStore.ReadSession(child.Agent.AgentID)
	if err != nil || childSnap.Cwd != f.cwd || !slices.Contains(childSnap.AddDirs, f.extra) {
		t.Fatalf("child lost its source workspace: %+v %v", childSnap, err)
	}
	forks := f.wire(t, "session/fork")
	if len(forks) != 3 || len(f.wire(t, "session/delete")) != 2 {
		t.Fatal("wrong cuts must each dispose one child")
	}
	for _, fork := range forks {
		assertAntigravityForkWire(t, fork, source.Running.SessionID, true)
		if !bytes.Contains(fork, []byte(`"cursorId":"before-`)) || bytes.Contains(fork, []byte("expectedHead")) || bytes.Contains(fork, []byte("messageFingerprint")) {
			t.Fatalf("historical route sent an alternate point format: %s", fork)
		}
	}
}

func TestAntigravityHistoryRewindOutcomes(t *testing.T) {
	f := newAntigravityHistoryFixture(t, state.AntigravityHistoryRoutes{Binding: "rewind-fixture", LaterEdit: true})
	for _, tc := range []struct {
		name, mode, phase string
		replacements      int
	}{
		{"confirmed", "", state.EditCommitted, 1},
		{"definite refusal", "rewind-refused", state.EditAborted, 0},
		{"uncut after loss", "rewind-exit-before", state.EditAborted, 0},
		{"exact cut after loss", "rewind-exit-after", state.EditCommitted, 1},
		{"exact cut after contradictory reply", "rewind-contradictory", state.EditCommitted, 1},
		{"incomplete load", "incomplete-load", state.EditRewinding, 0},
		{"foreign load", "foreign-load", state.EditRewinding, 0},
		{"failed load", "fail-load", state.EditRewinding, 0},
		{"uncertain replacement", "lose-replacement-ack", state.EditCommitted, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.mode(t, "")
			source := f.launch(t)
			id := source.Agent.AgentID
			f.prompt(t, id, "kept turn")
			f.prompt(t, id, "original turn")
			sourceFile := filepath.Join(f.cwd, "owned-file")
			if err := os.WriteFile(sourceFile, []byte("prior side effect"), 0o600); err != nil {
				t.Fatal(err)
			}
			effectsPath := filepath.Join(f.cwd, "agy-tool-effects")
			originalEffects, err := os.ReadFile(effectsPath)
			if err != nil {
				t.Fatal(err)
			}
			latest, _ := lastRootPrompt(t, readEvents(t, f.srv, id))
			promptsBefore, rewindsBefore := len(f.wire(t, "session/prompt")), len(f.wire(t, "_session/rewind"))
			loadsBefore := len(f.wire(t, "session/load"))
			f.mode(t, tc.mode)
			req := editRequest{RequestID: "edit-rewind", MessageSeq: latest.Seq, Text: "replacement turn"}
			f.call(t, id, "edit-last", req, http.StatusAccepted)
			rec := waitEdit(t, f.srv, id, req.RequestID, func(rec state.EditTransition) bool {
				return settled(rec) || rec.Phase == state.EditRewinding && rec.Reason != ""
			})
			waitHistoryEditReleased(t, f.srv, id)
			if rec.Phase != tc.phase {
				t.Fatalf("rewind phase = %s, want %s (%s)", rec.Phase, tc.phase, rec.Reason)
			}
			f.call(t, id, "edit-last", req, http.StatusAccepted) // same ID must not write again
			after, err := f.srv.stateStore.ReadSession(id)
			if err != nil || after.LastSessionID != source.Running.SessionID {
				t.Fatalf("rewind changed native session: %s (%v)", after.LastSessionID, err)
			}
			rewinds := f.wire(t, "_session/rewind")
			if len(rewinds) != rewindsBefore+1 || !bytes.Contains(rewinds[rewindsBefore], []byte(`"conversationOnly":true`)) ||
				!bytes.Contains(rewinds[rewindsBefore], []byte(`"expectedHead":`)) || !bytes.Contains(rewinds[rewindsBefore], []byte(`"expectedBoundary":`)) {
				t.Fatalf("rewind did not send one conditional conversation-only cut: %s", rewinds)
			}
			if got := len(f.wire(t, "session/prompt")) - promptsBefore; got != tc.replacements {
				t.Fatalf("replacement wire count = %d, want %d", got, tc.replacements)
			}
			if tc.mode == "rewind-contradictory" {
				loads := f.wire(t, "session/load")[loadsBefore:]
				var load struct {
					SessionID string `json:"sessionId"`
				}
				if len(loads) != 1 || json.Unmarshal(loads[0], &load) != nil || load.SessionID != source.Running.SessionID {
					t.Fatalf("contradictory rewind did not read back the same native session: %s", loads)
				}
			}
			if contents, err := os.ReadFile(sourceFile); err != nil || string(contents) != "prior side effect" {
				t.Fatalf("rewind altered the workspace: %q %v", contents, err)
			}
			if effects, err := os.ReadFile(effectsPath); err != nil || !bytes.HasPrefix(effects, originalEffects) ||
				bytes.Count(effects[len(originalEffects):], []byte("\n")) != tc.replacements {
				t.Fatalf("rewind changed or repeated earlier tool effects: %q %v", effects, err)
			}
			if tc.phase == state.EditAborted {
				recovery, err := f.srv.stateStore.EditRecovery(id)
				if err != nil || recovery == nil || recovery.Text != req.Text {
					t.Fatalf("missing original edit recovery: %+v %v", recovery, err)
				}
			}
			if tc.phase == state.EditRewinding {
				f.call(t, id, "prompt", map[string]string{"text": "cannot overtake rewind"}, http.StatusConflict)
			}
			if tc.mode == "lose-replacement-ack" {
				receipt, err := f.srv.stateStore.AttachmentReceipt(id, req.RequestID)
				if err != nil || receipt.Delivery != "unknown" {
					t.Fatalf("lost replacement acknowledgement = %+v %v", receipt, err)
				}
			}
			f.mode(t, "")
		})
	}
}

func waitHistoryEditReleased(t *testing.T, s *Server, id string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); s.execution.EditRunning(id) || s.registry.Chat().OwnsWork(id); {
		if time.Now().After(deadline) {
			t.Fatal("history edit still owns work")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAntigravityHistoryRewindRequiresForkAdvertisement(t *testing.T) {
	f := newAntigravityHistoryFixture(t, state.AntigravityHistoryRoutes{Binding: "rewind-fixture", LaterEdit: true})
	f.mode(t, "no-fork")
	id := f.launch(t).Agent.AgentID
	f.prompt(t, id, "first")
	f.prompt(t, id, "second")
	latest, _ := lastRootPrompt(t, readEvents(t, f.srv, id))
	raw := f.call(t, id, "edit-last", editRequest{RequestID: "no-fork", MessageSeq: latest.Seq, Text: "new"}, http.StatusUnprocessableEntity)
	if !strings.Contains(string(raw), state.AntigravityLaterEditUnavailable) || len(f.wire(t, "_session/rewind")) != 0 {
		t.Fatalf("rewind without fork prerequisite = %s", raw)
	}
}

func TestAntigravityHistoryRewindStopAndRestart(t *testing.T) {
	f := newAntigravityHistoryFixture(t, state.AntigravityHistoryRoutes{Binding: "rewind-fixture", LaterEdit: true})
	source := f.launch(t)
	id := source.Agent.AgentID
	f.prompt(t, id, "kept turn")
	f.prompt(t, id, "stopped mid-rewind")
	latest, _ := lastRootPrompt(t, readEvents(t, f.srv, id))
	f.mode(t, "hold-rewind-after")
	req := editRequest{RequestID: "stop-rewind", MessageSeq: latest.Seq, Text: "recover after Stop"}
	f.call(t, id, "edit-last", req, http.StatusAccepted)
	for deadline := time.Now().Add(5 * time.Second); !fileExists(filepath.Join(f.dir, "rewind-held")); {
		if time.Now().After(deadline) {
			t.Fatal("rewind did not reach the stop barrier")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancelled := make(chan []byte, 1)
	go func() {
		rec := httptest.NewRecorder()
		f.srv.routes().ServeHTTP(rec, newLocalRequest(http.MethodPost, "/api/sessions/"+id+"/cancel", nil))
		cancelled <- rec.Body.Bytes()
	}()
	f.call(t, id, "stop", nil, http.StatusOK)
	if raw := <-cancelled; bytes.Contains(raw, []byte(`"cancelled":true`)) {
		t.Fatalf("Cancel withdrew an already-sent rewind: %s", raw)
	}
	rec, err := f.srv.stateStore.ReadEdit(id, req.RequestID)
	if err != nil || rec.Phase != state.EditRewinding || rec.RewindStartup {
		t.Fatalf("Stop failed to leave the rewind to Resume: %+v %v", rec, err)
	}
	f.mode(t, "no-fork") // load recovery remains qualified after write support is withdrawn
	f = f.restart(t)
	if len(f.wire(t, "session/load")) != 0 {
		t.Fatal("restart woke a stopped conversation")
	}
	f.call(t, id, "resume", nil, http.StatusOK)
	done, err := f.srv.stateStore.ReadEdit(id, req.RequestID)
	if err != nil || done.Phase != state.EditCommitted || done.Revision != 1 ||
		len(f.wire(t, "_session/rewind")) != 1 || len(f.wire(t, "session/prompt")) != 2 {
		t.Fatalf("Resume failed to settle the exact cut with explicit replacement recovery: %+v %v", done, err)
	}
}

func (f antigravityHistoryFixture) reopen(t *testing.T) *Server {
	t.Helper()
	f.ts.Close()
	f.srv.registry.Shutdown(context.Background())
	store, err := state.Open(f.srv.configStore.Home())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	registry := runtime.NewRegistry(store)
	registry.Chat().SetAntigravityHistoryQualifier(f.qualify)
	srv := New(f.srv.configStore, store, registry, config.DefaultConfig(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { registry.Shutdown(context.Background()) })
	return srv
}

func (f antigravityHistoryFixture) restart(t *testing.T) antigravityHistoryFixture {
	t.Helper()
	srv := f.reopen(t)
	srv.execution.RecoverIncompleteLaunches()
	srv.recoverEdits()
	ts := httptest.NewServer(srv.routes())
	t.Cleanup(ts.Close)
	f.srv, f.ts = srv, ts
	return f
}

func TestAntigravityHistoryRewindRunningStartup(t *testing.T) {
	for _, name := range []string{"rewind-exit-before", "rewind-exit-after", "publication-failure"} {
		t.Run(name, func(t *testing.T) {
			mode := name
			if name == "publication-failure" {
				mode = "rewind-exit-after"
			}
			f := newAntigravityHistoryFixture(t, state.AntigravityHistoryRoutes{Binding: "rewind-fixture", LaterEdit: true})
			f.mode(t, "")
			source := f.launch(t)
			id, session := source.Agent.AgentID, source.Running.SessionID
			kept := f.prompt(t, id, "kept before restart")
			selected := f.prompt(t, id, "selected before restart")
			latest, _ := lastRootPrompt(t, readEvents(t, f.srv, id))
			cursor, err := f.srv.stateStore.ActiveTurnCursor(id, latest.Seq)
			if err != nil {
				t.Fatal(err)
			}
			// Reproduce the crash boundary after the durable transition and
			// wire write, before the HTTP edit worker can process its answer.
			msg, _ := json.Marshal(runtime.Message{RequestID: "startup-rewind", Text: "explicit recovery"})
			rec := state.EditTransition{AgentID: id, RequestID: "startup-rewind", OldSession: session, MessageSeq: latest.Seq, MessageJSON: string(msg)}
			evidence := runtime.AntigravityRewind{Binding: kept.ForkPoint.HistoryBinding, Cut: *kept.ForkPoint.History, Uncut: *selected.ForkPoint.History}
			proof, _ := json.Marshal(evidence)
			if err := f.srv.stateStore.CreateEdit(rec); err != nil {
				t.Fatal(err)
			}
			if err := f.srv.stateStore.BeginRewindWithHistory(id, rec.RequestID, cursor.CursorID, latest.Seq, selected.Seq, string(proof), true); err != nil {
				t.Fatal(err)
			}
			f.mode(t, mode)
			got, err := f.srv.registry.Chat().RewindAntigravity(context.Background(), id, session, cursor.CursorID, rec.RequestID, &evidence)
			if err != nil || got.Outcome != runtime.RewindUnknown {
				t.Fatalf("crash boundary = %+v %v", got, err)
			}
			prompts, loads := len(f.wire(t, "session/prompt")), len(f.wire(t, "session/load"))
			f.mode(t, "")
			if name == "publication-failure" {
				srv := f.reopen(t)
				srv.cfg.Port = freePort(t)
				failure := errors.New("unable to publish")
				srv.OnReady = func() error {
					if !srv.registry.Owns(id) {
						t.Error("recovery did not start the runtime")
					}
					return failure
				}
				if err := srv.Start(t.Context()); !errors.Is(err, failure) {
					t.Fatalf("start: %v", err)
				}
				if srv.registry.Owns(id) {
					t.Error("runtime survived publication failure")
				}
				if _, err := srv.stateStore.ReadRunning(id); !errors.Is(err, state.ErrNotFound) {
					t.Fatalf("running row survived: %v", err)
				}
				return
			}
			f = f.restart(t)
			want := state.EditAborted
			if mode == "rewind-exit-after" {
				want = state.EditCommitted
			}
			done, err := f.srv.stateStore.ReadEdit(id, rec.RequestID)
			if err != nil || done.Phase != want || !f.srv.registry.Owns(id) ||
				len(f.wire(t, "session/load")) != loads+1 || len(f.wire(t, "session/prompt")) != prompts {
				t.Fatalf("startup read-back did not settle without implicit input: %+v %v", done, err)
			}
		})
	}
}
