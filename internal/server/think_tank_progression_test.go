package server

import (
	"context"
	"log/slog"
	"strings"
	"testing"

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
