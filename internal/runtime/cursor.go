package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// Provider conversation points (TS-04.R126) and the AIR in-place rewind that
// consumes them (TS-04.R127). Cursor ids stay inside this package and the
// state record; callers name a Chuck transcript sequence.

// rewindMethod is the AIR extension method both pinned adapters implement.
const rewindMethod = "_session/rewind"

// rewindTimeout bounds one rewind call; a lost answer is resolved by read-back.
const rewindTimeout = 2 * time.Minute

// maxReplayCursors bounds the cursor ids one load replay remembers.
const maxReplayCursors = 4096

// liveCursor is the first cursor announced for the executing root turn.
type liveCursor struct {
	id           string
	fork, rewind bool
	sessionID    string
}

// cursorUpdate is the standard `cursor_update` session update.
type cursorUpdate struct {
	SessionID string `json:"sessionId"`
	Update    struct {
		CursorID     string `json:"cursorId"`
		Capabilities struct {
			Fork   json.RawMessage `json:"fork"`
			Rewind json.RawMessage `json:"rewind"`
		} `json:"capabilities"`
	} `json:"update"`
}

func decodeCursorUpdate(params json.RawMessage) (cursorUpdate, bool) {
	var u cursorUpdate
	if json.Unmarshal(params, &u) != nil || u.Update.CursorID == "" || len(u.Update.CursorID) > state.MaxCursorBytes {
		return cursorUpdate{}, false
	}
	return u, true
}

// beginTurnCursor starts attribution for the root turn begun by the person
// message recorded at promptSeq.
func (as *agentState) beginTurnCursor(promptSeq int64) {
	as.mu.Lock()
	defer as.mu.Unlock()
	as.turn.promptSeq, as.turn.cursor, as.turn.cursorVoid = promptSeq, nil, false
}

// observeCursorLocked retains the first live cursor of the current root turn
// on the current native session; a second, different one voids the point.
// Caller holds mu.
func (as *agentState) observeCursorLocked(sessionID string, params json.RawMessage) {
	if as.turn.promptSeq == 0 || as.turn.cursorVoid || sessionID == "" || sessionID != as.sessionID {
		return
	}
	u, ok := decodeCursorUpdate(params)
	if !ok {
		return
	}
	next := &liveCursor{id: u.Update.CursorID, fork: isObject(u.Update.Capabilities.Fork),
		rewind: isObject(u.Update.Capabilities.Rewind), sessionID: sessionID}
	switch {
	case as.turn.cursor == nil:
		as.turn.cursor = next
	case as.turn.cursor.id != next.id:
		as.turn.cursor, as.turn.cursorVoid = nil, true
	}
}

// takeTurnCursorLocked ends the root turn's attribution and returns its point,
// nil when none was announced or it was voided. Caller holds mu.
func (as *agentState) takeTurnCursorLocked() *state.TurnCursor {
	cur, seq := as.turn.cursor, as.turn.promptSeq
	as.turn.promptSeq, as.turn.cursor, as.turn.cursorVoid = 0, nil, false
	if cur == nil || seq == 0 {
		return nil
	}
	return &state.TurnCursor{AgentID: as.agentID, PromptSeq: seq, CursorID: cur.id, Fork: cur.fork, Rewind: cur.rewind, SessionID: cur.sessionID}
}

// ActiveForkCursor snapshots the fork-capable cursor of the exact root turn
// still running. Completed turns use their durable cursor rows instead.
func (c *ChatRuntime) ActiveForkCursor(agentID string, promptSeq int64) (state.TurnCursor, bool) {
	as, err := c.lookup(agentID)
	if err != nil {
		return state.TurnCursor{}, false
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	cur := as.turn.cursor
	if !as.turn.turnActive || as.turn.promptSeq != promptSeq || as.turn.cursorVoid ||
		cur == nil || !cur.fork || cur.sessionID != as.sessionID {
		return state.TurnCursor{}, false
	}
	return state.TurnCursor{AgentID: agentID, PromptSeq: promptSeq, CursorID: cur.id,
		Fork: true, Rewind: cur.rewind, SessionID: cur.sessionID}, true
}

// observeReplayCursorLocked remembers a cursor the load replay announced, so
// read-back can tell whether a rewound turn is still present. Caller holds mu.
func (as *agentState) observeReplayCursorLocked(params json.RawMessage) {
	u, ok := decodeCursorUpdate(params)
	if !ok {
		return
	}
	if as.replayCursors == nil {
		as.replayCursors = map[string]bool{}
	}
	if as.replayCursors[u.Update.CursorID] {
		return
	}
	if len(as.replayCursors) >= maxReplayCursors {
		as.replayCursorsIncomplete = true
		return
	}
	as.replayCursors[u.Update.CursorID] = true
}

// ReplayEnd is what the latest session/load replay of a generation showed:
// the fingerprint of its last agent message and the cursors it announced.
// Loaded is false when the start opened no stored conversation.
type ReplayEnd struct {
	Generation  string
	Loaded      bool
	Fingerprint string
	Cursors     map[string]bool
	// CursorsIncomplete means the collector dropped at least one cursor.
	CursorsIncomplete bool
}

// ReplayEnd returns the running generation's load replay summary.
func (c *ChatRuntime) ReplayEnd(agentID string) (ReplayEnd, error) {
	as, err := c.lookup(agentID)
	if err != nil {
		return ReplayEnd{}, err
	}
	as.mu.Lock()
	defer as.mu.Unlock()
	out := ReplayEnd{Generation: as.generation, Loaded: as.replayLoaded, Fingerprint: as.replayEnd,
		Cursors: map[string]bool{}, CursorsIncomplete: as.replayCursorsIncomplete}
	for id := range as.replayCursors {
		out.Cursors[id] = true
	}
	return out, nil
}

// Rewind outcomes (TS-04.R127).
type RewindOutcome int

const (
	// RewindApplied: the provider answered {rewound:true}.
	RewindApplied RewindOutcome = iota
	// RewindRefused: the provider definitely changed nothing.
	RewindRefused
	// RewindUnknown: the answer was lost; only read-back decides.
	RewindUnknown
)

// Provider refusal kinds mapped to FS-01.R63 reasons by the caller.
const (
	RewindReasonBusy        = "busy"
	RewindReasonCompaction  = "compaction"
	RewindReasonUnsupported = "unsupported"
	RewindReasonStalePoint  = "stale"
	RewindReasonRefused     = "refused"
)

// RewindResult is one rewind call's classified outcome.
type RewindResult struct {
	Outcome RewindOutcome
	Reason  string // a RewindReason* constant for RewindRefused
	Detail  string // bounded diagnostic for RewindUnknown
}

// ErrRewindUnavailable: the running generation cannot rewind this session.
var ErrRewindUnavailable = errors.New("runtime: this agent's runtime cannot rewind its conversation")

// Rewind sends `_session/rewind` for the agent's current native session and
// classifies the answer. Only the generation that sent it decides: an answer
// arriving after that generation was replaced or stopped is unknown (INV §23).
func (c *ChatRuntime) Rewind(ctx context.Context, agentID, sessionID, cursorID string) (RewindResult, error) {
	return c.rewind(ctx, agentID, sessionID, cursorID, "", nil)
}

func (c *ChatRuntime) RewindAntigravity(ctx context.Context, agentID, sessionID, cursorID, requestID string, evidence *AntigravityRewind) (RewindResult, error) {
	return c.rewind(ctx, agentID, sessionID, cursorID, requestID, evidence)
}

func (c *ChatRuntime) rewind(ctx context.Context, agentID, sessionID, cursorID, requestID string, evidence *AntigravityRewind) (RewindResult, error) {
	as, err := c.lookup(agentID)
	if err != nil {
		return RewindResult{}, err
	}
	check := func() error {
		as.mu.Lock()
		defer as.mu.Unlock()
		if as.stopping || as.stopped || !as.caps.SessionRewind || sessionID == "" || as.sessionID != sessionID {
			return ErrRewindUnavailable
		}
		if !rewindEvidenceAllows(as.caps.AntigravityHistory, evidence, sessionID, requestID) {
			return ErrRewindUnavailable
		}
		return nil
	}
	if check() != nil {
		return RewindResult{}, ErrRewindUnavailable
	}
	generation := as.generation
	callCtx, cancel := context.WithTimeout(ctx, rewindTimeout)
	defer cancel()
	params := map[string]any{"sessionId": sessionID, "cursorId": cursorID}
	var beforeWrite func() error
	if evidence != nil {
		params["conversationOnly"] = true
		params["_meta"] = map[string]any{"chuckHistory": map[string]any{
			"version": 1, "attemptId": requestID, "expectedHead": evidence.Uncut, "expectedBoundary": evidence.Cut,
		}}
		beforeWrite = check
	}
	res, callErr := as.transport.CallBeforeWrite(callCtx, rewindMethod, params, beforeWrite)
	if errors.Is(callErr, ErrRewindUnavailable) {
		return RewindResult{}, ErrRewindUnavailable
	}
	if still, err := c.lookup(agentID); err != nil || still != as || still.generation != generation {
		return RewindResult{Outcome: RewindUnknown, Detail: "the runtime was replaced before the rewind answered"}, nil
	}
	if evidence == nil {
		return classifyRewind(res, callErr), nil
	}
	return classifyAntigravityRewind(res, callErr, as.historyQualification.Scope, sessionID, requestID, *evidence), nil
}

func rewindEvidenceAllows(route *state.AntigravityHistoryRoutes, evidence *AntigravityRewind, sessionID, requestID string) bool {
	if route == nil && evidence == nil {
		return true
	}
	return route != nil && evidence != nil && requestID != "" && route.LaterEdit &&
		route.Binding == evidence.Binding && evidence.Valid(sessionID)
}

func classifyAntigravityRewind(res json.RawMessage, callErr error, scope, sessionID, requestID string, evidence AntigravityRewind) RewindResult {
	var answer struct {
		Rewound bool `json:"rewound"`
	}
	receipt := readHistoryReceipt(res)
	if callErr == nil && receipt.matches(scope, requestID, sessionID) && json.Unmarshal(res, &answer) == nil {
		if !answer.Rewound && receipt.NoEffect && receipt.Boundary == evidence.Uncut {
			return RewindResult{Outcome: RewindRefused, Reason: RewindReasonRefused}
		}
		if answer.Rewound && !receipt.NoEffect && receipt.Boundary == evidence.Cut {
			return RewindResult{Outcome: RewindApplied}
		}
	}
	return RewindResult{Outcome: RewindUnknown, Detail: "Antigravity did not confirm the exact conversation cut"}
}

func classifyRewind(res json.RawMessage, callErr error) RewindResult {
	var rpcErr *rpcError
	if errors.As(callErr, &rpcErr) {
		switch rpcErr.Code {
		case -32601:
			return RewindResult{Outcome: RewindRefused, Reason: RewindReasonUnsupported}
		case -32602:
			return RewindResult{Outcome: RewindRefused, Reason: RewindReasonStalePoint}
		case -32002:
			return RewindResult{Outcome: RewindRefused, Reason: RewindReasonRefused}
		}
		return RewindResult{Outcome: RewindUnknown, Detail: "rewind error"}
	}
	if callErr != nil {
		return RewindResult{Outcome: RewindUnknown, Detail: "rewind answer lost"}
	}
	var body struct {
		Rewound *bool  `json:"rewound"`
		Reason  string `json:"reason"`
	}
	if json.Unmarshal(res, &body) != nil || body.Rewound == nil {
		return RewindResult{Outcome: RewindUnknown, Detail: "malformed rewind answer"}
	}
	if *body.Rewound {
		return RewindResult{Outcome: RewindApplied}
	}
	switch body.Reason {
	case "busy", "backgroundWork":
		return RewindResult{Outcome: RewindRefused, Reason: RewindReasonBusy}
	case "beforeCompaction", "clearedContext":
		return RewindResult{Outcome: RewindRefused, Reason: RewindReasonCompaction}
	}
	return RewindResult{Outcome: RewindRefused, Reason: RewindReasonRefused}
}
