package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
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
}

func newAntigravityHistoryFixture(t *testing.T, routes state.AntigravityHistoryRoutes) antigravityHistoryFixture {
	t.Helper()
	fake := buildFakeACP(t)
	home, dir, cwd, extra := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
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
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "frozen fixture persona"}); err != nil {
		t.Fatal(err)
	}
	srv.registry.Chat().SetAntigravityHistoryQualifier(func(path string, args, env []string) runtime.AntigravityHistoryQualification {
		if path != executable || len(args) < 2 || args[0] != "acp" || args[1] != "--process-per-session" ||
			!slices.Contains(env, "FAKEACP_AGY_HISTORY="+dir) || !slices.Contains(env, "HOME="+home) {
			return runtime.AntigravityHistoryQualification{}
		}
		current, err := os.ReadFile(path)
		if err != nil || sha256.Sum256(current) != digest {
			return runtime.AntigravityHistoryQualification{}
		}
		return runtime.AntigravityHistoryQualification{Routes: routes, Scope: "isolated-fixture-account", ReadBack: true}
	})
	ts := httptest.NewServer(srv.routes())
	t.Cleanup(ts.Close)
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })
	return antigravityHistoryFixture{srv: srv, ts: ts, dir: dir, cwd: cwd, extra: extra, executable: executable}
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
	if err := os.WriteFile(filepath.Join(f.dir, "mode"), []byte(mode), 0o600); err != nil {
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

func TestAntigravityHistoryHeadFork(t *testing.T) {
	f := newAntigravityHistoryFixture(t, state.AntigravityHistoryRoutes{Binding: "head-fixture", HeadFork: true})
	launched := f.launch(t)
	id := launched.Agent.AgentID
	head := f.prompt(t, id, "source-only history")
	if state, err := f.srv.stateMgr.Touch(id); err != nil || !state.Clone.Available || state.RuntimeCapabilities.AntigravityHistory.FirstEdit {
		t.Fatalf("head-only state = %+v (%v)", state, err)
	}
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
	type setup struct {
		Cwd string
		MCP []json.RawMessage `json:"mcpServers"`
	}
	var source, fork, opened setup
	_ = json.Unmarshal(news[0], &source)
	_ = json.Unmarshal(forks[0], &fork)
	_ = json.Unmarshal(loads[0], &opened)
	if fork.Cwd != f.cwd || opened.Cwd != f.cwd || len(opened.MCP) != 1 || len(fork.MCP) != 1 || len(source.MCP) != 1 ||
		!bytes.Equal(fork.MCP[0], opened.MCP[0]) || bytes.Equal(source.MCP[0], opened.MCP[0]) ||
		!bytes.Contains(loads[0], []byte("frozen fixture persona")) {
		t.Fatal("child was not opened with the frozen setup and fresh MCP registration")
	}
	f.call(t, id, "stop", nil, http.StatusOK)
	f.call(t, id, "clone", cloneRequest{ThroughSeq: head.Seq}, http.StatusCreated)
	if len(f.wire(t, "session/fork")) != 2 {
		t.Fatal("stopped Fork from here did not use the shared head route")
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
	id := f.launch(t).Agent.AgentID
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
	if err != nil || attempt.ChildSession != "" || len(f.wire(t, "session/prompt")) != 1 {
		t.Fatalf("unsettled fork = %+v, err = %v", attempt, err)
	}
	f.mode(t, "refuse-lookup")
	f.call(t, id, "clone", nil, http.StatusUnprocessableEntity)
	if len(f.wire(t, "session/fork")) != 1 {
		t.Fatal("unresolved attempt admitted another fork")
	}
	f.mode(t, "")
	f.call(t, id, "clone", nil, http.StatusCreated)
	if len(f.wire(t, "session/fork")) != 2 || len(f.wire(t, "session/delete")) != 1 ||
		fileExists(filepath.Join(f.dir, "child-"+attempt.Attempt+".json")) {
		t.Fatal("retry failed to reconcile and dispose the exact lost child")
	}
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
	waitTurnReleased(t, f.srv, id)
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
	if len(f.wire(t, "session/fork")) != 0 {
		t.Fatal("head request used historical qualification")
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
		if !bytes.Contains(fork, []byte(`"cursorId":"before-`)) || bytes.Contains(fork, []byte("expectedHead")) || bytes.Contains(fork, []byte("messageFingerprint")) {
			t.Fatalf("historical route sent an alternate point format: %s", fork)
		}
	}
}
