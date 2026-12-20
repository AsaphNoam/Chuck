package terminal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	rt "github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

type startingPTY struct {
	xtermDriver
	before func(TabSpec)
	after  func()
	close  func(*Tab) error
}

func (d startingPTY) CloseTab(tab *Tab) error {
	if d.close != nil {
		return d.close(tab)
	}
	return d.xtermDriver.CloseTab(tab)
}

func (d startingPTY) StartTab(spec TabSpec) (*Tab, error) {
	if d.before != nil {
		d.before(spec)
	}
	tab, err := d.xtermDriver.StartTab(spec)
	if err == nil && d.after != nil {
		d.after()
	}
	return tab, err
}

func TestAntigravityTerminalJoinsRootAndOwnedProcessBeforePublishing(t *testing.T) {
	for _, when := range []string{"before process proof", "after process proof"} {
		t.Run(when, func(t *testing.T) {
			f := newDriverFixture(t)
			withPersistence(t, f.r, f.store)
			spec, root := antigravityTerminalFixture(t, f)
			deliverRoot := func() {
				t.Helper()
				if _, err := f.store.ReadRunning(spec.Agent.AgentID); !errors.Is(err, state.ErrNotFound) {
					t.Errorf("unconfirmed startup appeared running: %v", err)
				}
				send := func(token string, e AntigravityEvent) error {
					return f.r.ApplyAntigravityEvent(spec.Agent.AgentID, token, e)
				}
				if err := send("other-generation-token", root); !errors.Is(err, state.ErrTokenMismatch) {
					t.Errorf("wrong token reached startup: %v", err)
				}
				nested := root
				nested.ParentID = "parent"
				if err := send(spec.HookToken, nested); !errors.Is(err, state.ErrInvalidHook) {
					t.Errorf("nested startup reached root: %v", err)
				}
				wrongInputs := root
				wrongInputs.InputProof = "wrong"
				if err := send(spec.HookToken, wrongInputs); !errors.Is(err, state.ErrInvalidHook) {
					t.Errorf("wrong effective launch inputs were accepted: %v", err)
				}
				for range 2 {
					if err := send(spec.HookToken, root); err != nil {
						t.Errorf("root and its duplicate: %v", err)
					}
				}
				conflict := root
				conflict.ConversationID = "another-root"
				if err := send(spec.HookToken, conflict); !errors.Is(err, state.ErrInvalidHook) {
					t.Errorf("conflicting root replaced the candidate: %v", err)
				}
			}
			driver := startingPTY{}
			if when == "before process proof" {
				driver.before = func(TabSpec) { deliverRoot() }
			} else {
				driver.after = deliverRoot
			}
			f.r.SetDriver(driver)
			handle, err := f.r.Start(context.Background(), spec)
			if err != nil || handle.SessionID != root.ConversationID {
				t.Fatalf("root did not join owned process: %+v %v", handle, err)
			}
			row, err := f.store.ReadRunning(spec.Agent.AgentID)
			if err != nil || row.SessionID != root.ConversationID || row.HookToken != "" || row.ProcessBirth.IsZero() {
				t.Fatalf("invalid running projection: %+v %v", row, err)
			}
			testAntigravityTerminalApproval(t, f, spec, root)
			if err := f.r.Stop(context.Background(), spec.Agent.AgentID); err != nil {
				t.Fatal(err)
			}
			if snap, err := f.store.ReadSession(spec.Agent.AgentID); err != nil || snap.LastSessionID != root.ConversationID || snap.TerminalDriver != "xterm" {
				t.Fatalf("Stop did not preserve the qualified native archive: %+v %v", snap, err)
			}
			if err := f.r.ApplyAntigravityEvent(spec.Agent.AgentID, spec.HookToken, root); !errors.Is(err, state.ErrTokenMismatch) {
				t.Fatalf("retired callback was accepted: %v", err)
			}
		})
	}
}

// fixtureEvidence is a synthetic host evidence source. Tests change its
// receipts or selection between admission and execution.
type fixtureEvidence struct {
	mu        sync.Mutex
	selection Selection // the xterm selection; Driver is substituted per request
	receipts  []Receipt
	command   []string
	env       []string
	root      AntigravityEvent
}

func (e *fixtureEvidence) Selection(item, model, driver string) (Selection, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if item != e.selection.BackendID || model != e.selection.Model {
		return Selection{}, false
	}
	sel := e.selection
	sel.Driver, sel.DriverIdentity = driver, driver+"-fixture"
	return sel, true
}

func (e *fixtureEvidence) Receipts() []Receipt {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]Receipt(nil), e.receipts...)
}

func (e *fixtureEvidence) setReceipts(r ...Receipt) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.receipts = r
}

func (e *fixtureEvidence) setCommand(argv ...string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.command = argv
}

func (e *fixtureEvidence) Carrier(spec rt.LaunchSpec, saved string, sel Selection, op Operation) (AntigravityCarrier, error) {
	e.mu.Lock()
	command, env, root := append([]string(nil), e.command...), e.env, e.root
	e.mu.Unlock()
	return AntigravityCarrier{
		Tab: TabSpec{Command: command, Cwd: spec.Cwd, Env: append(env, "HOME="+filepath.Join(spec.Cwd, "empty"))},
		ObserveSelection: func() Selection {
			current, _ := e.Selection(sel.BackendID, sel.Model, sel.Driver)
			return current
		},
		VerifyRoot: func(ev AntigravityEvent) bool {
			return ev.RootProof == root.RootProof && ev.InputProof == root.InputProof && ev.ConversationID == root.ConversationID
		},
	}, nil
}

// receipt covers one operation on the xterm selection.
func (e *fixtureEvidence) receipt(op Operation) Receipt {
	sel, _ := e.Selection(e.selection.BackendID, e.selection.Model, "xterm")
	return Receipt{Selection: sel, Operation: op, SafeCleanup: true, ExactSourceRestore: op == ChatToTerminal}
}

// admit stamps the spec the way the server's lifecycle claim does.
func admitTerminal(spec *rt.LaunchSpec, e AntigravityEvidence, op Operation) {
	_, sel := Eligibility(e, spec.Agent.Backend, spec.Agent.Model, effectiveDriver(spec.Driver), op)
	spec.TerminalOperation, spec.TerminalAdmission = string(op), AdmissionKey(op, sel)
}

func effectiveDriver(d string) string {
	if d == "" {
		return "xterm"
	}
	return d
}

func antigravityTerminalFixture(t *testing.T, f *driverFixture) (rt.LaunchSpec, AntigravityEvent) {
	spec, root, _ := antigravityTerminalEvidence(t, f)
	return spec, root
}

func antigravityTerminalEvidence(t *testing.T, f *driverFixture) (rt.LaunchSpec, AntigravityEvent, *fixtureEvidence) {
	t.Helper()
	a := state.Agent{AgentID: "a_qualified", Name: "Fixture", Project: "p", Role: "dev", Backend: "agy",
		Model: "flash", Interface: "terminal", CreatedAt: time.Now().UTC()}
	if err := f.store.WriteAgent(a); err != nil {
		t.Fatal(err)
	}
	spec := rt.LaunchSpec{Agent: a, BackendType: "antigravity-acp", Generation: "terminal-fixture",
		HookToken: "scoped-fixture-token", Cwd: t.TempDir(), Driver: "xterm", ModelID: "flash"}
	root := AntigravityEvent{Kind: "root_started", Generation: spec.Generation,
		ConversationID: "fixture-root", RootProof: "verified-root-association", InputProof: "cwd-model-persona-and-roots"}
	e := &fixtureEvidence{
		selection: Selection{
			BackendID: a.Backend, Executable: "/bin/sh", Fingerprint: "fixture-executable", Version: "fixture-v1",
			Source: "installed", Platform: "fixture", Model: a.Model, LaunchContract: root.InputProof,
			AuthContract: "provider-owned", HistoryContract: "fixture-root", DriverContract: "owned fixture",
		},
		command: []string{"/bin/sh", "-c", "exec /bin/cat"},
		root:    root,
	}
	e.setReceipts(e.receipt(Launch), e.receipt(Resume), e.receipt(ChatToTerminal))
	f.r.SetAntigravityEvidence(e)
	admitTerminal(&spec, e, Launch)
	return spec, root, e
}

func testAntigravityTerminalApproval(t *testing.T, f *driverFixture, spec rt.LaunchSpec, root AntigravityEvent) {
	t.Helper()
	ev := AntigravityEvent{Generation: spec.Generation, ConversationID: root.ConversationID, RootProof: root.RootProof, TurnID: "one", TurnNumber: 1}
	send := func(kind string, seq uint64, approval, want string) {
		t.Helper()
		ev.Kind, ev.Sequence, ev.ApprovalID = kind, seq, approval
		if err := f.r.ApplyAntigravityEvent(spec.Agent.AgentID, spec.HookToken, ev); err != nil {
			t.Fatal(err)
		}
		if status, _ := f.store.ReadStatus(spec.Agent.AgentID); status.State != want {
			t.Fatalf("after %s: state %q, want %q", kind, status.State, want)
		}
	}
	send("prompt_accepted", 1, "", "busy")
	spent, breached, err := f.store.ConsumeTurnBudget(spec.Agent.AgentID, 1, 0, 5)
	if err != nil || breached || spent.Inbound != 1 {
		t.Fatalf("fixture budget charge: %+v %v", spent, err)
	}
	send("approval_waiting", 2, "approval", "waiting_input")
	send("PreInvocation", 3, "", "waiting_input")
	send("PreInvocation", 4, "", "waiting_input")
	send("prompt_accepted", 1, "", "waiting_input")
	send("approval_resolved", 5, "approval", "busy")
	send("turn_completed", 6, "", "idle")
	if current, err := f.store.CurrentTurnBudget(spec.Agent.AgentID, 5); err != nil ||
		current.TurnID != spent.TurnID || current.Inbound != spent.Inbound {
		t.Fatalf("duplicate/invocation/approval evidence reset the prompt budget: %+v %v", current, err)
	}
	ev.Kind, ev.Sequence = "prompt_accepted", 7
	if err := f.r.ApplyAntigravityEvent(spec.Agent.AgentID, spec.HookToken, ev); !errors.Is(err, state.ErrInvalidHook) {
		t.Fatalf("settled prompt reopened the turn: %v", err)
	}
}

func TestAntigravityTerminalBindingFailureDoesNotExecProvider(t *testing.T) {
	f := newDriverFixture(t)
	spec, _, evidence := antigravityTerminalEvidence(t, f)
	marker := filepath.Join(spec.Cwd, "provider-ran")
	evidence.setCommand("/bin/sh", "-c", `printf ran > "$1"; exec /bin/cat`, "fixture", marker)
	if _, err := f.store.DB().Exec(`
CREATE TRIGGER refuse_terminal_binding BEFORE UPDATE ON terminal_starts WHEN NEW.pid > 0
BEGIN SELECT RAISE(FAIL, 'injected binding failure'); END;`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.Start(context.Background(), spec); err == nil {
		t.Fatal("failed ownership write admitted the provider")
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("provider executed before binding: %v", err)
	}
	if _, err := f.store.ReadTerminalStart(spec.Agent.AgentID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("failed binding did not clean its reservation: %v", err)
	}
}

func TestAntigravityTerminalRunningWriteFailureRetainsRecoverableView(t *testing.T) {
	f := newDriverFixture(t)
	spec, root := antigravityTerminalFixture(t, f)
	withPersistence(t, f.r, f.store)
	if _, err := f.store.DB().Exec(`
CREATE TRIGGER refuse_terminal_running BEFORE INSERT ON running
BEGIN SELECT RAISE(FAIL, 'injected running failure'); END;`); err != nil {
		t.Fatal(err)
	}
	driver := &closeObservingDriver{attempted: make(chan struct{}, 1)}
	driver.fail.Store(true)
	f.r.SetDriver(startingPTY{
		close: driver.CloseTab,
		after: func() {
			if err := f.r.ApplyAntigravityEvent(spec.Agent.AgentID, spec.HookToken, root); err != nil {
				t.Error(err)
			}
		},
	})
	if _, err := f.r.Start(context.Background(), spec); !errors.Is(err, rt.ErrTerminalCleanupPending) {
		t.Fatalf("failed running write lost unresolved cleanup: %v", err)
	}
	start, err := f.store.ReadTerminalStart(spec.Agent.AgentID)
	if err != nil || start.PID <= 0 || start.ProcessBirth.IsZero() || start.Generation != spec.Generation {
		t.Fatalf("missing durable cleanup binding: %+v %v", start, err)
	}
	if err := f.r.ApplyAntigravityEvent(spec.Agent.AgentID, spec.HookToken, root); !errors.Is(err, state.ErrTokenMismatch) {
		t.Fatalf("failed start accepted retired authority: %v", err)
	}
	if _, err := f.r.Start(context.Background(), spec); !errors.Is(err, rt.ErrTerminalCleanupPending) {
		t.Fatalf("retry crossed pending cleanup: %v", err)
	}
	restarted := New(f.store)
	if err := restarted.Stop(context.Background(), spec.Agent.AgentID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.ReadTerminalStart(spec.Agent.AgentID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("reconciliation left terminal ownership: %v", err)
	}
}

func TestAntigravityTerminalResumeRefusesMismatchedRoot(t *testing.T) {
	f := newDriverFixture(t)
	spec, root := antigravityTerminalFixture(t, f)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.r.SetDriver(startingPTY{after: func() {
		if err := f.r.ApplyAntigravityEvent(spec.Agent.AgentID, spec.HookToken, root); !errors.Is(err, state.ErrInvalidHook) {
			t.Errorf("wrong native Resume identity: %v", err)
		}
		cancel()
	}})
	admitTerminal(&spec, f.r.antigravityEvidence, Resume)
	if _, err := f.r.Resume(ctx, spec, "saved-root"); err == nil {
		t.Fatal("Resume succeeded using a different conversation")
	}
	if _, err := f.store.ReadTerminalStart(spec.Agent.AgentID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("failed Resume left a startup reservation: %v", err)
	}
	if _, err := f.store.ReadRunning(spec.Agent.AgentID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("failed Resume published running ownership: %v", err)
	}
}
