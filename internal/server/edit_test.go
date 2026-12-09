package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

func lastRootPrompt(t *testing.T, events []runtime.Event) (runtime.Event, string) {
	t.Helper()
	for i := len(events) - 1; i >= 0; i-- {
		ev := events[i]
		if ev.Type == runtime.EvUserPrompt && ev.ActivityID == "" {
			var d runtime.UserPromptData
			_ = json.Unmarshal(ev.Data, &d)
			return ev, d.Text
		}
	}
	t.Fatal("no person message")
	return runtime.Event{}, ""
}

func waitEdit(t *testing.T, srv *Server, id, requestID string, done func(state.EditTransition) bool) state.EditTransition {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		rec, err := srv.stateStore.ReadEdit(id, requestID)
		if err == nil && done(rec) {
			return rec
		}
		if time.Now().After(deadline) {
			t.Fatalf("edit did not settle: %+v %v", rec, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func settled(rec state.EditTransition) bool {
	return rec.Phase == state.EditAborted || rec.Phase == state.EditCommitted && rec.Dispatched
}

func promptTexts(events []runtime.Event) []string {
	var out []string
	for _, ev := range events {
		if ev.Type == runtime.EvUserPrompt && ev.ActivityID == "" {
			var d runtime.UserPromptData
			_ = json.Unmarshal(ev.Data, &d)
			out = append(out, d.Text)
		}
	}
	return out
}

// rewindServer is forkServer against a fake that records a cursor for each
// later turn and rewinds in place (TS-04.R126/R127). Its stored conversation
// survives adapter restarts, so a load replays exactly what the provider holds.
// It returns the rewind request log.
func rewindServer(t *testing.T, env map[string]string) (*Server, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "rewind.log")
	all := map[string]string{"FAKEACP_CURSORS": "1", "FAKEACP_REWIND": "1", "FAKEACP_LOAD_EMPTY": "1",
		"FAKEACP_STATE_FILE": filepath.Join(dir, "turns"), "FAKEACP_REWIND_LOG": log}
	for k, v := range env {
		all[k] = v
	}
	srv, base, id, _ := forkServer(t, all)
	return srv, base, id, log
}

// rewindLog returns the cursor of each rewind the fake received.
func rewindLog(t *testing.T, path string) []string {
	t.Helper()
	raw, _ := os.ReadFile(path)
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var p struct {
			CursorID string `json:"cursorId"`
		}
		if json.Unmarshal([]byte(line), &p) == nil {
			out = append(out, p.CursorID)
		}
	}
	return out
}

// FS-01.A43/A45 against the fake: editing the third message rewinds the same
// provider session before that turn, keeps the first two turns in provider and
// Chuck history, replaces the third turn under the same agent, retains the
// superseded bytes, and is idempotent by request id.
func TestEditLastReplacesTheLatestTurnInPlace(t *testing.T) {
	srv, base, id, rewinds := rewindServer(t, nil)
	original, _ := srv.stateStore.ReadSession(id)
	before := readTranscriptAPI(t, base, id)

	latest, text := lastRootPrompt(t, before)
	if text != "third" {
		t.Fatalf("latest message = %q", text)
	}
	body := map[string]any{"request_id": "edit-1", "message_seq": latest.Seq, "expected_revision": 0, "text": "third, revised"}
	resp, raw := post(t, base+"/api/sessions/"+id+"/edit-last", body)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("edit = %d %s", resp.StatusCode, raw)
	}
	rec := waitEdit(t, srv, id, "edit-1", settled)
	if rec.Phase != state.EditCommitted || rec.Revision != 1 {
		t.Fatalf("edit record = %+v", rec)
	}
	waitStatus(t, srv, id, "idle")
	deadline := time.Now().Add(5 * time.Second)
	for len(rootTurnEnds(readEvents(t, srv, id))) < 3 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	waitTurnReleased(t, srv, id)
	if got := rewindLog(t, rewinds); len(got) != 1 || got[0] != "before:turn-3" {
		t.Fatalf("rewinds = %v, want one before turn 3", got)
	}
	if snap, _ := srv.stateStore.ReadSession(id); snap.LastSessionID != original.LastSessionID {
		t.Fatalf("provider session = %q, want unchanged %q", snap.LastSessionID, original.LastSessionID)
	}
	active := readTranscriptAPI(t, base, id)
	if got := promptTexts(active); strings.Join(got, "|") != "first|second|third, revised" && strings.Join(got[1:], "|") != "second|third, revised" {
		t.Fatalf("active prompts = %v", got)
	}
	if got := len(rootTurnEnds(active)); got != 3 {
		t.Fatalf("active turn ends = %d, want 3", got)
	}
	raw2, _ := json.Marshal(active)
	if strings.Contains(string(raw2), `"text":"third"`) {
		t.Fatalf("superseded message still active: %s", raw2)
	}
	retained, err := transcript.ReadFile(srv.configStore.Home(), id, transcript.ReadOptions{Raw: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := promptTexts(retained); !strings.Contains(strings.Join(got, "|"), "third|third, revised") {
		t.Fatalf("retained prompts = %v", got)
	}
	if got, _ := srv.stateStore.HistoryRevision(id); got != 1 {
		t.Fatalf("history revision = %d", got)
	}
	// The replacement went through the ordinary receipt under the edit's id.
	if receipt, err := srv.stateStore.AttachmentReceipt(id, "edit-1"); err != nil || receipt.Delivery != "submitted" {
		t.Fatalf("receipt = %+v %v", receipt, err)
	}

	// Repeating the request returns the same operation; another payload under
	// its id conflicts, and a stale revision refuses without effect.
	if resp, raw := post(t, base+"/api/sessions/"+id+"/edit-last", body); resp.StatusCode != http.StatusAccepted || !strings.Contains(string(raw), `"phase":"committed"`) {
		t.Fatalf("replay = %d %s", resp.StatusCode, raw)
	}
	body["text"] = "other"
	if resp, raw := post(t, base+"/api/sessions/"+id+"/edit-last", body); resp.StatusCode != http.StatusConflict || !strings.Contains(string(raw), runtime.CodeRequestConflict) {
		t.Fatalf("conflicting replay = %d %s", resp.StatusCode, raw)
	}
	latest, _ = lastRootPrompt(t, readTranscriptAPI(t, base, id))
	stale := map[string]any{"request_id": "edit-2", "message_seq": latest.Seq, "expected_revision": 0, "text": "again"}
	if resp, raw := post(t, base+"/api/sessions/"+id+"/edit-last", stale); resp.StatusCode != http.StatusConflict || !strings.Contains(string(raw), runtime.CodeEditConflict) {
		t.Fatalf("stale revision = %d %s", resp.StatusCode, raw)
	}
	statusResp, err := http.Get(base + "/api/sessions/" + id + "/edit-last/edit-1")
	if err != nil {
		t.Fatal(err)
	}
	defer statusResp.Body.Close()
	var status editResult
	_ = json.NewDecoder(statusResp.Body).Decode(&status)
	if status.Phase != state.EditCommitted || status.Active != "revised" || status.Delivery != "sent" || status.Text != "third, revised" {
		t.Fatalf("status = %+v", status)
	}
}

// A later message cannot be edited without the runtime's rewind support or
// the message's own rewind point, and each refusal changes nothing
// (FS-01.R63, TS-04.R127). There is no fork fallback.
func TestEditLastRefusesWithoutRewind(t *testing.T) {
	for _, tc := range []struct {
		name   string
		env    map[string]string
		reason string
	}{
		{"runtime without rewind", map[string]string{"FAKEACP_COMPLETE_TURN": "1"}, editReasonNoRewind},
		{"no rewind point", map[string]string{"FAKEACP_REWIND": "1"}, editReasonNoRewindPoint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, base, id, _ := forkServer(t, tc.env)
			latest, _ := lastRootPrompt(t, readTranscriptAPI(t, base, id))
			resp, raw := post(t, base+"/api/sessions/"+id+"/edit-last", map[string]any{"request_id": "edit-1", "message_seq": latest.Seq, "expected_revision": 0, "text": "x"})
			if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(string(raw), tc.reason) {
				t.Fatalf("edit = %d %s", resp.StatusCode, raw)
			}
			if _, err := srv.stateStore.ReadEdit(id, "edit-1"); err == nil {
				t.Fatal("a refused edit left a record")
			}
			// The transcript says the same before anyone tries.
			ends := rootTurnEnds(readTranscriptAPI(t, base, id))
			if p := ends[len(ends)-1].Point; p == nil || p.Rewind.Available || p.Rewind.Reason != tc.reason {
				t.Fatalf("latest turn point = %+v", p)
			}
		})
	}
}

// A message that starts with / gets no rewind point from the provider, and
// Edit says so (FS-01.A45).
func TestEditLastExplainsSlashMessage(t *testing.T) {
	srv, base, id, _ := rewindServer(t, nil)
	if resp, body := post(t, base+"/api/sessions/"+id+"/prompt", map[string]string{"text": "/review"}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("prompt = %d %s", resp.StatusCode, body)
	}
	waitStatus(t, srv, id, "idle")
	for deadline := time.Now().Add(5 * time.Second); len(rootTurnEnds(readEvents(t, srv, id))) < 4; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("slash turn did not finish")
		}
	}
	waitTurnReleased(t, srv, id)
	latest, _ := lastRootPrompt(t, readTranscriptAPI(t, base, id))
	resp, raw := post(t, base+"/api/sessions/"+id+"/edit-last", map[string]any{"request_id": "edit-1", "message_seq": latest.Seq, "expected_revision": 0, "text": "/review again"})
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(string(raw), editReasonSlashMessage) {
		t.Fatalf("edit = %d %s", resp.StatusCode, raw)
	}
}

// A rewind the provider refuses or rejects changes nothing: the edit aborts
// with the mapped reason, and the provider session keeps running (FS-01.A45).
func TestEditLastRewindRefusalRestoresTheOriginal(t *testing.T) {
	for _, tc := range []struct{ outcome, reason string }{
		{"refuse:busy", state.EditReasonBackground},
		{"refuse:backgroundWork", state.EditReasonBackground},
		{"refuse:beforeCompaction", editReasonCompaction},
		{"refuse:clearedContext", editReasonCompaction},
		{"refuse:providerRefused", editReasonRefused},
		{"error:-32602", editReasonStalePoint},
		{"error:-32601", editReasonNoRewind},
		{"error:-32002", editReasonRefused},
	} {
		t.Run(tc.outcome, func(t *testing.T) {
			srv, base, id, _ := rewindServer(t, map[string]string{"FAKEACP_REWIND_OUTCOME": tc.outcome})
			snap, _ := srv.stateStore.ReadSession(id)
			postEdit(t, base, id)
			rec := waitEdit(t, srv, id, "edit-1", settled)
			if rec.Phase != state.EditAborted || !strings.Contains(rec.Reason, "Nothing was changed") || !strings.Contains(rec.Reason, tc.reason) {
				t.Fatalf("edit = %+v", rec)
			}
			if after, _ := srv.stateStore.ReadSession(id); after.LastSessionID != snap.LastSessionID {
				t.Fatalf("session = %q after abort (original %q)", after.LastSessionID, snap.LastSessionID)
			}
			if got := promptTexts(readTranscriptAPI(t, base, id)); got[len(got)-1] != "third" {
				t.Fatalf("prompts after abort = %v", got)
			}
			if !srv.registry.Owns(id) {
				t.Fatal("the original runtime stopped")
			}
			if rev, _ := srv.stateStore.HistoryRevision(id); rev != 0 {
				t.Fatalf("revision = %d", rev)
			}
			// Edit again is offered from the snapshot.
			if offer, _ := srv.stateStore.EditRecovery(id); offer == nil || offer.Text != "third, revised" {
				t.Fatalf("recovery = %+v", offer)
			}
		})
	}
}

// The first message edits from a fresh session with the frozen initial
// context; no fork or proof is needed.
func TestEditFirstMessageStartsFreshContext(t *testing.T) {
	srv, ts, id := cloneServer(t, map[string]string{"FAKEACP_CAPS": "1"})
	waitStatus(t, srv, id, "idle")
	deadline := time.Now().Add(5 * time.Second)
	for len(rootTurnEnds(readEvents(t, srv, id))) < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	first, _ := lastRootPrompt(t, readEvents(t, srv, id))
	resp, raw := post(t, ts.URL+"/api/sessions/"+id+"/edit-last", map[string]any{"request_id": "edit-1", "message_seq": first.Seq, "expected_revision": 0, "text": "a better start"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("edit = %d %s", resp.StatusCode, raw)
	}
	if rec := waitEdit(t, srv, id, "edit-1", settled); rec.Phase != state.EditCommitted {
		t.Fatalf("edit = %+v", rec)
	}
	// The decision settles before the replacement is dispatched.
	deadline = time.Now().Add(5 * time.Second)
	for len(promptTexts(readEvents(t, srv, id))) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := promptTexts(readEvents(t, srv, id)); len(got) != 1 || got[0] != "a better start" {
		t.Fatalf("active prompts = %v", got)
	}
}

// A backend switch after the first message rebuilt the bridge from that
// message; editing it must start the provider from the original pre-message
// context, on whichever backend is current (ARCH-EDIT-CONTEXT-1, TS-04.R113).
func TestEditFirstMessageAfterBackendSwitchOmitsSupersededBridge(t *testing.T) {
	for name, switches := range map[string][]map[string]string{
		"codex":          {{"backend": "codex", "model": "gpt-5.5"}},
		"back-to-claude": {{"backend": "codex", "model": "gpt-5.5"}, {"backend": "claude", "model": "sonnet"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("FAKEACP_CAPS", "1")
			dump := filepath.Join(t.TempDir(), "new-session.json")
			t.Setenv("FAKEACP_NEW_RAW_DUMP", dump)
			srv, ts := switchTestServer(t)
			id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
			oldText := "SUPERSEDED_FIRST_INPUT_63815"
			resp, raw := post(t, ts.URL+"/api/sessions/"+id+"/prompt", map[string]string{"text": oldText})
			if resp.StatusCode != http.StatusAccepted {
				t.Fatalf("prompt = %d %s", resp.StatusCode, raw)
			}
			waitStatus(t, srv, id, "idle")
			waitTurnReleased(t, srv, id)
			for _, target := range switches {
				if resp, raw = post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", target); resp.StatusCode != http.StatusOK {
					t.Fatalf("switch = %d %s", resp.StatusCode, raw)
				}
			}
			if snap, err := srv.stateStore.ReadSession(id); err != nil || !strings.Contains(snap.HistoryPrimer, oldText) {
				t.Fatalf("switch bridge does not carry the first message (fixture drift): %v", err)
			}
			first, _ := lastRootPrompt(t, readEvents(t, srv, id))
			resp, raw = post(t, ts.URL+"/api/sessions/"+id+"/edit-last", map[string]any{"request_id": "edit-1", "message_seq": first.Seq, "expected_revision": 0, "text": "REPLACEMENT"})
			if resp.StatusCode != http.StatusAccepted {
				t.Fatalf("edit = %d %s", resp.StatusCode, raw)
			}
			if rec := waitEdit(t, srv, id, "edit-1", settled); rec.Phase != state.EditCommitted {
				t.Fatalf("edit = %+v", rec)
			}
			waitStatus(t, srv, id, "idle")
			waitTurnReleased(t, srv, id)
			startup, err := os.ReadFile(dump)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(startup), oldText) || strings.Contains(string(startup), "Sure, I'll do that.") {
				t.Fatal("candidate startup context carries the superseded first turn")
			}
			if snap, err := srv.stateStore.ReadSession(id); err != nil || snap.HistoryPrimer != "" {
				t.Fatalf("committed bridge = %q, %v", snap.HistoryPrimer, err)
			}
		})
	}
}

// Outside a fork a first message starts from no bridge, whatever switches or
// lost switch markers surround it; a fork's bridge survives only while no
// later switch replaced it (TS-04.R113).
func TestFirstMessagePrimerProvenance(t *testing.T) {
	ev := func(seq int64, typ string) runtime.Event { return runtime.Event{Seq: seq, Type: typ} }
	for _, c := range []struct {
		name   string
		events []runtime.Event
		want   string
		ok     bool
	}{
		{"rebuilt after a fresh launch", []runtime.Event{ev(2, runtime.EvUserPrompt), ev(5, runtime.EvBackendSwitch)}, "", true},
		{"rebuilt with its marker lost", []runtime.Event{ev(2, runtime.EvUserPrompt)}, "", true},
		{"switches kept through an earlier edit", []runtime.Event{ev(1, runtime.EvBackendSwitch), ev(2, runtime.EvUserPrompt), ev(5, runtime.EvBackendSwitch)}, "", true},
		{"fork bridge unchanged", []runtime.Event{ev(1, runtime.EvForkBoundary), ev(2, runtime.EvUserPrompt)}, "current", true},
		{"fork bridge replaced", []runtime.Event{ev(1, runtime.EvForkBoundary), ev(2, runtime.EvUserPrompt), ev(5, runtime.EvBackendSwitch)}, "", false},
	} {
		if got, ok := firstMessagePrimer(c.events, 2, "current"); got != c.want || ok != c.ok {
			t.Errorf("%s: got %q %v, want %q %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

// Ordinary input is refused before acceptance while an edit owns the
// conversation (TS-01.R51).
func TestSendRefusedWhileEditOwnsTheConversation(t *testing.T) {
	srv, ts, id := cloneServer(t, map[string]string{"FAKEACP_CAPS": "1"})
	waitStatus(t, srv, id, "idle")
	if err := srv.stateStore.CreateEdit(state.EditTransition{AgentID: id, RequestID: "edit-1", PayloadHash: "h", MessageJSON: "{}", MessageSeq: 1}); err != nil {
		t.Fatal(err)
	}
	resp, raw := post(t, ts.URL+"/api/sessions/"+id+"/prompt", map[string]string{"text": "hi", "request_id": "send-1"})
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(raw), runtime.CodeEditInProgress) {
		t.Fatalf("send = %d %s", resp.StatusCode, raw)
	}
	if _, err := srv.stateStore.AttachmentReceipt(id, "send-1"); err == nil {
		t.Fatal("refused send left a receipt")
	}
	if err := srv.registry.Chat().ReserveEdit(id, "edit-1"); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	defer srv.registry.Chat().ReleaseEdit(id, "edit-1")
	if _, err := srv.registry.SendMessageOrHold(t.Context(), id, runtime.Message{Text: "x", RequestID: "other"}); err == nil || !strings.Contains(err.Error(), "being edited") {
		t.Fatalf("runtime admission = %v", err)
	}
}

// Restart recovery completes a recorded decision exactly once and releases
// the undispatched replacement to explicit recovery (TS-02.R69).
func TestRecoverEditsCompletesCommittingOnce(t *testing.T) {
	srv, _, id := cloneServer(t, map[string]string{"FAKEACP_CAPS": "1"})
	waitStatus(t, srv, id, "idle")
	first, _ := lastRootPrompt(t, readEvents(t, srv, id))
	msg, _ := json.Marshal(runtime.Message{Text: "replacement", RequestID: "edit-1"})
	if err := srv.stateStore.CreateEdit(state.EditTransition{AgentID: id, RequestID: "edit-1", PayloadHash: "h", MessageJSON: string(msg), MessageSeq: first.Seq}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.DecideEdit(id, "edit-1", first.Seq, first.Seq+10, "candidate"); err != nil {
		t.Fatal(err)
	}
	srv.recoverEdits()
	srv.recoverEdits()
	revisions := 0
	for _, ev := range readEventsRaw(t, srv, id) {
		if ev.Type == runtime.EvConversationRevision {
			revisions++
		}
	}
	rec, _ := srv.stateStore.ReadEdit(id, "edit-1")
	if revisions != 1 || rec.Phase != state.EditCommitted || !rec.Dispatched {
		t.Fatalf("revisions=%d record=%+v", revisions, rec)
	}
	if receipt, err := srv.stateStore.AttachmentReceipt(id, "edit-1"); err != nil || receipt.Delivery != "released" {
		t.Fatalf("receipt = %+v %v", receipt, err)
	}
	// EDIT-EDGE-1: with no live candidate to publish it, recovery journals the
	// selected session's record itself.
	var last runtime.SessionMetaData
	metas, err := transcript.ReadFile(srv.configStore.Home(), id, transcript.ReadOptions{Raw: true, IncludeMeta: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range metas {
		if ev.Type == runtime.EvSessionMeta && ev.Seq > 0 {
			_ = json.Unmarshal(ev.Data, &last)
		}
	}
	if snap, _ := srv.stateStore.ReadSession(id); snap.LastSessionID != "candidate" || last.SessionID != "candidate" {
		t.Fatalf("selected %q, last session record %q", snap.LastSessionID, last.SessionID)
	}
}

func readEventsRaw(t *testing.T, srv *Server, id string) []runtime.Event {
	t.Helper()
	evs, err := transcript.ReadFile(srv.configStore.Home(), id, transcript.ReadOptions{Raw: true})
	if err != nil {
		t.Fatal(err)
	}
	return evs
}

// EDIT-REVIEW-11 (FS-01.R61): a mail-woken turn that completed after the
// last person message is not that message's turn. Edit refuses rather than
// superseding it, and the later reply stays visible.
func TestEditLastRefusesWhenALaterTurnFollowed(t *testing.T) {
	srv, base, id, _ := forkServer(t, map[string]string{"FAKEACP_COMPLETE_TURN": "1"})
	latest, _ := lastRootPrompt(t, readTranscriptAPI(t, base, id))
	insertMail(t, srv, id, "wake")
	pending := pendingActivations(t, srv, id)
	if len(pending) != 1 {
		t.Fatalf("activations = %+v, want one", pending)
	}
	srv.executeMailActivation(context.Background(), pending[0])
	deadline := time.Now().Add(5 * time.Second)
	for len(rootTurnEnds(readEvents(t, srv, id))) < 4 {
		if time.Now().After(deadline) {
			t.Fatal("mail turn did not complete")
		}
		time.Sleep(20 * time.Millisecond)
	}
	waitStatus(t, srv, id, "idle")
	waitTurnReleased(t, srv, id)
	if again, _ := lastRootPrompt(t, readTranscriptAPI(t, base, id)); again.Seq != latest.Seq {
		t.Fatalf("mail turn wrote a person message at %d", again.Seq)
	}
	resp, raw := post(t, base+"/api/sessions/"+id+"/edit-last", map[string]any{"request_id": "edit-1", "message_seq": latest.Seq, "expected_revision": 0, "text": "x"})
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(string(raw), editReasonLaterTurn) {
		t.Fatalf("edit = %d %s", resp.StatusCode, raw)
	}
	if got := len(rootTurnEnds(readTranscriptAPI(t, base, id))); got != 4 {
		t.Fatalf("active turn ends after refusal = %d, want 4", got)
	}
}

// EDIT-REVIEW-1 (FS-01.A43/A45): the revised turn records its own rewind
// point, so the replacement can be edited again in the same provider session.
func TestEditLastTwiceRewindsTheRevisedTurn(t *testing.T) {
	srv, base, id, rewinds := rewindServer(t, nil)
	original, _ := srv.stateStore.ReadSession(id)
	edit := func(requestID, text string, revision int64) {
		t.Helper()
		latest, _ := lastRootPrompt(t, readTranscriptAPI(t, base, id))
		body := map[string]any{"request_id": requestID, "message_seq": latest.Seq, "expected_revision": revision - 1, "text": text}
		if resp, raw := post(t, base+"/api/sessions/"+id+"/edit-last", body); resp.StatusCode != http.StatusAccepted {
			t.Fatalf("%s = %d %s", requestID, resp.StatusCode, raw)
		}
		if rec := waitEdit(t, srv, id, requestID, settled); rec.Phase != state.EditCommitted || rec.Revision != revision {
			t.Fatalf("%s record = %+v", requestID, rec)
		}
		waitStatus(t, srv, id, "idle")
		deadline := time.Now().Add(5 * time.Second)
		for {
			active := readTranscriptAPI(t, base, id)
			if got := promptTexts(active); len(rootTurnEnds(active)) == 3 && got[len(got)-1] == text {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: active prompts = %v", requestID, promptTexts(active))
			}
			time.Sleep(20 * time.Millisecond)
		}
		waitTurnReleased(t, srv, id)
	}
	edit("edit-1", "third, revised", 1)
	ends := rootTurnEnds(readTranscriptAPI(t, base, id))
	if p := ends[2].Point; p == nil || !p.Rewind.Available {
		t.Fatalf("revised turn point = %+v", p)
	}
	edit("edit-2", "third, revised again", 2)
	if got := rewindLog(t, rewinds); strings.Join(got, ",") != "before:turn-3,before:turn-3" {
		t.Fatalf("rewinds = %v", got)
	}
	if snap, _ := srv.stateStore.ReadSession(id); snap.LastSessionID != original.LastSessionID {
		t.Fatalf("session = %q, want %q", snap.LastSessionID, original.LastSessionID)
	}
}
