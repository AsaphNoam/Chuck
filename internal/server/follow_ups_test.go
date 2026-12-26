package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// FS-24.A2: capture and formulation proceed while the parent is busy or
// stopped. The busy parent uses retained excerpts without touching its turn.
func TestFollowUpBusyAndStoppedOriginDoesNotWake(t *testing.T) {
	srv, h, id, _ := followUpServer(t, map[string]string{"FAKEACP_SCENARIO": "hold_turn", "FAKEACP_HOLD_SILENT": "1"})
	base := "/api/sessions/" + id
	const parentPrompt = "Keep this turn active."
	if code, body := sendJSON(t, h, http.MethodPost, base+"/prompt", map[string]string{"text": parentPrompt}); code != http.StatusAccepted {
		t.Fatalf("parent prompt %d: %s", code, body)
	}
	waitStatus(t, srv, id, "busy")
	// Busy can precede the write receipt that makes the prompt visible in history.
	waitFor(t, func() bool {
		return slices.ContainsFunc(readEvents(t, srv, id), func(ev runtime.Event) bool {
			var prompt runtime.UserPromptData
			return ev.Type == runtime.EvUserPrompt && json.Unmarshal(ev.Data, &prompt) == nil && prompt.Text == parentPrompt
		})
	})
	for _, phase := range []string{"busy", "stopped"} {
		t.Run(phase, func(t *testing.T) {
			if phase == "stopped" {
				if code, body := sendJSON(t, h, http.MethodPost, base+"/stop", nil); code != http.StatusOK {
					t.Fatalf("stop %d: %s", code, body)
				}
			}
			before, beforeErr := srv.stateStore.ReadRunning(id)
			eventsBefore := readEvents(t, srv, id)
			code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]string{
				"request_id": "capture-" + phase, "origin_agent_id": id, "input": "Consider retry policy.",
			})
			if code != http.StatusCreated {
				t.Fatalf("capture %d: %s", code, body)
			}
			item := decodeFollowUp(t, body)
			if item.Generation.State != "pending" || item.CaptureInput != "Consider retry policy." {
				t.Fatalf("capture = %+v", item)
			}
			done := waitFollowUp(t, srv, item.ItemID, func(f state.FollowUp) bool {
				return f.Generation.State == "completed" || f.Generation.State == "failed"
			})
			wantRoute := "fresh"
			if phase == "stopped" {
				wantRoute = "native"
			}
			if done.Generation.State != "completed" || done.Generation.Route != wantRoute {
				t.Fatalf("sidecar = %+v", done.Generation)
			}
			raw, err := os.ReadFile(os.Getenv("FAKEACP_PROMPT_LOG"))
			last := strings.TrimSpace(string(raw))
			last = last[strings.LastIndexByte(last, '\n')+1:]
			if err != nil || !strings.Contains(last, "RECENT CONVERSATION (excerpt)") ||
				!strings.Contains(last, parentPrompt) {
				t.Fatalf("sidecar did not receive the retained turn: %v", err)
			}
			after, afterErr := srv.stateStore.ReadRunning(id)
			eventsAfter := readEvents(t, srv, id)
			if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(beforeErr, afterErr) ||
				!reflect.DeepEqual(eventsBefore, eventsAfter) {
				t.Fatal("sidecar changed parent ownership or transcript")
			}
		})
	}
}

func sendJSON(t *testing.T, h http.Handler, method, path string, body any) (int, []byte) {
	t.Helper()
	var r *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	} else {
		r = bytes.NewReader(nil)
	}
	req := newLocalRequest(method, path, r)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

// followUpServer launches one idle fake-adapter chat in project "fuproj".
func followUpServer(t *testing.T, env map[string]string) (*Server, http.Handler, string, *int) {
	t.Helper()
	fake := buildFakeACP(t)
	prompts := filepath.Join(t.TempDir(), "prompts.log")
	t.Setenv("FAKEACP_SCENARIO", "stream_text")
	t.Setenv("FAKEACP_PROMPT_LOG", prompts)
	t.Setenv("FAKEACP_CAPS", "1") // advertises the session close/delete a sidecar requires
	t.Setenv("FAKEACP_FOLLOW_UP_REPLY", `{"title":"Settle the retry policy","description":"The pin asked about retries; a later turn chose three attempts."}`)
	for k, v := range env {
		t.Setenv(k, v)
	}
	srv := testServer(t, true)
	srv.registry.Chat().SetCommand(fake)
	if err := srv.configStore.WriteProject("fuproj", config.Project{Title: "Follow-ups", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if err := srv.configStore.WriteRole("furole", config.Role{Title: "Follow-up test"}); err != nil {
		t.Fatal(err)
	}
	h := srv.routes()
	t.Cleanup(func() { srv.registry.Shutdown(context.Background()) })
	resp, body := postJSONHandler(t, h, "/api/sessions", map[string]any{"role": "furole", "project": "fuproj"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch = %d %s", resp.StatusCode, body)
	}
	var launched sessionResponse
	if err := json.Unmarshal(body, &launched); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, srv, launched.Agent.AgentID, "idle")
	count := new(int)
	*count = promptCount(t, prompts)
	return srv, h, launched.Agent.AgentID, count
}

func decodeFollowUp(t *testing.T, body []byte) state.FollowUp {
	t.Helper()
	var f state.FollowUp
	if err := json.Unmarshal(body, &f); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return f
}

func waitFollowUp(t *testing.T, srv *Server, id string, done func(state.FollowUp) bool) state.FollowUp {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		f, err := srv.stateStore.ReadFollowUp(id)
		if err == nil && done(f) {
			return f
		}
		if time.Now().After(deadline) {
			t.Fatalf("follow-up %s never settled: %+v %v", id, f, err)
		}
		srv.dispatchFollowUpGenerations(context.Background())
		time.Sleep(20 * time.Millisecond)
	}
}

// FS-23.A1 / TS-16.R6/R7: a capture is saved and counted immediately, then a
// sidecar formulates it once; the origin chat gets no prompt, wake or event.
func TestFollowUpCaptureFormulatesWithoutTouchingOrigin(t *testing.T) {
	newDump := filepath.Join(t.TempDir(), "new.json")
	srv, h, agentID, before := followUpServer(t, map[string]string{"FAKEACP_NEW_RAW_DUMP": newDump})
	eventsBefore, _ := srv.stateStore.ReadSession(agentID)
	code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{
		"request_id": "cap-1", "origin_agent_id": agentID, "selection": "should retries back off?", "input": "check later",
		"sources": []map[string]any{{"label": "Pinned passage", "kind": "passage", "excerpt": "should retries back off?", "agent_id": agentID, "seq_from": 1, "seq_to": 1}},
	})
	if code != http.StatusCreated {
		t.Fatalf("create = %d %s", code, body)
	}
	f := decodeFollowUp(t, body)
	if f.Generation.State != "pending" || f.Status != "open" || f.CaptureSelection != "should retries back off?" {
		t.Fatalf("captured = %+v", f)
	}
	code, body = sendJSON(t, h, http.MethodGet, "/api/follow-ups?project=fuproj", nil)
	if code != http.StatusOK || !strings.Contains(string(body), `"open_total":1`) {
		t.Fatalf("list = %d %s", code, body)
	}
	// Replaying the capture returns the same item.
	if code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{
		"request_id": "cap-1", "origin_agent_id": agentID, "selection": "should retries back off?", "input": "check later",
		"sources": []map[string]any{{"label": "Pinned passage", "kind": "passage", "excerpt": "should retries back off?", "agent_id": agentID, "seq_from": 1, "seq_to": 1}},
	}); code != http.StatusOK || decodeFollowUp(t, body).ItemID != f.ItemID {
		t.Fatalf("replay = %d %s", code, body)
	}
	done := waitFollowUp(t, srv, f.ItemID, func(f state.FollowUp) bool { return f.Generation.State == "completed" })
	if done.Title != "Settle the retry policy" || done.Revision != 2 || done.Generation.Route != "native" {
		t.Fatalf("formulated = %+v", done)
	}
	// The sidecar prompt went to a temporary process; the origin received none.
	sidecarPrompts := 1
	if got := promptCount(t, os.Getenv("FAKEACP_PROMPT_LOG")); got != *before+sidecarPrompts {
		t.Fatalf("prompts = %d, want %d (origin untouched)", got, *before+sidecarPrompts)
	}
	eventsAfter, _ := srv.stateStore.ReadSession(agentID)
	if eventsAfter.LastSeq != eventsBefore.LastSeq {
		t.Fatalf("origin transcript changed: %d -> %d", eventsBefore.LastSeq, eventsAfter.LastSeq)
	}
	if agents, err := srv.stateStore.ListAgents(); err != nil || len(agents) != 1 {
		t.Fatalf("agents = %d %v; a sidecar must not register as an agent", len(agents), err)
	}
	// TS-15.R4: the sidecar session was offered only the attempt's retrieval
	// server, with only its two tools pre-allowed.
	raw, _ := os.ReadFile(newDump)
	if !strings.Contains(string(raw), `"name":"chuck-sidecar"`) || !strings.Contains(string(raw), "/mcp/sidecar") ||
		!strings.Contains(string(raw), `"allowedTools":["mcp__chuck-sidecar__search_conversation","mcp__chuck-sidecar__read_conversation"]`) {
		t.Fatalf("sidecar session/new = %s", raw)
	}
}

// TS-16.R5/R8: an operator edit during formulation supersedes it; the delayed
// result cannot overwrite the edit, and a stale edit conflicts with the
// current item in its details.
func TestFollowUpEditDuringFormulationWins(t *testing.T) {
	hold := filepath.Join(t.TempDir(), "release")
	srv, h, agentID, _ := followUpServer(t, map[string]string{"FAKEACP_FOLLOW_UP_HOLD": hold})
	_, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "cap-1", "origin_agent_id": agentID, "input": "rough thought"})
	f := decodeFollowUp(t, body)
	running := waitFollowUp(t, srv, f.ItemID, func(f state.FollowUp) bool { return f.Generation.State == "running" })
	code, body := sendJSON(t, h, http.MethodPatch, "/api/follow-ups/"+f.ItemID, map[string]any{"request_id": "e1", "expected_revision": running.Revision, "title": "Mine"})
	if code != http.StatusOK {
		t.Fatalf("edit = %d %s", code, body)
	}
	_ = os.WriteFile(hold, []byte("go"), 0o600)
	time.Sleep(300 * time.Millisecond)
	got, _ := srv.stateStore.ReadFollowUp(f.ItemID)
	if got.Title != "Mine" || got.Generation.State != "superseded" {
		t.Fatalf("after delayed result = %+v", got)
	}
	code, body = sendJSON(t, h, http.MethodPatch, "/api/follow-ups/"+f.ItemID, map[string]any{"request_id": "e2", "expected_revision": 1, "title": "Stale"})
	if code != http.StatusConflict || !strings.Contains(string(body), `"Mine"`) {
		t.Fatalf("stale edit = %d %s", code, body)
	}
}

// FS-23.A1 / TS-15.R2/R6 (FOLLOWUP-ACCEPTANCE-1): a normal parent turn sent
// while a native formulation is held does not fail the item. The native reply
// is discarded behind its snapshot fence and the attempt completes once on the
// fresh route from the frozen prefix.
func TestFollowUpParentTurnDuringNativeFormulationFallsBackToFresh(t *testing.T) {
	hold := filepath.Join(t.TempDir(), "release")
	srv, h, agentID, _ := followUpServer(t, map[string]string{"FAKEACP_FOLLOW_UP_HOLD": hold})
	_, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "cap-1", "origin_agent_id": agentID, "input": "rough thought"})
	f := decodeFollowUp(t, body)
	waitFollowUp(t, srv, f.ItemID, func(f state.FollowUp) bool { return f.Generation.State == "running" })
	prompts := os.Getenv("FAKEACP_PROMPT_LOG")
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if raw, _ := os.ReadFile(prompts); strings.Contains(string(raw), "formulating a follow-up") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("native formulation prompt never reached the adapter")
		}
	}
	headBefore, _ := srv.sidecarRetrieval.refs.TranscriptHead(agentID)
	if code, body := sendJSON(t, h, http.MethodPost, "/api/sessions/"+agentID+"/prompt", map[string]string{"text": "carry on"}); code != http.StatusAccepted {
		t.Fatalf("parent prompt = %d %s", code, body)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		head, _ := srv.sidecarRetrieval.refs.TranscriptHead(agentID)
		if status, err := srv.stateStore.ReadStatus(agentID); err == nil && status.State == "idle" && head > headBefore {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("parent turn never settled")
		}
	}
	_ = os.WriteFile(hold, []byte("go"), 0o600)
	done := waitFollowUp(t, srv, f.ItemID, func(f state.FollowUp) bool {
		return f.Generation.State == "completed" || f.Generation.State == "failed"
	})
	if done.Generation.State != "completed" || done.Generation.Route != "fresh" || done.Title != "Settle the retry policy" || done.Revision != 2 {
		t.Fatalf("formulation = %+v", done)
	}
}

func TestFollowUpOriginRevisionChangesBeforePublication(t *testing.T) {
	for _, route := range []string{runtime.SidecarRouteFresh, runtime.SidecarRouteNative} {
		t.Run(route, func(t *testing.T) {
			dir := t.TempDir()
			release := filepath.Join(dir, "release")
			closing := filepath.Join(dir, "closing")
			env := map[string]string{"FAKEACP_CLOSE_LOG": closing, "FAKEACP_CLOSE_HOLD_FILE": release}
			if route == runtime.SidecarRouteFresh {
				env = map[string]string{"FAKEACP_NEW_REJECT_RESUME": "1", "FAKEACP_FOLLOW_UP_HOLD": release}
			}
			srv, h, id, _ := followUpServer(t, env)
			t.Cleanup(func() { _ = os.WriteFile(release, nil, 0o600) })
			code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups",
				map[string]string{"request_id": "revision-fence", "origin_agent_id": id, "input": "Original capture"})
			if code != http.StatusCreated {
				t.Fatalf("capture %d: %s", code, body)
			}
			f := decodeFollowUp(t, body)
			srv.dispatchFollowUpGenerations(t.Context())
			log, marker := closing, `"sessionId"`
			if route == runtime.SidecarRouteFresh {
				log, marker = os.Getenv("FAKEACP_PROMPT_LOG"), "formulating a follow-up"
			}
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				raw, err := os.ReadFile(log)
				if err == nil && strings.Contains(string(raw), marker) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("%s sidecar did not reach its hold: %q (%v)", route, raw, err)
				}
			}
			// Settle a real Edit revision in the store without relying on a
			// session ID change. The native child has already returned its reply.
			const edit = "revision-during-sidecar"
			if err := srv.stateStore.CreateEdit(state.EditTransition{AgentID: id, RequestID: edit, MessageSeq: 1}); err != nil {
				t.Fatal(err)
			}
			if rev, err := srv.stateStore.DecideEdit(id, edit, 1, 1, ""); err != nil || rev != 1 {
				t.Fatalf("edit decision: revision=%d err=%v", rev, err)
			}
			if err := srv.stateStore.FinishEdit(id, edit); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(release, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			done := waitFollowUp(t, srv, f.ItemID, func(f state.FollowUp) bool {
				return f.Generation.State == "completed" || f.Generation.State == "failed"
			})
			if done.Generation.State != "failed" || done.Generation.Route != route ||
				!strings.Contains(done.Generation.Error, "originating conversation changed") ||
				done.Title != f.Title || done.Description != f.Description || done.Revision != f.Revision {
				t.Fatalf("stale result changed the capture: %+v", done)
			}
			if owed, err := srv.stateStore.PendingSidecarCleanups(); err != nil || len(owed) != 0 {
				t.Fatalf("disposal did not settle: %+v (%v)", owed, err)
			}
		})
	}
}

func TestFollowUpRetryIncludesSavedSourceExcerpts(t *testing.T) {
	srv, h, id, _ := followUpServer(t, nil)
	code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{
		"request_id": "sources-only", "origin_agent_id": id,
		"sources": []followUpSourceInput{{Kind: "file", Path: "plan.md", Excerpt: "original saved file evidence"}},
	})
	if code != http.StatusCreated {
		t.Fatalf("capture %d: %s", code, body)
	}
	f := decodeFollowUp(t, body)
	path := "/api/follow-ups/" + f.ItemID
	long := "added saved evidence " + strings.Repeat("界", 19000) + "outside excerpt budget"
	code, body = sendJSON(t, h, http.MethodPatch, path, map[string]any{
		"request_id": "add-sources", "expected_revision": f.Revision,
		"add_sources": []followUpSourceInput{
			{Kind: "file", Path: "policy.md", Excerpt: long},
			{Kind: "file", Path: "decision.md", Excerpt: "saved evidence after the large source"},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("add sources %d: %s", code, body)
	}
	code, body = sendJSON(t, h, http.MethodPatch, path, map[string]any{
		"request_id": "retry-sources", "expected_revision": decodeFollowUp(t, body).Revision, "retry": true,
	})
	if code != http.StatusOK {
		t.Fatalf("retry %d: %s", code, body)
	}
	done := waitFollowUp(t, srv, f.ItemID, func(f state.FollowUp) bool {
		return f.Generation.State == "completed" || f.Generation.State == "failed"
	})
	if done.Generation.State != "completed" || done.Sources[1].Excerpt != long {
		t.Fatalf("retry did not preserve and formulate the saved sources: %s", done.Generation.Error)
	}
	raw, err := os.ReadFile(os.Getenv("FAKEACP_PROMPT_LOG"))
	wire := string(raw)
	for _, want := range []string{"original saved file evidence", "added saved evidence", "[saved excerpt clipped]", "saved evidence after the large source"} {
		if !strings.Contains(wire, want) {
			t.Errorf("provider input missing %q (%v)", want, err)
		}
	}
	if strings.Contains(wire, "outside excerpt budget") {
		t.Fatal("provider received the clipped end of the large source")
	}
}

func TestFollowUpResolveBetweenClaimAndWorkerRegistration(t *testing.T) {
	dump := filepath.Join(t.TempDir(), "session-new")
	srv, h, id, _ := followUpServer(t, map[string]string{"FAKEACP_NEW_RAW_DUMP": dump})
	if err := os.Remove(dump); err != nil {
		t.Fatal(err)
	}
	sidecarTranscript(t, srv, id, "Evidence that would qualify for retrieval.")
	code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups",
		map[string]string{"request_id": "claim-resolve", "origin_agent_id": id, "input": "Original capture"})
	if code != http.StatusCreated {
		t.Fatalf("capture %d: %s", code, body)
	}
	f := decodeFollowUp(t, body)
	claimed, ok, err := srv.stateStore.ClaimFollowUpGeneration(f.ItemID)
	if err != nil || !ok {
		t.Fatalf("claim: %v (%v)", ok, err)
	}
	code, body = sendJSON(t, h, http.MethodPatch, "/api/follow-ups/"+f.ItemID, map[string]any{
		"request_id": "resolve-claimed", "expected_revision": claimed.Revision, "status": "resolved",
	})
	if code != http.StatusOK {
		t.Fatalf("resolve %d: %s", code, body)
	}
	resolved := decodeFollowUp(t, body)
	if resolved.Status != "resolved" || resolved.Generation.State != "superseded" {
		t.Fatalf("resolve did not supersede the claimed attempt: %+v", resolved)
	}
	if srv.followUps().generation.startClaimed(t.Context(), claimed, srv.runFollowUpGeneration) {
		t.Fatal("superseded claim started a sidecar worker")
	}
	srv.sidecarRetrieval.mu.Lock()
	grants := len(srv.sidecarRetrieval.grants)
	srv.sidecarRetrieval.mu.Unlock()
	if _, err := os.Stat(dump); !os.IsNotExist(err) || grants != 0 {
		t.Fatalf("superseded claim could allocate a session or grant: session log err=%v, grants=%d", err, grants)
	}
}

// TS-16.R1/R4: a recreated project with the same slug gets a new collection;
// the old one stays readable to the operator by collection id, and an item ID
// cannot be read through another project's agent scope.
func TestFollowUpProjectRecreationKeepsCollectionsApart(t *testing.T) {
	srv, h, agentID, _ := followUpServer(t, nil)
	_, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "cap-1", "origin_agent_id": agentID, "input": "old"})
	old := decodeFollowUp(t, body)
	if err := srv.configStore.DeleteProject("fuproj"); err != nil {
		t.Fatal(err)
	}
	if err := srv.configStore.WriteProject("fuproj", config.Project{Title: "Recreated", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	code, body := sendJSON(t, h, http.MethodGet, "/api/follow-ups?project=fuproj", nil)
	if code != http.StatusOK || strings.Contains(string(body), old.ItemID) {
		t.Fatalf("recreated project sees old items: %d %s", code, body)
	}
	code, body = sendJSON(t, h, http.MethodGet, "/api/follow-ups?collection="+old.CollectionID, nil)
	if code != http.StatusOK || !strings.Contains(string(body), old.ItemID) {
		t.Fatalf("retained collection = %d %s", code, body)
	}
	// The old origin stays bound to its retained collection.
	if c, err := srv.followUpCollectionForAgent(agentID); err != nil || c.CollectionID != old.CollectionID {
		t.Fatalf("origin binding = %+v %v", c, err)
	}
	// Agents launched in the recreated project cannot read the old item.
	newAgent := state.Agent{AgentID: "a_new01", Name: "New", Project: "fuproj", Backend: "claude", Interface: "chat", CreatedAt: time.Now().UTC().Add(time.Second)}
	if err := srv.stateStore.WriteAgent(newAgent); err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.followUpItem(followUpCaller{AgentID: "a_new01"}, old.ItemID); err == nil {
		t.Fatal("agent in recreated project read an old item")
	}
}

// FS-23.R6 / TS-16.R5: an agent creates a finished item with no provider
// work; its stale update returns a typed conflict carrying the current item.
func TestFollowUpAgentToolsFinishedItemsAndConflict(t *testing.T) {
	srv, _, agentID, before := followUpServer(t, nil)
	created, replay, err := srv.AgentCreateFollowUp(agentID, messaging.AgentFollowUpCreate{RequestID: "a1", Title: "Check retries", Description: "Decide the policy."})
	if err != nil || replay {
		t.Fatalf("create = %v %v", err, replay)
	}
	f := created.(state.FollowUp)
	if f.Generation.State != "none" || f.CreatedBy != "agent:"+agentID || f.Title != "Check retries" {
		t.Fatalf("agent item = %+v", f)
	}
	if _, _, err := srv.AgentCreateFollowUp(agentID, messaging.AgentFollowUpCreate{RequestID: "a2", Title: "", Description: "x"}); err == nil {
		t.Fatal("agent created an item without a title")
	}
	resolved := "resolved"
	if _, _, err := srv.AgentUpdateFollowUp(agentID, f.ItemID, messaging.AgentFollowUpUpdate{RequestID: "u1", ExpectedRevision: 1, Status: resolved}); err != nil {
		t.Fatal(err)
	}
	_, _, err = srv.AgentUpdateFollowUp(agentID, f.ItemID, messaging.AgentFollowUpUpdate{RequestID: "u2", ExpectedRevision: 1, Status: "open"})
	fe, ok := err.(*messaging.FollowUpError)
	if !ok || fe.Code != "follow_up_conflict" || fe.Current.(state.FollowUp).Status != "resolved" {
		t.Fatalf("stale update = %#v", err)
	}
	srv.dispatchFollowUpGenerations(context.Background())
	time.Sleep(100 * time.Millisecond)
	if got := promptCount(t, os.Getenv("FAKEACP_PROMPT_LOG")); got != *before {
		t.Fatalf("agent-authored item caused provider work: %d prompts", got-*before)
	}
	page, err := srv.AgentListFollowUps(agentID, "resolved", "", 10)
	if err != nil || len(page.(map[string]any)["items"].([]state.FollowUp)) != 1 {
		t.Fatalf("list = %+v %v", page, err)
	}
}

// SIDECAR-DESIGN-2 (TS-15.R8): an owed disposal outlives the formulation that
// created it. A Codex session recorded before the item was superseded is
// deleted with the Codex backend that created it, after the origin moved to
// another provider; a disposal that cannot run stays owed and visible.
func TestSidecarCleanupUsesCreatingBackendAndStaysOwed(t *testing.T) {
	deleted := filepath.Join(t.TempDir(), "delete.json")
	// A Codex home with native instructions, which a sidecar keeps; its
	// disposal must not be refused for them as a quota check's would be.
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "AGENTS.md"), []byte("Prefer small diffs.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv, h, agentID, _ := followUpServer(t, map[string]string{"FAKEACP_DELETE_LOG": deleted, "HOME": home})
	_, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "cap-1", "origin_agent_id": agentID, "input": "rough"})
	f := decodeFollowUp(t, body)
	waitFollowUp(t, srv, f.ItemID, func(f state.FollowUp) bool { return f.Generation.State == "completed" })
	// The creating attempt crashed after an edit superseded it: only the
	// cleanup row remains, and the origin agent now runs Claude.
	if a, _ := srv.stateStore.ReadAgent(agentID); a.Backend != "claude" {
		t.Fatalf("origin backend = %q", a.Backend)
	}
	owed := []state.SidecarCleanup{
		{Attempt: "att_codex", Consumer: "follow-up", OwnerID: f.ItemID, Session: "sess_codex_1", BackendType: "codex-acp", BackendID: "codex", ModelKey: "gpt-5.5", SourceCwd: t.TempDir()},
		{Attempt: "att_gone", Consumer: "follow-up", OwnerID: f.ItemID, Session: "sess_gone_1", BackendType: "codex-acp", BackendID: "removed", ModelKey: "m"},
		// A Claude session was never persisted: nothing stays owed even after
		// its backend was removed.
		{Attempt: "att_claude", Consumer: "follow-up", OwnerID: f.ItemID, Session: "sess_claude_1", BackendType: "claude-acp", BackendID: "removed", ModelKey: "m"},
	}
	for _, c := range owed {
		if err := srv.stateStore.RecordSidecarCleanup(c); err != nil {
			t.Fatal(err)
		}
	}
	for restart := 0; restart < 2; restart++ {
		if _, err := srv.stateStore.InterruptFollowUpGenerations(); err != nil {
			t.Fatal(err)
		}
		srv.reconcileSidecarCleanups(context.Background())
	}
	if raw, _ := os.ReadFile(deleted); !strings.Contains(string(raw), "sess_codex_1") {
		left, _ := srv.stateStore.PendingSidecarCleanups()
		t.Fatalf("the Codex session was not deleted with its own backend: %s %+v", raw, left)
	}
	left, err := srv.stateStore.PendingSidecarCleanups()
	if err != nil || len(left) != 1 || left[0].Attempt != "att_gone" || left[0].Tries != 1 || left[0].LastError == "" {
		t.Fatalf("owed after reconcile = %+v %v", left, err)
	}
	// Resolving the item does not drop the owed disposal.
	code, body := sendJSON(t, h, http.MethodPatch, "/api/follow-ups/"+f.ItemID, map[string]any{"request_id": "r1", "expected_revision": f.Revision + 1, "status": "resolved"})
	if code != http.StatusOK {
		t.Fatalf("resolve = %d %s", code, body)
	}
	code, body = sendJSON(t, h, http.MethodGet, "/api/follow-ups?project=fuproj", nil)
	if code != http.StatusOK || !strings.Contains(string(body), `"cleanup_owed":1`) {
		t.Fatalf("owed disposal not visible: %d %s", code, body)
	}
}

// SIDECAR-DESIGN-2 (TS-15.R8): a formulation records its session as owed,
// with the creating backend, while it runs, and clears it once the attempt
// confirms disposal.
func TestSidecarCleanupRecordedWhileRunningAndClearedOnDisposal(t *testing.T) {
	hold := filepath.Join(t.TempDir(), "release")
	srv, h, agentID, _ := followUpServer(t, map[string]string{"FAKEACP_FOLLOW_UP_HOLD": hold})
	_, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "cap-1", "origin_agent_id": agentID, "input": "rough"})
	f := decodeFollowUp(t, body)
	running := waitFollowUp(t, srv, f.ItemID, func(f state.FollowUp) bool { return f.Generation.State == "running" && f.Generation.Session != "" })
	owed, err := srv.stateStore.PendingSidecarCleanups()
	if err != nil || len(owed) != 1 || owed[0].Attempt != running.Generation.Attempt || owed[0].Session != running.Generation.Session ||
		owed[0].BackendID != "claude" || owed[0].BackendType != "claude-acp" || owed[0].OwnerID != f.ItemID {
		t.Fatalf("owed while running = %+v %v", owed, err)
	}
	// The reconciler leaves a running attempt's disposal to that attempt.
	srv.reconcileSidecarCleanups(context.Background())
	if again, _ := srv.stateStore.PendingSidecarCleanups(); len(again) != 1 || again[0].Tries != 0 {
		t.Fatalf("reconcile touched a running attempt: %+v", again)
	}
	_ = os.WriteFile(hold, []byte("go"), 0o600)
	waitFollowUp(t, srv, f.ItemID, func(f state.FollowUp) bool { return f.Generation.State == "completed" })
	deadline := time.Now().Add(5 * time.Second)
	for {
		left, _ := srv.stateStore.PendingSidecarCleanups()
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("disposed attempt still owed: %+v", left)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// SIDECAR-DESIGN-3 (TS-16.R1): an agent launched into a recreated project
// before any follow-up access belongs to the new incarnation, and an old
// origin still cannot acquire it.
func TestFollowUpReplacementAgentJoinsNewCollection(t *testing.T) {
	srv, h, oldAgent, _ := followUpServer(t, nil)
	_, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "cap-1", "origin_agent_id": oldAgent, "input": "old"})
	old := decodeFollowUp(t, body)
	if err := srv.configStore.DeleteProject("fuproj"); err != nil {
		t.Fatal(err)
	}
	if err := srv.configStore.WriteProject("fuproj", config.Project{Title: "Recreated", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	resp, body := postJSONHandler(t, h, "/api/sessions", map[string]any{"role": "furole", "project": "fuproj"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("launch = %d %s", resp.StatusCode, body)
	}
	var launched sessionResponse
	if err := json.Unmarshal(body, &launched); err != nil {
		t.Fatal(err)
	}
	newAgent := launched.Agent.AgentID
	waitStatus(t, srv, newAgent, "idle")
	// Creation precedes the first follow-up access by more than the stored
	// timestamps' one-second resolution.
	created, err := srv.stateStore.ReadAgent(newAgent)
	if err != nil {
		t.Fatal(err)
	}
	created.CreatedAt = created.CreatedAt.Add(-5 * time.Second)
	if err := srv.stateStore.WriteAgent(created); err != nil {
		t.Fatal(err)
	}
	// The new agent's first follow-up request succeeds in the new collection.
	code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "cap-2", "origin_agent_id": newAgent, "input": "new"})
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("replacement capture = %d %s", code, body)
	}
	fresh := decodeFollowUp(t, body)
	if fresh.CollectionID == old.CollectionID {
		t.Fatalf("replacement joined the retained collection %s", old.CollectionID)
	}
	if c, err := srv.followUpCollectionForAgent(newAgent); err != nil || c.CollectionID != fresh.CollectionID {
		t.Fatalf("replacement binding = %+v %v", c, err)
	}
	// The old origin stays bound to its retained collection.
	if c, err := srv.followUpCollectionForAgent(oldAgent); err != nil || c.CollectionID != old.CollectionID {
		t.Fatalf("old origin binding = %+v %v", c, err)
	}
	if _, _, err := srv.followUpItem(followUpCaller{AgentID: oldAgent}, fresh.ItemID); err == nil {
		t.Fatal("an old origin read the new incarnation's item")
	}
}

// TS-15.R9, TS-16.R8, INV §§4/23: resolving a follow-up while it formulates
// revokes the attempt's retrieval grant at once. While the adapter is still
// disposing the temporary session, the old token can neither connect nor read.
func TestFollowUpResolveRevokesRetrievalBeforeCleanup(t *testing.T) {
	dir := t.TempDir()
	closing, released := filepath.Join(dir, "closing"), filepath.Join(dir, "released")
	// The sidecar turn stays open until cancelled, and its disposal is held.
	srv, h, agentID, _ := followUpServer(t, map[string]string{
		"FAKEACP_SCENARIO": "hold_turn", "FAKEACP_FOLLOW_UP_REPLY": "",
		"FAKEACP_CLOSE_LOG": closing, "FAKEACP_CLOSE_HOLD_FILE": released,
	})
	t.Cleanup(func() { _ = os.WriteFile(released, nil, 0o600) })
	ts := httptest.NewServer(h)
	defer ts.Close()
	sidecarTranscript(t, srv, agentID, "frozen evidence for the old attempt")
	code, payload := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{
		"request_id": "revoke-on-resolve", "origin_agent_id": agentID, "selection": "frozen evidence",
	})
	if code != http.StatusCreated {
		t.Fatalf("create %d %s", code, payload)
	}
	f := decodeFollowUp(t, payload)
	srv.dispatchFollowUpGenerations(t.Context())
	r := srv.sidecarRetrieval
	var token string
	for deadline := time.Now().Add(10 * time.Second); token == "" && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		r.mu.Lock()
		for key := range r.grants {
			token = key
		}
		r.mu.Unlock()
	}
	if token == "" {
		_, body := sendJSON(t, h, http.MethodGet, "/api/follow-ups/"+f.ItemID, nil)
		t.Fatalf("the attempt was never granted retrieval: %s", body)
	}
	cs, err := sidecarClient(t, ts.URL+"/mcp/sidecar", token)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if isErr, out := sidecarCall(t, cs, sidecarSearchTool, map[string]any{"query": "old attempt"}); isErr || !strings.Contains(out, "frozen evidence") {
		t.Fatalf("live attempt could not read: %v %s", isErr, out)
	}

	// The grant precedes sidecar startup. Wait for the provider to receive
	// the held prompt so resolving the item has a session to dispose.
	prompts := os.Getenv("FAKEACP_PROMPT_LOG")
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if raw, _ := os.ReadFile(prompts); strings.Contains(string(raw), "formulating a follow-up") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("formulation prompt never reached the adapter")
		}
	}

	code, payload = sendJSON(t, h, http.MethodPatch, "/api/follow-ups/"+f.ItemID, map[string]any{
		"request_id": "revoke-on-resolve-resolve", "expected_revision": f.Revision, "status": "resolved",
	})
	if code != http.StatusOK {
		t.Fatalf("resolve %d %s", code, payload)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(closing); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the adapter never began disposing the session")
		}
	}
	// Cleanup is still held open here.
	if _, err := sidecarClient(t, ts.URL+"/mcp/sidecar", token); err == nil {
		t.Fatal("the resolved attempt's token connected during cleanup")
	}
	if _, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: sidecarSearchTool, Arguments: map[string]any{"query": "old attempt"}}); err == nil {
		t.Fatal("the resolved attempt's open session still answered during cleanup")
	}
}

// SIDECAR-RESTART-SCRATCH-1 (TS-15.R8/R9): a formulation's temporary directory
// carries this home's tag, and the follow-up worker's startup removes a tagged
// directory a crash left behind without touching another home's.
func TestFollowUpWorkerStartupRemovesCrashScratch(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cwdLog := filepath.Join(t.TempDir(), "cwd.log")
	srv, h, agentID, _ := followUpServer(t, map[string]string{"TMPDIR": tmp, "FAKEACP_CWD_LOG": cwdLog})
	owner := srv.sidecarScratchOwner()
	_, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "cap-1", "origin_agent_id": agentID, "input": "rough"})
	f := decodeFollowUp(t, body)
	waitFollowUp(t, srv, f.ItemID, func(f state.FollowUp) bool { return f.Generation.State == "completed" })
	// The origin agent started first; the formulation's adapter ran last.
	raw, _ := os.ReadFile(cwdLog)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	scratch := lines[len(lines)-1]
	if len(lines) < 2 || filepath.Dir(scratch) != tmp || !strings.HasPrefix(filepath.Base(scratch), "chuck-sidecar-"+owner+"-") {
		t.Fatalf("formulation cwd = %q", lines)
	}
	if _, err := os.Stat(scratch); !os.IsNotExist(err) {
		t.Fatalf("formulation scratch survived disposal: %v", err)
	}
	crashed := filepath.Join(tmp, "chuck-sidecar-"+owner+"-crashed")
	otherHome := filepath.Join(tmp, "chuck-sidecar-"+runtime.SidecarScratchOwner(t.TempDir())+"-live")
	for _, dir := range []string{crashed, otherHome} {
		if err := os.MkdirAll(filepath.Join(dir, "nested"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.startFollowUpWorker(ctx)
	if _, err := os.Stat(crashed); !os.IsNotExist(err) {
		t.Fatalf("crash scratch survived startup: %v", err)
	}
	if _, err := os.Stat(filepath.Join(otherHome, "nested")); err != nil {
		t.Fatalf("another home's directory was removed: %v", err)
	}
}

// FS-23.A5 / TS-16.R5/R10: an operator project-wide item names the project,
// has no origin, is saved finished without provider work, refuses Retry and
// source delivery, and still revisits another agent.
func TestFollowUpProjectWideCreate(t *testing.T) {
	srv, h, agentID, before := followUpServer(t, nil)
	code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "p0", "project": "fuproj"})
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("untitled project item = %d %s", code, body)
	}
	code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "p1", "project": "fuproj", "origin_agent_id": agentID, "title": "x"})
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("project and origin together = %d %s", code, body)
	}
	code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "p2", "origin_agent_id": agentID, "input": "x", "title": "prose"})
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("operator chat capture with prose = %d %s", code, body)
	}
	payload := map[string]any{"request_id": "p3", "project": "fuproj", "title": "  Pick a licence  ", "description": "Before the first release."}
	code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups", payload)
	if code != http.StatusCreated {
		t.Fatalf("project item = %d %s", code, body)
	}
	f := decodeFollowUp(t, body)
	if f.OriginAgentID != "" || f.Title != "Pick a licence" || f.Description != "Before the first release." || f.Generation.State != "none" {
		t.Fatalf("project item = %+v", f)
	}
	if code, _ = sendJSON(t, h, http.MethodPost, "/api/follow-ups", payload); code != http.StatusOK {
		t.Fatalf("replay = %d", code)
	}
	code, body = sendJSON(t, h, http.MethodGet, "/api/follow-ups?project=fuproj", nil)
	var page struct {
		Items      []state.FollowUp `json:"items"`
		OpenCounts map[string]int   `json:"open_counts"`
		OpenTotal  int              `json:"open_total"`
	}
	if err := json.Unmarshal(body, &page); err != nil || code != http.StatusOK || len(page.Items) != 1 || page.OpenCounts[""] != 1 || page.OpenTotal != 1 {
		t.Fatalf("list = %d %s", code, body)
	}
	code, body = sendJSON(t, h, http.MethodPatch, "/api/follow-ups/"+f.ItemID, map[string]any{"request_id": "r1", "expected_revision": f.Revision, "retry": true})
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("retry of a project item = %d %s", code, body)
	}
	srv.dispatchFollowUpGenerations(context.Background())
	time.Sleep(100 * time.Millisecond)
	if got := promptCount(t, os.Getenv("FAKEACP_PROMPT_LOG")); got != *before {
		t.Fatalf("project item caused provider work: %d prompts", got-*before)
	}
	code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", revisitRequest("rv-src", []state.FollowUp{f}, "source", ""))
	if code != http.StatusUnprocessableEntity || !strings.Contains(string(body), "no source agent") {
		t.Fatalf("source revisit of a project item = %d %s", code, body)
	}
	code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups/revisits", revisitRequest("rv-agent", []state.FollowUp{f}, "agent", agentID))
	if code >= 300 || !strings.Contains(string(body), "delivered") {
		t.Fatalf("another-agent revisit of a project item = %d %s", code, body)
	}
}

// PROJECT-FU-1/-2 (FS-23.R2, TS-16.R1/R9): the project view names its project
// with the chosen chat. Admission refuses a stopped chat and a same-slug chat
// retained from a replaced definition, writes nothing to either collection,
// and still replays a request that committed before the chat stopped. Direct
// chat capture is not narrowed.
func TestFollowUpProjectFormOriginAdmission(t *testing.T) {
	srv, h, agentID, _ := followUpServer(t, nil)
	roster := func() []string {
		t.Helper()
		code, body := sendJSON(t, h, http.MethodGet, "/api/follow-ups?project=fuproj", nil)
		var page struct {
			OriginAgents []string `json:"origin_agents"`
		}
		if err := json.Unmarshal(body, &page); err != nil || code != http.StatusOK {
			t.Fatalf("list = %d %s", code, body)
		}
		return page.OriginAgents
	}
	if got := roster(); len(got) != 1 || got[0] != agentID {
		t.Fatalf("roster = %v, want [%s]", got, agentID)
	}
	committed := map[string]any{"request_id": "pf-1", "project": "fuproj", "origin_agent_id": agentID, "input": "Check the retry policy."}
	code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", committed)
	if code != http.StatusCreated {
		t.Fatalf("running chat = %d %s", code, body)
	}
	first := decodeFollowUp(t, body)
	if code, body := sendJSON(t, h, http.MethodPost, "/api/sessions/"+agentID+"/stop", nil); code != http.StatusOK {
		t.Fatalf("stop = %d %s", code, body)
	}
	if code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups", committed); code != http.StatusOK || decodeFollowUp(t, body).ItemID != first.ItemID {
		t.Fatalf("replay after stop = %d %s", code, body)
	}
	code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "pf-2", "project": "fuproj", "origin_agent_id": agentID, "input": "Later thought."})
	if code != http.StatusUnprocessableEntity || !strings.Contains(string(body), "no longer running") {
		t.Fatalf("stopped chat = %d %s", code, body)
	}
	// Direct chat capture from the stopped chat's own tab still saves.
	if code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "pf-3", "origin_agent_id": agentID, "input": "From the tab."}); code != http.StatusCreated {
		t.Fatalf("direct capture from a stopped chat = %d %s", code, body)
	}
	old, err := srv.followUpCollectionForAgent(agentID)
	if err != nil {
		t.Fatal(err)
	}

	// A replacement definition with the same slug: the retained chat runs
	// again but belongs to the old collection.
	if code, body := sendJSON(t, h, http.MethodPost, "/api/sessions/"+agentID+"/resume", nil); code >= 300 {
		t.Fatalf("resume = %d %s", code, body)
	}
	waitStatus(t, srv, agentID, "idle")
	if err := srv.configStore.DeleteProject("fuproj"); err != nil {
		t.Fatal(err)
	}
	if err := srv.configStore.WriteProject("fuproj", config.Project{Title: "Recreated", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if got := roster(); len(got) != 0 {
		t.Fatalf("replacement roster offers retained chats: %v", got)
	}
	code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "pf-4", "project": "fuproj", "origin_agent_id": agentID, "input": "Stale roster."})
	if code != http.StatusUnprocessableEntity || !strings.Contains(string(body), "not in this project") {
		t.Fatalf("retained chat in replacement = %d %s", code, body)
	}
	active, err := srv.activeFollowUpCollection("fuproj")
	if err != nil || active.CollectionID == old.CollectionID {
		t.Fatalf("active collection = %+v %v", active, err)
	}
	for _, c := range []struct {
		id   string
		want int
	}{{active.CollectionID, 0}, {old.CollectionID, 2}} {
		counts, err := srv.stateStore.FollowUpOpenCounts(c.id)
		if err != nil {
			t.Fatal(err)
		}
		if counts[agentID] != c.want {
			t.Fatalf("collection %s open = %v, want %d", c.id, counts, c.want)
		}
	}
}

// ARCH-POST028-8 (FS-23.R4, TS-16.R3): retained navigation is exact only when
// the whole saved range is active. An Edit that supersedes part of a
// multi-event passage while its first event survives yields the saved-evidence
// fallback, and a file source keeps its qualified identity.
func TestFollowUpSourceMatchChecksWholeRange(t *testing.T) {
	srv, h, id, _ := followUpServer(t, nil)
	if rec := serveLocal(t, h, http.MethodPost, "/api/sessions/"+id+"/stop", nil); rec.Code >= 300 {
		t.Fatalf("stop = %d %s", rec.Code, rec.Body)
	}
	waitStatus(t, srv, id, "done")
	w, err := transcript.Open(srv.configStore.Home(), id, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	appendEvent := func(seq int64, kind string, data any) {
		t.Helper()
		raw, _ := json.Marshal(data)
		if err := w.Append(runtime.Event{AgentID: id, Seq: seq, Type: kind, Data: raw}); err != nil {
			t.Fatal(err)
		}
	}
	appendEvent(100, runtime.EvUserPrompt, runtime.UserPromptData{Text: "Pick a retry policy."})
	appendEvent(101, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "Infinite retries."})
	appendEvent(102, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "No backoff."})
	code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{
		"request_id": "range", "origin_agent_id": id,
		"sources": []followUpSourceInput{
			{Kind: "passage", AgentID: id, SeqFrom: 100, SeqTo: 102, Excerpt: "Pick a retry policy. Infinite retries. No backoff."},
			{Kind: "file", AgentID: id, Path: "plan.md", Excerpt: "plan"},
			{Kind: "passage", AgentID: id, SeqFrom: 100, SeqTo: 140, Excerpt: "past the end"},
		},
	})
	if code != http.StatusCreated {
		t.Fatalf("capture %d: %s", code, body)
	}
	f := decodeFollowUp(t, body)
	match := func(src state.FollowUpSource) string {
		t.Helper()
		code, body := sendJSON(t, h, http.MethodGet, "/api/follow-ups/"+f.ItemID+"/sources/"+src.SourceID+"/match", nil)
		var out followUpSourceMatch
		if code != http.StatusOK || json.Unmarshal(body, &out) != nil {
			t.Fatalf("match %d: %s", code, body)
		}
		return out.State
	}
	if got := match(f.Sources[0]); got != "exact" {
		t.Fatalf("intact range = %q", got)
	}
	if got := match(f.Sources[2]); got != "missing" {
		t.Fatalf("range past active history = %q", got)
	}
	saved, err := srv.stateStore.ReadFollowUp(f.ItemID)
	if err != nil || saved.Sources[1].FileIdentity == "" || !strings.HasSuffix(saved.Sources[1].FileIdentity, string(filepath.Separator)+"plan.md") {
		t.Fatalf("file identity = %+v (%v)", saved.Sources, err)
	}
	if got := match(f.Sources[1]); got != "unverified" {
		t.Fatalf("same file = %q", got)
	}
	appendEvent(103, runtime.EvConversationRevision, runtime.ConversationRevisionData{RequestID: "r1", Revision: 1, ReplacesFromSeq: 101, ReplacesThroughSeq: 102})
	appendEvent(104, runtime.EvAssistantText, runtime.AssistantTextData{Delta: "Three attempts."})
	if got := match(f.Sources[0]); got != "superseded" {
		t.Fatalf("partly superseded range with its first event kept = %q", got)
	}
	// A row saved before v89 with only seq_from is a single-event range.
	legacy := f.Sources[0]
	legacy.SeqFrom, legacy.SeqTo = 104, 0
	if got, err := srv.sidecarRetrieval.refs.MatchTranscriptSource(t.Context(), legacy, 1); err != nil || got != "exact" {
		t.Fatalf("legacy single-event source = %q (%v)", got, err)
	}
}

// ARCH-POST028-13 (TS-15.R8, TS-16.R7): historical disposals whose provider
// never answers run off the formulation loop in a bounded batch, so a new
// capture starts while several of them are still timing out.
func TestFormulationStartsWhileOwedCleanupsTimeOut(t *testing.T) {
	srv, h, agentID, _ := followUpServer(t, nil)
	catalog, err := srv.readBackendsOrDefault()
	if err != nil {
		t.Fatal(err)
	}
	hang, ok := catalog.Backends["codex"]
	if !ok {
		t.Fatalf("no codex backend in %v", catalog.Backends)
	}
	env := map[string]string{"FAKEACP_INIT_HANG": "1"}
	for k, v := range hang.Env {
		env[k] = v
	}
	hang.Env, hang.Default = env, false
	catalog.Backends["codex_hang"] = hang
	if err := srv.configStore.WriteBackends(catalog); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < sidecarCleanupBatch+2; i++ {
		if err := srv.stateStore.RecordSidecarCleanup(state.SidecarCleanup{Attempt: fmt.Sprintf("att_hang_%d", i), Consumer: "follow-up", OwnerID: "fu_old",
			Session: fmt.Sprintf("sess_hang_%d", i), BackendType: "codex-acp", BackendID: "codex_hang", ModelKey: hang.DefaultModel, SourceCwd: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv.startFollowUpWorker(ctx)
	_, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "cap-hang", "origin_agent_id": agentID, "input": "rough"})
	f := decodeFollowUp(t, body)
	begin := time.Now()
	for {
		current, err := srv.stateStore.ReadFollowUp(f.ItemID)
		if err == nil && current.Generation.State != "pending" {
			break
		}
		if time.Since(begin) > 3*time.Second {
			t.Fatalf("formulation waited on owed cleanups: %+v %v", current, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The sweep is still disposing (each attempt waits out its grace) and
	// attempts no more than one batch.
	if srv.followUps().cleanupMu.TryLock() {
		srv.followUps().cleanupMu.Unlock()
		t.Fatal("cleanup sweep was not running while the capture started")
	}
	cancel()
	srv.followUps().cleanupMu.Lock()
	srv.followUps().cleanupMu.Unlock()
	left, err := srv.stateStore.PendingSidecarCleanups()
	tried := 0
	for _, c := range left {
		if c.Tries > 0 {
			tried++
		}
	}
	if err != nil || len(left) != sidecarCleanupBatch+2 || tried > sidecarCleanupBatch {
		t.Fatalf("owed after one sweep = %d tried=%d err=%v", len(left), tried, err)
	}
}

// ARCH-POST028-13: one sweep attempts at most one batch; later sweeps reach
// the rows behind it because attempted rows wait out their retry spacing.
func TestSidecarCleanupSweepAttemptsOneBatch(t *testing.T) {
	srv := testServer(t, true)
	for i := 0; i < sidecarCleanupBatch*2; i++ {
		if err := srv.stateStore.RecordSidecarCleanup(state.SidecarCleanup{Attempt: fmt.Sprintf("att_gone_%d", i), Consumer: "follow-up", OwnerID: "fu_old",
			Session: fmt.Sprintf("sess_gone_%d", i), BackendType: "codex-acp", BackendID: "removed", ModelKey: "m"}); err != nil {
			t.Fatal(err)
		}
	}
	for sweep, want := range []int{sidecarCleanupBatch, sidecarCleanupBatch * 2} {
		srv.reconcileSidecarCleanups(context.Background())
		left, err := srv.stateStore.PendingSidecarCleanups()
		tried := 0
		for _, c := range left {
			if c.Tries > 0 {
				tried++
			}
		}
		if err != nil || len(left) != sidecarCleanupBatch*2 || tried != want {
			t.Fatalf("sweep %d tried %d of %d, want %d (err=%v)", sweep, tried, len(left), want, err)
		}
	}
}

// ARCH-POST028-17 (TS-16.R4, INV §16): repeated source appends cannot grow a
// list entry. Lists carry a bounded source projection with the item's source
// total, the full-item read returns every source exactly, and progress reads
// select a bounded set of exact items.
func TestFollowUpListProjectionIsBoundedAcrossSourceAppends(t *testing.T) {
	_, h, id, _ := followUpServer(t, nil)
	code, body := sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "bounded", "project": "fuproj", "title": "Bounded"})
	if code != http.StatusCreated {
		t.Fatalf("create %d: %s", code, body)
	}
	f := decodeFollowUp(t, body)
	path := "/api/follow-ups/" + f.ItemID
	excerpt := strings.Repeat("evidence ", 200)
	appends := 3
	for round := 0; round < appends; round++ {
		sources := make([]followUpSourceInput, followUpMaxSources)
		for i := range sources {
			sources[i] = followUpSourceInput{Kind: "passage", AgentID: id, Label: fmt.Sprintf("r%d-%d", round, i), Excerpt: excerpt}
		}
		code, body = sendJSON(t, h, http.MethodPatch, path, map[string]any{"request_id": fmt.Sprintf("append-%d", round), "expected_revision": f.Revision, "add_sources": sources})
		if code != http.StatusOK {
			t.Fatalf("append %d: %d %s", round, code, body)
		}
		f = decodeFollowUp(t, body)
	}
	total := appends * followUpMaxSources
	code, body = sendJSON(t, h, http.MethodGet, "/api/follow-ups?project=fuproj", nil)
	if code != http.StatusOK {
		t.Fatalf("list %d: %s", code, body)
	}
	var page struct {
		Items []state.FollowUp `json:"items"`
	}
	if err := json.Unmarshal(body, &page); err != nil || len(page.Items) != 1 {
		t.Fatalf("list = %s err=%v", body, err)
	}
	listed := page.Items[0]
	if listed.SourceCount != total || len(listed.Sources) != state.FollowUpListSources || listed.Sources[0].Label != "r0-0" {
		t.Fatalf("listed %d of %d sources, first %q", len(listed.Sources), listed.SourceCount, listed.Sources[0].Label)
	}
	for _, src := range listed.Sources {
		if !src.ExcerptTruncated || len([]rune(src.Excerpt)) != state.FollowUpListExcerptRunes {
			t.Fatalf("list excerpt not bounded: %d runes truncated=%v", len([]rune(src.Excerpt)), src.ExcerptTruncated)
		}
	}
	if limit := state.FollowUpListSources * (state.FollowUpListExcerptRunes + 1024); len(body) > limit {
		t.Fatalf("list payload %d bytes exceeds the bounded projection %d", len(body), limit)
	}
	code, body = sendJSON(t, h, http.MethodGet, path, nil)
	detail := decodeFollowUp(t, body)
	if code != http.StatusOK || detail.SourceCount != total || len(detail.Sources) != total || detail.Sources[total-1].Excerpt != excerpt || detail.Sources[0].ExcerptTruncated {
		t.Fatalf("detail = %d, %d sources, count %d", code, len(detail.Sources), detail.SourceCount)
	}
	// Progress reads select exact items, bounded, without the origin roster.
	code, body = sendJSON(t, h, http.MethodPost, "/api/follow-ups", map[string]any{"request_id": "pending", "origin_agent_id": id, "input": "rough"})
	if code != http.StatusCreated {
		t.Fatalf("capture %d: %s", code, body)
	}
	pending := decodeFollowUp(t, body)
	code, body = sendJSON(t, h, http.MethodGet, "/api/follow-ups?project=fuproj&items="+pending.ItemID, nil)
	page.Items = nil
	if err := json.Unmarshal(body, &page); err != nil || code != http.StatusOK || len(page.Items) != 1 || page.Items[0].ItemID != pending.ItemID || strings.Contains(string(body), `"origin_agents"`) {
		t.Fatalf("selected page = %d %s", code, body)
	}
	tooMany := strings.TrimSuffix(strings.Repeat(pending.ItemID+",", state.FollowUpListItemIDs+1), ",")
	if code, body = sendJSON(t, h, http.MethodGet, "/api/follow-ups?project=fuproj&items="+tooMany, nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("oversized selection = %d %s", code, body)
	}
}

// ARCH-POST028-13 (TS-15.R8, INV §16): a sweep reads one bounded page of the
// owed backlog, so a large set of cooling-down rows costs each sweep at most
// sidecarCleanupDiscovery rows, and a due row behind them is reached as the
// cursor advances.
func TestSidecarCleanupDiscoveryIsBoundedAndAdvances(t *testing.T) {
	srv := testServer(t, true)
	cooling := 3 * sidecarCleanupDiscovery
	for i := 0; i < cooling; i++ {
		if err := srv.stateStore.RecordSidecarCleanup(state.SidecarCleanup{Attempt: fmt.Sprintf("att_cool_%03d", i), Consumer: "follow-up", OwnerID: "fu_old",
			Session: "sess", BackendType: "codex-acp", BackendID: "removed", ModelKey: "m"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := srv.stateStore.DB().Exec(`UPDATE sidecar_cleanups SET last_tried_at = ?`, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.RecordSidecarCleanup(state.SidecarCleanup{Attempt: "att_zz_due", Consumer: "follow-up", OwnerID: "fu_old",
		Session: "sess", BackendType: "codex-acp", BackendID: "removed", ModelKey: "m"}); err != nil {
		t.Fatal(err)
	}
	due := func() int {
		var tries int
		if err := srv.stateStore.DB().QueryRow(`SELECT tries FROM sidecar_cleanups WHERE attempt = 'att_zz_due'`).Scan(&tries); err != nil {
			t.Fatal(err)
		}
		return tries
	}
	for sweep := 1; sweep <= cooling/sidecarCleanupDiscovery; sweep++ {
		srv.reconcileSidecarCleanups(context.Background())
		want := fmt.Sprintf("att_cool_%03d", sweep*sidecarCleanupDiscovery-1)
		if cursor := srv.followUps().cleanupCursor; cursor.Attempt != want || due() != 0 {
			t.Fatalf("sweep %d cursor = %+v (want %s), due tries %d", sweep, cursor, want, due())
		}
	}
	srv.reconcileSidecarCleanups(context.Background())
	if due() != 1 || srv.followUps().cleanupCursor != (state.SidecarCleanupKey{}) {
		t.Fatalf("due row tries %d, cursor %+v after reaching the end", due(), srv.followUps().cleanupCursor)
	}
}
