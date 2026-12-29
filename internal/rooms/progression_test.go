package rooms

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestRoomSetupRecordsReservationAndRefusalInOrder(t *testing.T) {
	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	const config = `{"project":"alpha"}`
	room, _, err := store.CommitThinkTankCreate(state.ThinkTankCreate{
		CommandID: "room-setup", Title: "Proposal", Goal: "Choose", OriginProject: "alpha",
		Members: []state.ThinkTankMember{
			{AgentID: "a_first", Project: "alpha", Cap: 1, SetupConfig: config},
			{AgentID: "a_later", Project: "alpha", Cap: 1, SetupConfig: config},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	read := func() state.ThinkTankDetail {
		t.Helper()
		detail, err := store.ReadThinkTank(room.Room.RoomID)
		if err != nil {
			t.Fatal(err)
		}
		return detail
	}
	var launches, updates int
	const refusal = "launch refused"
	progression := New(Dependencies{
		Store: store, Log: slog.New(slog.DiscardHandler),
		Effects: Effects{
			MintGeneration: func() string { return "new-generation" },
			LaunchReserved: func(_ context.Context, agentID, launchConfig string, placement Placement, generation string) (string, string) {
				launches++
				detail := read()
				if agentID != "a_first" || launchConfig != config || placement != (Placement{Group: "Proposal"}) {
					t.Fatalf("wrong launch target: %q, %q, %+v", agentID, launchConfig, placement)
				}
				slot := detail.Members[0]
				if slot.SetupState != state.ThinkTankSetupLaunching || generation == "" || slot.LaunchGeneration != generation || updates != 0 {
					t.Fatalf("launch before reservation or after publication: %+v, generation %q, updates %d", slot, generation, updates)
				}
				return "", refusal
			},
			PublishUpdate: func(update state.ThinkTankDetail) {
				updates++
				detail := read()
				if launches != 1 || update.Room.Revision != detail.Room.Revision ||
					detail.Members[0].SetupState != state.ThinkTankSetupFailed ||
					!strings.Contains(detail.Room.Hold, refusal) || detail.Members[1].SetupState != state.ThinkTankSetupPending {
					t.Fatalf("publication before refusal committed or later slot changed: %+v", detail)
				}
			},
		},
	})

	if progression.launchSetup(t.Context(), room) || progression.launchSetup(t.Context(), room) {
		t.Fatal("refusal or stale setup requested another pass")
	}
	if launches != 1 || updates != 1 {
		t.Fatalf("launches = %d, updates = %d", launches, updates)
	}
}

func TestRoomJudgePublishesReservationAndRefusalInOrder(t *testing.T) {
	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	const settings = `{"name":"Judge","project":"alpha"}`
	room, _, err := store.CommitThinkTankCreate(state.ThinkTankCreate{
		CommandID: "room-judge", Title: "Proposal", Goal: "Choose", OriginProject: "alpha",
		JudgeConfig: settings,
		Members: []state.ThinkTankMember{
			{AgentID: "a_first", Project: "alpha", Cap: 1},
			{AgentID: "a_second", Project: "alpha", Cap: 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var published []string
	var launches int
	const refusal = "judge launch refused"
	progression := New(Dependencies{
		Store: store, Log: slog.New(slog.DiscardHandler),
		Effects: Effects{
			MintGeneration: func() string { return "new-generation" },
			JudgeIdentity: func(config string) (string, string, error) {
				if config != settings {
					t.Fatalf("judge identity got %q", config)
				}
				return "Judge", "alpha", nil
			},
			PublishUpdate: func(update state.ThinkTankDetail) {
				detail, err := store.ReadThinkTank(room.Room.RoomID)
				if err != nil || detail.Room.Revision != update.Room.Revision || detail.Room.JudgeStatus != update.Room.JudgeStatus {
					t.Fatalf("judge publication differs from committed state: published=%s stored=%s err=%v",
						update.Room.JudgeStatus, detail.Room.JudgeStatus, err)
				}
				published = append(published, update.Room.JudgeStatus)
			},
			LaunchReserved: func(_ context.Context, agentID, config string, placement Placement, generation string) (string, string) {
				launches++
				detail, err := store.ReadThinkTank(room.Room.RoomID)
				if err != nil {
					t.Fatal(err)
				}
				judge := detail.Members[len(detail.Members)-1]
				if len(published) != 1 || published[0] != state.ThinkTankJudgeLaunching ||
					detail.Room.JudgeAgentID != agentID || judge.AgentID != agentID || judge.Role != state.ThinkTankRoleJudge ||
					judge.AgentName != "Judge" || judge.Project != "alpha" || generation == "" || judge.LaunchGeneration != generation ||
					config != settings || placement != (Placement{Group: "Proposal"}) {
					t.Fatalf("launch lacks matching published reservation: judge=%+v published=%v", judge, published)
				}
				return "", refusal
			},
		},
	})
	if progression.Progress(t.Context(), room) || launches != 0 {
		t.Fatal("judge launched before discussion ended")
	}
	ended, err := store.EndThinkTank(room.Room.RoomID)
	if err != nil {
		t.Fatal(err)
	}
	published = nil // Observe publication from the final step.
	if !progression.Progress(t.Context(), ended) || progression.Progress(t.Context(), ended) {
		t.Fatal("judge outcome did not kick or a stale snapshot launched again")
	}
	detail, err := store.ReadThinkTank(room.Room.RoomID)
	if err != nil || launches != 1 || len(published) != 2 || published[1] != state.ThinkTankJudgeFailed ||
		detail.Room.JudgeError != refusal || detail.Room.Phase != state.ThinkTankPhaseEnded || len(detail.Attempts) != 0 {
		t.Fatalf("judge refusal: launches=%d published=%v room=%+v err=%v", launches, published, detail.Room, err)
	}
}

// TS-14.R3/R6: an activation that refuses after admission must leave the
// exact attempt failed and publish the hold before releasing the start lease.
func TestRoomProgressionCompensatesRefusedActivationUnderClaim(t *testing.T) {
	store, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	const agentID, generation, turnID = "a_first", "live-generation", "executing-turn"
	now := time.Now().UTC()
	if err := store.WriteAgent(state.Agent{AgentID: agentID, Name: "First", Project: "alpha", Interface: "chat", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteRunning(state.RunningEntry{AgentID: agentID, PID: 42, Interface: "chat", StartedAt: now}); err != nil {
		t.Fatal(err)
	}
	room, _, err := store.CommitThinkTankCreate(state.ThinkTankCreate{
		CommandID: "room-turn", Goal: "Choose", OriginProject: "alpha",
		Members: []state.ThinkTankMember{
			{AgentID: agentID, AgentName: "First", Project: "alpha", Cap: 1},
			{AgentID: "a_second", Project: "alpha", Cap: 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	read := func() state.ThinkTankDetail {
		t.Helper()
		detail, err := store.ReadThinkTank(room.Room.RoomID)
		if err != nil {
			t.Fatal(err)
		}
		return detail
	}
	var claimed bool
	var updates int
	const refusal = "activation status write refused"
	publish := func(update state.ThinkTankDetail) {
		updates++
		detail := read()
		if !claimed || update.Room.Revision != detail.Room.Revision || detail.Active != nil ||
			len(detail.Attempts) != 1 || detail.Attempts[0].State != state.ThinkTankAttemptFailed ||
			!strings.Contains(detail.Room.Hold, refusal) || detail.Members[0].Completed != 0 {
			t.Fatalf("failed start published outside claim or before compensation: %+v", detail)
		}
	}
	log := slog.New(slog.DiscardHandler)
	var progression *Owner
	progression = New(Dependencies{
		Store: store, Log: log,
		Effects: Effects{PublishUpdate: publish,
			ReadProject: func(string) (config.Project, error) { return config.Project{}, nil },
			ClaimRunning: func(id string) func() {
				if claimed || id != agentID {
					t.Fatalf("unexpected claim for %q", id)
				}
				claimed = true
				return func() { claimed = false }
			},
			OwnsRunning: func(string) bool { return true },
			Activate: func(_ context.Context, id string, begin TurnAdmission) (bool, error) {
				if !claimed || id != agentID || read().Active != nil {
					t.Fatal("activation did not precede admission under the claim")
				}
				if err := begin(generation, turnID); err != nil {
					t.Fatal(err)
				}
				attempt := read().Active
				capture := progression.captures[id]
				if attempt == nil || attempt.AgentID != id || attempt.Generation != generation || attempt.TurnID != turnID ||
					capture == nil || capture.attemptID != attempt.AttemptID || capture.generation != generation || capture.turnID != turnID {
					t.Fatalf("wrong execution binding: attempt=%+v capture=%+v", attempt, capture)
				}
				return false, errors.New(refusal)
			},
		},
	})
	progression.progressTurns(t.Context(), room)
	progression.progressTurns(t.Context(), read())
	entries, err := store.ListThinkTankEntries(room.Room.RoomID, 0, 10)
	if updates != 1 || claimed || progression.captures[agentID] != nil || len(entries) != 0 || err != nil {
		t.Fatalf("refusal aftermath: updates=%d claimed=%v capture=%+v entries=%+v err=%v",
			updates, claimed, progression.captures[agentID], entries, err)
	}
}
