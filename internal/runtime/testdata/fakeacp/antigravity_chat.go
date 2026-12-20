package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const chatFixtureContract = "fake-acp-chat-v1"

func advertiseChatFixture(res map[string]any) {
	meta, _ := res["_meta"].(map[string]any)
	if meta == nil {
		meta = map[string]any{}
		res["_meta"] = meta
	}
	meta["chuckChat"] = map[string]any{
		"contract": chatFixtureContract, "stopMethod": "_session/async_task/stop",
		"stopAddress": "rootSession", "stopTerminal": "async_task_state_update",
		"inlineSkills": true, "ordinaryReports": true, "fileReports": true,
		"attachments": map[string]any{
			"modelId": "gemini-3.8-flash", "mimeTypes": []string{"image/png", "text/plain"},
			"maxBytes": 1024, "resourceLinks": true,
		},
	}
}

// The fake retains the originating arguments across approval. Its test
// driver can deliver that exact invocation through the actual registered
// MCP endpoint after the provider turn and assignment have been replaced.
func chatFixtureReport(dir, text string) string {
	_, block, ok := strings.Cut(text, "Chuck assignment context:\n")
	facts := map[string]any{}
	if !ok || json.NewDecoder(strings.NewReader(block)).Decode(&facts) != nil {
		return "end_turn"
	}
	taskID, _ := facts["task_id"].(string)
	turn, _ := facts["execution_turn"].(string)
	handle, _ := facts["execution_handle"].(string)
	if taskID == "" || turn == "" || handle == "" {
		return "end_turn"
	}
	args := map[string]any{"outcome": "success", "summary": "Fixture result",
		"execution_handle": handle, "execution_turn": turn}
	req := reqSeq.Add(1)
	response := registerPending(req)
	sendRequest(req, "session/request_permission", map[string]any{
		"sessionId": currentSession(),
		"toolCall":  map[string]any{"toolCallId": "agy_report", "title": "Report result", "kind": "other", "rawInput": args},
		"options": []map[string]string{
			{"optionId": "allow", "name": "Allow", "kind": "allow_once"},
			{"optionId": "deny", "name": "Deny", "kind": "reject_once"},
		},
	})
	cancelled := promptCancel()
	select {
	case reply := <-response:
		if outcome, option := parseOutcome(reply.Result); outcome != "selected" || option != "allow" {
			return "end_turn"
		}
	case <-cancelled:
		return "cancelled"
	}
	wire, _ := json.Marshal(args)
	file := filepath.Join(dir, taskID+"-"+turn)
	_ = os.WriteFile(file, wire, 0o600)
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		if _, err := os.Stat(file + ".finish"); err == nil {
			return "end_turn"
		}
		select {
		case <-cancelled:
			return "cancelled"
		case <-time.After(5 * time.Millisecond):
		}
	}
	return "cancelled"
}
