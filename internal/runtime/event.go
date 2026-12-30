package runtime

import (
	"encoding/json"
	"fmt"
	"github.com/AsaphNoam/Chuck/internal/attachment"
	"strings"
	"time"

	"github.com/AsaphNoam/Chuck/internal/state"
	"github.com/AsaphNoam/Chuck/internal/strutil"
)

// EventType constants name the normalized transcript event kinds (techspec §4.2).
// These are Chuck's own vocabulary, independent of the ACP wire shape, so a
// new backend never changes anything downstream. New types may be added; existing
// payload fields are append-only (techspec §11).
const (
	EvUserPrompt         = "user_text"
	EvAssistantText      = "assistant_text"
	EvAssistantImage     = "assistant_image"
	EvToolCall           = "tool_call"
	EvToolCallUpdate     = "tool_call_update"
	EvToolResult         = "tool_result"
	EvDiff               = "diff"
	EvPermissionRequest  = "permission_request"
	EvPermissionResolved = "permission_resolved"
	// Agent questions (TS-03.R97): a held form and its single resolution.
	EvQuestionRequest  = "question_request"
	EvQuestionResolved = "question_resolved"
	EvSessionMeta      = "session_meta"
	EvTurnEnd          = "turn_end"
	EvError            = "error"
	EvBackendSwitch    = "backend_switch"
	EvAnnotation       = "annotation"
	// EvNotice is a runtime advisory row (TS-04.R80): durable and replayed, but
	// never agent text, status, or a notification.
	EvNotice = "notice"
	// Native child-session lifecycle (TS-02.R35). The scope rides on the
	// envelope; the payload names the child and its state.
	EvActivityStarted = "activity_started"
	EvActivityState   = "activity_state"
)

// EventTime formats a new event's Ts as fixed-width millisecond UTC RFC 3339,
// so messages within one second keep their order and new timestamps compare
// lexically. Older whole-second records are read as stored (TS-08.R118).
func EventTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z07:00")
}

// Event is the normalized transcript event emitted to subscribers (techspec §3.1).
// The interim per-agent SSE streams this struct verbatim as its data object, and
// Phase 2 wraps the identical object as a multiplexed new_message payload — so
// agent_id, seq, type, ts, and data are permanent fields (techspec §11).
type Event struct {
	AgentID    string `json:"agent_id"`
	Generation string `json:"-"`
	// TurnID is the executing runtime turn that produced the event, empty
	// outside a turn. In-process only, like Generation (TS-14.R4).
	TurnID string          `json:"-"`
	Seq    int64           `json:"seq"`  // monotonic per agent, starts at 1
	Type   string          `json:"type"` // one of the EventType constants
	Data   json.RawMessage `json:"data"` // type-specific payload (below)
	Ts     string          `json:"ts"`   // RFC3339 UTC; see EventTime
	// ActivityID scopes an event to a native child session and
	// ParentActivityID names its immediate parent; root events omit both
	// (TS-01.R35). Child events otherwise reuse the root payloads.
	ActivityID       string `json:"activity_id,omitempty"`
	ParentActivityID string `json:"parent_activity_id,omitempty"`
	// ForkPoint is a root turn_end's provider fork identity (TS-04.R110). It
	// is never serialized to clients; only the transcript writer and reader
	// persist it (TS-02.R65).
	ForkPoint *ForkPoint `json:"-"`
	// Fork is the server-computed turn-end fork affordance on transcript reads
	// and live turn_end events (TS-03.R86); absent elsewhere.
	Fork *ForkAffordance `json:"fork,omitempty"`
	// TurnStartSeq is a root turn_end's person message sequence, the key of
	// the turn's provider cursor (TS-04.R126, TS-02.R72). Like ForkPoint it is
	// persisted only by the transcript writer and never serialized to clients.
	TurnStartSeq int64 `json:"-"`
	// Point is the server-computed affordance of the provider conversation
	// point before this root turn (TS-04.R127/R128); absent elsewhere.
	Point *PointAffordance `json:"point,omitempty"`
	// Target is the server-computed eligibility of this root turn as the end
	// of a Fork from here (TS-03.R91, TS-04.R128); absent elsewhere.
	Target *ForkTarget `json:"fork_target,omitempty"`
	// Outcome is the server-decoded ending of a root turn_end (TurnOutcome.Label)
	// on transcript reads and live events, so every client surface shows the
	// decoder's interpretation. Never stored; stop_reason stays the stored label.
	Outcome string `json:"outcome,omitempty"`
	// StatusRequestID attributes standalone linked-chat Status output.
	StatusRequestID  string `json:"status_request_id,omitempty"`
	StatusEvidenceAt string `json:"status_evidence_at,omitempty"`
}

// ForkAffordance says whether Edit/Fork from here can end at this turn.
type ForkAffordance struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

// PointAffordance says what the provider point before a root turn allows:
// forking the conversation there, ending at the previous turn, and rewinding
// the turn's message in place.
type PointAffordance struct {
	FirstEdit *ForkAffordance `json:"first_edit,omitempty"`
	Fork      ForkAffordance  `json:"fork"`
	Rewind    ForkAffordance  `json:"rewind"`
}

// ForkTarget says whether a Fork from here can end at this root turn: plain,
// when it is the latest turn, needs a completed turn; at a following turn's
// cursor it also needs the turn's recorded reply fingerprint as replay proof.
type ForkTarget struct {
	Plain  ForkAffordance `json:"plain"`
	Cursor ForkAffordance `json:"cursor"`
}

// AssistantTextData — a streamed markdown delta. NOT cumulative; the client
// appends successive deltas.
type AssistantTextData struct {
	Delta string `json:"delta"`
}

// UserPromptData is the accepted human prompt. It is persisted before the ACP
// request begins so replay, archive, and full-text search retain both sides of
// every conversation.
type UserPromptData struct {
	StatusCheck  bool                    `json:"status_check,omitempty"`
	SteerPending bool                    `json:"steer_pending,omitempty"`
	Text         string                  `json:"text"`
	Attachments  []attachment.Descriptor `json:"attachments,omitempty"`
	RequestID    string                  `json:"request_id,omitempty"`
	// Steered marks an accepted injection into an existing turn.
	Steered bool `json:"steered,omitempty"`
	// Supplemental marks queued human input delivered with an assignment.
	Supplemental bool `json:"supplemental,omitempty"`
	// QuestionID binds an idle answer's provider prompt to its visible card.
	QuestionID string `json:"question_id,omitempty"`
	// Delivery is "pending_write" for a claimed receipt's prompt: readers
	// resolve it against the receipt and hide it until the receipt reaches
	// writing, submitted or unknown (TS-01.R54). Legacy events omit it.
	Delivery string `json:"delivery,omitempty"`
}

// PromptPendingWrite marks a user event recorded before its pre-write commit.
const PromptPendingWrite = "pending_write"

// EvPromptWritten is the synced marker that a claimed prompt's user event is
// durable (TS-01.R54 step 3); EvPromptUnsent settles a claim released before
// any write. Neither is conversation content.
const (
	EvPromptWritten = "prompt_written"
	EvPromptUnsent  = "prompt_unsent"
)

// PromptReceiptData names the exact receipt a marker or settlement belongs to.
type PromptReceiptData struct {
	RequestID string `json:"request_id"`
}

const EvSteerResolution = "steer_resolution"

// SteerResolutionData settles the exact write-ahead prompt, even without a request ID.
type SteerResolutionData struct {
	PromptSeq int64           `json:"prompt_seq"`
	Outcome   string          `json:"outcome"`
	Prompt    *UserPromptData `json:"prompt,omitempty"`
}

type AssistantImageData struct {
	Attachment *attachment.Descriptor `json:"attachment,omitempty"`
	Path       string                 `json:"path,omitempty"`
	Name       string                 `json:"name,omitempty"`
	Error      string                 `json:"error,omitempty"`
	ErrorCode  string                 `json:"error_code,omitempty"`
	ToolCallID string                 `json:"tool_call_id,omitempty"`
}

// ToolCallData — the agent intends to / begins to run a tool.
type ToolCallData struct {
	ToolCallID string          `json:"tool_call_id"` // correlates result + permission
	Name       string          `json:"name"`         // e.g. "Edit", "Bash", "Read"
	Title      string          `json:"title"`        // human label from ACP if present, else Name
	Args       json.RawMessage `json:"args"`         // raw tool arguments object
	Status     string          `json:"status"`       // "pending" | "in_progress"
}

// ToolCallUpdateData — later input or title for an earlier tool_call with the
// same id (TS-04.R98). Consumers read it as the call's current input; the
// original tool_call is never rewritten.
type ToolCallUpdateData struct {
	ToolCallID string          `json:"tool_call_id"`
	Name       string          `json:"name"`
	Title      string          `json:"title"`
	Args       json.RawMessage `json:"args"`
}

// ToolResultData — outcome of a tool call.
type ToolResultData struct {
	ToolCallID string          `json:"tool_call_id"`
	Status     string          `json:"status"` // "completed" | "failed"
	Content    json.RawMessage `json:"content"`
	Error      string          `json:"error,omitempty"`
}

// DiffData — a file edit expressed as a patch (often arrives within a tool call).
type DiffData struct {
	ToolCallID string `json:"tool_call_id"`
	Path       string `json:"path"`     // absolute or cwd-relative file path
	OldText    string `json:"old_text"` // may be empty for new files
	NewText    string `json:"new_text"`
	Patch      string `json:"patch"` // unified diff if the adapter provides one, else derived
}

// PermissionRequestData — execution is PAUSED awaiting approve/deny (techspec §5).
type PermissionRequestData struct {
	ToolCallID   string          `json:"tool_call_id"`
	Name         string          `json:"name"`   // tool requiring permission
	Reason       string          `json:"reason"` // why permission is needed
	Args         json.RawMessage `json:"args"`
	Options      []PermOption    `json:"options"`       // ACP-offered options
	AutoApproved bool            `json:"auto_approved"` // true when skip_permissions bypassed the gate
	ExpiresAt    string          `json:"expires_at"`    // RFC3339; after this we auto-deny
	// Origin is set only for a Chuck-owned host request, never from a provider
	// payload; absent means an ordinary ACP permission (TS-02.R49).
	Origin   string           `json:"origin,omitempty"`
	PeerStop *PeerStopSubject `json:"peer_stop,omitempty"`
}

// PermissionOriginPeerStop marks the host-owned peer Stop approval
// (FS-03.R91, TS-04.R94).
const PermissionOriginPeerStop = "chuck_peer_stop"

// PeerStopSubject is the server-derived presentation of one peer Stop request.
// It is display data, never executable approval.
type PeerStopSubject struct {
	Requester PeerIdentity `json:"requester"`
	Target    PeerIdentity `json:"target"`
}

// PeerIdentity names one Chuck agent by stable id, display name and project.
type PeerIdentity struct {
	AgentID string `json:"agent_id"`
	Name    string `json:"name"`
	Project string `json:"project"`
}

// PermissionResolvedData records the terminal outcome for a previously emitted
// permission_request so archived transcripts do not replay dangling gates.
type PermissionResolvedData struct {
	ToolCallID string `json:"tool_call_id"`
	Decision   string `json:"decision"` // "approve" | "deny" | "timeout" | "auto_approve" | "cancelled"
}

// PermOption is one ACP-offered permission option.
type PermOption struct {
	OptionID string `json:"option_id"`
	Label    string `json:"label"`
	Kind     string `json:"kind"` // "allow_once" | "allow_always" | "reject_once" | "reject_always"
}

// TurnEndData — the assistant turn completed (success or stopped).
type TurnEndData struct {
	StopReason string  `json:"stop_reason"` // "end_turn" | "cancelled" | "max_tokens" | "error"
	ContextPct float64 `json:"context_pct"` // 0..1 if reported, else last-known
	// The exact pair recorded with ContextPct, omitted when unknown, so an index
	// rebuild restores the same tuple as the live rollup (TS-02.R39).
	*state.ContextCounts
	Quota        *QuotaEvidence `json:"quota,omitempty"`
	ProcessEnded bool           `json:"process_ended,omitempty"`
}

// ErrorData — runtime/protocol/process error surfaced to the client.
type ErrorData struct {
	Scope   string `json:"scope"` // "protocol" | "process" | "tool" | "internal"
	Message string `json:"message"`
	Fatal   bool   `json:"fatal"` // true => session is dead, Stop has been performed
}

// BackendSwitchData marks a cross-backend history hand-off in the durable
// transcript so archive/chat views can render a divider while keeping the same
// logical Chuck session.
type BackendSwitchData struct {
	From string `json:"from"`
	To   string `json:"to"`
	At   string `json:"at"`
}

// NoticeData is a bounded runtime advisory. Severity is "info" or "warning".
type NoticeData struct {
	Severity            string `json:"severity"`
	Title               string `json:"title"`
	Description         string `json:"description,omitempty"`
	Origin              string `json:"origin,omitempty"`
	ContinuationAttempt string `json:"continuation_attempt,omitempty"`
	// PeerStop attributes a host-approved peer Stop. Only Chuck's peer Stop
	// path writes it (TS-02.R49).
	PeerStop *PeerStopNotice `json:"peer_stop,omitempty"`
	// Mail is display-only detail of mail Chuck served to this agent. Only
	// Chuck's mail paths write it (TS-04.R108).
	Mail *MailNotice `json:"mail,omitempty"`
}

// MailNoticeOrigin marks a notice carrying Chuck mail detail.
const MailNoticeOrigin = "chuck_mail"

// maxMailNoticeBytes bounds one serialized mail detail (TS-04.R108).
const maxMailNoticeBytes = 64 * 1024

// MailNotice is the person's view of mail received inline, sent, or read
// through check_messages. It never reaches agent-facing projections.
type MailNotice struct {
	Direction string       `json:"direction"` // "received" | "sent" | "read"
	Messages  []MailDetail `json:"messages"`
	Error     *MailError   `json:"error,omitempty"`
	Truncated bool         `json:"truncated"`
	// StartsTurn distinguishes a mail wake from mail accompanying another
	// turn. Older notices record only the messages' wake preferences.
	StartsTurn *bool `json:"starts_turn,omitempty"`
}

// MailDetail is one message as the person sees it.
type MailDetail struct {
	MessageID   string `json:"message_id,omitempty"`
	FromName    string `json:"from_name,omitempty"`
	FromAddress string `json:"from_address,omitempty"`
	ToName      string `json:"to_name,omitempty"`
	ToAddress   string `json:"to_address,omitempty"`
	Subject     string `json:"subject"`
	Body        string `json:"body"`
	CreatedAt   string `json:"created_at,omitempty"`
	Wake        bool   `json:"wake"`
}

// MailError is a refused send or read.
type MailError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// MailDetailFromMessage is the one projection of a stored message into mail
// detail, shared by inline delivery and check_messages (INV §2).
func MailDetailFromMessage(m state.Message) MailDetail {
	return MailDetail{
		MessageID: m.MessageID, FromName: m.FromName, FromAddress: m.FromAddress,
		Subject: m.Subject, Body: m.Body, Wake: m.Wake,
		CreatedAt: m.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}

// maxMailFieldRunes bounds each header and error field of a mail record. A
// refused send can carry an unvalidated subject or recipient, and its refusal
// can quote one; accepted mail stays well inside this (TS-04.R108).
const maxMailFieldRunes = 1000

// MailNoticeData builds the history-only notice for one mail record, clipped
// to 64 KiB: header and error fields are bounded first, then bodies drop from
// the last message backward, and messages drop only if headers alone exceed it.
func MailNoticeData(title, description string, mail MailNotice) NoticeData {
	clip := func(s *string) {
		if c := strutil.ClipRunes(*s, maxMailFieldRunes); c != *s {
			*s, mail.Truncated = c, true
		}
	}
	mail.Messages = append([]MailDetail{}, mail.Messages...)
	for i := range mail.Messages {
		m := &mail.Messages[i]
		for _, field := range []*string{&m.MessageID, &m.FromName, &m.FromAddress, &m.ToName, &m.ToAddress, &m.Subject, &m.CreatedAt} {
			clip(field)
		}
	}
	if mail.Error != nil {
		e := *mail.Error
		clip(&e.Code)
		clip(&e.Message)
		mail.Error = &e
	}
	fits := func() bool {
		raw, err := json.Marshal(mail)
		return err == nil && len(raw) <= maxMailNoticeBytes
	}
	for i := len(mail.Messages) - 1; i >= 0 && !fits(); i-- {
		mail.Messages[i].Body = ""
		mail.Truncated = true
	}
	for len(mail.Messages) > 0 && !fits() {
		mail.Messages = mail.Messages[:len(mail.Messages)-1]
		mail.Truncated = true
	}
	return NoticeData{
		Severity:    "info",
		Title:       strutil.ClipRunes(title, maxNoticeTitle),
		Description: strutil.ClipRunes(description, maxNoticeDescription),
		Origin:      MailNoticeOrigin,
		Mail:        &mail,
	}
}

// isMailNotice reports whether a committed notice carries mail detail. Those
// are never deduplicated, so a live agent does not retain their bodies.
func isMailNotice(raw json.RawMessage) bool {
	var notice struct {
		Origin string `json:"origin"`
	}
	return json.Unmarshal(raw, &notice) == nil && notice.Origin == MailNoticeOrigin
}

// PeerStopNotice is the audit metadata of one approved peer Stop. Phase
// "approved" precedes the effect and never claims completion.
type PeerStopNotice struct {
	RequestID   string `json:"request_id"`
	RequesterID string `json:"requester_id"`
	TargetID    string `json:"target_id"`
	Phase       string `json:"phase"` // "approved" | "stopped" | "failed"
}

// Valid bounds peer notice metadata before it is serialized.
func (p *PeerStopNotice) Valid() bool {
	if p == nil {
		return true
	}
	switch p.Phase {
	case "approved", "stopped", "failed":
	default:
		return false
	}
	return p.RequestID != "" && len(p.RequestID) <= 128 && p.RequesterID != "" && p.TargetID != "" &&
		len(p.RequesterID) <= 128 && len(p.TargetID) <= 128
}

const QuotaContinuationNoticeTitle = "Chuck automatically continued this conversation after a quota interruption"

// AnnotationData is a point-in-time capture that a dashboard user has assigned
// to an agent. It deliberately stores the excerpt, rather than a live file
// reference, so later file edits cannot change what was reviewed.
type AnnotationData struct {
	CommandID          string           `json:"command_id,omitempty"`
	Annotations        []Annotation     `json:"annotations"`
	OverallInstruction string           `json:"overall_instruction,omitempty"`
	Target             AnnotationTarget `json:"target"`
	OmitSourceRecord   bool             `json:"omit_source_record,omitempty"`
}

type Annotation struct {
	AnchorKind  string `json:"anchor_kind,omitempty"`
	Seq         int64  `json:"seq,omitempty"`
	Path        string `json:"path,omitempty"`
	Side        string `json:"side,omitempty"` // "old" | "new" for diff-line captures
	StartLine   int    `json:"start_line,omitempty"`
	EndLine     int    `json:"end_line,omitempty"`
	Excerpt     string `json:"excerpt"`
	Instruction string `json:"instruction"`
}

type AnnotationTarget struct {
	Kind              string `json:"kind"` // "self" | "agent"
	AgentID           string `json:"agent_id,omitempty"`
	LinkVersion       *int64 `json:"link_version,omitempty"`
	CreationCommandID string `json:"creation_command_id,omitempty"`
	// Steer delivers a self-targeted batch into the running turn (FS-13.R37).
	Steer bool `json:"steer,omitempty"`
}

// FormatAnnotationBlock is the sole machine-oriented rendering used for both a
// prompt turn and reserved-sender mail. It intentionally includes the captured
// excerpt and anchor rather than asking an agent to infer a location from prose.
func FormatAnnotationBlock(data AnnotationData) string {
	var b strings.Builder
	b.WriteString("[Chuck annotations]\n")
	for i, a := range data.Annotations {
		if a.AnchorKind == "file" {
			fmt.Fprintf(&b, "\n%d. File %s", i+1, a.Path)
			if a.StartLine > 0 {
				fmt.Fprintf(&b, " (lines %d", a.StartLine)
				if a.EndLine > a.StartLine {
					fmt.Fprintf(&b, "–%d", a.EndLine)
				}
				b.WriteString(")")
			}
		} else {
			fmt.Fprintf(&b, "\n%d. Transcript event %d", i+1, a.Seq)
			if a.Path != "" {
				fmt.Fprintf(&b, " — %s", a.Path)
				if a.StartLine > 0 {
					fmt.Fprintf(&b, " (%s lines %d", a.Side, a.StartLine)
					if a.EndLine > a.StartLine {
						fmt.Fprintf(&b, "–%d", a.EndLine)
					}
					b.WriteString(")")
				}
			}
		}
		b.WriteString("\nExcerpt:\n---\n")
		b.WriteString(a.Excerpt)
		b.WriteString("\n---\nInstruction: ")
		b.WriteString(a.Instruction)
		b.WriteByte('\n')
	}
	if data.OverallInstruction != "" {
		b.WriteString("\nOverall instruction: ")
		b.WriteString(data.OverallInstruction)
		b.WriteByte('\n')
	}
	return b.String()
}

// SessionMetaData captures the launch/resume snapshot persisted as session_meta
// records in transcript.ndjson. It intentionally stores env key names only.
type SessionMetaData struct {
	Name            string   `json:"name"`
	Role            string   `json:"role"`
	Project         string   `json:"project"`
	Backend         string   `json:"backend"`
	Model           string   `json:"model"`
	Effort          string   `json:"effort"`
	Fast            bool     `json:"fast"`
	Interface       string   `json:"interface"`
	TerminalDriver  string   `json:"terminal_driver,omitempty"`
	Group           string   `json:"group,omitempty"`
	Cwd             string   `json:"cwd"`
	WorkspaceID     string   `json:"workspace_id,omitempty"`
	SystemPrompt    string   `json:"system_prompt,omitempty"`
	HistoryPrimer   string   `json:"history_primer,omitempty"`
	ResetContext    bool     `json:"reset_context,omitempty"`
	SystemPromptSHA string   `json:"system_prompt_sha,omitempty"`
	ChuckAware      *bool    `json:"chuck_aware"`
	EnvKeys         []string `json:"env_keys,omitempty"`
	// SkipPermissions and AddDirs are part of the frozen composed config: they are
	// resolved once at launch and persisted so resume/switch reproduce the original
	// composition, NOT the current role/project files (techspec §12.4, master-PRD
	// "a running agent's spec is frozen; edits affect future launches only").
	SkipPermissions bool     `json:"skip_permissions,omitempty"`
	AddDirs         []string `json:"add_dirs,omitempty"`
	// LaunchConfig is the frozen federation launch object (§2.5), redacted; empty
	// when the backend has no active source binding. Mirrored here so reindex can
	// rebuild sessions.launch_config_json from the transcript.
	LaunchConfig json.RawMessage `json:"launch_config,omitempty"`
	// ExecutionContract is the frozen effective native selection
	// (TS-02.R53); absent in older records, which stay unknown.
	ExecutionContract *state.ExecutionContract `json:"execution_contract,omitempty"`
	// ExecutionManifest is this process start's requested-delivery record
	// (TS-11.R24); absent in older records, which stay unknown.
	ExecutionManifest *ExecutionManifest `json:"execution_manifest,omitempty"`
	CreatedAt         string             `json:"created_at"`
	ResumedAt         *string            `json:"resumed_at"`
	SessionID         string             `json:"session_id,omitempty"`
	// RuntimeCapabilities is this handshake's normalized advertisement, replaced
	// on every successful launch/resume (TS-02.R35). Nil in older records.
	RuntimeCapabilities *SessionCapabilities `json:"runtime_capabilities,omitempty"`
	// ForkedFrom* record a clone's informational source link (TS-02.R35); empty
	// on every other record, which leaves the stored link untouched.
	ForkedFromAgentID string `json:"forked_from_agent_id,omitempty"`
	ForkedFromSeq     int64  `json:"forked_from_seq,omitempty"`
}

// IsChuckAware resolves omitted legacy metadata to the enabled default.
func (m SessionMetaData) IsChuckAware() bool { return m.ChuckAware == nil || *m.ChuckAware }

// SessionCapabilities is the runtime's provider-independent capability value
// (TS-01.R35). It shares the state package's vocabulary so the snapshot and the
// agent projection cannot drift from what the runtime negotiated.
type SessionCapabilities = state.RuntimeCapabilities

// AllEventTypes is the closed registry of normalized transcript event kinds. It
// exists so every Go consumer that projects events into text can be tested
// exhaustively: a new Ev* constant added without a matching projection rule
// fails the table-driven test rather than silently disappearing from search
// results and pulled context (INV §2, TS-01.R22).
var AllEventTypes = []string{
	EvUserPrompt,
	EvPromptWritten,
	EvPromptUnsent,
	EvAssistantText,
	EvAssistantImage,
	EvToolCall,
	EvToolCallUpdate,
	EvToolResult,
	EvDiff,
	EvPermissionRequest,
	EvPermissionResolved,
	EvQuestionRequest,
	EvQuestionResolved,
	EvSessionMeta,
	EvTurnEnd,
	EvError,
	EvBackendSwitch,
	EvAnnotation,
	EvActivityStarted,
	EvActivityState,
	EvBackgroundTaskState,
	EvForkBoundary,
	EvFileReport,
	EvNotice,
	EvConversationRevision,
	EvSteerResolution,
}
