package server

import (
	"testing"

	"github.com/AsaphNoam/Chuck/internal/state"
)

// TS-14.R36: a request ID belongs to the caller and operation, not to a room.
// Changing only the room is changed input and has no second effect.
func TestThinkTankAgentRequestCannotMoveToAnotherRoom(t *testing.T) {
	srv, ts := wakeTestServer(t)
	a := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	b := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	outside := launchAndWaitIdle(t, ts, "impl", "tmpproj")
	srv.messaging.RegisterSession("outside-control", outside, srv.registry.Generation(outside))
	supervisor := connectContextMCP(t, ts, "outside-control")
	var rooms []string
	for _, id := range []string{"c1", "c2"} {
		d, _, err := srv.stateStore.CommitThinkTankCreate(state.ThinkTankCreate{CommandID: id, Goal: "Choose a queue", OriginProject: "tmpproj",
			Members: []state.ThinkTankMember{{AgentID: a, Cap: 2}, {AgentID: b, Cap: 2}}})
		if err != nil {
			t.Fatal(err)
		}
		rooms = append(rooms, d.Room.RoomID)
	}
	revision := func(room string) int64 {
		t.Helper()
		d, err := srv.stateStore.ReadThinkTank(room)
		if err != nil {
			t.Fatal(err)
		}
		return d.Room.Revision
	}
	untouched := revision(rooms[1])
	for _, tool := range []string{"send_think_tank_message", "annotate_think_tank", "control_think_tank"} {
		request := map[string]any{"room_id": rooms[0], "request_id": "same"}
		switch tool {
		case "send_think_tank_message":
			request["body"] = "Compare the queues"
		case "annotate_think_tank":
			request["annotations"] = []map[string]any{{"anchor": "entry", "seq": 1, "excerpt": "queues", "instruction": "Compare failure recovery."}}
			request["target"] = map[string]any{"kind": "new", "new": map[string]any{"backend": "claude", "role": "impl"}}
		case "control_think_tank":
			request["action"] = "end"
			request["expected_revision"] = revision(rooms[0])
		}
		if out, failed := callContextTool(t, supervisor, tool, request); failed {
			t.Fatalf("%s = %v", tool, out)
		}
		if out, failed := callContextTool(t, supervisor, tool, request); failed {
			t.Fatalf("%s exact replay = %v", tool, out)
		}
		request["room_id"] = rooms[1]
		if tool == "control_think_tank" {
			request["expected_revision"] = untouched
		}
		out, failed := callContextTool(t, supervisor, tool, request)
		if !failed || out["error"] != "room_command_conflict" || out["retry"].(map[string]any)["class"] != "never" {
			t.Errorf("%s in another room = %v", tool, out)
		}
	}
	if got := revision(rooms[1]); got != untouched {
		t.Errorf("second room moved from revision %d to %d", untouched, got)
	}
	var recipients int
	if err := srv.stateStore.DB().QueryRow(`SELECT COUNT(*) FROM messages WHERE from_agent = ?`, outside).Scan(&recipients); err != nil || recipients != 1 {
		t.Errorf("annotation recipients = %d, %v", recipients, err)
	}
}

// TS-14.R39, INV §18: a refused release keeps the claim stored as active. The
// caller sees that delivery is pending, a later pass frees the claim, and an
// exact retry delivers once to the original recipient.
func TestRefusedAnnotationReleaseRecovers(t *testing.T) {
	for _, pass := range []string{"room sweep", "exact retry"} {
		t.Run(pass, func(t *testing.T) {
			srv, ts := wakeTestServer(t)
			a := launchAndWaitIdle(t, ts, "impl", "tmpproj")
			b := launchAndWaitIdle(t, ts, "impl", "tmpproj")
			srv.messaging.RegisterSession("member-control", a, srv.registry.Generation(a))
			member := connectContextMCP(t, ts, "member-control")
			room := createTestRoom(t, srv, []string{a, b}, 2)
			if _, _, err := srv.stateStore.AddThinkTankInput(room, "input", state.ThinkTankEntryUser, "Compare the queues", ""); err != nil {
				t.Fatal(err)
			}
			if _, err := srv.stateStore.EndThinkTank(room); err != nil {
				t.Fatal(err)
			}
			request := map[string]any{"room_id": room, "request_id": "annotation",
				"annotations": []map[string]any{{"anchor": "entry", "seq": 1, "excerpt": "queues", "instruction": "Compare failure recovery."}},
				"target":      map[string]any{"kind": "new", "new": map[string]any{"backend": "claude", "role": "impl"}}}
			restore := refuseWrites(t, srv, "think_tank_annotation_launches", "active", "NEW.active=0")
			target := ""
			// The launch call and a retry during the outage tell the same truth.
			for range 2 {
				out, failed := callContextTool(t, member, "annotate_think_tank", request)
				if failed {
					t.Fatalf("annotation = %v", out)
				}
				got := out["target"].(map[string]any)
				if got["active"] != false || got["state"] != "delivery_pending" || (target != "" && got["agent_id"] != target) {
					t.Fatalf("target during outage = %v", got)
				}
				target = got["agent_id"].(string)
			}
			srv.retryAnnotationReleases()
			stored, err := srv.stateStore.ReadThinkTank(room)
			if err != nil || !stored.AnnotationActive {
				t.Fatalf("refused release changed the stored claim: %+v, %v", stored.AnnotationLaunches, err)
			}
			if wire := srv.thinkTankDetailWire(stored); wire.Deletable || wire.AnnotationTargets[0].Active || wire.AnnotationTargets[0].State != "delivery_pending" {
				t.Fatalf("inspected target during outage = %+v", wire.AnnotationTargets)
			}
			if err := srv.stateStore.DeleteThinkTank(room); err == nil {
				t.Fatal("room deleted while its stored claim was active")
			}
			restore()
			if pass == "room sweep" {
				srv.progressThinkTanks(t.Context())
				if d, err := srv.stateStore.ReadThinkTank(room); err != nil || d.AnnotationActive || d.AnnotationLaunches[0].State != "confirmed" {
					t.Fatalf("swept claim = %+v, %v", d.AnnotationLaunches, err)
				}
			}
			for range 2 {
				out, failed := callContextTool(t, member, "annotate_think_tank", request)
				if failed || out["input_id"] == nil || out["target"].(map[string]any)["agent_id"] != target {
					t.Fatalf("delivery retry = %v", out)
				}
			}
			var mail int
			if err := srv.stateStore.DB().QueryRow(`SELECT COUNT(*) FROM messages WHERE to_agent = ? AND from_agent = ?`, target, a).Scan(&mail); err != nil || mail != 1 {
				t.Fatalf("mail = %d, %v", mail, err)
			}
			if err := srv.stateStore.DeleteThinkTank(room); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// An owed release must not end a delivery that claimed the recipient later.
func TestLaterAnnotationClaimCancelsOwedRelease(t *testing.T) {
	srv := testServer(t, true)
	room := createTestRoom(t, srv, []string{"a", "b"}, 2)
	if _, err := srv.stateStore.EndThinkTank(room); err != nil {
		t.Fatal(err)
	}
	command := state.ThinkTankAgentCommand{RoomID: room, RequestID: "note", Operation: "annotation", Intent: []byte("note"),
		Actor: state.ThinkTankActor{Kind: state.ThinkTankActorAgent, ID: "a", Name: "Member"}}
	launch, owned, err := srv.claimAnnotationLaunch(command, "g1")
	if err != nil || !owned {
		t.Fatalf("claim = %t, %v", owned, err)
	}
	// The release committed, but its caller saw an error and still owes it.
	execSQL(t, srv, `UPDATE think_tank_annotation_launches SET active = 0, state = 'confirmed'`)
	srv.annotationReleases.owe(command, launch)
	if _, owned, err := srv.claimAnnotationLaunch(command, "g2"); err != nil || !owned {
		t.Fatalf("retry claim = %t, %v", owned, err)
	}
	srv.retryAnnotationReleases()
	if d, err := srv.stateStore.ReadThinkTank(room); err != nil || !d.AnnotationActive {
		t.Fatalf("owed release ended a live delivery: %+v, %v", d.AnnotationLaunches, err)
	}
}
