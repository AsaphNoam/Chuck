package rooms

import (
	"fmt"
	"testing"
)

func TestDispatchClaimsStayBoundedAndKickMissedRooms(t *testing.T) {
	kicks := 0
	owner := New(Dependencies{Kick: func() { kicks++ }})
	if !owner.claimThinkTankRoom("first") || owner.claimThinkTankRoom("first") {
		t.Fatal("duplicate worker acquired the room")
	}
	owner.releaseThinkTankRoom("first")
	if kicks != 1 || !owner.claimThinkTankRoom("first") {
		t.Fatalf("missed busy room did not wake on release, kicks=%d", kicks)
	}
	kicks = 0
	for i := 1; i < 4; i++ {
		if !owner.claimThinkTankRoom(fmt.Sprint(i)) {
			t.Fatalf("slot %d refused", i)
		}
	}
	if owner.claimThinkTankRoom("late") {
		t.Fatal("a fifth room acquired a dispatch slot")
	}
	owner.releaseThinkTankRoom("first")
	if kicks != 1 || !owner.claimThinkTankRoom("late") {
		t.Fatalf("releasing a slot did not wake missed work once, kicks=%d", kicks)
	}
	for _, id := range []string{"1", "2", "3", "late"} {
		owner.releaseThinkTankRoom(id)
	}
	if kicks != 1 || owner.DispatchInFlight() {
		t.Fatalf("drained dispatch: kicks=%d, in flight=%v", kicks, owner.DispatchInFlight())
	}
}
