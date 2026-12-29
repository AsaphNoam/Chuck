package agentlife

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/AsaphNoam/Chuck/internal/backend"
	"github.com/AsaphNoam/Chuck/internal/hooks"
	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const MessagingMCPName = "chuck-messaging"

// agentRegistration serializes deferred messaging with retirement of this
// execution. Lifecycle claims serialize replacement of the per-agent files.
type agentRegistration struct {
	generation string
	mu         sync.Mutex
	retired    bool
	revoke     func()
}

func (l *Owner) registerStart(spec *runtime.LaunchSpec) *runtime.APIError {
	agent := spec.Agent
	id, generation := agent.AgentID, spec.Generation
	l.hookMu.Lock()
	previous := l.registrations[id]
	l.hookMu.Unlock()
	if previous != nil {
		l.TeardownAgentRegistration(id, previous.generation)
	}
	reg := &agentRegistration{generation: generation}
	reg.mu.Lock()
	l.hookMu.Lock()
	if l.registrationClosed {
		l.hookMu.Unlock()
		reg.mu.Unlock()
		return runtime.NewAPIError(runtime.CodeTransitionInProgress, "agent execution is shutting down")
	}
	l.registrations[id] = reg
	l.hookTokens[id] = spec.HookToken
	l.hookMu.Unlock()

	if spec.BackendType == "antigravity-acp" {
		if agent.Interface == "chat" {
			spec.RegisterAntigravityMessaging = func(strict bool) (runtime.MCPServerSpec, error) {
				reg.mu.Lock()
				defer reg.mu.Unlock()
				return l.registerMessagingIdentity(reg, messaging.SessionIdentity{
					AgentID: id, Generation: generation, StrictReports: strict,
				})
			}
		}
		// Terminal delivery belongs to the qualified terminal profile.
		reg.mu.Unlock()
		return nil
	}
	args, err := l.ComposeHookRegistration(agent, spec.BackendType)
	if err == nil {
		var mcp runtime.MCPServerSpec
		mcp, err = l.registerMessagingIdentity(reg, messaging.SessionIdentity{AgentID: id, Generation: generation})
		if err == nil {
			spec.ExtraArgs = args
			spec.MCPServers = []runtime.MCPServerSpec{mcp}
		}
	}
	reg.mu.Unlock()
	if err != nil {
		l.TeardownAgentRegistration(id, generation)
		return runtime.NewAPIError(runtime.CodeInternal, err.Error())
	}
	return nil
}

// registerMessagingIdentity installs messaging once while the registration is
// held, including for Antigravity's post-initialize completion.
func (l *Owner) registerMessagingIdentity(reg *agentRegistration, identity messaging.SessionIdentity) (runtime.MCPServerSpec, error) {
	if reg.retired || reg.revoke != nil {
		return runtime.MCPServerSpec{}, fmt.Errorf("messaging registration is retired or already complete")
	}
	token, err := MintMessagingToken()
	if err != nil {
		return runtime.MCPServerSpec{}, err
	}
	if l.messaging == nil {
		return runtime.MCPServerSpec{}, fmt.Errorf("messaging server is not configured")
	}
	l.messaging.RegisterIdentity(token, identity)

	// Both current backends (claude-acp, codex-acp) take the in-process HTTP
	// streamable transport. A stdio fallback (an `chuck mcp` proxy subcommand)
	// would only be needed if a real CLI rejects HTTP — that's still gated on the
	// live two-CLI acceptance (see HANDOFF "Blocked on human"); it isn't wired
	// (no such subcommand exists), so we don't emit an unreachable/broken branch.
	spec := runtime.MCPServerSpec{
		Name: MessagingMCPName,
		Type: "http",
		URL:  fmt.Sprintf("http://127.0.0.1:%d/mcp", l.port()),
		Headers: map[string]string{
			messaging.TokenHeader: token,
		},
	}

	_, err = l.WriteMessagingMCPConfig(identity.AgentID, spec)
	if err != nil {
		l.messaging.Revoke(token)
		return runtime.MCPServerSpec{}, err
	}
	reg.revoke = func() {
		l.messaging.Revoke(token)
	}
	return spec, nil
}

func (l *Owner) WriteMessagingMCPConfig(agentID string, spec runtime.MCPServerSpec) (string, error) {
	dir := filepath.Join(l.home, "mcp")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("write mcp config: mkdir: %w", err)
	}
	path := l.MessagingMCPConfigPath(agentID)
	entry := map[string]any{}
	if spec.Type == "http" {
		entry["type"] = "http"
		entry["url"] = spec.URL
		entry["headers"] = spec.Headers
	} else {
		entry["command"] = spec.Command
		entry["args"] = spec.Args
		if len(spec.Env) > 0 {
			entry["env"] = spec.Env
		}
	}
	body := map[string]any{"mcpServers": map[string]any{spec.Name: entry}}
	b, err := json.MarshalIndent(body, "", "  ")
	if err != nil {
		return "", fmt.Errorf("write mcp config: marshal: %w", err)
	}
	if err := os.WriteFile(path, append(b, '\n'), 0o600); err != nil {
		return "", fmt.Errorf("write mcp config: %w", err)
	}
	return path, nil
}

func (l *Owner) MessagingMCPConfigPath(agentID string) string {
	return filepath.Join(l.home, "mcp", agentID+".mcp.json")
}

func MintMessagingToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("mint messaging token: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// TeardownAgentRegistration takes an exact generation for execution callbacks.
// A claimed caller or startup recovery can retire the current owner with an
// empty generation, including files left by a previous dashboard process.
func (l *Owner) TeardownAgentRegistration(agentID, generation string) {
	l.hookMu.Lock()
	reg := l.registrations[agentID]
	l.hookMu.Unlock()
	if generation != "" && (reg == nil || reg.generation != generation) {
		return
	}
	if reg != nil {
		reg.mu.Lock()
		defer reg.mu.Unlock()
		if reg.retired {
			return
		}
		reg.retired = true
		if reg.revoke != nil {
			reg.revoke()
		}
	}
	l.cleanupMessagingMCPFile(agentID)
	l.cleanupHookSettings(agentID)
	if reg != nil {
		l.hookMu.Lock()
		delete(l.registrations, agentID)
		delete(l.hookTokens, agentID)
		l.hookMu.Unlock()
	}
}

func (l *Owner) cleanupMessagingMCPFile(agentID string) {
	path := l.MessagingMCPConfigPath(agentID)
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			l.log.Warn("cleanup messaging config", "agent_id", agentID, "err", err)
		}
	} else if err != nil && !os.IsNotExist(err) {
		l.log.Warn("read messaging config for cleanup", "agent_id", agentID, "err", err)
	}
}

func (l *Owner) CloseAgentRegistrations() {
	l.hookMu.Lock()
	l.registrationClosed = true
	registrations := make(map[string]string, len(l.registrations))
	for id, reg := range l.registrations {
		registrations[id] = reg.generation
	}
	l.hookMu.Unlock()
	for id, generation := range registrations {
		l.TeardownAgentRegistration(id, generation)
	}
}

// ComposeHookRegistration writes the per-agent CLI hook settings artifact that
// launch/stop/crash cleanup owns symmetrically. For terminal it also returns the
// direct interactive CLI's --settings args. Chat runs through claude-agent-acp,
// which does not accept a per-launch --settings file and already provides status
// through ACP, so chat keeps the lifecycle artifact but receives no hook args.
func (l *Owner) ComposeHookRegistration(agent state.Agent, backendType string) ([]string, error) {
	ad, ok := backend.For(backendType)
	if !ok {
		return nil, nil // unknown backend fails later at the runtime gate
	}
	settings := hooks.ClaudeSettings(l.home, ad.HookMap())
	settingsPath, err := hooks.WriteAgentSettings(l.home, agent.AgentID, settings)
	if err != nil {
		return nil, err
	}
	if agent.Interface != "terminal" {
		return nil, nil
	}
	return ad.HookLaunchArgs(settingsPath), nil
}

// cleanupHookSettings deletes the per-agent hook settings file on agent
// teardown, alongside messaging cleanup.
func (l *Owner) cleanupHookSettings(agentID string) {
	if err := hooks.RemoveAgentSettings(l.home, agentID); err != nil {
		l.log.Warn("cleanup hook settings", "agent_id", agentID, "err", err)
	}
}

// RegistrationPresent reports which registration artifacts the owner tracks.
func (l *Owner) RegistrationPresent(agentID string) (hook, messaging bool) {
	l.hookMu.Lock()
	defer l.hookMu.Unlock()
	_, hook = l.hookTokens[agentID]
	_, messaging = l.registrations[agentID]
	return hook, messaging
}

func (l *Owner) HasRegistrations() bool {
	l.hookMu.Lock()
	defer l.hookMu.Unlock()
	return len(l.hookTokens) != 0 || len(l.registrations) != 0
}
