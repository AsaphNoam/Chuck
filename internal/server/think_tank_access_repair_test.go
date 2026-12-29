package server

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestThinkTankTemplateEffortPresenceOverMCP(t *testing.T) {
	srv, ts := wakeTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	srv.messaging.RegisterSession("author", id, srv.registry.Generation(id))
	cs := connectContextMCP(t, ts, "author")
	catalog, err := srv.configStore.ReadBackends()
	if err != nil {
		t.Fatal(err)
	}
	be := catalog.Backends["claude"]
	model := be.Models[be.DefaultModel]
	model.Efforts, model.DefaultEffort = []string{"high"}, "high"
	be.Models[be.DefaultModel] = model
	if err := srv.configStore.WriteBackends(catalog); err != nil {
		t.Fatal(err)
	}
	for _, slot := range []string{"participant", "judge"} {
		t.Run(slot, func(t *testing.T) {
			participant := map[string]any{"role": "impl", "backend": "claude"}
			judge := map[string]any{"role": "impl", "backend": "claude"}
			changed := participant
			if slot == "judge" {
				changed = judge
			}
			save := map[string]any{"request_id": "save-" + slot, "name": slot, "setup": map[string]any{
				"participants": []map[string]any{{"limit": 1, "new": participant}, {"limit": 1, "new": map[string]any{"role": "impl", "backend": "claude"}}},
				"judge":        judge,
			}}
			saved, failed := callContextTool(t, cs, "save_think_tank_template", save)
			if failed {
				t.Fatalf("omitted effort save = %v", saved)
			}
			if out, failed := callContextTool(t, cs, "save_think_tank_template", save); failed || out["template_id"] != saved["template_id"] {
				t.Fatalf("exact replay = %v", out)
			}
			changed["effort"] = ""
			if out, failed := callContextTool(t, cs, "save_think_tank_template", save); !failed || out["error"] != "room_command_conflict" {
				t.Errorf("omitted versus explicit empty replay = %v", out)
			}
			create := map[string]any{"request_id": "omitted-" + slot, "origin_project": "tmpproj", "goal": "Decide",
				"template_id": saved["template_id"]}
			created, failed := callContextTool(t, cs, "create_think_tank", create)
			if failed {
				t.Fatalf("create from template with omitted effort = %v", created)
			}
			assertRoomEffort(t, srv, created["room_id"].(string), slot, false, "high")

			save["request_id"] = "explicit-" + slot
			explicit, failed := callContextTool(t, cs, "save_think_tank_template", save)
			if failed {
				t.Fatalf("explicit empty effort save = %v", explicit)
			}
			if out, failed := callContextTool(t, cs, "save_think_tank_template", save); failed || out["template_id"] != explicit["template_id"] {
				t.Fatalf("exact explicit replay = %v", out)
			}
			create["request_id"], create["template_id"] = "create-explicit-"+slot, explicit["template_id"]
			created, failed = callContextTool(t, cs, "create_think_tank", create)
			if failed {
				t.Fatalf("create from explicit empty template = %v", created)
			}
			assertRoomEffort(t, srv, created["room_id"].(string), slot, true, "")

			captured, failed := callContextTool(t, cs, "save_think_tank_template", map[string]any{
				"request_id": "capture-" + slot, "name": "Captured " + slot, "room_id": created["room_id"],
			})
			if failed {
				t.Fatalf("capture room = %v", captured)
			}
			create["request_id"], create["template_id"] = "create-captured-"+slot, captured["template_id"]
			created, failed = callContextTool(t, cs, "create_think_tank", create)
			if failed {
				t.Fatalf("create captured room = %v", created)
			}
			assertRoomEffort(t, srv, created["room_id"].(string), slot, true, "")
		})
	}
}

func assertRoomEffort(t *testing.T, srv *Server, roomID, slot string, explicit bool, effective string) {
	t.Helper()
	room, err := srv.stateStore.ReadThinkTank(roomID)
	if err != nil {
		t.Fatal(err)
	}
	raw := room.Room.JudgeConfig
	if slot == "participant" {
		raw = room.Members[0].SetupConfig
	}
	var req launchRequest
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		t.Fatal(err)
	}
	if (req.RoomExplicitEffort != nil) != explicit {
		t.Errorf("stored effort presence = %s, expected explicit=%v", raw, explicit)
	}
	_, agent, ae := srv.composeLaunch(t.Context(), req)
	if ae != nil || agent.Effort != effective {
		t.Errorf("launch applied %q, want %q (%v)", agent.Effort, effective, ae)
	}
}

func TestThinkTankSetupRefusalUsesRoomRecoveryVocabulary(t *testing.T) {
	srv, ts := wakeTestServer(t)
	id := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	srv.messaging.RegisterSession("caller", id, srv.registry.Generation(id))
	cs := connectContextMCP(t, ts, "caller")
	if err := srv.stateStore.WriteAgent(state.Agent{AgentID: "archived-chat", Name: "Archived", Project: "tmpproj",
		Interface: "chat", Archived: true}); err != nil {
		t.Fatal(err)
	}
	good := map[string]any{"role": "impl", "backend": "claude"}
	for _, row := range []map[string]any{
		{"limit": 1, "new": map[string]any{"role": "impl", "backend": "claude", "project": "gone"}},
		{"limit": 1, "new": map[string]any{"role": "impl", "backend": "claude", "name": strings.Repeat("x", 300)}},
		{"limit": 1, "agent_id": "gone"},
		{"limit": 1, "agent_id": "archived-chat"},
	} {
		out, failed := callContextTool(t, cs, "create_think_tank", map[string]any{
			"request_id": "unavailable-row", "origin_project": "tmpproj", "goal": "Decide",
			"setup": map[string]any{"participants": []map[string]any{{"limit": 1, "new": good}, row}},
		})
		if !failed || out["error"] != "validation_failed" || out["retry"].(map[string]any)["class"] != "after_change" ||
			!strings.Contains(out["message"].(string), "participant 2") || !strings.Contains(out["message"].(string), "list_think_tank_options") {
			t.Errorf("unavailable row %v = %v", row, out)
		}
	}
	out, failed := callContextTool(t, cs, "save_think_tank_template", map[string]any{"request_id": "unavailable-source", "name": "Save",
		"setup": map[string]any{"participants": []map[string]any{{"limit": 1, "new": good}, {"limit": 1, "agent_id": "gone"}}}})
	if !failed || out["error"] != "validation_failed" || out["retry"].(map[string]any)["class"] != "after_change" ||
		!strings.Contains(out["message"].(string), "participant 2") || !strings.Contains(out["message"].(string), "list_think_tank_options") {
		t.Errorf("unavailable template source = %v", out)
	}
	newChat := map[string]any{"role": "impl", "backend": "claude", "model": "unavailable-model"}
	in := map[string]any{
		"request_id": "restore", "origin_project": "tmpproj", "goal": "Decide", "setup": map[string]any{
			"participants": []map[string]any{{"limit": 1, "new": newChat}, {"limit": 1, "new": newChat}},
		},
	}
	out, failed = callContextTool(t, cs, "create_think_tank", in)
	if !failed || out["error"] != "validation_failed" || out["retry"].(map[string]any)["class"] != "after_change" ||
		!strings.Contains(out["message"].(string), "participant 1") || !strings.Contains(out["message"].(string), "list_think_tank_options") {
		t.Errorf("unavailable choice = %v", out)
	}
	delete(newChat, "model")
	out, failed = callContextTool(t, cs, "create_think_tank", in)
	if failed {
		t.Fatalf("corrected request = %v", out)
	}
	roomID := out["room_id"].(string)
	if _, err := srv.stateStore.PauseThinkTank(roomID); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.DeleteThinkTank(roomID); err != nil {
		t.Fatal(err)
	}
	out, failed = callContextTool(t, cs, "create_think_tank", in)
	if !failed || out["error"] != "room_not_found" || out["retry"].(map[string]any)["class"] != "never" {
		t.Errorf("deleted creation = %v", out)
	}
	if _, err := srv.stateStore.ReadThinkTank(roomID); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("deleted room = %v", err)
	}
}

func TestThinkTankInstalledGuidanceMatchesAgentAuthoredRoomInspection(t *testing.T) {
	srv, ts := wakeTestServer(t)
	if err := srv.configStore.WriteProject("other", config.Project{Title: "Other", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	judge := launchAndWaitIdle(t, ts, "impl", "other")
	srv.messaging.Register("spectator", "nonmember")
	cs := connectContextMCP(t, ts, "spectator")
	creator := state.ThinkTankActor{Kind: "agent", ID: "creator", Name: "Creator"}
	setup := `{"project":"other","role":"impl","backend":"claude","model":"planned","env":{"private":"must not leak"}}`
	room, _, err := srv.stateStore.CommitThinkTankCreate(state.ThinkTankCreate{CommandID: "inspect", Actor: creator, CallerIntent: []byte("setup"),
		Goal: "Decide", OriginProject: "tmpproj", JudgeConfig: setup, JudgeInstructions: "Private judge brief",
		Members: []state.ThinkTankMember{{Cap: 1, SetupConfig: setup, Instructions: "Participant brief"}, {Cap: 1, SetupConfig: setup}}})
	if err != nil {
		t.Fatal(err)
	}
	id := room.Room.RoomID
	inspect := func() (map[string]any, map[string]any) {
		t.Helper()
		out, failed := callContextTool(t, cs, "inspect_think_tank", map[string]any{"room_id": id})
		raw, _ := json.Marshal(out)
		if failed || strings.Contains(string(raw), "must not leak") || !strings.Contains(string(raw), "Participant brief") ||
			!strings.Contains(string(raw), "Private judge brief") || !strings.Contains(string(raw), "Creator") {
			t.Fatalf("nonmember inspection = %s", raw)
		}
		var member, judgeInfo map[string]any
		for _, raw := range out["items"].([]any) {
			item := raw.(map[string]any)
			if item["kind"] == "judge" {
				judgeInfo = item["value"].(map[string]any)
			}
			if item["kind"] == "member" && member == nil {
				member = item["value"].(map[string]any)
			}
		}
		return member, judgeInfo
	}
	assertRequestedOnly := func(label string, slot map[string]any) {
		t.Helper()
		requested, ok := slot["requested_launch"].(map[string]any)
		if !ok || requested["project"] != "other" || requested["model"] != "planned" || slot["confirmed_launch"] != nil {
			t.Errorf("%s confused requested and confirmed settings: %v", label, slot)
		}
	}
	member, judgeInfo := inspect()
	assertRequestedOnly("pending participant", member)
	assertRequestedOnly("pending judge", judgeInfo)
	if _, err := srv.stateStore.MarkThinkTankMemberSetup(id, room.Members[0].AgentID, "", "launch failed"); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.EndThinkTank(id); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.ReserveThinkTankJudge(id, "failed-judge", "Judge", "other"); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.MarkThinkTankJudgeLaunched(id, "Judge", "launch failed"); err != nil {
		t.Fatal(err)
	}
	member, judgeInfo = inspect()
	assertRequestedOnly("failed participant", member)
	assertRequestedOnly("failed judge", judgeInfo)
	if _, err := srv.stateStore.RetryThinkTankJudge(id, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.ReserveThinkTankJudge(id, judge, "Judge", "other"); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.stateStore.MarkThinkTankJudgeLaunched(id, "Judge", ""); err != nil {
		t.Fatal(err)
	}
	_, judgeInfo = inspect()
	if confirmed, ok := judgeInfo["confirmed_launch"].(map[string]any); !ok || confirmed["project"] != "other" || confirmed["model"] == "planned" {
		t.Errorf("launched judge has no confirmed settings: %v", judgeInfo)
	}
	// Force a store error on the confirmed-session read while keeping the room
	// readable. The requested settings must not stand in for that confirmation.
	if _, err := srv.stateStore.DB().Exec(`ALTER TABLE sessions RENAME TO inaccessible_sessions`); err != nil {
		t.Fatal(err)
	}
	_, judgeInfo = inspect()
	assertRequestedOnly("judge whose confirmed snapshot failed to load", judgeInfo)
	if judgeInfo["launch_read_error"] == nil {
		t.Errorf("confirmed setting read failure was hidden: %v", judgeInfo)
	}
	if _, err := srv.stateStore.DB().Exec(`ALTER TABLE inaccessible_sessions RENAME TO sessions`); err != nil {
		t.Fatal(err)
	}
}
