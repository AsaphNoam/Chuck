package rooms

import (
	"fmt"
	"log/slog"
	"sync"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/state"
)

func TestRoomVisitsStayBoundedAndOrdered(t *testing.T) {
	owner := New(Dependencies{})
	owner.requestVisits([]string{"1", "2", "3", "4", "late"})
	for i := 1; i <= thinkTankProgressBatch; i++ {
		if id, ok := owner.claimThinkTankRoom(); !ok || id != fmt.Sprint(i) {
			t.Fatalf("claim %d = %q %v", i, id, ok)
		}
	}
	// A new pass owes an in-flight room one more visit, never two at once.
	owner.requestVisits([]string{"1", "2", "late"})
	owner.requestVisits([]string{"1"})
	if id, ok := owner.claimThinkTankRoom(); ok {
		t.Fatalf("a fifth worker claimed %q", id)
	}
	owner.releaseThinkTankRoom("3")
	if id, _ := owner.claimThinkTankRoom(); id != "late" {
		t.Fatalf("freed slot went to %q, want late", id)
	}
	owner.releaseThinkTankRoom("4")
	if id, ok := owner.claimThinkTankRoom(); ok {
		t.Fatalf("room %q ran twice at once", id)
	}
	owner.releaseThinkTankRoom("1")
	if id, _ := owner.claimThinkTankRoom(); id != "1" {
		t.Fatalf("missed visit went to %q, want 1", id)
	}
	for _, id := range []string{"1", "2", "late"} {
		owner.releaseThinkTankRoom(id)
	}
	if id, _ := owner.claimThinkTankRoom(); id != "2" {
		t.Fatalf("missed visit went to %q, want 2", id)
	}
	owner.releaseThinkTankRoom("2")
	if id, ok := owner.claimThinkTankRoom(); ok || owner.DispatchInFlight() {
		t.Fatalf("drained dispatch still owes %q", id)
	}
}

// FS-21.R37: idle rooms ahead of a later one neither hide it nor keep the
// dispatcher running after a single pass.
func TestIdleRoomsDoNotStarveLaterRooms(t *testing.T) {
	for _, idle := range []int{3, 4, 9} {
		t.Run(fmt.Sprint(idle), func(t *testing.T) {
			st, err := state.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			create := func(id string) string {
				d, _, err := st.CommitThinkTankCreate(state.ThinkTankCreate{CommandID: id, Goal: "Choose", OriginProject: "alpha",
					Members: []state.ThinkTankMember{{AgentID: "a", Cap: 2}, {AgentID: "b", Cap: 2}}})
				if err != nil {
					t.Fatal(err)
				}
				return d.Room.RoomID
			}
			for i := range idle {
				if _, err := st.PauseThinkTank(create(fmt.Sprint(i))); err != nil {
					t.Fatal(err)
				}
			}
			later := []string{create("later"), create("last")}
			kicks := 0
			owner := New(Dependencies{Store: st, Log: slog.New(slog.DiscardHandler), Kick: func() { kicks++ },
				Effects: Effects{PublishUpdate: func(state.ThinkTankDetail) {}}})
			owner.Dispatch(t.Context())()
			for _, id := range later {
				if d, err := st.ReadThinkTank(id); err != nil || d.Room.Hold == "" {
					t.Errorf("missing speaker was not held: %+v %v", d.Room, err)
				}
			}
			if kicks != 0 || owner.DispatchInFlight() || len(owner.pending) != 0 {
				t.Errorf("idle pass left kicks=%d in flight=%v pending=%v", kicks, owner.DispatchInFlight(), owner.pending)
			}
		})
	}
}

// Overlapping passes leave no owed visit behind, whichever worker drains it.
func TestConcurrentPassesDrainEveryVisit(t *testing.T) {
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var rooms []string
	for i := range 9 {
		d, _, err := st.CommitThinkTankCreate(state.ThinkTankCreate{CommandID: fmt.Sprint(i), Goal: "Choose", OriginProject: "alpha",
			Members: []state.ThinkTankMember{{AgentID: "a", Cap: 2}, {AgentID: "b", Cap: 2}}})
		if err != nil {
			t.Fatal(err)
		}
		rooms = append(rooms, d.Room.RoomID)
	}
	owner := New(Dependencies{Store: st, Log: slog.New(slog.DiscardHandler), Kick: func() {},
		Effects: Effects{PublishUpdate: func(state.ThinkTankDetail) {}}})
	var passes sync.WaitGroup
	for range 12 {
		passes.Go(func() { owner.Dispatch(t.Context())() })
	}
	passes.Wait()
	for _, id := range rooms {
		if d, err := st.ReadThinkTank(id); err != nil || d.Room.Hold == "" {
			t.Errorf("room %s was never visited: %+v %v", id, d.Room, err)
		}
	}
	if len(owner.pending) != 0 || owner.DispatchInFlight() {
		t.Fatalf("drained passes still owe %v", owner.pending)
	}
}
