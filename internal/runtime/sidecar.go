package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Contextual sidecars (TS-15): one bounded, consumer-owned operation over a
// conversation's selected context. The runtime owns only the temporary
// provider execution; admission, context selection and publication belong to
// the server and its consumer.
//
// Native routes (operator-approved 2026-12-10), each falling back to the fresh
// route: a temporary context on the same provider/model with the consumer's
// evidence. Codex's native route needs Chuck's packaged codex-acp patch, which
// advertises _meta.chuck.ephemeralForkVersion and forks with Codex's ephemeral
// thread/fork: an in-memory thread never written, listed or indexed.
// Claude's native route (operator-approved 2026-12-10) passes SDK resume +
// forkSession with persistSession:false through _meta.claudeCode.options: a
// never-persisted, tool-free fork of the origin's saved conversation (R2).

const (
	SidecarRouteFresh  = "fresh"
	SidecarRouteNative = "native"

	// SidecarDefaultTimeout bounds one attempt's provider execution (R5).
	SidecarDefaultTimeout = 3 * time.Minute
	// SidecarMaxInputBytes bounds the composed instructions and evidence.
	SidecarMaxInputBytes = 128 * 1024
	// SidecarMaxOutputBytes bounds the collected reply.
	SidecarMaxOutputBytes = 16 * 1024
	sidecarName           = "Chuck sidecar"
)

// SidecarStatus is the typed terminal outcome of one attempt (R7).
type SidecarStatus string

const sidecarStaleReason = "The originating conversation changed. Retry to use its current context."

const (
	SidecarSucceeded   SidecarStatus = "succeeded"
	SidecarUnavailable SidecarStatus = "unavailable" // no isolated same-selection route
	SidecarStale       SidecarStatus = "stale_context"
	SidecarQuota       SidecarStatus = "quota"
	SidecarFailed      SidecarStatus = "provider_failed"
	SidecarTimeout     SidecarStatus = "timeout"
	SidecarCancelled   SidecarStatus = "cancelled"
	// SidecarIsolation means the provider attempted a tool or permission the
	// read-only surface does not offer; the result is discarded (R4).
	SidecarIsolation SidecarStatus = "isolation_violated"
	// SidecarCleanupFailed means a provider reply arrived but owned temporary
	// execution could not be shown disposed (R8).
	SidecarCleanupFailed SidecarStatus = "cleanup_failed"
)

// SidecarSpec is one attempt. Selection is the frozen effective provider/model
// of the originating conversation, sanitized like a quota check's: no hooks,
// coordination, instructions or MCP. Instructions and Input are composed by the
// consumer; the runtime adds nothing ambient.
type SidecarSpec struct {
	Consumer  string
	AttemptID string
	Selection QuotaCheckSpec
	// Origin names the frozen provider conversation for the native route; nil
	// or an unsupported provider selects the fresh route.
	Origin     *SidecarOrigin
	Provenance SidecarProvenance
	// Revalidate checks the consumer's frozen identity at provider admission
	// and before returning a cleaned result.
	Revalidate   func(native bool) bool
	Instructions string
	Input        string
	Timeout      time.Duration // 0 selects SidecarDefaultTimeout
	// Retrieval offers the attempt's bounded read-only tools; nil offers none.
	Retrieval *SidecarRetrieval
	// ScratchOwner tags the attempt's temporary working directory with the
	// Chuck home that owns it (SidecarScratchOwner), so that home's startup
	// can remove what a crash left behind (R8/R9). Empty leaves it untagged.
	ScratchOwner string
	Antigravity  *AntigravitySidecarPlan
}

// sidecarScratchPrefix starts every sidecar's temporary working directory.
const sidecarScratchPrefix = "chuck-sidecar-"

// SidecarScratchOwner derives the scratch tag of one Chuck home. Distinct
// homes sharing a temporary directory never match each other's tags.
func SidecarScratchOwner(home string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(home)))
	return hex.EncodeToString(sum[:8])
}

func validScratchOwner(owner string) bool {
	if len(owner) != 16 {
		return false
	}
	_, err := hex.DecodeString(owner)
	return err == nil
}

// RemoveSidecarScratch removes the temporary working directories a previous
// run of owner's home left behind after a crash. Call it only while none of
// that home's sidecars can run, before its worker starts. It removes real
// directories carrying owner's tag and nothing else: other homes' and
// untagged directories, and symlinks, are left alone (TS-15.R8/R9).
func RemoveSidecarScratch(owner string) (int, error) {
	return removeSidecarScratch(sidecarScratchPrefix, owner, nil)
}

func removeSidecarScratch(prefix, owner string, keep map[string]bool) (int, error) {
	if !validScratchOwner(owner) {
		return 0, fmt.Errorf("runtime: invalid sidecar scratch owner %q", owner)
	}
	matches, err := filepath.Glob(filepath.Join(os.TempDir(), prefix+owner+"-*"))
	if err != nil {
		return 0, err
	}
	removed := 0
	var errs []error
	for _, dir := range matches {
		if keep[dir] {
			continue
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			errs = append(errs, err)
			continue
		}
		removed++
	}
	return removed, errors.Join(errs...)
}

// SidecarProvenance identifies the retained evidence used by an attempt.
// The originating provider session identity is private operational data.
type SidecarProvenance struct {
	Revision  int64  `json:"revision"`
	Head      int64  `json:"head"`
	SessionID string `json:"-"`
}

// SidecarRetrieval is the one MCP server an attempt may use and the only tool
// names it may call there (R4). Any other tool call fails the attempt.
type SidecarRetrieval struct {
	Server MCPServerSpec
	Tools  []string
}

// admits reports whether a tool call (a session update's update or a
// permission request's toolCall) carries the adapter-assigned identity of an
// offered tool. Each provider has one identity the model cannot write:
// Claude's _meta.claudeCode.toolName (mcp__<server>__<tool>), and Codex's MCP
// item, rendered as the "<server>: <tool>" title together with the rawInput
// server/tool pair. Claude's rawInput is model input and its title can carry
// a command, so neither identifies a Claude tool; a Codex title alone could be
// a command line (TS-15.R4).
func (r *SidecarRetrieval) admits(provider string, call sidecarToolCall) bool {
	if r == nil {
		return false
	}
	for _, tool := range r.Tools {
		switch provider {
		case "claude-acp":
			if call.Meta.ClaudeCode.ToolName == "mcp__"+r.Server.Name+"__"+tool {
				return true
			}
		case "codex-acp":
			if call.Title == r.Server.Name+": "+tool && call.RawInput.Server == r.Server.Name && call.RawInput.Tool == tool {
				return true
			}
		}
	}
	return false
}

// sidecarToolCall is the identity-bearing part of an ACP tool call.
type sidecarToolCall struct {
	ToolCallID string `json:"toolCallId"`
	Title      string `json:"title"`
	RawInput   struct {
		Server string `json:"server"`
		Tool   string `json:"tool"`
	} `json:"rawInput"`
	Meta struct {
		ClaudeCode struct {
			ToolName string `json:"toolName"`
		} `json:"claudeCode"`
	} `json:"_meta"`
}

// SidecarOrigin is the originating provider session and the directory its
// saved conversation belongs to. It is private operational data (R9).
type SidecarOrigin struct {
	SessionID string
	Cwd       string
}

// SidecarUsage is provider-reported token accounting. Absent telemetry stays
// nil; it is never inferred (R7).
type SidecarUsage struct {
	InputTokens       int `json:"input_tokens"`
	OutputTokens      int `json:"output_tokens"`
	CachedReadTokens  int `json:"cached_read_tokens"`
	CachedWriteTokens int `json:"cached_write_tokens"`
}

// SidecarOutcome is delivered only to the requesting consumer. A succeeded
// outcome still needs exact-attempt admission and consumer validation before
// anything is published (R7, R9).
type SidecarOutcome struct {
	Consumer  string        `json:"consumer"`
	AttemptID string        `json:"attempt_id"`
	Status    SidecarStatus `json:"status"`
	Reason    string        `json:"reason,omitempty"`
	Text      string        `json:"text,omitempty"`
	Clipped   bool          `json:"clipped,omitempty"`
	Route     string        `json:"route"`
	// NativeFailure explains why a preferred native attempt fell back.
	NativeFailure string            `json:"native_failure,omitempty"`
	Backend       string            `json:"backend"`
	ModelID       string            `json:"model_id,omitempty"`
	Usage         *SidecarUsage     `json:"usage,omitempty"`
	Provenance    SidecarProvenance `json:"provenance"`
	// SessionID is private operational data for cleanup reconciliation; it
	// stays out of consumer and public projections (R9).
	SessionID          string `json:"-"`
	Cleaned            bool   `json:"cleaned"`
	promptMayHaveRun   bool
	nativeResultFenced bool
}

// SidecarRoutes reports the isolated routes the pinned adapter for backendType
// can run.
// Codex's native route also needs the adapter to advertise ephemeral forks.
func SidecarRoutes(backendType string) (native, fresh bool) {
	ok := backendType == "claude-acp" || backendType == "codex-acp"
	return ok, ok
}

// codexEphemeralForkVersion is the patched codex-acp ephemeral-fork contract.
const codexEphemeralForkVersion = 1

// advertisesCodexEphemeralFork reports whether initialize advertises the
// patched adapter's ephemeral fork.
func advertisesCodexEphemeralFork(initRes json.RawMessage) bool {
	var r struct {
		Meta struct {
			Chuck struct {
				EphemeralForkVersion int `json:"ephemeralForkVersion"`
			} `json:"chuck"`
		} `json:"_meta"`
	}
	return json.Unmarshal(initRes, &r) == nil && r.Meta.Chuck.EphemeralForkVersion == codexEphemeralForkVersion
}

// sidecarNative reports whether spec runs the native route.
func sidecarNative(spec SidecarSpec) bool {
	native, _ := SidecarRoutes(spec.Selection.BackendType)
	return native && spec.Origin != nil && spec.Origin.SessionID != "" && spec.Origin.Cwd != ""
}

// codexSidecarDisabledFeatures turns off every capability the pinned Codex
// enables by default beyond plain replies: shell and exec, browser, computer,
// apps, plugins, skills, memories, subagents, images and tool suggestions.
// Codex has no tool allowlist, so the sink also fails any tool call (R4).
var codexSidecarDisabledFeatures = []string{"apps", "browser_use", "browser_use_external", "browser_annotation_api",
	"code_mode_host", "computer_use", "goals", "hooks", "image_generation", "in_app_browser", "in_app_local_automation",
	"memories", "multi_agent", "plugins", "remote_plugin", "shell_snapshot", "shell_tool", "skill_mcp_dependency_install",
	"skill_search", "sleep_tool", "tool_suggest", "unified_exec", "view_image", "workspace_dependencies"}

// codexSidecarMode is Codex ACP's read-only agent mode. The adapter sends its
// mode's sandbox and approval policy with every prompt, overriding the config
// overlay, so the mode itself must be read-only: its read-only sandbox has no
// writable root, and every edit asks for approval, which the sink refuses.
// The default "agent" mode would auto-approve apply_patch inside temporary
// directories before the sink could discard the answer (SIDECAR-DESIGN-1).
const codexSidecarMode = "read-only"

// withCodexSidecarIsolation extends the quota check's MCP isolation with a
// read-only sandbox, no approval escalation, no web search and every
// default-on tool feature disabled, and starts the adapter in its read-only
// mode. It keeps the user's native instruction files, which the parent
// conversation also sees.
func withCodexSidecarIsolation(env []string) ([]string, error) {
	env, err := withCodexIsolation(env, true)
	if err != nil {
		return nil, err
	}
	overlay := map[string]any{}
	if json.Unmarshal([]byte(envValue(env, "CODEX_CONFIG")), &overlay) != nil {
		return nil, errQuotaCheckUnsupported
	}
	overlay["sandbox_mode"] = "read-only"
	overlay["approval_policy"] = "never"
	overlay["web_search"] = "disabled"
	for _, name := range codexSidecarDisabledFeatures {
		overlay["features."+name] = false
	}
	encoded, err := json.Marshal(overlay)
	if err != nil {
		return nil, err
	}
	env = append(stripEnv(stripEnv(env, "CODEX_CONFIG"), "INITIAL_AGENT_MODE"), "CODEX_CONFIG="+string(encoded))
	return append(env, "INITIAL_AGENT_MODE="+codexSidecarMode), nil
}

// sidecarSink is the attempt-private collector. It never reaches a transcript,
// event bus, registry or parent session (R7).
type sidecarSink struct {
	mu        sync.Mutex
	retrieval *SidecarRetrieval
	// provider is the adapter type whose tool identity the sink trusts.
	provider string
	// allowed holds tool call ids that named an offered retrieval tool.
	allowed   map[string]bool
	sessionID string
	reply     strings.Builder
	clipped   bool
	tool      bool
	titled    bool
	failure   *SessionFailureRecord
	rateLimit rateLimitEvidence
}

func (s *sidecarSink) onNotification(method string, params json.RawMessage) {
	if method != "session/update" {
		return
	}
	sessionID, kind := peekSessionUpdate(params)
	s.mu.Lock()
	defer s.mu.Unlock()
	if sessionID != s.sessionID || s.sessionID == "" {
		if s.provider == antigravityBackendType && (kind == "tool_call" || kind == "tool_call_update") {
			s.tool = true
		}
		return
	}
	if failure, ok := decodeSessionFailureRecord(params); ok {
		if s.failure == nil || failure.ID == s.failure.ID && failure.Revision > s.failure.Revision || failure.Quota && !s.failure.Quota {
			s.failure = &failure
		}
		return
	}
	switch kind {
	case "usage_update":
		s.rateLimit.observe(params)
	case "session_info_update":
		var su struct {
			Update struct {
				Title *string `json:"title"`
			} `json:"update"`
		}
		if json.Unmarshal(params, &su) == nil && su.Update.Title != nil && *su.Update.Title == sidecarName {
			s.titled = true
		}
	case "agent_message_chunk":
		var su struct {
			Update struct {
				Content struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
			} `json:"update"`
		}
		if json.Unmarshal(params, &su) != nil || su.Update.Content.Type != "text" {
			return
		}
		text := su.Update.Content.Text
		if room := SidecarMaxOutputBytes - s.reply.Len(); len(text) > room {
			for room > 0 && !utf8.RuneStart(text[room]) {
				room--
			}
			text, s.clipped = text[:room], true
		}
		s.reply.WriteString(text)
	case "tool_call", "tool_call_update":
		var su struct {
			Update sidecarToolCall `json:"update"`
		}
		_ = json.Unmarshal(params, &su)
		id := su.Update.ToolCallID
		if id != "" && s.allowed[id] {
			return
		}
		if kind == "tool_call" && id != "" && s.retrieval.admits(s.provider, su.Update) {
			if s.allowed == nil {
				s.allowed = map[string]bool{}
			}
			s.allowed[id] = true
			// The answer is what follows the last retrieval, not the narration
			// that announced it.
			s.reply.Reset()
			s.clipped = false
			return
		}
		s.tool = true
	}
}

func (s *sidecarSink) onRequest(req *IncomingRequest) {
	if s.provider == antigravityBackendType {
		s.mu.Lock()
		s.tool = true
		s.mu.Unlock()
	}
	// No permission, elicitation, file or terminal authority is offered.
	if req.Method == "session/request_permission" {
		if option := s.retrievalPermission(req.Params); option != "" {
			_ = req.Respond(map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": option}})
			return
		}
		_ = req.Respond(map[string]any{"outcome": map[string]any{"outcome": "cancelled"}})
		s.mu.Lock()
		s.tool = true
		s.mu.Unlock()
		return
	}
	_ = req.RespondError(-32601, "not supported by a Chuck sidecar")
}

// retrievalPermission returns the one-time allow option for a permission
// request on a call already admitted as an offered retrieval tool, or "" to
// refuse. Codex correlates an MCP approval to the call it announced by id, so
// an approval for an unannounced call is refused. Claude pre-allows the
// offered tools; should it still ask, its adapter-assigned tool name decides.
func (s *sidecarSink) retrievalPermission(params json.RawMessage) string {
	var p struct {
		ToolCall sidecarToolCall `json:"toolCall"`
		Options  []struct {
			OptionID string `json:"optionId"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	if json.Unmarshal(params, &p) != nil || s.retrieval == nil {
		return ""
	}
	id := p.ToolCall.ToolCallID
	s.mu.Lock()
	admitted := id != "" && s.allowed[id]
	s.mu.Unlock()
	if !admitted && (s.provider != "claude-acp" || !s.retrieval.admits(s.provider, p.ToolCall)) {
		return ""
	}
	for _, o := range p.Options {
		if o.Kind == "allow_once" {
			s.mu.Lock()
			if s.allowed == nil {
				s.allowed = map[string]bool{}
			}
			if id != "" {
				s.allowed[id] = true
			}
			s.mu.Unlock()
			return o.OptionID
		}
	}
	return ""
}

func (s *sidecarSink) toolAttempted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tool
}

// RunSidecar performs one attempt, preferring the native route. It never
// touches a registered agent, transcript, event sink, prompt queue or parent
// session, and it disposes every temporary resource it created before
// returning. A native attempt that could not run, and whose resources were
// disposed, falls back to the fresh route on the same selection (R2).
func (c *ChatRuntime) RunSidecar(ctx context.Context, spec SidecarSpec) SidecarOutcome {
	run := c.runSidecarRoute
	native := sidecarNative(spec)
	if spec.Selection.BackendType == antigravityBackendType {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, sidecarTimeout(spec))
		defer cancel()
		run = c.runAntigravitySidecarRoute
		native = spec.Antigravity != nil && spec.Antigravity.SourceCut.Valid(spec.Provenance.SessionID) &&
			spec.Antigravity.NativeBinding != ""
	}
	if !native {
		return run(ctx, spec, false)
	}
	out := run(ctx, spec, true)
	if spec.Selection.BackendType == antigravityBackendType {
		return c.ContinueAntigravitySidecarFresh(ctx, spec, out, false)
	}
	// A native fence that fails while the frozen identity still holds means
	// the parent only advanced or was busy: the native snapshot may hold later
	// turns, but the frozen prefix is intact, so the fresh route can use it.
	// An Edit, rewind or selection change fails the identity check and stays
	// a stale-context failure (R1/R2/R6).
	appended := out.Status == SidecarStale && spec.Revalidate != nil && spec.Revalidate(false)
	if (out.Status == SidecarUnavailable || out.Status == SidecarFailed || appended) && out.Cleaned && ctx.Err() == nil {
		reason := out.Reason
		out = run(ctx, spec, false)
		out.NativeFailure = reason
	}
	return out
}

// ContinueAntigravitySidecarFresh keeps the original attempt and input. The
// consumer can discard a confirmed native result at its publication fence.
func (c *ChatRuntime) ContinueAntigravitySidecarFresh(ctx context.Context, spec SidecarSpec, out SidecarOutcome, publicationFenced bool) SidecarOutcome {
	if out.Route != SidecarRouteNative || !out.Cleaned {
		return out
	}
	if err := ctx.Err(); err != nil {
		return failAntigravitySidecarContext(out, err)
	}
	if publicationFenced && out.Status == SidecarSucceeded {
		out.Status, out.Reason = SidecarStale, sidecarStaleReason
		out.Text, out.Clipped = "", false
		out.nativeResultFenced = true
	}
	prePrompt := !out.promptMayHaveRun &&
		(out.Status == SidecarUnavailable || out.Status == SidecarFailed || out.Status == SidecarStale)
	if (!prePrompt && !out.nativeResultFenced) || spec.Revalidate == nil || !spec.Revalidate(false) {
		return out
	}
	fresh := c.runAntigravitySidecarRoute(ctx, spec, false)
	fresh.NativeFailure = out.Reason
	return fresh
}

func sidecarTimeout(spec SidecarSpec) time.Duration {
	if spec.Timeout > 0 {
		return spec.Timeout
	}
	return SidecarDefaultTimeout
}

func (c *ChatRuntime) runSidecarRoute(ctx context.Context, spec SidecarSpec, native bool) SidecarOutcome {
	route := SidecarRouteFresh
	if native {
		route = SidecarRouteNative
	}
	out := SidecarOutcome{Consumer: spec.Consumer, AttemptID: spec.AttemptID, Route: route,
		Backend: spec.Selection.BackendType, ModelID: spec.Selection.ModelID, Provenance: spec.Provenance, Cleaned: true}
	fail := func(status SidecarStatus, reason string) SidecarOutcome {
		out.Status, out.Reason = status, reason
		return out
	}
	if _, fresh := SidecarRoutes(spec.Selection.BackendType); !fresh || spec.Selection.OnSessionCreated == nil {
		return fail(SidecarUnavailable, "This provider has no isolated sidecar route.")
	}
	if strings.TrimSpace(spec.Instructions) == "" || len(spec.Instructions)+len(spec.Input) > SidecarMaxInputBytes {
		return fail(SidecarFailed, "The operation input is empty or exceeds its bound.")
	}
	if err := ctx.Err(); err != nil {
		return fail(SidecarCancelled, "The operation was cancelled before it started.")
	}
	ad, err := c.adapterFor(spec.Selection.BackendType)
	if err != nil {
		return fail(SidecarUnavailable, "The provider adapter is not available.")
	}
	prefix := sidecarScratchPrefix
	if validScratchOwner(spec.ScratchOwner) {
		prefix += spec.ScratchOwner + "-"
	}
	cwd, err := os.MkdirTemp("", prefix)
	if err != nil {
		return fail(SidecarFailed, "Chuck could not create the temporary workspace.")
	}
	runCtx, cancel := context.WithTimeout(ctx, sidecarTimeout(spec))
	defer cancel()
	sink := &sidecarSink{retrieval: spec.Retrieval, provider: spec.Selection.BackendType}
	isolate := withCodexSidecarIsolation
	as, err := c.startIsolatedProcess(ad, spec.Selection, cwd, isolate, sink.onNotification, sink.onRequest)
	if err != nil {
		out.Cleaned = os.RemoveAll(cwd) == nil
		if errors.Is(err, errQuotaCheckUnsupported) {
			return fail(SidecarUnavailable, "The provider configuration cannot be isolated for a sidecar.")
		}
		return fail(SidecarFailed, "The provider adapter could not start.")
	}
	driven := c.driveSidecar(runCtx, as, spec, native, cwd, sink)
	driven.Consumer, driven.AttemptID, driven.Route, driven.Backend = out.Consumer, out.AttemptID, out.Route, out.Backend
	driven.Provenance = out.Provenance
	if driven.ModelID == "" {
		driven.ModelID = out.ModelID
	}
	if driven.Status == SidecarTimeout && ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		driven.Status, driven.Reason = SidecarCancelled, "The operation was cancelled."
	}
	if driven.SessionID != "" && runCtx.Err() != nil {
		// Stop the provider turn before disposal; disposal still bounds itself.
		_ = as.transport.Notify("session/cancel", map[string]any{"sessionId": driven.SessionID})
	}
	driven.Cleaned = c.disposeQuotaCheck(as, spec.Selection.BackendType, driven.SessionID, cwd)
	if driven.Status == SidecarSucceeded {
		switch {
		case !driven.Cleaned:
			driven.Status, driven.Reason = SidecarCleanupFailed, "Chuck could not confirm the temporary session was disposed."
		case errors.Is(runCtx.Err(), context.DeadlineExceeded):
			driven.Status, driven.Reason = SidecarTimeout, "The operation did not finish within its time bound."
		case runCtx.Err() != nil:
			driven.Status, driven.Reason = SidecarCancelled, "The operation was cancelled."
		case spec.Revalidate != nil && !spec.Revalidate(native):
			driven.Status, driven.Reason = SidecarStale, sidecarStaleReason
		}
	}
	if driven.Status != SidecarSucceeded {
		driven.Text, driven.Clipped = "", false
	}
	return driven
}

func (c *ChatRuntime) driveSidecar(ctx context.Context, as *agentState, spec SidecarSpec, native bool, cwd string, sink *sidecarSink) SidecarOutcome {
	sel := spec.Selection
	var out SidecarOutcome
	fail := func(status SidecarStatus, reason string) SidecarOutcome {
		out.Status, out.Reason = status, reason
		return out
	}
	stale := func() SidecarOutcome {
		return fail(SidecarStale, sidecarStaleReason)
	}
	callFailed := func(err error) SidecarOutcome {
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return fail(SidecarTimeout, "The provider did not finish within the operation's time bound.")
		}
		return fail(SidecarFailed, "The provider adapter refused the operation.")
	}
	initRes, err := as.transport.Call(ctx, "initialize", map[string]any{
		"protocolVersion": 1, "clientCapabilities": clientCapabilitiesFor(clientOffer{SessionFailure: true}),
	})
	if err != nil {
		return callFailed(err)
	}
	if checkACPVersion(initRes) != nil || !negotiateCapabilities(initRes, clientOffer{SessionFailure: true}).SessionFailure ||
		!advertisesSessionLifecycle(initRes, sel.BackendType) {
		return fail(SidecarUnavailable, "The provider adapter cannot dispose a temporary session.")
	}
	codexFork := native && sel.BackendType == "codex-acp"
	if codexFork && !advertisesCodexEphemeralFork(initRes) {
		return fail(SidecarUnavailable, "The provider adapter cannot fork a conversation without saving it.")
	}
	mcpServers := []any{}
	if spec.Retrieval != nil {
		mcpServers = append(mcpServers, mcpServerParam(spec.Retrieval.Server))
	}
	params := map[string]any{"cwd": cwd, "mcpServers": mcpServers}
	method := "session/new"
	if codexFork {
		// Codex finds the parent by thread id; the fork runs in the temporary
		// directory under the read-only mode and is never persisted (R3).
		method = "session/fork"
		params["sessionId"] = spec.Origin.SessionID
		params["_meta"] = map[string]any{"chuck": map[string]any{"ephemeralFork": codexEphemeralForkVersion}}
	} else if native {
		// The SDK finds a saved conversation by its project directory. With no
		// tools the session cannot read or change that directory (R4).
		params["cwd"] = spec.Origin.Cwd
	}
	if sel.BackendType == "claude-acp" {
		// No built-in tools, filesystem settings, hooks, plugins or MCP; only the
		// frozen routing keys select the same account and model (R4).
		options := map[string]any{"persistSession": false, "tools": []any{}, "strictMcpConfig": true, "settingSources": []any{}}
		if spec.Retrieval != nil {
			// Only the offered retrieval tools run without a prompt; the sink
			// refuses any other permission request (R4).
			allowed := make([]any, 0, len(spec.Retrieval.Tools))
			for _, tool := range spec.Retrieval.Tools {
				allowed = append(allowed, "mcp__"+spec.Retrieval.Server.Name+"__"+tool)
			}
			options["allowedTools"] = allowed
		}
		if sel.Routing == quotaRoutingUnsupported {
			return fail(SidecarUnavailable, "The provider routing cannot be reproduced in isolation.")
		}
		if sel.Routing != "" {
			var routing map[string]any
			if json.Unmarshal([]byte(sel.Routing), &routing) != nil {
				return fail(SidecarUnavailable, "The provider routing cannot be reproduced in isolation.")
			}
			options["settings"] = routing
		}
		if sel.ModelID != "" {
			options["model"] = sel.ModelID
		}
		if native {
			// A never-persisted fork of the origin's saved conversation: the
			// parent's file and live session are not touched (R3).
			options["resume"], options["forkSession"] = spec.Origin.SessionID, true
		}
		params["_meta"] = map[string]any{"claudeCode": map[string]any{"options": options}}
	}
	if spec.Revalidate != nil && !spec.Revalidate(native) {
		return stale()
	}
	if err := ctx.Err(); err != nil {
		return callFailed(err)
	}
	newRes, err := as.transport.Call(ctx, method, params)
	if err != nil {
		return callFailed(err)
	}
	var sess struct {
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(newRes, &sess) != nil || sess.SessionID == "" || len(sess.SessionID) > 256 {
		return fail(SidecarFailed, "The provider returned no temporary session.")
	}
	out.SessionID = sess.SessionID
	if err := sel.OnSessionCreated(sess.SessionID); err != nil {
		return fail(SidecarFailed, "Chuck could not record the temporary session.")
	}
	if sel.BackendType == "codex-acp" {
		// Admission requires the adapter to confirm the read-only mode whose
		// policy it will send with each prompt; otherwise no prompt is sent.
		var modes struct {
			Modes *struct {
				CurrentModeID string `json:"currentModeId"`
			} `json:"modes"`
		}
		if json.Unmarshal(newRes, &modes) != nil || modes.Modes == nil || modes.Modes.CurrentModeID != codexSidecarMode {
			return fail(SidecarUnavailable, "The provider did not confirm a read-only session, so the operation was not started.")
		}
		if codexFork && !confirmsCodexEphemeralFork(newRes) {
			// A saved fork would outlive the attempt in the user's history.
			return fail(SidecarUnavailable, "The provider did not confirm the fork is unsaved, so the operation was not started.")
		}
	}
	sink.mu.Lock()
	sink.sessionID = sess.SessionID
	sink.mu.Unlock()
	launch := LaunchSpec{BackendType: sel.BackendType, ModelID: sel.ModelID, Effort: sel.Effort, Fast: sel.Fast}
	launch.Agent.Interface = "chat"
	launch.Agent.AgentID = "sidecar"
	applied, err := applySessionConfig(ctx, c.startupTimeout(), as, as.adapter, launch, sess.SessionID, decodeSessionConfigOptions(newRes), nil)
	if err != nil || sel.Fast && !applied.Fast {
		// Another model or tier would not be the originating selection (R2).
		return fail(SidecarUnavailable, "The provider did not accept the originating model selection.")
	}
	if sel.BackendType == "codex-acp" {
		// An explicit name suppresses Codex's automatic title-model turn.
		if _, err := as.transport.Call(ctx, "session/prompt", map[string]any{"sessionId": sess.SessionID,
			"prompt": []map[string]any{{"type": "text", "text": "/rename " + sidecarName}}}); err != nil {
			return callFailed(err)
		}
		// An ephemeral thread has no saved name, so Codex echoes none; the
		// rename still marks its title explicit before the real prompt.
		titled := codexFork
		for deadline := time.Now().Add(2 * time.Second); !titled && !sink.toolAttempted() && time.Now().Before(deadline) && ctx.Err() == nil; {
			time.Sleep(20 * time.Millisecond)
			sink.mu.Lock()
			titled = sink.titled
			sink.mu.Unlock()
		}
		sink.mu.Lock()
		sink.reply.Reset()
		sink.clipped = false
		sink.mu.Unlock()
		if sink.toolAttempted() {
			return fail(SidecarIsolation, "The provider attempted a tool the sidecar does not offer.")
		}
		if !titled {
			return fail(SidecarUnavailable, "The provider did not confirm the temporary session name.")
		}
	}
	prompt := spec.Instructions
	if spec.Input != "" {
		prompt += "\n\n" + spec.Input
	}
	if spec.Revalidate != nil && !spec.Revalidate(native) {
		return stale()
	}
	if err := ctx.Err(); err != nil {
		return callFailed(err)
	}
	res, err := as.transport.Call(ctx, "session/prompt", map[string]any{"sessionId": sess.SessionID,
		"prompt": []map[string]any{{"type": "text", "text": prompt}}})
	if err != nil && ctx.Err() != nil {
		return fail(SidecarTimeout, "The provider did not finish within the operation's time bound.")
	}
	// A native snapshot can be taken asynchronously by the provider. Discard
	// its result if the origin moved while the snapshot could have been taken.
	if native && spec.Revalidate != nil && !spec.Revalidate(true) {
		return stale()
	}
	return sidecarPromptResult(sel.BackendType, out, res, err, sink)
}

func sidecarPromptResult(backendType string, out SidecarOutcome, res json.RawMessage, err error, sink *sidecarSink) SidecarOutcome {
	fail := func(status SidecarStatus, reason string) SidecarOutcome {
		out.Status, out.Reason = status, reason
		return out
	}
	var result acpPromptResult
	if err == nil && json.Unmarshal(res, &result) == nil && result.Usage != nil {
		out.Usage = &SidecarUsage{InputTokens: result.Usage.InputTokens, OutputTokens: result.Usage.OutputTokens,
			CachedReadTokens: result.Usage.CachedReadTokens, CachedWriteTokens: result.Usage.CachedWriteTokens}
	}
	resultFailure, hasResultFailure := decodeSessionFailureRecord(res)
	provider := promptOutcome(res)
	sink.mu.Lock()
	defer sink.mu.Unlock()
	if sink.tool {
		return fail(SidecarIsolation, "The provider attempted a tool the sidecar does not offer.")
	}
	failure := sink.failure
	if hasResultFailure && (failure == nil || resultFailure.ID == failure.ID && resultFailure.Revision >= failure.Revision || resultFailure.Quota && !failure.Quota) {
		failure = &resultFailure
	}
	if err == nil && recoveredByTerminalSuccess(provider, hasResultFailure) {
		failure = nil
	}
	if rpcQuotaRefusal(backendType, err) || failure != nil && failure.Quota {
		return fail(SidecarQuota, "The provider's usage limit refused the operation.")
	}
	if err != nil || failure != nil || provider != TurnCompleted {
		return fail(SidecarFailed, "The provider did not complete the operation.")
	}
	text := strings.TrimSpace(sink.reply.String())
	if text == "" {
		return fail(SidecarFailed, "The provider returned no result.")
	}
	out.Status, out.Text, out.Clipped = SidecarSucceeded, text, sink.clipped
	return out
}

// confirmsCodexEphemeralFork reports whether a fork response proves Codex
// created an ephemeral thread.
func confirmsCodexEphemeralFork(res json.RawMessage) bool {
	var r struct {
		Meta struct {
			Chuck struct {
				EphemeralFork *struct {
					Version   int  `json:"version"`
					Ephemeral bool `json:"ephemeral"`
				} `json:"ephemeralFork"`
			} `json:"chuck"`
		} `json:"_meta"`
	}
	if json.Unmarshal(res, &r) != nil {
		return false
	}
	f := r.Meta.Chuck.EphemeralFork
	return f != nil && f.Version == codexEphemeralForkVersion && f.Ephemeral
}

// CleanupSidecarSession disposes a temporary sidecar session left by an
// earlier process, under the same isolation the sidecar ran with: unlike a
// quota check, native instruction files do not block it (TS-15.R8).
func (r *Registry) CleanupSidecarSession(ctx context.Context, spec QuotaCheckSpec, sessionID string) error {
	if r == nil || r.chat == nil {
		return errQuotaCheckUnsupported
	}
	return r.chat.cleanupIsolatedSession(ctx, spec, sessionID, withCodexSidecarIsolation)
}

// RunSidecar runs one contextual sidecar attempt on the chat runtime.
func (r *Registry) RunSidecar(ctx context.Context, spec SidecarSpec) SidecarOutcome {
	if r == nil || r.chat == nil {
		return SidecarOutcome{Consumer: spec.Consumer, AttemptID: spec.AttemptID, Status: SidecarUnavailable,
			Reason: "The chat runtime is not available.", Route: SidecarRouteFresh, Backend: spec.Selection.BackendType, Cleaned: true}
	}
	return r.chat.RunSidecar(ctx, spec)
}
