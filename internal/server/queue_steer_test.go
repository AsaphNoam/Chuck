package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// busyChatServer launches one chat agent on the hold_turn scenario and leaves a
// turn open, which is the state the queue and steer routes are defined against.
// It returns the agent id and a release func that ends the open turn.
func busyChatServer(t *testing.T, env map[string]string) (*Server, *httptest.Server, string, func()) {
	t.Helper()
	fake := buildFakeACP(t)
	holdFile := filepath.Join(t.TempDir(), "hold")
	t.Setenv("FAKEACP_SCENARIO", "hold_turn")
	t.Setenv("FAKEACP_HOLD_FILE", holdFile)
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
	release := func() { _ = os.WriteFile(holdFile, []byte("go"), 0o644) }
	t.Cleanup(ts.Close)
	t.Cleanup(func() {
		release()
		srv.registry.Shutdown(context.Background())
	})

	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/prompt", map[string]string{"text": "first"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("first prompt status = %d: %s", resp.StatusCode, body)
	}
	waitStatus(t, srv, id, "busy")
	return srv, ts, id, release
}

// waitStatus polls the durable status row until the agent reaches want.
func waitStatus(t *testing.T, srv *Server, id, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		st, err := srv.stateStore.ReadStatus(id)
		if err == nil && st.State == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for status %q (last %+v err %v)", want, st, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitTurnReleased waits until the runtime no longer owns the agent's turn.
// The durable idle row and turn_end are published before turn_end's
// subscribers return and the turn claim is released, so a fixture that acts
// on idle with Edit (which refuses an owned turn) waits here first.
func waitTurnReleased(t *testing.T, srv *Server, id string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for srv.registry.Chat().OwnsWork(id) {
		if time.Now().After(deadline) {
			t.Fatalf("runtime still owns %s's turn", id)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// deleteJSON issues a DELETE and returns the response and body.
func deleteJSON(t *testing.T, url string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodDelete, url, bytes.NewReader(nil))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("DELETE %s: %v", url, err)
	}
	defer resp.Body.Close()
	body := make([]byte, 0)
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		body = append(body, buf[:n]...)
		if err != nil {
			break
		}
	}
	return resp, body
}

func getJSON(t *testing.T, url string) (*http.Response, []byte) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read GET %s: %v", url, err)
	}
	return resp, body
}

func fieldOf(t *testing.T, body []byte, key string) string {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	value, _ := out[key].(string)
	return value
}

// TestPromptRouteHoldsInsteadOfConflicting is TS-03.R38's contract: the person's
// prompt to a busy chat agent stops being a 409 and becomes the same 202 with a
// field naming what happened, so a client renders pending without inferring it
// from agent status.
func TestPromptRouteHoldsInsteadOfConflicting(t *testing.T) {
	srv, ts, id, release := busyChatServer(t, nil)

	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/prompt", map[string]string{"text": "follow up"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("prompt to a busy agent = %d: %s, want 202", resp.StatusCode, body)
	}
	if got := fieldOf(t, body, "delivery"); got != "held" {
		t.Fatalf("delivery = %q, want held", got)
	}
	var accepted map[string]any
	if err := json.Unmarshal(body, &accepted); err != nil {
		t.Fatalf("decode held response: %v", err)
	}
	boundary, ok := accepted["after_seq"].(float64)
	if !ok || boundary <= 0 {
		t.Fatalf("after_seq = %#v, want the acceptance boundary", accepted["after_seq"])
	}

	getResp, err := http.Get(ts.URL + "/api/sessions/" + id + "/prompt")
	if err != nil {
		t.Fatalf("GET held prompt: %v", err)
	}
	defer getResp.Body.Close()
	var snapshot struct {
		Text     string `json:"text"`
		AfterSeq int64  `json:"after_seq"`
	}
	if err := json.NewDecoder(getResp.Body).Decode(&snapshot); err != nil {
		t.Fatalf("decode held snapshot: %v", err)
	}
	if snapshot.Text != "follow up" || snapshot.AfterSeq != int64(boundary) {
		t.Fatalf("held snapshot = %+v, want text and boundary %v", snapshot, boundary)
	}

	// Withdraw before releasing so the open turn is the last one: a released hold
	// would start its own turn, and the brief idle between the two is not the
	// settled state this half of the contract is about.
	if resp, body := deleteJSON(t, ts.URL+"/api/sessions/"+id+"/prompt"); resp.StatusCode != http.StatusOK {
		t.Fatalf("withdraw status = %d: %s", resp.StatusCode, body)
	}
	release()
	waitStatus(t, srv, id, "idle")
	// Idle commits before terminal observers settle (TT-02). Prove the actual
	// admission boundary is free instead of inferring readiness from status:
	// refusing inside before releases the claimed gate without a provider frame.
	ready := errors.New("test: turn admission is ready")
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, err := srv.registry.StartActivation(context.Background(), id, state.ActivationKindThinkTank, func(string) error { return ready })
		if errors.Is(err, ready) {
			break
		}
		if err != nil || time.Now().After(deadline) {
			t.Fatalf("turn admission never became ready: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	resp, body = post(t, ts.URL+"/api/sessions/"+id+"/prompt", map[string]string{"text": "now"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("prompt to an idle agent = %d: %s", resp.StatusCode, body)
	}
	if got := fieldOf(t, body, "delivery"); got != "sent" {
		t.Fatalf("delivery to an idle agent = %q, want sent", got)
	}
}

// TestWithdrawPromptIsIdempotent covers TS-03.R38's DELETE: it is the
// resource-shaped spelling of the one operation the hold adds, and withdrawing
// nothing returns the same body rather than an error.
func TestWithdrawPromptIsIdempotent(t *testing.T) {
	_, ts, id, _ := busyChatServer(t, nil)

	if resp, body := post(t, ts.URL+"/api/sessions/"+id+"/prompt", map[string]string{"text": "oops"}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("hold status = %d: %s", resp.StatusCode, body)
	}
	for attempt := 0; attempt < 2; attempt++ {
		resp, body := deleteJSON(t, ts.URL+"/api/sessions/"+id+"/prompt")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("withdraw attempt %d = %d: %s", attempt, resp.StatusCode, body)
		}
		if got := fieldOf(t, body, "delivery"); got != "withdrawn" {
			t.Fatalf("withdraw attempt %d delivery = %q, want withdrawn", attempt, got)
		}
	}
}

func TestWithdrawPromptUsesAuthoritativeHeldIDAndMessage(t *testing.T) {
	_, ts, id, _ := busyChatServer(t, nil)
	if resp, body := post(t, ts.URL+"/api/sessions/"+id+"/prompt", map[string]string{"text": "first held", "request_id": "req-first"}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("first hold = %d: %s", resp.StatusCode, body)
	}
	resp, body := getJSON(t, ts.URL+"/api/sessions/"+id+"/prompt")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("held GET = %d: %s", resp.StatusCode, body)
	}
	var snapshot struct {
		HeldID string `json:"held_id"`
	}
	if err := json.Unmarshal(body, &snapshot); err != nil || snapshot.HeldID == "" {
		t.Fatalf("held snapshot = %s (err %v)", body, err)
	}
	if resp, body = post(t, ts.URL+"/api/sessions/"+id+"/prompt", map[string]string{"text": "second held", "request_id": "req-second"}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("second hold = %d: %s", resp.StatusCode, body)
	}
	// With two entries a legacy withdrawal without an ID cannot know its target.
	resp, body = deleteJSON(t, ts.URL+"/api/sessions/"+id+"/prompt")
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(body), `"code":"held_changed"`) {
		t.Fatalf("ambiguous withdraw = %d: %s", resp.StatusCode, body)
	}
	resp, body = deleteJSON(t, ts.URL+"/api/sessions/"+id+"/prompt?held_id="+snapshot.HeldID)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"text":"first held"`) {
		t.Fatalf("exact withdraw = %d: %s", resp.StatusCode, body)
	}
	resp, body = deleteJSON(t, ts.URL+"/api/sessions/"+id+"/prompt?held_id="+snapshot.HeldID)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(body), `"code":"held_changed"`) {
		t.Fatalf("stale withdraw = %d: %s", resp.StatusCode, body)
	}
	resp, body = getJSON(t, ts.URL+"/api/sessions/"+id+"/prompt")
	var current struct {
		Text      string `json:"text"`
		RequestID string `json:"request_id"`
		HeldID    string `json:"held_id"`
	}
	if err := json.Unmarshal(body, &current); err != nil || current.Text != "second held" || current.RequestID != "req-second" {
		t.Fatalf("remaining entry after withdraw = %s (err %v)", body, err)
	}
	resp, body = deleteJSON(t, ts.URL+"/api/sessions/"+id+"/prompt")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"text":"second held"`) {
		t.Fatalf("single-entry legacy withdraw = %d: %s", resp.StatusCode, body)
	}
	resp, body = deleteJSON(t, ts.URL+"/api/sessions/"+id+"/prompt")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"withdrawn":false`) {
		t.Fatalf("no-hold withdraw = %d: %s", resp.StatusCode, body)
	}
}

// TestSteerRouteReportsTheAdapterOutcome is TS-03.R39's happy path against an
// adapter that advertises steering, plus the availability flag clients gate the
// control on.
func TestSteerRouteReportsTheAdapterOutcome(t *testing.T) {
	srv, ts, id, _ := busyChatServer(t, map[string]string{"FAKEACP_STEERING": "1"})

	if r, err := srv.stateStore.ReadRunning(id); err != nil || !r.SteeringAvailable {
		t.Fatalf("running steering_available = %v err %v, want true", r.SteeringAvailable, err)
	}
	update, err := srv.stateMgr.Touch(id)
	if err != nil {
		t.Fatalf("Touch: %v", err)
	}
	if !update.SteeringAvailable {
		t.Fatal("agent payload steering_available = false, want the live advertisement")
	}

	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/steer", map[string]string{"text": "other file"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("steer status = %d: %s", resp.StatusCode, body)
	}
	if got := fieldOf(t, body, "outcome"); got != "steered" {
		t.Fatalf("outcome = %q, want steered", got)
	}
}

func TestSteerRoutePromotesOnlyExpectedHold(t *testing.T) {
	steerLog := filepath.Join(t.TempDir(), "steers")
	t.Setenv("FAKEACP_STEERING", "1")
	t.Setenv("FAKEACP_STEER_LOG", steerLog)
	srv, handler, id, _ := busyAttachmentTestServer(t)
	base := "/api/sessions/" + id
	hold := func(requestID string) string {
		t.Helper()
		resp, body := postJSONHandler(t, handler, base+"/prompt", map[string]string{"text": requestID, "request_id": requestID})
		heldID := fieldOf(t, body, "held_id")
		if resp.StatusCode != http.StatusAccepted || heldID == "" {
			t.Fatalf("create hold %s: %d %s", requestID, resp.StatusCode, body)
		}
		return heldID
	}
	head, second := hold("first-held"), hold("second-held")
	before, err := srv.stateStore.ChatQueue(id)
	if err != nil || len(before) != 2 {
		t.Fatalf("queue before Steer: %+v, %v", before, err)
	}
	// Empty Steer can claim only the displayed head (TS-03.R99).
	for _, command := range []map[string]string{{"held_id": second}, {"request_id": "second-held"}, {}} {
		resp, body := postJSONHandler(t, handler, base+"/steer", command)
		if resp.StatusCode != http.StatusConflict || !strings.Contains(string(body), `"code":"held_changed"`) {
			t.Errorf("refusal for %+v: %d %s", command, resp.StatusCode, body)
		}
	}
	assertSteerRefusalPreservedQueue(t, srv, id, steerLog, before)
	snapshot := serveLocal(t, handler, http.MethodGet, base+"/prompt", nil)
	if snapshot.Code != http.StatusOK || fieldOf(t, snapshot.Body.Bytes(), "held_id") != head {
		t.Fatalf("head after refused steer: %d %s", snapshot.Code, snapshot.Body)
	}
	resp, body := postJSONHandler(t, handler, base+"/steer", map[string]string{"held_id": head, "request_id": "steer-intent"})
	if resp.StatusCode != http.StatusAccepted || fieldOf(t, body, "request_id") != "first-held" || fieldOf(t, body, "outcome") != "steered" {
		t.Fatalf("authoritative steer: %d %s", resp.StatusCode, body)
	}
}

func TestSteerRouteRejectsStaleHoldRevision(t *testing.T) {
	steerLog := filepath.Join(t.TempDir(), "steers")
	t.Setenv("FAKEACP_STEERING", "1")
	t.Setenv("FAKEACP_STEER_LOG", steerLog)
	srv, handler, id, _ := busyAttachmentTestServer(t)
	base := "/api/sessions/" + id
	resp, body := postJSONHandler(t, handler, base+"/prompt", map[string]string{"text": "original", "request_id": "send"})
	heldID := fieldOf(t, body, "held_id")
	if resp.StatusCode != http.StatusAccepted || heldID == "" {
		t.Fatalf("hold: %d %s", resp.StatusCode, body)
	}
	edit, err := json.Marshal(map[string]any{"held_id": heldID, "expected_revision": 1, "request_id": "edit", "text": "revised"})
	if err != nil {
		t.Fatal(err)
	}
	saved := serveLocal(t, handler, http.MethodPatch, base+"/prompt", bytes.NewReader(edit))
	if saved.Code != http.StatusOK {
		t.Fatalf("edit: %d %s", saved.Code, saved.Body)
	}
	before, err := srv.stateStore.ChatQueue(id)
	if err != nil || len(before) != 1 || before[0].QueueEntryID != heldID || before[0].Revision != 2 {
		t.Fatalf("queue after edit: %+v, %v", before, err)
	}
	resp, body = postJSONHandler(t, handler, base+"/steer", map[string]any{"held_id": heldID, "expected_revision": 1})
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(body), `"code":"held_changed"`) {
		t.Errorf("stale revision: %d %s", resp.StatusCode, body)
	}
	assertSteerRefusalPreservedQueue(t, srv, id, steerLog, before)
	resp, body = postJSONHandler(t, handler, base+"/steer", map[string]any{"held_id": heldID, "expected_revision": 2})
	if resp.StatusCode != http.StatusAccepted || fieldOf(t, body, "outcome") != "steered" {
		t.Fatalf("current revision: %d %s", resp.StatusCode, body)
	}
	wire, err := os.ReadFile(steerLog)
	if err != nil || bytes.Count(wire, []byte("\n")) != 1 || !bytes.Contains(wire, []byte(`"text":"revised"`)) {
		t.Fatalf("provider Steer = %s, %v", wire, err)
	}
}

func assertSteerRefusalPreservedQueue(t *testing.T, srv *Server, id, steerLog string, before []state.AttachmentReceipt) {
	t.Helper()
	after, err := srv.stateStore.ChatQueue(id)
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Errorf("queue changed on refusal: %+v, %v", after, err)
	}
	if wire, err := os.ReadFile(steerLog); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("provider Steer after refusal = %s, %v", wire, err)
	}
	if t.Failed() {
		t.FailNow()
	}
}

// TestSteerRouteReportsHostOwnedFallback is TS-03.R41's public contract: an
// adapter's no-consumption result is accepted through the ordinary prompt gate,
// while the route keeps the existing new_turn response shape.
func TestSteerRouteReportsHostOwnedFallback(t *testing.T) {
	ended := filepath.Join(t.TempDir(), "prompt-ended")
	srv, ts, id, _ := busyChatServer(t, map[string]string{
		"FAKEACP_STEERING":        "1",
		"FAKEACP_STEER_OUTCOME":   "promptRequired",
		"FAKEACP_PROMPT_END_FILE": ended,
	})

	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/steer", map[string]string{"text": "late"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("promptRequired steer status = %d: %s", resp.StatusCode, body)
	}
	if got := fieldOf(t, body, "outcome"); got != "new_turn" {
		t.Fatalf("outcome = %q, want new_turn", got)
	}
	waitStatus(t, srv, id, "busy")

	resp, body = post(t, ts.URL+"/api/sessions/"+id+"/prompt", map[string]string{"text": "after"})
	if resp.StatusCode != http.StatusAccepted || fieldOf(t, body, "delivery") != "held" {
		t.Fatalf("Send during fallback = %d: %s, want held", resp.StatusCode, body)
	}
}

// TestSteerRouteConflictsWhereThereIsNothingToSteer covers TS-03.R39's two
// conflicts: an adapter that does not advertise the extension, and an empty steer
// with no held message.
func TestSteerRouteConflictsWhereThereIsNothingToSteer(t *testing.T) {
	t.Run("unadvertised adapter", func(t *testing.T) {
		srv, ts, id, _ := busyChatServer(t, nil)
		if r, err := srv.stateStore.ReadRunning(id); err != nil || r.SteeringAvailable {
			t.Fatalf("running steering_available = %v err %v, want false", r.SteeringAvailable, err)
		}
		resp, body := post(t, ts.URL+"/api/sessions/"+id+"/steer", map[string]string{"text": "hi"})
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("steer status = %d: %s, want 409", resp.StatusCode, body)
		}
	})

	t.Run("empty steer with nothing held", func(t *testing.T) {
		_, ts, id, _ := busyChatServer(t, map[string]string{"FAKEACP_STEERING": "1"})
		resp, body := post(t, ts.URL+"/api/sessions/"+id+"/steer", map[string]string{"text": ""})
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("empty steer status = %d: %s, want 409", resp.StatusCode, body)
		}
	})

	t.Run("held head on unadvertised adapter", func(t *testing.T) {
		steerLog := filepath.Join(t.TempDir(), "steers")
		t.Setenv("FAKEACP_STEERING", "")
		t.Setenv("FAKEACP_STEER_LOG", steerLog)
		srv, handler, id, _ := busyAttachmentTestServer(t)
		base := "/api/sessions/" + id
		resp, body := postJSONHandler(t, handler, base+"/prompt", map[string]string{
			"text": "keep waiting", "request_id": "original-send",
		})
		heldID := fieldOf(t, body, "held_id")
		if resp.StatusCode != http.StatusAccepted || heldID == "" {
			t.Fatalf("hold: %d %s", resp.StatusCode, body)
		}
		before, err := srv.stateStore.ChatQueue(id)
		if err != nil || len(before) != 1 {
			t.Fatalf("queue before Steer: %+v, %v", before, err)
		}
		resp, body = postJSONHandler(t, handler, base+"/steer", map[string]string{
			"held_id": heldID, "request_id": "steer-intent",
		})
		if resp.StatusCode != http.StatusConflict || !strings.Contains(string(body), "does not support steering") {
			t.Errorf("unsupported promotion: %d %s", resp.StatusCode, body)
		}
		assertSteerRefusalPreservedQueue(t, srv, id, steerLog, before)
	})
}

// TestSteerRoutePromotesTheHeldMessage is TS-03.R39's promotion path end to end:
// one request takes the held message and delivers it, so nothing can be dropped
// between a withdraw and a steer.
func TestSteerRoutePromotesTheHeldMessage(t *testing.T) {
	_, ts, id, _ := busyChatServer(t, map[string]string{"FAKEACP_STEERING": "1"})

	if resp, body := post(t, ts.URL+"/api/sessions/"+id+"/prompt", map[string]string{"text": "changed my mind"}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("hold status = %d: %s", resp.StatusCode, body)
	}
	resp, body := post(t, ts.URL+"/api/sessions/"+id+"/steer", map[string]string{"text": ""})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("promoting steer status = %d: %s", resp.StatusCode, body)
	}
	if got := fieldOf(t, body, "outcome"); got != "steered" {
		t.Fatalf("outcome = %q, want steered", got)
	}
	// The hold is gone, so a second promotion has nothing to send.
	resp, body = post(t, ts.URL+"/api/sessions/"+id+"/steer", map[string]string{"text": ""})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("second promoting steer = %d: %s, want 409", resp.StatusCode, body)
	}
}

// TestRefusedPromotedSteerKeepsTheHoldUnchanged reproduces STEER-HOLD-1/2: an
// adapter refusal of a promoted Steer must leave the hold exactly as it was
// (same held_id, so the client's next Steer is not held_changed) and must
// write nothing to the durable transcript (FS-03.R48/R50, TS-03.R39, INV §19).
func TestRefusedPromotedSteerKeepsTheHoldUnchanged(t *testing.T) {
	t.Setenv("FAKEACP_STEERING", "1")
	t.Setenv("FAKEACP_STEER_OUTCOME", "reject")
	_, handler, id, _ := busyAttachmentTestServer(t)
	base := "/api/sessions/" + id
	const requestID = "11111111-1111-4111-8111-111111111111"
	resp, body := postJSONHandler(t, handler, base+"/prompt", map[string]string{"text": "redirect", "request_id": requestID})
	heldID := fieldOf(t, body, "held_id")
	if resp.StatusCode != http.StatusAccepted || heldID == "" {
		t.Fatalf("hold: %d %s", resp.StatusCode, body)
	}
	for attempt := 0; attempt < 2; attempt++ {
		resp, body = postJSONHandler(t, handler, base+"/steer", map[string]string{"request_id": requestID, "held_id": heldID})
		if resp.StatusCode != http.StatusInternalServerError || !strings.Contains(string(body), "refused") {
			t.Fatalf("attempt %d: want the adapter refusal, got %d %s", attempt, resp.StatusCode, body)
		}
		snapshot := serveLocal(t, handler, http.MethodGet, base+"/prompt", nil)
		if got := fieldOf(t, snapshot.Body.Bytes(), "held_id"); got != heldID {
			t.Fatalf("attempt %d: refusal replaced held_id %s with %s", attempt, heldID, got)
		}
	}
	transcript := serveLocal(t, handler, http.MethodGet, base+"/transcript", nil)
	if strings.Contains(transcript.Body.String(), requestID) {
		t.Fatalf("refused Steer reached the durable transcript: %s", transcript.Body)
	}
}

// TestRefusedTypedSteerWritesNoTranscriptRow: a typed Steer the adapter refuses
// was never delivered, so it leaves no ordinary user row (STEER-HOLD-2,
// FS-03.R50, INV §19).
func TestRefusedTypedSteerWritesNoTranscriptRow(t *testing.T) {
	t.Setenv("FAKEACP_STEERING", "1")
	t.Setenv("FAKEACP_STEER_OUTCOME", "reject")
	_, handler, id, _ := busyAttachmentTestServer(t)
	base := "/api/sessions/" + id
	const requestID = "22222222-2222-4222-8222-222222222222"
	resp, body := postJSONHandler(t, handler, base+"/steer", map[string]string{"text": "redirect", "request_id": requestID})
	if resp.StatusCode != http.StatusInternalServerError || !strings.Contains(string(body), "refused") {
		t.Fatalf("want the adapter refusal, got %d %s", resp.StatusCode, body)
	}
	transcript := serveLocal(t, handler, http.MethodGet, base+"/transcript", nil)
	if strings.Contains(transcript.Body.String(), requestID) {
		t.Fatalf("refused Steer reached the durable transcript: %s", transcript.Body)
	}
}

func TestStoppedSteerRemainsInDurableTranscript(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "steers")
	t.Setenv("FAKEACP_STEERING", "1")
	t.Setenv("FAKEACP_STEER_LOG", logPath)
	t.Setenv("FAKEACP_STEER_ACK_FILE", filepath.Join(dir, "unreleased"))
	srv, handler, id, _ := busyAttachmentTestServer(t)
	base := "/api/sessions/" + id
	const requestID = "22222222-2222-4222-8222-222222222222"
	done := make(chan struct{})
	go func() {
		defer close(done)
		postJSONHandler(t, handler, base+"/steer", map[string]string{"text": "redirect before Stop", "request_id": requestID})
	}()
	waitPrompts(t, logPath, 1)
	assertPending := func() {
		t.Helper()
		response := serveLocal(t, handler, http.MethodGet, base+"/transcript", nil)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "redirect before Stop") || !strings.Contains(response.Body.String(), `"steer_pending":true`) {
			t.Fatalf("transcript lacks the unconfirmed Steer: %d %s", response.Code, response.Body.String())
		}
	}
	assertPending()
	if err := srv.registry.Chat().Stop(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Steer still waiting for a reply after Stop")
	}
	assertPending()
}
