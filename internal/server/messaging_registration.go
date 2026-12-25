package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/runtime"
)

const messagingMCPName = "chuck-messaging"

// agentRegistration serializes deferred messaging with retirement of this
// execution. Lifecycle claims serialize replacement of the per-agent files.
type agentRegistration struct {
	generation string
	mu         sync.Mutex
	retired    bool
	revoke     func()
}

func (s *Server) registerStart(spec *runtime.LaunchSpec) *runtime.APIError {
	agent := spec.Agent
	id, generation := agent.AgentID, spec.Generation
	s.hookMu.Lock()
	previous := s.registrations[id]
	s.hookMu.Unlock()
	if previous != nil {
		s.teardownAgentRegistration(id, previous.generation)
	}
	reg := &agentRegistration{generation: generation}
	reg.mu.Lock()
	s.hookMu.Lock()
	if s.registrationClosed {
		s.hookMu.Unlock()
		reg.mu.Unlock()
		return apiError(runtime.CodeTransitionInProgress, "agent execution is shutting down")
	}
	s.registrations[id] = reg
	s.hookTokens[id] = spec.HookToken
	s.hookMu.Unlock()

	if spec.BackendType == "antigravity-acp" {
		if agent.Interface == "chat" {
			spec.RegisterAntigravityMessaging = func(strict bool) (runtime.MCPServerSpec, error) {
				reg.mu.Lock()
				defer reg.mu.Unlock()
				return s.registerMessagingIdentity(reg, messaging.SessionIdentity{
					AgentID: id, Generation: generation, StrictReports: strict,
				})
			}
		}
		// Terminal delivery belongs to the qualified terminal profile.
		reg.mu.Unlock()
		return nil
	}
	args, err := s.composeHookRegistration(agent, spec.BackendType)
	if err == nil {
		var mcp runtime.MCPServerSpec
		mcp, err = s.registerMessagingIdentity(reg, messaging.SessionIdentity{AgentID: id, Generation: generation})
		if err == nil {
			spec.ExtraArgs = args
			spec.MCPServers = []runtime.MCPServerSpec{mcp}
		}
	}
	reg.mu.Unlock()
	if err != nil {
		s.teardownAgentRegistration(id, generation)
		return apiError(runtime.CodeInternal, err.Error())
	}
	return nil
}

// registerMessagingIdentity installs messaging once while the registration is
// held, including for Antigravity's post-initialize completion.
func (s *Server) registerMessagingIdentity(reg *agentRegistration, identity messaging.SessionIdentity) (runtime.MCPServerSpec, error) {
	if reg.retired || reg.revoke != nil {
		return runtime.MCPServerSpec{}, fmt.Errorf("messaging registration is retired or already complete")
	}
	token, err := mintMessagingToken()
	if err != nil {
		return runtime.MCPServerSpec{}, err
	}
	if s.messaging == nil {
		return runtime.MCPServerSpec{}, fmt.Errorf("messaging server is not configured")
	}
	s.messaging.RegisterIdentity(token, identity)

	// Both current backends (claude-acp, codex-acp) take the in-process HTTP
	// streamable transport. A stdio fallback (an `chuck mcp` proxy subcommand)
	// would only be needed if a real CLI rejects HTTP — that's still gated on the
	// live two-CLI acceptance (see HANDOFF "Blocked on human"); it isn't wired
	// (no such subcommand exists), so we don't emit an unreachable/broken branch.
	spec := runtime.MCPServerSpec{
		Name: messagingMCPName,
		Type: "http",
		URL:  fmt.Sprintf("http://127.0.0.1:%d/mcp", s.cfg.Port),
		Headers: map[string]string{
			messaging.TokenHeader: token,
		},
	}

	_, err = s.writeMessagingMCPConfig(identity.AgentID, spec)
	if err != nil {
		s.messaging.Revoke(token)
		return runtime.MCPServerSpec{}, err
	}
	reg.revoke = func() {
		s.messaging.Revoke(token)
	}
	return spec, nil
}

func (s *Server) writeMessagingMCPConfig(agentID string, spec runtime.MCPServerSpec) (string, error) {
	dir := filepath.Join(s.configStore.Home(), "mcp")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("write mcp config: mkdir: %w", err)
	}
	path := s.messagingMCPConfigPath(agentID)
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

func (s *Server) messagingMCPConfigPath(agentID string) string {
	return filepath.Join(s.configStore.Home(), "mcp", agentID+".mcp.json")
}

func mintMessagingToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("mint messaging token: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// teardownAgentRegistration takes an exact generation for execution callbacks.
// A claimed caller or startup recovery can retire the current owner with an
// empty generation, including files left by a previous dashboard process.
func (s *Server) teardownAgentRegistration(agentID, generation string) {
	s.hookMu.Lock()
	reg := s.registrations[agentID]
	s.hookMu.Unlock()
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
	s.cleanupMessagingMCPFile(agentID)
	s.cleanupHookSettings(agentID)
	if reg != nil {
		s.hookMu.Lock()
		delete(s.registrations, agentID)
		delete(s.hookTokens, agentID)
		s.hookMu.Unlock()
	}
}

func (s *Server) cleanupMessagingMCPFile(agentID string) {
	path := s.messagingMCPConfigPath(agentID)
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			s.log.Warn("cleanup messaging config", "agent_id", agentID, "err", err)
		}
	} else if err != nil && !os.IsNotExist(err) {
		s.log.Warn("read messaging config for cleanup", "agent_id", agentID, "err", err)
	}
}

func (s *Server) closeAgentRegistrations() {
	s.hookMu.Lock()
	s.registrationClosed = true
	registrations := make(map[string]string, len(s.registrations))
	for id, reg := range s.registrations {
		registrations[id] = reg.generation
	}
	s.hookMu.Unlock()
	for id, generation := range registrations {
		s.teardownAgentRegistration(id, generation)
	}
}
