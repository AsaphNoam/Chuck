package server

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
	room, err := store.CreateThinkTank(state.ThinkTankCreate{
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
	progression := roomProgression{
		store: store, log: slog.New(slog.DiscardHandler),
		launchReserved: func(_ context.Context, agentID, launchConfig string, placement roomPlacement, generation string) (string, string) {
			launches++
			detail := read()
			if agentID != "a_first" || launchConfig != config || placement != (roomPlacement{Group: "Proposal"}) {
				t.Fatalf("wrong launch target: %q, %q, %+v", agentID, launchConfig, placement)
			}
			slot := detail.Members[0]
			if slot.SetupState != state.ThinkTankSetupLaunching || generation == "" || slot.LaunchGeneration != generation || updates != 0 {
				t.Fatalf("launch before reservation or after publication: %+v, generation %q, updates %d", slot, generation, updates)
			}
			return "", refusal
		},
		publish: func(update state.ThinkTankDetail) {
			updates++
			detail := read()
			if launches != 1 || update.Room.Revision != detail.Room.Revision ||
				detail.Members[0].SetupState != state.ThinkTankSetupFailed ||
				!strings.Contains(detail.Room.Hold, refusal) || detail.Members[1].SetupState != state.ThinkTankSetupPending {
				t.Fatalf("publication before refusal committed or later slot changed: %+v", detail)
			}
		},
	}

	if progression.launchSetup(t.Context(), room) || progression.launchSetup(t.Context(), room) {
		t.Fatal("refusal or stale setup requested another pass")
	}
	if launches != 1 || updates != 1 {
		t.Fatalf("launches = %d, updates = %d", launches, updates)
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
	room, err := store.CreateThinkTank(state.ThinkTankCreate{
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
	turns := newRoomTurnService(store, log, nil, nil, publish)
	progression := roomProgression{
		store: store, log: log, turns: turns, publish: publish,
		readProject: func(string) (config.Project, error) { return config.Project{}, nil },
		claimRunning: func(id string) func() {
			if claimed || id != agentID {
				t.Fatalf("unexpected claim for %q", id)
			}
			claimed = true
			return func() { claimed = false }
		},
		ownsRunning: func(string) bool { return true },
		activate: func(_ context.Context, id string, begin roomTurnAdmission) (bool, error) {
			if !claimed || id != agentID || read().Active != nil {
				t.Fatal("activation did not precede admission under the claim")
			}
			if err := begin(generation, turnID); err != nil {
				t.Fatal(err)
			}
			attempt := read().Active
			capture := turns.captures[id]
			if attempt == nil || attempt.AgentID != id || attempt.Generation != generation || attempt.TurnID != turnID ||
				capture == nil || capture.attemptID != attempt.AttemptID || capture.generation != generation || capture.turnID != turnID {
				t.Fatalf("wrong execution binding: attempt=%+v capture=%+v", attempt, capture)
			}
			return false, errors.New(refusal)
		},
	}
	progression.progressTurns(t.Context(), room)
	progression.progressTurns(t.Context(), read())
	entries, err := store.ListThinkTankEntries(room.Room.RoomID, 0, 10)
	if updates != 1 || claimed || turns.captures[agentID] != nil || len(entries) != 0 || err != nil {
		t.Fatalf("refusal aftermath: updates=%d claimed=%v capture=%+v entries=%+v err=%v",
			updates, claimed, turns.captures[agentID], entries, err)
	}
}
