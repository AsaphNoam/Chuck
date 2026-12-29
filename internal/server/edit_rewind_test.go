package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func waitPhase(t *testing.T, srv *Server, id, phase string) state.EditTransition {
	t.Helper()
	return waitEdit(t, srv, id, "edit-1", func(rec state.EditTransition) bool { return rec.Phase == phase })
}

// FS-01.A45: when the runtime exits before answering, Chuck reads the
// conversation back. A rewind the provider applied commits and sends the
// replacement once; one it never applied aborts with Edit again.
func TestRewindLostAnswerReadsBack(t *testing.T) {
	for _, tc := range []struct {
		outcome string
		phase   string
	}{
		{"exit-after", state.EditCommitted},
		{"exit-before", state.EditAborted},
	} {
		t.Run(tc.outcome, func(t *testing.T) {
			prompts := filepath.Join(t.TempDir(), "prompts.log")
			srv, base, id, rewinds := rewindServer(t, map[string]string{"FAKEACP_REWIND_OUTCOME": tc.outcome, "FAKEACP_PROMPT_LOG": prompts})
			sent := func() int {
				raw, _ := os.ReadFile(prompts)
				return strings.Count(string(raw), "third, revised")
			}
			postEdit(t, base, id)
			rec := waitEdit(t, srv, id, "edit-1", settled)
			if rec.Phase != tc.phase {
				t.Fatalf("edit = %+v", rec)
			}
			if got := rewindLog(t, rewinds); len(got) != 1 {
				t.Fatalf("rewinds = %v", got)
			}
			waitStatus(t, srv, id, "idle")
			if !srv.registry.Owns(id) {
				t.Fatal("agent not running after read-back")
			}
			if tc.phase == state.EditAborted {
				if !strings.Contains(rec.Reason, editReasonRewindApplied) || sent() != 0 {
					t.Fatalf("aborted edit = %+v, sent %d", rec, sent())
				}
				if got := promptTexts(readTranscriptAPI(t, base, id)); got[len(got)-1] != "third" {
					t.Fatalf("prompts = %v", got)
				}
				return
			}
			for deadline := time.Now().Add(5 * time.Second); sent() == 0; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("replacement never sent")
				}
			}
			waitTurnReleased(t, srv, id)
			if sent() != 1 {
				t.Fatalf("replacement sent %d times", sent())
			}
			if got := promptTexts(readTranscriptAPI(t, base, id)); got[len(got)-1] != "third, revised" {
				t.Fatalf("prompts = %v", got)
			}
		})
	}
}

// FS-01.A45: Stop while the provider is applying the rewind leaves the edit
// rewinding. Until read-back, Clone, Fork, Edit, switch and input refuse;
// Resume reads the conversation back and settles it by what the provider
// holds, or explains an unresolved history and stays stopped.
func TestRewindStoppedReadsBackOnResume(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stored string // the provider's stored turns when the agent resumes
		phase  string
	}{
		{"applied", "2", state.EditCommitted},
		{"not applied", "3", state.EditAborted},
		{"unresolved", "1", state.EditRewinding},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			turns := filepath.Join(dir, "turns")
			srv, base, id, _ := rewindServer(t, map[string]string{"FAKEACP_REWIND_OUTCOME": "hang", "FAKEACP_STATE_FILE": turns})
			postEdit(t, base, id)
			waitPhase(t, srv, id, state.EditRewinding)
			if resp, raw := post(t, base+"/api/sessions/"+id+"/stop", nil); resp.StatusCode != http.StatusOK {
				t.Fatalf("stop = %d %s", resp.StatusCode, raw)
			}
			if srv.registry.Owns(id) {
				t.Fatal("agent still running after Stop")
			}
			// A restart in between keeps the record rewinding.
			srv.recoverEdits()
			rec, _ := srv.stateStore.ReadEdit(id, "edit-1")
			if rec.Phase != state.EditRewinding || rec.Reason != editReasonRewindUnconfirmed {
				t.Fatalf("after stop = %+v", rec)
			}
			for _, path := range []string{"/clone", "/switch-runtime", "/prompt", "/edit-last"} {
				body := map[string]any{"text": "x", "request_id": "edit-9", "message_seq": rec.MessageSeq, "expected_revision": 0}
				if resp, raw := post(t, base+"/api/sessions/"+id+path, body); resp.StatusCode < 400 {
					t.Fatalf("%s while rewinding = %d %s", path, resp.StatusCode, raw)
				}
			}
			if update, err := srv.stateMgr.Touch(id); err != nil || update.AgentState.Clone.Available || update.AgentState.Clone.Reason != state.EditReasonRewinding {
				t.Fatalf("clone affordance = %+v %v", update.AgentState.Clone, err)
			}
			if err := os.WriteFile(turns, []byte(tc.stored), 0o600); err != nil {
				t.Fatal(err)
			}
			resp, raw := post(t, base+"/api/sessions/"+id+"/resume", nil)
			rec, _ = srv.stateStore.ReadEdit(id, "edit-1")
			if rec.Phase != tc.phase {
				t.Fatalf("after resume (%d %s) = %+v", resp.StatusCode, raw, rec)
			}
			switch tc.phase {
			case state.EditCommitted:
				if resp.StatusCode != http.StatusOK || !rec.Dispatched {
					t.Fatalf("resume = %d %s, edit %+v", resp.StatusCode, raw, rec)
				}
				// The single recovery submission offers the replacement back.
				if receipt, err := srv.stateStore.AttachmentReceipt(id, "edit-1"); err != nil || receipt.Delivery != "released" {
					t.Fatalf("receipt = %+v %v", receipt, err)
				}
				if rev, _ := srv.stateStore.HistoryRevision(id); rev != 1 {
					t.Fatalf("revision = %d", rev)
				}
				if got := promptTexts(readTranscriptAPI(t, base, id)); got[len(got)-1] == "third" {
					t.Fatalf("superseded message still active: %v", got)
				}
			case state.EditAborted:
				if resp.StatusCode != http.StatusOK || !strings.Contains(rec.Reason, editReasonRewindApplied) {
					t.Fatalf("resume = %d %s, edit %+v", resp.StatusCode, raw, rec)
				}
			default:
				if resp.StatusCode < 400 || rec.Reason != editReasonRewindUnresolved || srv.registry.Owns(id) {
					t.Fatalf("resume = %d %s, edit %+v, running %v", resp.StatusCode, raw, rec, srv.registry.Owns(id))
				}
			}
		})
	}
}

// ARCH-POST028-20 / TS-04.R127: only a chat replay can read back an open
// rewind, so Resume into the terminal refuses before any launch and keeps the
// agent's default Resume identity; the ordinary chat Resume then settles it.
func TestRewindResumeRefusesTerminalBeforeReadBack(t *testing.T) {
	dir := t.TempDir()
	turns := filepath.Join(dir, "turns")
	srv, base, id, _ := rewindServer(t, map[string]string{"FAKEACP_REWIND_OUTCOME": "hang", "FAKEACP_STATE_FILE": turns})
	launched := filepath.Join(dir, "terminal-launched")
	srv.terminal.SetCommand("/bin/sh", "-c", "touch '"+launched+"'; exec cat")
	srv.terminal.SetInitialIdleDelay(10 * time.Millisecond)
	postEdit(t, base, id)
	waitPhase(t, srv, id, state.EditRewinding)
	if resp, raw := post(t, base+"/api/sessions/"+id+"/stop", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("stop = %d %s", resp.StatusCode, raw)
	}
	// The provider holds neither history, so a terminal start cannot be checked.
	if err := os.WriteFile(turns, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	resp, raw := post(t, base+"/api/sessions/"+id+"/resume", map[string]string{"interface": "terminal"})
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(raw), "Resume in chat") {
		t.Fatalf("terminal resume = %d %s", resp.StatusCode, raw)
	}
	time.Sleep(50 * time.Millisecond)
	if _, err := os.Stat(launched); !errors.Is(err, os.ErrNotExist) || srv.registry.Owns(id) {
		t.Fatalf("terminal launched (stat %v, running %v)", err, srv.registry.Owns(id))
	}
	if agent, err := srv.stateStore.ReadAgent(id); err != nil || agent.Interface != "chat" {
		t.Fatalf("identity = %+v %v", agent, err)
	}
	if rec, _ := srv.stateStore.ReadEdit(id, "edit-1"); rec.Phase != state.EditRewinding {
		t.Fatalf("edit after refusal = %+v", rec)
	}
	// The provider applied the rewind; the ordinary chat Resume reads it back.
	if err := os.WriteFile(turns, []byte("2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if resp, raw := post(t, base+"/api/sessions/"+id+"/resume", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("chat resume = %d %s", resp.StatusCode, raw)
	}
	if rec, _ := srv.stateStore.ReadEdit(id, "edit-1"); rec.Phase != state.EditCommitted {
		t.Fatalf("edit after chat resume = %+v", rec)
	}
	if run, err := srv.stateStore.ReadRunning(id); err != nil || run.Interface != "chat" {
		t.Fatalf("running = %+v %v", run, err)
	}
}

// TS-04.R127: Cancel cannot withdraw a sent rewind; the confirmed edit
// commits and sends its replacement.
func TestRewindCancelCannotWithdraw(t *testing.T) {
	srv, base, id, _ := rewindServer(t, map[string]string{"FAKEACP_REWIND_OUTCOME": "delay:400"})
	postEdit(t, base, id)
	waitPhase(t, srv, id, state.EditRewinding)
	// The answer may already have committed, so Cancel may cancel the revised
	// turn; it never aborts the edit.
	if resp, raw := post(t, base+"/api/sessions/"+id+"/cancel", map[string]string{"target": "turn"}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("cancel = %d %s", resp.StatusCode, raw)
	}
	if rec := waitEdit(t, srv, id, "edit-1", settled); rec.Phase != state.EditCommitted || !rec.Dispatched {
		t.Fatalf("edit = %+v", rec)
	}
}

// FS-01.A46: an unverified adapter that reports fork and conversation points
// forks the middle turn at the next turn's cursor, with the replay proof.
// The latest turn forks plainly, and a turn whose reply has no provider
// message identity, or whose following point is missing, explains why.
func TestForkFromHereAtCursor(t *testing.T) {
	cursorDump := filepath.Join(t.TempDir(), "cursor")
	srv, base, src, _ := rewindServer(t, map[string]string{"FAKEACP_AGENT_VERSION": "9.9.9", "FAKEACP_FORK_CURSOR_DUMP": cursorDump})
	ends := rootTurnEnds(readTranscriptAPI(t, base, src))
	if p := ends[2].Point; p == nil || !p.Fork.Available {
		t.Fatalf("point before turn 3 = %+v", p)
	}
	// The turn's own target gate rides on the transcript read (TS-03.R91).
	if tg := ends[1].Target; tg == nil || !tg.Plain.Available || !tg.Cursor.Available {
		t.Fatalf("turn 2 target = %+v", tg)
	}
	if tg := ends[0].Target; tg == nil || !tg.Plain.Available || tg.Cursor.Available || tg.Cursor.Reason != runtime.ForkReasonNoReplyIdentity {
		t.Fatalf("turn 1 target = %+v", tg)
	}
	fork := func(through int64) (int, string) {
		t.Helper()
		_ = os.Remove(cursorDump)
		resp, body := post(t, base+"/api/sessions/"+src+"/clone", map[string]int64{"through_seq": through})
		waitStatus(t, srv, src, "idle")
		raw, _ := os.ReadFile(cursorDump)
		if resp.StatusCode != http.StatusCreated {
			return resp.StatusCode, string(body)
		}
		return resp.StatusCode, string(raw)
	}
	if code, cursor := fork(ends[1].Seq); code != http.StatusCreated || cursor != "before:turn-3" {
		t.Fatalf("fork at turn 2 = %d %q", code, cursor)
	}
	if code, cursor := fork(ends[2].Seq); code != http.StatusCreated || cursor != "" {
		t.Fatalf("fork at the latest turn = %d %q", code, cursor)
	}
	if code, body := fork(ends[0].Seq); code != http.StatusUnprocessableEntity || !strings.Contains(body, runtime.ForkReasonNoReplyIdentity) {
		t.Fatalf("fork at turn 1 = %d %s", code, body)
	}
	if _, ok := srv.stateStore.ActiveTurnCursor(src, 0); ok == nil {
		t.Fatal("a cursor was synthesized for no turn")
	}
}

// FS-01.A46: without conversation points, an unverified adapter cannot fork
// an earlier turn and says the point was not recorded.
func TestForkFromHereWithoutCursorExplains(t *testing.T) {
	srv, base, src, _ := forkServer(t, map[string]string{"FAKEACP_AGENT_VERSION": "9.9.9"})
	ends := rootTurnEnds(readTranscriptAPI(t, base, src))
	resp, body := post(t, base+"/api/sessions/"+src+"/clone", map[string]int64{"through_seq": ends[1].Seq})
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(string(body), runtime.ForkReasonNoCursor) {
		t.Fatalf("fork = %d %s", resp.StatusCode, body)
	}
	waitStatus(t, srv, src, "idle")
	if resp, body := post(t, base+"/api/sessions/"+src+"/clone", map[string]int64{"through_seq": ends[2].Seq}); resp.StatusCode != http.StatusCreated {
		t.Fatalf("latest fork = %d %s", resp.StatusCode, body)
	}
}

// NATIVE-REWIND-1 (FS-01.A45, TS-04.R127): when the selected and preceding
// replies have the same text, the replay's ending fits both histories, so only
// the cursors it announces may decide. Without them the edit stays unresolved;
// distinct replies still decide by fingerprint even without cursors.
func TestRewindReadBackNeedsDistinguishingEvidence(t *testing.T) {
	for _, tc := range []struct {
		name    string
		env     map[string]string
		outcome string
		phase   string
	}{
		{"same reply, cursors, not applied", map[string]string{"FAKEACP_SAME_REPLY": "1"}, "exit-before", state.EditAborted},
		{"same reply, cursors, applied", map[string]string{"FAKEACP_SAME_REPLY": "1"}, "exit-after", state.EditCommitted},
		{"same reply, no cursors, not applied", map[string]string{"FAKEACP_SAME_REPLY": "1", "FAKEACP_REPLAY_NO_CURSORS": "1"}, "exit-before", state.EditRewinding},
		{"same reply, no cursors, applied", map[string]string{"FAKEACP_SAME_REPLY": "1", "FAKEACP_REPLAY_NO_CURSORS": "1"}, "exit-after", state.EditRewinding},
		{"distinct replies, no cursors, not applied", map[string]string{"FAKEACP_REPLAY_NO_CURSORS": "1"}, "exit-before", state.EditAborted},
		{"distinct replies, no cursors, applied", map[string]string{"FAKEACP_REPLAY_NO_CURSORS": "1"}, "exit-after", state.EditCommitted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"FAKEACP_REWIND_OUTCOME": tc.outcome}
			for k, v := range tc.env {
				env[k] = v
			}
			srv, base, id, _ := rewindServer(t, env)
			postEdit(t, base, id)
			rec := waitEdit(t, srv, id, "edit-1", func(rec state.EditTransition) bool {
				return settled(rec) || rec.Phase == state.EditRewinding && rec.Reason == editReasonRewindUnresolved
			})
			if rec.Phase != tc.phase {
				t.Fatalf("edit = %+v", rec)
			}
			if rev, _ := srv.stateStore.HistoryRevision(id); (rev == 1) != (tc.phase == state.EditCommitted) {
				t.Fatalf("revision = %d for %+v", rev, rec)
			}
		})
	}
}

// NATIVE-REWIND-2 (TS-02.R69, TS-04.R127): a confirmed read-back whose
// completion fails before the revision boundary or before publication fails
// the Resume and leaves the agent stopped; the next Resume, without a Chuck
// restart, finishes the revision and releases the replacement exactly once.
func TestRewindResumeRetriesUnfinishedCompletion(t *testing.T) {
	for _, tc := range []struct {
		name string
		hook *func(string) error
	}{
		{"before revision", &editBeforeRevision},
		{"before publication", &editBeforePublish},
	} {
		t.Run(tc.name, func(t *testing.T) {
			turns := filepath.Join(t.TempDir(), "turns")
			srv, base, id, _ := rewindServer(t, map[string]string{"FAKEACP_REWIND_OUTCOME": "hang", "FAKEACP_STATE_FILE": turns})
			postEdit(t, base, id)
			waitPhase(t, srv, id, state.EditRewinding)
			if resp, raw := post(t, base+"/api/sessions/"+id+"/stop", nil); resp.StatusCode != http.StatusOK {
				t.Fatalf("stop = %d %s", resp.StatusCode, raw)
			}
			if err := os.WriteFile(turns, []byte("2"), 0o600); err != nil {
				t.Fatal(err)
			}
			*tc.hook = func(string) error { return errors.New("injected completion fault") }
			t.Cleanup(func() { *tc.hook = nil })
			resp, raw := post(t, base+"/api/sessions/"+id+"/resume", nil)
			rec, _ := srv.stateStore.ReadEdit(id, "edit-1")
			if resp.StatusCode < 400 || !rec.Open() || rec.Reason != editReasonRewindUnfinished || srv.registry.Owns(id) {
				t.Fatalf("faulted resume = %d %s, edit %+v, running %v", resp.StatusCode, raw, rec, srv.registry.Owns(id))
			}
			*tc.hook = nil
			if resp, raw := post(t, base+"/api/sessions/"+id+"/resume", nil); resp.StatusCode != http.StatusOK {
				t.Fatalf("retried resume = %d %s", resp.StatusCode, raw)
			}
			rec, _ = srv.stateStore.ReadEdit(id, "edit-1")
			if rec.Phase != state.EditCommitted || !rec.Dispatched {
				t.Fatalf("after retry = %+v", rec)
			}
			if receipt, err := srv.stateStore.AttachmentReceipt(id, "edit-1"); err != nil || receipt.Delivery != "released" {
				t.Fatalf("receipt = %+v %v", receipt, err)
			}
			if rev, _ := srv.stateStore.HistoryRevision(id); rev != 1 {
				t.Fatalf("revision = %d", rev)
			}
		})
	}
}

// NATIVE-REWIND-2: a completion that fails during the edit itself stops the
// agent instead of leaving input locked behind a running runtime; Resume
// then finishes it.
func TestRewindLiveCompletionFailureStopsForResume(t *testing.T) {
	srv, base, id, _ := rewindServer(t, nil)
	editBeforeRevision = func(string) error { return errors.New("injected completion fault") }
	t.Cleanup(func() { editBeforeRevision = nil })
	postEdit(t, base, id)
	rec := waitEdit(t, srv, id, "edit-1", func(rec state.EditTransition) bool { return rec.Reason == editReasonRewindUnfinished })
	for deadline := time.Now().Add(5 * time.Second); srv.execution.EditRunning(id); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("edit worker never finished")
		}
	}
	if !rec.Open() || srv.registry.Owns(id) {
		t.Fatalf("edit %+v, running %v", rec, srv.registry.Owns(id))
	}
	editBeforeRevision = nil
	// The committed decision still finishes only in chat (ARCH-POST028-20).
	if resp, raw := post(t, base+"/api/sessions/"+id+"/resume", map[string]string{"interface": "terminal"}); resp.StatusCode != http.StatusConflict || srv.registry.Owns(id) {
		t.Fatalf("terminal resume = %d %s, running %v", resp.StatusCode, raw, srv.registry.Owns(id))
	}
	if resp, raw := post(t, base+"/api/sessions/"+id+"/resume", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("resume = %d %s", resp.StatusCode, raw)
	}
	if rec, _ := srv.stateStore.ReadEdit(id, "edit-1"); rec.Phase != state.EditCommitted || !rec.Dispatched {
		t.Fatalf("after resume = %+v", rec)
	}
}

// NATIVE-REWIND-3 (TS-01.R51, TS-04.R127): a peer Stop approved for the
// original conversation is stale once a rewind Edit revised it, even after
// the edit worker released its control and the process is unchanged. An
// approval requested against the revised conversation still stops it.
func TestPeerStopBindsToConversationRevision(t *testing.T) {
	srv, base, id, _ := rewindServer(t, nil)
	target, err := srv.stateStore.ReadHistoryAgent(id)
	if err != nil {
		t.Fatal(err)
	}
	requester, err := srv.stateStore.ReadAgent(id)
	if err != nil {
		t.Fatal(err)
	}
	original, stopped, err := srv.execution.PeerExecution(id)
	if err != nil || stopped {
		t.Fatalf("execution = %+v stopped=%v err=%v", original, stopped, err)
	}
	postEdit(t, base, id)
	waitEdit(t, srv, id, "edit-1", settled)
	waitStatus(t, srv, id, "idle")
	waitTurnReleased(t, srv, id)
	if srv.execution.EditRunning(id) {
		t.Fatal("edit unexpectedly still running")
	}
	if res := srv.executePeerStop(context.Background(), "stop-original", requester, target, original); res.Code != "peer_stop_stale" || !srv.registry.Owns(id) {
		t.Fatalf("stale approval = %+v, running %v", res, srv.registry.Owns(id))
	}
	revised, _, err := srv.execution.PeerExecution(id)
	if err != nil || revised.Revision != 1 || revised.PID != original.PID {
		t.Fatalf("revised execution = %+v err=%v (original %+v)", revised, err, original)
	}
	res := srv.executePeerStop(context.Background(), "stop-revised", requester, target, revised)
	if res.Code == "peer_stop_stale" || srv.registry.Owns(id) {
		t.Fatalf("current approval = %+v, running %v", res, srv.registry.Owns(id))
	}
}

// NATIVE-REWIND-4 (FS-01.R64, TS-03.R91, TS-04.R128): the cursor route ends
// only at a completed turn with reply proof, by the same gate the transcript
// marks. A cancelled or failed target is refused even when the next turn has
// a fork cursor; an eligible target followed by a failed turn still forks.
func TestForkTargetGateMatchesAdmission(t *testing.T) {
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.WriteAgent(state.Agent{AgentID: "a_src", Name: "S", Project: "p", Role: "r", Backend: "b", Model: "m", Interface: "chat"}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertTurnCursor(state.TurnCursor{AgentID: "a_src", PromptSeq: 4, CursorID: "before:turn-2", Fork: true, SessionID: "s"}); err != nil {
		t.Fatal(err)
	}
	srv := &Server{stateStore: st}
	end := func(reason, fingerprint string) runtime.Event {
		ev := runtime.Event{Type: runtime.EvTurnEnd, Seq: 3, Data: json.RawMessage(`{"stop_reason":"` + reason + `"}`)}
		if fingerprint != "" {
			ev.ForkPoint = &runtime.ForkPoint{Fingerprint: fingerprint}
		}
		return ev
	}
	after := []runtime.Event{{Type: runtime.EvUserPrompt, Seq: 4}, {Type: runtime.EvTurnEnd, Seq: 6, Data: json.RawMessage(`{"stop_reason":"error"}`)}}
	for _, tc := range []struct {
		name   string
		end    runtime.Event
		reason string
	}{
		{"cancelled", end("cancelled", "sha256:partial"), runtime.ForkReasonNotTurnBoundary},
		{"failed", end("error", "sha256:partial"), runtime.ForkReasonNotTurnBoundary},
		{"no reply proof", end("end_turn", ""), runtime.ForkReasonNoReplyIdentity},
		{"eligible before a failed turn", end("end_turn", "sha256:done"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := forkTarget(tc.end)
			plan := &runtime.ForkPlan{}
			ae := srv.planTurnFork("a_src", state.SessionSnapshot{LastSessionID: "s"}, tc.end, after, plan)
			if tc.reason == "" {
				if ae != nil || plan.CursorID != "before:turn-2" || !target.Cursor.Available {
					t.Fatalf("eligible target: err %+v plan %+v target %+v", ae, plan, target)
				}
				return
			}
			if ae == nil || ae.Message != tc.reason || target.Cursor.Available || target.Cursor.Reason != tc.reason {
				t.Fatalf("admission %+v, marker %+v, want %q", ae, target, tc.reason)
			}
			// The latest-turn plain fork needs only a completed turn.
			if completed := tc.end.Data != nil && strings.Contains(string(tc.end.Data), "end_turn"); target.Plain.Available != completed {
				t.Fatalf("plain target = %+v", target.Plain)
			}
		})
	}
}
