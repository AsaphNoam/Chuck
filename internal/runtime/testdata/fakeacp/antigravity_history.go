package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const fixtureHistoryScope = "isolated-fixture-account"

type fixtureTurn struct {
	Root     string
	Cursor   string
	Input    string
	ToolTail string
}

type fixtureConversation struct {
	ID        string
	Source    string
	Attempt   string
	FreshEdit string
	Turns     []fixtureTurn
}

func fixtureBoundary(c fixtureConversation) map[string]any {
	raw, _ := json.Marshal(c.Turns)
	root := "initial"
	if len(c.Turns) > 0 {
		root = c.Turns[len(c.Turns)-1].Root
	}
	return map[string]any{"version": 1, "sessionId": c.ID, "root": root, "prefix": fmt.Sprintf("%x", sha256.Sum256(raw)), "complete": true}
}

func fixtureLoad(dir, id string) (fixtureConversation, bool) {
	var c fixtureConversation
	if id == "" || filepath.Base(id) != id {
		return c, false
	}
	raw, err := os.ReadFile(filepath.Join(dir, id+".json"))
	return c, err == nil && json.Unmarshal(raw, &c) == nil && c.ID == id
}

func fixtureSave(dir string, c fixtureConversation) {
	f, err := os.CreateTemp(dir, "write-")
	if err != nil {
		panic(err)
	}
	if err := json.NewEncoder(f).Encode(c); err != nil {
		panic(err)
	}
	if err := f.Close(); err != nil {
		panic(err)
	}
	if err := os.Rename(f.Name(), filepath.Join(dir, c.ID+".json")); err != nil {
		panic(err)
	}
}

func fixtureAdvertisement(mode string) map[string]any {
	caps := map[string]any{}
	if mode != "no-fork" {
		caps["fork"] = map[string]any{}
	}
	return map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{
		"loadSession": true, "sessionCapabilities": caps,
		"_meta": map[string]any{"antigravity": map[string]any{"systemPrompt": map[string]any{"append": true}}},
	}, "_meta": map[string]any{
		"chuckHistory": map[string]any{"version": 1, "scope": fixtureHistoryScope,
			"head": mode != "withdraw-head", "cursor": true, "fresh": true, "readBack": true},
		"jetbrains": map[string]any{"air": map[string]any{"version": 1, "capabilities": []string{"sessionRewind"}}},
	}}
}

func handleHistoryFixture(dir string, msg *rpcMessage) {
	id := *msg.ID
	// The log is a separate wire oracle. All values are isolated fixture data.
	if f, err := os.OpenFile(filepath.Join(dir, "wire"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		_ = json.NewEncoder(f).Encode(msg)
		_ = f.Close()
	}
	readMode := func() string {
		raw, _ := os.ReadFile(filepath.Join(dir, "mode"))
		return strings.TrimSpace(string(raw))
	}
	mode := readMode()
	var request struct {
		Session          string            `json:"sessionId"`
		Source           string            `json:"sourceSessionId"`
		Attempt          string            `json:"attemptId"`
		Cursor           string            `json:"cursorId"`
		FreshEdit        string            `json:"freshEditId"`
		Scope            string            `json:"scope"`
		ConversationOnly bool              `json:"conversationOnly"`
		Cwd              string            `json:"cwd"`
		MCP              []json.RawMessage `json:"mcpServers"`
		Value            string            `json:"value"`
		Prompt           []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"prompt"`
		Meta struct {
			History struct {
				Attempt   string         `json:"attemptId"`
				FreshEdit string         `json:"freshEditId"`
				Head      map[string]any `json:"expectedHead"`
			} `json:"chuckHistory"`
			Antigravity struct {
				SystemPrompt struct {
					Append string `json:"append"`
				} `json:"systemPrompt"`
			} `json:"antigravity"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(msg.Params, &request)
	refuse := func() { respondErr(id, -32602, "fixture refused request") }
	withHistory := func(result map[string]any, receipt map[string]any) {
		receipt["scope"] = fixtureHistoryScope
		result["_meta"] = map[string]any{"chuckHistory": receipt}
		respond(id, result)
	}
	setup := func(model string) []map[string]any {
		return []map[string]any{{"id": "model", "name": "Model", "category": "model", "type": "select",
			"currentValue": model, "options": []map[string]string{{"value": "fixture-default", "name": "Default"}, {"value": "native-pro", "name": "Pro"}}}}
	}
	conversation, exists := fixtureLoad(dir, request.Session)
	switch msg.Method {
	case "initialize":
		respond(id, fixtureAdvertisement(mode))
	case "session/new":
		if mode == "refuse-fresh" || request.Cwd == "" || request.Meta.Antigravity.SystemPrompt.Append == "" || len(request.MCP) != 1 {
			refuse()
			return
		}
		conversation = fixtureConversation{ID: fmt.Sprintf("session-%d", os.Getpid()), FreshEdit: request.Meta.History.FreshEdit}
		fixtureSave(dir, conversation)
		activeSession.Store(conversation.ID)
		res := map[string]any{"sessionId": conversation.ID, "configOptions": setup("fixture-default")}
		if conversation.FreshEdit != "" {
			withHistory(res, map[string]any{"attemptId": conversation.FreshEdit, "allocated": true, "registered": true})
		} else {
			respond(id, res)
		}
	case "session/load":
		if !exists || mode == "fail-load" || (conversation.Attempt != "" && mode == "refuse-load") ||
			request.Cwd == "" || request.Meta.Antigravity.SystemPrompt.Append == "" || len(request.MCP) != 1 {
			refuse()
			return
		}
		activeSession.Store(conversation.ID)
		for _, turn := range conversation.Turns {
			emitUpdate(map[string]any{"sessionUpdate": "user_message_chunk", "content": map[string]string{"type": "text", "text": turn.Input}})
			emitChunk("identical reply")
		}
		boundary := fixtureBoundary(conversation)
		if mode == "incomplete-load" {
			boundary["complete"] = false
		}
		if mode == "foreign-load" {
			boundary["sessionId"] = "foreign"
		}
		withHistory(map[string]any{"sessionId": conversation.ID, "configOptions": setup("fixture-default")},
			map[string]any{"boundary": boundary, "sourceSessionId": conversation.Source, "attemptId": conversation.Attempt, "registered": mode != "refuse-registration"})
	case "session/set_config_option":
		if !exists || request.Value != "native-pro" {
			refuse()
			return
		}
		value := request.Value
		if mode == "refuse-model" && conversation.Attempt != "" {
			value = "fixture-default"
		}
		respond(id, map[string]any{"configOptions": setup(value)})
	case "session/prompt":
		if !exists || len(request.Prompt) == 0 {
			refuse()
			return
		}
		if mode == "drop-prompt" {
			os.Exit(0)
		}
		if mode == "failed-turn" {
			refuse()
			return
		}
		if mode == "cancelled-turn" {
			respond(id, map[string]any{"stopReason": "cancelled"})
			return
		}
		nativeID := fmt.Sprintf("%s-%d-%d", conversation.ID, len(conversation.Turns)+1, time.Now().UnixNano())
		emitUpdate(map[string]any{"sessionUpdate": "cursor_update", "cursorId": "before-" + nativeID,
			"capabilities": map[string]any{"fork": map[string]any{}, "rewind": map[string]any{}}})
		emitUpdate(map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": "reply-" + nativeID,
			"content": map[string]string{"type": "text", "text": "identical reply"}})
		emitUpdate(map[string]any{"sessionUpdate": "tool_call", "toolCallId": nativeID, "title": "Record a tail", "status": "in_progress"})
		emitUpdate(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": nativeID, "status": "completed"})
		turn := fixtureTurn{Root: nativeID, Cursor: "before-" + nativeID, Input: request.Prompt[0].Text, ToolTail: "tool-" + nativeID}
		conversation.Turns = append(conversation.Turns, turn)
		fixtureSave(dir, conversation)
		if mode == "withdraw-head" || mode == "no-fork" {
			raw, _ := json.Marshal(fixtureAdvertisement(mode))
			writeMessage(rpcMessage{JSONRPC: "2.0", Method: "_chuck/historyCapabilities", Params: raw})
		}
		withHistory(map[string]any{"stopReason": "end_turn"}, map[string]any{"boundary": fixtureBoundary(conversation)})
	case "session/fork":
		if !exists || request.Meta.History.Attempt == "" || request.Meta.Antigravity.SystemPrompt.Append == "" || len(request.MCP) != 1 {
			refuse()
			return
		}
		if mode == "hold-fork" {
			_ = os.WriteFile(filepath.Join(dir, "fork-held"), nil, 0o600)
			for deadline := time.Now().Add(5 * time.Second); readMode() == "hold-fork" && time.Now().Before(deadline); {
				time.Sleep(10 * time.Millisecond)
			}
			mode = readMode()
		}
		expected := fixtureBoundary(conversation)
		if request.Cursor == "" && (request.Meta.History.Head["prefix"] != expected["prefix"] || request.Meta.History.Head["root"] != expected["root"]) {
			refuse()
			return
		}
		cut := len(conversation.Turns)
		if request.Cursor != "" {
			cut = slices.IndexFunc(conversation.Turns, func(turn fixtureTurn) bool { return turn.Cursor == request.Cursor })
			if cut < 0 {
				refuse()
				return
			}
		}
		switch mode {
		case "early":
			cut--
		case "late":
			cut++
		}
		receipt := map[string]any{"sourceSessionId": conversation.ID, "attemptId": request.Meta.History.Attempt, "allocated": true}
		if mode == "echo-source" {
			withHistory(map[string]any{"sessionId": conversation.ID}, receipt)
			return
		}
		child := fixtureConversation{ID: "child-" + request.Meta.History.Attempt, Source: conversation.ID,
			Attempt: request.Meta.History.Attempt, Turns: conversation.Turns[:cut]}
		fixtureSave(dir, child)
		if mode == "lose-fork-reply" {
			os.Exit(0)
		}
		withHistory(map[string]any{"sessionId": child.ID}, receipt)
	case "_chuck/historyForkLookup", "session/delete":
		if msg.Method == "session/delete" && request.FreshEdit != "" {
			if !exists || conversation.FreshEdit != request.FreshEdit {
				refuse()
				return
			}
			if err := os.Remove(filepath.Join(dir, conversation.ID+".json")); err != nil {
				panic(err)
			}
			respond(id, map[string]any{})
			return
		}
		child, found := fixtureLoad(dir, "child-"+request.Attempt)
		if mode == "refuse-lookup" || found && (child.Source != request.Source || child.Attempt != request.Attempt) {
			refuse()
			return
		}
		if msg.Method == "session/delete" {
			if !found || request.Session != child.ID {
				refuse()
				return
			}
			if err := os.Remove(filepath.Join(dir, child.ID+".json")); err != nil {
				panic(err)
			}
			found = false
		}
		withHistory(map[string]any{"sessionId": child.ID}, map[string]any{"sourceSessionId": request.Source,
			"attemptId": request.Attempt, "allocated": found, "noEffect": !found})
	default:
		respondErr(id, -32601, "fixture method not implemented")
	}
}
