package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/AsaphNoam/Chuck/internal/backend"
	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/runtime/terminal"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// switchCancelTimeout bounds the wait for an in-flight turn to settle before the
// switch stops the old runtime (techspec §9; config plumbing deferred).
const switchCancelTimeout = 5 * time.Second
const switchRollbackTimeout = 30 * time.Second

// switchRuntimeRequest is the POST body (techspec §8.1); any subset, ≥1 field
// must differ from current.
type switchRuntimeRequest struct {
	Interface string `json:"interface"`
	Backend   string `json:"backend"`
	Model     string `json:"model"`
	Effort    string `json:"effort"`
	Driver    string `json:"driver"` // target terminal driver: ""/"xterm" | "tmux" | "iterm2" (§3.5)
}

// switchRuntimeResponse is the 200 body (techspec §8.1).
type switchRuntimeResponse struct {
	AgentID        string               `json:"agent_id"`
	Interface      string               `json:"interface"`
	Backend        string               `json:"backend"`
	Model          string               `json:"model"`
	Effort         string               `json:"effort"`
	Running        *state.RunningEntry  `json:"running,omitempty"`
	HistoryHandoff string               `json:"history_handoff"` // "native_resume" | "primer"
	Worktree       *worktreeStartNotice `json:"worktree,omitempty"`
}

// handleSwitchRuntime implements POST /api/sessions/{id}/switch-runtime
// (techspec §5.1–5.4): stop the current runtime, persist the new identity, and
// resume on the same agent_id. Same-backend compatible switches use native
// resume; cross-backend/incompatible switches use a bounded Chuck transcript
// history primer.
func (s *Server) handleSwitchRuntime(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")

	var req switchRuntimeRequest
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeAPIError(w, apiError(runtime.CodeValidation, "invalid JSON body"))
			return
		}
	}

	// Derive partial updates only under the exclusive claim: another completed
	// switch must not be overwritten by fields read before this transition owns it.
	if !s.acquireSwitch(id) {
		writeAPIError(w, apiError(runtime.CodeSwitchInProgress, "a switch is already in progress for this agent"))
		return
	}
	defer s.releaseSwitch(id)
	if !s.claimLifecycle(id) {
		writeAPIError(w, apiError(runtime.CodeConflict, "a lifecycle transition is already in progress"))
		return
	}
	defer s.releaseLifecycle(id)

	agent, err := s.stateStore.ReadAgent(id)
	if err != nil {
		writeAPIError(w, apiError(runtime.CodeNotFound, "no such agent: "+id))
		return
	}
	if agent.Archived {
		writeAPIError(w, apiError(runtime.CodeAgentArchived, "agent is archived"))
		return
	}
	if ae := s.freshEditCleanupGate(id); ae != nil {
		writeAPIError(w, ae)
		return
	}
	if ae := s.terminalSwitchRecoveryGate(id); ae != nil {
		writeAPIError(w, ae)
		return
	}
	if ae := s.rewindingGate(id); ae != nil {
		writeAPIError(w, ae)
		return
	}
	// A committed rewind whose completion failed is still settled only in
	// chat; a switch would leave the edit open under another runtime.
	if ae := s.rewindReadBackGate(id); ae != nil {
		writeAPIError(w, ae)
		return
	}
	if ae := s.projectArchiveGate(agent.Project, "project is archived"); ae != nil {
		writeAPIError(w, ae)
		return
	}
	if ae := s.acquireAgentStart(agent.Project, id); ae != nil {
		writeAPIError(w, ae)
		return
	}
	defer s.releaseAgentStart(agent.Project, id)

	// Compute the target identity (merge requested fields over current).
	target := agent
	if req.Interface != "" {
		target.Interface = req.Interface
	}
	if req.Backend != "" {
		target.Backend = req.Backend
	}
	if req.Model != "" {
		target.Model = req.Model
	}
	if req.Effort != "" {
		target.Effort = req.Effort
	} else if target.Backend != agent.Backend || target.Model != agent.Model {
		if backends, err := s.readBackendsOrDefault(); err == nil {
			if be, ok := backends.Backends[target.Backend]; ok {
				if model, ok := be.Models[target.Model]; ok {
					target.Effort, _ = resolveEffort("", model, nil)
				}
			}
		}
	}
	if target.Interface != "chat" && target.Interface != "terminal" {
		writeAPIError(w, apiError(runtime.CodeInvalidField, "invalid interface: "+target.Interface))
		return
	}
	// The switch operates on a live agent (cancel → stop → resume). No running row
	// → nothing to switch.
	prev, err := s.stateStore.ReadRunning(id)
	if errors.Is(err, state.ErrNotFound) {
		writeAPIError(w, apiError(runtime.CodeAgentNotRunning, "agent is not running"))
		return
	}
	if err != nil {
		s.logSwitchFailure(id, runtime.CodeInternal, "read running: "+err.Error())
		writeAPIError(w, apiError(runtime.CodeInternal, err.Error()))
		return
	}
	sourceDriver, targetDriver := "", ""
	if agent.Interface == "terminal" {
		sourceDriver = effectiveTerminalDriver(prev.Driver)
	}
	if target.Interface == "terminal" {
		targetDriver = req.Driver
		if targetDriver == "" {
			targetDriver = sourceDriver
		}
		targetDriver = effectiveTerminalDriver(targetDriver)
	}
	if target.Interface == agent.Interface && target.Backend == agent.Backend && target.Model == agent.Model &&
		target.Effort == agent.Effort && sourceDriver == targetDriver {
		writeAPIError(w, apiError(runtime.CodeNoChange, "switch request equals current state"))
		return
	}
	if targetDriver != "" {
		if ae := validateTerminalDriver(targetDriver); ae != nil {
			writeAPIError(w, ae)
			return
		}
	}
	previousSnapshot, err := s.stateStore.ReadSession(id)
	if errors.Is(err, state.ErrNotFound) {
		writeAPIError(w, apiError(runtime.CodeValidation, "no persisted session to switch"))
		return
	}
	if err != nil {
		s.logSwitchFailure(id, runtime.CodeInternal, "read previous session: "+err.Error())
		writeAPIError(w, apiError(runtime.CodeInternal, "read previous session: "+err.Error()))
		return
	}

	// Resolve native resume vs primer via the target adapter (§5.3): cross-backend
	// swaps never share native history; same-backend model swaps use native resume
	// only when the adapter says that is supported.
	ad, ok := backend.For(s.backendType(target.Backend))
	if !ok {
		writeAPIError(w, apiError(runtime.CodeInvalidField, "unknown backend: "+target.Backend))
		return
	}
	handoff := "native_resume"
	sameBackend := target.Backend == agent.Backend
	usePrimer := !sameBackend || (target.Model != agent.Model && !ad.CanSwitchModelOnResume())
	resumeID := ad.ResolveResumeID(prev.SessionID, sameBackend && !usePrimer)
	if usePrimer {
		resumeID = ""
		handoff = "primer"
	}
	// Admit the exact direction on the saved source and resolved target
	// drivers, with the source's restore plan, before any source effect. The
	// lifecycle claim must find this same selection after source teardown.
	targetAdmission, ae := s.antigravitySwitchAdmission(agent, target, sourceDriver, targetDriver, usePrimer)
	if ae != nil {
		writeAPIError(w, ae)
		return
	}

	// Validate the target backend/model/session snapshot exist before tearing
	// anything down — WITHOUT the registration side effects. composeSwitchSpec
	// (below) writes the per-agent hook settings file and registers a fresh MCP
	// token, both keyed by the unchanged agent_id; doing that here would let the
	// old-artifact cleanup (step 2) wipe the target's just-created registration.
	var targetSetup, rollbackSetup func(context.Context) error
	var targetProvider switchRuntimeSelection
	preflightCtx, cancelPreflight := context.WithCancel(r.Context())
	stopPreflight := context.AfterFunc(s.lifetime, cancelPreflight)
	defer cancelPreflight()
	defer stopPreflight()
	if ae := s.validateSwitchTargetFor(preflightCtx, target, resumeID, &targetSetup, &targetProvider); ae != nil {
		writeAPIError(w, ae)
		return
	}
	boundRollback := previousSnapshot.ExecutionContract != nil && previousSnapshot.ExecutionContract.Setup.Provider == "antigravity"
	sourceProvider := frozenSwitchRuntime(previousSnapshot)
	if sourceDriver != "" || targetDriver != "" || boundRollback || sourceProvider.source != "" {
		if prev.SessionID == "" {
			writeAPIError(w, apiError(runtime.CodeTerminalUnavailable, "source has no native conversation to restore"))
			return
		}
		if ae := s.validateSwitchTargetFor(preflightCtx, agent, prev.SessionID, &rollbackSetup, &sourceProvider); ae != nil {
			writeAPIError(w, apiError(ae.Code, "cannot restore source: "+ae.Message))
			return
		}
	}
	for _, check := range []struct {
		agent    state.Agent
		driver   string
		provider switchRuntimeSelection
	}{
		{agent, sourceDriver, sourceProvider},
		{target, targetDriver, targetProvider},
	} {
		if check.agent.Interface != "terminal" || check.provider.source == "" {
			continue
		}
		_, selected := terminal.Eligibility(s.antigravityTerminal, check.agent.Backend, check.agent.Model,
			effectiveTerminalDriver(check.driver), terminal.Resume)
		if selected.Executable != check.provider.path || selected.Source != check.provider.source {
			writeAPIError(w, apiError(runtime.CodeTerminalUnavailable, "The Antigravity terminal receipt does not cover the executable required for this switch. Restore that source in Settings and retry."))
			return
		}
	}
	if sourceDriver != "" {
		if ae := validateTerminalDriver(sourceDriver); ae != nil {
			writeAPIError(w, apiError(ae.Code, "cannot restore source terminal: "+ae.Message))
			return
		}
	}
	if usePrimer && !ad.SupportsHistoryPrimer() {
		writeAPIError(w, apiError(runtime.CodeValidation, "this provider has no verified history handoff; keep the current model or switch to Claude or Codex"))
		return
	}

	// A codex switch resumes into the isolated CODEX_HOME profile, whose refresh
	// (spawnCmd → RefreshCodexProfile) fails closed on a newly unsafe/unreadable
	// personal asset. Prepare that generation BEFORE stopping the working runtime:
	// otherwise the same broken asset fails both the target resume and the
	// rollback resume, leaving the agent dead with spoofable registration
	// artifacts (INV §4/§15). Preparing here keeps the old runtime live on failure;
	// the target/rollback resumes re-run the now-succeeding, idempotent refresh.
	if s.backendType(agent.Backend) == "codex-acp" || s.backendType(target.Backend) == "codex-acp" {
		err := config.RefreshCodexProfile(preflightCtx, config.CodexProfileDir(s.configStore.Home()))
		if err != nil {
			if preflightCtx.Err() != nil || s.lifetime.Err() != nil {
				writeAPIError(w, apiError(runtime.CodeConflict, "Switch was canceled before source teardown."))
				return
			}
			s.logSwitchFailure(id, runtime.CodeInternal, "prepare codex profile: "+err.Error())
			writeAPIError(w, apiError(runtime.CodeInternal, "prepare codex profile: "+err.Error()))
			return
		}
	}

	if preflightCtx.Err() != nil || s.lifetime.Err() != nil {
		writeAPIError(w, apiError(runtime.CodeConflict, "Switch was canceled before source teardown."))
		return
	}
	// Once teardown starts, finish releasing the source even if the client
	// disconnects. Successor and rollback starts belong to the server lifetime.
	stopCtx := context.WithoutCancel(r.Context())
	checkCtx := preflightCtx
	// Terminal Cancel signals the process group directly. Let Stop own the
	// terminal cutover so it can refuse before any signal is delivered.
	if sourceDriver == "" {
		s.cancelAndWait(stopCtx, id, switchCancelTimeout)
		checkCtx = s.lifetime
	}
	terminalCutover := sourceDriver != "" || targetDriver != ""
	if ae := s.stopSwitchSource(checkCtx, stopCtx, agent, prev, previousSnapshot, terminalCutover, targetSetup, rollbackSetup); ae != nil {
		s.logSwitchFailure(id, ae.Code, ae.Message)
		writeAPIError(w, ae)
		return
	}

	// 2. Clean the OLD runtime's MCP token + hook settings (keyed by agent_id)
	//    BEFORE composing the target spec. Because the agent_id is unchanged,
	//    composeSwitchSpec re-registers a fresh MCP token and rewrites the
	//    per-agent hook settings file under the same id; cleaning afterward would
	//    revoke the new token and delete the settings file the resume needs (and
	//    orphan the old MCP token, whose cleanup closure the new register overwrote).
	s.teardownAgentRegistration(id)

	// 3. Compose the target launch spec (registers a fresh MCP token + writes the
	//    per-agent hook settings file for the target identity).
	// Any failure from here on happens AFTER the old runtime was stopped + cleaned,
	// so it must roll back to the previous identity (re-register + re-resume) rather
	// than leave the agent dead with no running row — the same recovery step 5 uses.
	var worktreeNotice worktreeStartNotice
	ctx := s.lifetime
	ae, stopErr := s.startRuntimeClaimed(ctx, false, func() (runtime.LaunchSpec, *runtime.APIError) {
		return s.composeSwitchSpecContext(ctx, target, resumeID, &worktreeNotice, targetProvider)
	}, func(spec *runtime.LaunchSpec) *runtime.APIError {
		spec.Driver = targetDriver
		if agent.Interface == "chat" && target.Interface == "terminal" {
			spec.TerminalOperation = string(terminal.ChatToTerminal)
		}
		spec.TerminalAdmission = targetAdmission
		// Preserve the frozen selection on interface-only switches. Record
		// an explicit choice when switching the backend or model.
		if target.Backend != agent.Backend || target.Model != agent.Model {
			var err error
			spec.LaunchConfig, err = explicitModelConfig(spec.LaunchConfig)
			if err != nil {
				return apiError(runtime.CodeInternal, "record model choice: "+err.Error())
			}
		}
		if usePrimer {
			primer, err := s.buildHistoryPrimer(ctx, *spec, s.switchPrimerTokenBudget())
			if err != nil {
				return apiError(runtime.CodeInternal, "build history primer: "+err.Error())
			}
			// Replace the prior bridge without stacking it into the persona.
			spec.HistoryPrimer = primer
		}
		if spec.AntigravityConfig == nil {
			if err := s.stateStore.WriteAgentRuntimeIdentity(target); err != nil {
				return apiError(runtime.CodeInternal, "persist identity: "+err.Error())
			}
		}
		return nil
	})
	if stopErr != nil {
		s.failSwitch(w, id, "stop failed target: "+stopErr.Error())
		return
	}
	if ae != nil {
		s.rollbackSwitch(w, agent, prev, previousSnapshot, terminalCutover, errors.New(ae.Message))
		return
	}
	if terminalCutover && resumeID != "" {
		// Native history is claimed only for the exact requested conversation.
		if row, err := s.stateStore.ReadRunning(id); err != nil || row.Interface != target.Interface || row.SessionID != resumeID {
			if stopErr := s.stopFailedStart(id); stopErr != nil {
				s.failSwitch(w, id, "stop unconfirmed switch target: "+stopErr.Error())
				return
			}
			s.rollbackSwitch(w, agent, prev, previousSnapshot, terminalCutover, errors.New("the target did not confirm the requested native conversation"))
			return
		}
	}
	if terminalCutover {
		if err := s.stateStore.DeleteTerminalSwitch(id); err != nil {
			if stopErr := s.stopFailedStart(id); stopErr != nil {
				s.failSwitch(w, id, "stop unpublished switch target: "+stopErr.Error())
				return
			}
			s.rollbackSwitch(w, agent, prev, previousSnapshot, terminalCutover, errors.New("could not commit terminal switch checkpoint"))
			return
		}
	}
	if usePrimer {
		if err := appendBackendSwitchMarker(s.registry, id, agent.Backend+"/"+agent.Model, target.Backend+"/"+target.Model, time.Now().UTC()); err != nil {
			// The target is already active: keep it, and say exactly that
			// rather than implying no switch happened (TS-03.R73). No raw
			// storage error crosses the API.
			s.log.Error("append backend switch marker", "agent", id, "err", err)
			writeAPIError(w, apiError(runtime.CodeInternal, "Switched to "+target.Backend+"/"+target.Model+
				", but the switch could not be recorded in the conversation history. Refresh before taking another action."))
			return
		}
	}

	// The identity write + the resume's running/status writes already published
	// state_update via the runtime's state-touch, so the card re-renders.
	running, _ := s.stateStore.ReadRunning(id)
	writeJSON(w, http.StatusOK, switchRuntimeResponse{
		AgentID: id, Interface: target.Interface, Backend: target.Backend, Model: target.Model, Effort: target.Effort,
		Running: ptrRunning(running), HistoryHandoff: handoff, Worktree: func() *worktreeStartNotice {
			if worktreeNotice.Recreated {
				return &worktreeNotice
			}
			return nil
		}(),
	})
}

// rollbackSwitch re-launches the previous identity after a failed Resume (§5.4).
// If rollback also fails, it leaves the status row at error and returns 500
// switch_failed.
//
// A terminal cutover reports a rollback only after the exact source returns:
// the same interface, native conversation and driver on a fresh generation
// (FS-01.R26/R28, TS-04.R135). Anything else is settled and the original
// archive kept with the failure reason.
func (s *Server) rollbackSwitch(w http.ResponseWriter, prevAgent state.Agent, previous state.RunningEntry, previousSnapshot state.SessionSnapshot, exact bool, cause error) {
	prevSessionID := previous.SessionID
	rollbackCtx, cancel := context.WithTimeout(s.lifetime, switchRollbackTimeout)
	defer cancel()
	// A target that got as far as its transcript replaced the session snapshot.
	// Put the previous selection and native session back together before the
	// rollback start, which may fail before it writes a snapshot of its own.
	restored := previousSnapshot
	if prevAgent.Interface == "terminal" {
		restored.TerminalDriver = effectiveTerminalDriver(previous.Driver)
	}
	if prevSessionID != "" {
		restored.LastSessionID = prevSessionID // the ID the rollback start resumes
	}
	if err := s.stateStore.RestoreSwitchSource(prevAgent, restored); err != nil {
		s.failSwitch(w, prevAgent.AgentID, "restore identity: "+err.Error())
		return
	}
	// The transcript's last session record rebuilds the row on reindex and
	// carries the search metadata; supersede the target's there too.
	if err := s.appendRestoredSessionMeta(prevAgent, restored); err != nil {
		s.log.Warn("record restored switch source", "agent_id", prevAgent.AgentID, "err", err)
	}
	// Compose from the pre-switch snapshot: a target startup may already have
	// written its own metadata (bridge, launch object, contract) before failing.
	ae, stopErr := s.startRuntimeClaimed(rollbackCtx, false, func() (runtime.LaunchSpec, *runtime.APIError) {
		spec, ae := s.composeSwitchSpecFrom(rollbackCtx, prevAgent, prevSessionID, previousSnapshot, nil, frozenSwitchRuntime(previousSnapshot))
		if ae != nil {
			return runtime.LaunchSpec{}, apiError(ae.Code, "recompose previous: "+ae.Message)
		}
		if prevAgent.Interface == "terminal" {
			spec.Driver = effectiveTerminalDriver(previous.Driver)
		}
		return spec, nil
	}, nil)
	if stopErr != nil {
		s.failSwitch(w, prevAgent.AgentID, "stop failed rollback: "+stopErr.Error())
		return
	}
	if ae != nil {
		s.failSwitch(w, prevAgent.AgentID, ae.Message)
		return
	}
	if exact || frozenSwitchRuntime(previousSnapshot).source != "" {
		row, err := s.stateStore.ReadRunning(prevAgent.AgentID)
		if err != nil || row.Interface != prevAgent.Interface || row.SessionID != prevSessionID ||
			row.Generation == "" || row.Generation == previous.Generation ||
			(prevAgent.Interface == "terminal" && row.Driver != restored.TerminalDriver) {
			if err := s.stopFailedStart(prevAgent.AgentID); err != nil {
				s.failSwitch(w, prevAgent.AgentID, "stop unconfirmed rollback: "+err.Error())
				return
			}
			if err := s.stateStore.RestoreSwitchSource(prevAgent, restored); err != nil {
				s.failSwitch(w, prevAgent.AgentID, "restore archive after unconfirmed rollback: "+err.Error())
				return
			}
			if err := s.appendRestoredSessionMeta(prevAgent, restored); err != nil {
				s.log.Warn("record restored switch source", "agent_id", prevAgent.AgentID, "err", err)
			}
			if err := s.stateStore.DeleteTerminalSwitch(prevAgent.AgentID); err != nil {
				s.log.Warn("commit restored switch archive", "agent_id", prevAgent.AgentID, "err", err)
			}
			s.failSwitch(w, prevAgent.AgentID, "rollback did not confirm the source interface, driver and conversation; the original conversation is kept: "+cause.Error())
			return
		}
	}
	if err := s.stateStore.DeleteTerminalSwitch(prevAgent.AgentID); err != nil {
		s.failSwitch(w, prevAgent.AgentID, "could not commit the restored switch checkpoint")
		return
	}
	s.logSwitchFailure(prevAgent.AgentID, runtime.CodeSwitchFailedRolledBack, cause.Error())
	writeAPIError(w, apiError(runtime.CodeSwitchFailedRolledBack, "switch failed, rolled back to previous runtime: "+cause.Error()))
}

// logSwitchFailure writes the one correlated record for a switch that answers
// with a server-side failure (INV 22): agent, operation, typed code, bounded reason.
func (s *Server) logSwitchFailure(agentID, code, reason string) {
	s.log.Warn("switch runtime failed", "agent_id", agentID, "operation", "switch-runtime", "code", code, "reason", clipDetail(reason))
}

// appendRestoredSessionMeta commits the previous selection as the stopped
// agent's newest session record, through the same journal and index path a
// start uses.
func (s *Server) appendRestoredSessionMeta(a state.Agent, snap state.SessionSnapshot) error {
	data, err := json.Marshal(runtime.RestoredSessionMeta(a, snap))
	if err != nil {
		return err
	}
	_, err = s.registry.AppendHistory(a.AgentID, runtime.CommitRequest{Event: runtime.Event{
		Type: runtime.EvSessionMeta, Data: data, Ts: runtime.EventTime(time.Now()),
	}})
	return err
}

// failSwitch records the unrecoverable state (status error) and returns 500
// switch_failed; the agent is recoverable via archive resume (§5.4).
func (s *Server) failSwitch(w http.ResponseWriter, agentID, detail string) {
	s.logSwitchFailure(agentID, runtime.CodeSwitchFailed, detail)
	if st, err := s.stateStore.ReadStatus(agentID); err == nil {
		st.State = state.ComposeChatStatus(state.ChatProcessFailed, state.ConversationTurn{}, false)
		st.Detail = "switch failed: " + clipDetail(detail)
		st.BusySince = nil
		_ = s.stateStore.WriteStatus(st)
		if _, terr := s.stateMgr.Touch(agentID); terr != nil {
			s.log.Debug("touch after failed switch", "agent", agentID, "err", terr)
		}
	}
	writeAPIError(w, apiError(runtime.CodeSwitchFailed, detail))
}

// validateSwitchTarget checks the target identity is launchable — the frozen
// session snapshot exists and the target backend/model are known — without any
// registration side effects, so the switch can reject a bad request before it
// stops the live agent. composeSwitchSpec repeats these lookups (and does the
// registration) once the old artifacts are cleaned.
func (s *Server) stopSwitchSource(requestCtx, stopCtx context.Context, agent state.Agent, prev state.RunningEntry, snap state.SessionSnapshot, terminalCutover bool, checks ...func(context.Context) error) *runtime.APIError {
	for _, check := range checks {
		if check != nil {
			release := s.lockAntigravityStartAuthority()
			defer release()
			break
		}
	}
	for _, check := range checks {
		if check == nil {
			continue
		}
		if err := check(requestCtx); err != nil {
			var ae *runtime.APIError
			if errors.As(err, &ae) {
				return ae
			}
			return apiError(runtime.CodeConflict, "Antigravity Switch preflight was canceled.")
		}
	}
	id := agent.AgentID
	current, err := s.stateStore.ReadRunning(id)
	if err != nil || current.Generation != prev.Generation || current.SessionID != prev.SessionID || current.Driver != prev.Driver {
		return apiError(runtime.CodeConflict, "source execution changed during switch preflight")
	}
	if requestCtx.Err() != nil || s.lifetime.Err() != nil {
		return apiError(runtime.CodeConflict, "Switch was canceled before source stop.")
	}
	if terminalCutover {
		if prev.SessionID != "" {
			snap.LastSessionID = prev.SessionID
		}
		snap.TerminalDriver = effectiveTerminalDriver(prev.Driver)
		if agent.Interface != "terminal" {
			snap.TerminalDriver = ""
		}
		if err := s.stateStore.SaveTerminalSwitch(state.TerminalSwitchCheckpoint{
			Source: agent, Snapshot: snap, Generation: prev.Generation,
		}); err != nil {
			return apiError(runtime.CodeInternal, "could not record the source terminal switch checkpoint")
		}
	}
	err = s.registry.Stop(stopCtx, id)
	action := "stop current runtime: "
	if errors.Is(err, runtime.ErrNoHandle) {
		err = s.reapOrphanRuntime(id)
		action = "reap orphan runtime: "
	}
	if err != nil {
		if terminalCutover && runtime.ProcessStopRefused(err) {
			if clearErr := s.stateStore.DeleteTerminalSwitch(id); clearErr != nil {
				s.log.Error("clear refused terminal switch", "agent_id", id, "err", clearErr)
				return apiError(runtime.CodeInternal, "Switch was refused and its checkpoint could not be cleared. Use Stop to complete recovery.")
			}
		}
		return orphanReapAPIError(action, err)
	}
	return nil
}

func (s *Server) validateSwitchTarget(target state.Agent) *runtime.APIError {
	return s.validateSwitchTargetFor(context.Background(), target, "", nil, nil)
}

type switchRuntimeSelection struct {
	source, identity, path string
}

func frozenSwitchRuntime(snap state.SessionSnapshot) switchRuntimeSelection {
	if c := snap.ExecutionContract; c != nil && c.BackendType == "antigravity-acp" {
		return switchRuntimeSelection{source: c.ProviderRuntimeSource, identity: c.ProviderRuntimeIdentity}
	}
	return switchRuntimeSelection{}
}

func switchProvider(be config.Backend, model config.Model, pin *switchRuntimeSelection) (map[string]string, providerexec.Selection, *runtime.APIError) {
	if pin != nil && pin.source != "" {
		if be.Type != "antigravity-acp" {
			return nil, providerexec.Selection{}, apiError(runtime.CodeProviderExecutableInvalid, "The admitted Antigravity backend changed.")
		}
		be.ProviderMode = config.ProviderModeInstalled
		if pin.source == providerexec.SourceBundled {
			be.ProviderMode = config.ProviderModeBundled
		}
	}
	env, sel, ae := providerLaunchLayer(be, model)
	if ae != nil || pin == nil || be.Type != "antigravity-acp" {
		return env, sel, ae
	}
	identity := sel.AntigravityExecutionIdentity()
	if identity == "" || (pin.source != "" && (pin.source != sel.Source || pin.identity != identity)) {
		return nil, sel, apiError(runtime.CodeProviderExecutableInvalid, "The admitted Antigravity executable changed. Repair the selected source in Settings.")
	}
	*pin = switchRuntimeSelection{source: sel.Source, identity: identity, path: sel.Path}
	return env, sel, nil
}

func (s *Server) validateSwitchTargetFor(ctx context.Context, target state.Agent, resumeID string, cutover *func(context.Context) error, pin *switchRuntimeSelection) *runtime.APIError {
	snap, err := s.stateStore.ReadSession(target.AgentID)
	if err != nil {
		if errors.Is(err, state.ErrNotFound) {
			return apiError(runtime.CodeValidation, "no persisted session to switch")
		}
		return apiError(runtime.CodeInternal, err.Error())
	}
	backends, err := s.configStore.ReadBackends()
	if err != nil {
		if errors.Is(err, config.ErrNotFound) || errors.Is(err, config.ErrCorrupt) {
			backends = config.DefaultBackends()
		} else {
			return apiError(runtime.CodeInternal, "read backends: "+err.Error())
		}
	}
	be, ok := backends.Backends[target.Backend]
	if !ok {
		return apiError(runtime.CodeInvalidField, "unknown backend: "+target.Backend)
	}
	if _, ok := be.Models[target.Model]; !ok {
		return apiError(runtime.CodeInvalidField, "unknown model: "+target.Model)
	}
	if err := config.ValidateModelEffort(be, be.Models[target.Model], target.Effort); err != nil {
		return apiError(runtime.CodeInvalidField, err.Error())
	}
	// An undecidable legacy selection refuses before the source runtime stops
	// (FS-01.R53); the rollback composer would refuse it too.
	model := be.Models[target.Model]
	contract, ae := continuedContract(snap, target, be, model, false)
	if ae != nil {
		return ae
	}
	// Only claude-acp supports the terminal interface; reject a terminal switch to
	// any other backend rather than land a statusless agent that drops the composed
	// spec (mirrors the launch guard, §6 capability honesty).
	// Antigravity terminal directions and restore plans are admitted on
	// their resolved drivers by antigravitySwitchAdmission.
	if target.Interface == "terminal" && be.Type != "antigravity-acp" {
		if ae := s.terminalAdmission(target.Backend, target.Model, be.Type, terminal.ChatToTerminal, ""); ae != nil {
			return ae
		}
	}
	// A missing target provider must not stop the working runtime (TS-04.R71).
	providerEnv, provider, ae := switchProvider(be, model, pin)
	if ae != nil {
		return ae
	}
	if be.Type == "antigravity-acp" && target.Interface == "chat" {
		revision, ae := s.switchAntigravitySetup(ctx, target, &snap, be, contract)
		if ae != nil {
			return ae
		}
		if contract.Setup.Provider == "antigravity" {
			resourceDir, ae := s.ensureProjectResources(target.Project)
			if ae != nil {
				return ae
			}
			snap.LastSessionID, snap.ExecutionContract = resumeID, contract
			spec := s.applyKnowledgeOverlay(s.launchSpecFromSelection(startSpec{
				agent: target, session: snap, backend: be, model: model, provider: provider,
				providerEnv: providerEnv, resourceDir: resourceDir,
			}, s.hookEnv(target, mintHookToken())))
			return s.preflightAntigravityConfig(ctx, &spec, revision, be, cutover)
		}
		if cutover != nil && snap.Backend != target.Backend {
			*cutover = func(ctx context.Context) error {
				sources, err := s.readConfigSources()
				if err != nil {
					return s.internalSourceError("config source: recheck Switch authority", err)
				}
				if _, bound := sources.Sources[target.Backend]; bound {
					return staleAntigravityBinding()
				}
				return ctx.Err()
			}
		}
	}
	// Nor may a bound Claude target whose child would read another profile.
	return s.preflightClaudeChildProfile(context.Background(), be.Type, snap.LaunchConfig, s.quotaCheckEnv(be, be.Models[target.Model], providerEnv))
}

// composeSwitchSpec builds the resume LaunchSpec for the target identity from the
// frozen session snapshot (cwd/system_prompt/skip_permissions/add_dirs) plus the
// target backend/model env, minting a fresh hook token and MCP registration
// (mirrors handleResume). Switch overrides only backend/model/interface; the
// permission policy and add_dirs stay frozen to the original launch (§12.4).
func (s *Server) composeSwitchSpec(target state.Agent, resumeID string) (runtime.LaunchSpec, *runtime.APIError) {
	return s.composeSwitchSpecContext(context.Background(), target, resumeID, nil)
}

func (s *Server) composeSwitchSpecContext(ctx context.Context, target state.Agent, resumeID string, notice *worktreeStartNotice, pinned ...switchRuntimeSelection) (runtime.LaunchSpec, *runtime.APIError) {
	snap, err := s.stateStore.ReadSession(target.AgentID)
	if errors.Is(err, state.ErrNotFound) {
		return runtime.LaunchSpec{}, apiError(runtime.CodeValidation, "no persisted session to switch")
	}
	if err != nil {
		return runtime.LaunchSpec{}, apiError(runtime.CodeInternal, err.Error())
	}
	return s.composeSwitchSpecFrom(ctx, target, resumeID, snap, notice, pinned...)
}

// composeSwitchSpecFrom builds the switch/rollback spec from an explicit
// snapshot. Rollback passes the previous identity's pre-switch snapshot, so a
// failed target start cannot leak its metadata into the restored runtime.
func (s *Server) composeSwitchSpecFrom(ctx context.Context, target state.Agent, resumeID string, snap state.SessionSnapshot, notice *worktreeStartNotice, pinned ...switchRuntimeSelection) (runtime.LaunchSpec, *runtime.APIError) {
	backends, err := s.configStore.ReadBackends()
	if err != nil {
		if errors.Is(err, config.ErrNotFound) || errors.Is(err, config.ErrCorrupt) {
			backends = config.DefaultBackends()
		} else {
			return runtime.LaunchSpec{}, apiError(runtime.CodeInternal, "read backends: "+err.Error())
		}
	}
	be, ok := backends.Backends[target.Backend]
	if !ok {
		return runtime.LaunchSpec{}, apiError(runtime.CodeInvalidField, "unknown backend: "+target.Backend)
	}
	model, ok := be.Models[target.Model]
	if !ok {
		return runtime.LaunchSpec{}, apiError(runtime.CodeInvalidField, "unknown model: "+target.Model)
	}
	// Same identity continues the frozen selection; a new backend/model is an
	// explicit catalogue choice (TS-01.R40).
	contract, ae := continuedContract(snap, target, be, model, false)
	if ae != nil {
		return runtime.LaunchSpec{}, ae
	}
	revision, ae := s.switchAntigravitySetup(ctx, target, &snap, be, contract)
	if ae != nil {
		return runtime.LaunchSpec{}, ae
	}

	// validateSwitchTarget already proved the provider selectable before the
	// stop; re-resolve here because this is the actual process start.
	var pin *switchRuntimeSelection
	if len(pinned) != 0 {
		pin = &pinned[0]
	}
	providerEnv, provider, pae := switchProvider(be, model, pin)
	if pae != nil {
		return runtime.LaunchSpec{}, pae
	}
	// Resolve the working directory through the one shared step before any
	// registration side effect (TS-01.R26, TS-12.R4). Switch keeps the frozen
	// snapshot cwd for the same reason resume does.
	checkout, wae := s.resolveStartCheckout(ctx, target.AgentID, target.Project, snap.WorkspaceID, snap.Cwd)
	if wae != nil {
		return runtime.LaunchSpec{}, wae
	}
	if checkout.Recreated && notice != nil {
		*notice = worktreeStartNotice{Recreated: true, Branch: checkout.Branch, Warning: checkout.Warning}
	}
	// Ensure the shared-resources directory before any registration side effect
	// (FS-11.R6/R9). add_dirs/prompt carry over from the frozen snapshot; the env
	// var is recomposed here (INV §2).
	resourceDir, rae := s.ensureProjectResources(target.Project)
	if rae != nil {
		return runtime.LaunchSpec{}, rae
	}

	snap.LastSessionID = resumeID
	snap.Effort, snap.Fast, snap.ExecutionContract = target.Effort, target.Fast, contract
	return s.buildLaunchSpec(startSpec{
		ctx: ctx, sourceRevision: revision,
		agent: target, session: snap, backend: be, model: model, provider: provider,
		providerEnv: providerEnv, resourceDir: resourceDir,
	})
}

func (s *Server) switchAntigravitySetup(ctx context.Context, agent state.Agent, snap *state.SessionSnapshot, be config.Backend, contract *state.ExecutionContract) (string, *runtime.APIError) {
	if be.Type != "antigravity-acp" || agent.Interface != "chat" || contract.Setup.Provider == "antigravity" || snap.Backend == agent.Backend {
		return "", nil
	}
	project, err := s.configStore.ReadProject(agent.Project)
	if err != nil {
		return "", apiError(runtime.CodeSourceInvalid, "The project scope is unavailable.")
	}
	project.Cwd = snap.Cwd
	raw, fed, ae := s.composeFederation(ctx, agent.Backend, launchRequest{Project: agent.Project, Model: agent.Model}, be, project, agent.Model)
	if ae != nil {
		return "", ae
	}
	snap.LaunchConfig = raw
	if fed == nil {
		return "", nil
	}
	contract.Setup = fed.setup
	return fed.revision, nil
}

// cancelAndWait cancels the in-flight turn and waits up to timeout for the agent
// to leave the busy state (best-effort; the streamed events are already persisted).
func (s *Server) cancelAndWait(ctx context.Context, id string, timeout time.Duration) {
	_, _ = s.registry.Cancel(ctx, id)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		st, err := s.stateStore.ReadStatus(id)
		if err != nil || st.State != "busy" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (s *Server) backendType(backendID string) string {
	backends, err := s.configStore.ReadBackends()
	if err != nil {
		backends = config.DefaultBackends()
	}
	if be, ok := backends.Backends[backendID]; ok {
		return be.Type
	}
	return ""
}

func (s *Server) switchPrimerTokenBudget() int {
	cfg := s.cfg
	if fromDisk, err := s.configStore.ReadConfig(); err == nil {
		cfg = fromDisk
	}
	if cfg.Switch.PrimerTokenBudget <= 0 || cfg.Switch.PrimerTokenBudget > defaultPrimerTokenBudget {
		return defaultPrimerTokenBudget
	}
	return cfg.Switch.PrimerTokenBudget
}

func (s *Server) acquireSwitch(id string) bool {
	s.switchMu.Lock()
	defer s.switchMu.Unlock()
	if s.switching[id] {
		return false
	}
	s.switching[id] = true
	return true
}

func (s *Server) releaseSwitch(id string) {
	s.switchMu.Lock()
	delete(s.switching, id)
	s.switchMu.Unlock()
}

func ptrRunning(r state.RunningEntry) *state.RunningEntry {
	if r.AgentID == "" {
		return nil
	}
	return &r
}

func clipDetail(s string) string {
	if len(s) <= 120 {
		return s
	}
	return s[:120]
}
