package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestRegisterMessagingMCPWritesHTTPConfigAndCleanup(t *testing.T) {
	srv := testServer(t, true)
	agent := state.Agent{
		AgentID: "a_msgreg", Name: "Atlas", Role: "implementer", Project: "my-app",
		Backend: "claude", Model: "sonnet", Interface: "chat",
	}
	start := runtime.LaunchSpec{Agent: agent, BackendType: "claude-acp", Generation: "test-generation", HookToken: mintHookToken()}
	if ae := srv.registerStart(&start); ae != nil {
		t.Fatal(ae)
	}
	spec := start.MCPServers[0]
	if spec.Name != messagingMCPName || spec.Type != "http" || spec.URL != "http://127.0.0.1:4317/mcp" {
		t.Fatalf("spec = %+v, want HTTP messaging spec on configured port", spec)
	}
	token := spec.Headers[messaging.TokenHeader]
	if token == "" {
		t.Fatalf("spec headers = %+v, want token header", spec.Headers)
	}
	if got, ok := srv.messaging.Lookup(token); !ok || got != agent.AgentID {
		t.Fatalf("Lookup(token) = %q,%v want %s,true", got, ok, agent.AgentID)
	}

	path := filepath.Join(srv.configStore.Home(), "mcp", agent.AgentID+".mcp.json")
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
	entry, ok := body.MCPServers[messagingMCPName]
	if !ok || entry.Type != "http" || entry.URL != spec.URL || entry.Headers[messaging.TokenHeader] != token {
		t.Fatalf("config entry = %+v ok=%v, want matching HTTP entry", entry, ok)
	}

	srv.teardownAgentRegistration(agent.AgentID, start.Generation)
	if _, ok := srv.messaging.Lookup(token); ok {
		t.Fatal("token still registered after cleanup")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("config stat after cleanup err = %v, want not exist", err)
	}
}

func TestRetiredRegistrationCannotAffectSuccessor(t *testing.T) {
	srv := testServer(t, true)
	agent := state.Agent{AgentID: "a_msgreg", Interface: "chat"}
	old := runtime.LaunchSpec{Agent: agent, BackendType: "antigravity-acp", Generation: "old", HookToken: mintHookToken()}
	if ae := srv.registerStart(&old); ae != nil {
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
	pending := runtime.LaunchSpec{Agent: agent, BackendType: "antigravity-acp", Generation: "pending", HookToken: mintHookToken()}
	if ae := srv.registerStart(&pending); ae != nil {
		t.Fatal(ae)
	}
	next := runtime.LaunchSpec{Agent: agent, BackendType: "claude-acp", Generation: "next", HookToken: mintHookToken()}
	if ae := srv.registerStart(&next); ae != nil {
		t.Fatal(ae)
	}
	token := next.MCPServers[0].Headers[messaging.TokenHeader]
	if _, ok := srv.messaging.Lookup(first.Headers[messaging.TokenHeader]); ok {
		t.Fatal("replacement left the old messaging session authorized")
	}
	srv.handleAgentExit(agent.AgentID, old.Generation, "process_exit", runtime.TurnUnknown)
	if _, err := pending.RegisterAntigravityMessaging(true); err == nil {
		t.Fatal("retired callback installed messaging")
	}
	if got, ok := srv.messaging.Lookup(token); !ok || got != agent.AgentID {
		t.Fatalf("successor's session = %q, %v", got, ok)
	}
	raw, err := os.ReadFile(srv.messagingMCPConfigPath(agent.AgentID))
	if err != nil || !strings.Contains(string(raw), token) {
		t.Fatalf("successor's messaging config missing or replaced: %v", err)
	}
}

func TestMailActivationStartsIdleAgentWithoutMutatingMailProvenance(t *testing.T) {
	srv := testServer(t, true)
	fake := buildFakeACP(t)
	promptDump := filepath.Join(t.TempDir(), "prompt.json")
	srv.registry.Chat().SetCommand(fake)

	agent := state.Agent{
		AgentID: "a_nudged", Name: "Nova", Role: "reviewer", Project: "my-app",
		Backend: "claude", Model: "sonnet", Interface: "chat", CreatedAt: time.Now().UTC(),
	}
	if err := srv.stateStore.WriteAgent(agent); err != nil {
		t.Fatalf("WriteAgent: %v", err)
	}
	spec := runtime.LaunchSpec{
		Agent:       agent,
		Cwd:         t.TempDir(),
		BackendType: "claude-acp",
		ModelID:     "claude-sonnet-4-6",
		Env:         []string{"FAKEACP_SCENARIO=stream_text", "FAKEACP_PROMPT_DUMP=" + promptDump, "HOME=" + t.TempDir()},
	}
	h, err := srv.registry.Launch(context.Background(), spec)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	t.Cleanup(func() { _ = srv.registry.Stop(context.Background(), h.AgentID) })

	msgID, err := srv.stateStore.InsertMessage(state.Message{
		FromAgent: "a_sender", FromAddress: "implementer@my-app", FromName: "Atlas",
		ToAgent: agent.AgentID, Body: "please review",
	})
	if err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}
	srv.executePendingMailActivations(context.Background(), agent.AgentID)

	deadline := time.Now().Add(3 * time.Second)
	for {
		if raw, err := os.ReadFile(promptDump); err == nil && strings.Contains(string(raw), "please review") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for nudge prompt dump")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The prompt file appears before the asynchronous response commits the
	// inline receipt, so the receipt is awaited rather than read immediately.
	var msgs []state.Message
	receiptDeadline := time.Now().Add(3 * time.Second)
	for {
		msgs, err = srv.stateStore.ListMessages(agent.AgentID, false, 0)
		if err != nil {
			t.Fatalf("ListMessages: %v", err)
		}
		if len(msgs) == 1 && msgs[0].MessageID == msgID && msgs[0].Read && msgs[0].DeliveredVia == state.DeliveryInline {
			break
		}
		if time.Now().After(receiptDeadline) {
			t.Fatalf("message after activation = %+v, want confirmed inline receipt", msgs)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
