package runtime

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// ErrAlreadyStarted: a live handle already exists for the agent (techspec §8.6).
var ErrAlreadyStarted = errors.New("runtime: agent already started")

// Registry dispatches launch/control calls to the right Runtime by
// agent.interface (techspec §3.2). Backend selection (claude vs codex) is handled
// inside ChatRuntime.Start via spec.BackendType, not here. The runtimes own their
// live handles; the registry just remembers which runtime owns each agent so
// control ops route correctly.
type Registry struct {
	mu                sync.Mutex
	byIface           map[string]Runtime // "chat" -> ChatRuntime, "terminal" -> terminal runtime/stub
	rtByAgent         map[string]Runtime // agent_id -> owning runtime
	generationByAgent map[string]string  // agent_id -> concrete launch generation
	// exitedDuringStart marks a launching claim whose process exited before
	// commit: agent_id -> that claim's generation. The exit wins; the commit
	// fails instead of re-registering a dead runtime (TS-01.R41).
	exitedDuringStart map[string]string
	chat              *ChatRuntime
	term              Runtime // the registered terminal runtime (nil until SetTerminalRuntime)
	store             *state.Store

	// onExitExtra runs after forget on an unsolicited agent exit (crash). The
	// server wires its teardownAgentRegistration here so a crash tears down the
	// hook token / MCP session / hook files, not just registry ownership.
	onExitExtra func(agentID, generation, cause string, ending TurnOutcome)
}

// exitNotifier is implemented by runtimes that can tell the Registry to drop
// ownership when an agent's process disappears outside a Stop (crash teardown).
type exitNotifier interface{ SetOnExit(func(string, string)) }

// stopAller is implemented by runtimes that can stop all their live agents on
// server shutdown.
type stopAller interface{ StopAll(ctx context.Context) }

// NewRegistry builds a Registry wired with the chat runtime and the terminal
// stub. The terminal runtime is a not-implemented stub until Phase 6.
func NewRegistry(s *state.Store) *Registry {
	chat := NewChatRuntime(s)
	r := &Registry{
		byIface:           map[string]Runtime{},
		rtByAgent:         map[string]Runtime{},
		generationByAgent: map[string]string{},
		exitedDuringStart: map[string]string{},
		chat:              chat,
		store:             s,
	}
	r.byIface["chat"] = chat
	r.byIface["terminal"] = notImplementedRuntime{name: "terminal"}
	// When a runtime tears an agent down unsolicited (crash), it must clear our
	// ownership record too — otherwise rtByAgent keeps claiming the agent and
	// blocks relaunch/resume with ErrAlreadyStarted (techspec §8.2). It must also
	// run the server's registration teardown (SetExitHook) so the hook token / MCP
	// session / hook files don't leak on a crash.
	chat.onExit = r.handleChatExit
	return r
}

// SetMessageBudgetProvider keeps provider-turn inline delivery on the same
// configured budget authority as the messaging tools.
func (r *Registry) SetMessageBudgetProvider(fn func() int) {
	r.chat.SetMessageBudgetProvider(fn)
}

// forget drops the ownership record for an agent. Called by an owning runtime
// when its live handle disappears outside a Stop (crash teardown).
func (r *Registry) forget(agentID string) {
	r.mu.Lock()
	delete(r.rtByAgent, agentID)
	delete(r.generationByAgent, agentID)
	r.mu.Unlock()
}

// SetExitHook registers a callback run (after ownership forget) whenever an agent
// exits unsolicited. The server uses it to tear down per-agent registration
// artifacts on the crash path, mirroring a solicited stop. ending is the
// resolved outcome of the turn the exit interrupted and TurnUnknown when it
// interrupted none, so cleanup that runs before that turn's turn_end reports
// the same ending (TS-01.R42).
func (r *Registry) SetExitHook(fn func(agentID, generation, cause string, ending TurnOutcome)) {
	r.mu.Lock()
	r.onExitExtra = fn
	r.mu.Unlock()
}

// handleAgentExit is the runtimes' onExit callback: it drops registry ownership
// and then runs the server's registration teardown, if wired. An exit while
// that same generation is still launching only marks the claim exited: the
// launcher owns that failure and its rollback.
func (r *Registry) handleAgentExit(agentID, generation string) {
	r.handleChatExit(agentID, generation, TurnUnknown)
}

// handleChatExit is handleAgentExit carrying the chat runtime's resolved ending
// for the turn its exit interrupted.
func (r *Registry) handleChatExit(agentID, generation string, ending TurnOutcome) {
	r.mu.Lock()
	if current, ok := r.generationByAgent[agentID]; !ok || current != generation {
		r.mu.Unlock()
		return
	}
	if rt := r.rtByAgent[agentID]; rt == nil {
		r.exitedDuringStart[agentID] = generation
		r.mu.Unlock()
		return
	}
	delete(r.rtByAgent, agentID)
	delete(r.generationByAgent, agentID)
	extra := r.onExitExtra
	r.mu.Unlock()
	if extra != nil {
		extra(agentID, generation, "process_exit", ending)
	}
}

// Chat returns the chat runtime (e.g. to point it at a pinned adapter binary or,
// in tests, the fake CLI).
func (r *Registry) Chat() *ChatRuntime { return r.chat }

// SetTerminalRuntime registers the real terminal runtime under interface
// "terminal", replacing the not-implemented stub. It lives in a subpackage
// (internal/runtime/terminal) that imports this package, so it can't be
// constructed here without an import cycle — the server wires it in via this
// setter. If the runtime supports onExit notification, it is connected to the
// Registry's ownership-forget path (same crash-teardown contract as chat).
func (r *Registry) SetTerminalRuntime(rt Runtime) {
	if rt == nil {
		return
	}
	r.mu.Lock()
	r.byIface["terminal"] = rt
	r.term = rt
	r.mu.Unlock()
	if en, ok := rt.(exitNotifier); ok {
		en.SetOnExit(r.handleAgentExit)
	}
	if js, ok := rt.(interface{ SetJournals(*Journals) }); ok {
		js.SetJournals(r.chat.Journals())
	}
}

// CommitInactive appends one event to a conversation that no live generation
// is writing, through its shared journal (TS-01.R39). It returns
// ErrJournalLive while a live chat writer owns the conversation.
func (r *Registry) CommitInactive(agentID string, req CommitRequest) (Observation, error) {
	return r.chat.CommitInactive(agentID, req)
}

// AppendHistory commits one synced, history-only record (an inactive
// annotation, a notice or a backend-switch marker) through the conversation's
// one journal: the live chat generation's when it has one, otherwise the
// inactive path. No server handler opens its own writer (TS-01.R39). It never
// invokes the control sink. A record whose journal attaches between the two
// attempts is retried once on the live path.
func (r *Registry) AppendHistory(agentID string, req CommitRequest) (Event, error) {
	for attempt := 0; attempt < 2; attempt++ {
		ev, err := r.chat.AppendHistoryAndSync(agentID, req)
		if !errors.Is(err, ErrNoHandle) {
			return ev, err
		}
		obs, err := r.chat.CommitInactive(agentID, req)
		if errors.Is(err, ErrJournalLive) {
			continue
		}
		return obs.Event, err
	}
	return Event{}, ErrJournalLive
}

// SetEventSink installs the control observer of runtime commit attempts.
func (r *Registry) SetEventSink(sink func(Observation)) {
	if r == nil || r.chat == nil {
		return
	}
	r.chat.SetEventSink(sink)
}

// SetHistoryPublisher mirrors committed history into an external bus.
func (r *Registry) SetHistoryPublisher(publish func(Event)) {
	if r == nil || r.chat == nil {
		return
	}
	r.chat.SetHistoryPublisher(publish)
}

// SetActivitySink mirrors live-only runtime activity into an external bus.
func (r *Registry) SetActivitySink(sink func(ActivityNotice)) {
	if r == nil || r.chat == nil {
		return
	}
	r.chat.SetActivitySink(sink)
}

// SetStateTouch wires runtime state writes to the dashboard state manager.
func (r *Registry) SetStateTouch(touch func(string)) {
	if r == nil || r.chat == nil {
		return
	}
	r.chat.SetStateTouch(touch)
}

// SetQuotaScopeResolver wires the stopped-agent quota scope lookup (TS-04.R109).
func (r *Registry) SetQuotaScopeResolver(fn QuotaScopeResolver) {
	if r == nil || r.chat == nil {
		return
	}
	r.chat.SetQuotaScopeResolver(fn)
}

// SubscriptionQuota returns the agent's backend-scope quota snapshot, nil when
// its backend has no subscription view (FS-09.R83).
func (r *Registry) SubscriptionQuota(agentID string) *state.SubscriptionQuota {
	if r == nil || r.chat == nil {
		return nil
	}
	return r.chat.SubscriptionQuota(agentID)
}

// SetPersistence wires durable transcript/index sinks into the chat runtime.
func (r *Registry) SetPersistence(home string, open TranscriptOpener, ix PersistenceIndexer) {
	if r == nil || r.chat == nil {
		return
	}
	r.chat.SetPersistence(home, open, ix)
}

// runtimeFor dispatches by agent.interface. An unknown interface yields
// ErrNotImplemented (techspec §3.2), which the API layer maps to 501.
func (r *Registry) runtimeFor(iface string) (Runtime, error) {
	rt, ok := r.byIface[iface]
	if !ok {
		return nil, fmt.Errorf("%w: interface %q", ErrNotImplemented, iface)
	}
	return rt, nil
}

// Launch dispatches by the agent's interface, guards against a double-start, runs
// Start, and records the owning runtime for later control ops (techspec §6.1 step 7).
func (r *Registry) Launch(ctx context.Context, spec LaunchSpec) (*Handle, error) {
	return r.start(ctx, spec, false)
}

func (r *Registry) start(ctx context.Context, spec LaunchSpec, resume bool) (*Handle, error) {
	rt, err := r.runtimeFor(spec.Agent.Interface)
	if err != nil {
		return nil, err
	}
	if err := r.claimStart(spec.Agent.AgentID, spec.Generation); err != nil {
		return nil, err
	}
	if spec.AntigravityConfig != nil || spec.SideChat != nil {
		id, generation := spec.Agent.AgentID, spec.Generation
		spec.admitConfirmedStart = func(commit func() error, install func()) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.generationByAgent[id] != generation || r.exitedDuringStart[id] == generation && generation != "" {
				return ErrExitedDuringStart
			}
			if err := commit(); err != nil {
				return err
			}
			install()
			r.rtByAgent[id] = rt
			return nil
		}
	}
	var h *Handle
	if resume {
		h, err = rt.Resume(ctx, spec, spec.LastSessionID)
	} else {
		h, err = rt.Start(ctx, spec)
	}
	if err != nil {
		r.releaseStart(spec.Agent.AgentID)
		return nil, err
	}
	if spec.admitConfirmedStart == nil {
		if err := r.commitStart(ctx, rt, spec.Agent.AgentID, spec.Generation); err != nil {
			return nil, err
		}
	}
	return h, nil
}

// claimStart atomically claims an agent's slot with a nil "launching"
// sentinel, so no concurrent Launch/Resume can also pass the existence check.
func (r *Registry) claimStart(agentID, generation string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.rtByAgent[agentID]; ok {
		return ErrAlreadyStarted
	}
	r.rtByAgent[agentID] = nil
	r.generationByAgent[agentID] = generation
	delete(r.exitedDuringStart, agentID)
	return nil
}

func (r *Registry) releaseStart(agentID string) {
	r.mu.Lock()
	delete(r.rtByAgent, agentID)
	delete(r.generationByAgent, agentID)
	delete(r.exitedDuringStart, agentID)
	r.mu.Unlock()
}

// commitStart moves a launching claim to committed, unless its process exited
// first: then the claim ends as exited, the runtime drops its dead handle and
// rows, and the start fails so the caller rolls back (TS-01.R41, ASRC-4).
func (r *Registry) commitStart(ctx context.Context, rt Runtime, agentID, generation string) error {
	r.mu.Lock()
	if gen, exited := r.exitedDuringStart[agentID]; exited && gen == generation {
		delete(r.rtByAgent, agentID)
		delete(r.generationByAgent, agentID)
		delete(r.exitedDuringStart, agentID)
		r.mu.Unlock()
		_ = rt.Stop(ctx, agentID)
		return ErrExitedDuringStart
	}
	r.rtByAgent[agentID] = rt
	r.mu.Unlock()
	return nil
}

// ownerFor returns the runtime that owns an agent, or ErrNoHandle.
// A nil entry means a Launch is in progress; treat as ErrNoHandle until committed.
func (r *Registry) ownerFor(agentID string) (Runtime, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rt, ok := r.rtByAgent[agentID]
	if !ok || rt == nil {
		return nil, ErrNoHandle
	}
	return rt, nil
}

// Resume re-attaches to a persisted inactive agent. The spec carries LastSessionID
// and LastContextPct from the sessions snapshot. Guards against double-resume with
// the same nil-sentinel pattern used by Launch.
func (r *Registry) Resume(ctx context.Context, spec LaunchSpec) (*Handle, error) {
	return r.start(ctx, spec, true)
}

// StagedSession returns a staged Edit candidate's native session id.
func (r *Registry) StagedSession(agentID string) (string, bool) {
	as, err := r.chat.lookup(agentID)
	if err != nil {
		return "", false
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	if as.staged == nil {
		return "", false
	}
	return as.staged.running.SessionID, true
}

// PublishStaged publishes a committed Edit candidate (TS-01.R51).
func (r *Registry) PublishStaged(agentID string) error {
	return r.chat.PublishStaged(agentID)
}

// SendPrompt routes a prompt to the owning runtime.
func (r *Registry) SendPrompt(ctx context.Context, agentID, text string) error {
	rt, err := r.ownerFor(agentID)
	if err != nil {
		return err
	}
	return rt.SendPrompt(ctx, agentID, text)
}

// ContinueSettledChat claims an idle chat turn for exactly the assigned
// generation. decide sees the last settled turn while the new-turn gate is
// held; it can record the disposition, decline, or supply a continuation.
func (r *Registry) ContinueSettledChat(agentID, generation string, decide func(string) (string, error)) error {
	r.mu.Lock()
	if generation == "" || r.generationByAgent[agentID] != generation || r.rtByAgent[agentID] != r.chat {
		r.mu.Unlock()
		return ErrNoHandle
	}
	as, err := r.chat.lookup(agentID)
	r.mu.Unlock()
	if err != nil {
		return err
	}
	as.mu.Lock()
	settled := as.turn.settledTurnID
	if settled == "" || as.turn.turnActive || as.stopping || as.stopped || as.quotaBlocked || as.openTasks > 0 {
		as.mu.Unlock()
		return nil
	}
	prompt, err := decide(settled)
	if err != nil || prompt == "" {
		as.mu.Unlock()
		return err
	}
	turnID, claimed := as.claimTurnLocked()
	as.mu.Unlock()
	if !claimed { // an Edit reservation owns the idle turn (TS-01.R51)
		return nil
	}
	return r.chat.runMessageTurnFrom(as, Message{Text: prompt}, turnID, state.TurnOrigin{Kind: state.TurnOriginOwnerContinuation, ID: settled})
}

// SendPromptOrHold routes the person's chat prompt, which queues behind a
// running turn instead of being refused (FS-03.R48). Only a chat agent holds:
// every other owner keeps the plain fail-closed SendPrompt, so a terminal agent's
// behavior and the agent-facing callers' arbitration are both unchanged
// (TS-01.R29). Reports whether the message was held rather than sent.
func (r *Registry) SendPromptOrHold(ctx context.Context, agentID, text string) (bool, error) {
	rt, err := r.ownerFor(agentID)
	if err != nil {
		return false, err
	}
	chat, ok := rt.(*ChatRuntime)
	if !ok {
		return false, rt.SendPrompt(ctx, agentID, text)
	}
	return chat.SendPromptOrHold(ctx, agentID, text)
}

// WithdrawHeld drops the held follow-up on the owning chat runtime. A non-chat
// owner never holds, so withdrawing from one is the same no-op success that
// withdrawing nothing from a chat agent is (TS-03.R38).
func (r *Registry) WithdrawHeld(agentID string) error {
	_, _, err := r.WithdrawHeldExpected(agentID, "")
	return err
}

func (r *Registry) WithdrawHeldExpected(agentID, expectedID string) (Message, bool, error) {
	rt, err := r.ownerFor(agentID)
	if err != nil {
		return Message{}, false, err
	}
	chat, ok := rt.(*ChatRuntime)
	if !ok {
		return Message{}, false, nil
	}
	return chat.WithdrawHeldExpected(agentID, expectedID)
}

// Held returns the live chat hold for browser rehydration. Non-chat runtimes
// cannot own a hold and therefore return the empty snapshot.
func (r *Registry) Held(agentID string) (string, int64, error) {
	rt, err := r.ownerFor(agentID)
	if err != nil {
		return "", 0, err
	}
	chat, ok := rt.(*ChatRuntime)
	if !ok {
		return "", 0, nil
	}
	return chat.Held(agentID)
}

// Steer routes a steer to the owning chat runtime. A terminal owner advertises no
// steering, so it yields the same ErrSteeringUnsupported an unadvertising adapter
// does rather than a separate not-implemented shape (FS-03.R50).
func (r *Registry) Steer(ctx context.Context, agentID, text string) (SteerOutcome, error) {
	rt, err := r.ownerFor(agentID)
	if err != nil {
		return "", err
	}
	chat, ok := rt.(*ChatRuntime)
	if !ok {
		return "", ErrSteeringUnsupported
	}
	return chat.Steer(ctx, agentID, text)
}

// StopBackgroundTask routes a targeted background-task stop to the owning chat
// runtime. A terminal owner has no such control (TS-01.R35).
func (r *Registry) StopBackgroundTask(ctx context.Context, agentID string, target BackgroundTaskTarget) error {
	rt, err := r.ownerFor(agentID)
	if err != nil {
		return err
	}
	chat, ok := rt.(*ChatRuntime)
	if !ok {
		return ErrBackgroundTaskControlUnavailable
	}
	return chat.StopBackgroundTaskTarget(ctx, agentID, target)
}

// SetSessionConfig routes a live session-setting change to the owning chat
// runtime. The change it returns is meaningful even alongside an error, because a
// combined request applies its settings one at a time (see SessionConfigChange).
func (r *Registry) SetSessionConfig(ctx context.Context, agentID string, effort *string, fast *bool) (SessionConfigChange, error) {
	rt, err := r.ownerFor(agentID)
	if err != nil {
		return SessionConfigChange{}, err
	}
	chat, ok := rt.(*ChatRuntime)
	if !ok {
		return SessionConfigChange{}, ErrNotImplemented
	}
	return chat.SetSessionConfig(ctx, agentID, effort, fast)
}

// SessionModes returns the owning chat runtime's live permission-mode
// advertisement (FS-03.R88).
func (r *Registry) SessionModes(agentID string) (SessionModes, error) {
	rt, err := r.ownerFor(agentID)
	if err != nil {
		return SessionModes{}, err
	}
	chat, ok := rt.(*ChatRuntime)
	if !ok {
		return SessionModes{}, ErrNotImplemented
	}
	return chat.SessionModes(agentID)
}

// SetSessionMode routes a live permission-mode change to the owning chat runtime.
func (r *Registry) SetSessionMode(ctx context.Context, agentID, mode string) (SessionModes, error) {
	rt, err := r.ownerFor(agentID)
	if err != nil {
		return SessionModes{}, err
	}
	chat, ok := rt.(*ChatRuntime)
	if !ok {
		return SessionModes{}, ErrNotImplemented
	}
	return chat.SetSessionMode(ctx, agentID, mode)
}

// AppendQuotaNoticeAndSync appends through the currently owning chat runtime's
// durable transcript writer. Stopped-agent recovery is owned by the server's
// lifecycle-claimed transcript path.
func (r *Registry) AppendQuotaNoticeAndSync(agentID, generation, turn string, data NoticeData) (Event, error) {
	rt, err := r.ownerFor(agentID)
	if err != nil {
		return Event{}, err
	}
	chat, ok := rt.(*ChatRuntime)
	if !ok {
		return Event{}, ErrNotImplemented
	}
	return chat.AppendQuotaNoticeAndSync(agentID, generation, turn, data)
}

// Commands returns the owning chat runtime's latest ACP available-commands
// snapshot (TS-04.R24). A terminal (non-chat) owner yields ErrNotImplemented and
// an unowned agent yields ErrNoHandle, which the API layer maps to a typed error.
func (r *Registry) Commands(agentID string) ([]CommandItem, error) {
	cmds, _, _, err := r.CommandSnapshot(agentID)
	return cmds, err
}

// CommandSnapshot is Commands plus the live generation's launch adapter type,
// used for the composer projection (TS-03.R95).
func (r *Registry) CommandSnapshot(agentID string) ([]CommandItem, string, bool, error) {
	rt, err := r.ownerFor(agentID)
	if err != nil {
		return nil, "", false, err
	}
	chat, ok := rt.(*ChatRuntime)
	if !ok {
		return nil, "", false, ErrNotImplemented
	}
	return chat.CommandSnapshot(agentID)
}

// Cancel routes a cancel to the owning runtime. The bool reports whether a turn
// or pending permission was actually interrupted (false = idle no-op).
func (r *Registry) Cancel(ctx context.Context, agentID string) (bool, error) {
	rt, err := r.ownerFor(agentID)
	if err != nil {
		return false, err
	}
	return rt.Cancel(ctx, agentID)
}

// CancelGuarded routes a task-owned cancellation only when the registry still
// owns the expected launch generation. The runtime then checks the matching
// active turn under its turn lock before signalling the ACP peer.
func (r *Registry) CancelGuarded(ctx context.Context, agentID, expectedGeneration, expectedTurn string) (bool, error) {
	r.mu.Lock()
	rt, ok := r.rtByAgent[agentID]
	generation := r.generationByAgent[agentID]
	r.mu.Unlock()
	if !ok || rt == nil {
		return false, ErrNoHandle
	}
	if generation != expectedGeneration {
		return false, nil
	}
	return rt.CancelGuarded(ctx, agentID, expectedGeneration, expectedTurn)
}

// TaskTurnSettled verifies that a borrowed task can give up its runtime
// claim. The conversation stays available for the next input.
func (r *Registry) TaskTurnSettled(agentID, generation, endingTurn string) (bool, error) {
	r.mu.Lock()
	if r.generationByAgent[agentID] != generation || r.rtByAgent[agentID] == nil {
		r.mu.Unlock()
		// Stop withdraws the handle before the process exits. The running
		// record retains the generation until teardown confirms its exit.
		running, err := r.store.ReadRunning(agentID)
		if errors.Is(err, state.ErrNotFound) {
			return true, nil
		}
		return err == nil && running.Generation != generation, err
	}
	defer r.mu.Unlock()
	if r.rtByAgent[agentID] != r.chat {
		return false, nil
	}
	as, err := r.chat.lookup(agentID)
	if err != nil {
		return false, nil
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	return !as.turn.turnActive || (endingTurn != "" && as.turn.execTurnID == endingTurn), nil
}

// StopGuardedIdle tears down only the captured chat generation while its turn
// gate is idle, or only endingTurn is still settling. It is used for a room
// launch claimed before pipeline Stop and for task release, so cleanup cannot
// interrupt a later turn on that same generation.
func (r *Registry) StopGuardedIdle(ctx context.Context, agentID, expectedGeneration, endingTurn string) (bool, error) {
	r.mu.Lock()
	if expectedGeneration == "" || r.generationByAgent[agentID] != expectedGeneration || r.rtByAgent[agentID] != r.chat {
		r.mu.Unlock()
		return false, nil
	}
	if !r.chat.claimIdleStop(agentID, endingTurn) {
		r.mu.Unlock()
		return false, nil
	}
	delete(r.rtByAgent, agentID)
	delete(r.generationByAgent, agentID)
	extra := r.onExitExtra
	r.mu.Unlock()
	if err := r.chat.Stop(ctx, agentID); err != nil {
		if extra != nil && stopEnded(err) {
			extra(agentID, expectedGeneration, "requested_stop", TurnUnknown)
		}
		return true, err
	}
	if extra != nil {
		extra(agentID, expectedGeneration, "requested_stop", TurnUnknown)
	}
	return true, nil
}

// stopEnded reports whether a failed Stop still ended the process, so its exit
// teardown ran and only settlement or the journal release is outstanding.
func stopEnded(err error) bool {
	return errors.Is(err, ErrStopNotSettled) || errors.Is(err, ErrStopJournalPending)
}

// Stop routes a stop to the owning runtime and forgets the agent.
// The agent is removed from rtByAgent before rt.Stop() so that concurrent
// SendPrompt/Permission calls get ErrNoHandle immediately rather than racing
// for the full stopGrace window.
func (r *Registry) Stop(ctx context.Context, agentID string) error {
	r.mu.Lock()
	rt, ok := r.rtByAgent[agentID]
	generation := r.generationByAgent[agentID]
	delete(r.rtByAgent, agentID)
	delete(r.generationByAgent, agentID)
	extra := r.onExitExtra
	r.mu.Unlock()
	if !ok || rt == nil {
		return ErrNoHandle
	}
	if err := rt.Stop(ctx, agentID); err != nil {
		if errors.Is(err, ErrProcessUnverified) || errors.Is(err, ErrTerminalCleanupPending) {
			// The runtime refused control and still owns the agent: restore the
			// claim unless a newer generation took the slot (FS-01.R54).
			r.mu.Lock()
			if _, taken := r.rtByAgent[agentID]; !taken {
				r.rtByAgent[agentID] = rt
				r.generationByAgent[agentID] = generation
			}
			r.mu.Unlock()
		}
		// A stopped but unsettled process still ran its exit teardown; the
		// retry only settles the kept running row.
		if extra != nil && stopEnded(err) {
			extra(agentID, generation, "requested_stop", TurnUnknown)
		}
		return err
	}
	if extra != nil {
		extra(agentID, generation, "requested_stop", TurnUnknown)
	}
	return nil
}

// StartActivation routes a server-selected activation by stable agent id. The
// owning runtime holds the per-agent turn gate across before and prompt start.
func (r *Registry) StartActivation(ctx context.Context, agentID, kind string, before func(string) error) (bool, error) {
	rt, err := r.ownerFor(agentID)
	if err != nil {
		return false, err
	}
	return rt.StartActivation(ctx, agentID, kind, before)
}

// Permission routes a permission decision to the owning runtime.
func (r *Registry) Permission(ctx context.Context, agentID, toolCallID, decision string) error {
	rt, err := r.ownerFor(agentID)
	if err != nil {
		return err
	}
	return rt.Permission(ctx, agentID, toolCallID, decision)
}

// Subscribe routes a subscription to the owning runtime.
func (r *Registry) Subscribe(agentID string) (<-chan Event, func(), error) {
	rt, err := r.ownerFor(agentID)
	if err != nil {
		return nil, nil, err
	}
	return rt.Subscribe(agentID)
}

// Generation returns the current concrete launch generation for event fan-out.
func (r *Registry) Generation(agentID string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.generationByAgent[agentID]
}

// WithLiveGeneration orders short durable claims against Stop, exit and
// replacement. The callback must not call the registry or invoke effects.
func (r *Registry) WithLiveGeneration(agentID, generation string, commit func() error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if generation == "" || r.generationByAgent[agentID] != generation || r.rtByAgent[agentID] == nil {
		return ErrNoHandle
	}
	return commit()
}

// Owns reports whether the current server process owns a fully-started runtime
// handle for agentID. A stale running row from an earlier dashboard process is
// deliberately not enough.
func (r *Registry) Owns(agentID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	rt, ok := r.rtByAgent[agentID]
	return ok && rt != nil
}

// Shutdown stops every live agent (server shutdown, techspec §8.5).
func (r *Registry) Shutdown(ctx context.Context) {
	r.mu.Lock()
	term := r.term
	r.mu.Unlock()
	var stopped sync.WaitGroup
	stopped.Go(func() { r.chat.StopAll(ctx) })
	if sa, ok := term.(stopAller); ok {
		stopped.Go(func() { sa.StopAll(ctx) })
	}
	stopped.Wait()
	r.mu.Lock()
	r.rtByAgent = map[string]Runtime{}
	r.generationByAgent = map[string]string{}
	r.exitedDuringStart = map[string]string{}
	r.mu.Unlock()
}

// notImplementedRuntime is the stub for interfaces not implemented this phase
// (terminal). Every method returns ErrNotImplemented. Real chat methods live on
// ChatRuntime; this exists so dispatch wires up without nil entries.
type notImplementedRuntime struct {
	name string
}

func (n notImplementedRuntime) Start(context.Context, LaunchSpec) (*Handle, error) {
	return nil, fmt.Errorf("%w: %s runtime", ErrNotImplemented, n.name)
}

func (n notImplementedRuntime) SendPrompt(context.Context, string, string) error {
	return fmt.Errorf("%w: %s runtime", ErrNotImplemented, n.name)
}

func (n notImplementedRuntime) Cancel(context.Context, string) (bool, error) {
	return false, fmt.Errorf("%w: %s runtime", ErrNotImplemented, n.name)
}

func (n notImplementedRuntime) CancelGuarded(context.Context, string, string, string) (bool, error) {
	return false, fmt.Errorf("%w: %s runtime", ErrNotImplemented, n.name)
}

func (n notImplementedRuntime) Stop(context.Context, string) error {
	return fmt.Errorf("%w: %s runtime", ErrNotImplemented, n.name)
}

func (n notImplementedRuntime) Resume(context.Context, LaunchSpec, string) (*Handle, error) {
	return nil, fmt.Errorf("%w: %s runtime", ErrNotImplemented, n.name)
}

func (n notImplementedRuntime) StartActivation(context.Context, string, string, func(string) error) (bool, error) {
	return false, fmt.Errorf("%w: %s runtime", ErrNotImplemented, n.name)
}

func (n notImplementedRuntime) Permission(context.Context, string, string, string) error {
	return fmt.Errorf("%w: %s runtime", ErrNotImplemented, n.name)
}

func (n notImplementedRuntime) Subscribe(string) (<-chan Event, func(), error) {
	return nil, nil, fmt.Errorf("%w: %s runtime", ErrNotImplemented, n.name)
}

// compile-time assertions that the stub and chat runtime satisfy Runtime.
var (
	_ Runtime = notImplementedRuntime{}
	_ Runtime = (*ChatRuntime)(nil)
)

// AppendPeerStopNoticeAndSync appends through the owning chat runtime's
// durable transcript writer. A terminal owner yields ErrNotImplemented and an
// unowned agent ErrNoHandle; the server then appends under its lifecycle claim.
func (r *Registry) AppendPeerStopNoticeAndSync(agentID string, data NoticeData) (Event, error) {
	rt, err := r.ownerFor(agentID)
	if err != nil {
		return Event{}, err
	}
	chat, ok := rt.(*ChatRuntime)
	if !ok {
		return Event{}, ErrNotImplemented
	}
	return chat.AppendPeerStopNoticeAndSync(agentID, data)
}

// AppendMailNotice records Chuck mail detail on a live chat agent. Other
// runtimes keep no chat transcript and get ErrNotImplemented (TS-04.R108).
func (r *Registry) AppendMailNotice(agentID string, data NoticeData) error {
	rt, err := r.ownerFor(agentID)
	if err != nil {
		return err
	}
	chat, ok := rt.(*ChatRuntime)
	if !ok {
		return ErrNotImplemented
	}
	return chat.AppendMailNotice(agentID, data)
}

// Journals is the shared per-conversation journal set (TS-01.R39).
func (r *Registry) Journals() *Journals { return r.chat.Journals() }

// QuotaSnapshotReset reads agentID's scope snapshot for the recovery
// pre-check (TS-04.R111); nil is "no snapshot evidence".
func (r *Registry) QuotaSnapshotReset(agentID, modelID string, since time.Time) *time.Time {
	if r == nil || r.chat == nil {
		return nil
	}
	return r.chat.QuotaSnapshotReset(agentID, modelID, since)
}
