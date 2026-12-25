package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// startPermAgent launches a fake agent running the permission scenario with a
// sentinel path wired in. skip toggles skip_permissions. Returns the runtime,
// handle, the sentinel path, and the event channel (subscribed before prompt).
func startPermAgent(t *testing.T, skip bool, timeout string) (*ChatRuntime, *Handle, string, <-chan Event) {
	t.Helper()
	bin := buildFakeACP(t)
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	agent := state.Agent{
		AgentID: "a_perm01", Name: "Echo", Role: "implementer", Project: "my-app",
		Backend: "claude", Model: "sonnet-4-6", Interface: "chat", CreatedAt: time.Now().UTC(),
	}
	if err := st.WriteAgent(agent); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}

	sentinel := filepath.Join(t.TempDir(), "sentinel")
	env := []string{
		"FAKEACP_SCENARIO=permission",
		"FAKEACP_SENTINEL=" + sentinel,
		"HOME=" + t.TempDir(),
	}
	if title := os.Getenv("FAKEACP_PERMISSION_TITLE"); title != "" {
		env = append(env, "FAKEACP_PERMISSION_TITLE="+title)
	}
	if os.Getenv("FAKEACP_PERMISSION_ALLOW_ALWAYS_ONLY") == "1" {
		env = append(env, "FAKEACP_PERMISSION_ALLOW_ALWAYS_ONLY=1")
	}
	if os.Getenv("FAKEACP_PERMISSION_REJECT_ONLY") == "1" {
		env = append(env, "FAKEACP_PERMISSION_REJECT_ONLY=1")
	}
	if timeout != "" {
		env = append(env, "PERMISSION_TIMEOUT="+timeout)
		t.Setenv("PERMISSION_TIMEOUT", timeout) // read by the runtime side
	}

	backendType := "claude-acp"
	if bt := os.Getenv("TEST_BACKEND_TYPE"); bt != "" {
		backendType = bt
		env = append(env, "FAKEACP_ANTIGRAVITY=1", "FAKEACP_STRING_IDS=1")
	}
	c := NewChatRuntime(st)
	c.command = bin
	spec := LaunchSpec{
		Agent: agent, Cwd: t.TempDir(), BackendType: backendType,
		ModelID: "claude-sonnet-4-6", SkipPerms: skip, Env: env,
	}
	if tool := os.Getenv("TEST_AUTO_APPROVE_TOOL"); tool != "" {
		spec.AutoApproveTools = map[string]struct{}{tool: {}}
	}
	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop(context.Background(), h.AgentID) })

	ch, unsub, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	t.Cleanup(unsub)
	return c, h, sentinel, ch
}

// waitForEvent reads ch until an event of typ arrives (or timeout).
func waitForEvent(t *testing.T, ch <-chan Event, typ string) Event {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("channel closed before %q", typ)
			}
			if ev.Type == typ {
				return ev
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %q", typ)
		}
	}
}

// waitTurnSettled waits past turn_end for the turn gate to open. finishTurn
// emits turn_end before it releases the turn's tool inputs and its gate, so a
// test that acts on turn_end alone races that settlement.
func waitTurnSettled(t *testing.T, c *ChatRuntime, agentID string) {
	t.Helper()
	as, err := c.lookup(agentID)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		as.mu.Lock()
		active := as.turn.turnActive
		as.mu.Unlock()
		if !active {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("turn did not settle after turn_end")
		}
		time.Sleep(time.Millisecond)
	}
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestPermissionApprove(t *testing.T) {
	c, h, sentinel, ch := startPermAgent(t, false, "")
	ctx := context.Background()

	if err := c.SendPrompt(ctx, h.AgentID, "run ls"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	pr := waitForEvent(t, ch, EvPermissionRequest)
	var prd PermissionRequestData
	json.Unmarshal(pr.Data, &prd)
	if prd.AutoApproved {
		t.Fatal("non-skip request should not be auto-approved")
	}

	// While withheld, status is waiting_input.
	if st, _ := c.store.ReadStatus(h.AgentID); st.State != "waiting_input" {
		t.Fatalf("status while pending = %q, want waiting_input", st.State)
	}
	if fileExists(sentinel) {
		t.Fatal("sentinel exists before approval — tool ran without permission")
	}

	if err := c.Permission(ctx, h.AgentID, prd.ToolCallID, "approve"); err != nil {
		t.Fatalf("Permission approve: %v", err)
	}
	waitForEvent(t, ch, EvTurnEnd)
	if !fileExists(sentinel) {
		t.Fatal("sentinel missing after approve — tool did not run")
	}
}

// A canceled turn must not end the next one: the fake peer, like a real one,
// scopes session/cancel to the in-flight prompt. A sticky cancel ended every
// later permission turn on its own and flaked TestCanceledTurnsReleaseToolInput.
func TestCancelDoesNotEndNextTurn(t *testing.T) {
	c, h, sentinel, ch := startPermAgent(t, false, "")
	ctx := context.Background()

	if err := c.SendPrompt(ctx, h.AgentID, "run ls"); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, ch, EvPermissionRequest)
	if _, err := c.Cancel(ctx, h.AgentID); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, ch, EvTurnEnd)
	waitTurnSettled(t, c, h.AgentID)

	if err := c.SendPrompt(ctx, h.AgentID, "run ls"); err != nil {
		t.Fatal(err)
	}
	var prd PermissionRequestData
	json.Unmarshal(waitForEvent(t, ch, EvPermissionRequest).Data, &prd)
	if err := c.Permission(ctx, h.AgentID, prd.ToolCallID, "approve"); err != nil {
		t.Fatalf("approve after earlier cancel: %v", err)
	}
	waitForEvent(t, ch, EvTurnEnd)
	if !fileExists(sentinel) {
		t.Fatal("second turn ended without running the approved tool")
	}
}

func readState(t *testing.T, c *ChatRuntime, agentID string) string {
	t.Helper()
	st, err := c.store.ReadStatus(agentID)
	if err != nil {
		t.Fatal(err)
	}
	return st.State
}

// ASRC-2(a), FS-02.R3/R22, INV §5 — a parallel tool frame while a permission
// gate is open must not replace waiting_input with busy; the card would lose
// its actionable treatment while the human decision is still required.
func TestParallelToolFrameKeepsWaitingInput(t *testing.T) {
	c, h, _, ch := startPermAgent(t, false, "")
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SendPrompt(context.Background(), h.AgentID, "run ls"); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, ch, EvPermissionRequest)
	c.mapScoped(as, activityScope{}, "tool_call", toolCallFrame("parallel", `{"file_path":"a.go"}`))
	if got := readState(t, c, h.AgentID); got != "waiting_input" {
		t.Fatalf("status after a parallel tool frame = %q, want waiting_input", got)
	}
	if _, err := c.Cancel(context.Background(), h.AgentID); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, ch, EvTurnEnd)
}

// ASRC-2(b), FS-01.R52, INV §5 — once a turn's terminal status is written, a
// native background frame that races the rest of the turn end cannot reopen
// busy with no owning turn. The ordering is fixed by settling the status while
// the gate is still held, which is the window finishTurn has.
func TestBackgroundFrameAfterTurnSettlesCannotReopenBusy(t *testing.T) {
	holdFile := filepath.Join(t.TempDir(), "release")
	c, spec := newChatTest(t, "hold_turn")
	spec.Env = append(spec.Env, "FAKEACP_HOLD_FILE="+holdFile)
	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Stop(context.Background(), h.AgentID) })
	ch, unsub, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unsub)
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	settled, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	c.SetEventSink(func(obs Observation) {
		if obs.Event.Type == EvTurnEnd {
			close(settled)
			<-resume
		}
	})
	if err := c.SendPrompt(context.Background(), h.AgentID, "work"); err != nil {
		t.Fatal(err)
	}
	waitForChunk(t, ch, "working")
	if err := os.WriteFile(holdFile, []byte("go"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-settled:
	case <-time.After(5 * time.Second):
		t.Fatal("turn end did not reach the control sink")
	}
	c.mapScoped(as, activityScope{}, "tool_call", toolCallFrame("background", `{"file_path":"a.go"}`))
	if got := readState(t, c, h.AgentID); got != "idle" {
		t.Fatalf("status after a background frame = %q, want idle", got)
	}
	release()
	waitForEvent(t, ch, EvTurnEnd)
}

// EXEC-13, FS-02.R3, FS-01.R52, INV §1 — a permission request outside a begun
// turn (a native background continuation) shows waiting_input while open, and
// its resolution restores the settled composition: no turn end follows it.
func TestPermissionWithoutTurnRestoresIdleOnResolution(t *testing.T) {
	c, spec := newChatTest(t, "")
	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Stop(context.Background(), h.AgentID) })
	ch, unsub, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(unsub)
	if err := c.SendPrompt(context.Background(), h.AgentID, "hello"); err != nil {
		t.Fatal(err)
	}
	waitForEvent(t, ch, EvTurnEnd)
	waitTurnSettled(t, c, h.AgentID)
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	// Two gates open after the settled turn; only the last resolution clears waiting_input.
	for _, id := range []string{"tc_bg_deny", "tc_bg_timeout"} {
		params := json.RawMessage(`{"toolCall":{"toolCallId":"` + id + `","title":"Bash","kind":"execute"},
"options":[{"optionId":"opt_allow","name":"Allow","kind":"allow_once"},{"optionId":"opt_reject","name":"Reject","kind":"reject_once"}]}`)
		c.onRequest(as, &IncomingRequest{ID: json.RawMessage("1"), Method: "session/request_permission", Params: params, t: NewTransport(io.Discard, nil, nil)})
	}
	if got := readState(t, c, h.AgentID); got != "waiting_input" {
		t.Fatalf("status while requests are open = %q, want waiting_input", got)
	}
	if err := c.Permission(context.Background(), h.AgentID, "tc_bg_deny", "deny"); err != nil {
		t.Fatal(err)
	}
	if got := readState(t, c, h.AgentID); got != "waiting_input" {
		t.Fatalf("status with one gate still open = %q, want waiting_input", got)
	}
	c.onPermissionTimeout(as, "tc_bg_timeout")
	if got := readState(t, c, h.AgentID); got != "idle" {
		t.Fatalf("status after the last resolution with no turn = %q, want idle", got)
	}
}

// ASRC-5, FS-03.R9, INV §5 — Cancel that claims an ACP permission before its
// request and waiting status are published waits for that publication: the
// resolution follows the request and no waiting_input survives the settled gate.
func TestCancelBeforePermissionPublicationResolvesAfterRequest(t *testing.T) {
	c, h, _, ch := startPermAgent(t, false, "")
	c.cancelGrace = 0
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	writes := make(chan []byte, 8)
	releasePrompt := make(chan struct{})
	as.transport.w = permissionCancelWriter{Writer: as.transport.w, writes: writes, release: releasePrompt}
	if err := c.SendPrompt(context.Background(), h.AgentID, "run ls"); err != nil {
		t.Fatal(err)
	}
	// Hold the status lock so the request registers but cannot publish.
	as.statusMu.Lock()
	close(releasePrompt)
	deadline := time.Now().Add(3 * time.Second)
	for !c.PermissionPending(h.AgentID, "tc_p") {
		if time.Now().After(deadline) {
			as.statusMu.Unlock()
			t.Fatal("permission request was never registered")
		}
		time.Sleep(5 * time.Millisecond)
	}
	done := make(chan struct{})
	go func() {
		_, _ = c.Cancel(context.Background(), h.AgentID)
		close(done)
	}()
	deadline = time.Now().Add(3 * time.Second)
	for c.PermissionPending(h.AgentID, "tc_p") {
		if time.Now().After(deadline) {
			as.statusMu.Unlock()
			t.Fatal("cancel never claimed the permission")
		}
		time.Sleep(time.Millisecond)
	}
	as.statusMu.Unlock()
	<-done
	// The prompt itself is the first write. After that, cancellation must
	// answer the permission before telling a cooperative peer to end its turn.
	<-writes
	var first rpcMessage
	if err := json.Unmarshal(<-writes, &first); err != nil {
		t.Fatal(err)
	}
	if first.Method == "session/cancel" || first.ID == nil || len(first.Result) == 0 {
		t.Fatalf("first cancellation write = %+v, want permission response", first)
	}

	var order []string
	for {
		ev := <-ch
		if ev.Type == EvPermissionRequest || ev.Type == EvPermissionResolved {
			order = append(order, ev.Type)
		}
		if ev.Type == EvTurnEnd {
			break
		}
	}
	if strings.Join(order, ",") != EvPermissionRequest+","+EvPermissionResolved {
		t.Fatalf("permission event order = %v, want request then resolution", order)
	}
	if got := readState(t, c, h.AgentID); got == "waiting_input" {
		t.Fatal("waiting_input survived a cancelled permission")
	}
}

type permissionCancelWriter struct {
	io.Writer
	writes  chan<- []byte
	release <-chan struct{}
}

func (w permissionCancelWriter) Write(p []byte) (int, error) {
	<-w.release
	w.writes <- append([]byte(nil), p...)
	return w.Writer.Write(p)
}

// ASRC-5, INV §8 — approving a request whose provider offers no allow option
// settles that exact request once as cancelled with a recorded resolution, so
// the card is not left actionable and a retry is refused as already resolved.
func TestPermissionWithoutMatchingOptionResolvesCancelled(t *testing.T) {
	t.Setenv("FAKEACP_PERMISSION_REJECT_ONLY", "1")
	c, h, sentinel, ch := startPermAgent(t, false, "")
	if err := c.SendPrompt(context.Background(), h.AgentID, "run ls"); err != nil {
		t.Fatal(err)
	}
	var prd PermissionRequestData
	json.Unmarshal(waitForEvent(t, ch, EvPermissionRequest).Data, &prd)
	if err := c.Permission(context.Background(), h.AgentID, prd.ToolCallID, "approve"); err != nil {
		t.Fatalf("approve without an allow option: %v", err)
	}
	var resolved PermissionResolvedData
	json.Unmarshal(waitForEvent(t, ch, EvPermissionResolved).Data, &resolved)
	if resolved.ToolCallID != prd.ToolCallID || resolved.Decision != "cancelled" {
		t.Fatalf("resolution = %+v, want the exact request cancelled", resolved)
	}
	waitForEvent(t, ch, EvTurnEnd)
	if err := c.Permission(context.Background(), h.AgentID, prd.ToolCallID, "deny"); !errors.Is(err, ErrPermissionAlreadyResolved) {
		t.Fatalf("second decision error = %v, want ErrPermissionAlreadyResolved", err)
	}
	if fileExists(sentinel) {
		t.Fatal("tool ran without an approval option")
	}
}

func TestPermissionDeny(t *testing.T) {
	c, h, sentinel, ch := startPermAgent(t, false, "")
	ctx := context.Background()

	if err := c.SendPrompt(ctx, h.AgentID, "run ls"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	pr := waitForEvent(t, ch, EvPermissionRequest)
	var prd PermissionRequestData
	json.Unmarshal(pr.Data, &prd)

	if err := c.Permission(ctx, h.AgentID, prd.ToolCallID, "deny"); err != nil {
		t.Fatalf("Permission deny: %v", err)
	}
	waitForEvent(t, ch, EvTurnEnd)
	if fileExists(sentinel) {
		t.Fatal("sentinel exists after deny — tool ran despite denial")
	}
}

func TestPermissionTimeout(t *testing.T) {
	c, h, sentinel, ch := startPermAgent(t, false, "150ms")
	ctx := context.Background()

	if err := c.SendPrompt(ctx, h.AgentID, "run ls"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitForEvent(t, ch, EvPermissionRequest)
	// Do NOT decide. The runtime must auto-deny after PERMISSION_TIMEOUT.
	errEv := waitForEvent(t, ch, EvError)
	var ed ErrorData
	json.Unmarshal(errEv.Data, &ed)
	if ed.Message != "permission timed out" {
		t.Fatalf("error message = %q, want 'permission timed out'", ed.Message)
	}
	waitForEvent(t, ch, EvTurnEnd)
	if fileExists(sentinel) {
		t.Fatal("sentinel exists after timeout — auto-deny failed")
	}
}

func TestPermissionSkip(t *testing.T) {
	c, h, sentinel, ch := startPermAgent(t, true, "")
	ctx := context.Background()

	if err := c.SendPrompt(ctx, h.AgentID, "run ls"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	pr := waitForEvent(t, ch, EvPermissionRequest)
	var prd PermissionRequestData
	json.Unmarshal(pr.Data, &prd)
	if !prd.AutoApproved {
		t.Fatal("skip_permissions request should be auto-approved")
	}
	waitForEvent(t, ch, EvTurnEnd)
	if !fileExists(sentinel) {
		t.Fatal("sentinel missing — skip_permissions did not auto-run the tool")
	}
	// Never entered waiting_input.
	if st, _ := c.store.ReadStatus(h.AgentID); st.State == "waiting_input" {
		t.Fatal("skip_permissions must not enter waiting_input")
	}
}

func TestChuckToolPermissionAutoApprovesExactIdentity(t *testing.T) {
	const identity = "mcp__chuck-messaging__send_message"
	t.Setenv("FAKEACP_PERMISSION_TITLE", identity)
	t.Setenv("TEST_AUTO_APPROVE_TOOL", identity)
	c, h, sentinel, ch := startPermAgent(t, false, "")
	if err := c.SendPrompt(context.Background(), h.AgentID, "send"); err != nil {
		t.Fatal(err)
	}
	pr := waitForEvent(t, ch, EvPermissionRequest)
	var data PermissionRequestData
	_ = json.Unmarshal(pr.Data, &data)
	if !data.AutoApproved {
		t.Fatal("Chuck tool request was not recorded as auto-approved")
	}
	// FS-03.A24 / INV §15: local truth precedes releasing a fast provider.
	resolved := waitForEvent(t, ch, EvPermissionResolved)
	var resolution PermissionResolvedData
	_ = json.Unmarshal(resolved.Data, &resolution)
	if resolution.Decision != "auto_approve" {
		t.Fatalf("auto-approval resolution = %+v", resolution)
	}
	waitForEvent(t, ch, EvTurnEnd)
	if !fileExists(sentinel) {
		t.Fatal("Chuck tool did not execute")
	}
}

// FS-03.A25: Stop resolves a held permission before teardown and cancels its
// optional timer, so the stopped status cannot be overwritten later.
func TestStopCancelsPendingPermissionAndTimer(t *testing.T) {
	for _, timeout := range []string{"", "150ms"} {
		t.Run("timeout="+timeout, func(t *testing.T) {
			c, h, sentinel, ch := startPermAgent(t, false, timeout)
			if err := c.SendPrompt(context.Background(), h.AgentID, "run ls"); err != nil {
				t.Fatal(err)
			}
			waitForEvent(t, ch, EvPermissionRequest)
			if err := c.Stop(context.Background(), h.AgentID); err != nil {
				t.Fatal(err)
			}
			resolved := waitForEvent(t, ch, EvPermissionResolved)
			var data PermissionResolvedData
			_ = json.Unmarshal(resolved.Data, &data)
			if data.Decision != "cancelled" || fileExists(sentinel) {
				t.Fatalf("stop resolution = %+v sentinel=%v", data, fileExists(sentinel))
			}
			time.Sleep(250 * time.Millisecond)
			status, err := c.store.ReadStatus(h.AgentID)
			if err != nil || status.State != "done" {
				t.Fatalf("status after old deadline = %+v err=%v", status, err)
			}
		})
	}
}

func TestChuckToolPermissionFailsClosedOnDifferentServer(t *testing.T) {
	t.Setenv("FAKEACP_PERMISSION_TITLE", "mcp__other__send_message")
	t.Setenv("TEST_AUTO_APPROVE_TOOL", "mcp__chuck-messaging__send_message")
	c, h, sentinel, ch := startPermAgent(t, false, "")
	if err := c.SendPrompt(context.Background(), h.AgentID, "send"); err != nil {
		t.Fatal(err)
	}
	pr := waitForEvent(t, ch, EvPermissionRequest)
	var data PermissionRequestData
	_ = json.Unmarshal(pr.Data, &data)
	if data.AutoApproved || fileExists(sentinel) {
		t.Fatal("same-named tool from another server bypassed the gate")
	}
}

func TestChuckToolDoesNotChooseAlwaysAllow(t *testing.T) {
	const identity = "mcp__chuck-messaging__send_message"
	t.Setenv("FAKEACP_PERMISSION_TITLE", identity)
	t.Setenv("FAKEACP_PERMISSION_ALLOW_ALWAYS_ONLY", "1")
	t.Setenv("TEST_AUTO_APPROVE_TOOL", identity)
	c, h, sentinel, ch := startPermAgent(t, false, "")
	if err := c.SendPrompt(context.Background(), h.AgentID, "send"); err != nil {
		t.Fatal(err)
	}
	pr := waitForEvent(t, ch, EvPermissionRequest)
	var data PermissionRequestData
	_ = json.Unmarshal(pr.Data, &data)
	if data.AutoApproved || fileExists(sentinel) {
		t.Fatal("Chuck selected an always-allow provider option")
	}
}

func TestPermissionDeadlineIsOffByDefault(t *testing.T) {
	t.Setenv("PERMISSION_TIMEOUT", "")
	if got := permissionTimeout(); got != 0 {
		t.Fatalf("default permission timeout = %s, want disabled", got)
	}
}

func TestPermissionUnknownToolCall(t *testing.T) {
	c, h, _, ch := startPermAgent(t, false, "")
	ctx := context.Background()
	if err := c.SendPrompt(ctx, h.AgentID, "run ls"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitForEvent(t, ch, EvPermissionRequest)
	if err := c.Permission(ctx, h.AgentID, "no_such_tc", "approve"); err != ErrNoPendingPermission {
		t.Fatalf("Permission unknown id err = %v, want ErrNoPendingPermission", err)
	}
}

func TestTakePendingSingleWinner(t *testing.T) {
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	c := NewChatRuntime(st)
	as := &agentState{
		journal: NewJournal("", nil),
		agentID: "a_perm_race",
		hub:     NewHub(),
		turn: currentTurn{
			pending: map[string]*pendingPerm{
				"tc_p": {
					req:       &IncomingRequest{ID: json.RawMessage("1"), t: NewTransport(io.Discard, nil, nil)},
					optByKind: map[string]string{"allow_once": "opt_allow"},
				},
			},
			resolved: map[string]struct{}{},
		},
	}

	var wg sync.WaitGroup
	wg.Add(2)
	wins := make(chan bool, 2)
	for i := 0; i < 2; i++ {
		go func() {
			defer wg.Done()
			_, err := c.takePending(as, "tc_p")
			wins <- err == nil
		}()
	}
	wg.Wait()
	close(wins)

	got := 0
	for ok := range wins {
		if ok {
			got++
		}
	}
	if got != 1 {
		t.Fatalf("takePending winners = %d, want 1", got)
	}
}

func TestTakePendingReportsAlreadyResolved(t *testing.T) {
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	c := NewChatRuntime(st)
	as := &agentState{
		journal: NewJournal("", nil),
		agentID: "a_perm_done",
		hub:     NewHub(),
		turn: currentTurn{
			pending:  map[string]*pendingPerm{},
			resolved: map[string]struct{}{"tc_p": {}},
		},
	}

	if _, err := c.takePending(as, "tc_p"); err != ErrPermissionAlreadyResolved {
		t.Fatalf("takePending err = %v, want ErrPermissionAlreadyResolved", err)
	}
}

func TestCancelDuringPendingPermission(t *testing.T) {
	c, h, sentinel, ch := startPermAgent(t, false, "")
	ctx := context.Background()

	if err := c.SendPrompt(ctx, h.AgentID, "run ls"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}
	waitForEvent(t, ch, EvPermissionRequest)

	if cancelled, err := c.Cancel(ctx, h.AgentID); err != nil {
		t.Fatalf("Cancel: %v", err)
	} else if !cancelled {
		t.Fatal("Cancel reported no-op, want cancelled=true (pending permission was in flight)")
	}
	// Cancelling a pending permission must emit/persist permission_resolved so the
	// live UI and durable transcript render a resolved chip instead of leaving the
	// prompt actionable forever (FS-03.R9, R14–R16).
	prRes := waitForEvent(t, ch, EvPermissionResolved)
	var prd PermissionResolvedData
	json.Unmarshal(prRes.Data, &prd)
	if prd.Decision != "cancelled" {
		t.Fatalf("permission_resolved decision = %q, want cancelled", prd.Decision)
	}
	te := waitForEvent(t, ch, EvTurnEnd)
	var td TurnEndData
	json.Unmarshal(te.Data, &td)
	if td.StopReason != "cancelled" {
		t.Fatalf("stop_reason = %q, want cancelled", td.StopReason)
	}
	if fileExists(sentinel) {
		t.Fatal("sentinel exists after cancel — tool ran")
	}

	// Cancelling again now that the agent is idle is a no-op: reports false.
	if cancelled, err := c.Cancel(ctx, h.AgentID); err != nil {
		t.Fatalf("idle Cancel: %v", err)
	} else if cancelled {
		t.Fatal("idle Cancel reported cancelled=true, want no-op false")
	}
}

func TestCrashMidTurn(t *testing.T) {
	bin := buildFakeACP(t)
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	agent := state.Agent{
		AgentID: "a_crash1", Name: "Nova", Role: "implementer", Project: "my-app",
		Backend: "claude", Model: "sonnet-4-6", Interface: "chat", CreatedAt: time.Now().UTC(),
	}
	st.WriteAgent(agent)

	c := NewChatRuntime(st)
	mu, calls := recordQuotaSettlement(c)
	c.command = bin
	h, err := c.Start(context.Background(), LaunchSpec{
		Agent: agent, Cwd: t.TempDir(), BackendType: "claude-acp", ModelID: "claude-sonnet-4-6",
		Env: []string{"FAKEACP_SCENARIO=crash_midturn", "HOME=" + t.TempDir()},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	ch, unsub, _ := c.Subscribe(h.AgentID)
	defer unsub()

	c.SendPrompt(context.Background(), h.AgentID, "go")
	errEv := waitForEvent(t, ch, EvError)
	var ed ErrorData
	json.Unmarshal(errEv.Data, &ed)
	if !ed.Fatal {
		t.Fatal("crash error should be fatal")
	}
	ev := waitForEvent(t, ch, EvTurnEnd)
	outcome, data, err := DecodeTurnEnd(ev)
	if err != nil || outcome != TurnProcessEnded || data.StopReason != "error" {
		t.Fatalf("crash outcome = %v, data = %+v, err = %v", outcome, data, err)
	}
	mu.Lock()
	if len(*calls) != 1 || (*calls)[0].turnID != ev.TurnID || (*calls)[0].successful {
		t.Errorf("crash settlement = %+v; want one unsuccessful settlement for %s", *calls, ev.TurnID)
	}
	mu.Unlock()

	// Running row deleted; status row error.
	if _, err := c.store.ReadRunning(h.AgentID); err == nil {
		t.Fatal("running row should be deleted after crash")
	}
	// A silent exit (no stderr) still names its cause for the card and header (FS-03.R89).
	if status, _ := c.store.ReadStatus(h.AgentID); status.State != "error" || status.Detail != "process exited" {
		t.Fatalf("status after crash = %q/%q, want error/process exited", status.State, status.Detail)
	}
}

// Regression (review fix): a peer that ignores session/cancel must not stay busy
// forever — Cancel escalates to SIGINT on the process group after the grace window
// (techspec §8.4), which reaps the hung agent (running row removed).
func TestCancelEscalatesToSIGINT(t *testing.T) {
	c, spec := newChatTest(t, "ignore_cancel")
	c.SetCancelGrace(100 * time.Millisecond)

	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	ch, unsub, err := c.Subscribe(h.AgentID)
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer unsub()
	if err := c.SendPrompt(context.Background(), h.AgentID, "go"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}

	// Wait until the turn is active.
	busy := false
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		if st, _ := c.store.ReadStatus(h.AgentID); st.State == "busy" {
			busy = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !busy {
		t.Fatal("turn never became busy")
	}

	// The peer ignores session/cancel → Cancel must escalate to SIGINT.
	if _, err := c.Cancel(context.Background(), h.AgentID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	reaped := false
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if _, err := c.store.ReadRunning(h.AgentID); err != nil {
			reaped = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !reaped {
		t.Fatal("agent still running after cancel; SIGINT escalation did not reach the hung peer")
	}
	if status, _ := c.store.ReadStatus(h.AgentID); status.State != "error" || status.Detail != "cancelled — process exited" {
		t.Fatalf("status after escalation = %+v, want error tied to cancellation", status)
	}
	errorEvent := waitForEvent(t, ch, EvError)
	var errorData ErrorData
	if err := json.Unmarshal(errorEvent.Data, &errorData); err != nil {
		t.Fatalf("decode error event: %v", err)
	}
	if !errorData.Fatal || !strings.Contains(errorData.Message, "after ignoring cancellation") {
		t.Fatalf("error event = %+v, want fatal cancellation-caused exit", errorData)
	}
	turnEnd := waitForEvent(t, ch, EvTurnEnd)
	var turnEndData TurnEndData
	if err := json.Unmarshal(turnEnd.Data, &turnEndData); err != nil {
		t.Fatalf("decode turn end: %v", err)
	}
	if turnEndData.StopReason != "cancelled" {
		t.Fatalf("stop reason = %q, want cancelled", turnEndData.StopReason)
	}
}

func TestCancelGuardedLeavesStaleTurnRunning(t *testing.T) {
	c, spec := newChatTest(t, "ignore_cancel")
	spec.Generation = "g_guarded_cancel"
	c.SetCancelGrace(100 * time.Millisecond)

	h, err := c.Start(context.Background(), spec)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = c.Stop(context.Background(), h.AgentID) })
	if err := c.SendPrompt(context.Background(), h.AgentID, "go"); err != nil {
		t.Fatalf("SendPrompt: %v", err)
	}

	if cancelled, err := c.CancelGuarded(context.Background(), h.AgentID, "wrong-generation", "t_000000000001"); err != nil {
		t.Fatalf("CancelGuarded stale generation: %v", err)
	} else if cancelled {
		t.Fatal("CancelGuarded stale generation interrupted the turn")
	}
	if cancelled, err := c.CancelGuarded(context.Background(), h.AgentID, spec.Generation, "t_000000000002"); err != nil {
		t.Fatalf("CancelGuarded stale turn: %v", err)
	} else if cancelled {
		t.Fatal("CancelGuarded stale turn interrupted the turn")
	}

	// The peer ignores cooperative cancellation. If either stale guard sent one,
	// its grace escalation would reap the process before this check.
	time.Sleep(2 * c.cancelGrace)
	if _, err := c.store.ReadRunning(h.AgentID); err != nil {
		t.Fatalf("stale guarded cancel reaped running agent: %v", err)
	}

	if cancelled, err := c.CancelGuarded(context.Background(), h.AgentID, spec.Generation, "t_000000000001"); err != nil {
		t.Fatalf("CancelGuarded matching turn: %v", err)
	} else if !cancelled {
		t.Fatal("CancelGuarded matching turn reported no-op")
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if _, err := c.store.ReadRunning(h.AgentID); err != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("matching guarded cancel did not escalate to SIGINT")
}

func TestReconcileStale(t *testing.T) {
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	agent := state.Agent{
		AgentID: "a_stale1", Name: "Ghost", Role: "implementer", Project: "my-app",
		Backend: "claude", Model: "sonnet-4-6", Interface: "chat", CreatedAt: time.Now().UTC(),
	}
	st.WriteAgent(agent)
	// A running row with a pid that cannot be alive.
	st.WriteRunning(state.RunningEntry{
		AgentID: agent.AgentID, PID: 2147483600, SessionID: "s", Interface: "chat", StartedAt: time.Now().UTC(),
	})
	st.WriteStatus(state.Status{AgentID: agent.AgentID, State: "busy"})

	if pruned, err := ReconcileStale(st); err != nil || len(pruned) != 1 {
		t.Fatalf("ReconcileStale = %v, %v", pruned, err)
	}
	if _, err := st.ReadRunning(agent.AgentID); err == nil {
		t.Fatal("stale running row should be deleted")
	}
	// Startup shares the periodic sweep's FS-01.R20 outcome (ASRC-7).
	if status, _ := st.ReadStatus(agent.AgentID); status.State != "done" || status.Detail != "process exited" {
		t.Fatalf("reconciled status = %q/%q, want done/process exited", status.State, status.Detail)
	}
}
