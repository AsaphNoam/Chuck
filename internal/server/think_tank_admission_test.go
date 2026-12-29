package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/rooms"
	"github.com/AsaphNoam/Chuck/internal/state"
)

// TT-06: retained agent identity does not make a missing or unreadable project
// eligible. The room gives recovery/End guidance without a provider prompt.
func TestThinkTankMissingAndUnreadableProjectHold(t *testing.T) {
	for _, mode := range []string{"missing", "corrupt", "read error"} {
		t.Run(mode, func(t *testing.T) {
			srv, promptLog, ids, _ := thinkTankTestServer(t)
			room := createTestRoom(t, srv, strings.Split(ids, ","), 2)
			path := filepath.Join(srv.configStore.Home(), "projects", "tmpproj.json")
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if mode == "corrupt" {
				if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
					t.Fatal(err)
				}
			} else if mode == "read error" {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			srv.progressThinkTanks(context.Background())
			d, err := srv.stateStore.ReadThinkTank(room)
			if err != nil {
				t.Fatal(err)
			}
			if d.Active != nil || !strings.Contains(d.Room.Hold, "project is missing or unreadable") || promptCount(t, promptLog) != 0 {
				t.Fatalf("eligibility = %+v, prompts=%d", d, promptCount(t, promptLog))
			}
			if ended, err := srv.stateStore.EndThinkTank(room); err != nil || ended.Room.Phase != state.ThinkTankPhaseEnded {
				t.Fatalf("End = %+v %v", ended.Room, err)
			}
		})
	}
}

// TT-05: act on an opportunity selected before archive/task eligibility changed.
// Final admission must refuse it and leave both durable rows and wire untouched.
func TestThinkTankFinalAdmissionRechecksEligibility(t *testing.T) {
	for _, mode := range []string{"agent archive", "project archive", "task reservation"} {
		t.Run(mode, func(t *testing.T) {
			srv, promptLog, ids, _ := thinkTankTestServer(t)
			agents := strings.Split(ids, ",")
			room := createTestRoom(t, srv, agents, 2)
			d, _ := srv.stateStore.ReadThinkTank(room)
			next, ok := state.NextThinkTankOpportunity(d)
			if !ok || srv.rooms.Ineligible(next.AgentID) != "" {
				t.Fatal("initial opportunity ineligible")
			}
			switch mode {
			case "agent archive":
				if err := srv.stateStore.SetAgentsArchived([]string{next.AgentID}, true); err != nil {
					t.Fatal(err)
				}
			case "project archive":
				p, _ := srv.configStore.ReadProject("tmpproj")
				p.Archived = true
				if err := srv.configStore.WriteProject("tmpproj", p); err != nil {
					t.Fatal(err)
				}
			case "task reservation":
				task, err := srv.stateStore.CreateTaskWithAttachments(state.Task{TaskID: "tk_reserved", Project: "tmpproj", DisplayName: "Assigned", Instruction: "work", TargetKind: state.TargetAgent, TargetAgentID: next.AgentID, CreatedByKind: "person"}, nil, "")
				if err != nil {
					t.Fatal(err)
				}
				if _, ok, _, err := srv.stateStore.AdmitReadyTask(task.TaskID, state.TaskReservation{AgentID: next.AgentID, Generation: srv.registry.Generation(next.AgentID), AttemptID: "start", Claim: state.ClaimBorrowed}, 10); err != nil || !ok {
					t.Fatalf("reserve = %v %v", ok, err)
				}
			}
			if srv.rooms.StartTurn(context.Background(), d, next) {
				t.Fatal("stale opportunity started")
			}
			got, _ := srv.stateStore.ReadThinkTank(room)
			if got.Active != nil || promptCount(t, promptLog) != 0 {
				t.Fatalf("admitted: %+v, prompts=%d", got, promptCount(t, promptLog))
			}
		})
	}
}

// TT-04: End during slow setup retains only the already claimed ordinary launch;
// deletion waits for that claim and the stale worker cannot launch later slots.
func TestThinkTankSlowSetupEndDeletion(t *testing.T) {
	srv, _, ids, _ := thinkTankTestServer(t)
	existing := strings.Split(ids, ",")[0]
	newDump, release := filepath.Join(t.TempDir(), "new.json"), filepath.Join(t.TempDir(), "release")
	t.Setenv("FAKEACP_NEW_DUMP", newDump)
	t.Setenv("FAKEACP_NEW_HOLD_FILE", release)
	config := `{"role":"impl","project":"tmpproj","interface":"chat"}`
	d, _, err := srv.stateStore.CommitThinkTankCreate(state.ThinkTankCreate{CommandID: "setup", Goal: "Decide", OriginProject: "tmpproj", Members: []state.ThinkTankMember{
		{AgentID: existing, AgentName: "Existing", Project: "tmpproj", Cap: 1},
		{AgentID: "a_setup1", AgentName: "First", Project: "tmpproj", Cap: 1, SetupConfig: config},
		{AgentID: "a_setup2", AgentName: "Later", Project: "tmpproj", Cap: 1, SetupConfig: config},
	}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); srv.progressThinkTanks(context.Background()) }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(newDump); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("setup never reached provider")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// The invocation inventory sees the release call even if it loses its defer.
	// This is the only room, and its launch is still blocked inside dispatch.
	if !srv.rooms.DispatchInFlight() {
		t.Error("dispatch released the room before setup returned")
	}
	if _, err := srv.stateStore.EndThinkTank(d.Room.RoomID); err != nil {
		t.Fatal(err)
	}
	if err := srv.stateStore.DeleteThinkTank(d.Room.RoomID); !errors.Is(err, state.ErrThinkTankConflict) {
		t.Fatalf("delete in-flight launch = %v", err)
	}
	if err := os.WriteFile(release, []byte("go"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("setup launch stuck")
	}
	if srv.rooms.DispatchInFlight() {
		t.Error("dispatch retained the room after setup returned")
	}
	if _, err := srv.stateStore.ReadAgent("a_setup2"); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("later provider launched: %v", err)
	}
	if err := srv.stateStore.DeleteThinkTank(d.Room.RoomID); err != nil {
		t.Fatal(err)
	}
	srv.rooms.Progress(context.Background(), d)
	if _, err := srv.stateStore.ReadAgent("a_setup2"); !errors.Is(err, state.ErrNotFound) {
		t.Fatalf("deleted room launched provider: %v", err)
	}
}

// FS-21.A33, R51: newly launched room participants join the title group while
// an existing participant keeps its own; a later relaunch pass never regroups.
func TestThinkTankNewParticipantsJoinTitleGroup(t *testing.T) {
	srv, _, ids, _ := thinkTankTestServer(t)
	existing := strings.Split(ids, ",")[0]
	before, err := srv.stateStore.ReadAgent(existing)
	if err != nil {
		t.Fatal(err)
	}
	config := `{"role":"impl","project":"tmpproj","interface":"chat","group":"ignored"}`
	d, _, err := srv.stateStore.CommitThinkTankCreate(state.ThinkTankCreate{CommandID: "group", Title: "Cache plan", Goal: "Decide", OriginProject: "tmpproj", Members: []state.ThinkTankMember{
		{AgentID: existing, AgentName: "Existing", Project: "tmpproj", Cap: 1},
		{AgentID: "a_group1", AgentName: "New", Project: "tmpproj", Cap: 1, SetupConfig: config},
	}})
	if err != nil {
		t.Fatal(err)
	}
	srv.rooms.ProgressRoom(context.Background(), d.Room.RoomID)
	added, err := srv.stateStore.ReadAgent("a_group1")
	if err != nil || added.Group != "Cache plan" {
		t.Fatalf("new participant group = %q %v", added.Group, err)
	}
	if kept, _ := srv.stateStore.ReadAgent(existing); kept.Group != before.Group {
		t.Fatalf("existing participant regrouped to %q", kept.Group)
	}
	if name, msg := srv.launchReservedThinkTankAgent(context.Background(), "a_group1", config, rooms.Placement{Group: "Other"}, ""); msg != "" || name != added.Name {
		t.Fatalf("relaunch = %q %q", name, msg)
	}
	if again, _ := srv.stateStore.ReadAgent("a_group1"); again.Group != "Cache plan" {
		t.Fatalf("relaunch regrouped to %q", again.Group)
	}
}
