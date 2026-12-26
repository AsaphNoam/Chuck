package terminal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"
	"time"

	rt "github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/strutil"
	"github.com/creack/pty"
)

// defaultInitialIdleDelay is the §3.1 step-7 race guard: the runtime writes the
// initial idle status only if a SessionStart hook hasn't already produced one.
const defaultInitialIdleDelay = 500 * time.Millisecond

// Runtime is the terminal runtime.Runtime (§3): it launches the CLI under a
// TerminalDriver and lets hooks drive status (§3.3). It writes no status during
// a turn — only the initial idle (race-guarded) and a terminal done on Stop.
type Runtime struct {
	store  *state.Store
	driver TerminalDriver // explicit override (SetDriver/tests); nil → resolve per-spec.Driver

	command string   // launch binary OVERRIDE (tests); empty → interactiveBinary()
	cmdArgs []string // override args

	initialIdleDelay time.Duration

	mu                  sync.Mutex
	agents              map[string]*termAgent
	touch               func(string)
	onExit              func(string, string)
	antigravityEvidence AntigravityEvidence
	antigravityBindings map[string]*antigravityBinding

	// Persistence (mirrors the chat runtime): opening a per-agent transcript and
	// upserting the sessions row on Start/Resume makes a terminal-origin agent a
	// first-class citizen of the archive/resume contracts (Finding 7). Nil until
	// SetPersistence wires them (tests without persistence leave them unset).
	transcriptHome string
	openTranscript rt.TranscriptOpener
	indexer        rt.PersistenceIndexer
	// journals is the Registry's shared conversation journal set (TS-01.R39).
	journals *rt.Journals
}

// termAgent is the live state for one terminal agent.
type termAgent struct {
	agentID    string
	generation string
	tab        *Tab
	driver     TerminalDriver // the driver that launched this tab; WriteText/CloseTab dispatch here
	hub        *rt.Hub
	ptyHub     *ptyHub // per-agent PTY broadcast hub (nil for non-PTY drivers, e.g. tmux)

	mu         sync.Mutex
	stopped    bool          // teardown claimed by a successful Stop or a confirmed exit
	retiring   bool          // hooks and viewer admission end before cleanup
	viewClosed bool          // a later retry need only settle storage
	done       chan struct{} // closed at teardown; ends the exit poll
}

func newTermAgent(spec rt.LaunchSpec, tab *Tab, drv TerminalDriver) *termAgent {
	return &termAgent{agentID: spec.Agent.AgentID, generation: spec.Generation, tab: tab, driver: drv,
		hub: rt.NewHub(), done: make(chan struct{})}
}

// startPTYHub creates the per-agent PTY broadcast hub over the tab's master and
// starts its always-on reader. No-op for drivers without a server-side PTY
// (tmux), where the user attaches directly and there is no master to drain.
func (a *termAgent) startPTYHub() {
	if a.tab == nil || a.tab.ptmx == nil {
		return
	}
	master := a.tab.ptmx
	a.ptyHub = newPTYHub(master, func(rows, cols uint16) error {
		return pty.Setsize(master, &pty.Winsize{Rows: rows, Cols: cols})
	})
}

// closePTYHub stops the always-on PTY reader and closes every subscriber (and the
// master). No-op for non-PTY drivers. Safe to call multiple times.
func (a *termAgent) closePTYHub() {
	if a.ptyHub != nil {
		a.ptyHub.Close()
	}
}

func (a *termAgent) isStopped() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stopped || a.retiring
}

// New builds the terminal runtime bound to the state store. It resolves the
// per-launch driver from spec.Driver (defaulting to the cross-platform xterm/PTY
// driver) unless an explicit override is installed via SetDriver.
func New(s *state.Store) *Runtime {
	return &Runtime{
		store:               s,
		initialIdleDelay:    defaultInitialIdleDelay,
		agents:              map[string]*termAgent{},
		antigravityBindings: map[string]*antigravityBinding{},
		journals:            rt.NewJournals(nil),
	}
}

// SetDriver installs an explicit driver override used for EVERY launch regardless
// of spec.Driver (a fake in tests, or forcing tmux). Leave it unset in production
// so each launch resolves its driver from spec.Driver via driverFor.
func (r *Runtime) SetDriver(d TerminalDriver) { r.driver = d }

// driverFor resolves the TerminalDriver for a launch: the explicit SetDriver
// override wins; otherwise dispatch by name. The server validates availability
// against the capability probe (§3.5) before launch, so an unavailable optional
// driver never reaches here — an unknown name is a programming error, surfaced as
// a launch failure rather than a silent xterm fallback.
func (r *Runtime) driverFor(name string) (TerminalDriver, error) {
	if r.driver != nil {
		return r.driver, nil
	}
	switch name {
	case "", "xterm":
		return xtermDriver{}, nil
	case "tmux":
		return tmuxDriver{}, nil
	case "iterm2":
		return iterm2Driver{}, nil
	default:
		return nil, fmt.Errorf("terminal: unknown driver %q", name)
	}
}

// SetCommand overrides the launch binary + args (tests point at a harmless
// process; production resolves the interactive CLI per backend).
func (r *Runtime) SetCommand(bin string, args ...string) {
	r.command = bin
	r.cmdArgs = args
}

// SetInitialIdleDelay tunes the §3.1 race-guard window (tests shorten it).
func (r *Runtime) SetInitialIdleDelay(d time.Duration) { r.initialIdleDelay = d }

// SetStateTouch wires runtime state writes to the dashboard state manager.
func (r *Runtime) SetStateTouch(touch func(string)) { r.touch = touch }

// SetOnExit lets the Registry drop ownership when a terminal agent's process
// disappears outside a Stop (crash teardown), mirroring the chat runtime.
func (r *Runtime) SetOnExit(fn func(string, string)) { r.onExit = fn }

// SetPersistence enables durable transcript writes and sessions-row indexing for
// terminal agents, wired identically to the chat runtime (server layer). Without
// it a terminal agent produces no sessions row and is invisible to the archive /
// unresumable (Finding 7).
func (r *Runtime) SetPersistence(home string, open rt.TranscriptOpener, ix rt.PersistenceIndexer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.transcriptHome = home
	r.openTranscript = open
	r.indexer = ix
}

// openPersistence opens the per-agent transcript and upserts the sessions row
// (interface-agnostic, driven off the launch spec). No-op when persistence is
// unwired. Mirrors ChatRuntime.openPersistence.
func (r *Runtime) openPersistence(a *termAgent, spec rt.LaunchSpec, sessionID string) error {
	r.mu.Lock()
	home := r.transcriptHome
	open := r.openTranscript
	ix := r.indexer
	journals := r.journals
	r.mu.Unlock()
	if home == "" || open == nil || ix == nil {
		return nil
	}
	meta := rt.NewSessionMeta(spec, sessionID)
	meta.TerminalDriver = a.tab.Driver
	// A terminal runtime appends nothing after its session record, so it holds
	// no writer: later notices for this conversation commit through the shared
	// journal like any inactive append (TS-01.R39).
	if err := journals.Record(spec.Agent.AgentID, func() (rt.TranscriptWriter, error) {
		return open(home, spec.Agent.AgentID, &meta)
	}, ix); err != nil {
		return fmt.Errorf("terminal: open transcript: %w", err)
	}
	if err := ix.UpsertSessionMeta(spec.Agent.AgentID, meta); err != nil {
		return fmt.Errorf("terminal: index session meta: %w", err)
	}
	return nil
}

// SetJournals shares the Registry's conversation journal set.
func (r *Runtime) SetJournals(j *rt.Journals) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.journals = j
}

// exitPollInterval bounds exit detection for drivers without a waitable child
// (tmux/iTerm2) (TS-01.R41).
var exitPollInterval = time.Second

// classifyProcess is rt.ClassifyProcess; tests substitute a transient
// unreadable birth.
var classifyProcess = rt.ClassifyProcess

// reaped reports that the xterm child has been reaped; its PID may then name
// another process.
func (t *Tab) reaped() bool {
	if t.exited == nil {
		return false
	}
	select {
	case <-t.exited:
		return true
	default:
		return false
	}
}

// owned re-proves the tab's group leader immediately before a signal: an
// unreaped child or external view with its exact recorded birth (FS-01.R54).
func (t *Tab) owned() bool {
	return t.PGID > 0 && !t.reaped() && classifyProcess(t.PGID, t.Birth) == rt.ProcessOwned
}

// startOwnedTab starts the driver view and refuses a result without a
// provable dedicated process group, closing only that view (FS-07.R25). A
// waitable xterm child is ours until reaped; an external view must still be
// the proved leader.
func startOwnedTab(drv TerminalDriver, spec TabSpec) (*Tab, error) {
	tab, err := drv.StartTab(spec)
	if err != nil {
		return tab, err
	}
	if tab == nil || tab.Driver != drv.Name() || tab.Birth.IsZero() || !tab.owned() {
		return tab, rt.ErrTerminalUnavailable
	}
	return tab, nil
}

// exitSignal closes when the agent's process has confirmably exited: the
// xterm child's reap, or a bounded identity poll for an external view. An
// unverifiable birth is not an exit; the view stays owned and its control
// refuses until proof recovers or exit is confirmed (FS-01.R54). The poll
// ends at teardown so no watcher outlives Stop.
func (a *termAgent) exitSignal() <-chan struct{} {
	if a.tab.exited != nil {
		return a.tab.exited
	}
	ch := make(chan struct{})
	interval := exitPollInterval
	classify := classifyProcess
	go func() {
		tick := time.NewTicker(interval)
		defer tick.Stop()
		for {
			select {
			case <-a.done:
				return
			case <-tick.C:
				if classify(a.tab.PGID, a.tab.Birth) == rt.ProcessExited {
					close(ch)
					return
				}
			}
		}
	}()
	return ch
}

// Start launches the CLI under the driver, records the running row (tty, driver,
// driver_ids), and schedules the race-guarded initial idle (§3.1).
func (r *Runtime) Start(ctx context.Context, spec rt.LaunchSpec) (*rt.Handle, error) {
	return r.start(ctx, spec, "")
}

// Resume reopens the exact native conversation on the selected driver.
func (r *Runtime) Resume(ctx context.Context, spec rt.LaunchSpec, sessionID string) (*rt.Handle, error) {
	if sessionID == "" {
		return nil, rt.ErrNativeIdentityMissing
	}
	if spec.BackendType == "codex-acp" {
		if err := rt.CheckQuestionNativeReuse(r.store, sessionID); err != nil {
			return nil, err
		}
	}
	return r.start(ctx, spec, sessionID)
}

func (r *Runtime) start(ctx context.Context, spec rt.LaunchSpec, sessionID string) (*rt.Handle, error) {
	id := spec.Agent.AgentID
	drv, err := r.driverFor(spec.Driver)
	if err != nil {
		return nil, err
	}
	if _, err := r.store.ReadTerminalStart(id); !errors.Is(err, state.ErrNotFound) {
		return nil, rt.ErrTerminalCleanupPending
	}
	var input TabSpec
	var b *antigravityBinding
	if spec.BackendType == "antigravity-acp" {
		profile, err := r.resolveAntigravityProfile(spec, sessionID, drv.Name())
		if err != nil {
			return nil, err
		}
		input = profile.tab
		if len(input.Command) == 0 || input.Command[0] != profile.selection.Executable || input.Cwd != spec.Cwd ||
			(spec.ProviderExecutable != "" && spec.ProviderExecutable != profile.selection.Executable) ||
			(spec.ProviderSource != "" && spec.ProviderSource != profile.selection.Source) {
			return nil, rt.ErrTerminalUnavailable
		}
		if spec.ProviderSource == "bundled" && spec.AntigravityBundleDigest == "" {
			return nil, rt.ErrTerminalUnavailable
		}
		input.AntigravityBundleDigest = spec.AntigravityBundleDigest
		input.AntigravitySource, input.AntigravityIdentity = spec.ProviderSource, spec.AntigravityExecutionIdentity
		b, err = r.reserveAntigravityBinding(spec, sessionID, profile)
		if err != nil {
			return nil, err
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, b.deadline)
		defer cancel()
		input.Handle = machineHandle(id, spec.Generation)
	} else {
		input = r.tabSpec(spec, sessionID != "", sessionID)
	}
	input.Cwd, err = spec.VerifiedStartCwd()
	if err != nil {
		r.retireAntigravityBinding(id, spec.Generation)
		return nil, err
	}

	// A Resume keeps the committed archive authoritative until its running
	// row commits; the reservation carries it through failure and restart.
	var prior *state.TerminalStartPrior
	if sessionID != "" {
		var err error
		if prior, err = r.committedArchive(spec.Agent); err != nil {
			r.retireAntigravityBinding(id, spec.Generation)
			return nil, err
		}
	}
	if err := r.store.ReserveTerminalStart(id, spec.Generation, drv.Name(), input.Handle, sessionID == "", prior); err != nil {
		r.retireAntigravityBinding(id, spec.Generation)
		return nil, fmt.Errorf("%w: could not reserve terminal start", rt.ErrTerminalCleanupPending)
	}
	// Every xterm child waits in the owned bootstrap until its process and
	// view are durably bound, so a refused write or lost host never runs it.
	input.Gate = true
	input.View = func(tab *Tab) error {
		return r.store.BindTerminalStart(terminalRow(spec, tab, ""))
	}
	input.Bind = func(tab *Tab) error {
		if b != nil && !b.profile.eligible() {
			return rt.ErrTerminalUnavailable
		}
		if err := r.store.BindTerminalStart(terminalRow(spec, tab, "")); err != nil {
			return err
		}
		return ctx.Err()
	}

	tab, err := startOwnedTab(drv, input)
	var a *termAgent
	persisted := false // candidate metadata reached the archive
	if tab != nil {
		a = newTermAgent(spec, tab, drv)
	}
	fail := func(cause error) (*rt.Handle, error) {
		r.retireAntigravityBinding(id, spec.Generation)
		var cleanup error
		if persisted {
			// The committed archive is authoritative again before any view
			// cleanup, which may remain pending.
			cleanup = r.restoreArchive(id, prior)
		}
		if cleanup == nil && a != nil {
			cleanup = r.closeOwned(a)
		}
		if cleanup == nil && a == nil && errors.Is(cause, errViewUncertain) {
			cleanup = r.stopPending(id)
		} else if cleanup == nil {
			cleanup = r.releaseStart(id, spec.Generation)
		}
		if cleanup != nil {
			_ = r.store.MarkTerminalStartPending(id, spec.Generation, cleanupReason(cause, cleanup))
			return nil, fmt.Errorf("%w: %v: %v", rt.ErrTerminalCleanupPending, cause, cleanup)
		}
		return nil, cause
	}
	if err != nil {
		return fail(err)
	}

	// Keep output draining while the provider proves its effective launch.
	a.startPTYHub()
	if b != nil {
		select {
		case <-ctx.Done():
			return fail(fmt.Errorf("terminal: wait for root and launch input proof: %w", ctx.Err()))
		case <-b.ready:
		}
		if ctx.Err() != nil || !tab.owned() || !b.profile.eligible() {
			return fail(rt.ErrTerminalUnavailable)
		}
		b.mu.Lock()
		sessionID = b.candidate.ConversationID
		b.mu.Unlock()
	}

	persisted = true
	if err := r.openPersistence(a, spec, sessionID); err != nil {
		return fail(err)
	}
	row := terminalRow(spec, tab, sessionID)
	if b != nil {
		// Generic lifecycle hooks cannot overwrite provider-proved identity.
		row.HookToken = ""
	}
	if err := r.store.CommitTerminalStart(row, b != nil); err != nil {
		return fail(fmt.Errorf("terminal: write running: %w", err))
	}
	if b != nil {
		b.mu.Lock()
		b.session = sessionID
		b.mu.Unlock()
	}

	r.mu.Lock()
	r.agents[a.agentID] = a
	r.mu.Unlock()
	r.startWatcher(a)
	if b == nil {
		r.scheduleInitialIdle(a)
	} else {
		r.touchState(a.agentID)
	}
	return &rt.Handle{AgentID: a.agentID, Pid: tab.PGID, SessionID: sessionID}, nil
}

func terminalRow(spec rt.LaunchSpec, tab *Tab, sessionID string) state.RunningEntry {
	return state.RunningEntry{
		AgentID: spec.Agent.AgentID, PID: tab.PGID, ProcessBirth: tab.Birth, SessionID: sessionID,
		CheckoutPath: spec.CheckoutPath, CheckoutIdentity: spec.CheckoutIdentity,
		Interface: "terminal", TTY: tab.TTY, Driver: tab.Driver, DriverIDs: tab.IDs,
		HookToken: spec.HookToken, StartedAt: time.Now().UTC(), Generation: spec.Generation,
	}
}

// SendPrompt delivers a prompt over the driver's WriteText path; status flows
// from hooks, so the runtime writes no status here (§3.1, §3.3).
func (r *Runtime) SendPrompt(ctx context.Context, agentID, text string) error {
	a, err := r.lookup(agentID)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.retiring || a.stopped {
		return rt.ErrNoHandle
	}
	return a.driver.WriteText(a.tab, text)
}

// Cancel sends SIGINT to the agent's process group (§3.1). Reports interrupted
// = true when there is a process to signal (terminal has no turn tracking).
func (r *Runtime) Cancel(ctx context.Context, agentID string) (bool, error) {
	a, err := r.lookup(agentID)
	if err != nil {
		return false, err
	}
	// A reaped child's or external view's PID may name another process:
	// re-prove it immediately before signaling.
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.retiring || a.stopped || !a.tab.owned() {
		return false, nil
	}
	_ = syscall.Kill(-a.tab.PGID, syscall.SIGINT)
	return true, nil
}

// CancelGuarded is unavailable for terminal agents because the terminal driver
// has no turn identity to verify. Task-owned cancellation must therefore be a
// no-op rather than risk signalling a later command.
func (r *Runtime) CancelGuarded(ctx context.Context, agentID, expectedGeneration, expectedTurn string) (bool, error) {
	return false, nil
}

// Stop terminates the process group, closes the emulator tab, removes the
// running row, and sets the status row to done (kept for the archive/UI). The
// liveness watcher defers to an in-progress Stop (§3.1). When the group cannot
// be proved, Stop refuses and leaves the agent, view and row owned so a later
// Stop can retry (FS-01.R54).
func (r *Runtime) Stop(ctx context.Context, agentID string) error {
	a, err := r.lookup(agentID)
	if err != nil {
		return r.stopRecorded(agentID)
	}
	_, err = r.retire(a, "")
	return err
}

func (r *Runtime) retire(a *termAgent, detail string) (bool, error) {
	a.mu.Lock()
	if a.stopped {
		a.mu.Unlock()
		return false, nil
	}
	err := r.cleanup(a, detail)
	if err == nil {
		a.stopped = true
	}
	a.mu.Unlock()
	if err != nil {
		return false, err
	}
	close(a.done)
	a.hub.Close()
	r.removeAgent(a.agentID)
	r.touchState(a.agentID)
	return true, nil
}

// stopRecorded recovers a view after restart without adopting its process.
func (r *Runtime) stopRecorded(agentID string) error {
	row, err := r.store.ReadRunning(agentID)
	if errors.Is(err, state.ErrNotFound) {
		return r.stopPending(agentID)
	}
	if err != nil {
		return err
	}
	if row.Interface != "terminal" {
		return rt.ErrNoHandle
	}
	driver, err := r.driverFor(row.Driver)
	if err != nil {
		return err
	}
	tab := recordedTab(row, driver)
	if err := r.cleanup(&termAgent{agentID: agentID, generation: row.Generation, driver: driver, tab: tab}, ""); err != nil {
		return err
	}
	r.touchState(agentID)
	return nil
}

func recordedTab(row state.RunningEntry, driver TerminalDriver) *Tab {
	return &Tab{
		Driver: driver.Name(), PGID: row.PID, Birth: row.ProcessBirth,
		tmuxName: row.DriverIDs["tmux_session"], itermWindowID: row.DriverIDs["iterm_window"],
		itermSessionID: row.DriverIDs["iterm_session"],
	}
}

func (r *Runtime) stopPending(agentID string) error {
	start, err := r.store.ReadTerminalStart(agentID)
	if errors.Is(err, state.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	r.retireAntigravityBinding(agentID, start.Generation)
	drv, err := r.driverFor(start.Driver)
	if err != nil {
		return err
	}
	tab := recordedTab(start.RunningEntry, drv)
	if tab.Driver == "tmux" && tab.tmuxName == "" {
		tab.tmuxName = (TabSpec{Handle: start.Handle}).tmuxSession()
	}
	pending := func(err error) error {
		_ = r.store.MarkTerminalStartPending(agentID, start.Generation, cleanupReason(nil, err))
		r.touchState(agentID)
		return err
	}
	defer r.touchState(agentID)
	if err := r.restoreArchive(agentID, start.Prior); err != nil {
		return pending(err)
	}
	if recovery, ok := drv.(interface{ CloseReserved(string) error }); ok && tab.itermWindowID == "" && tab.PGID == 0 {
		if err := recovery.CloseReserved(start.Handle); err != nil {
			return pending(rt.ErrTerminalCleanupPending)
		}
	} else if err := r.closeOwned(&termAgent{agentID: agentID, generation: start.Generation, driver: drv, tab: tab}); err != nil {
		return pending(err)
	}
	if err := r.releaseStart(agentID, start.Generation); err != nil {
		return pending(err)
	}
	return nil
}

// restoreArchive makes the committed archive a failed Resume started from
// the newest session record again, in the index and on reindex. A failure
// keeps the reservation, so Stop and restart recovery retry it.
func (r *Runtime) restoreArchive(agentID string, prior *state.TerminalStartPrior) error {
	if prior == nil {
		return nil
	}
	r.mu.Lock()
	home, open, ix, journals := r.transcriptHome, r.openTranscript, r.indexer, r.journals
	r.mu.Unlock()
	if home == "" || open == nil || ix == nil {
		return nil
	}
	meta := rt.RestoredSessionMeta(prior.Agent, prior.Snapshot)
	// The index is restored first, so the visible archive is the committed
	// one even when the transcript record must be retried by Stop or restart.
	if err := ix.UpsertSessionMeta(agentID, meta); err != nil {
		return fmt.Errorf("%w: restore the committed archive: %v", rt.ErrTerminalCleanupPending, err)
	}
	if err := journals.Record(agentID, func() (rt.TranscriptWriter, error) {
		return open(home, agentID, &meta)
	}, ix); err != nil {
		return fmt.Errorf("%w: record the restored archive: %v", rt.ErrTerminalCleanupPending, err)
	}
	if err := ix.UpsertSessionMeta(agentID, meta); err != nil {
		return fmt.Errorf("%w: restore the committed archive: %v", rt.ErrTerminalCleanupPending, err)
	}
	return nil
}

// releaseStart releases a reservation whose view and archive are settled.
func (r *Runtime) releaseStart(agentID, generation string) error {
	if err := r.store.DeleteTerminalStart(agentID, generation); err != nil {
		return fmt.Errorf("%w: release terminal start: %v", rt.ErrTerminalCleanupPending, err)
	}
	return nil
}

// committedArchive freezes the stopped conversation's identity and snapshot
// before a Resume can write candidate metadata.
func (r *Runtime) committedArchive(agent state.Agent) (*state.TerminalStartPrior, error) {
	snap, err := r.store.ReadSession(agent.AgentID)
	if errors.Is(err, state.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("terminal: read committed archive: %w", err)
	}
	if committed, err := r.store.ReadAgent(agent.AgentID); err == nil {
		agent = committed
	} else if !errors.Is(err, state.ErrNotFound) {
		return nil, fmt.Errorf("terminal: read committed identity: %w", err)
	}
	return &state.TerminalStartPrior{Agent: agent, Snapshot: snap}, nil
}

// cleanupReason is the bounded operator-facing reason cleanup remains owed.
func cleanupReason(cause, cleanup error) string {
	reason := "Terminal cleanup is pending"
	if cleanup != nil {
		reason += ": " + cleanup.Error()
	}
	if cause != nil {
		reason += " (after " + cause.Error() + ")"
	}
	return strutil.ClipRunes(reason, 512)
}

func (r *Runtime) cleanup(a *termAgent, detail string) error {
	row, err := r.store.ReadRunning(a.agentID)
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return fmt.Errorf("%w: read running ownership: %v", rt.ErrTerminalCleanupPending, err)
	}
	if err == nil && row.Generation != a.generation {
		return fmt.Errorf("%w: running generation changed", rt.ErrTerminalCleanupPending)
	}
	var stopErr error
	if !a.viewClosed {
		stopErr = r.terminate(a)
		if rt.ProcessStopRefused(stopErr) {
			if !a.retiring {
				return stopErr
			}
			return fmt.Errorf("%w: %v", rt.ErrTerminalCleanupPending, stopErr)
		}
	}
	a.retiring = true
	r.retireAntigravityBinding(a.agentID, a.generation)
	if err := r.store.RetireRunningHooks(a.agentID, a.generation); err != nil {
		return fmt.Errorf("%w: revoke terminal hooks: %v", rt.ErrTerminalCleanupPending, err)
	}
	if stopErr != nil {
		return stopErr
	}
	if err := r.closeView(a); err != nil {
		return err
	}
	if err := rt.SettleStoppedRow(r.store, state.RunningEntry{AgentID: a.agentID, Generation: a.generation}, detail); err != nil {
		return fmt.Errorf("%w: settle stopped terminal: %v", rt.ErrTerminalCleanupPending, err)
	}
	return nil
}

func (r *Runtime) closeOwned(a *termAgent) error {
	if a.viewClosed {
		return nil
	}
	if err := r.terminate(a); err != nil {
		return err
	}
	return r.closeView(a)
}

func (r *Runtime) closeView(a *termAgent) error {
	if a.viewClosed {
		return nil
	}
	a.closePTYHub()
	if err := a.driver.CloseTab(a.tab); err != nil {
		return fmt.Errorf("%w: could not close the owned %s view", rt.ErrTerminalCleanupPending, a.tab.Driver)
	}
	a.viewClosed = true
	return nil
}

// StartActivation intentionally rejects terminal agents. They remain excluded
// from mailbox delivery until they have a verified MCP pull path.
func (r *Runtime) StartActivation(context.Context, string, string, func(string) error) (bool, error) {
	return false, fmt.Errorf("%w: terminal activation", rt.ErrNotImplemented)
}

// Permission has no terminal analogue: an approval prompt surfaces as
// waiting_input (via hooks) and the user answers it in the terminal itself, so
// there is no ACP channel to relay a decision over.
func (r *Runtime) Permission(ctx context.Context, agentID, toolCallID, decision string) error {
	return fmt.Errorf("%w: terminal permission relay", rt.ErrNotImplemented)
}

// Subscribe returns the agent's event hub. Terminal content flows over the PTY
// WebSocket, not as normalized events, so the hub stays empty until Stop closes
// it; subscribers simply observe the close.
func (r *Runtime) Subscribe(agentID string) (<-chan rt.Event, func(), error) {
	a, err := r.lookup(agentID)
	if err != nil {
		return nil, nil, err
	}
	ch, cancel := a.hub.Subscribe()
	return ch, cancel, nil
}

// Bridge returns a PTYConn backing a terminal agent for the WebSocket handler
// (§3.4). It is a SUBSCRIBER of the agent's per-agent PTY hub: its Read replays
// the current scrollback then the live stream, Write/Resize go to the single
// shared master, and Close only unsubscribes (never closes the master). Multiple
// concurrent viewers therefore see identical bytes (Finding 8), and the always-on
// hub reader keeps draining the master even with no WS attached (Finding 9).
// Returns an error for drivers without a server-side PTY (e.g. tmux, where the
// user attaches directly).
func (r *Runtime) Bridge(agentID string) (PTYConn, error) {
	a, err := r.lookup(agentID)
	if err != nil {
		return nil, err
	}
	if a.isStopped() || a.tab.ptmx == nil || a.ptyHub == nil {
		return nil, fmt.Errorf("terminal: agent %s has no PTY bridge (driver %q)", agentID, a.tab.Driver)
	}
	// Subscribe is safe to race with teardown: after Close it returns the final
	// scrollback and an already-closed channel, so a late Bridge yields a
	// short-lived read-only conn rather than panicking.
	snapshot, ch, unsub := a.ptyHub.subscribe()
	return &hubConn{hub: a.ptyHub, ch: ch, unsub: unsub, pending: snapshot}, nil
}

// StopAll stops every live terminal agent (server shutdown, §8.5).
func (r *Runtime) StopAll(ctx context.Context) {
	r.mu.Lock()
	ids := make([]string, 0, len(r.agents))
	for id := range r.agents {
		ids = append(ids, id)
	}
	r.mu.Unlock()
	rt.StopAgents(ctx, ids, r.Stop)
}

// --- internals ---

func (r *Runtime) lookup(agentID string) (*termAgent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok := r.agents[agentID]
	if !ok {
		return nil, rt.ErrNoHandle
	}
	return a, nil
}

func (r *Runtime) lookupByPID(pid int) (*termAgent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.agents {
		if a.tab.PGID == pid {
			return a, nil
		}
	}
	return nil, rt.ErrNoHandle
}

func (r *Runtime) removeAgent(agentID string) {
	r.mu.Lock()
	delete(r.agents, agentID)
	r.mu.Unlock()
}

// startWatcher reaps an unexpected process exit (xterm has a waitable process;
// external views are polled). On a confirmed exit outside Stop it clears the
// running row, marks the agent done, and tells the Registry to drop ownership.
func (r *Runtime) startWatcher(a *termAgent) {
	exited := a.exitSignal()
	go func() {
		select {
		case <-exited:
		case <-a.done:
			return
		}
		if settled, _ := r.retire(a, "process exited"); settled && r.onExit != nil {
			r.onExit(a.agentID, a.generation)
		}
	}()
}

// scheduleInitialIdle writes the initial idle status after the race-guard delay,
// but only if no hook has already produced a status row (§3.1 step 7).
func (r *Runtime) scheduleInitialIdle(a *termAgent) {
	go func() {
		time.Sleep(r.initialIdleDelay)
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.stopped || a.retiring {
			return
		}
		if _, err := r.store.ReadStatus(a.agentID); err == nil {
			return // a SessionStart hook already wrote one
		}
		if err := r.store.WriteStatus(state.Status{
			AgentID: a.agentID, State: "idle", Detail: "ready", LastTrace: "SessionStart",
		}); err != nil {
			return
		}
		r.touchState(a.agentID)
	}()
}

// terminate signals SIGTERM→(grace)→SIGKILL to the process group and sweeps
// its surviving members, re-proving the leader's exact birth before each
// signal for xterm children and external views alike (FS-01.R54). A reaped
// xterm child is never signaled again. It returns the refusal when the group
// cannot be proved, so Stop keeps ownership; CloseTab then releases the view.
func (r *Runtime) terminate(a *termAgent) error {
	if a.tab.PGID == 0 {
		// Only an unadmitted bootstrap or an absent view can be here.
		return nil
	}
	if a.tab.reaped() {
		if rt.LeaderlessGroup(a.tab.PGID) {
			return &rt.ProcessUnverifiedError{PID: a.tab.PGID, Leaderless: true}
		}
		return nil
	}
	if classifyProcess(a.tab.PGID, a.tab.Birth) == rt.ProcessUnverified {
		return &rt.ProcessUnverifiedError{PID: a.tab.PGID}
	}
	if err := rt.StopRecordedProcess(a.tab.PGID, a.tab.Birth, rt.StopGrace); err != nil {
		return err
	}
	if a.tab.exited != nil {
		// The leader is no longer alive, so the reaper is about to close this.
		select {
		case <-a.tab.exited:
		case <-time.After(rt.StopGrace):
		}
	}
	if classifyProcess(a.tab.PGID, a.tab.Birth) != rt.ProcessExited || rt.LeaderlessGroup(a.tab.PGID) {
		return fmt.Errorf("%w: terminal process group is still present", rt.ErrTerminalCleanupPending)
	}
	return nil
}

func (r *Runtime) touchState(agentID string) {
	if r.touch != nil {
		r.touch(agentID)
	}
}

func (r *Runtime) tabSpec(spec rt.LaunchSpec, resume bool, sessionID string) TabSpec {
	env := spec.StartEnv()
	if len(env) == 0 {
		env = os.Environ()
	}
	return TabSpec{
		Command: r.launchArgv(spec, resume, sessionID),
		Cwd:     spec.Cwd,
		Env:     env,
		Title:   tabTitle(spec.Agent),
		Handle:  machineHandle(spec.Agent.AgentID, spec.Generation),
	}
}

// machineHandle is the unique, bounded agent/generation identity for driver
// names. The generation is a hook token, so only a short hash of it appears.
func machineHandle(agentID, generation string) string {
	sum := sha256.Sum256([]byte(generation))
	return strutil.ClipRunes(agentID, 64) + "-" + hex.EncodeToString(sum[:16])
}

// launchArgv builds the launch command. Tests override the binary; production
// resolves the per-backend interactive CLI, honors the composed LaunchSpec
// (model, add_dirs, system prompt/primer), and appends the hook-registration
// args (spec.ExtraArgs, e.g. claude `--settings <path>`).
func (r *Runtime) launchArgv(spec rt.LaunchSpec, resume bool, sessionID string) []string {
	if r.command != "" {
		return append(append([]string{r.command}, r.cmdArgs...), spec.ExtraArgs...)
	}
	bin := interactiveBinary(spec.BackendType)
	argv := []string{bin}
	if spec.ProviderExecutable != "" {
		// The same selected provider as chat, not whatever PATH finds first.
		argv[0] = spec.ProviderExecutable
	}
	argv = append(argv, spec.ExtraArgs...)
	// §6 contract: the composed model, add_dirs, and system prompt / switch primer
	// MUST reach the interactive CLI — silently dropping them launched a
	// default-model agent with no project dirs or persona. These are the
	// documented Claude Code CLI flags; GATED like interactiveBinary/--resume/
	// --settings (unverified against a live login). Codex terminal is rejected
	// upstream (422 terminal_unavailable), so only the claude CLI reaches here.
	if bin == "claude" {
		if spec.ModelID != "" {
			argv = append(argv, "--model", spec.ModelID)
		}
		if spec.Effort != "" {
			argv = append(argv, "--effort", spec.Effort)
		}
		for _, d := range spec.StartAddDirs() {
			argv = append(argv, "--add-dir", d)
		}
		if sp := spec.StartSystemPrompt(); sp != "" {
			argv = append(argv, "--append-system-prompt", sp)
		}
	}
	if resume && sessionID != "" {
		// GATED: claude's interactive resume flag; unverified against a live CLI,
		// same class as the other Phase 6 credentialed gates. Codex's resume form
		// differs (CODEX_HOME) — refined when the live CLI surface is known.
		argv = append(argv, "--resume", sessionID)
	}
	return argv
}

// interactiveBinary maps a backend type to its interactive CLI binary (the
// terminal runtime runs the *real* CLI, not the ACP adapter). GATED: unverified
// against live CLIs, same class as the other Phase 6 gates.
func interactiveBinary(backendType string) string {
	switch backendType {
	case "codex-acp":
		return "codex"
	default:
		return "claude"
	}
}

func tabTitle(a state.Agent) string {
	return fmt.Sprintf("%s · %s@%s", a.Name, a.Role, a.Project)
}

// compile-time assertion that Runtime satisfies the runtime.Runtime interface.
var _ rt.Runtime = (*Runtime)(nil)
