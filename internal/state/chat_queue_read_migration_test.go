package state

import (
	"reflect"
	"strings"
	"testing"
)

// ARCH-POST029-5: a database written before migration 103 retains every
// receipt and its position. Discovery reads visit only the active subsets.
func TestChatQueueReadIndexesMigrateExistingReceipts(t *testing.T) {
	home := t.TempDir()
	s, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	const agent = "a_queue1"
	if err := s.WriteAgent(Agent{AgentID: agent, Name: "Queue", Project: "p", Role: "r", Backend: "b", Model: "m", Interface: "chat"}); err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`
DELETE FROM schema_migrations WHERE version=103;
DROP INDEX idx_chat_queue_active;
DROP INDEX idx_attachment_recovery_offered;
CREATE INDEX idx_chat_queue ON attachment_receipts(agent_id,queue_order) WHERE queue_entry_id <> '';
CREATE INDEX idx_attachment_recovery ON attachment_receipts(agent_id,updated_at)
WHERE delivery IN ('released','failed') AND dismissed=0;
INSERT INTO attachment_receipts(agent_id,request_id,payload_hash,message_json,action,delivery,updated_at,queue_entry_id,queue_order,dismissed,recovery_attempt_id)
VALUES
 ('a_queue1','released','h','{}','prompt','released','2026-01-04','q1',1,0,''),
 ('a_queue1','failed','h','{}','prompt','failed','2026-01-03','q2',2,0,''),
 ('a_queue1','waiting','h','{}','prompt','held','2026-01-02','q4',4,0,''),
 ('a_queue1','claimed','h','{}','prompt','claimed','2026-01-02','q3',3,0,''),
 ('a_queue1','unknown','h','{}','prompt','unknown','2026-01-01','q5',5,0,''),
 ('a_queue1','dismissed','h','{}','prompt','released','2026-01-01','q6',6,1,''),
 ('a_queue1','attempted','h','{}','prompt','failed','2026-01-01','q7',7,0,'in-flight'),
 ('a_queue1','submitted','h','{}','prompt','submitted','2026-01-01','q8',8,0,'');`)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	check := func(rows []AttachmentReceipt, err error, want ...string) {
		t.Helper()
		got := make([]string, 0, len(rows))
		for _, row := range rows {
			got = append(got, row.RequestID)
		}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("receipts = %v, %v; want %v", got, err, want)
		}
	}
	queue, err := s.ChatQueue(agent)
	check(queue, err, "claimed", "waiting")
	head, err := s.ChatQueueHead(agent)
	check([]AttachmentReceipt{head}, err, "waiting")
	offers, cursor, err := s.AttachmentRecoveries(agent, 0, 2)
	check(offers, err, "released", "failed")
	if cursor == 0 {
		t.Fatal("missing next recovery cursor")
	}
	offers, next, err := s.AttachmentRecoveries(agent, cursor, 2)
	check(offers, err, "unknown")
	if next != 0 {
		t.Fatalf("unexpected terminal cursor %d", next)
	}
	legacy, err := s.AttachmentRecovery(agent)
	check([]AttachmentReceipt{legacy}, err, "released")
	submitted, err := s.ChatQueueEntry(agent, "q8")
	if err != nil || submitted.Delivery != "submitted" {
		t.Fatalf("retained submission = %q, %v", submitted.Delivery, err)
	}

	plan := func(query, index, constraint string, args ...any) {
		t.Helper()
		rows, err := s.db.Query("EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		if !rows.Next() {
			t.Fatalf("no plan for %s: %v", index, rows.Err())
		}
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		t.Log(detail)
		table := "attachment_receipts"
		if index == "idx_attachment_recovery_offered" {
			table = "source"
		}
		if !strings.Contains(detail, "SEARCH "+table+" USING INDEX "+index) || !strings.Contains(detail, constraint) {
			t.Fatalf("expected one ordered index seek on %s with %s, got %s", index, constraint, detail)
		}
		// Recovery may also look up the agent's single quota row. No scan or
		// additional sort is needed to exclude an active continuation.
		for rows.Next() {
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			if table != "source" || !(strings.HasPrefix(detail, "CORRELATED SCALAR SUBQUERY") ||
				strings.HasPrefix(detail, "SEARCH q USING INDEX sqlite_autoindex_quota_intents_1 (agent_id=?)")) {
				t.Fatalf("unexpected extra operation on %s: %s", index, detail)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	plan(chatQueuePage, "idx_chat_queue_active", "agent_id=?", agent, ChatQueueCapacity+1)
	plan(recoveryPage+recoveryPageOrder, "idx_attachment_recovery_offered", "agent_id=?", agent, 21)
	plan(recoveryPage+" AND rowid>?"+recoveryPageOrder, "idx_attachment_recovery_offered", "rowid>?", agent, cursor, 21)
}
