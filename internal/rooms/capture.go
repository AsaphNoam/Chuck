package rooms

import (
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// Room activity capture (TS-14.R10). While a room attempt runs, the normalized
// events of exactly its generation and executing turn are copied into
// room-owned storage as they arrive. Private prompts, assistant prose and
// reasoning are not copied; the contribution is the staged submission.

// roomTurnService owns room-attempt capture and retry state. Publication
// callbacks project committed detail through the server's existing adapters.
type roomTurnService struct {
	store           *state.Store
	log             *slog.Logger
	toolNames       []string
	publishActivity func(state.ThinkTankActivity)
	publishUpdate   func(state.ThinkTankDetail)

	mu       sync.Mutex
	captures map[string]*thinkTankCapture
	failures map[thinkTankAttemptKey]string
}

func newRoomTurnService(store *state.Store, log *slog.Logger, toolNames []string,
	publishActivity func(state.ThinkTankActivity), publishUpdate func(state.ThinkTankDetail),
) *roomTurnService {
	return &roomTurnService{
		store: store, log: log, toolNames: toolNames,
		publishActivity: publishActivity, publishUpdate: publishUpdate,
		captures: make(map[string]*thinkTankCapture),
		failures: make(map[thinkTankAttemptKey]string),
	}
}

type thinkTankCapture struct {
	roomID, attemptID, generation, turnID string
	agentName, project, cwd               string
	opening                               bool
	// internal names Chuck's own tool calls in this turn, so their results
	// are projected as receipts too. A nil map marks correlation overflow.
	internal map[string]bool
	// failed records a storage failure; the turn then cannot publish.
	failed bool
}

const (
	maxRoomToolIDs     = 256
	maxRoomToolIDBytes = 4 << 10
)

var thinkTankCapturedTypes = map[string]bool{
	runtime.EvToolCall: true, runtime.EvToolCallUpdate: true, runtime.EvToolResult: true, runtime.EvDiff: true,
	runtime.EvPermissionRequest: true, runtime.EvPermissionResolved: true, runtime.EvError: true,
	// A held question is room attention like a permission (FS-03.R128); secret
	// answers are already hidden in the event (TS-02.R71).
	runtime.EvQuestionRequest: true, runtime.EvQuestionResolved: true,
	runtime.EvActivityStarted: true, runtime.EvActivityState: true,
}

func (s *roomTurnService) beginThinkTankCapture(agentID string, a state.ThinkTankAttempt, name, project string) {
	cwd := ""
	if snap, err := s.store.ReadSession(agentID); err == nil {
		cwd = snap.Cwd
	}
	s.mu.Lock()
	c := &thinkTankCapture{
		roomID: a.RoomID, attemptID: a.AttemptID, generation: a.Generation, turnID: a.TurnID,
		agentName: name, project: project, cwd: cwd, opening: a.Turn == state.ThinkTankTurnOpening,
		internal: map[string]bool{},
	}
	// Retain the attempt workspace even when its contribution has no tools.
	// The shared renderer omits session_meta, but file links can resolve its source.
	_, err := s.store.AppendThinkTankActivity(state.ThinkTankActivity{
		RoomID: a.RoomID, AttemptID: a.AttemptID, AgentID: agentID, AgentName: name,
		Project: project, Cwd: cwd, Generation: a.Generation, TurnID: a.TurnID,
		Payload: `{"type":"session_meta"}`,
	}, runtime.EvSessionMeta)
	c.failed = err != nil
	s.captures[agentID] = c
	s.mu.Unlock()
}

// endThinkTankCapture removes the capture owned by exactly this turn and
// reports whether its storage failed.
func (s *roomTurnService) EndCapture(agentID, generation, turnID string) (failed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.captures[agentID]
	if c == nil || c.generation != generation || c.turnID != turnID {
		return false
	}
	delete(s.captures, agentID)
	return c.failed
}

// thinkTankAttemptKey names exactly one room attempt by its owner identity.
type thinkTankAttemptKey struct{ agentID, generation, turnID string }

// abandonThinkTankStart compensates an admitted room turn that never reached
// its provider. Failed storage compensation retains the ordinary sweep owner.
func (s *roomTurnService) AbandonStart(agentID string, begun *state.ThinkTankAttempt, cause error) {
	if begun == nil {
		return
	}
	s.EndCapture(agentID, begun.Generation, begun.TurnID)
	reason := "The room turn could not start."
	if cause != nil {
		reason = "The room turn could not start: " + cause.Error()
	}
	if f, err := s.failThinkTankAttempt(agentID, begun.Generation, begun.TurnID, reason); err == nil {
		s.publishUpdate(f.Detail)
	}
}

// failThinkTankAttempt fails exactly this attempt, retaining the failure in
// memory until its idempotent transition commits or the attempt is otherwise
// terminal. A retained failure is monotonic: it fences finalization and keeps
// its first reason, and the sweep retries it (TS-14.R6, R10).
func (s *roomTurnService) failThinkTankAttempt(agentID, generation, turnID, reason string) (state.ThinkTankFinish, error) {
	key := thinkTankAttemptKey{agentID, generation, turnID}
	s.mu.Lock()
	if retained, ok := s.failures[key]; ok {
		reason = retained
	} else {
		s.failures[key] = reason
	}
	s.mu.Unlock()
	finish, err := s.store.FailThinkTankAttempt(agentID, generation, turnID, reason)
	if err == nil || errors.Is(err, state.ErrNotFound) {
		s.mu.Lock()
		delete(s.failures, key)
		s.mu.Unlock()
	}
	return finish, err
}

// retainedThinkTankFailure reports the uncommitted failure of exactly this attempt.
func (s *roomTurnService) RetainedFailure(agentID, generation, turnID string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reason, ok := s.failures[thinkTankAttemptKey{agentID, generation, turnID}]
	return reason, ok
}

// retryThinkTankFailures retries each retained failure from the room sweep, so
// the obligation does not depend on a repeated terminal event.
func (s *roomTurnService) RetryFailures() {
	s.mu.Lock()
	keys := make([]thinkTankAttemptKey, 0, len(s.failures))
	for key := range s.failures {
		keys = append(keys, key)
	}
	s.mu.Unlock()
	for _, key := range keys {
		finish, err := s.failThinkTankAttempt(key.agentID, key.generation, key.turnID, "")
		if err == nil {
			s.publishUpdate(finish.Detail)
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
func (s *roomTurnService) CaptureEvent(obs runtime.Observation) {
	ev := obs.Event
	if ev.TurnID == "" || (obs.Committed() && !thinkTankCapturedTypes[ev.Type]) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.captures[ev.AgentID]
	if c == nil || c.generation != ev.Generation || c.turnID != ev.TurnID || c.failed {
		return
	}
	if !obs.Committed() {
		s.log.Warn("think tank source event not committed", "room", c.roomID, "seq", ev.Seq, "outcome", obs.Outcome)
		c.failed = true
		return
	}
	data := s.projectThinkTankData(c, ev)
	event := map[string]any{
		"type": ev.Type, "seq": ev.Seq, "ts": ev.Ts, "activity_id": ev.ActivityID,
		"parent_activity_id": ev.ParentActivityID,
	}
	if data == nil {
		event["truncated"] = true
	} else {
		event["data"] = data
	}
	payload, err := json.Marshal(event)
	if err != nil {
		c.failed = true
		return
	}
	rec, err := s.store.AppendThinkTankActivity(state.ThinkTankActivity{
		RoomID: c.roomID, AttemptID: c.attemptID, AgentID: ev.AgentID, AgentName: c.agentName,
		Project: c.project, Cwd: c.cwd, Generation: c.generation, TurnID: c.turnID,
		SourceSeq: ev.Seq, Payload: string(payload), Truncated: data == nil,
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
		s.publishActivity(rec)
	}
}

func (s *roomTurnService) isChuckTool(name string) bool {
	for _, tool := range s.toolNames {
		if name == tool || strings.HasSuffix(name, "__"+tool) {
			return true
		}
	}
	return false
}

// chuckToolOf returns whichever of a call's name or title names a Chuck tool.
// ACP adapters that report only a kind as the name put the tool in the title.
func (s *roomTurnService) chuckToolOf(name, title string) string {
	for _, candidate := range []string{name, title} {
		if s.isChuckTool(candidate) {
			return candidate
		}
	}
	return ""
}

func (c *thinkTankCapture) rememberChuckTool(id string) bool {
	if len(id) > maxRoomToolIDBytes || (len(c.internal) == maxRoomToolIDs && !c.internal[id]) {
		c.internal = nil
		return false
	}
	c.internal[id] = true
	return true
}

// projectThinkTankData is the shared public projector for Chuck's own tool
// calls: action and outcome only. Their raw arguments and results can carry
// turn tokens, read receipts, repeated peer bodies or private mail, context
// and task payloads, none of which may enter room rows, REST or SSE (R10).
// A nil projection is a truncation marker. Once correlation overflows, later
// tool events may belong to an untracked private call, so withhold their data.
func (s *roomTurnService) projectThinkTankData(c *thinkTankCapture, ev runtime.Event) any {
	if c.internal == nil {
		switch ev.Type {
		case runtime.EvToolCall, runtime.EvToolCallUpdate, runtime.EvToolResult:
			return nil
		}
	}
	switch ev.Type {
	case runtime.EvToolCall:
		var d runtime.ToolCallData
		if json.Unmarshal(ev.Data, &d) == nil {
			if tool := s.chuckToolOf(d.Name, d.Title); tool != "" {
				if !c.rememberChuckTool(d.ToolCallID) {
					return nil
				}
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
				receipt := "" // empty keeps the call's receipt title
				if tool != "" {
					if !c.rememberChuckTool(d.ToolCallID) {
						return nil
					}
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

// Requested Stop suppresses turn_end. Settle only attempts owned by the exiting
// generation, releasing capture and allowance-free intervention on every exit.
func (s *roomTurnService) OnExit(agentID, generation, cause string, ending runtime.TurnOutcome) bool {
	attempts, err := s.store.RunningThinkTankAttempts(agentID, generation)
	if err != nil {
		s.log.Warn("read exiting think tank attempts", "agent", agentID, "err", err)
		return false
	}
	// This runs before the interrupted turn's turn_end reaches the room, so it
	// names the ending that event will carry (TS-01.R42): an accepted Cancel
	// that ended the process is a cancelled turn, not an unrelated exit.
	reason := "The agent stopped (" + cause + "). Retry explicitly, or end the discussion."
	if ending == runtime.TurnCancelled {
		reason = thinkTankStopText(ending) + " The agent stopped. Retry explicitly, or end the discussion."
	}
	for _, a := range attempts {
		s.EndCapture(agentID, generation, a.TurnID)
		f, err := s.failThinkTankAttempt(agentID, generation, a.TurnID, reason)
		if err == nil {
			s.publishUpdate(f.Detail)
		} else if !errors.Is(err, state.ErrNotFound) {
			s.log.Warn("settle exiting think tank attempt", "agent", agentID, "err", err)
		}
	}
	return true
}

func (s *roomTurnService) Settle(ev runtime.Event) (state.ThinkTankFinish, bool) {
	if ev.TurnID == "" {
		return state.ThinkTankFinish{}, false
	}
	outcome, _, _ := runtime.DecodeTurnEnd(ev)
	var finish state.ThinkTankFinish
	var err error
	captureFailed := s.EndCapture(ev.AgentID, ev.Generation, ev.TurnID)
	if retained, ok := s.RetainedFailure(ev.AgentID, ev.Generation, ev.TurnID); ok {
		// An uncommitted failure fences finalization until it commits.
		finish, err = s.failThinkTankAttempt(ev.AgentID, ev.Generation, ev.TurnID, retained)
	} else if captureFailed {
		// Storage failure prevents final publication (TS-14.R10).
		finish, err = s.failThinkTankAttempt(ev.AgentID, ev.Generation, ev.TurnID,
			"Room activity for this turn could not be saved.")
	} else if outcome == runtime.TurnCompleted {
		finish, err = s.store.FinalizeThinkTankAttemptAt(ev.AgentID, ev.Generation, ev.TurnID, ev.Seq)
	} else {
		finish, err = s.failThinkTankAttempt(ev.AgentID, ev.Generation, ev.TurnID, thinkTankStopText(outcome))
	}
	if errors.Is(err, state.ErrNotFound) {
		return state.ThinkTankFinish{}, false
	}
	if err != nil {
		// A store failure leaves the attempt running, which holds the room; it
		// is never published from assistant output instead (R6, R10). Say so in
		// the room: stopping the speaker fences the attempt.
		s.log.Warn("finish think tank turn", "agent", ev.AgentID, "err", err)
		attempts, _ := s.store.RunningThinkTankAttempts(ev.AgentID, ev.Generation)
		for _, a := range attempts {
			if a.TurnID == ev.TurnID {
				if held, err := s.store.SetThinkTankHold(a.RoomID, "The turn's result could not be saved. Stop the speaker to recover, then resume or end the discussion."); err == nil {
					s.publishUpdate(held)
				}
			}
		}
		return state.ThinkTankFinish{}, false
	}
	return finish, true
}

func thinkTankStopText(outcome runtime.TurnOutcome) string {
	switch outcome {
	case runtime.TurnCancelled:
		return "The turn was cancelled."
	case runtime.TurnProviderTruncated:
		return "The turn was cut off at the provider's output limit."
	case runtime.TurnRequestLimit:
		return "The turn stopped at the provider's request limit."
	case runtime.TurnRefused:
		return "The provider refused the request."
	case runtime.TurnProcessEnded:
		return "The agent process exited."
	default:
		return "The provider reported an error."
	}
}

// BeginTurn records admission before opening capture for the exact execution.
func (s *roomTurnService) BeginTurn(detail state.ThinkTankDetail, in state.ThinkTankBegin) (state.ThinkTankAttempt, error) {
	attempt, err := s.store.BeginThinkTankAttempt(in)
	if err != nil {
		return state.ThinkTankAttempt{}, err
	}
	var member state.ThinkTankMember
	for _, m := range detail.Members {
		if m.AgentID == in.AgentID {
			member = m
		}
	}
	s.beginThinkTankCapture(in.AgentID, attempt, member.AgentName, member.Project)
	return attempt, nil
}

// CapturedAttempt reports the attempt identity without exposing capture data.
func (s *roomTurnService) CapturedAttempt(agentID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if capture := s.captures[agentID]; capture != nil {
		return capture.attemptID
	}
	return ""
}
