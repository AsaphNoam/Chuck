package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/runtime/terminal"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// serverTerminalEvidence is a synthetic host evidence source injected at the
// real API boundary. Its selection resolves the same provider executable the
// server selects; receipts change between display and admission on demand.
type serverTerminalEvidence struct {
	t   *testing.T
	srv *Server

	mu       sync.Mutex
	receipts []terminal.Receipt
	roots    int
	// fingerprint, when set, reports a host executable that changes later.
	fingerprint func() string
}

func (e *serverTerminalEvidence) Selection(item, model, driver string) (terminal.Selection, bool) {
	if item != "agy-fixture" || model != "flash" {
		return terminal.Selection{}, false
	}
	catalog, err := e.srv.configStore.ReadBackends()
	if err != nil {
		return terminal.Selection{}, false
	}
	be := catalog.Backends[item]
	_, provider, ae := providerLaunchLayer(be, be.Models[model])
	if ae != nil {
		return terminal.Selection{}, false
	}
	fingerprint := "fixture-executable"
	if e.fingerprint != nil {
		fingerprint = e.fingerprint()
	}
	return terminal.Selection{
		BackendID: item, Executable: provider.Path, Fingerprint: fingerprint, Version: "fixture-v1",
		Source: provider.Source, Platform: "fixture", Model: model, LaunchContract: "fixture-inputs",
		AuthContract: "provider-owned", HistoryContract: "fixture-root", Driver: driver,
		DriverIdentity: driver + "-fixture", DriverContract: "owned fixture",
	}, true
}

func (e *serverTerminalEvidence) Receipts() []terminal.Receipt {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]terminal.Receipt(nil), e.receipts...)
}

// allow replaces the receipts with one per operation on the xterm selection.
func (e *serverTerminalEvidence) allow(ops ...terminal.Operation) {
	sel, _ := e.Selection("agy-fixture", "flash", "xterm")
	var receipts []terminal.Receipt
	for _, op := range ops {
		receipts = append(receipts, terminal.Receipt{Selection: sel, Operation: op, SafeCleanup: true,
			ExactSourceRestore: op == terminal.ChatToTerminal || op == terminal.TerminalToChat})
	}
	e.mu.Lock()
	e.receipts = receipts
	e.mu.Unlock()
}

// Carrier runs the selected executable with no ACP peer and delivers the
// authenticated root once the binding exists.
func (e *serverTerminalEvidence) Carrier(spec runtime.LaunchSpec, saved string, sel terminal.Selection, op terminal.Operation) (terminal.AntigravityCarrier, error) {
	root := saved
	if root == "" {
		e.mu.Lock()
		e.roots++
		root = "fixture-root-" + string(rune('0'+e.roots))
		e.mu.Unlock()
	}
	event := terminal.AntigravityEvent{Kind: "root_started", Generation: spec.Generation, ConversationID: root,
		RootProof: "verified-root", InputProof: sel.LaunchContract}
	go func() {
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if e.srv.terminal.ApplyAntigravityEvent(spec.Agent.AgentID, spec.HookToken, event) == nil {
				return
			}
		}
	}()
	return terminal.AntigravityCarrier{
		Tab: terminal.TabSpec{Command: []string{sel.Executable}, Cwd: spec.Cwd,
			Env: []string{"HOME=" + filepath.Join(spec.Cwd, "empty"), "PATH=/usr/bin:/bin"}},
		ObserveSelection: func() terminal.Selection {
			current, _ := e.Selection(sel.BackendID, sel.Model, sel.Driver)
			return current
		},
		VerifyRoot: func(ev terminal.AntigravityEvent) bool { return ev == event },
	}, nil
}

func verdictFor(t *testing.T, url, item string, op terminal.Operation) terminal.Verdict {
	t.Helper()
	response, err := http.Get(url + "/api/backends")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var projection backendsResponse
	if err := json.NewDecoder(response.Body).Decode(&projection); err != nil {
		t.Fatal(err)
	}
	return projection.TerminalOperations[item][op]
}

func wantTerminalRefusal(t *testing.T, response *http.Response, body []byte, reason string) {
	t.Helper()
	if response.StatusCode != http.StatusUnprocessableEntity || apiErrorCode(t, body) != runtime.CodeTerminalUnavailable ||
		(reason != "" && !strings.Contains(string(body), reason)) {
		t.Fatalf("want terminal refusal %q, got %d %s", reason, response.StatusCode, body)
	}
}

// AGY-TERMINAL-4: display, the lifecycle claim and execution consume one
// evidence source through the normal API entry points.
func TestAntigravityTerminalEligibilityAtAPIBoundary(t *testing.T) {
	srv, desktop, chat := antigravityChatServer(t, map[string]string{}, runtime.AntigravityChatQualification{})
	catalog, err := srv.configStore.ReadBackends()
	if err != nil {
		t.Fatal(err)
	}
	refused := catalog.Backends["agy-fixture"]
	refused.Default, refused.Name = false, "Refused Antigravity fixture"
	catalog.Backends["agy-refused"] = refused
	if err := srv.configStore.WriteBackends(catalog); err != nil {
		t.Fatal(err)
	}
	evidence := &serverTerminalEvidence{t: t, srv: srv}
	evidence.allow(terminal.Launch, terminal.Resume)
	srv.setAntigravityTerminalEvidence(evidence)
	launch := func(item, driver string) (*http.Response, []byte) {
		return post(t, desktop.URL+"/api/sessions", map[string]string{
			"role": "impl", "project": "tmpproj", "backend": item, "interface": "terminal", "driver": driver,
		})
	}
	agents := func() int {
		var n int
		if err := srv.stateStore.DB().QueryRow(`SELECT COUNT(*) FROM agents`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// A qualified item and a refused item side by side.
	if v := verdictFor(t, desktop.URL, "agy-fixture", terminal.Launch); !v.Available {
		t.Fatalf("qualified item displayed as refused: %+v", v)
	}
	{
		w := httptest.NewRecorder()
		srv.routes().ServeHTTP(w, newLocalRequest(http.MethodGet, "/api/backends", nil))
		var projection backendsResponse
		if err := json.Unmarshal(w.Body.Bytes(), &projection); err != nil {
			t.Fatal(err)
		}
		byDriver := projection.TerminalSelections["agy-fixture"]["flash"]
		if !byDriver["xterm"][terminal.Launch].Available || byDriver["tmux"][terminal.Launch].Available {
			t.Fatalf("per-driver projection disagrees with receipts: %+v", byDriver)
		}
	}
	refusal := verdictFor(t, desktop.URL, "agy-refused", terminal.Launch)
	if refusal.Available || refusal.Reason == "" {
		t.Fatalf("refused item displayed as available: %+v", refusal)
	}
	before := agents()
	response, body := launch("agy-refused", "")
	wantTerminalRefusal(t, response, body, refusal.Reason)
	// An explicit driver outside the receipt refuses.
	response, body = launch("agy-fixture", "tmux")
	wantTerminalRefusal(t, response, body, "")
	// A receipt withdrawn between display and admission refuses with zero effects.
	evidence.allow()
	response, body = launch("agy-fixture", "")
	wantTerminalRefusal(t, response, body, "signed-in receipt")
	if agents() != before {
		t.Fatal("refused admission left an agent")
	}

	// Restored receipts admit Launch; execution consumes the same selection.
	evidence.allow(terminal.Launch, terminal.Resume)
	response, body = launch("agy-fixture", "")
	var launched sessionResponse
	if response.StatusCode != http.StatusCreated || json.Unmarshal(body, &launched) != nil || launched.Running == nil {
		t.Fatalf("qualified launch: %d %s", response.StatusCode, body)
	}
	id := launched.Agent.AgentID
	row, err := srv.stateStore.ReadRunning(id)
	if err != nil || row.Interface != "terminal" || row.Driver != "xterm" || !strings.HasPrefix(row.SessionID, "fixture-root-") {
		t.Fatalf("qualified launch did not publish the proved root: %+v %v", row, err)
	}
	url := desktop.URL + "/api/sessions/" + id

	// The Switch direction and the source restore plan are admitted on the
	// saved source driver before any source effect.
	response, body = post(t, url+"/switch-runtime", map[string]string{"interface": "chat"})
	wantTerminalRefusal(t, response, body, "")
	evidence.allow(terminal.Launch, terminal.TerminalToChat)
	response, body = post(t, url+"/switch-runtime", map[string]string{"interface": "chat", "driver": "tmux"})
	wantTerminalRefusal(t, response, body, "cannot restore source")
	if current, err := srv.stateStore.ReadRunning(id); err != nil || current.Generation != row.Generation {
		t.Fatalf("refused switch changed the source: %+v %v", current, err)
	}

	if response, body := post(t, url+"/stop", nil); response.StatusCode != http.StatusOK {
		t.Fatalf("stop: %d %s", response.StatusCode, body)
	}
	// Saved and explicit Resume drivers use the same verdict.
	evidence.allow(terminal.Resume)
	response, body = post(t, url+"/resume", map[string]string{"driver": "tmux"})
	wantTerminalRefusal(t, response, body, "")
	response, body = post(t, url+"/resume", nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("saved-driver Resume: %d %s", response.StatusCode, body)
	}
	resumed, err := srv.stateStore.ReadRunning(id)
	if err != nil || resumed.SessionID != row.SessionID || resumed.Driver != "xterm" {
		t.Fatalf("Resume did not reopen the saved root: %+v %v", resumed, err)
	}
	// FS-09.R97: cross-backend or primer handoffs stay excluded even when
	// both directions hold receipts.
	evidence.allow(terminal.Resume, terminal.TerminalToChat)
	response, body = post(t, url+"/switch-runtime", map[string]string{"interface": "chat", "backend": "agy-refused"})
	wantTerminalRefusal(t, response, body, "same backend item")
	if current, err := srv.stateStore.ReadRunning(id); err != nil || current.Generation != resumed.Generation {
		t.Fatalf("refused cross-item switch changed the source: %+v %v", current, err)
	}
	if response, body := post(t, url+"/stop", nil); response.StatusCode != http.StatusOK {
		t.Fatalf("stop: %d %s", response.StatusCode, body)
	}
	// Without the matching receipt the chat source stays put.
	response, body = post(t, desktop.URL+"/api/sessions/"+chat.Agent.AgentID+"/switch-runtime", map[string]string{"interface": "terminal"})
	wantTerminalRefusal(t, response, body, "")
}

// AGY-TERMINAL-1: a chat source reports rollback only when the exact native
// conversation returns; a different ID is settled and the archive kept.
func TestTerminalSwitchRollbackRequiresExactChatID(t *testing.T) {
	for _, exact := range []bool{true, false} {
		name := "same native ID"
		if !exact {
			name = "replacement native ID"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", home)
			t.Setenv("XDG_DATA_HOME", home)
			t.Setenv("FAKEACP_LOAD_EMPTY", map[bool]string{true: "1", false: ""}[exact])
			srv, ts := switchTestServer(t)
			id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
			source := runningSessionID(t, srv, id)
			if _, err := srv.stateStore.DB().Exec(`CREATE TRIGGER refuse_terminal_target BEFORE INSERT ON running
				WHEN NEW.interface = 'terminal' BEGIN SELECT RAISE(FAIL, 'fixture refuses terminal running row'); END;`); err != nil {
				t.Fatal(err)
			}
			response, body := post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"interface": "terminal"})
			code := apiErrorCode(t, body)
			if exact {
				if code != runtime.CodeSwitchFailedRolledBack || runningSessionID(t, srv, id) != source {
					t.Fatalf("exact restore: %d %s", response.StatusCode, body)
				}
				return
			}
			if code != runtime.CodeSwitchFailed {
				t.Fatalf("replacement native ID reported %s: %s", code, body)
			}
			if _, err := srv.stateStore.ReadRunning(id); !errors.Is(err, state.ErrNotFound) {
				t.Fatalf("replacement conversation stayed running: %v", err)
			}
			snap, err := srv.stateStore.ReadSession(id)
			if err != nil || snap.LastSessionID != source || snap.Interface != "chat" {
				t.Fatalf("original archive not retained: %+v %v", snap, err)
			}
			if _, err := srv.stateStore.TerminalSwitch(id); !errors.Is(err, state.ErrNotFound) {
				t.Fatalf("settled switch kept its checkpoint: %v", err)
			}
			if st, err := srv.stateStore.ReadStatus(id); err != nil || !strings.Contains(st.Detail, "switch failed") {
				t.Fatalf("recovery reason missing: %+v %v", st, err)
			}
		})
	}
}

// AGY-TERMINAL-5: unpublished terminal ownership is projected with its
// reason, survives restart and is retried by Stop without a new generation.
func TestPendingTerminalCleanupIsRecoverableThroughStop(t *testing.T) {
	bin := t.TempDir()
	released := filepath.Join(t.TempDir(), "view-closable")
	script := "#!/bin/sh\ncase \"$1\" in\n" +
		"new-session) echo 'lost the tmux server' >&2; exit 1 ;;\n" +
		"kill-session) [ -f '" + released + "' ] && exit 0; echo 'tmux server busy' >&2; exit 1 ;;\n" +
		"*) exit 1 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	srv, ts := switchTestServer(t)
	// Read what the dashboard stream publishes; never force a recompute.
	recovery := func(id string) *state.TerminalRecovery {
		t.Helper()
		for _, update := range srv.eventBus.Snapshot() {
			if update.AgentID == id {
				return update.TerminalRecovery
			}
		}
		return nil
	}

	response, body := post(t, ts.URL+"/api/sessions", map[string]string{
		"role": "impl", "project": "tmpproj", "interface": "terminal", "driver": "tmux",
	})
	var failure struct {
		Error runtime.APIError `json:"error"`
	}
	if response.StatusCode != http.StatusConflict || json.Unmarshal(body, &failure) != nil {
		t.Fatalf("failed view close: %d %s", response.StatusCode, body)
	}
	id, _ := failure.Error.Details["agent_id"].(string)
	if id == "" {
		t.Fatalf("failed fresh launch named no agent: %s", body)
	}
	pending := recovery(id)
	if pending == nil || pending.Phase != "startup" || !strings.Contains(pending.Reason, "tmux") {
		t.Fatalf("pending cleanup not projected: %+v", pending)
	}
	// Restart reconciliation retains ownership while the view stays open.
	srv.execution.RecoverTerminalStarts()
	if recovery(id) == nil {
		t.Fatal("restart dropped unresolved ownership")
	}
	if response, body := post(t, ts.URL+"/api/sessions/"+id+"/stop", nil); response.StatusCode == http.StatusOK {
		t.Fatalf("Stop reported success before the view closed: %s", body)
	}
	if err := os.WriteFile(released, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if response, body := post(t, ts.URL+"/api/sessions/"+id+"/stop", nil); response.StatusCode != http.StatusOK {
		t.Fatalf("Stop repair: %d %s", response.StatusCode, body)
	}
	if _, err := srv.stateStore.ReadTerminalStart(id); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("repair left ownership: %v", err)
	}
	if _, err := srv.stateStore.ReadRunning(id); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("Stop repair opened a generation: %v", err)
	}
	if _, err := srv.stateStore.ReadAgent(id); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("repaired fresh launch kept its unpublished agent: %v", err)
	}

	// A stopped card with a pending Switch checkpoint has the same Stop.
	chat := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	if response, body := post(t, ts.URL+"/api/sessions/"+chat+"/stop", nil); response.StatusCode != http.StatusOK {
		t.Fatalf("stop: %d %s", response.StatusCode, body)
	}
	a, _ := srv.stateStore.ReadAgent(chat)
	snap, err := srv.stateStore.ReadSession(chat)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.SaveTerminalSwitch(state.TerminalSwitchCheckpoint{Source: a, Snapshot: snap, Generation: "interrupted"}); err != nil {
		t.Fatal(err)
	}
	srv.touchState(chat) // the interrupted Switch published its cutover
	if got := recovery(chat); got == nil || got.Phase != "switch" {
		t.Fatalf("pending switch recovery not projected: %+v", got)
	}
	if response, body := post(t, ts.URL+"/api/sessions/"+chat+"/resume", nil); response.StatusCode != http.StatusConflict {
		t.Fatalf("Resume crossed pending recovery: %d %s", response.StatusCode, body)
	}
	if response, body := post(t, ts.URL+"/api/sessions/"+chat+"/stop", nil); response.StatusCode != http.StatusOK {
		t.Fatalf("Stop recovery: %d %s", response.StatusCode, body)
	}
	if got := recovery(chat); got != nil {
		t.Fatalf("recovered switch still projected: %+v", got)
	}
}

// AGY-TERMINAL-2: a terminal Resume whose final applied-identity write fails
// after its running commit restores the committed archive.
func TestTerminalResumeIdentityFailureRestoresArchive(t *testing.T) {
	srv, ts := switchTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	if response, body := post(t, ts.URL+"/api/sessions/"+id+"/stop", nil); response.StatusCode != http.StatusOK {
		t.Fatalf("stop: %d %s", response.StatusCode, body)
	}
	before, err := srv.stateStore.ReadSession(id)
	if err != nil {
		t.Fatal(err)
	}
	installAppliedIdentityFailure(t, srv, "NEW.interface = 'terminal'")
	response, body := post(t, ts.URL+"/api/sessions/"+id+"/resume", map[string]string{"interface": "terminal"})
	if response.StatusCode < 400 {
		t.Fatalf("Resume succeeded despite the identity failure: %s", body)
	}
	after, err := srv.stateStore.ReadSession(id)
	if err != nil || after.Interface != before.Interface || after.TerminalDriver != before.TerminalDriver ||
		after.LastSessionID != before.LastSessionID {
		t.Fatalf("failed Resume replaced the archive: before %+v after %+v %v", before, after, err)
	}
	if a, err := srv.stateStore.ReadAgent(id); err != nil || a.Interface != "chat" {
		t.Fatalf("failed Resume changed the identity: %+v %v", a, err)
	}
}

// AGY-TERMINAL-4: a terminal-to-chat target claims native history only for
// the exact requested conversation.
func TestTerminalToChatSwitchRequiresExactTargetID(t *testing.T) {
	t.Setenv("FAKEACP_LOAD_EMPTY", "")
	srv, ts := switchTestServer(t)
	response, body := post(t, ts.URL+"/api/sessions", map[string]string{"role": "impl", "project": "tmpproj", "interface": "terminal"})
	var launched sessionResponse
	if response.StatusCode != http.StatusCreated || json.Unmarshal(body, &launched) != nil {
		t.Fatalf("terminal launch: %d %s", response.StatusCode, body)
	}
	id := launched.Agent.AgentID
	waitFor(t, func() bool { _, err := srv.stateStore.ReadRunning(id); return err == nil })
	if _, err := srv.stateStore.DB().Exec(`UPDATE running SET session_id = 'terminal-root' WHERE agent_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	response, body = post(t, ts.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"interface": "chat"})
	if response.StatusCode == http.StatusOK {
		t.Fatalf("replacement conversation reported native_resume: %s", body)
	}
	if row, err := srv.stateStore.ReadRunning(id); err == nil && (row.Interface != "terminal" || row.SessionID != "terminal-root") {
		t.Fatalf("replacement conversation stayed active: %+v", row)
	}
}

// AGY-TERMINAL-4: a Switch executes only the selection its preflight
// admitted, even when another selection gains a receipt during teardown.
func TestAntigravitySwitchBindsPreflightSelection(t *testing.T) {
	srv, desktop, chat := antigravityChatServer(t, map[string]string{}, runtime.AntigravityChatQualification{})
	id := chat.Agent.AgentID
	evidence := &serverTerminalEvidence{t: t, srv: srv}
	evidence.fingerprint = func() string {
		if _, err := srv.stateStore.ReadRunning(id); err != nil {
			return "replaced-at-teardown" // the source has stopped
		}
		return "fixture-executable"
	}
	var receipts []terminal.Receipt
	for _, fingerprint := range []string{"fixture-executable", "replaced-at-teardown"} {
		evidence.fingerprint = func() string { return fingerprint }
		sel, _ := evidence.Selection("agy-fixture", "flash", "xterm")
		receipts = append(receipts, terminal.Receipt{Selection: sel, Operation: terminal.ChatToTerminal, SafeCleanup: true, ExactSourceRestore: true})
	}
	evidence.fingerprint = func() string {
		if _, err := srv.stateStore.ReadRunning(id); err != nil {
			return "replaced-at-teardown"
		}
		return "fixture-executable"
	}
	evidence.receipts = receipts
	srv.setAntigravityTerminalEvidence(evidence)
	before, err := srv.stateStore.ReadRunning(id)
	if err != nil {
		t.Fatal(err)
	}
	response, body := post(t, desktop.URL+"/api/sessions/"+id+"/switch-runtime", map[string]string{"interface": "terminal"})
	if response.StatusCode == http.StatusOK || !strings.Contains(string(body), "changed after preflight") {
		t.Fatalf("substituted selection launched: %d %s", response.StatusCode, body)
	}
	row, err := srv.stateStore.ReadRunning(id)
	if err != nil || row.Interface != "chat" || row.SessionID != before.SessionID {
		t.Fatalf("source not restored after refused substitution: %+v %v", row, err)
	}
}
