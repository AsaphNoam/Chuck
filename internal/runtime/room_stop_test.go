package runtime

import (
	"testing"
)

// A private same-generation turn that wins the gate remains untouched; if
// room cleanup wins first, a delayed prompt cannot enter that runtime.
func TestRoomIdleStopClaimAndPrivatePromptAreExclusive(t *testing.T) {
	active := &agentState{turn: currentTurn{turnActive: true}}
	rt := &ChatRuntime{agents: map[string]*agentState{"a": active}}
	if rt.claimIdleStop("a", "") {
		t.Fatal("claimed stop over private turn")
	}
	active.mu.Lock()
	active.turn.turnActive = false
	active.mu.Unlock()
	if !rt.claimIdleStop("a", "") {
		t.Fatal("idle runtime did not admit cleanup")
	}
	active.mu.Lock()
	_, claimed := active.claimTurnLocked()
	unavailable := active.turnUnavailableLocked()
	active.mu.Unlock()
	if claimed || !unavailable {
		t.Fatalf("private prompt entered stopped runtime: claimed=%v unavailable=%v", claimed, unavailable)
	}
}
