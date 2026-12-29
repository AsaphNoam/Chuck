package transcript

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/strutil"
)

// Disposition is a projection's explicit classification of a normalized event.
type Disposition string

const (
	// DispositionText — the event carries readable content in Parts.
	DispositionText Disposition = "text"
	// DispositionMetadata — the event is deliberately content-free. Session
	// snapshots and backend-switch markers describe the conversation rather than
	// belonging to it, so no text consumer renders or indexes them.
	DispositionMetadata Disposition = "metadata"
	// DispositionUnknown — the event type is outside runtime.AllEventTypes. A
	// consumer must surface it as an explicit marker rather than dropping it.
	DispositionUnknown Disposition = "unknown"
)

// PartKind names one typed, presentation-neutral fragment of an event. Framing
// (labels, quoting, ordering) belongs to the consumer, not to this projection.
type PartKind string

const (
	PartPrompt                PartKind = "prompt"
	PartAttachmentName        PartKind = "attachment_name"
	PartAssistantDelta        PartKind = "assistant_delta"
	PartToolName              PartKind = "tool_name"
	PartToolArgs              PartKind = "tool_args"
	PartToolResultStatus      PartKind = "tool_result_status"
	PartToolResultContent     PartKind = "tool_result_content"
	PartToolError             PartKind = "tool_error"
	PartDiffPath              PartKind = "diff_path"
	PartDiffText              PartKind = "diff_text"
	PartDiffPatch             PartKind = "diff_patch"
	PartPermissionTool        PartKind = "permission_tool"
	PartPermissionReason      PartKind = "permission_reason"
	PartPermissionDecision    PartKind = "permission_decision"
	PartQuestionMessage       PartKind = "question_message"
	PartQuestionField         PartKind = "question_field"
	PartQuestionOutcome       PartKind = "question_outcome"
	PartQuestionAnswer        PartKind = "question_answer"
	PartErrorScope            PartKind = "error_scope"
	PartErrorMessage          PartKind = "error_message"
	PartTurnStopReason        PartKind = "turn_stop_reason"
	PartAnnotationExcerpt     PartKind = "annotation_excerpt"
	PartAnnotationInstruction PartKind = "annotation_instruction"
	PartAnnotationOverall     PartKind = "annotation_overall"
)

// Part is one text fragment of a projected event. Indexed marks the fragments
// that make up the full-text search bag. Only conversation text is indexed
// (FS-05.R41); tool calls, tool output, edits and permission requests are
// readable in pulled context but deliberately ignored by search.
type Part struct {
	Kind    PartKind
	Text    string
	Indexed bool
}

// Projection is the decoded, presentation-neutral view of one normalized event.
type Projection struct {
	Seq         int64
	Type        string
	Ts          string
	Role        string // "user" | "assistant" | "system" | ""
	Disposition Disposition
	Parts       []Part
}

// SearchText is the full-text search bag for this event: the indexed parts
// joined by a single space and trimmed.
func (p Projection) SearchText() string {
	var b strings.Builder
	for _, part := range p.Parts {
		if !part.Indexed {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(part.Text)
	}
	return strings.TrimSpace(b.String())
}

// ProjectEvent decodes one normalized transcript event into typed text parts and
// an explicit disposition. It is the single Go seam every transcript text
// consumer builds on — the search indexer takes its bag from SearchText, and the
// context renderer frames these same parts (INV §2, TS-01.R22). Adding a
// runtime.Ev* constant without a case here fails TestProjectEventCoversEveryType
// rather than silently dropping the event from search and pulled context.
func ProjectEvent(ev runtime.Event) (Projection, error) {
	p := Projection{Seq: ev.Seq, Type: ev.Type, Ts: ev.Ts, Disposition: DispositionText}
	switch ev.Type {
	case runtime.EvUserPrompt:
		var d runtime.UserPromptData
		if err := decode(ev, &d); err != nil {
			return Projection{}, err
		}
		p.Role = "user"
		if d.SteerPending {
			p.Parts = []Part{{Kind: PartPrompt, Text: "Steer delivery unconfirmed: " + d.Text}}
			break
		}
		p.Parts = []Part{{Kind: PartPrompt, Text: d.Text, Indexed: true}}
		for _, a := range d.Attachments {
			p.Parts = append(p.Parts, Part{Kind: PartAttachmentName, Text: a.Name, Indexed: true})
		}
	case runtime.EvAssistantImage:
		var d runtime.AssistantImageData
		if err := decode(ev, &d); err != nil {
			return Projection{}, err
		}
		p.Role = "assistant"
		name := d.Name
		if d.Attachment != nil {
			name = d.Attachment.Name
		}
		p.Parts = []Part{{Kind: PartAttachmentName, Text: name, Indexed: true}}
	case runtime.EvAssistantText:
		var d runtime.AssistantTextData
		if err := decode(ev, &d); err != nil {
			return Projection{}, err
		}
		p.Role = "assistant"
		p.Parts = []Part{{Kind: PartAssistantDelta, Text: d.Delta, Indexed: true}}
	case runtime.EvToolCall:
		var d runtime.ToolCallData
		if err := decode(ev, &d); err != nil {
			return Projection{}, err
		}
		p.Role = "assistant"
		p.Parts = []Part{
			{Kind: PartToolName, Text: d.Name},
			{Kind: PartToolArgs, Text: string(d.Args)},
		}
	case runtime.EvToolCallUpdate:
		// The call's later input supersedes the earlier record (TS-04.R98).
		var d runtime.ToolCallUpdateData
		if err := decode(ev, &d); err != nil {
			return Projection{}, err
		}
		p.Role = "assistant"
		p.Parts = []Part{
			{Kind: PartToolName, Text: d.Name},
			{Kind: PartToolArgs, Text: string(d.Args)},
		}
	case runtime.EvToolResult:
		var d runtime.ToolResultData
		if err := decode(ev, &d); err != nil {
			return Projection{}, err
		}
		p.Role = "assistant"
		p.Parts = []Part{
			{Kind: PartToolResultContent, Text: string(d.Content)},
			{Kind: PartToolResultStatus, Text: d.Status},
			{Kind: PartToolError, Text: d.Error},
		}
	case runtime.EvDiff:
		var d runtime.DiffData
		if err := decode(ev, &d); err != nil {
			return Projection{}, err
		}
		p.Role = "assistant"
		p.Parts = []Part{
			{Kind: PartDiffPath, Text: d.Path},
			{Kind: PartDiffText, Text: d.NewText},
			{Kind: PartDiffPatch, Text: d.Patch},
		}
	case runtime.EvPermissionRequest:
		var d runtime.PermissionRequestData
		if err := decode(ev, &d); err != nil {
			return Projection{}, err
		}
		p.Role = "system"
		p.Parts = []Part{
			{Kind: PartPermissionReason, Text: d.Reason},
			{Kind: PartPermissionTool, Text: d.Name},
		}
	case runtime.EvPermissionResolved:
		var d runtime.PermissionResolvedData
		if err := decode(ev, &d); err != nil {
			return Projection{}, err
		}
		p.Role = "system"
		p.Parts = []Part{{Kind: PartPermissionDecision, Text: d.Decision}}
	case runtime.EvQuestionRequest:
		var d runtime.QuestionRequestData
		if err := decode(ev, &d); err != nil {
			return Projection{}, err
		}
		p.Role = "assistant"
		p.Parts = []Part{{Kind: PartQuestionMessage, Text: d.Message, Indexed: true}}
		for _, f := range d.Fields {
			p.Parts = append(p.Parts, Part{Kind: PartQuestionField, Text: strutil.FirstNonEmpty(f.Title, f.Key), Indexed: true})
		}
	case runtime.EvQuestionResolved:
		var d runtime.QuestionResolvedData
		if err := decode(ev, &d); err != nil {
			return Projection{}, err
		}
		// Secret answers are already hidden in the record (TS-02.R71).
		p.Role = "user"
		p.Parts = []Part{{Kind: PartQuestionOutcome, Text: d.Outcome}}
		keys := make([]string, 0, len(d.Answers))
		for k := range d.Answers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			p.Parts = append(p.Parts, Part{Kind: PartQuestionAnswer, Text: k + ": " + questionAnswerText(d.Answers[k]), Indexed: !isHiddenAnswer(d.Answers[k])})
		}
	case runtime.EvError:
		var d runtime.ErrorData
		if err := decode(ev, &d); err != nil {
			return Projection{}, err
		}
		p.Role = "system"
		p.Parts = []Part{
			{Kind: PartErrorScope, Text: d.Scope},
			{Kind: PartErrorMessage, Text: d.Message},
		}
	case runtime.EvTurnEnd:
		_, d, err := runtime.DecodeTurnEnd(ev)
		if err != nil {
			return Projection{}, fmt.Errorf("transcript: project %s seq %d: %w", ev.Type, ev.Seq, err)
		}
		p.Role = "system"
		p.Parts = []Part{{Kind: PartTurnStopReason, Text: d.StopReason}}
	case runtime.EvAnnotation:
		var d runtime.AnnotationData
		if err := decode(ev, &d); err != nil {
			return Projection{}, err
		}
		p.Role = "user"
		p.Parts = make([]Part, 0, len(d.Annotations)*2+1)
		for _, a := range d.Annotations {
			p.Parts = append(p.Parts,
				Part{Kind: PartAnnotationExcerpt, Text: a.Excerpt, Indexed: true},
				Part{Kind: PartAnnotationInstruction, Text: a.Instruction, Indexed: true},
			)
		}
		p.Parts = append(p.Parts, Part{Kind: PartAnnotationOverall, Text: d.OverallInstruction, Indexed: true})
	case runtime.EvPromptWritten, runtime.EvPromptUnsent:
		// Delivery receipts describe the write, and carry no conversation content.
		p.Disposition = DispositionMetadata
	case runtime.EvSessionMeta, runtime.EvBackendSwitch, runtime.EvActivityStarted, runtime.EvActivityState, runtime.EvBackgroundTaskState, runtime.EvForkBoundary, runtime.EvFileReport, runtime.EvNotice, runtime.EvConversationRevision, runtime.EvSteerResolution:
		// Deliberately content-free: a launch/resume snapshot, a cross-backend
		// hand-off marker and child lifecycle records describe the conversation
		// rather than belonging to it (TS-02.R35). A runtime notice is advisory,
		// never agent text for search or pulled context (TS-04.R80).
		p.Disposition = DispositionMetadata
	default:
		p.Disposition = DispositionUnknown
	}
	return p, nil
}

// isHiddenAnswer reports the recorded stand-in for a secret value.
func isHiddenAnswer(v any) bool {
	m, ok := v.(map[string]any)
	return ok && len(m) == 1 && m["hidden"] == true
}

// questionAnswerText renders one recorded answer; a secret reads "Hidden".
func questionAnswerText(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		parts := make([]string, len(t))
		for i, item := range t {
			parts[i] = fmt.Sprint(item)
		}
		return strings.Join(parts, ", ")
	}
	if isHiddenAnswer(v) {
		return "Hidden"
	}
	return fmt.Sprint(v)
}

func decode(ev runtime.Event, into any) error {
	if err := json.Unmarshal(ev.Data, into); err != nil {
		return fmt.Errorf("transcript: project %s seq %d: %w", ev.Type, ev.Seq, err)
	}
	return nil
}
