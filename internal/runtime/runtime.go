// Package runtime implements the agent runtime abstraction (master PRD §4.1):
// the Runtime interface the server programs against, a Registry that dispatches
// by agent.interface, the normalized transcript Event types, and the chat
// runtime over the ACP stdio protocol. Phase 1.1 lays down the pure-data and
// interface scaffolding; the process work lands in later subphases.
package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"syscall"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// LaunchSpec is the fully-composed input to Start. The launch flow (techspec §6)
// builds this from agent identity + project + role + backend/model so the Runtime
// needs no further lookups; a running agent's spec is frozen.
type LaunchSpec struct {
	SideChat *SideChatStart
	Agent    state.Agent // stable identity (agent_id, role, project, backend, model, interface)
	// Generation scopes teardown/exit callbacks to this concrete process launch.
	// Pipeline attempts persist it; manual launches use their fresh hook token.
	Generation string
	Cwd        string // resolved absolute working dir (project.cwd, ~-expanded)
	// CheckoutPath and CheckoutIdentity pin the directory admitted by the
	// readiness gate for this process. Cwd remains the frozen session path.
	CheckoutPath     string
	CheckoutIdentity string
	// WorkspaceID is the pipeline run workspace this cwd belongs to, frozen
	// beside it so resume/switch re-resolve the same checkout (TS-12.R14).
	// Empty for agents outside a run workspace.
	WorkspaceID  string
	AddDirs      []string // project.add_dirs, ~-expanded
	SystemPrompt string   // composed: context_prompt + role.system_prompt — the FROZEN, persisted snapshot
	// HistoryPrimer is the durable bounded bridge owned by this native conversation.
	// It survives resume independently of the frozen persona and is replaced on a new handoff.
	HistoryPrimer string
	// ChuckAware is the frozen shared-awareness choice. Nil is legacy/default on.
	ChuckAware *bool
	// RuntimeAddDirs are product-managed directories exposed to this process only.
	// Persistence snapshots AddDirs, never this overlay, so an unavailable later
	// dashboard start cannot recover a stale managed path from session metadata.
	RuntimeAddDirs []string
	// RuntimeSystemPrompt, when non-empty, is the system prompt fed to the backend
	// process for THIS launch only (session/new + session/load). It is deliberately
	// NOT persisted: runtimeMeta/UpsertSessionMeta always snapshot SystemPrompt, so
	// the frozen sessions.system_prompt stays pristine. Durable conversation
	// bridges use HistoryPrimer instead of this process-only override.
	RuntimeSystemPrompt string
	// RuntimeSystemPromptSuffix is appended only to the process-start prompt. It
	// composes with the effective prompt and HistoryPrimer so managed guidance
	// does not overwrite conversation context or enter the frozen snapshot.
	RuntimeSystemPromptSuffix string
	BackendType               string // "claude-acp" | "codex-acp"
	ModelID                   string // provider model id, e.g. "claude-sonnet-4-6"
	Effort                    string // resolved provider level; empty means omit
	Fast                      bool   // requested fast mode; runtime reports what applied
	// Driver selects the terminal TerminalDriver ("" | "xterm" | "tmux" | "iterm2");
	// ignored by the chat runtime. Empty defaults to the cross-platform xterm/PTY
	// driver. The server validates availability against the capability probe before
	// launch (§3.5), so an unavailable driver never reaches the runtime.
	Driver string
	// TerminalOperation and TerminalAdmission are the Antigravity terminal
	// operation and selection the lifecycle claim admitted. The terminal
	// runtime re-resolves the same evidence and refuses any difference.
	TerminalOperation string
	TerminalAdmission string
	Env               []string // composed env layering (backend then per-model override), "K=V"
	RuntimeEnv        []string // process-only final env; empty means use the frozen Env
	// QuotaCheckEnv is this process's provider environment without hook,
	// resource or coordination layers: the frozen selection an isolated quota
	// check reuses while the process lives (TS-04.R97). Empty means unknown.
	QuotaCheckEnv []string
	// ProviderExecutable is the Claude/Codex executable the shared resolver
	// selected for this process start (TS-04.R75). The terminal runtime runs it
	// directly; chat receives it through the adapter's override key in Env.
	// Empty for other backend types.
	ProviderExecutable string
	// ProviderSource is the winning installed selection layer.
	ProviderSource string
	// AntigravityExecutionIdentity is the identity admitted at lifecycle
	// preflight. Installed starts recheck it at the final child and terminal
	// permit boundaries (TS-04.R137).
	AntigravityExecutionIdentity string
	sidecarExecutorIdentity      string
	chatQualification            AntigravityChatQualification
	SkipPerms                    bool // effective skip_permissions after role/global resolution
	// AutoApproveTools is the current code-derived set of Chuck MCP tool
	// identities allowed once without entering the human permission gate.
	AutoApproveTools map[string]struct{}
	HookToken        string          // per-launch one-time token passed to the agent's hooks
	MCPServers       []MCPServerSpec // messaging MCP server registration; one entry this phase
	// RegisterAntigravityMessaging seals the registration before session setup.
	RegisterAntigravityMessaging func(strictReports bool) (MCPServerSpec, error)
	AntigravityConfig            *AntigravityConfigStart
	admitConfirmedStart          func(commit func() error, install func()) error
	ExtraArgs                    []string             // reserved (e.g. extra adapter flags) — empty this phase
	LastSessionID                string               // prior CLI session id; Resume tries session/load with this
	LastContextPct               float64              // last-known context pct; Resume restores it to the status row
	LastContext                  *state.ContextCounts // exact pair recorded with LastContextPct, nil when unknown
	// LaunchConfig is the frozen configuration-federation launch object (Phase 7
	// techspec §2.5): redacted requested-vs-resolved model/effort/provider, binding
	// backend/provider/profile, source generation + fingerprints, native-inherit
	// flag. Persisted verbatim into sessions.launch_config_json and the transcript
	// session_meta so resume reproduces the frozen high-level snapshot. Empty when
	// the backend has no active source binding.
	LaunchConfig json.RawMessage
	// ExecutionContract is the frozen effective native selection this start
	// realizes (TS-02.R53); persisted with session_meta. ModelID is derived
	// from it by the server composers.
	ExecutionContract *state.ExecutionContract
	// KnowledgeDigest identifies the operating package offered to this process
	// (runtime-only; empty when unavailable). It feeds the execution manifest.
	KnowledgeDigest string
	// nativeInstructions identifies the native Codex instruction text merged
	// ahead of the Chuck layers at process start (nil when none was sent).
	nativeInstructions *ManifestLayer
	// codexAppend delivers the composed Chuck prompt as session/new's standard
	// `systemPrompt` append instead of the CODEX_CONFIG overlay: chosen before
	// spawning for a fresh start on the verified managed Codex artifact
	// (TS-04.R121).
	codexAppend bool
	// Fork, when set, makes Start open a native fork of another agent's
	// provider session instead of a fresh one (FS-01.R36, TS-04.R65). It is
	// one-shot launch input and never persisted as configuration (INV §3).
	Fork *ForkPlan
	// EditStaged keeps a last-message Edit's candidate unpublished until the
	// edit commits (TS-01.R51): Resume defers its session snapshot,
	// session_meta, running session id and status to PublishStaged.
	EditStaged           bool
	AntigravityFirstEdit *AntigravityFirstEdit
	historyQualification AntigravityHistoryQualification
}

// CheckoutIdentity names a live directory independently of its path spelling.
func CheckoutIdentity(path string) string {
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			return fmt.Sprintf("%d:%d", st.Dev, st.Ino)
		}
	}
	return ""
}

func (s LaunchSpec) startCwd() string {
	if s.CheckoutPath != "" {
		return s.CheckoutPath
	}
	return s.Cwd
}

// VerifiedStartCwd rechecks the admitted directory before handing it to a
// process or terminal driver. Standalone callers can use an unpinned spec.
func (s LaunchSpec) VerifiedStartCwd() (string, error) {
	cwd := s.startCwd()
	if s.CheckoutIdentity != "" &&
		(CheckoutIdentity(cwd) != s.CheckoutIdentity || (s.Cwd != cwd && CheckoutIdentity(s.Cwd) != s.CheckoutIdentity)) {
		return "", fmt.Errorf("checkout %q changed before the agent could start", s.Cwd)
	}
	return cwd, nil
}

// Provider-preparation purposes (TS-01.R40): execution intent for one process
// start, never persisted configuration. A quota check prepares its own spec.
const (
	PurposeFresh  = "fresh"
	PurposeResume = "resume"
	PurposeFork   = "fork"
)

// Purpose is this start's provider-preparation purpose.
func (s LaunchSpec) Purpose() string {
	switch {
	case s.Fork != nil:
		return PurposeFork
	case s.LastSessionID != "":
		return PurposeResume
	}
	return PurposeFresh
}

// IsChuckAware resolves omitted legacy choices to the enabled default.
func (s LaunchSpec) IsChuckAware() bool { return s.ChuckAware == nil || *s.ChuckAware }

// ForkPlan is Clone's launch input: the source's native session to fork, and
// the durable copy of its visible transcript through the fork boundary.
type ForkPlan struct {
	PrivatePublication bool
	ProofOnly          bool
	Antigravity        *AntigravityForkPlan
	SourceAgentID      string
	SourceSessionID    string
	SourceSeq          int64
	Prefix             []Event
	HistoryPrimer      string
	// ForkPoint ends the fork at a chosen turn (TS-04.R110); nil forks at the
	// source's latest turn, as plain Clone does.
	ForkPoint *ForkPoint
	// CursorID forks at the provider cursor of the turn after ForkPoint's
	// (TS-04.R128). ForkPoint then only proves the replay's end; it is never
	// sent with a cursor.
	CursorID string
	// InPlace prepares last-message Edit's replacement session for the same
	// agent (TS-04.R113): no transcript prefix or lineage is written, a failure
	// never discards the agent's existing transcript, and a fork point also
	// requires the adapter's complete-turn proof.
	InPlace bool
}

// SideChatStart holds the origin's decisions for one private persistent launch.
// The runtime owns the child process and still uses the normal chat opener.
type SideChatStart struct {
	RecordProcess   func(int, state.ProcessProof) error
	BeginAllocation func() error
	RecordSession   func(string) error
	RecordRefusal   func(string) error
	CanDispose      func(string) bool
	Publish         func(context.Context, state.Agent, state.RunningEntry, state.Status, func(func() error) error) error
}

// isClone reports a fork that creates a new agent's conversation.
func (s LaunchSpec) isClone() bool { return s.Fork != nil && !s.Fork.InPlace }

// StartSystemPrompt is the system prompt handed to the backend process for this
// launch: RuntimeSystemPrompt when set, otherwise the frozen SystemPrompt,
// followed by the separately owned bridge and runtime guidance. Process-start params
// (session/new, session/load) call this; persistence always snapshots the
// pristine SystemPrompt so the frozen sessions.system_prompt never absorbs the
// primer.
func (s LaunchSpec) StartSystemPrompt() string {
	prompt := s.SystemPrompt
	if s.RuntimeSystemPrompt != "" {
		prompt = s.RuntimeSystemPrompt
	}
	if s.HistoryPrimer != "" {
		if prompt != "" {
			prompt += "\n\n"
		}
		prompt += s.HistoryPrimer
	}
	if s.RuntimeSystemPromptSuffix == "" {
		return prompt
	}
	if prompt == "" {
		return s.RuntimeSystemPromptSuffix
	}
	return prompt + "\n\n" + s.RuntimeSystemPromptSuffix
}

// StartAddDirs returns the effective directories handed to the backend process.
// The returned slice is detached from both stored fields so callers cannot
// mutate the frozen snapshot by appending to it.
func (s LaunchSpec) StartAddDirs() []string {
	out := append([]string{}, s.AddDirs...)
	for _, candidate := range s.RuntimeAddDirs {
		seen := false
		for _, existing := range out {
			if existing == candidate {
				seen = true
				break
			}
		}
		if !seen {
			out = append(out, candidate)
		}
	}
	return out
}

// StartEnv returns the environment handed to the process. RuntimeEnv is a
// complete, final-layer view rather than a delta so provider spawning remains
// ignorant of server-owned overlay semantics.
func (s LaunchSpec) StartEnv() []string {
	if len(s.RuntimeEnv) > 0 {
		return s.RuntimeEnv
	}
	return s.Env
}

// MCPServerSpec is one MCP server the agent should connect to. Phase 5 prefers
// the dashboard's in-process HTTP transport, with stdio retained as fallback.
type MCPServerSpec struct {
	Name    string            // "chuck-messaging"
	Type    string            // "http" for streamable HTTP; empty/"stdio" for command fallback
	URL     string            // HTTP transport URL when Type == "http"
	Headers map[string]string // HTTP headers, including X-Chuck-Token
	Command string            // stdio fallback command
	Args    []string          // stdio fallback args
	Env     []string          // "K=V"
}

// TurnRollup is the per-turn summary the runtime gives to the persistence
// indexer after emitting a terminal turn event.
type TurnRollup struct {
	LastSeq        int64
	LastContextPct float64
	LastContext    *state.ContextCounts
	UpdatedAt      string
}

// PersistenceIndexer is implemented by internal/index. It lives here to avoid
// an import cycle: the indexer consumes runtime.Event, while runtime only needs
// this narrow sink interface.
type PersistenceIndexer interface {
	UpsertSessionMeta(agentID string, meta SessionMetaData) error
	OnEvent(agentID string, ev Event) error
	OnTurnEnd(agentID string, rollup TurnRollup) error
	OnEventAndTurnEnd(agentID string, ev Event, rollup TurnRollup) error
	OnEventAndFlushContent(agentID string, ev Event, lastSeq int64, updatedAt string) error
	// FlushPendingContent persists and releases content buffered through
	// lastSeq without touching rollups; a closing generation uses it for a turn
	// that never reached turn_end.
	FlushPendingContent(agentID string, lastSeq int64) error
	// RemoveAgent drops every index row for an agent whose clone launch failed.
	RemoveAgent(agentID string) error
}

type TranscriptWriter interface {
	Append(Event) error
	Sync() error
	Close() error
	NextSeq() int64
	// Discard closes and removes the log; only a failed clone launch uses it.
	Discard() error
}

type TranscriptOpener func(home, agentID string, meta *SessionMetaData) (TranscriptWriter, error)

// Handle is the live, in-memory representation of a started runtime. Returned by
// Start and held by the Registry keyed by agent_id. Not persisted.
type Handle struct {
	AgentID   string
	Pid       int    // == pgid; written to the running row in state.db
	SessionID string // ephemeral CLI session id, written to the running row in state.db
	Fast      bool   // fast mode actually applied by the live session

	// Internal process/stream plumbing (stdin writer, event hub, pending-permission
	// map, cancel fn, …) is added in later subphases.
}

// Runtime is the interface the server programs against (master PRD §4.1). One
// real implementation this phase: ChatRuntime (claude-acp). TerminalRuntime and
// the codex backend are stubs returning ErrNotImplemented (techspec §3.3).
type Runtime interface {
	// Start spawns the CLI, performs the ACP initialize handshake, records the
	// ephemeral session id, inserts the running + initial status rows in state.db,
	// and returns a Handle. The Registry guards against a duplicate Handle.
	Start(ctx context.Context, spec LaunchSpec) (*Handle, error)

	// SendPrompt submits one user turn. Non-blocking: it writes the prompt frame
	// and returns; transcript events stream asynchronously via the agent's hub.
	SendPrompt(ctx context.Context, agentID, text string) error

	// Cancel interrupts the in-progress turn (ACP cancel). Safe to call when idle:
	// it is then a no-op and reports false. The bool is true when a turn or a
	// pending permission was actually interrupted. Does not stop the process.
	Cancel(ctx context.Context, agentID string) (bool, error)

	// CancelGuarded interrupts only the expected live launch generation and turn.
	// A stale generation or turn is a false, nil no-op so task cleanup can never
	// interrupt a later unrelated turn. Cancel remains the unguarded human path.
	CancelGuarded(ctx context.Context, agentID, expectedGeneration, expectedTurn string) (bool, error)

	// Stop terminates the process group, removes the running row from state.db,
	// and sets the status row's state. Idempotent.
	Stop(ctx context.Context, agentID string) error

	// Resume re-attaches to a persisted session. STUB this phase: returns
	// ErrNotImplemented. Signature fixed now for Phase 4.
	Resume(ctx context.Context, spec LaunchSpec, sessionID string) (*Handle, error)

	// StartActivation starts one host-owned, payload-free reasoning turn. before
	// runs while the per-agent turn gate is held and must durably commit the
	// activation's pre-side-effect transition; started is false when the agent is
	// not idle or another turn owns that gate.
	StartActivation(ctx context.Context, agentID, kind string, before func(turnID string) error) (started bool, err error)

	// Permission relays an approve/deny decision back over ACP for a pending
	// permission request. Errors if no such pending request.
	Permission(ctx context.Context, agentID, toolCallID, decision string) error

	// Subscribe returns a channel of normalized events for an agent and an
	// unsubscribe func. Buffered, drop-oldest.
	Subscribe(agentID string) (<-chan Event, func(), error)
}
