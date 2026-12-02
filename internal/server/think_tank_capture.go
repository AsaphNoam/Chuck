package server

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// Room activity capture (TS-14.R10). While a room attempt runs, the normalized
// events of exactly its generation and executing turn are copied into
// room-owned storage as they arrive. Private prompts, assistant prose and
// reasoning are not copied; the contribution is the staged submission.

// thinkTankLiveActivityLimit bounds one think_tank_activity SSE payload; a
// larger record is announced and refetched over REST (TS-14.R16, INV §16).
const thinkTankLiveActivityLimit = 256 << 10

type thinkTankCapture struct {
	roomID, attemptID, generation, turnID string
	agentName, project, cwd               string
	opening                               bool
	// internal names Chuck's own tool calls in this turn, so their results
	// are projected as receipts too.
	internal map[string]bool
	// failed records a storage failure; the turn then cannot publish.
	failed bool
}

var thinkTankCapturedTypes = map[string]bool{
	runtime.EvToolCall: true, runtime.EvToolCallUpdate: true, runtime.EvToolResult: true, runtime.EvDiff: true,
	runtime.EvPermissionRequest: true, runtime.EvPermissionResolved: true, runtime.EvError: true,
	// A held question is room attention like a permission (FS-03.R128); secret
	// answers are already hidden in the event (TS-02.R71).
	runtime.EvQuestionRequest: true, runtime.EvQuestionResolved: true,
	runtime.EvActivityStarted: true, runtime.EvActivityState: true,
}

func (s *Server) beginThinkTankCapture(agentID string, a state.ThinkTankAttempt, name, project string) {
	cwd := ""
	if snap, err := s.stateStore.ReadSession(agentID); err == nil {
		cwd = snap.Cwd
	}
	s.thinkTankCaptureMu.Lock()
	c := &thinkTankCapture{
		roomID: a.RoomID, attemptID: a.AttemptID, generation: a.Generation, turnID: a.TurnID,
		agentName: name, project: project, cwd: cwd, opening: a.Turn == state.ThinkTankTurnOpening,
		internal: map[string]bool{},
	}
	// Retain the attempt workspace even when its contribution has no tools.
	// The shared renderer omits session_meta, but file links can resolve its source.
	_, err := s.stateStore.AppendThinkTankActivity(state.ThinkTankActivity{
		RoomID: a.RoomID, AttemptID: a.AttemptID, AgentID: agentID, AgentName: name,
		Project: project, Cwd: cwd, Generation: a.Generation, TurnID: a.TurnID,
		Payload: `{"type":"session_meta"}`,
	}, runtime.EvSessionMeta)
	c.failed = err != nil
	s.thinkTankCaptures[agentID] = c
	s.thinkTankCaptureMu.Unlock()
}

// endThinkTankCapture removes the capture owned by exactly this turn and
// reports whether its storage failed.
func (s *Server) endThinkTankCapture(agentID, generation, turnID string) (failed bool) {
	s.thinkTankCaptureMu.Lock()
	defer s.thinkTankCaptureMu.Unlock()
	c := s.thinkTankCaptures[agentID]
	if c == nil || c.generation != generation || c.turnID != turnID {
		return false
	}
	delete(s.thinkTankCaptures, agentID)
	return c.failed
}

// thinkTankAttemptKey names exactly one room attempt by its owner identity.
type thinkTankAttemptKey struct{ agentID, generation, turnID string }

// abandonThinkTankStart compensates an admitted room turn that never reached
// its provider. Failed storage compensation retains the ordinary sweep owner.
func (s *Server) abandonThinkTankStart(agentID string, begun *state.ThinkTankAttempt, cause error) {
	if begun == nil {
		return
	}
	s.endThinkTankCapture(agentID, begun.Generation, begun.TurnID)
	reason := "The room turn could not start."
	if cause != nil {
		reason = "The room turn could not start: " + cause.Error()
	}
	if f, err := s.failThinkTankAttempt(agentID, begun.Generation, begun.TurnID, reason); err == nil {
		s.publishThinkTankUpdate(f.Detail)
	}
}

// failThinkTankAttempt fails exactly this attempt, retaining the failure in
// memory until its idempotent transition commits or the attempt is otherwise
// terminal. A retained failure is monotonic: it fences finalization and keeps
// its first reason, and the sweep retries it (TS-14.R6, R10).
func (s *Server) failThinkTankAttempt(agentID, generation, turnID, reason string) (state.ThinkTankFinish, error) {
	key := thinkTankAttemptKey{agentID, generation, turnID}
	s.thinkTankCaptureMu.Lock()
	if retained, ok := s.thinkTankFailures[key]; ok {
		reason = retained
	} else {
		s.thinkTankFailures[key] = reason
	}
	s.thinkTankCaptureMu.Unlock()
	finish, err := s.stateStore.FailThinkTankAttempt(agentID, generation, turnID, reason)
	if err == nil || errors.Is(err, state.ErrNotFound) {
		s.thinkTankCaptureMu.Lock()
		delete(s.thinkTankFailures, key)
		s.thinkTankCaptureMu.Unlock()
	}
	return finish, err
}

// retainedThinkTankFailure reports the uncommitted failure of exactly this attempt.
func (s *Server) retainedThinkTankFailure(agentID, generation, turnID string) (string, bool) {
	s.thinkTankCaptureMu.Lock()
	defer s.thinkTankCaptureMu.Unlock()
	reason, ok := s.thinkTankFailures[thinkTankAttemptKey{agentID, generation, turnID}]
	return reason, ok
}

// retryThinkTankFailures retries each retained failure from the room sweep, so
// the obligation does not depend on a repeated terminal event.
func (s *Server) retryThinkTankFailures() {
	s.thinkTankCaptureMu.Lock()
	keys := make([]thinkTankAttemptKey, 0, len(s.thinkTankFailures))
	for key := range s.thinkTankFailures {
		keys = append(keys, key)
	}
	s.thinkTankCaptureMu.Unlock()
	for _, key := range keys {
		finish, err := s.failThinkTankAttempt(key.agentID, key.generation, key.turnID, "")
		if err == nil {
			s.publishThinkTankUpdate(finish.Detail)
		} else if !errors.Is(err, state.ErrNotFound) {
			s.log.Debug("retry think tank attempt failure", "agent", key.agentID, "err", err)
		}
	}
}

// captureThinkTankEvent runs on the runtime event sink, so capture order is
// emission order. Events without the attempt's exact generation and turn are
// never guessed into a room (TS-14.R4). Room output needs a committed canonical
// source: any uncommitted event of the attempt's turn, including its turn_end,
// fails the capture monotonically, so finishThinkTankTurn fails or holds the
// attempt instead of accepting unsupported output (TS-01.R39, TS-04.R100).
func (s *Server) captureThinkTankEvent(obs runtime.Observation) {
	ev := obs.Event
	if ev.TurnID == "" || (obs.Committed() && !thinkTankCapturedTypes[ev.Type]) {
		return
	}
	s.thinkTankCaptureMu.Lock()
	defer s.thinkTankCaptureMu.Unlock()
	c := s.thinkTankCaptures[ev.AgentID]
	if c == nil || c.generation != ev.Generation || c.turnID != ev.TurnID || c.failed {
		return
	}
	if !obs.Committed() {
		s.log.Warn("think tank source event not committed", "room", c.roomID, "seq", ev.Seq, "outcome", obs.Outcome)
		c.failed = true
		return
	}
	payload, err := json.Marshal(map[string]any{
		"type": ev.Type, "seq": ev.Seq, "ts": ev.Ts, "activity_id": ev.ActivityID,
		"parent_activity_id": ev.ParentActivityID, "data": s.projectThinkTankData(c, ev),
	})
	if err != nil {
		c.failed = true
		return
	}
	rec, err := s.stateStore.AppendThinkTankActivity(state.ThinkTankActivity{
		RoomID: c.roomID, AttemptID: c.attemptID, AgentID: ev.AgentID, AgentName: c.agentName,
		Project: c.project, Cwd: c.cwd, Generation: c.generation, TurnID: c.turnID,
		SourceSeq: ev.Seq, Payload: string(payload),
	}, ev.Type)
	if err != nil {
		if !errors.Is(err, state.ErrThinkTankStale) {
			s.log.Warn("capture think tank activity", "room", c.roomID, "err", err)
			c.failed = true
		}
		return
	}
	// Blind openings are not offered on the live stream before publication.
	if !c.opening {
		s.eventBus.Publish("think_tank_activity", nil, thinkTankActivityLive(rec))
	}
}

func (s *Server) isChuckTool(name string) bool {
	for _, tool := range s.messaging.ToolNames() {
		if name == tool || strings.HasSuffix(name, "__"+tool) {
			return true
		}
	}
	return false
}

// chuckToolOf returns whichever of a call's name or title names a Chuck tool.
// ACP adapters that report only a kind as the name put the tool in the title.
func (s *Server) chuckToolOf(name, title string) string {
	for _, candidate := range []string{name, title} {
		if s.isChuckTool(candidate) {
			return candidate
		}
	}
	return ""
}

// projectThinkTankData is the shared public projector for Chuck's own tool
// calls: action and outcome only. Their raw arguments and results can carry
// turn tokens, read receipts, repeated peer bodies or private mail, context
// and task payloads, none of which may enter room rows, REST or SSE (R10).
func (s *Server) projectThinkTankData(c *thinkTankCapture, ev runtime.Event) any {
	switch ev.Type {
	case runtime.EvToolCall:
		var d runtime.ToolCallData
		if json.Unmarshal(ev.Data, &d) == nil {
			if tool := s.chuckToolOf(d.Name, d.Title); tool != "" {
				c.internal[d.ToolCallID] = true
				return runtime.ToolCallData{ToolCallID: d.ToolCallID, Name: d.Name, Title: chuckToolReceipt(tool),
					Args: json.RawMessage(`{}`), Status: d.Status}
			}
		}
	case runtime.EvToolCallUpdate:
		// A streamed call's input arrives here (TS-04.R98); Chuck's own stays withheld.
		var d runtime.ToolCallUpdateData
		if json.Unmarshal(ev.Data, &d) == nil {
			tool := s.chuckToolOf(d.Name, d.Title)
			if tool != "" || c.internal[d.ToolCallID] {
				c.internal[d.ToolCallID] = true
				receipt := "" // empty keeps the call's receipt title
				if tool != "" {
					receipt = chuckToolReceipt(tool)
				}
				return runtime.ToolCallUpdateData{ToolCallID: d.ToolCallID, Name: d.Name, Title: receipt, Args: json.RawMessage(`{}`)}
			}
		}
	case runtime.EvToolResult:
		var d runtime.ToolResultData
		if json.Unmarshal(ev.Data, &d) == nil && c.internal[d.ToolCallID] {
			return runtime.ToolResultData{ToolCallID: d.ToolCallID, Status: d.Status, Content: json.RawMessage(`null`)}
		}
	case runtime.EvPermissionRequest:
		var d runtime.PermissionRequestData
		if json.Unmarshal(ev.Data, &d) == nil && s.isChuckTool(d.Name) {
			d.Args, d.Reason = json.RawMessage(`{}`), ""
			return d
		}
	}
	return ev.Data
}

func chuckToolReceipt(name string) string {
	switch {
	case strings.HasSuffix(name, "read_think_tank"):
		return "Read the room"
	case strings.HasSuffix(name, "submit_think_tank_turn"):
		return "Submitted a room turn"
	default:
		short := name
		if i := strings.LastIndex(name, "__"); i >= 0 {
			short = name[i+2:]
		}
		return "Used Chuck " + strings.ReplaceAll(short, "_", " ")
	}
}

type thinkTankActivityWire struct {
	Version   int             `json:"version"`
	RoomID    string          `json:"room_id"`
	Seq       int64           `json:"seq"`
	AttemptID string          `json:"attempt_id"`
	AgentID   string          `json:"agent_id"`
	AgentName string          `json:"agent_name"`
	Project   string          `json:"project"`
	SourceSeq int64           `json:"source_seq"`
	Truncated bool            `json:"truncated,omitempty"`
	Published bool            `json:"published,omitempty"`
	Event     json.RawMessage `json:"event,omitempty"`
	CreatedAt string          `json:"created_at"`
}

func thinkTankActivityFor(a state.ThinkTankActivity) thinkTankActivityWire {
	return thinkTankActivityWire{Version: thinkTankWireVersion, RoomID: a.RoomID, Seq: a.Seq, AttemptID: a.AttemptID,
		AgentID: a.AgentID, AgentName: a.AgentName, Project: a.Project, SourceSeq: a.SourceSeq,
		Truncated: a.Truncated, Published: a.Published, Event: json.RawMessage(a.Payload), CreatedAt: a.CreatedAt.Format("2006-01-02T15:04:05Z07:00")}
}

// thinkTankActivityLive omits an oversized event body; the client refetches
// that record over REST.
func thinkTankActivityLive(a state.ThinkTankActivity) thinkTankActivityWire {
	w := thinkTankActivityFor(a)
	if len(a.Payload) > thinkTankLiveActivityLimit {
		w.Event = nil
	}
	return w
}
