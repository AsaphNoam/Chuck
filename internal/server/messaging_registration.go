package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

const messagingMCPName = "chuck-messaging"

// registerMessagingMCP wires one agent to the dashboard-owned MCP server
// (techspec §3.6). The live CLI verdict is still gated, so both current chat
// backends receive the preferred HTTP transport entry.
func (s *Server) registerMessagingMCP(agent state.Agent, generation string) (runtime.MCPServerSpec, error) {
	return s.registerMessagingIdentity(agent, messaging.SessionIdentity{AgentID: agent.AgentID, Generation: generation})
}

func (s *Server) registerMessagingIdentity(agent state.Agent, identity messaging.SessionIdentity) (runtime.MCPServerSpec, error) {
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

	path, err := s.writeMessagingMCPConfig(agent.AgentID, spec)
	if err != nil {
		s.messaging.Revoke(token)
		return runtime.MCPServerSpec{}, err
	}
	s.rememberMessagingCleanup(agent.AgentID, func() {
		s.messaging.Revoke(token)
		_ = os.Remove(path)
	})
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

func (s *Server) rememberMessagingCleanup(agentID string, cleanup func()) {
	s.hookMu.Lock()
	s.mcpCleanups[agentID] = cleanup
	s.hookMu.Unlock()
}

func (s *Server) cleanupMessagingMCP(agentID string) {
	s.hookMu.Lock()
	cleanup := s.mcpCleanups[agentID]
	delete(s.mcpCleanups, agentID)
	s.hookMu.Unlock()
	if cleanup != nil {
		cleanup()
		return
	}
	// A restart loses the registration closure but keeps the pathname.
	path := s.messagingMCPConfigPath(agentID)
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			s.log.Warn("cleanup messaging config", "agent_id", agentID, "err", err)
		}
	} else if err != nil && !os.IsNotExist(err) {
		s.log.Warn("read messaging config for cleanup", "agent_id", agentID, "err", err)
	}
}

func (s *Server) cleanupAllMessagingMCP() {
	s.hookMu.Lock()
	cleanups := s.mcpCleanups
	s.mcpCleanups = map[string]func(){}
	s.hookMu.Unlock()
	for _, cleanup := range cleanups {
		if cleanup != nil {
			cleanup()
		}
	}
}
