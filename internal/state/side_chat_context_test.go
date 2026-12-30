package state

import (
	"errors"
	"testing"
)

func TestSideChatContextSettlementFollowsExactTurnClaim(t *testing.T) {
	st, _ := newTestStore(t)
	parent, child := testAgent("a_000001", timeNow()), testAgent("a_000002", timeNow())
	for _, agent := range []Agent{parent, child} {
		if err := st.WriteAgent(agent); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.WriteRunning(RunningEntry{AgentID: child.AgentID, SessionID: "child-native", Generation: "current", Interface: "chat"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`INSERT INTO side_chat_links
(child_agent_id,parent_agent_id,project,route,parent_revision,covered_seq,source_seq)
VALUES (?,?,?,'native_fork',0,10,10)`, child.AgentID, parent.AgentID, parent.Project); err != nil {
		t.Fatal(err)
	}
	prepare := func(turn string, version, through int64) {
		t.Helper()
		if err := st.BeginConversationTurn(child.AgentID, turn, TurnOrigin{Generation: "current", Kind: TurnOriginPerson, ID: "input-" + turn}); err != nil {
			t.Fatal(err)
		}
		err := st.PrepareSideChatContext(SideChatContextTurn{
			SideChatPosition: SideChatPosition{NativeSession: "child-native", ExaminedSeq: through, ObservedAt: "2026-12-30T00:00:00Z"},
			Child:            child.AgentID, Generation: "current", Turn: turn, RequestID: "input-" + turn, LinkVersion: version,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	end := func(gen, turn, outcome string) {
		t.Helper()
		err := st.EndConversationTurn(child.AgentID, TurnEnd{Generation: gen, TurnID: turn, Outcome: outcome})
		if err != nil {
			t.Fatal(err)
		}
	}
	assertCoverage := func(want int64, follow bool) {
		t.Helper()
		link, err := st.ReadSideChatLink(child.AgentID)
		if err != nil || link.CoveredSeq != want || link.FollowEnabled != follow {
			t.Fatalf("link = %+v, %v, want coverage %d and follow %v", link, err, want, follow)
		}
	}
	follow := func(command string, version int64, enabled bool) {
		t.Helper()
		if _, err := st.SetSideChatFollow(child.AgentID, command, "follow", command, version, 0, enabled); err != nil {
			t.Fatal(err)
		}
	}
	prepare("cancelled", 1, 21)
	if err := st.ClaimSideChatContext(child.AgentID, "current", "cancelled"); err != nil {
		t.Fatal(err)
	}
	assertCoverage(10, true)
	end("current", "cancelled", "cancelled")
	assertCoverage(10, true)

	prepare("unclaimed", 1, 26)
	follow("off-before-write", 1, false)
	if err := st.ClaimSideChatContext(child.AgentID, "current", "unclaimed"); !errors.Is(err, ErrSideChatContextChanged) {
		t.Fatalf("stale claim = %v", err)
	}
	end("current", "unclaimed", "completed")
	assertCoverage(10, false)

	follow("on", 2, true)
	prepare("claimed", 3, 32)
	if err := st.ClaimSideChatContext(child.AgentID, "current", "claimed"); err != nil {
		t.Fatal(err)
	}
	follow("off-after-write", 3, false)
	end("retired", "claimed", "completed")
	assertCoverage(10, false)
	end("current", "claimed", "completed")
	assertCoverage(32, false)

	follow("on-again", 4, true)
	prepare("stale-parent", 5, 37)
	if err := st.CreateEdit(EditTransition{AgentID: parent.AgentID, RequestID: "parent-edit", MessageSeq: 20}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DecideEdit(parent.AgentID, "parent-edit", 20, 33, ""); err != nil {
		t.Fatal(err)
	}
	if err := st.ClaimSideChatContext(child.AgentID, "current", "stale-parent"); !errors.Is(err, ErrSideChatContextChanged) {
		t.Fatalf("claim during parent divergence = %v", err)
	}
	end("current", "stale-parent", "completed")
	assertCoverage(32, true)
}
