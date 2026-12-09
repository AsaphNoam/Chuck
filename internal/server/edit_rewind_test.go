package server

import (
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
