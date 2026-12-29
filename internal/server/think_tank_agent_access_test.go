package server

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/messaging"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestThinkTankAgentToolsCreateAndSave(t *testing.T) {
	srv, ts := wakeTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	srv.messaging.RegisterSession("current", id, srv.registry.Generation(id))
	srv.messaging.RegisterSession("stale", id, "old-generation")
	cs, stale := connectContextMCP(t, ts, "current"), connectContextMCP(t, ts, "stale")
	if err := srv.configStore.WriteProject("other", config.Project{Title: "Other", Cwd: t.TempDir(), ContextPrompt: "private project prompt"}); err != nil {
		t.Fatal(err)
	}
	options, failed := callContextTool(t, cs, "list_think_tank_options", nil)
	encoded, _ := json.Marshal(options)
	if failed || !strings.Contains(string(encoded), id) || !strings.Contains(string(encoded), "Other") ||
		strings.Contains(string(encoded), "private project prompt") || strings.Contains(string(encoded), "system_prompt") {
		t.Fatalf("options = %s", encoded)
	}
	settings := map[string]any{"role": "impl", "backend": "claude"}
	save := map[string]any{"request_id": "save", "name": "Shared basis", "setup": map[string]any{
		"participants": []map[string]any{
			{"limit": 1, "new": settings, "instructions": "First brief"},
			{"limit": 2, "new": settings, "instructions": "Second brief"},
		},
		"judge": settings, "judge_instructions": "Preserve objections.",
	}}
	if out, failed := callContextTool(t, stale, "save_think_tank_template", save); !failed || out["error"] != "session_unknown" {
		t.Fatalf("stale write = %v", out)
	}
	saved, failed := callContextTool(t, cs, "save_think_tank_template", save)
	if failed {
		t.Fatalf("save = %v", saved)
	}
	templateID := saved["template_id"].(string)
	if out, failed := callContextTool(t, cs, "list_think_tank_templates", nil); failed ||
		out["templates"].([]any)[0].(map[string]any)["id"] != templateID {
		t.Fatalf("templates = %v", out)
	}
	if out, failed := callContextTool(t, cs, "get_think_tank_template", map[string]any{"template_id": templateID}); failed ||
		len(out["items"].([]any)) != 3 {
		t.Fatalf("template = %v", out)
	}

	files := []map[string]any{{"name": "goal.txt", "base64": base64.StdEncoding.EncodeToString([]byte("exact goal file"))}}
	create := map[string]any{"request_id": "create", "origin_project": "other", "title": "Compare options", "goal": "Choose",
		"template_id": templateID, "files": files}
	if out, failed := callContextTool(t, stale, "create_think_tank", create); !failed || out["error"] != "session_unknown" {
		t.Fatalf("stale create = %v", out)
	}
	bad := map[string]any{"request_id": "create", "origin_project": "other", "goal": "Choose", "template_id": templateID,
		"files": append(append([]map[string]any{}, files...), map[string]any{"name": "../refused", "base64": "YQ=="})}
	if out, failed := callContextTool(t, cs, "create_think_tank", bad); !failed || out["error"] != "validation" {
		t.Fatalf("bad file create = %v", out)
	}
	created, failed := callContextTool(t, cs, "create_think_tank", create)
	if failed {
		t.Fatalf("create = %v", created)
	}
	room := created["room_id"].(string)
	d, err := srv.stateStore.ReadThinkTank(room)
	if err != nil || d.Room.Actor.ID != id || len(d.Members) != 2 || d.Members[1].Project != "other" ||
		d.Members[1].BriefActor == nil || d.Members[1].BriefActor.ID != id || d.Members[1].Cap != 2 ||
		len(d.Room.Attachments) != 1 || d.Room.JudgeBriefActor == nil || d.Room.JudgeBriefActor.ID != id {
		t.Fatalf("committed setup = %+v, %v", d, err)
	}
	attachmentPath, err := srv.stateStore.ThinkTankAttachmentPath(d.Room, d.Room.Attachments[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(attachmentPath); err != nil || string(body) != "exact goal file" {
		t.Fatalf("goal file = %q, %v", body, err)
	}
	p, err := srv.configStore.ReadProject("other")
	if err != nil {
		t.Fatal(err)
	}
	p.Archived = true
	if err := srv.configStore.WriteProject("other", p); err != nil {
		t.Fatal(err)
	}
	if out, failed := callContextTool(t, cs, "create_think_tank", create); failed || out["room_id"] != room {
		t.Fatalf("replay after source archive = %v", out)
	}
	create["goal"] = "Changed goal"
	if out, failed := callContextTool(t, cs, "create_think_tank", create); !failed || out["error"] != "room_command_conflict" ||
		out["retry"].(map[string]any)["class"] != "never" {
		t.Fatalf("changed replay = %v", out)
	}
	if rooms, err := srv.stateStore.ListThinkTanks("other", "", 10); err != nil || len(rooms) != 1 {
		t.Fatalf("room count = %d, %v", len(rooms), err)
	}
}

func TestThinkTankInspectionHonorsOpeningBarrierAndPagesExactSynthesis(t *testing.T) {
	srv, ts := wakeTestServer(t)
	srv.messaging.Register("spectator", "a_reader")
	srv.messaging.Register("other-reader", "a_other")
	cs, another := connectContextMCP(t, ts, "spectator"), connectContextMCP(t, ts, "other-reader")
	room, _, err := srv.stateStore.CommitThinkTankCreate(state.ThinkTankCreate{CommandID: "blind", Goal: "Decide",
		OriginProject: "tmpproj", Openings: true, JudgeConfig: `{"backend":"claude","env":{"private":"must not leak"}}`,
		Members: []state.ThinkTankMember{{AgentID: "a", Cap: 1}, {AgentID: "b", Cap: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	roomID := room.Room.RoomID
	turn, err := srv.stateStore.BeginThinkTankAttempt(state.ThinkTankBegin{RoomID: roomID, Revision: room.Room.Revision,
		AgentID: "a", Turn: state.ThinkTankTurnOpening, Generation: "g1", TurnID: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	read, err := srv.stateStore.ReadThinkTankPage(state.ThinkTankReadRequest{CallerAgentID: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.AppendThinkTankActivity(state.ThinkTankActivity{RoomID: roomID, AttemptID: turn.AttemptID,
		AgentID: "a", Payload: `{"type":"tool_call","data":{"tool_call_id":"hidden opening"}}`}, "tool_call"); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.StageThinkTankTurn("a", turn.Token, "reply", "hidden opening", read.ReadReceipt); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.FinalizeThinkTankAttempt("a", "g1", "t1"); err != nil {
		t.Fatal(err)
	}
	in := map[string]any{"room_id": roomID}
	for _, view := range []string{"detail", "entries", "activity", "synthesis"} {
		in["view"] = view
		page, failed := callContextTool(t, cs, "inspect_think_tank", in)
		payload, _ := json.Marshal(page)
		if failed || strings.Contains(string(payload), "hidden opening") || strings.Contains(string(payload), "must not leak") ||
			strings.Contains(string(payload), "turn_token") || strings.Contains(string(payload), "read_receipt") {
			t.Fatalf("%s = %s", view, payload)
		}
		if view != "detail" && len(page["items"].([]any)) != 0 {
			t.Fatalf("%s exposed an item: %v", view, page)
		}
	}
	if out, failed := callContextTool(t, cs, "read_think_tank", map[string]any{"room_id": roomID}); !failed || out["error"] != "room_forbidden" {
		t.Fatalf("turn read gave spectator access: %v", out)
	}
	if _, err := srv.stateStore.EndThinkTank(roomID); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.WriteAgent(state.Agent{AgentID: "judge", Name: "Judge", Project: "tmpproj", Interface: "chat"}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.ReserveThinkTankJudge(roomID, "judge", "Judge", "tmpproj"); err != nil {
		t.Fatal(err)
	}
	d, err := srv.stateStore.MarkThinkTankJudgeLaunched(roomID, "Judge", "")
	if err != nil {
		t.Fatal(err)
	}
	j, err := srv.stateStore.BeginThinkTankAttempt(state.ThinkTankBegin{RoomID: roomID, Revision: d.Room.Revision,
		AgentID: "judge", Turn: state.ThinkTankTurnJudge, Generation: "gj", TurnID: "tj"})
	if err != nil {
		t.Fatal(err)
	}
	jr, err := srv.stateStore.ReadThinkTankPage(state.ThinkTankReadRequest{CallerAgentID: "judge"})
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("Unresolved 🎼 \"A\".\n", 2000)
	if _, err := srv.stateStore.StageThinkTankTurn("judge", j.Token, "reply", body, jr.ReadReceipt); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.FinalizeThinkTankAttemptAt("judge", "gj", "tj", 43); err != nil {
		t.Fatal(err)
	}
	in["view"] = "synthesis"
	var reconstructed strings.Builder
	for pageNumber := 0; ; pageNumber++ {
		if pageNumber > 20 {
			t.Fatal("pagination did not terminate")
		}
		page, failed := callContextTool(t, cs, "inspect_think_tank", in)
		wire, _ := json.Marshal(page)
		if failed || page["available"] != true || len(wire) > state.ThinkTankPageBytes || len(page["items"].([]any)) != 1 {
			t.Fatalf("synthesis page %d: size=%d failed=%v", pageNumber, len(wire), failed)
		}
		part := page["items"].([]any)[0].(map[string]any)
		reconstructed.WriteString(part["json_fragment"].(string))
		if page["complete"] == true {
			break
		}
		in["cursor"] = page["next_cursor"]
		if pageNumber == 0 {
			if out, failed := callContextTool(t, another, "inspect_think_tank", in); !failed || out["error"] != "invalid_cursor" {
				t.Fatalf("another caller reused cursor: %v", out)
			}
		}
	}
	var result struct{ Body string }
	if err := json.Unmarshal([]byte(reconstructed.String()), &result); err != nil || result.Body != body {
		t.Fatalf("bounded synthesis did not preserve the exact body: %v", err)
	}
	if _, err := srv.stateStore.PublishedThinkTankSynthesis("tt_missing"); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("missing synthesis = %v", err)
	}
}

var _ messaging.ThinkTankAccess = (*Server)(nil)
