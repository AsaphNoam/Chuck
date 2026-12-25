package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/AsaphNoam/Chuck/internal/backend"
	"github.com/AsaphNoam/Chuck/internal/strutil"
)

const antigravityBackendType = "antigravity-acp"

type chatOpening uint8

const (
	chatNew chatOpening = iota
	chatLoad
	chatFork
)

type startupModel uint8

const (
	modelInOpening startupModel = iota
	modelConfigOption
	modelClaudeConfigOption
	modelAntigravityReadBack
)

// chatStartupPolicy binds the provider's setup contract to the resolved
// adapter. Negotiated offers and read-back still belong to the candidate.
type chatStartupPolicy struct {
	fields       func(LaunchSpec, chatOpening, string, map[string]any)
	validateInit func(LaunchSpec, json.RawMessage) error
	model        startupModel
	reopenFork   bool
	nameSession  func(context.Context, *Transport, LaunchSpec, string)
	label        string
	exitGuidance func(string) string
	setupRefusal func(LaunchSpec, string, error) error
	authGuidance func(LaunchSpec) string
}

func chatStartupPolicyFor(kind string) chatStartupPolicy {
	switch kind {
	case "claude-acp":
		return chatStartupPolicy{fields: claudeOpeningFields, model: modelClaudeConfigOption, reopenFork: true,
			label: "Claude", exitGuidance: claudeStartupGuidance, setupRefusal: claudeSetupRefusal}
	case "codex-acp":
		return chatStartupPolicy{fields: codexOpeningFields, validateInit: requireCodexAppendCapability,
			model: modelConfigOption, nameSession: nameCodexSession}
	case antigravityBackendType:
		return chatStartupPolicy{fields: antigravityOpeningFields, validateInit: requireAntigravityAppend,
			model: modelAntigravityReadBack, label: "Antigravity", authGuidance: antigravitySignInGuidance,
			exitGuidance: func(string) string {
				return "agy exited before responding; run `agy` in a terminal to check its installation and sign-in, then retry"
			}}
	default:
		return chatStartupPolicy{fields: genericOpeningFields}
	}
}

func (p chatStartupPolicy) setsModelOption() bool {
	return p.model == modelConfigOption || p.model == modelClaudeConfigOption
}

func claudeSetupRefusal(spec LaunchSpec, stage string, cause error) error {
	if tooOld := claudeVersionTooOld(cause); tooOld != nil {
		return fmt.Errorf("runtime: Claude %s: %w", stage, withProviderGuidance(tooOld, spec))
	}
	return nil
}

func (p chatStartupPolicy) params(spec LaunchSpec, operation chatOpening, sessionID string) map[string]any {
	mcp := make([]map[string]any, 0, len(spec.MCPServers))
	for _, server := range spec.MCPServers {
		mcp = append(mcp, mcpServerParam(server))
	}
	params := map[string]any{"cwd": spec.Cwd, "mcpServers": mcp}
	if operation != chatNew {
		params["sessionId"] = sessionID
	}
	p.fields(spec, operation, sessionID, params)
	return params
}

func claudeOpeningFields(spec LaunchSpec, operation chatOpening, sessionID string, params map[string]any) {
	// Claude starts the fork's query with these settings, then reuses it when
	// the child is loaded with the same startup inputs (TS-04.R101/R122).
	resume := ""
	if operation == chatLoad {
		resume = sessionID
	}
	params["_meta"] = claudeSessionMeta(spec, resume)
}

func codexOpeningFields(spec LaunchSpec, operation chatOpening, _ string, params map[string]any) {
	params["additionalDirectories"] = spec.StartAddDirs()
	// Restores and forks get their instructions through the process overlay.
	if operation == chatNew && spec.codexAppend {
		params["systemPrompt"] = map[string]any{"mode": "append",
			"content": []map[string]any{{"type": "text", "text": spec.StartSystemPrompt()}}}
	}
}

func antigravityOpeningFields(spec LaunchSpec, operation chatOpening, sessionID string, params map[string]any) {
	if operation == chatFork {
		// The qualified Antigravity fork uses the separate allocation path.
		params["additionalDirectories"] = spec.StartAddDirs()
		return
	}
	if operation == chatLoad && sessionID == "" {
		delete(params, "sessionId")
	}
	params["_meta"] = map[string]any{"antigravity": map[string]any{
		"systemPrompt": map[string]any{"append": spec.StartSystemPrompt()},
	}}
}

func genericOpeningFields(spec LaunchSpec, operation chatOpening, _ string, params map[string]any) {
	params["additionalDirectories"] = spec.StartAddDirs()
	if operation == chatFork {
		return
	}
	params["systemPrompt"] = spec.StartSystemPrompt()
	if model := deliveredModelID(spec); model != "" {
		params["model"] = model
	}
}

func sessionNewParams(spec LaunchSpec) map[string]any {
	return chatStartupPolicyFor(spec.BackendType).params(spec, chatNew, "")
}

func sessionLoadParams(spec LaunchSpec, sessionID string) map[string]any {
	return chatStartupPolicyFor(spec.BackendType).params(spec, chatLoad, sessionID)
}

func requireAntigravityAppend(_ LaunchSpec, initRes json.RawMessage) error {
	if !antigravityAppendSupported(initRes) {
		return fmt.Errorf("runtime: Antigravity initialize: this agy version does not advertise appended instructions; update agy, then retry")
	}
	return nil
}

func antigravityAppendSupported(initRes json.RawMessage) bool {
	var init struct {
		AgentCapabilities struct {
			Meta struct {
				Antigravity struct {
					SystemPrompt struct {
						Append bool `json:"append"`
					} `json:"systemPrompt"`
				} `json:"antigravity"`
			} `json:"_meta"`
		} `json:"agentCapabilities"`
	}
	return json.Unmarshal(initRes, &init) == nil && init.AgentCapabilities.Meta.Antigravity.SystemPrompt.Append
}

func deliveredModelID(spec LaunchSpec) string {
	model := spec.ModelID
	if model == "" || spec.Effort == "" {
		return model
	}
	if ad, ok := backend.For(spec.BackendType); ok {
		if mode, _ := ad.EffortDelivery(spec.Agent.Interface); mode == backend.EffortModelSuffix {
			return model + "[" + spec.Effort + "]"
		}
	}
	return model
}

// The prompt was withheld from CODEX_CONFIG on the append route, so a peer
// without the capability must fail before creating a session (TS-04.R121).
func requireCodexAppendCapability(spec LaunchSpec, initRes json.RawMessage) error {
	if spec.codexAppend && !advertisesSystemPrompt(initRes) {
		return errors.New("runtime: Codex initialize: the managed adapter did not advertise system prompt delivery; reinstall Chuck, then retry")
	}
	return nil
}

// claudeSystemPrompt keeps Claude Code's native coding preset and appends the
// composed Chuck prompt (TS-04.R69). The pinned adapter replaces the preset
// outright for a string, so an object is sent even when the addition is empty.
func claudeSystemPrompt(spec LaunchSpec) map[string]any {
	return map[string]any{
		"type":   "preset",
		"preset": "claude_code",
		"append": spec.StartSystemPrompt(),
	}
}

// claudeSessionMeta is the Claude adapter's startup `_meta` for session/new,
// session/load and session/fork. A non-empty resume attaches the stored
// conversation; the adapter excludes it from the startup inputs it compares.
func claudeSessionMeta(spec LaunchSpec, resume string) map[string]any {
	options := map[string]any{"additionalDirectories": spec.StartAddDirs()}
	if resume != "" {
		options["resume"] = resume
	}
	// An empty ModelID means "inherit native resolution" (federation §2.3):
	// omit the model flag so the CLI resolves its own configured model rather
	// than being overridden by a Chuck default. A non-empty id is either an
	// explicit launch choice or a source override, and is passed through.
	if spec.ModelID != "" {
		options["model"] = spec.ModelID
	}
	return map[string]any{
		"systemPrompt": claudeSystemPrompt(spec),
		"claudeCode":   map[string]any{"options": options},
	}
}

// nameCodexSession explicitly names a new native Codex conversation before its
// first model prompt. Codex ACP otherwise spends one background title-model
// turn after that prompt on a title Chuck never displays (TS-04.R103). The
// pinned adapter handles `/rename` locally without a model turn; failure only
// forgoes the saving, so it never fails launch.
func nameCodexSession(ctx context.Context, transport *Transport, spec LaunchSpec, sessionID string) {
	name := strutil.ClipRunes(strings.Join(strings.Fields(spec.Agent.Name), " "), 80)
	if name == "" {
		name = "Chuck agent"
	}
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := transport.Call(callCtx, "session/prompt", map[string]any{"sessionId": sessionID,
		"prompt": []map[string]any{{"type": "text", "text": "/rename " + name}}}); err != nil {
		slog.Debug("runtime: codex session name not set", "session", sessionID, "err", err)
	}
}
