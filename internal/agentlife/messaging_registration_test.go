package agentlife

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func registrationOwner(t *testing.T) *Owner {
	t.Helper()
	home := t.TempDir()
	store, err := state.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	log := slog.New(slog.DiscardHandler)
	owner := New(Dependencies{Home: home, Store: store, Messaging: messaging.New(store, log), Log: log, Port: func() int { return 4317 }})
	t.Cleanup(owner.CloseAgentRegistrations)
	return owner
}

func TestRegisterMessagingMCPWritesHTTPConfigAndCleanup(t *testing.T) {
	owner := registrationOwner(t)
	agent := state.Agent{
		AgentID: "a_msgreg", Name: "Atlas", Role: "implementer", Project: "my-app",
		Backend: "claude", Model: "sonnet", Interface: "chat",
	}
	start := runtime.LaunchSpec{Agent: agent, BackendType: "claude-acp", Generation: "test-generation", HookToken: "hook-token"}
	if ae := owner.registerStart(&start); ae != nil {
		t.Fatal(ae)
	}
	if got := owner.hookTokens[agent.AgentID]; got != start.HookToken {
		t.Fatal("registration did not retain the launch hook token")
	}
	spec := start.MCPServers[0]
	if spec.Name != MessagingMCPName || spec.Type != "http" || spec.URL != "http://127.0.0.1:4317/mcp" {
		t.Fatalf("spec = %+v, want HTTP messaging spec on configured port", spec)
	}
	token := spec.Headers[messaging.TokenHeader]
	if token == "" {
		t.Fatalf("spec headers = %+v, want token header", spec.Headers)
	}
	if got, ok := owner.messaging.Lookup(token); !ok || got != agent.AgentID {
		t.Fatalf("Lookup(token) = %q,%v want %s,true", got, ok, agent.AgentID)
	}

	path := filepath.Join(owner.home, "mcp", agent.AgentID+".mcp.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read mcp config: %v", err)
	}
	var body struct {
		MCPServers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("unmarshal mcp config: %v\n%s", err, raw)
	}
	entry, ok := body.MCPServers[MessagingMCPName]
	if !ok || entry.Type != "http" || entry.URL != spec.URL || entry.Headers[messaging.TokenHeader] != token {
		t.Fatalf("config entry = %+v ok=%v, want matching HTTP entry", entry, ok)
	}

	owner.TeardownAgentRegistration(agent.AgentID, start.Generation)
	if hook, messaging := owner.RegistrationPresent(agent.AgentID); hook || messaging {
		t.Fatal("retirement left registration artifacts")
	}
	if _, ok := owner.messaging.Lookup(token); ok {
		t.Fatal("token still registered after cleanup")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("config stat after cleanup err = %v, want not exist", err)
	}
}

func TestRetiredRegistrationCannotAffectSuccessor(t *testing.T) {
	owner := registrationOwner(t)
	agent := state.Agent{AgentID: "a_msgreg", Interface: "chat"}
	old := runtime.LaunchSpec{Agent: agent, BackendType: "antigravity-acp", Generation: "old", HookToken: "hook-token"}
	if ae := owner.registerStart(&old); ae != nil {
		t.Fatal(ae)
	}
	first, err := old.RegisterAntigravityMessaging(true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.RegisterAntigravityMessaging(false); err == nil {
		t.Fatal("deferred registration completed twice")
	}
	// Replace a second registration before initialize completes. Its first
	// callback must be refused by retirement alone, even without a prior token.
	pending := runtime.LaunchSpec{Agent: agent, BackendType: "antigravity-acp", Generation: "pending", HookToken: "hook-token"}
	if ae := owner.registerStart(&pending); ae != nil {
		t.Fatal(ae)
	}
	next := runtime.LaunchSpec{Agent: agent, BackendType: "claude-acp", Generation: "next", HookToken: "hook-token"}
	if ae := owner.registerStart(&next); ae != nil {
		t.Fatal(ae)
	}
	token := next.MCPServers[0].Headers[messaging.TokenHeader]
	if _, ok := owner.messaging.Lookup(first.Headers[messaging.TokenHeader]); ok {
		t.Fatal("replacement left the old messaging session authorized")
	}
	owner.RetireExitedRegistration(agent.AgentID, old.Generation, true)
	if _, err := pending.RegisterAntigravityMessaging(true); err == nil {
		t.Fatal("retired callback installed messaging")
	}
	if got, ok := owner.messaging.Lookup(token); !ok || got != agent.AgentID {
		t.Fatalf("successor's session = %q, %v", got, ok)
	}
	raw, err := os.ReadFile(owner.MessagingMCPConfigPath(agent.AgentID))
	if err != nil || !strings.Contains(string(raw), token) {
		t.Fatalf("successor's messaging config missing or replaced: %v", err)
	}
}
