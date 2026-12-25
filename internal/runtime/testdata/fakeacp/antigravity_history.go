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
	ID           string
	Source       string
	Attempt      string
	FreshEdit    string
	Registration string
	Turns        []fixtureTurn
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
	if err != nil || json.Unmarshal(raw, &c) != nil || c.ID != id {
		return fixtureConversation{}, false
	}
	return c, true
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
	if handleAntigravitySidecarFixture(dir, msg) {
		return
	}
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
				Boundary  map[string]any `json:"expectedBoundary"`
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
		return fixtureAntigravityModels(model)
	}
	conversation, exists := fixtureLoad(dir, request.Session)
	registration := ""
	if len(request.MCP) == 1 {
		registration = fmt.Sprintf("%x", sha256.Sum256(request.MCP[0]))
	}
	switch msg.Method {
	case "initialize":
		respond(id, fixtureAdvertisement(mode))
	case "session/new":
		if mode == "refuse-fresh" || request.Cwd == "" || request.Meta.Antigravity.SystemPrompt.Append == "" || len(request.MCP) != 1 {
			refuse()
			return
		}
		conversation = fixtureConversation{ID: fmt.Sprintf("session-%d", os.Getpid()), FreshEdit: request.Meta.History.FreshEdit, Registration: registration}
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
		registered := mode != "refuse-registration" && (conversation.Attempt == "" || conversation.Registration == registration)
		withHistory(map[string]any{"sessionId": conversation.ID, "configOptions": setup("fixture-default")},
			map[string]any{"boundary": boundary, "sourceSessionId": conversation.Source, "attemptId": conversation.Attempt, "registered": registered})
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
		turn := fixtureTurn{Root: nativeID, Cursor: "before-" + nativeID, Input: request.Prompt[0].Text, ToolTail: "tool-" + nativeID}
		conversation.Turns = append(conversation.Turns, turn)
		fixtureSave(dir, conversation)
		if effects, err := os.OpenFile("agy-tool-effects", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
			_, _ = fmt.Fprintln(effects, turn.ToolTail)
			_ = effects.Close()
		}
		if mode == "lose-replacement-ack" {
			os.Exit(0)
		}
		emitUpdate(map[string]any{"sessionUpdate": "cursor_update", "cursorId": "before-" + nativeID,
			"capabilities": map[string]any{"fork": map[string]any{}, "rewind": map[string]any{}}})
		emitUpdate(map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": "reply-" + nativeID,
			"content": map[string]string{"type": "text", "text": "identical reply"}})
		emitUpdate(map[string]any{"sessionUpdate": "tool_call", "toolCallId": nativeID, "title": "Record a tail", "status": "in_progress"})
		emitUpdate(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": nativeID, "status": "completed"})
		if mode == "withdraw-head" || mode == "no-fork" {
			raw, _ := json.Marshal(fixtureAdvertisement(mode))
			writeMessage(rpcMessage{JSONRPC: "2.0", Method: "_chuck/historyCapabilities", Params: raw})
		}
		if mode == "ordinary-approval" {
			go func() {
				requestID := reqSeq.Add(1)
				response := registerPending(requestID)
				sendRequest(requestID, "session/request_permission", map[string]any{
					"sessionId": conversation.ID,
					"toolCall":  map[string]any{"toolCallId": "ordinary-tool", "title": "Ordinary shell request", "kind": "execute"},
					"options":   []map[string]string{{"optionId": "allow", "name": "Allow", "kind": "allow_once"}, {"optionId": "deny", "name": "Deny", "kind": "reject_once"}},
				})
				select {
				case decision := <-response:
					_ = os.WriteFile(filepath.Join(dir, "ordinary-approval"), decision.Result, 0o600)
				case <-time.After(5 * time.Second):
					respondErr(id, -32603, "approval timed out")
					return
				}
				withHistory(map[string]any{"stopReason": "end_turn"}, map[string]any{"boundary": fixtureBoundary(conversation)})
			}()
			return
		}
		withHistory(map[string]any{"stopReason": "end_turn"}, map[string]any{"boundary": fixtureBoundary(conversation)})
	case "_session/rewind":
		head := fixtureBoundary(conversation)
		proof := request.Meta.History
		index := slices.IndexFunc(conversation.Turns, func(turn fixtureTurn) bool { return turn.Cursor == request.Cursor })
		if !exists || !request.ConversationOnly || proof.Attempt == "" || index < 0 ||
			proof.Head["prefix"] != head["prefix"] || proof.Head["root"] != head["root"] {
			refuse()
			return
		}
		retained := conversation
		retained.Turns = retained.Turns[:index]
		cut := fixtureBoundary(retained)
		if proof.Boundary["prefix"] != cut["prefix"] || proof.Boundary["root"] != cut["root"] {
			refuse()
			return
		}
		receipt := map[string]any{"sourceSessionId": conversation.ID, "attemptId": proof.Attempt}
		switch mode {
		case "rewind-refused":
			receipt["noEffect"], receipt["boundary"] = true, head
			withHistory(map[string]any{"rewound": false}, receipt)
			return
		case "rewind-exit-before":
			os.Exit(0)
		case "hold-rewind-before":
			_ = os.WriteFile(filepath.Join(dir, "rewind-held"), nil, 0o600)
			for deadline := time.Now().Add(5 * time.Second); readMode() == mode && time.Now().Before(deadline); {
				time.Sleep(10 * time.Millisecond)
			}
			return
		}
		fixtureSave(dir, retained)
		switch mode {
		case "rewind-contradictory":
			receipt["noEffect"], receipt["boundary"] = true, head
			withHistory(map[string]any{"rewound": true}, receipt)
			return
		case "rewind-exit-after", "incomplete-load", "foreign-load", "fail-load":
			os.Exit(0)
		case "hold-rewind-after":
			_ = os.WriteFile(filepath.Join(dir, "rewind-held"), nil, 0o600)
			for deadline := time.Now().Add(5 * time.Second); readMode() == mode && time.Now().Before(deadline); {
				time.Sleep(10 * time.Millisecond)
			}
			return
		}
		receipt["boundary"] = cut
		withHistory(map[string]any{"rewound": true}, receipt)
	case "session/fork":
		if !exists || request.Meta.History.Attempt == "" || request.Meta.Antigravity.SystemPrompt.Append == "" ||
			registration == "" || registration == conversation.Registration {
			refuse()
			return
		}
		if mode == "hold-fork" {
			_ = os.WriteFile(filepath.Join(dir, "fork-held"), nil, 0o600)
			deadline := time.Now().Add(5 * time.Second)
			for mode != "lose-fork-reply" {
				if time.Now().After(deadline) {
					refuse()
					return
				}
				time.Sleep(10 * time.Millisecond)
				mode = readMode()
			}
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
			Attempt: request.Meta.History.Attempt, Registration: registration, Turns: conversation.Turns[:cut]}
		fixtureSave(dir, child)
		if mode == "lose-fork-reply" {
			if err := os.WriteFile(filepath.Join(dir, "fork-exiting"), []byte(child.Attempt), 0o600); err != nil {
				panic(err)
			}
			os.Exit(0)
		}
		withHistory(map[string]any{"sessionId": child.ID}, receipt)
	case "_chuck/historyForkLookup", "session/delete":
		if msg.Method == "session/delete" && request.FreshEdit != "" {
			if mode == "refuse-edit-cleanup" || exists && conversation.FreshEdit != request.FreshEdit {
				refuse()
				return
			}
			if exists {
				if err := os.Remove(filepath.Join(dir, conversation.ID+".json")); err != nil {
					panic(err)
				}
			}
			withHistory(map[string]any{}, map[string]any{"attemptId": request.FreshEdit, "noEffect": true})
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
