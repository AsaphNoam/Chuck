package state

import (
	"database/sql"
	"encoding/json"
	"time"

	"github.com/AsaphNoam/Chuck/internal/attachment"
)

// Agent is the stable identity of an agent. AgentID never changes.
type Agent struct {
	AgentID   string    `json:"agent_id"`
	Name      string    `json:"name"`
	Role      string    `json:"role"`
	Project   string    `json:"project"`
	Backend   string    `json:"backend"`
	Model     string    `json:"model"`
	Effort    string    `json:"effort"`
	Fast      bool      `json:"fast"`
	Interface string    `json:"interface"`
	CreatedAt time.Time `json:"created_at"`
	Group     string    `json:"group,omitempty"`
	Archived  bool      `json:"archived"`
}

// RunningEntry records an active session for an agent.
type RunningEntry struct {
	AgentID    string `json:"agent_id"`
	Generation string `json:"-"`
	PID        int    `json:"pid"`
	SessionID  string `json:"session_id"`
	Interface  string `json:"interface"`
	TTY        string `json:"tty,omitempty"`
	// Driver is the TerminalDriver backing a terminal agent (xterm/tmux/iterm2);
	// empty for chat agents. DriverIDs carries driver-specific identifiers (e.g.
	// the tmux session name, iTerm2 window/tab/session ids). (Phase 6 techspec §3.1.)
	Driver    string            `json:"driver,omitempty"`
	DriverIDs map[string]string `json:"driver_ids,omitempty"`
	HookToken string            `json:"-"`
	StartedAt time.Time         `json:"started_at"`
	// ProcessBirth is the kernel start time of the owned group leader PID,
	// captured from the live child (TS-02.R54). Zero is unknown proof (a legacy
	// row or unavailable platform) and never authorizes a destructive signal.
	ProcessBirth ProcessProof `json:"-"`
	// CheckoutPath and CheckoutIdentity describe the admitted directory for
	// this generation, independent of the current resolution of sessions.cwd.
	CheckoutPath     string `json:"-"`
	CheckoutIdentity string `json:"-"`
	// FastAvailable records whether this live session advertised the backend's
	// fast-mode configuration option (FS-03.R46, TS-04.R46). It is session-scoped
	// rather than identity-scoped: a session's current model decides it, so it is
	// re-decoded on every launch and resume and vanishes with the row on stop.
	FastAvailable bool `json:"fast_available"`
	// SteeringAvailable records whether this live session's adapter advertised the
	// ACP steering extension at handshake (FS-03.R50, TS-04.R49). Session-scoped
	// for the same reason as FastAvailable: it is re-decoded on every launch and
	// resume and vanishes with the row on stop.
	SteeringAvailable bool `json:"steering_available"`
}

// Status is the live, frequently-updated state of an agent.
type Status struct {
	AgentID    string     `json:"agent_id"`
	State      string     `json:"state"`
	Detail     string     `json:"detail,omitempty"`
	LastTrace  string     `json:"last_trace,omitempty"`
	BusySince  *time.Time `json:"busy_since,omitempty"`
	ContextPct float64    `json:"context_pct"`
	*ContextCounts
	// BackgroundRunning is the live generation's running background-task
	// count (TS-02.R59); the durable lifecycle events stay the record.
	BackgroundRunning int   `json:"background_running,omitempty"`
	UpdatedAt         int64 `json:"updated_at"`
}

// ContextCounts is the exact runtime-reported context reading kept beside
// context_pct (TS-02.R39): a non-negative used count and a positive window
// size, present together or not at all. Structs embed it as a pointer so JSON
// flattens it to context_used/context_size and nil omits both (TS-03.R50).
type ContextCounts struct {
	ContextUsed int64 `json:"context_used"`
	ContextSize int64 `json:"context_size"`
}

// contextCountsFromColumns returns the stored pair, or nil when either nullable
// column is absent or the pair is not a valid reading.
func contextCountsFromColumns(used, size sql.NullInt64) *ContextCounts {
	if !used.Valid || !size.Valid || used.Int64 < 0 || size.Int64 <= 0 {
		return nil
	}
	return &ContextCounts{ContextUsed: used.Int64, ContextSize: size.Int64}
}

// contextCountsColumns is the nullable column pair written for c.
func contextCountsColumns(c *ContextCounts) (any, any) {
	if c == nil {
		return nil, nil
	}
	return c.ContextUsed, c.ContextSize
}

// BackgroundTaskStopReason records a confirmed Stop refusal for a live session.
type BackgroundTaskStopReason string

const (
	BackgroundTaskStopAdapterUnsupported  BackgroundTaskStopReason = "adapter_method_unsupported"
	BackgroundTaskStopCodexCLIUnsupported BackgroundTaskStopReason = "codex_cli_method_unsupported"
)

// RuntimeCapabilities is Chuck's normalized, provider-independent vocabulary
// of native session capabilities (TS-01.R35, TS-02.R35). It is populated only
// from a live ACP initialize response, frozen onto the session snapshot for
// stopped-session affordances, and never inferred from backend type or adapter
// version. ImageInput and Fork are nil when the snapshot holds no report (a
// session that never completed a handshake, an old or malformed row); live
// negotiation always records an explicit boolean for both, including
// unsupported. Other capabilities default to false.
type RuntimeCapabilities struct {
	ImageInput               *bool                    `json:"image_input,omitempty"`
	AttachmentInput          *AttachmentInput         `json:"attachment_input,omitempty"`
	Fork                     *bool                    `json:"fork,omitempty"`
	Subagents                bool                     `json:"subagents"`
	BackgroundTasks          bool                     `json:"background_tasks"`
	BackgroundTaskStop       bool                     `json:"background_task_stop"`
	BackgroundTaskStopReason BackgroundTaskStopReason `json:"background_task_stop_refusal,omitempty"`
	FileChangeReports        bool                     `json:"file_change_reports"`
	SessionFailure           bool                     `json:"session_failure"`
	// CompleteTurnFork is the packaged adapter's private complete-turn fork
	// proof (TS-04.R113); legacy snapshots default to false.
	CompleteTurnFork bool `json:"complete_turn_fork"`
	// SessionRewind is the peer's AIR in-place rewind advertisement
	// (TS-04.R126/R127); legacy snapshots default to false.
	SessionRewind      bool                      `json:"session_rewind"`
	AntigravityHistory *AntigravityHistoryRoutes `json:"antigravity_history,omitempty"`
}

// AntigravityHistoryRoutes is the intersection of qualified behavior and
// the executing peer's current advertisement (TS-04.R132).
type AntigravityHistoryRoutes struct {
	Binding        string `json:"binding,omitempty"`
	HeadFork       bool   `json:"head_fork"`
	HistoricalFork bool   `json:"historical_fork"`
	FirstEdit      bool   `json:"first_edit"`
	LaterEdit      bool   `json:"later_edit"`
	ResumeRequired bool   `json:"-"` // passive stopped-chat decision, never a saved capability
}

const (
	AntigravityHeadUnavailable       = "Clone and Fork at the latest reply require qualified Antigravity head fork support."
	AntigravityHistoricalUnavailable = "Fork at an earlier reply requires qualified Antigravity historical fork support."
	AntigravityFirstEditUnavailable  = "Editing the first message requires qualified Antigravity fresh conversation setup and a fork advertisement."
	AntigravityLaterEditUnavailable  = "Editing a later message requires qualified Antigravity conversation rewind and a fork advertisement."
	AntigravityBoundaryUnavailable   = "Chuck could not verify the complete Antigravity history at this conversation point."
	AntigravityResumeRequired        = "Resume the agent so Chuck can recheck Antigravity history support."
	AntigravityOwnerUnavailable      = "Chuck could not check what owns this conversation. Try again."
)

// AttachmentCapabilities is the same bounded input affordance on session reads
// and state snapshots; runtime negotiation remains authoritative at delivery.
type AttachmentInput struct {
	ModelID   string   `json:"model_id"`
	MIMETypes []string `json:"mime_types"`
	MaxBytes  int64    `json:"max_bytes"`
}

type AttachmentCapabilities struct {
	ImageInput    *bool    `json:"image_input,omitempty"`
	Files         bool     `json:"files"`
	MaxFiles      int      `json:"max_files"`
	MaxFileBytes  int64    `json:"max_file_bytes"`
	MaxTotalBytes int64    `json:"max_total_bytes"`
	MaxPixels     int64    `json:"max_pixels"`
	MIMETypes     []string `json:"mime_types,omitempty"`
}

func AttachmentCapabilitiesFor(iface string, caps RuntimeCapabilities) *AttachmentCapabilities {
	if iface != "chat" {
		return nil
	}
	out := &AttachmentCapabilities{ImageInput: caps.ImageInput, Files: true, MaxFiles: attachment.MaxFiles, MaxFileBytes: attachment.MaxFileBytes, MaxTotalBytes: attachment.MaxTotalBytes, MaxPixels: attachment.MaxPixels}
	if input := caps.AttachmentInput; input != nil {
		out.MaxFileBytes = min(out.MaxFileBytes, input.MaxBytes)
		out.MIMETypes = input.MIMETypes
	}
	return out
}

// DecodeRuntimeCapabilities reads a stored snapshot. Anything outside the
// boolean vocabulary, or a malformed value, reads as false operation flags and
// unknown image input and fork (TS-02.R35).
func DecodeRuntimeCapabilities(raw string) RuntimeCapabilities {
	var caps RuntimeCapabilities
	if raw == "" || json.Unmarshal([]byte(raw), &caps) != nil {
		return RuntimeCapabilities{}
	}
	return caps
}

// CanFork reports an explicit fork advertisement; unknown is not support.
func (c RuntimeCapabilities) CanFork() bool { return c.Fork != nil && *c.Fork }

// ForkUnknown reports that no fork report was ever recorded (INV §20).
func (c RuntimeCapabilities) ForkUnknown() bool { return c.Fork == nil }

// CloneAffordance says whether Clone is offered and, when not, why. It is an
// affordance only: the clone route revalidates against a fresh peer (TS-03.R43).
type CloneAffordance struct {
	Available  bool             `json:"available"`
	Reason     string           `json:"reason"`
	Historical *CloneAffordance `json:"historical,omitempty"`
}

// Clone unavailability reasons: bounded, in-vocabulary text (INV §8).
const (
	CloneReasonNotChat  = "Clone is available for chat agents only."
	CloneReasonArchived = "Restore this agent before cloning it."
	CloneReasonNoFork   = "This agent's runtime cannot fork its conversation."
	// CloneReasonForkUnknown: the snapshot holds no fork report at all (INV §20).
	CloneReasonForkUnknown = "This agent's runtime has not reported whether it can fork. Resume the agent so Chuck can check, then clone it."
	CloneReasonNoSession   = "This agent has no conversation to fork yet."
	CloneReasonBusy        = "Cloning needs a completed conversation point. Wait for the current turn or permission to finish."
)

// CloneAvailability is the one rule the projection and the clone route share
// (FS-01.R36, INV §2). busy covers an active turn and an unresolved permission.
func CloneAvailability(iface string, archived bool, caps RuntimeCapabilities, nativeSessionID string, busy bool) CloneAffordance {
	switch {
	case iface != "chat":
		return CloneAffordance{Reason: CloneReasonNotChat}
	case archived:
		return CloneAffordance{Reason: CloneReasonArchived}
	case caps.AntigravityHistory != nil && !caps.AntigravityHistory.HeadFork:
		return CloneAffordance{Reason: AntigravityHeadUnavailable}
	case caps.ForkUnknown():
		return CloneAffordance{Reason: CloneReasonForkUnknown}
	case !caps.CanFork():
		return CloneAffordance{Reason: CloneReasonNoFork}
	case nativeSessionID == "":
		return CloneAffordance{Reason: CloneReasonNoSession}
	case busy:
		return CloneAffordance{Reason: CloneReasonBusy}
	}
	return CloneAffordance{Available: true}
}

// CloneBusyState reports whether a status state blocks Clone.
func CloneBusyState(state string) bool {
	return state == "busy" || state == "waiting_input"
}

// TerminalRecovery names the pending phase and its reason.
type TerminalRecovery struct {
	Phase  string `json:"phase"` // "startup" | "switch"
	Reason string `json:"reason"`
}

// AgentState is the dashboard-ready merge of agent identity, running state, and
// latest status. Timestamps are strings because this shape is sent directly to
// the browser over SSE.
type AgentState struct {
	AgentID   string `json:"agent_id"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	Project   string `json:"project"`
	Backend   string `json:"backend"`
	Model     string `json:"model"`
	Effort    string `json:"effort"`
	Fast      bool   `json:"fast"`
	Interface string `json:"interface"`
	Group     string `json:"group,omitempty"`
	CreatedAt string `json:"created_at"`

	SideChat *SideChatLink `json:"side_chat,omitempty"`

	Running    bool   `json:"running"`
	PID        int    `json:"pid,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
	TTY        string `json:"tty,omitempty"`
	Driver     string `json:"driver,omitempty"`
	StartedAt  string `json:"started_at,omitempty"`
	Generation string `json:"generation,omitempty"`
	// FastAvailable is the live session's fast-mode advertisement, projected from
	// the running row so the chat header can distinguish "off because the model
	// does not offer it" from "off because the person chose it" (FS-03.R46).
	// False for a stopped agent, which renders static text instead.
	FastAvailable bool `json:"fast_available"`
	// SteeringAvailable is the live session's steering advertisement, projected
	// from the running row so the composer offers Steer only where the adapter
	// implements it (FS-03.R50, TS-03.R39). False for a stopped agent and for any
	// adapter that does not advertise the extension, which render no Steer control
	// rather than a disabled one.
	SteeringAvailable bool `json:"steering_available"`
	// RuntimeCapabilities is the session snapshot's frozen advertisement; always
	// present, false operation flags and absent image input when unknown
	// (TS-03.R44/TS-03.R63). An affordance, never authority.
	RuntimeCapabilities    RuntimeCapabilities     `json:"runtime_capabilities"`
	AttachmentCapabilities *AttachmentCapabilities `json:"attachment_capabilities,omitempty"`
	// Clone is the Clone affordance (FS-01.R36, TS-03.R43); always present.
	Clone CloneAffordance `json:"clone"`
	// HistoryRevision is the active conversation revision; Edit is the live
	// agent-level gate for last-message Edit, and EditOperation names an edit
	// that still owns the conversation (FS-01.R61, TS-03.R91).
	HistoryRevision int64           `json:"history_revision"`
	Edit            CloneAffordance `json:"edit"`
	EditOperation   *EditOperation  `json:"edit_operation,omitempty"`
	// EditRecovery is the newest aborted edit whose replacement the person
	// has not acknowledged (FS-01.R61).
	EditRecovery *EditRecovery `json:"edit_recovery,omitempty"`
	// TerminalRecovery is terminal cleanup a failed start or switch still
	// owes. Stop retries it without opening a new generation (FS-09.A65).
	TerminalRecovery *TerminalRecovery `json:"terminal_recovery,omitempty"`
	// TerminalDriver is the driver saved with the last terminal session; a
	// Resume without an explicit driver uses it (FS-09.R97).
	TerminalDriver string `json:"terminal_driver,omitempty"`

	State     string `json:"state"`
	Detail    string `json:"detail"`
	LastTrace string `json:"last_trace,omitempty"`
	BusySince string `json:"busy_since,omitempty"`
	// StateSince is when the state value last changed, NewReplyAt the newest
	// completed reply no one has opened; both epoch milliseconds, omitted when
	// unknown or absent (TS-03.R101).
	StateSince int64     `json:"state_since,omitempty"`
	NewReplyAt int64     `json:"new_reply_at,omitempty"`
	Task       *CardTask `json:"task,omitempty"`
	ContextPct float64   `json:"context_pct"`
	*ContextCounts
	// BackgroundRunning is the live count of running background tasks, zero
	// (omitted) unless the agent has a running row (FS-02.R83, TS-02.R59).
	BackgroundRunning int `json:"background_running,omitempty"`
	// QuestionDispatch derives from exact question input receipts.
	QuestionDispatch string `json:"question_dispatch,omitempty"`

	UnreadMessages int                  `json:"unread_messages,omitempty"`
	LastSentAt     string               `json:"last_sent_at,omitempty"`
	UpdatedAt      int64                `json:"updated_at"`
	Archived       bool                 `json:"archived"`
	Pipeline       *PipelineAssociation `json:"pipeline,omitempty"`
	// Workspace is the run checkout this conversation's session is frozen to,
	// from its retained record (TS-09.R65); absent for ordinary agents.
	Workspace *PipelineWorkspace `json:"workspace,omitempty"`
	Quota     *QuotaProjection   `json:"quota,omitempty"`
	// SubscriptionQuota is the agent's backend-scope provider snapshot, shared by
	// every agent of the scope, running or stopped (FS-09.R83, TS-03.R85);
	// absent for a backend without a subscription view.
	SubscriptionQuota *SubscriptionQuota `json:"subscription_quota,omitempty"`
	// HistoryState is the conversation's history health, "ok" or "degraded";
	// absent is legacy unknown, not verified healthy. HistoryReason is a bounded
	// vocabulary set only while degraded (FS-03.R99, TS-03.R73).
	HistoryState  string `json:"history_state,omitempty"`
	HistoryReason string `json:"history_reason,omitempty"`
}

// AgentStateUpdate is the payload published after Manager recomputes an agent.
// Normal updates embed AgentState fields; hard deletes publish Removed=true.
type AgentStateUpdate struct {
	AgentState
	Removed bool `json:"removed,omitempty"`
}

// HookPayload is the POST /api/hook body after token extraction.
type HookPayload struct {
	AgentID    string   `json:"agent_id"`
	Event      string   `json:"event"`
	State      string   `json:"state,omitempty"`
	Detail     string   `json:"detail,omitempty"`
	LastTrace  string   `json:"last_trace,omitempty"`
	ContextPct *float64 `json:"context_pct,omitempty"`
	PID        int      `json:"pid,omitempty"`
	SessionID  string   `json:"session_id,omitempty"`
	TTY        string   `json:"tty,omitempty"`
	TS         int64    `json:"ts,omitempty"`
	// Fields for file_edit / command hook events (Phase 4 file/command tracking).
	Path       string `json:"path,omitempty"`
	Command    string `json:"command,omitempty"`
	ToolCallID string `json:"tool_call_id,omitempty"`
	Seq        int64  `json:"seq,omitempty"`
	Timestamp  string `json:"timestamp,omitempty"` // RFC3339; fallback if TS is absent
}

// Message is one agent-to-agent mailbox entry (Phase 5 techspec §4.1). The
// dashboard server is the sole writer. from_agent is always the sender's
// session-bound agent_id (never a spoofable argument).
type Message struct {
	MessageID             string     `json:"message_id"`
	FromAgent             string     `json:"from_agent"`
	FromAddress           string     `json:"from_address"`
	FromName              string     `json:"from_name"`
	ToAgent               string     `json:"to_agent"`
	Subject               string     `json:"subject"`
	Body                  string     `json:"body"`
	CreatedAt             time.Time  `json:"created_at"`
	Read                  bool       `json:"read"`
	ReadAt                *time.Time `json:"read_at,omitempty"`
	DeliveredVia          string     `json:"delivered_via"`
	Wake                  bool       `json:"wake"`
	InlineDeliveryTurnKey string     `json:"inline_delivery_turn_key,omitempty"`
	InReplyTo             string     `json:"in_reply_to,omitempty"`
}

// Availability values for LiveAgent: an agent that is running right now, or a
// stopped chat agent a message wakes before delivery (FS-06.R22).
const (
	AvailabilityRunning         = "running"
	AvailabilityStoppedWakeable = "stopped_wakeable"
	// AvailabilityStopped marks a durable stopped identity in the context
	// recipient directory. It is deliberately distinct from stopped_wakeable:
	// a context grant starts no process, so this value must never be read as a
	// promise that mail would wake the agent (FS-15.R17).
	AvailabilityStopped = "stopped"
)

// LiveAgent is an addressable agent — running, or stopped and wakeable — joined
// with identity and latest status: the unit list_agents returns and
// ResolveRecipient matches against (techspec §3.2, §3.3). State always carries
// the agent's latest durable status, so a stopped agent still reports the state
// it ended in; Availability is what tells a sender that delivery implies a wake.
type LiveAgent struct {
	AgentID      string  `json:"agent_id"`
	Name         string  `json:"name"`
	Role         string  `json:"role"`
	Project      string  `json:"project"`
	Interface    string  `json:"interface"`    // "chat" | "terminal"
	Address      string  `json:"address"`      // canonical "role@project"
	State        string  `json:"state"`        // latest status state, or "unknown"
	Availability string  `json:"availability"` // "running" | "stopped_wakeable"
	Detail       string  `json:"detail"`
	ContextPct   float64 `json:"context_pct"`
}

// AgentRef is a compact reference returned in ambiguous-recipient errors so the
// sender can re-address by agent_id (techspec §9).
type AgentRef struct {
	AgentID string `json:"agent_id"`
	Name    string `json:"name"`
	Address string `json:"address"`
}

// PipelineRunRecord is the durable machine-state row. JSON blobs contain the
// immutable model-neutral template/run snapshot and are decoded by
// internal/pipeline, keeping internal/state independent of the orchestrator.
type PipelineRunRecord struct {
	RunID               string          `json:"run_id"`
	TemplateID          string          `json:"template_id"`
	TemplateSnapshot    json.RawMessage `json:"template_snapshot"`
	DisplayName         string          `json:"display_name"`
	Project             string          `json:"project"`
	Goal                string          `json:"goal"`
	Inputs              json.RawMessage `json:"inputs"`
	Assignments         json.RawMessage `json:"assignments"`
	State               string          `json:"state"`
	Revision            int64           `json:"revision"`
	PendingAction       string          `json:"pending_action"`
	CurrentStageID      string          `json:"current_stage_id"`
	CurrentTaskID       string          `json:"current_task_id,omitempty"`
	OrchestratorAgentID string          `json:"orchestrator_agent_id,omitempty"`
	CurrentAttemptID    string          `json:"current_attempt_id"`
	CurrentAgentID      string          `json:"current_agent_id"`
	AttentionReason     string          `json:"attention_reason"`
	ControllerFailures  int             `json:"controller_failures"`
	ControllerRetryAt   *time.Time      `json:"controller_retry_at,omitempty"`
	ControllerLastError string          `json:"controller_last_error"`
	// RecoveryRoundsUsed counts automatic repair/revisit rounds in the
	// current allowance; PauseQuestion is an open question (TS-09.R70).
	RecoveryRoundsUsed int       `json:"recovery_rounds_used"`
	RecoveryLimit      int       `json:"recovery_limit"`
	PauseQuestion      string    `json:"pause_question,omitempty"`
	FinalOutcome       string    `json:"final_outcome"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

type PipelineAttemptRecord struct {
	AttemptID         string          `json:"attempt_id"`
	RunID             string          `json:"run_id"`
	StageID           string          `json:"stage_id"`
	AttemptNo         int             `json:"attempt_no"`
	VisitNo           int             `json:"visit_no"`
	ParentAttemptID   string          `json:"parent_attempt_id,omitempty"`
	AgentID           string          `json:"agent_id,omitempty"`
	AgentGeneration   string          `json:"agent_generation,omitempty"`
	Backend           string          `json:"backend"`
	Model             string          `json:"model"`
	Effort            string          `json:"effort"`
	Fast              bool            `json:"fast"`
	State             string          `json:"state"`
	AssignmentText    string          `json:"assignment_text"`
	AssignmentHash    string          `json:"assignment_hash"`
	AssignmentVersion int             `json:"assignment_version"`
	ReportOutcome     string          `json:"report_outcome,omitempty"`
	ReportSummary     string          `json:"report_summary,omitempty"`
	ReportDetails     string          `json:"report_details,omitempty"`
	ReportChecks      string          `json:"report_checks,omitempty"`
	ReportOutputs     json.RawMessage `json:"report_outputs"`
	ReportedAt        *time.Time      `json:"reported_at,omitempty"`
	QuiescentAt       *time.Time      `json:"quiescent_at,omitempty"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
}

// PipelineAttemptWindow identifies one execution interval for the read-only
// delegated-agent projection. It deliberately carries no pipeline authority:
// callers derive it from a run detail and state uses it only to target tasks.
type PipelineAttemptWindow struct {
	AttemptID       string
	AgentID         string
	AgentGeneration string
	CreatedAt       time.Time
	NextCreatedAt   *time.Time
}

// PipelineAgentSnapshot is the reload-safe identity/running/status join used
// by pipeline supervision. Identity or status can be absent after retention or
// manual repair, so the booleans preserve that distinction for an honest UI
// fallback rather than making the whole read fail.
type PipelineAgentSnapshot struct {
	AgentID       string
	Name          string
	IdentityFound bool
	StatusFound   bool
	Running       bool
	State         string
	Detail        string
	Fast          bool
}

// PipelineDelegatedTask is the narrow task projection for pipeline run detail.
// It intentionally excludes instructions, arms, attachments, and all task
// control-plane fields.
type PipelineDelegatedTask struct {
	AttemptID             string
	TaskID                string
	DisplayName           string
	State                 string
	Outcome               string
	OutcomeSummary        string
	AssignedAgentID       string
	Agent                 PipelineAgentSnapshot
	DelegatedTotal        int
	DelegatedRunningCount int
}

type PipelineValueRecord struct {
	RunID           string    `json:"run_id"`
	Name            string    `json:"name"`
	Value           string    `json:"value"`
	SourceKind      string    `json:"source_kind"`
	SourceAttemptID string    `json:"source_attempt_id,omitempty"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// PipelineProposalRecord is the durable, canonical result of a Chucky
// proposal tool call. Its payload stays opaque here so state remains independent
// of the pipeline package's template and run request types.
// DeclinedAt is nil for a record nobody rejected.
type PipelineProposalRecord struct {
	ProposalID string          `json:"proposal_id"`
	Kind       string          `json:"kind"`
	Digest     string          `json:"digest"`
	Payload    json.RawMessage `json:"payload"`
	CreatedAt  time.Time       `json:"created_at"`
	DeclinedAt *time.Time      `json:"declined_at,omitempty"`
}

type CreatePipelineRunParams struct {
	Run            PipelineRunRecord
	RequestID      string
	RequestHash    string
	Values         []PipelineValueRecord
	InitialAttempt *PipelineAttemptRecord
	// InitialStageTask is inserted in the same transaction as a v2 run. It is
	// nil only for retained legacy callers.
	InitialStageTask *CreatePipelineStageTaskParams
	// Workspace is the run's frozen workspace intent (TS-09.R61). It commits
	// with the run so no agent can start before the selection is durable.
	Workspace *PipelineWorkspace
}

type PipelineRunUpdate struct {
	State            string
	PendingAction    string
	CurrentStageID   string
	CurrentAttemptID string
	CurrentAgentID   string
	AttentionReason  string
	FinalOutcome     string
	UpdatedAt        time.Time
	MarkRoomTeardown bool
	// PauseQuestion is the owner's concrete question while the run waits for
	// the person's answer; every other update clears it (FS-14.R99).
	PauseQuestion string
}

type PipelineAssociation struct {
	RunID     string `json:"run_id"`
	RunName   string `json:"run_name"`
	StageID   string `json:"stage_id"`
	AttemptID string `json:"attempt_id"`
	AttemptNo int    `json:"attempt_no"`
}
