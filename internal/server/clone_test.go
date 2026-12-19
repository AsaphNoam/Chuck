package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/index"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

func cloneServer(t *testing.T, env map[string]string) (*Server, *httptest.Server, string) {
	t.Helper()
	fake := buildFakeACP(t)
	t.Setenv("FAKEACP_SCENARIO", "stream_text")
	for k, v := range env {
		t.Setenv(k, v)
	}
	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(fake)
	if err := srv.configStore.WriteProject("tmpproj", config.Project{Title: "Tmp", Cwd: t.TempDir()}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	if err := srv.configStore.WriteRole("impl", config.Role{Title: "Impl", SystemPrompt: "be helpful"}); err != nil {
		t.Fatalf("WriteRole: %v", err)
	}
	ts := httptest.NewServer(srv.routes())
	t.Cleanup(ts.Close)
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	if resp, body := post(t, ts.URL+"/api/sessions/"+id+"/prompt", map[string]string{"text": "hello"}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("prompt = %d %s", resp.StatusCode, body)
	}
	waitStatus(t, srv, id, "idle")
	waitTurnReleased(t, srv, id)
	return srv, ts, id
}

func readEvents(t *testing.T, srv *Server, id string) []runtime.Event {
	t.Helper()
	evs, err := transcript.ReadFile(srv.configStore.Home(), id, transcript.ReadOptions{})
	if err != nil {
		t.Fatalf("read transcript %s: %v", id, err)
	}
	return evs
}

// FS-01.A20/TS-02.R48: a native fork keeps the bridge owned by its source context.
func TestCloneRetainsHistoryPrimer(t *testing.T) {
	srv, ts, src := cloneServer(t, map[string]string{"FAKEACP_CAPS": "1"})
	bridge := "Chuck backend-switch history primer.\nuser: retain staging constraints"
	if _, err := srv.stateStore.DB().Exec(`UPDATE sessions SET history_primer = ? WHERE agent_id = ?`, bridge, src); err != nil {
		t.Fatal(err)
	}
	resp, body := post(t, ts.URL+"/api/sessions/"+src+"/clone", map[string]string{})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("clone = %d %s", resp.StatusCode, body)
	}
	var out cloneResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	snap, err := srv.stateStore.ReadSession(out.Agent.AgentID)
	if err != nil || snap.HistoryPrimer != bridge || strings.Contains(snap.SystemPrompt, "history primer") {
		t.Fatalf("fork lost or polluted bridge: %+v %v", snap, err)
	}
}

// FS-18.A16: clone copies the source's frozen opt-out even after its persona
// has been changed to enable awareness for future launches.
func TestClonePreservesFrozenAwarenessAfterPersonaEdit(t *testing.T) {
	srv, ts, _ := cloneServer(t, map[string]string{"FAKEACP_CAPS": "1"})
	off := false
	role := config.Role{Title: "Unaware", SystemPrompt: "persona", ChuckAware: &off}
	if err := srv.configStore.WriteRole("unaware", role); err != nil {
		t.Fatal(err)
	}
	src := launchAndWaitIdle(t, ts, "unaware", "tmpproj")
	if resp, body := post(t, ts.URL+"/api/sessions/"+src+"/prompt", map[string]string{"text": "hello"}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("prompt = %d %s", resp.StatusCode, body)
	}
	waitStatus(t, srv, src, "idle")
	on := true
	role.ChuckAware = &on
	if err := srv.configStore.WriteRole("unaware", role); err != nil {
		t.Fatal(err)
	}
	resp, body := post(t, ts.URL+"/api/sessions/"+src+"/clone", map[string]string{})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("clone = %d %s", resp.StatusCode, body)
	}
	var out cloneResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	snap, err := srv.stateStore.ReadSession(out.Agent.AgentID)
	if err != nil || snap.ChuckAware {
		t.Fatalf("clone snapshot = %+v, err %v", snap, err)
	}
}

// FS-01.R39 — a clone name keeps the suffix within the display-name limit, and
// an unnamed source falls back to the curated suggestion.
func TestCloneNameAppendsCopyWithinTheLimit(t *testing.T) {
	if got := cloneName("Atlas Copy"); got != "Atlas Copy Copy" {
		t.Fatalf("cloneName = %q", got)
	}
	long := cloneName(strings.Repeat("é", maxAgentNameRunes))
	if utf8.RuneCountInString(long) != maxAgentNameRunes || !strings.HasSuffix(long, " Copy") {
		t.Fatalf("long clone name = %d runes", utf8.RuneCountInString(long))
	}
	if got := cloneName("  "); got != "" {
		t.Fatalf("unnamed clone name = %q, want the suggestion fallback", got)
	}
}

// FS-01.A20 / TS-03.R43: Clone creates one running agent with a distinct id,
// the same configured identity, a distinct native session, the source's visible
// history through its last completed turn plus a source-link marker; a later
// source turn stays on the source.
func TestCloneForksTheConversationIntoANewAgent(t *testing.T) {
	srv, ts, src := cloneServer(t, map[string]string{"FAKEACP_CAPS": "1"})
	update, err := srv.stateMgr.Touch(src)
	if err != nil || !update.Clone.Available {
		t.Fatalf("source clone affordance = %+v err %v", update.Clone, err)
	}
	resp, body := post(t, ts.URL+"/api/sessions/"+src+"/clone", map[string]string{})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("clone = %d %s", resp.StatusCode, body)
	}
	var out struct {
		Agent             state.Agent         `json:"agent"`
		Running           *state.RunningEntry `json:"running"`
		HistoryHandoff    string              `json:"history_handoff"`
		ForkedFromAgentID string              `json:"forked_from_agent_id"`
		ForkedFromSeq     int64               `json:"forked_from_seq"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	source, _ := srv.stateStore.ReadAgent(src)
	if out.Agent.AgentID == src || out.Agent.Role != source.Role || out.Agent.Project != source.Project ||
		out.Agent.Backend != source.Backend || out.Agent.Model != source.Model || out.Agent.Interface != source.Interface {
		t.Fatalf("clone identity = %+v, source %+v", out.Agent, source)
	}
	// FS-01.R39 — the clone is named after its source.
	if source.Name == "" || out.Agent.Name != source.Name+" Copy" {
		t.Fatalf("clone name = %q, source %q", out.Agent.Name, source.Name)
	}
	if out.Running == nil || out.Running.SessionID != "fake-fork-1" || out.HistoryHandoff != "native_fork" || out.ForkedFromAgentID != src {
		t.Fatalf("clone envelope = %s", body)
	}
	srcEvents := readEvents(t, srv, src)
	cloneEvents := readEvents(t, srv, out.Agent.AgentID)
	if out.ForkedFromSeq != srcEvents[len(srcEvents)-1].Seq {
		t.Fatalf("forked_from_seq = %d, source last = %d", out.ForkedFromSeq, srcEvents[len(srcEvents)-1].Seq)
	}
	// Sequence placeholders (a delivery marker, a retracted Steer) carry no
	// content and are not copied (TS-01.R54).
	srcEvents = slices.DeleteFunc(srcEvents, func(ev runtime.Event) bool {
		return ev.Type == runtime.EvSteerResolution && len(ev.Data) == 0
	})
	if len(cloneEvents) != len(srcEvents)+1 || cloneEvents[len(cloneEvents)-1].Type != runtime.EvForkBoundary {
		t.Fatalf("clone transcript = %+v", cloneEvents)
	}
	for i, ev := range srcEvents {
		if cloneEvents[i].Type != ev.Type || string(cloneEvents[i].Data) != string(ev.Data) {
			t.Fatalf("copied event %d = %+v, source %+v", i, cloneEvents[i], ev)
		}
	}
	var linked string
	if err := srv.stateStore.DB().QueryRow(`SELECT forked_from_agent_id FROM sessions WHERE agent_id = ?`, out.Agent.AgentID).Scan(&linked); err != nil || linked != src {
		t.Fatalf("lineage = %q, %v", linked, err)
	}

	// A later source turn never enters the clone.
	if resp, body := post(t, ts.URL+"/api/sessions/"+src+"/prompt", map[string]string{"text": "again"}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("source prompt = %d %s", resp.StatusCode, body)
	}
	waitStatus(t, srv, src, "idle")
	if got := readEvents(t, srv, out.Agent.AgentID); len(got) != len(cloneEvents) {
		t.Fatalf("source turn leaked into the clone: %d events, had %d", len(got), len(cloneEvents))
	}
}

// A stopped, non-archived source is cloneable from its last native session.
func TestCloneFromAStoppedSource(t *testing.T) {
	srv, ts, src := cloneServer(t, map[string]string{"FAKEACP_CAPS": "1"})
	if resp, body := post(t, ts.URL+"/api/sessions/"+src+"/stop", map[string]string{}); resp.StatusCode >= 300 {
		t.Fatalf("stop = %d %s", resp.StatusCode, body)
	}
	resp, body := post(t, ts.URL+"/api/sessions/"+src+"/clone", map[string]string{})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("clone of stopped source = %d %s", resp.StatusCode, body)
	}
	_ = srv
}

// TS-02.R35: a resumed, annotated source's session metadata and annotations
// stay with the source, so the clone keeps its own native session identity and
// lineage after the clone and after a reindex from its transcript.
func TestCloneLeavesSourceMetadataAndAnnotationsBehind(t *testing.T) {
	srv, ts, src := cloneServer(t, map[string]string{"FAKEACP_CAPS": "1"})
	if resp, body := post(t, ts.URL+"/api/sessions/"+src+"/stop", map[string]string{}); resp.StatusCode >= 300 {
		t.Fatalf("stop = %d %s", resp.StatusCode, body)
	}
	// What a resume and an annotation append, followed by a completed turn.
	w, err := transcript.Open(srv.configStore.Home(), src, nil)
	if err != nil {
		t.Fatalf("open source transcript: %v", err)
	}
	raw := func(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
	for _, ev := range []runtime.Event{
		{Type: runtime.EvSessionMeta, Seq: w.NextSeq(), Data: raw(runtime.SessionMetaData{SessionID: "source-resumed-native"})},
		{Type: runtime.EvAnnotation, Data: raw(runtime.AnnotationData{OverallInstruction: "source only"})},
		{Type: runtime.EvTurnEnd, Data: raw(runtime.TurnEndData{StopReason: "end_turn"})},
	} {
		if err := w.Append(ev); err != nil {
			t.Fatalf("append %s: %v", ev.Type, err)
		}
	}
	_ = w.Close()

	resp, body := post(t, ts.URL+"/api/sessions/"+src+"/clone", map[string]string{})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("clone = %d %s", resp.StatusCode, body)
	}
	var out struct {
		Agent state.Agent `json:"agent"`
	}
	_ = json.Unmarshal(body, &out)
	clone := out.Agent.AgentID
	all, err := transcript.ReadFile(srv.configStore.Home(), clone, transcript.ReadOptions{IncludeMeta: true})
	if err != nil {
		t.Fatalf("read clone: %v", err)
	}
	for _, ev := range all {
		if ev.Type == runtime.EvAnnotation || (ev.Type == runtime.EvSessionMeta && ev.Seq != 0) {
			t.Fatalf("clone copied a source-only record: %+v", ev)
		}
	}
	check := func(when string) {
		t.Helper()
		var sid, linked string
		if err := srv.stateStore.DB().QueryRow(`SELECT last_session_id, COALESCE(forked_from_agent_id, '') FROM sessions WHERE agent_id = ?`, clone).Scan(&sid, &linked); err != nil {
			t.Fatalf("%s: read clone session row: %v", when, err)
		}
		if sid != "fake-fork-1" || linked != src {
			t.Fatalf("%s: clone session = %q linked %q", when, sid, linked)
		}
	}
	check("after clone")
	srv.registry.Shutdown(context.Background())
	if err := index.Reindex(srv.configStore.Home(), srv.stateStore.DB()); err != nil {
		t.Fatalf("reindex: %v", err)
	}
	check("after reindex")
}

// A non-advertising runtime exposes no weaker clone path and leaves nothing.
func TestCloneUnavailableWithoutFork(t *testing.T) {
	srv, ts, src := cloneServer(t, nil)
	update, _ := srv.stateMgr.Touch(src)
	if update.Clone.Available || update.Clone.Reason != state.CloneReasonNoFork {
		t.Fatalf("affordance = %+v", update.Clone)
	}
	before, _ := filepath.Glob(filepath.Join(srv.configStore.Home(), "sessions", "*"))
	resp, body := post(t, ts.URL+"/api/sessions/"+src+"/clone", map[string]string{})
	if resp.StatusCode != http.StatusUnprocessableEntity || apiErrorCode(t, body) != "clone_unavailable" {
		t.Fatalf("clone without fork = %d %s", resp.StatusCode, body)
	}
	after, _ := filepath.Glob(filepath.Join(srv.configStore.Home(), "sessions", "*"))
	if len(after) != len(before) {
		t.Fatalf("a refused clone left state: %v -> %v", before, after)
	}
}

// A snapshot with no fork report refuses Clone with its own code and reason,
// distinct from an explicit refusal, and never forks (FS-01.R36, INV §20).
func TestCloneRefusesUnreportedForkDistinctly(t *testing.T) {
	srv, ts, src := cloneServer(t, nil)
	if _, err := srv.stateStore.DB().Exec(`UPDATE sessions SET runtime_capabilities_json = '{}' WHERE agent_id = ?`, src); err != nil {
		t.Fatal(err)
	}
	update, _ := srv.stateMgr.Touch(src)
	if update.Clone.Available || update.Clone.Reason != state.CloneReasonForkUnknown {
		t.Fatalf("affordance = %+v", update.Clone)
	}
	before, _ := filepath.Glob(filepath.Join(srv.configStore.Home(), "sessions", "*"))
	resp, body := post(t, ts.URL+"/api/sessions/"+src+"/clone", map[string]string{})
	if resp.StatusCode != http.StatusUnprocessableEntity || apiErrorCode(t, body) != runtime.CodeForkSupportUnknown {
		t.Fatalf("clone with unreported fork = %d %s", resp.StatusCode, body)
	}
	after, _ := filepath.Glob(filepath.Join(srv.configStore.Home(), "sessions", "*"))
	if len(after) != len(before) {
		t.Fatalf("a refused clone left state: %v -> %v", before, after)
	}
}

// A busy source cannot be cloned; a rejected fork creates no agent.
func TestCloneRefusalsLeaveNoPartialAgent(t *testing.T) {
	srv, ts, src := cloneServer(t, map[string]string{"FAKEACP_CAPS": "1"})
	if err := srv.stateStore.WriteStatus(state.Status{AgentID: src, State: "busy", Detail: "working"}); err != nil {
		t.Fatalf("WriteStatus: %v", err)
	}
	update, _ := srv.stateMgr.Touch(src)
	if update.Clone.Available || update.Clone.Reason != state.CloneReasonBusy {
		t.Fatalf("busy affordance = %+v", update.Clone)
	}
	resp, body := post(t, ts.URL+"/api/sessions/"+src+"/clone", map[string]string{})
	if resp.StatusCode != http.StatusConflict || apiErrorCode(t, body) != "agent_busy" {
		t.Fatalf("busy clone = %d %s", resp.StatusCode, body)
	}
	if err := srv.stateStore.WriteStatus(state.Status{AgentID: src, State: "idle"}); err != nil {
		t.Fatalf("WriteStatus: %v", err)
	}
	agents, _ := srv.stateStore.ListAgents()
	t.Setenv("FAKEACP_FORK_FAIL", "1")
	resp, body = post(t, ts.URL+"/api/sessions/"+src+"/clone", map[string]string{})
	if resp.StatusCode < 400 {
		t.Fatalf("rejected fork = %d %s", resp.StatusCode, body)
	}
	if after, _ := srv.stateStore.ListAgents(); len(after) != len(agents) {
		t.Fatalf("rejected fork left an agent: %d -> %d", len(agents), len(after))
	}
}
