package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestThinkTankAgentSupervisionTools(t *testing.T) {
	srv, ts := wakeTestServer(t)
	a := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	b := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	outside := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	srv.messaging.RegisterSession("member-control", a, srv.registry.Generation(a))
	srv.messaging.RegisterSession("outside-control", outside, srv.registry.Generation(outside))
	member := connectContextMCP(t, ts, "member-control")
	supervisor := connectContextMCP(t, ts, "outside-control")
	room := createTestRoom(t, srv, []string{a, b}, 2)

	message := map[string]any{"room_id": room, "request_id": "input", "body": "Compare the queues"}
	if out, failed := callContextTool(t, member, "send_think_tank_message", message); !failed || out["error"] != "room_forbidden" ||
		out["retry"].(map[string]any)["class"] != "never" {
		t.Fatalf("member input = %v", out)
	}
	first, failed := callContextTool(t, supervisor, "send_think_tank_message", message)
	if failed {
		t.Fatalf("message = %v", first)
	}
	if out, failed := callContextTool(t, supervisor, "send_think_tank_message", message); failed || out["input_id"] != first["input_id"] {
		t.Fatalf("message replay = %v", out)
	}
	entries, err := srv.stateStore.ListThinkTankEntries(room, 0, 10)
	if err != nil || len(entries) != 1 || entries[0].Actor == nil || entries[0].Actor.ID != outside {
		t.Fatalf("published input = %+v, %v", entries, err)
	}
	seq := entries[0].Seq
	d, err := srv.stateStore.ReadThinkTank(room)
	if err != nil {
		t.Fatal(err)
	}
	control := map[string]any{"room_id": room, "request_id": "control", "action": "increase",
		"expected_revision": d.Room.Revision, "agent_id": a, "expected_limit": 2, "limit": 3}
	if out, failed := callContextTool(t, member, "control_think_tank", control); !failed || out["error"] != "room_command_conflict" {
		t.Fatalf("self increase = %v", out)
	}
	raised, failed := callContextTool(t, supervisor, "control_think_tank", control)
	if failed {
		t.Fatalf("increase = %v", raised)
	}
	if out, failed := callContextTool(t, supervisor, "control_think_tank", control); failed || out["applied_revision"] != raised["applied_revision"] {
		t.Fatalf("control replay = %v", out)
	}
	if _, err := srv.stateStore.PauseThinkTank(room); err != nil {
		t.Fatal(err)
	}
	stale := map[string]any{"room_id": room, "request_id": "stale", "action": "end", "expected_revision": d.Room.Revision}
	if out, failed := callContextTool(t, supervisor, "control_think_tank", stale); !failed || out["error"] != "validation_failed" ||
		out["field"] != "expected_revision" || out["retry"].(map[string]any)["class"] != "after_change" {
		t.Fatalf("stale control = %v", out)
	}
	d, err = srv.stateStore.ReadThinkTank(room)
	if err != nil || len(d.Controls) != 2 || d.Controls[0].Actor.Kind != state.ThinkTankActorHuman ||
		d.Controls[1].Actor.ID != outside || d.Members[0].Cap != 3 {
		t.Fatalf("retained controls = %+v, %v", d.Controls, err)
	}
	limit := map[string]any{"room_id": room, "request_id": "stale-limit", "action": "increase",
		"expected_revision": d.Room.Revision, "agent_id": a, "expected_limit": 2, "limit": 4}
	if out, failed := callContextTool(t, supervisor, "control_think_tank", limit); !failed || out["error"] != "validation_failed" ||
		out["field"] != "expected_limit" || out["retry"].(map[string]any)["class"] != "after_change" ||
		!strings.Contains(out["message"].(string), "Inspect the room") {
		t.Fatalf("stale limit = %v", out)
	}
	limit["request_id"] = control["request_id"]
	if out, failed := callContextTool(t, supervisor, "control_think_tank", limit); !failed || out["error"] != "room_command_conflict" ||
		out["retry"].(map[string]any)["class"] != "never" {
		t.Fatalf("changed limit replay = %v", out)
	}
	entries, err = srv.stateStore.ListThinkTankEntries(room, 0, 10)
	if err != nil || len(entries) != 1 {
		t.Fatalf("controls changed discussion sequence: %+v, %v", entries, err)
	}
	annotation := map[string]any{"room_id": room, "request_id": "annotation",
		"annotations": []map[string]any{{"anchor": "entry", "seq": seq, "excerpt": "queues", "instruction": "Compare failure recovery."}}}
	for _, target := range []map[string]any{
		{"kind": "room"}, {"kind": "agent", "agent_id": outside},
		{"kind": "new", "new": map[string]any{"backend": "claude", "role": "impl"}},
	} {
		annotation["target"] = target
		if out, failed := callContextTool(t, member, "annotate_think_tank", annotation); !failed || out["error"] != "room_forbidden" {
			t.Fatalf("member annotation to %s = %v", target["kind"], out)
		}
	}
	end := map[string]any{"room_id": room, "request_id": "end", "action": "end", "expected_revision": d.Room.Revision}
	if out, failed := callContextTool(t, supervisor, "control_think_tank", end); failed {
		t.Fatalf("end = %v", out)
	}
	fresh, failed := callContextTool(t, member, "annotate_think_tank", annotation)
	if failed || fresh["input_id"] == nil {
		t.Fatalf("fresh target = %v", fresh)
	}
	target := fresh["target"].(map[string]any)["agent_id"].(string)
	if out, failed := callContextTool(t, member, "annotate_think_tank", annotation); failed || out["input_id"] != fresh["input_id"] ||
		out["target"].(map[string]any)["agent_id"] != target {
		t.Fatalf("fresh target replay = %v", out)
	}
	var count int
	if err := srv.stateStore.DB().QueryRow(`SELECT COUNT(*) FROM messages WHERE to_agent = ? AND from_agent = ?`, target, a).Scan(&count); err != nil || count != 1 {
		t.Fatalf("fresh target mail = %d, %v", count, err)
	}
	wire := doJSON(t, srv.routes(), http.MethodGet, "/api/think-tanks/"+room+"/entries", "")
	if wire.Code != http.StatusOK || !strings.Contains(wire.Body.String(), "Compare failure recovery.") ||
		!strings.Contains(wire.Body.String(), `"kind":"agent","id":"`+a+`"`) {
		t.Fatalf("desktop entries = %d %s", wire.Code, wire.Body.String())
	}
	d, err = srv.stateStore.ReadThinkTank(room)
	if err != nil {
		t.Fatal(err)
	}
	remove := map[string]any{"room_id": room, "request_id": "delete", "action": "delete", "expected_revision": d.Room.Revision}
	if out, failed := callContextTool(t, supervisor, "control_think_tank", remove); !failed || out["error"] != "validation" {
		t.Fatalf("unacknowledged delete = %v", out)
	}
	remove["confirm_room_id"] = room
	if out, failed := callContextTool(t, supervisor, "control_think_tank", remove); failed || out["deleted"] != true {
		t.Fatalf("acknowledged delete = %v", out)
	}
	if out, failed := callContextTool(t, supervisor, "control_think_tank", remove); !failed || out["error"] != "room_not_found" {
		t.Fatalf("delete replay after removal = %v", out)
	}
	if _, err := srv.stateStore.ReadAgent(target); err != nil {
		t.Fatalf("room deletion removed recipient: %v", err)
	}
}

func TestThinkTankAgentJudgeRepairKeepsBrief(t *testing.T) {
	srv, ts := wakeTestServer(t)
	a := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	b := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	srv.messaging.RegisterSession("judge-repair", a, srv.registry.Generation(a))
	client := connectContextMCP(t, ts, "judge-repair")
	d, _, err := srv.stateStore.CommitThinkTankCreate(state.ThinkTankCreate{
		CommandID: "judge-repair", OriginProject: "tmpproj", Goal: "Compare queues",
		Members:     []state.ThinkTankMember{{AgentID: a, Cap: 2}, {AgentID: b, Cap: 2}},
		JudgeConfig: `{"project":"tmpproj","role":"impl","backend":"claude"}`, JudgeInstructions: "Retain objections.",
	})
	if err != nil {
		t.Fatal(err)
	}
	room := d.Room.RoomID
	if _, err := srv.stateStore.EndThinkTank(room); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.ReserveThinkTankJudge(room, "failed-judge", "Previous", "tmpproj", "judge-generation"); err != nil {
		t.Fatal(err)
	}
	failed, err := srv.stateStore.MarkThinkTankJudgeLaunched(room, "", "fixture failure", "judge-generation")
	if err != nil {
		t.Fatal(err)
	}
	request := map[string]any{"room_id": room, "request_id": "repair", "expected_revision": failed.Room.Revision,
		"action": "retry", "target": "judge", "judge": map[string]any{"role": "impl", "backend": "claude", "name": "Replacement", "effort": ""}}
	first, refused := callContextTool(t, client, "control_think_tank", request)
	if refused {
		t.Fatalf("judge repair = %v", first)
	}
	after, err := srv.stateStore.ReadThinkTank(room)
	if err != nil || after.Room.Phase != state.ThinkTankPhaseEnded || after.Room.JudgeStatus != state.ThinkTankJudgeReady ||
		after.Room.JudgeInstructions != "Retain objections." || after.Room.JudgeBriefActor == nil ||
		after.Room.JudgeBriefActor.Kind != state.ThinkTankActorHuman || !strings.Contains(after.Room.JudgeConfig, `"room_explicit_effort":""`) {
		t.Fatalf("repaired judge = %+v, %v", after.Room, err)
	}
	if out, refused := callContextTool(t, client, "control_think_tank", request); refused || out["applied_revision"] != first["applied_revision"] {
		t.Fatalf("judge replay = %v", out)
	}
}
