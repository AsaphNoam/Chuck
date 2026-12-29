package messaging

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/AsaphNoam/Chuck/internal/pipeline"
)

// FS-17.A2: the classifier is closed over the specified refusal vocabulary and
// fails safely for a newly emitted code until the guard is updated.
func TestRefusalRetryClasses(t *testing.T) {
	emitted := map[string]bool{}
	literal := regexp.MustCompile(`"error"\s*:\s*"([^"]+)"`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if filepath.Ext(file) != ".go" || filepath.Base(file) == "tool_result_contract_test.go" ||
			len(file) >= 8 && file[len(file)-8:] == "_test.go" {
			continue
		}
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range literal.FindAllSubmatch(source, -1) {
			emitted[string(match[1])] = true
		}
	}
	// pipelineToolError forwards these control-plane codes dynamically.
	for _, code := range []string{"assignment_unknown", "stale_assignment", "validation_failed"} {
		emitted[code] = true
	}
	// The task control plane forwards the store's typed stage-result codes.
	stageSource, err := os.ReadFile(filepath.Join("..", "state", "pipeline_tasks.go"))
	if err != nil {
		t.Fatal(err)
	}
	stageCodes := regexp.MustCompile(`StageResultRefusal\{Code:\s*"([^"]+)"`).FindAllSubmatch(stageSource, -1)
	if len(stageCodes) == 0 {
		t.Fatal("found no stage result refusal codes")
	}
	for _, match := range stageCodes {
		emitted[string(match[1])] = true
	}
	// contextToolError forwards every code the context service declares.
	contextCodes, err := os.ReadFile(filepath.Join("..", "contextref", "errors.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, match := range regexp.MustCompile(`Code\w+\s*=\s*"([^"]+)"`).FindAllSubmatch(contextCodes, -1) {
		emitted[string(match[1])] = true
	}
	// handleStopAgent forwards the lifecycle plane's peer Stop codes.
	peerCodes, err := os.ReadFile(filepath.Join("..", "server", "peer_stop.go"))
	if err != nil {
		t.Fatal(err)
	}
	peerMatches := regexp.MustCompile(`Code:\s*"([^"]+)"`).FindAllSubmatch(peerCodes, -1)
	if len(peerMatches) == 0 {
		t.Fatal("found no peer Stop producer codes")
	}
	for _, match := range peerMatches {
		emitted[string(match[1])] = true
	}
	for code := range emitted {
		if _, ok := refusalRetryClasses[code]; !ok {
			t.Errorf("emitted refusal %q has no retry classification", code)
		}
	}
	if got := classifyRetry("new_unclassified_refusal"); got != retryTransient {
		t.Fatalf("unclassified refusal = %q, want %q", got, retryTransient)
	}
}

func TestPipelineRefusalsUseDeclaredRetryClasses(t *testing.T) {
	cases := map[string]retryClass{
		"assignment_unknown": retryNever,
		"stale_assignment":   retryNever,
		"validation_failed":  retryAfterChange,
	}
	for code, want := range cases {
		result, _, err := pipelineToolError(&pipeline.ControlError{Code: code, Message: "refused"})
		if err != nil {
			t.Fatal(err)
		}
		object := result.StructuredContent.(map[string]any)
		retry := object["retry"].(map[string]any)
		if got := retry["class"]; got != string(want) {
			t.Errorf("%s retry class = %v, want %s", code, got, want)
		}
	}
}

// FS-17.A4/A5: both result helpers preserve their text encoding and mirror JSON
// objects into structuredContent. A non-object result still answers in text.
func TestResultHelpersMirrorStructuredContent(t *testing.T) {
	success := map[string]any{"ok": true, "value": "kept"}
	result, _, err := jsonResult(success)
	assertResultChannels(t, result, err, success, false)
	if _, exists := success["retry"]; exists {
		t.Fatal("jsonResult added retry to a successful payload")
	}

	refusal := map[string]any{"ok": false, "error": "message_budget_exceeded", "message": "stop"}
	result, _, err = errResult(refusal)
	wantRefusal := map[string]any{
		"ok": false, "error": "message_budget_exceeded", "message": "stop",
		"retry": map[string]any{"class": retryNextTurn},
	}
	assertResultChannels(t, result, err, wantRefusal, true)
	if _, exists := refusal["retry"]; exists {
		t.Fatal("errResult mutated its caller's payload")
	}

	result, _, err = jsonResult([]string{"text-only"})
	if err != nil {
		t.Fatalf("non-object jsonResult: %v", err)
	}
	if result.StructuredContent != nil {
		t.Fatalf("non-object structuredContent = %#v, want nil", result.StructuredContent)
	}
}

// FS-17.A4/A5: derive the surface from tools/list, prove every registered tool
// returns the shared refusal contract, and keep output schemas deferred.
func TestRegisteredToolsShareResultContract(t *testing.T) {
	srv := New(newStore(t), nil)
	cs := connect(t, srv, "unknown-token")
	listed, err := cs.ListTools(t.Context(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	if len(listed.Tools) == 0 {
		t.Fatal("tools/list returned no tools")
	}
	// FS-18.A14: tool descriptions are authored text with current branding.
	for _, tool := range listed.Tools {
		if strings.Contains(strings.ToLower(tool.Description), "agent"+"deck") {
			t.Errorf("tool %s description still names the old product", tool.Name)
		}
	}
	validArgs := map[string]map[string]any{
		"list_agents": {}, "send_message": {"to": "nobody", "body": "hello"},
		"check_messages": {},
		"propose_pipeline_template": {"id": "sample", "template": map[string]any{
			"version": 2, "title": "sample", "orchestrator_role": "implementer", "inputs": []any{}, "stages": []any{},
		}},
		"propose_pipeline_run": {"run": map[string]any{
			"request_id": "request_1", "template_id": "sample", "display_name": "sample",
			"project": "sample", "goal": "sample", "inputs": map[string]any{},
			"orchestrator": map[string]any{"backend": "codex", "model": "gpt"}, "dedicated_assignments": map[string]any{},
		}},
		"get_assigned_task": {},
		"create_task":       {"display_name": "sample", "instruction": "do work"},
		"create_schedule": {"display_name": "sample", "instruction": "do work", "rule": map[string]any{
			"start_date": "2026-11-02", "times": []any{"09:00"}, "frequency": "daily", "end_kind": "never",
		}},
		"pause_schedule":              {"schedule_id": "sc_1"},
		"resume_schedule":             {"schedule_id": "sc_1"},
		"delete_schedule":             {"schedule_id": "sc_1"},
		"cancel_task":                 {"task_id": "task_1"},
		"list_tasks":                  {},
		"get_task":                    {"task_id": "task_1"},
		"retry_task":                  {"task_id": "task_1"},
		"rearm_task":                  {"task_id": "task_1", "arms": []any{}},
		"wait_for_tasks":              {"execution_handle": "attempt_1", "tasks": []any{map[string]any{"task_id": "task_2", "after_revision": 1}}},
		"report_task_result":          {"outcome": "success", "summary": "done"},
		"share_context":               {"to": "nobody", "source": "current_turn"},
		"list_context_links":          {},
		"read_context_link":           {"context_ref_id": "context_1"},
		"set_context_link_visibility": {"grant_id": "grant_1", "hidden": true},
		"revoke_context_grant":        {"grant_id": "grant_1"},
		"read_agent_transcript":       {"agent_id": "agent_1"},
		"stop_agent":                  {"agent_id": "agent_1", "reason": "looping"},
		"list_follow_ups":             {},
		"read_follow_up":              {"item_id": "fu_1"},
		"create_follow_up":            {"request_id": "r1", "title": "t", "description": "d"},
		"update_follow_up":            {"item_id": "fu_1", "request_id": "r1", "expected_revision": 1, "status": "resolved"},
		"read_think_tank":             {},
		"list_think_tank_options":     {},
		"list_think_tanks":            {},
		"list_think_tank_templates":   {},
		"get_think_tank_template":     {"template_id": "ttt_1"},
		"inspect_think_tank":          {"room_id": "tt_1"},
		"create_think_tank":           {"request_id": "r1", "origin_project": "p", "goal": "g", "template_id": "ttt_1"},
		"send_think_tank_message":     {"request_id": "r1", "room_id": "tt_1", "body": "Hello"},
		"control_think_tank":          {"request_id": "r1", "room_id": "tt_1", "expected_revision": 1, "action": "pause"},
		"annotate_think_tank":         {"request_id": "r1", "room_id": "tt_1", "annotations": []any{}, "target": map[string]any{"kind": "room"}},
		"save_think_tank_template":    {"request_id": "r1", "name": "n", "room_id": "tt_1"},
		"submit_think_tank_turn":      {"turn_token": "ttk_1", "disposition": "reply", "message": "m", "read_receipt": "r"},
	}
	for _, tool := range listed.Tools {
		if tool.OutputSchema != nil {
			t.Errorf("%s advertises output schema %#v", tool.Name, tool.OutputSchema)
		}
		args, covered := validArgs[tool.Name]
		if !covered {
			t.Fatalf("registered tool %q is missing from the contract enumeration", tool.Name)
		}
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: tool.Name, Arguments: args})
		if err != nil {
			t.Fatalf("call %s: %v", tool.Name, err)
		}
		if !res.IsError {
			t.Errorf("%s unknown session IsError = false", tool.Name)
		}
		assertWireChannelsEqual(t, tool.Name, res)
		object := res.StructuredContent.(map[string]any)
		if object["error"] != "session_unknown" {
			t.Errorf("%s error = %#v", tool.Name, object["error"])
		}
		retry := object["retry"].(map[string]any)
		if retry["class"] != string(retryNever) {
			t.Errorf("%s retry = %#v", tool.Name, retry)
		}
	}
}

// FS-17 §6: malformed arguments rejected by the pinned SDK never reach an
// Chuck handler and therefore retain the SDK's plain-text error boundary.
func TestSDKArgumentRejectionIsOutsideResultContract(t *testing.T) {
	srv := New(newStore(t), nil)
	cs := connect(t, srv, "unknown-token")
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "check_messages", Arguments: map[string]any{"limit": "many"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || res.StructuredContent != nil {
		t.Fatalf("SDK argument refusal = %+v", res)
	}
}

func assertResultChannels(t *testing.T, result *mcp.CallToolResult, err error, want map[string]any, isError bool) {
	t.Helper()
	if err != nil {
		t.Fatalf("result helper: %v", err)
	}
	if result.IsError != isError {
		t.Fatalf("IsError = %v, want %v", result.IsError, isError)
	}
	assertWireChannelsEqual(t, "helper", result)
	got := result.StructuredContent.(map[string]any)
	wantJSON, _ := json.Marshal(want)
	var normalized map[string]any
	_ = json.Unmarshal(wantJSON, &normalized)
	if !reflect.DeepEqual(got, normalized) {
		t.Fatalf("structuredContent = %#v, want %#v", got, normalized)
	}
}

func assertWireChannelsEqual(t *testing.T, name string, result *mcp.CallToolResult) {
	t.Helper()
	if len(result.Content) != 1 {
		t.Fatalf("%s content count = %d", name, len(result.Content))
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("%s content type = %T", name, result.Content[0])
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(text.Text), &decoded); err != nil {
		t.Fatalf("%s text JSON: %v", name, err)
	}
	if !reflect.DeepEqual(decoded, result.StructuredContent) {
		t.Fatalf("%s channels differ: text=%#v structured=%#v", name, decoded, result.StructuredContent)
	}
}
