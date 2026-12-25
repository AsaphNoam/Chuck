package server

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/AsaphNoam/Chuck/internal/runtime"
)

// A windowed transcript read is bounded in events and bytes at admission, so a
// phone refresh of a long-lived agent never decodes, retains, or ships the
// whole session (FS-20.R13, INV §16). Older windows continue by before_seq.
const (
	transcriptWindowDefault  = 1500    // events when a windowed request names no limit
	transcriptWindowMax      = 1500    // larger limits are clamped
	transcriptWindowMaxBytes = 2 << 20 // approximate encoded event bytes per window
	transcriptPendingKeep    = 4       // unresolved permission requests tracked
	latestAssistantRunes     = 600
)

// transcriptWindow streams one transcript into a bounded tail. Alongside the
// tail it tracks, in constant space, what the phone derives from the whole
// session: the newest unresolved permission request and the latest assistant
// message, so both stay correct when they fall before the window.
type transcriptWindow struct {
	sinceSeq, beforeSeq int64
	limit               int

	events  []runtime.Event
	start   int
	bytes   int
	hasMore bool
	// Only requests retained in the finished page can need a later outcome.
	// The map is initialized after the scan crosses beforeSeq.
	pageQuestions   map[string]bool
	questionResults map[string]runtime.QuestionResolvedData

	// mergeText folds consecutive assistant_text fragments of one activity into
	// one event at the first fragment's seq, so a paired phone's page counts and
	// starts at whole messages (TS-13.R18). run holds the open tail message;
	// runBytes is its estimated wire size, including the event envelope.
	mergeText bool
	runOpen   bool
	run       strings.Builder
	runBytes  int

	pending            []pendingPermission
	current, completed string
	// hostPending reports whether a host-owned request is still live in the
	// runtime; one from an ended generation is never actionable (TS-04.R94,
	// TS-03.R71). Nil treats every host request as ended.
	hostPending func(toolCallID string) bool
	// unretained are the live generation's pending requests whose record did
	// not commit; they offer controls but never enter events (TS-03.R73).
	unretained []runtime.Event
}

type pendingPermission struct {
	toolCallID string
	event      runtime.Event
	host       bool
}

func (tw *transcriptWindow) visit(ev runtime.Event) error {
	var text runtime.AssistantTextData
	isText := ev.Type == runtime.EvAssistantText && json.Unmarshal(ev.Data, &text) == nil
	tw.track(ev, text.Delta)
	if (tw.sinceSeq > 0 && ev.Seq <= tw.sinceSeq) || (tw.beforeSeq > 0 && ev.Seq >= tw.beforeSeq) {
		if tw.beforeSeq > 0 && ev.Seq >= tw.beforeSeq && ev.Type == runtime.EvQuestionResolved {
			tw.trackLaterQuestionResult(ev)
		}
		return nil
	}
	fold := tw.mergeText && isText
	var fragmentBytes int
	if fold {
		// Measure with the same JSON escaping used for the final run. Each
		// fragment adds only its string contents, without another wrapper.
		ev.Data, _ = json.Marshal(text)
		fragmentBytes = len(ev.Data) - len(`{"delta":""}`)
	}
	if tw.runOpen && fold && ev.ActivityID == tw.events[len(tw.events)-1].ActivityID &&
		tw.runBytes+fragmentBytes <= transcriptWindowMaxBytes {
		tw.run.WriteString(text.Delta)
		tw.runBytes += fragmentBytes
		tw.bytes += fragmentBytes
	} else {
		tw.closeRun()
		tw.events = append(tw.events, ev)
		size := eventSize(ev)
		tw.bytes += size
		if fold {
			tw.runOpen, tw.runBytes = true, size
			tw.run.WriteString(text.Delta)
		}
	}
	tw.trim()
	return nil
}

// Drop the oldest until both bounds hold. The newest event is always kept.
func (tw *transcriptWindow) trim() {
	for n := len(tw.events) - tw.start; n > tw.limit || (tw.bytes > transcriptWindowMaxBytes && n > 1); n-- {
		tw.bytes -= eventSize(tw.events[tw.start])
		tw.events[tw.start] = runtime.Event{}
		tw.start++
		tw.hasMore = true
	}
	if tw.start > tw.limit {
		tw.events = slices.Delete(tw.events, 0, tw.start)
		tw.start = 0
	}
}

func (tw *transcriptWindow) trackLaterQuestionResult(ev runtime.Event) {
	if tw.pageQuestions == nil {
		tw.pageQuestions = make(map[string]bool)
		for _, event := range tw.events[tw.start:] {
			if request, ok := asyncQuestionRequest(event); ok {
				tw.pageQuestions[request.QuestionID] = true
			}
		}
		tw.questionResults = make(map[string]runtime.QuestionResolvedData)
	}
	var result runtime.QuestionResolvedData
	if json.Unmarshal(ev.Data, &result) == nil && tw.pageQuestions[result.QuestionID] {
		tw.questionResults[result.QuestionID] = result
	}
}

// closeRun writes the merged text into the tail event it belongs to.
func (tw *transcriptWindow) closeRun() {
	if !tw.runOpen {
		return
	}
	raw, _ := json.Marshal(runtime.AssistantTextData{Delta: tw.run.String()})
	tw.events[len(tw.events)-1].Data = raw
	tw.runOpen = false
	tw.run.Reset()
}

// page returns the retained events, oldest first.
func (tw *transcriptWindow) page() []runtime.Event {
	tw.closeRun()
	return tw.events[tw.start:]
}

func (tw *transcriptWindow) track(ev runtime.Event, delta string) {
	switch ev.Type {
	case runtime.EvPermissionRequest, runtime.EvPermissionResolved:
		var d struct {
			ToolCallID string `json:"tool_call_id"`
			Origin     string `json:"origin"`
		}
		if json.Unmarshal(ev.Data, &d) != nil {
			return
		}
		tw.pending = slices.DeleteFunc(tw.pending, func(p pendingPermission) bool { return p.toolCallID == d.ToolCallID })
		if ev.Type == runtime.EvPermissionRequest {
			tw.pending = append(tw.pending, pendingPermission{toolCallID: d.ToolCallID, event: ev,
				host: d.Origin == runtime.PermissionOriginPeerStop})
			if len(tw.pending) > transcriptPendingKeep {
				tw.pending = slices.Delete(tw.pending, 0, 1)
			}
		}
	case runtime.EvAssistantText:
		// A native child's text is not the agent's reply (FS-03.R58).
		if ev.ActivityID == "" {
			tw.current = keepTailBytes(tw.current+delta, 4*latestAssistantRunes)
		}
	case runtime.EvTurnEnd:
		if ev.ActivityID != "" {
			return
		}
		if strings.TrimSpace(tw.current) != "" {
			tw.completed = tw.current
		}
		tw.current = ""
	}
}

// response keeps the loopback transcript shape and adds the window fields.
func (tw *transcriptWindow) response(agentID string) map[string]any {
	var pending *runtime.Event
	for i := len(tw.pending) - 1; i >= 0; i-- {
		if tw.pending[i].host && (tw.hostPending == nil || !tw.hostPending(tw.pending[i].toolCallID)) {
			continue
		}
		pending = &tw.pending[i].event
		break
	}
	if n := len(tw.unretained); n > 0 && (pending == nil || tw.unretained[n-1].Seq > pending.Seq) {
		pending = &tw.unretained[n-1]
	}
	latest := tw.current
	if strings.TrimSpace(latest) == "" {
		latest = tw.completed
	}
	return map[string]any{
		"agent_id":           agentID,
		"events":             append([]runtime.Event{}, tw.page()...),
		"has_more":           tw.hasMore,
		"pending_permission": pending,
		"latest_assistant":   clipPreview(strings.TrimSpace(latest), latestAssistantRunes),
	}
}

// eventSize approximates an event's encoded size: its payload plus envelope.
func eventSize(ev runtime.Event) int {
	return len(ev.Data) + len(ev.AgentID) + len(ev.Type) + len(ev.Ts) + len(ev.ActivityID) + len(ev.ParentActivityID) + 96
}

// keepTailBytes keeps at most the last n bytes of s without splitting a rune.
func keepTailBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[len(s)-n:]
	for len(s) > 0 && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return s
}
