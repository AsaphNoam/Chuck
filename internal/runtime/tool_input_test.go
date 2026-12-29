package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func openToolInputs(as *agentState) int {
	as.mu.Lock()
	defer as.mu.Unlock()
	return len(as.turn.toolInputs)
}

func toolCallFrame(id, args string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":%q,"kind":"edit","rawInput":%s}}`, id, args))
}

// TS-04.R98, INV §16: a streamed call interrupted by Cancel can end its turn
// without a result. The turn ending releases its input, so repeated canceled
// turns retain nothing.
func TestCanceledTurnsReleaseToolInput(t *testing.T) {
	c, h, _, ch := startPermAgent(t, false, "")
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := c.SendPrompt(context.Background(), h.AgentID, "run tool"); err != nil {
			t.Fatal(err)
		}
		waitForEvent(t, ch, EvPermissionRequest)
		c.mapScoped(as, activityScope{}, "tool_call", toolCallFrame(fmt.Sprintf("interrupted-%d", i), `{"new_text":"retained body"}`))
		if n := openToolInputs(as); n != 1 {
			t.Fatalf("turn %d: open inputs = %d, want the live call", i+1, n)
		}
		if _, err := c.Cancel(context.Background(), h.AgentID); err != nil {
			t.Fatal(err)
		}
		waitForEvent(t, ch, EvTurnEnd)
		waitTurnSettled(t, c, h.AgentID)
		if n := openToolInputs(as); n != 0 {
			t.Fatalf("after canceled turn %d: retained %d input bodies, want 0", i+1, n)
		}
	}
}

// A turn that failed before settling is released when the next turn starts;
// a background continuation (no owning turn) and a live child activity keep
// their calls until their result or the child ends.
func TestToolInputOwnershipRelease(t *testing.T) {
	as := &agentState{turn: currentTurn{toolNames: map[string]string{}}}
	admit := func(scope activityScope, id string) {
		for _, m := range mapSessionUpdate(toolCallFrame(id, `{"file_path":"a.go"}`)) {
			as.admitToolInput(scope, scopeMapped(scope, m))
		}
	}
	child := activityScope{ActivityID: "act_child", TurnID: "A"}
	as.setExecTurn("A")
	admit(activityScope{}, "root-a")
	admit(child, "child-a")
	as.setExecTurn("")
	admit(activityScope{}, "background")
	as.setExecTurn("B")
	as.mu.Lock()
	_, rootOpen := as.turn.toolInputs["root-a"]
	_, childOpen := as.turn.toolInputs[child.toolCallID("child-a")]
	_, bgOpen := as.turn.toolInputs["background"]
	as.releaseActivityToolInputsLocked(child.ActivityID)
	_, childAfter := as.turn.toolInputs[child.toolCallID("child-a")]
	as.mu.Unlock()
	if rootOpen || !childOpen || !bgOpen || childAfter {
		t.Fatalf("root(A) open=%v child open=%v background open=%v child after end=%v", rootOpen, childOpen, bgOpen, childAfter)
	}
	for _, m := range mapSessionUpdate(json.RawMessage(`{"sessionId":"s","update":{"sessionUpdate":"tool_call_update","toolCallId":"background","status":"completed"}}`)) {
		as.admitToolInput(activityScope{}, m)
	}
	if n := openToolInputs(as); n != 0 || as.turn.toolInputBytes != 0 {
		t.Fatalf("after background result: open=%d bytes=%d, want 0/0", n, as.turn.toolInputBytes)
	}
}

// A terminal child state releases that child's calls through the live mapper.
func TestEndedChildReleasesToolInput(t *testing.T) {
	c, h, _, _ := startPermAgent(t, false, "")
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	scope := activityScope{ActivityID: activityIDFor("child-session")}
	as.mu.Lock()
	as.children = map[string]activityScope{"child-session": scope}
	as.mu.Unlock()
	c.mapScoped(as, scope, "tool_call", toolCallFrame("c1", `{"file_path":"a.go"}`))
	if n := openToolInputs(as); n != 1 {
		t.Fatalf("open inputs = %d, want the child's call", n)
	}
	c.onSubagentUpdate(as, json.RawMessage(`{"sessionId":"s","update":{"sessionUpdate":"subagent_state_update","subagentSessionId":"child-session","state":"cancelled"}}`))
	if n := openToolInputs(as); n != 0 {
		t.Fatalf("after child stopped: open inputs = %d, want 0", n)
	}
}

// TS-04.R63, INV §16: a long-lived orchestrator keeps using native children.
// Ended children free their live slot and leave a bounded tombstone that still
// routes their late frames; live children are never forgotten to make room,
// and finished calls leave no tool name behind.
func TestEndedChildrenFreeTheirSlots(t *testing.T) {
	c, h, _, ch := startPermAgent(t, false, "")
	go func() {
		for range ch {
		}
	}()
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	c.SetActivitySink(func(ActivityNotice) {})
	as.mu.Lock()
	as.caps.Subagents = true
	root := as.sessionID
	as.mu.Unlock()
	update := func(session, body string) {
		c.onNotification(as, "session/update", json.RawMessage(fmt.Sprintf(`{"sessionId":%q,"update":%s}`, session, body)))
	}
	spawn := func(child string) {
		update(root, fmt.Sprintf(`{"sessionUpdate":"subagent_spawned","subagentSessionId":%q,"name":"worker"}`, child))
	}
	routed := func(child string) bool {
		scope, ok := as.scopeFor(child)
		return ok && scope.ActivityID == activityIDFor(child)
	}

	const live = maxChildren - 1
	for i := 0; i < live; i++ {
		spawn(fmt.Sprintf("live-%d", i))
	}
	for i := 0; i < 300; i++ {
		child := fmt.Sprintf("done-%d", i)
		spawn(child)
		if !routed(child) {
			t.Fatalf("child %d was not admitted beside %d live children", i, live)
		}
		update(child, `{"sessionUpdate":"tool_call","toolCallId":"tc","title":"grep","kind":"search","rawInput":{}}`)
		update(child, `{"sessionUpdate":"tool_call_update","toolCallId":"tc","status":"completed"}`)
		// Ending on reasoning leaves the child's span open until its end.
		update(child, `{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"thinking"}}`)
		update(root, fmt.Sprintf(`{"sessionUpdate":"subagent_state_update","subagentSessionId":%q,"state":"completed"}`, child))
	}
	if !routed("done-299") || routed("done-0") {
		t.Fatalf("tombstones: latest routed=%v oldest routed=%v, want the latest only", routed("done-299"), routed("done-0"))
	}
	for i := 0; i < live; i++ {
		if !routed(fmt.Sprintf("live-%d", i)) {
			t.Fatalf("live child %d was forgotten", i)
		}
	}
	as.mu.Lock()
	children, names, inputs, spans := len(as.children), len(as.turn.toolNames), len(as.turn.toolInputs), len(as.spanOpen)
	as.mu.Unlock()
	if children != live+maxEndedChildren || names != 0 || inputs != 0 || spans != 0 {
		t.Fatalf("children=%d names=%d inputs=%d spans=%d, want %d, 0, 0, 0", children, names, inputs, spans, live+maxEndedChildren)
	}
	// The live bound still holds once every slot is live.
	spawn("live-last")
	spawn("over")
	if !routed("live-last") || routed("over") {
		t.Fatalf("live bound: last routed=%v over routed=%v", routed("live-last"), routed("over"))
	}
}

// Active input retention is bounded by call count and bytes; the oldest call
// is forgotten first and the newest is kept even when it alone is large.
func TestOpenToolInputIsBounded(t *testing.T) {
	as := &agentState{turn: currentTurn{toolNames: map[string]string{}}}
	admit := func(id, args string) {
		for _, m := range mapSessionUpdate(toolCallFrame(id, args)) {
			as.admitToolInput(activityScope{}, m)
		}
	}
	for i := 0; i <= maxOpenToolInputs; i++ {
		admit(fmt.Sprintf("t%d", i), `{}`)
	}
	if _, ok := as.turn.toolInputs["t0"]; ok || len(as.turn.toolInputs) != maxOpenToolInputs {
		t.Fatalf("open=%d oldest retained=%v, want %d without t0", len(as.turn.toolInputs), ok, maxOpenToolInputs)
	}
	big := `{"new_text":"` + strings.Repeat("x", maxOpenToolInputBytes) + `"}`
	admit("big1", big)
	admit("big2", big)
	if len(as.turn.toolInputs) != 1 || as.turn.toolInputs["big2"] == nil {
		t.Fatalf("open=%d, want only the newest oversized call", len(as.turn.toolInputs))
	}
	if in := as.turn.toolInputs["big2"]; as.turn.toolInputBytes != len(in.title)+len(in.args) {
		t.Fatalf("bytes=%d, want only big2's %d", as.turn.toolInputBytes, len(in.title)+len(in.args))
	}
}

// TS-14.R32, INV §11/§14: an adapter that echoes Chuck's read_think_tank
// result into a completed tool_call_update must not carry the participant's
// private instructions into the transcript or the ordinary event stream. The
// echoed text has the shape Chuck's MCP tool returns (one JSON object); the
// rest of the result is kept.
func TestEchoedRoomReadOmitsParticipantInstructions(t *testing.T) {
	c, h, _, ch := startPermAgent(t, false, "")
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	read, _ := json.Marshal(map[string]any{"ok": true, "room_id": "tt_1", "goal": "Pick storage",
		"participant_instructions": "Argue for SQLite.", "read_receipt": "rr_1"})
	block, _ := json.Marshal(map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": string(read)}})
	c.mapScoped(as, activityScope{}, "tool_call", json.RawMessage(
		`{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"r1","title":"mcp__chuck__read_think_tank","rawInput":{}}}`))
	c.mapScoped(as, activityScope{}, "tool_call_update", json.RawMessage(
		`{"sessionId":"s","update":{"sessionUpdate":"tool_call_update","toolCallId":"r1","status":"completed","content":[`+string(block)+`]}}`))
	ev := waitForEvent(t, ch, EvToolResult)
	if strings.Contains(string(ev.Data), "Argue for SQLite") || strings.Contains(string(ev.Data), "participant_instructions") {
		t.Fatalf("echoed result carries instructions: %s", ev.Data)
	}
	if !strings.Contains(string(ev.Data), "rr_1") || !strings.Contains(string(ev.Data), "Pick storage") {
		t.Fatalf("echoed result lost its public fields: %s", ev.Data)
	}
}

func TestThinkTankSupervisionEchoStaysOutOfPublishedEvents(t *testing.T) {
	c, h, _, ch := startPermAgent(t, false, "")
	as, err := c.lookup(h.AgentID)
	if err != nil {
		t.Fatal(err)
	}
	scope := activityScope{}
	c.mapScoped(as, scope, "tool_call", json.RawMessage(
		`{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"r1","title":"chuck-messaging: create_think_tank","rawInput":{"goal":"PRIVATE_INPUT"}}}`))
	event := waitForEvent(t, ch, EvToolCall)
	if strings.Contains(string(event.Data), "PRIVATE_INPUT") || !strings.Contains(string(event.Data), "create_think_tank") {
		t.Fatalf("private call event = %s", event.Data)
	}
	// This adapter emits no name on the terminal update.
	c.mapScoped(as, scope, "tool_call_update", json.RawMessage(
		`{"sessionId":"s","update":{"sessionUpdate":"tool_call_update","toolCallId":"r1","status":"completed","content":[{"type":"text","text":"PRIVATE_BODY"}]}}`))
	event = waitForEvent(t, ch, EvToolResult)
	if strings.Contains(string(event.Data), "PRIVATE_BODY") {
		t.Fatalf("private result event = %s", event.Data)
	}
}
