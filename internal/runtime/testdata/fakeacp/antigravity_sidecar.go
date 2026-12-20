package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

func fixtureAntigravityModels(model string) []map[string]any {
	return []map[string]any{{"id": "model", "name": "Model", "category": "model", "type": "select",
		"currentValue": model, "options": []map[string]string{{"value": "fixture-default", "name": "Default"}, {"value": "native-pro", "name": "Pro"}}}}
}

// The fake's provider history is authoritative for a native cut. Reply prose
// is independent of its proof and cannot stand in for the tool-tail digest.
func handleAntigravitySidecarFixture(dir string, msg *rpcMessage) bool {
	type allocation struct {
		Version int            `json:"version"`
		ID      string         `json:"allocationId"`
		Source  string         `json:"sourceSessionId"`
		Route   string         `json:"route"`
		Profile string         `json:"profile"`
		Head    map[string]any `json:"expectedHead"`
	}
	var req struct {
		allocation
		Session string            `json:"sessionId"`
		Cwd     string            `json:"cwd"`
		Value   string            `json:"value"`
		MCP     []json.RawMessage `json:"mcpServers"`
		Prompt  []struct{ Text string }
		Meta    struct {
			Sidecar allocation `json:"chuckSidecar"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(msg.Params, &req)
	if req.Meta.Sidecar.Version != 0 {
		req.allocation = req.Meta.Sidecar
	}
	if req.Version == 0 && !strings.HasPrefix(req.Session, "sidecar-") {
		return false
	}
	mode := func() string {
		raw, _ := os.ReadFile(filepath.Join(dir, "sidecar-mode"))
		return strings.TrimSpace(string(raw))
	}
	hold := func(phase string) {
		if mode() != "hold-"+phase {
			return
		}
		_ = os.WriteFile(filepath.Join(dir, phase+"-held"), nil, 0o600)
		for deadline := time.Now().Add(5 * time.Second); mode() == "hold-"+phase && time.Now().Before(deadline); {
			time.Sleep(5 * time.Millisecond)
		}
	}
	id := *msg.ID
	refuse := func() { respondErr(id, -32602, "fixture sidecar refused operation") }
	result := func(route string, fields map[string]any, extra map[string]any) {
		scope := fixtureHistoryScope
		if mode() == "scope-mismatch" || mode() == "scope-mismatch-"+msg.Method {
			scope = "changed-account"
		}
		cap := map[string]any{"version": 1, "route": route, "scope": scope, "profile": "read-only-excerpts-v1",
			"providerRoute": "fixture-provider", "configIdentity": "isolated-fixture-config",
			"restricted": true, "correlatedDisposal": true, "allocationId": req.ID, "sourceSessionId": req.Source}
		for k, v := range extra {
			cap[k] = v
		}
		fields["_meta"] = map[string]any{"chuckSidecar": cap}
		respond(id, fields)
	}
	child, exists := fixtureLoad(dir, "sidecar-"+req.ID)
	switch msg.Method {
	case "initialize":
		hold("initialize")
		if req.Source != "" {
			// Resolve the source in this provider account. Merely echoing the
			// requested ID would accept a changed scope with no source.
			source, ok := fixtureLoad(dir, req.Source)
			if !ok || strings.HasPrefix(source.ID, "sidecar-") {
				refuse()
				break
			}
		}
		result(req.Route, map[string]any{"protocolVersion": 1}, nil)
	case "session/new", "session/fork":
		actual, actualErr := os.Stat(".")
		requested, requestedErr := os.Stat(req.Cwd)
		if req.ID == "" || exists || actualErr != nil || requestedErr != nil || !os.SameFile(actual, requested) ||
			req.MCP == nil || len(req.MCP) != 0 || !strings.HasPrefix(filepath.Base(req.Cwd), "chuck-agy-sidecar-") {
			refuse()
			break
		}
		tombstone := filepath.Join(dir, "disposed-"+req.ID)
		if _, err := os.Stat(tombstone); err == nil {
			refuse()
			break
		}
		child = fixtureConversation{ID: "sidecar-" + req.ID, Source: req.Source, Attempt: req.ID, Registration: req.Route}
		proof := map[string]any{"newlyOwned": true}
		if msg.Method == "session/fork" {
			origin, found := fixtureLoad(dir, req.Session)
			if !found || req.Session != req.Source || !reflect.DeepEqual(req.Head, wireFixtureBoundary(origin)) || mode() == "refuse-native" {
				refuse()
				break
			}
			proof["atomicCut"], proof["sourceCut"] = true, fixtureBoundary(origin)
			proof["independentLifetime"] = mode() != "dependent-child"
			child.Turns = origin.Turns
			switch mode() {
			case "missing-correction":
				child.Turns = child.Turns[:len(child.Turns)-1]
			case "missing-tool-tail":
				child.Turns[len(child.Turns)-1].ToolTail = ""
			}
			proof["childCut"] = fixtureBoundary(child)
		}
		if mode() == "echo-source" {
			result(req.Route, map[string]any{"sessionId": req.Source}, proof)
			break
		}
		fixtureSave(dir, child)
		activeSession.Store(child.ID)
		hold("allocate-" + req.Route)
		if mode() == "lose-"+req.Route {
			os.Exit(0)
		}
		result(req.Route, map[string]any{"sessionId": child.ID, "configOptions": fixtureAntigravityModels("fixture-default")}, proof)
	case "session/set_config_option":
		child, exists = fixtureLoad(dir, req.Session)
		if !exists || req.Value != "native-pro" || req.Session != activeSession.Load() {
			refuse()
			break
		}
		hold("model")
		if mode() == "no-model-ack" {
			respond(id, map[string]any{})
			break
		}
		child.FreshEdit = req.Value // provider-owned effective setting
		fixtureSave(dir, child)
		respond(id, map[string]any{"configOptions": fixtureAntigravityModels(req.Value)})
	case "_chuck/sidecarInspect":
		if !exists || child.ID != req.Session || child.Source != req.Source || child.Registration != req.Route {
			refuse()
			break
		}
		hold("inspect")
		model := child.FreshEdit
		if mode() == "wrong-model" {
			model = "fixture-default"
		}
		if mode() == "missing-model" {
			model = ""
		}
		proof := map[string]any{"newlyOwned": true, "effectiveModelId": model}
		if parent, found := fixtureLoad(dir, req.Source); req.Route == "native" && found {
			proof["atomicCut"], proof["independentLifetime"] = true, true
			proof["sourceCut"], proof["childCut"] = fixtureBoundary(parent), fixtureBoundary(child)
		}
		result(req.Route, map[string]any{"sessionId": child.ID}, proof)
	case "session/prompt":
		child, exists = fixtureLoad(dir, req.Session)
		if !exists || child.FreshEdit != "native-pro" || len(req.Prompt) != 1 || activeSession.Load() != req.Session {
			refuse()
			break
		}
		hold("prompt-" + child.Registration)
		if mode() == "tool" {
			emitUpdate(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "unattributed", "title": "chuck-sidecar: read_conversation"})
		}
		if mode() == "permission" {
			go func() {
				requestID := reqSeq.Add(1)
				response := registerPending(requestID)
				sendRequest(requestID, "session/request_permission", map[string]any{"sessionId": child.ID,
					"toolCall": map[string]any{"toolCallId": "shell"}, "options": []map[string]string{{"kind": "allow_once", "optionId": "allow"}}})
				select {
				case decision := <-response:
					_ = os.WriteFile(filepath.Join(dir, "sidecar-approval"), decision.Result, 0o600)
					respond(id, map[string]any{"stopReason": "end_turn"})
				case <-time.After(2 * time.Second):
					refuse()
				}
			}()
			return true
		}
		evidence := req.Prompt[0].Text
		if child.Registration == "native" {
			evidence = ""
			if len(child.Turns) > 0 && child.Turns[len(child.Turns)-1].ToolTail != "" {
				evidence = child.Turns[len(child.Turns)-1].Input
			}
		}
		answer := "No correction"
		if strings.Contains(evidence, "latest correction: three") {
			answer = "Use three attempts"
		}
		emitChunk(fmt.Sprintf(`{"title":%q,"description":"Check the settled retry policy."}`, answer))
		if child.Registration == "native" && mode() == "unconfirmed-native-terminal" {
			respond(id, map[string]any{})
			break
		}
		respond(id, map[string]any{"stopReason": "end_turn"})
	case "_chuck/sidecarLookup", "_chuck/sidecarDispose":
		if mode() == "echo-source" || mode() == "uncertain-lookup" ||
			exists && (child.Source != req.Source || child.Attempt != req.ID || child.Registration != req.Route) {
			refuse()
			break
		}
		if msg.Method == "_chuck/sidecarDispose" {
			if mode() == "dispose-fails" || !exists || child.ID != req.Session {
				refuse()
				break
			}
			if err := os.Remove(filepath.Join(dir, child.ID+".json")); err != nil {
				panic(err)
			}
			exists = false
			if mode() == "lose-dispose-reply" {
				os.Exit(0)
			}
		}
		if exists {
			result(req.Route, map[string]any{"sessionId": child.ID}, map[string]any{"newlyOwned": true})
		} else {
			// Terminal negative lookup: the fixture rejects delayed allocation
			// under this key once a tombstone is written.
			_ = os.WriteFile(filepath.Join(dir, "disposed-"+req.ID), nil, 0o600)
			result(req.Route, map[string]any{}, map[string]any{"settled": true})
		}
	default:
		refuse()
	}
	return true
}

func wireFixtureBoundary(c fixtureConversation) map[string]any {
	b := fixtureBoundary(c)
	b["version"] = float64(1)
	return b
}
