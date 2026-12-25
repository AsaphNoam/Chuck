package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// Later-turn Edit rewinds the agent's current provider session in place
// (FS-01.R63, TS-04.R127). The source generation stays the owner; nothing is
// staged. A sent rewind is resolved by the provider's answer or, when that is
// lost, by reading the conversation back through the ordinary load replay.

// Rewinding edit reasons (FS-01.R63).
const (
	editReasonRewindUnconfirmed = "Chuck could not confirm whether the provider applied this edit. Resume the agent to check the conversation; Archive and Delete remain available."
	editReasonRewindUnresolved  = "The provider's conversation matches neither the original nor the edited history. Resume the agent to check again; Archive and Delete remain available."
	editReasonRewindStopped     = "The agent was stopped while the provider was applying the edit. Resume the agent to check the conversation."
	editReasonRewindApplied     = "the provider kept the original conversation."
	editReasonRewindNeedsChat   = "Resume in chat to check the edited conversation first; the terminal cannot show whether the provider applied the edit."
	editReasonNotSent           = "The edit was saved, but your replacement could not be sent. Send it again to continue."
)

// rewindingGate refuses Clone, Fork from here and switch runtime while a sent
// rewind is unresolved (TS-04.R127).
func (s *Server) rewindingGate(id string) *runtime.APIError {
	rec, err := s.stateStore.OpenEdit(id)
	if err == nil && rec.Phase == state.EditRewinding {
		return apiError(runtime.CodeTransitionInProgress, state.EditReasonRewinding)
	}
	if err != nil && !errors.Is(err, state.ErrNotFound) {
		return apiError(runtime.CodeInternal, "read edit")
	}
	return nil
}

// rewindPoint returns the selected message's own turn cursor when the
// runtime and the provider can rewind there, or the reason they cannot.
func (s *Server) rewindPoint(id string, snap state.SessionSnapshot, messageSeq int64, text string) (state.TurnCursor, *runtime.APIError) {
	if !snap.RuntimeCapabilities.SessionRewind {
		return state.TurnCursor{}, editUnavailable(editReasonNoRewind)
	}
	cursor, err := s.stateStore.ActiveTurnCursor(id, messageSeq)
	switch {
	case errors.Is(err, state.ErrNotFound) && strings.HasPrefix(strings.TrimSpace(text), "/"):
		return state.TurnCursor{}, editUnavailable(editReasonSlashMessage)
	case errors.Is(err, state.ErrNotFound):
		return state.TurnCursor{}, editUnavailable(editReasonNoRewindPoint)
	case err != nil:
		return state.TurnCursor{}, apiError(runtime.CodeInternal, "read rewind point")
	case cursor.SessionID != snap.LastSessionID:
		return state.TurnCursor{}, editUnavailable(editReasonOtherSession)
	case !cursor.Rewind:
		return state.TurnCursor{}, editUnavailable(editReasonNoRewindPoint)
	}
	return cursor, nil
}

// rewindRefusalReason maps a definite provider refusal (TS-04.R127).
func rewindRefusalReason(kind string) string {
	switch kind {
	case runtime.RewindReasonBusy:
		return state.EditReasonBackground
	case runtime.RewindReasonCompaction:
		return editReasonCompaction
	case runtime.RewindReasonUnsupported:
		return editReasonNoRewind
	case runtime.RewindReasonStalePoint:
		return editReasonStalePoint
	}
	return editReasonRefused
}

// runRewindEdit sends the durable rewind and dispatches the replacement on
// the same provider session once the provider confirms it.
func (s *Server) runRewindEdit(ctx context.Context, ctl *editControl, agent state.Agent, snap state.SessionSnapshot, rec state.EditTransition, plan editPlan, msg runtime.Message) {
	id, requestID := agent.AgentID, rec.RequestID
	wasRunning := s.registry.Owns(id)
	// abort ends the edit before or after a definite refusal, restoring the
	// agent's prior stopped condition when Edit started it.
	abort := func(reason string) {
		ctl.mu.Lock()
		stopped := ctl.stop
		ctl.mu.Unlock()
		switch {
		case stopped:
			reason = "the agent was stopped before the edit was applied."
		case errors.Is(ctx.Err(), context.Canceled):
			reason = "the edit was cancelled before it was applied."
		}
		s.log.Warn("rewind edit aborted", "agent", id, "request_id", requestID, "reason", clipDetail(reason))
		if !wasRunning && !stopped {
			s.stopEditRuntime(id)
		}
		if err := s.stateStore.AbortEdit(id, requestID, "Nothing was changed: "+reason); err != nil {
			s.log.Error("abort edit", "agent", id, "request_id", requestID, "err", err)
		}
		s.touchState(id)
	}
	// A stopped chat first resumes its own session under the reservation.
	if !wasRunning {
		if err := s.startEditRuntime(ctx, agent, snap); err != nil {
			abort(err.Error())
			return
		}
	}
	if editBeforeDecision != nil {
		editBeforeDecision(ctx, id)
	}
	// Persist rewinding before the rewind leaves Chuck (INV §15); from here
	// Cancel cannot withdraw it and only the answer or read-back decides.
	ctl.mu.Lock()
	if ctx.Err() != nil {
		ctl.mu.Unlock()
		abort(ctx.Err().Error())
		return
	}
	var beginErr error
	if plan.rewindHistory != nil {
		raw, _ := json.Marshal(plan.rewindHistory)
		beginErr = s.stateStore.BeginRewindWithHistory(id, requestID, plan.rewind.CursorID, plan.from, plan.through, string(raw), wasRunning)
	} else {
		beginErr = s.stateStore.BeginRewind(id, requestID, plan.rewind.CursorID, plan.from, plan.through)
	}
	if beginErr != nil {
		ctl.mu.Unlock()
		abort("record the rewind: " + beginErr.Error())
		return
	}
	ctl.sent = true
	ctl.mu.Unlock()
	s.log.Info("edit rewinding", "agent", id, "request_id", requestID)
	s.touchState(id)
	chat := s.registry.Chat()
	var result runtime.RewindResult
	var err error
	if plan.rewindHistory != nil {
		result, err = chat.RewindAntigravity(ctx, id, plan.rewind.SessionID, plan.rewind.CursorID, requestID, plan.rewindHistory)
	} else {
		result, err = chat.Rewind(ctx, id, plan.rewind.SessionID, plan.rewind.CursorID)
	}
	if err != nil {
		// Nothing was sent: the live generation cannot rewind this session.
		reason := editReasonRefused
		if errors.Is(err, runtime.ErrRewindUnavailable) {
			reason = editReasonNoRewind
		}
		abort(reason)
		return
	}
	stoppedWhileRewinding := func() bool {
		if !ctl.stop || plan.rewindHistory == nil {
			return false
		}
		_ = s.stateStore.DeferRewindToResume(id, requestID)
		_ = s.stateStore.SetEditReason(id, requestID, editReasonRewindStopped)
		return true
	}
	switch result.Outcome {
	case runtime.RewindRefused:
		ctl.mu.Lock()
		stopped := stoppedWhileRewinding()
		ctl.mu.Unlock()
		if stopped {
			s.touchState(id)
			return
		}
		abort(rewindRefusalReason(result.Reason))
		return
	case runtime.RewindUnknown:
		s.log.Warn("rewind answer unknown", "agent", id, "request_id", requestID, "detail", result.Detail)
		ctl.mu.Lock()
		stopped := ctl.stop
		ctl.readingBack = !stopped
		ctl.mu.Unlock()
		if stopped {
			if plan.rewindHistory != nil {
				_ = s.stateStore.DeferRewindToResume(id, requestID)
			}
			_ = s.stateStore.SetEditReason(id, requestID, editReasonRewindStopped)
			s.touchState(id)
			return
		}
		readCtx, cancel := context.WithTimeout(context.Background(), editStartTimeout)
		defer cancel()
		s.stopEditRuntime(id)
		if err := s.startEditRuntime(readCtx, agent, snap); err != nil {
			if plan.rewindHistory != nil {
				_ = s.stateStore.DeferRewindToResume(id, requestID)
			}
			_ = s.stateStore.SetEditReason(id, requestID, editReasonRewindUnconfirmed)
			s.touchState(id)
			return
		}
		ctl.mu.Lock()
		if stoppedWhileRewinding() {
			ctl.mu.Unlock()
			s.touchState(id)
			return
		}
		phase := s.decideRewindFromReplay(id, requestID)
		ctl.decided = phase == state.EditCommitted
		ctl.mu.Unlock()
		switch phase {
		case state.EditCommitted:
		case state.EditAborted:
			if !wasRunning {
				s.stopEditRuntime(id)
			}
			return
		default:
			if plan.rewindHistory != nil {
				_ = s.stateStore.DeferRewindToResume(id, requestID)
			}
			s.stopEditRuntime(id)
			return
		}
	default:
		ctl.mu.Lock()
		if stoppedWhileRewinding() {
			ctl.mu.Unlock()
			s.touchState(id)
			return
		}
		revision, err := s.stateStore.DecideEdit(id, requestID, plan.from, plan.through, plan.rewind.SessionID)
		ctl.decided = err == nil
		ctl.mu.Unlock()
		if err != nil {
			// The provider already rewound; read-back on the next start decides.
			s.log.Error("record rewind decision", "agent", id, "request_id", requestID, "err", err)
			_ = s.stateStore.SetEditReason(id, requestID, editReasonRewindUnconfirmed)
			s.stopEditRuntime(id)
			s.touchState(id)
			return
		}
		s.log.Info("edit committing", "agent", id, "request_id", requestID, "revision", revision)
	}
	ctl.mu.Lock()
	ctl.decided = true
	ctl.mu.Unlock()
	if editAfterDecision != nil {
		editAfterDecision(id)
	}
	if err := s.completeEditRevision(id, requestID); err != nil {
		// Complete the decision as a restart would and offer the undispatched
		// replacement back (TS-02.R69); the provider session stays running.
		s.log.Error("complete edit revision", "agent", id, "request_id", requestID, "err", err)
		if rec, err := s.stateStore.ReadEdit(id, requestID); err == nil {
			s.recoverEdit(rec)
			if done, err := s.stateStore.ReadEdit(id, requestID); err == nil && done.Phase == state.EditCommitted && done.Reason == "" {
				_ = s.stateStore.SetEditReason(id, requestID, editReasonNotSent)
			}
		}
		// A completion that still failed holds the agent's input: stop the
		// agent so Resume finishes it before admitting work.
		if done, err := s.stateStore.ReadEdit(id, requestID); err != nil || done.Open() {
			_ = s.stateStore.SetEditReason(id, requestID, editReasonRewindUnfinished)
			s.stopEditRuntime(id)
		}
		s.touchState(id)
		return
	}
	ctl.mu.Lock()
	stopped := ctl.stop
	ctl.mu.Unlock()
	if stopped {
		if rec, err := s.stateStore.ReadEdit(id, requestID); err == nil {
			s.releaseUndispatchedEdit(rec)
		}
		s.touchState(id)
		return
	}
	s.dispatchEdit(ctx, id, requestID, msg)
}

// startEditRuntime starts the agent's own stored session through the ordinary
// start path; the caller holds the lifecycle claim and the edit reservation.
func (s *Server) startEditRuntime(ctx context.Context, agent state.Agent, snap state.SessionSnapshot) error {
	id := agent.AgentID
	if ae := s.acquireAgentStart(agent.Project, id); ae != nil {
		return errors.New(ae.Message)
	}
	defer s.releaseAgentStart(agent.Project, id)
	ae, stopErr := s.startRuntimeClaimed(ctx, id, false, func() (runtime.LaunchSpec, *runtime.APIError) {
		return s.composeSwitchSpecFrom(ctx, agent, snap.LastSessionID, snap, nil)
	}, nil)
	if stopErr != nil {
		return stopErr
	}
	if ae != nil {
		return errors.New(ae.Message)
	}
	return nil
}

// stopEditRuntime stops and tears down the agent's runtime, best-effort.
func (s *Server) stopEditRuntime(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), editStartTimeout)
	defer cancel()
	if err := s.registry.Stop(ctx, id); err != nil && !errors.Is(err, runtime.ErrNoHandle) {
		s.log.Error("stop edit runtime", "agent", id, "err", err)
	}
	s.teardownAgentRegistration(id, "")
}

// decideRewindFromReplay resolves a rewinding edit from the running
// generation's load replay (TS-04.R127): ending at the selected turn's reply
// aborts it; ending at the preceding turn's reply without the selected turn's
// cursor commits it; anything else stays rewinding with an actionable reason.
// When both replies have the same text, the ending fits both histories, so
// only cursors decide: the selected turn's cursor aborts, and its absence
// commits only when the replay announced an earlier turn's cursor and so
// demonstrably carries them. It returns the resulting phase.
func (s *Server) decideRewindFromReplay(id, requestID string) string {
	rec, err := s.stateStore.ReadEdit(id, requestID)
	if err != nil || rec.Phase != state.EditRewinding {
		return rec.Phase
	}
	unresolved := func() string {
		_ = s.stateStore.SetEditReason(id, requestID, editReasonRewindUnresolved)
		s.touchState(id)
		return state.EditRewinding
	}
	var uncut, cut bool
	if rec.RewindHistory != "" {
		var evidence runtime.AntigravityRewind
		if json.Unmarshal([]byte(rec.RewindHistory), &evidence) != nil {
			return unresolved()
		}
		uncut, cut = s.registry.Chat().AntigravityRewindReadBack(id, rec.OldSession, evidence)
	} else {
		snap, err := s.stateStore.ReadSession(id)
		if err != nil || snap.RuntimeCapabilities.AntigravityHistory != nil ||
			snap.ExecutionContract != nil && snap.ExecutionContract.BackendType == antigravityHistoryBackend {
			return unresolved()
		}
		end, err := s.registry.Chat().ReplayEnd(id)
		if err != nil || !end.Loaded {
			return unresolved()
		}
		selected, previous := rewindFingerprints(s.configStore.Home(), id, rec.MessageSeq)
		selectedShown := end.Cursors[rec.RewindCursor]
		alike := selected == previous
		uncut = selected != "" && end.Fingerprint == selected && (!alike || selectedShown)
		cut = previous != "" && end.Fingerprint == previous && !selectedShown && !end.CursorsIncomplete &&
			(!alike || s.replayShowsEarlierCursor(id, rec, end))
	}
	switch {
	case uncut:
		if err := s.stateStore.AbortEdit(id, requestID, "Nothing was changed: "+editReasonRewindApplied); err != nil {
			s.log.Error("abort read-back edit", "agent", id, "err", err)
			return unresolved()
		}
		s.touchState(id)
		return state.EditAborted
	case cut:
		revision, err := s.stateStore.DecideEdit(id, requestID, rec.ReplacesFrom, rec.ReplacesThrough, rec.OldSession)
		if err != nil {
			s.log.Error("record read-back decision", "agent", id, "request_id", requestID, "err", err)
			return unresolved()
		}
		s.log.Info("edit committing after read-back", "agent", id, "request_id", requestID, "revision", revision)
		return state.EditCommitted
	}
	return unresolved()
}

// replayShowsEarlierCursor reports whether the replay announced the cursor of
// an active turn before the selected one in the edited session, which shows
// that the replay carries cursors, so the selected cursor's absence means its
// turn is gone.
func (s *Server) replayShowsEarlierCursor(id string, rec state.EditTransition, end runtime.ReplayEnd) bool {
	cursors, err := s.stateStore.ActiveTurnCursors(id)
	if err != nil {
		s.log.Warn("read turn cursors for read-back", "agent", id, "err", err)
		return false
	}
	for seq, c := range cursors {
		if seq < rec.MessageSeq && c.SessionID == rec.OldSession && end.Cursors[c.CursorID] {
			return true
		}
	}
	return false
}

// rewindFingerprints returns the recorded final reply fingerprints of the
// turn begun at messageSeq and of the active root turn before it.
func rewindFingerprints(home, id string, messageSeq int64) (selected, previous string) {
	events, err := transcript.ReadFile(home, id, transcript.ReadOptions{})
	if err != nil {
		return "", ""
	}
	for _, ev := range events {
		if ev.ActivityID != "" || ev.Type != runtime.EvTurnEnd || ev.ForkPoint == nil {
			continue
		}
		switch {
		case ev.Seq < messageSeq:
			previous = ev.ForkPoint.Fingerprint
		case selected == "":
			selected = ev.ForkPoint.Fingerprint
		}
	}
	return selected, previous
}

// rewindAwaitsReadBack reports whether an open edit's rewind is settled only
// by reading back the chat session it was sent to (TS-04.R127).
func rewindAwaitsReadBack(rec state.EditTransition) bool {
	return rec.RewindCursor != "" && (rec.Phase == state.EditRewinding || rec.Phase == state.EditCommitting || rec.Phase == state.EditCommitted)
}

// requireChatForRewindReadBack refuses a start into any interface but chat
// while a rewind awaits read-back: only a chat session/load replay can prove
// the provider's history, so a terminal start must not run or persist
// (TS-04.R127).
func (s *Server) requireChatForRewindReadBack(id, iface string) *runtime.APIError {
	if iface == "chat" {
		return nil
	}
	return s.rewindReadBackGate(id)
}

// rewindReadBackGate refuses a runtime change while an open rewind still
// needs its chat read-back or completion, including a committed decision
// whose completion failed (TS-04.R127).
func (s *Server) rewindReadBackGate(id string) *runtime.APIError {
	rec, err := s.stateStore.OpenEdit(id)
	if errors.Is(err, state.ErrNotFound) {
		return nil
	}
	if err != nil {
		return apiError(runtime.CodeInternal, "read edit")
	}
	if !rewindAwaitsReadBack(rec) {
		return nil
	}
	return apiError(runtime.CodeTransitionInProgress, editReasonRewindNeedsChat)
}

// readBackRewindOnStart settles an open edit with no running worker after an
// ordinary resume started the agent's session, before any work is admitted.
// A rewinding edit is read back (TS-04.R127). A committed decision, from
// that read-back or left by an earlier failed completion, finishes through
// TS-02.R69's completion and its single recovery submission. An unresolved
// history or an unfinished completion stops the agent again and fails the
// resume, so Resume retries. The caller holds the lifecycle claim.
func (s *Server) readBackRewindOnStart(ctx context.Context, id string) *runtime.APIError {
	rec, err := s.stateStore.OpenEdit(id)
	if errors.Is(err, state.ErrNotFound) {
		return nil
	}
	if err != nil {
		return apiError(runtime.CodeInternal, "read edit")
	}
	// Only a rewind keeps the session this resume started; a candidate-session
	// edit's completion would select a session other than the running one.
	if !rewindAwaitsReadBack(rec) {
		return nil
	}
	fail := func(reason string) *runtime.APIError {
		if ae := s.stopAgentClaimed(ctx, id); ae != nil {
			s.log.Warn("stop unsettled edit", "agent", id, "err", ae.Message)
		}
		return apiError(runtime.CodeTransitionInProgress, reason)
	}
	chat := s.registry.Chat()
	if err := chat.ReserveEdit(id, rec.RequestID); err != nil {
		s.stopEditRuntime(id)
		return apiError(runtime.CodeTransitionInProgress, editReasonRewindUnconfirmed)
	}
	defer chat.ReleaseEdit(id, rec.RequestID)
	if rec.Phase == state.EditRewinding {
		switch s.decideRewindFromReplay(id, rec.RequestID) {
		case state.EditCommitted:
		case state.EditRewinding:
			return fail(editReasonRewindUnresolved)
		default:
			return nil
		}
	}
	if err := s.completeEditRevision(id, rec.RequestID); err != nil {
		s.log.Error("complete edit on resume", "agent", id, "request_id", rec.RequestID, "err", err)
		_ = s.stateStore.SetEditReason(id, rec.RequestID, editReasonRewindUnfinished)
		s.touchState(id)
		return fail(editReasonRewindUnfinished)
	}
	if done, err := s.stateStore.ReadEdit(id, rec.RequestID); err == nil && done.Open() {
		s.releaseUndispatchedEdit(done)
	}
	if done, err := s.stateStore.ReadEdit(id, rec.RequestID); err != nil || done.Open() {
		s.log.Error("release edit on resume", "agent", id, "request_id", rec.RequestID, "err", err)
		_ = s.stateStore.SetEditReason(id, rec.RequestID, editReasonRewindUnfinished)
		s.touchState(id)
		return fail(editReasonRewindUnfinished)
	}
	s.touchState(id)
	return nil
}
