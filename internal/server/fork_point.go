package server

import (
	"encoding/json"
	"errors"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/transcript"
)

// cloneRequest is Clone's optional turn boundary (TS-03.R86). An empty body is
// today's Clone at the latest completed turn.
type cloneRequest struct {
	ThroughSeq     int64 `json:"through_seq"`
	ComposeFromSeq int64 `json:"compose_from_seq"`
}

// forkAffordance is the turn-specific half of Edit/Fork from here eligibility,
// computed from the stored fork point (TS-03.R86, TS-04.R110). Clone's own
// refusals (busy, terminal, no native session) stay on the agent's clone
// affordance. Nil for any event that is not a root turn_end.
func forkAffordance(ev runtime.Event, sessions forkSessions) *runtime.ForkAffordance {
	if ev.Type != runtime.EvTurnEnd || ev.ActivityID != "" {
		return nil
	}
	outcome, _, _ := runtime.DecodeTurnEnd(ev)
	reason := ""
	switch fp := ev.ForkPoint; {
	case outcome != runtime.TurnCompleted:
		reason = runtime.ForkReasonNotTurnBoundary
	case fp != nil && fp.Copied:
		reason = runtime.ForkReasonCopiedTurn
	case fp == nil:
		reason = runtime.ForkReasonNoForkPoint
	case !sessions.holds(fp.SessionID, ev.Seq):
		reason = runtime.ForkReasonOtherSession
	case !runtime.ForkPointAdapterVerified(fp.AdapterName, fp.AdapterVersion):
		reason = runtime.ForkReasonUnverifiedAdapter
	default:
		return &runtime.ForkAffordance{Available: true}
	}
	return &runtime.ForkAffordance{Reason: reason}
}

// forkTarget is the turn's own half of Fork from here eligibility, shared by
// transcript markers and clone admission (TS-03.R91, TS-04.R128): the turn
// must have completed, and a fork at the following turn's cursor must be able
// to prove its replay ends at the turn's recorded reply. Nil for any event
// that is not a root turn_end.
func forkTarget(ev runtime.Event) *runtime.ForkTarget {
	if ev.Type != runtime.EvTurnEnd || ev.ActivityID != "" {
		return nil
	}
	out := &runtime.ForkTarget{}
	if outcome, _, _ := runtime.DecodeTurnEnd(ev); outcome != runtime.TurnCompleted {
		out.Plain.Reason, out.Cursor.Reason = runtime.ForkReasonNotTurnBoundary, runtime.ForkReasonNotTurnBoundary
		return out
	}
	out.Plain.Available = true
	if ev.ForkPoint == nil || ev.ForkPoint.Fingerprint == "" {
		out.Cursor.Reason = runtime.ForkReasonNoReplyIdentity
	} else {
		out.Cursor.Available = true
	}
	return out
}

// Rewind Edit reasons (FS-01.R63), shown as the action's description.
const (
	editReasonNoRewind      = "This agent's runtime cannot rewind its conversation; update the adapter to edit later messages. Fork from here on the previous reply instead."
	editReasonNoRewindPoint = "The provider marked no rewind point for this message, for example because it was sent before Chuck recorded rewind points. Fork from here on the previous reply instead."
	editReasonSlashMessage  = "The provider marks no rewind point for a message that starts with /. Fork from here on the previous reply instead."
	editReasonCompaction    = "The provider cannot rewind past a context compaction or a cleared context. Fork from here on the previous reply instead."
	editReasonStalePoint    = "The provider no longer recognizes this message's rewind point. Fork from here on the previous reply instead."
	editReasonRefused       = "The provider refused to rewind this conversation."
	editReasonOtherSession  = "This message belongs to an earlier provider session that a runtime switch replaced."
)

// pointAffordance is the provider point before a root turn (TS-04.R126):
// whether a fork there and an in-place rewind of the turn's message are
// possible. Nil for any event that is not a root turn_end.
func pointAffordance(ev runtime.Event, sessions forkSessions) *runtime.PointAffordance {
	if ev.Type != runtime.EvTurnEnd || ev.ActivityID != "" {
		return nil
	}
	out := &runtime.PointAffordance{}
	var c state.TurnCursor
	var ok bool
	if ev.TurnStartSeq > 0 && sessions.cursor != nil {
		c, ok = sessions.cursor(ev.TurnStartSeq)
	}
	switch {
	case ev.TurnStartSeq == 0 || !ok:
		out.Fork.Reason, out.Rewind.Reason = runtime.ForkReasonNoCursor, editReasonNoRewindPoint
	case c.SessionID != sessions.current:
		out.Fork.Reason, out.Rewind.Reason = runtime.ForkReasonOtherSession, editReasonOtherSession
	default:
		out.Fork.Available = c.Fork
		if !c.Fork {
			out.Fork.Reason = runtime.ForkReasonNoCursor
		}
		out.Rewind.Available = c.Rewind
		if !c.Rewind {
			out.Rewind.Reason = editReasonNoRewindPoint
		}
	}
	if !sessions.rewind {
		out.Rewind = runtime.ForkAffordance{Reason: editReasonNoRewind}
	}
	return out
}

// forkSessions are the native sessions a recorded fork point may name: the
// current one, and each older session a committed Edit continued for the
// turns it kept (TS-04.R113). Forking such a point forks its own session;
// the fork's replay fingerprint still proves the turn. cursor and rewind
// are the conversation's selectable points and the runtime's rewind report.
type forkSessions struct {
	antigravity *state.AntigravityHistoryRoutes
	priorEnds   map[int64]runtime.Event
	current     string
	lineage     []state.EditLineageStep // newest first
	cursor      func(int64) (state.TurnCursor, bool)
	rewind      bool
}

// holds reports whether a fork point in session at seq is in the current
// conversation's provider context.
func (f forkSessions) holds(session string, seq int64) bool {
	if session == "" {
		return false
	}
	chain := f.current
	for _, step := range f.lineage {
		if session == chain {
			return true
		}
		if step.CandidateSession == chain && seq < step.KeptBefore {
			chain = step.OldSession
		}
	}
	return session == chain
}

// currentForkSessions reads the agent's fork sessions; empty when unknown.
func (s *Server) currentForkSessions(agentID string, fullHistory bool) forkSessions {
	snap, err := s.stateStore.ReadSession(agentID)
	if err != nil {
		return forkSessions{}
	}
	out := s.forkSessionsFor(agentID, snap.LastSessionID)
	out.rewind = snap.RuntimeCapabilities.SessionRewind
	running, _ := s.stateStore.ReadRunning(agentID)
	out.antigravity = s.antigravityHistoryRoutes(snap, snap.Backend, snap.Model, running.Generation)
	if out.antigravity != nil {
		out.rewind = out.antigravity.LaterEdit
		if out.rewind {
			// Retain only consecutive root-boundary evidence. Transcript replay
			// and current cursors are still owned by the existing readers.
			var prior runtime.Event
			ends := map[int64]runtime.Event{}
			err := transcript.ForEachFile(s.configStore.Home(), agentID, transcript.ReadOptions{}, func(ev runtime.Event) error {
				if ev.Type == runtime.EvTurnEnd && ev.ActivityID == "" {
					if prior.Seq != 0 {
						ends[ev.Seq] = prior
					}
					prior = ev
				}
				return nil
			})
			if err == nil {
				out.priorEnds = ends
			}
		}
	}
	if fullHistory {
		// The unwindowed desktop response can use every cursor in one read.
		cursors, err := s.stateStore.ActiveTurnCursors(agentID)
		if err != nil {
			s.log.Warn("read turn cursors", "agent", agentID, "err", err)
		}
		out.cursor = func(seq int64) (state.TurnCursor, bool) {
			c, ok := cursors[seq]
			return c, ok
		}
		return out
	}
	out.cursor = func(seq int64) (state.TurnCursor, bool) {
		c, err := s.stateStore.ActiveTurnCursor(agentID, seq)
		if err != nil && !errors.Is(err, state.ErrNotFound) {
			s.log.Warn("read turn cursor", "agent", agentID, "seq", seq, "err", err)
		}
		return c, err == nil
	}
	return out
}

func (s *Server) forkSessionsFor(agentID, current string) forkSessions {
	lineage, err := s.stateStore.EditLineage(agentID)
	if err != nil {
		s.log.Warn("read edit lineage", "agent", agentID, "err", err)
	}
	return forkSessions{current: current, lineage: lineage}
}

// forkSource is the session a fork at point starts from: the point's own
// session, which forkSessions.holds already related to the current one.
func forkSource(point *runtime.ForkPoint, current string) string {
	if point != nil && point.SessionID != "" {
		return point.SessionID
	}
	return current
}

// decorateTurnEnd marks a root turn_end with its fork, point and target affordances
// and decoded outcome for clients, on live events and transcript reads alike
// (TS-01.R42).
func (s *Server) decorateTurnEnd(ev *runtime.Event, sessions forkSessions) {
	ev.Fork = forkAffordance(*ev, sessions)
	ev.Point = pointAffordance(*ev, sessions)
	ev.Target = forkTarget(*ev)
	if ev.Point != nil && sessions.antigravity != nil {
		reason := antigravityFirstEditReason(sessions.antigravity, *ev, ev.TurnStartSeq, sessions.current)
		ev.Point.FirstEdit = &runtime.ForkAffordance{Available: reason == "", Reason: reason}
		if !sessions.antigravity.LaterEdit {
			ev.Point.Rewind = runtime.ForkAffordance{Reason: state.AntigravityLaterEditUnavailable}
		} else if ev.Point.Rewind.Available {
			cursor, _ := sessions.cursor(ev.TurnStartSeq)
			_, proven := antigravityRewindEvidence(sessions.antigravity, sessions.current, sessions.priorEnds[ev.Seq], *ev, cursor)
			if !proven {
				ev.Point.Rewind = runtime.ForkAffordance{Reason: state.AntigravityBoundaryUnavailable}
			}
		}
		if _, ok := antigravityBoundary(*ev, sessions.current, sessions.antigravity.Binding); ok {
			ev.Target.Cursor = runtime.ForkAffordance{Available: true}
		} else {
			ev.Target.Plain = runtime.ForkAffordance{Reason: state.AntigravityBoundaryUnavailable}
			ev.Target.Cursor = ev.Target.Plain
		}
		if sessions.antigravity.ResumeRequired {
			gate := runtime.ForkAffordance{Reason: state.AntigravityResumeRequired}
			ev.Point.FirstEdit, ev.Point.Rewind, ev.Target.Plain, ev.Target.Cursor = &gate, gate, gate, gate
		}
	}
	decorateTurnOutcome(ev)
}

func decorateTurnOutcome(ev *runtime.Event) {
	ev.Outcome = ""
	if ev.Type == runtime.EvTurnEnd && ev.ActivityID == "" {
		outcome, _, _ := runtime.DecodeTurnEnd(*ev)
		ev.Outcome = outcome.Label()
	}
}

// publishHistory sends one committed event to live clients. A live root
// turn_end carries the same fork affordance and decoded outcome as a transcript
// read (TS-03.R86, TS-01.R42).
func (s *Server) publishHistory(ev runtime.Event) {
	if ev.Type == runtime.EvTurnEnd && ev.ActivityID == "" {
		s.decorateTurnEnd(&ev, s.currentForkSessions(ev.AgentID, false))
	}
	s.eventBus.PublishRuntimeEvent(ev)
}

// composeText returns the person's message at seq when it is the first root
// prompt after the boundary, ok false otherwise.
func composeTextAfter(prefixEvents []runtime.Event, boundary, seq int64) (string, bool) {
	for _, ev := range prefixEvents {
		if ev.Seq <= boundary || ev.ActivityID != "" || ev.Type != runtime.EvUserPrompt {
			continue
		}
		if ev.Seq != seq {
			return "", false
		}
		var p runtime.UserPromptData
		if json.Unmarshal(ev.Data, &p) != nil {
			return "", false
		}
		return p.Text, true
	}
	return "", false
}

// nextRootPrompt returns the first root person message after seq, if any:
// the message that began the turn following the boundary.
func nextRootPrompt(events []runtime.Event, seq int64) (runtime.Event, bool) {
	for _, ev := range events {
		if ev.Seq > seq && ev.ActivityID == "" && ev.Type == runtime.EvUserPrompt {
			return ev, true
		}
	}
	return runtime.Event{}, false
}
