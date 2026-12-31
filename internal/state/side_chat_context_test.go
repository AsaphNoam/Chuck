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

// An upgrade retires Status checks without offering Chuck's own prompt back as
// the person's input, and keeps the link, its coverage and ordinary receipts.
func TestSideChatStatusRemovalKeepsLinksAndOrdinaryInput(t *testing.T) {
	home := t.TempDir()
	db := openMigrationCheckpoint(t, home, 117)
	if _, err := db.Exec(`
INSERT INTO agents(agent_id,name,role,project,grp,backend,model,interface,created_at,archived) VALUES
 ('a_parent','Parent','r','p','','b','m','chat','2026-12-30T00:00:00Z',0),
 ('a_child','Child','r','p','','b','m','chat','2026-12-30T00:00:00Z',0);
INSERT INTO side_chat_links(child_agent_id,parent_agent_id,project,route,parent_revision,covered_seq,source_seq)
 VALUES ('a_child','a_parent','p','transcript',0,12,0);
INSERT INTO attachment_receipts(agent_id,request_id,payload_hash,message_json,action,delivery,updated_at,input_kind) VALUES
 ('a_child','check','h','{"text":"status prompt"}','prompt','held','2026-12-30','side_chat_status'),
 ('a_child','lost-check','h','{"text":"status prompt"}','prompt','unknown','2026-12-30','side_chat_status'),
 ('a_child','question','h','{"text":"mine"}','prompt','released','2026-12-29','');
INSERT INTO side_chat_status_requests VALUES ('a_child','check',1);
INSERT INTO side_chat_context_commands VALUES
 ('a_child','c1','status','1','{"phase":"pending","request_id":"check"}'),
 ('a_child','c2','follow','{}','{"link_version":2}');`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if link, err := st.ReadSideChatLink("a_child"); err != nil || !link.Active || link.CoveredSeq != 12 {
		t.Fatalf("link = %+v, %v", link, err)
	}
	if rec, err := st.AttachmentRecovery("a_child"); err != nil || rec.RequestID != "question" {
		t.Fatalf("offered recovery = %+v, %v; want only the person's question", rec, err)
	}
	if rec, err := st.AttachmentReceipt("a_child", "check"); err != nil || rec.Delivery != "released" {
		t.Fatalf("queued check = %+v, %v", rec, err)
	}
	var kept int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM side_chat_context_commands WHERE operation='follow'`).Scan(&kept); err != nil || kept != 1 {
		t.Fatalf("follow decisions kept = %d, %v", kept, err)
	}
}
