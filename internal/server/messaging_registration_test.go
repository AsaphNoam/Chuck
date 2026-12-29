package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/runtime"
	"github.com/AsaphNoam/Chuck/internal/state"
)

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
