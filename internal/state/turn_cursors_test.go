package state

import (
	"errors"
	"strings"
	"testing"
)

// TS-02.R72: one bounded cursor per root turn, replaced idempotently, never
// selected once a committed revision supersedes its turn, and deleted with
// the conversation. The rewinding phase owns input and records its cursor
// and range; only a preparing edit can start it.
func TestTurnCursorsAndRewindingPhase(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const id = "a_cursor"
	if err := s.WriteAgent(Agent{AgentID: id, Name: "C", Project: "p", Role: "r", Backend: "b", Model: "m", Interface: "chat"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []TurnCursor{
		{AgentID: id, PromptSeq: 5, CursorID: "before:old", Fork: true, SessionID: "s1"},
		{AgentID: id, PromptSeq: 5, CursorID: "before:new", Fork: true, Rewind: true, SessionID: "s1"},
		{AgentID: id, PromptSeq: 9, CursorID: "before:later", Fork: true, Rewind: true, SessionID: "s1"},
	} {
		if err := s.UpsertTurnCursor(c); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []TurnCursor{
		{AgentID: id, PromptSeq: 0, CursorID: "x", SessionID: "s1"},
		{AgentID: id, PromptSeq: 3, CursorID: "", SessionID: "s1"},
		{AgentID: id, PromptSeq: 3, CursorID: strings.Repeat("x", MaxCursorBytes+1), SessionID: "s1"},
	} {
		if err := s.UpsertTurnCursor(bad); err == nil {
			t.Fatalf("accepted invalid cursor %+v", bad)
		}
	}
	if c, err := s.ActiveTurnCursor(id, 5); err != nil || c.CursorID != "before:new" || !c.Rewind {
		t.Fatalf("cursor = %+v %v", c, err)
	}

	if err := s.CreateEdit(EditTransition{AgentID: id, RequestID: "edit-1", PayloadHash: "h", MessageJSON: `{"text":"x"}`, MessageSeq: 9, OldSession: "s1"}); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginRewind(id, "edit-1", "before:later", 9, 12); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginRewind(id, "edit-1", "before:later", 9, 12); !errors.Is(err, ErrEditConflict) {
		t.Fatalf("second begin = %v", err)
	}
	open, err := s.OpenEdit(id)
	if err != nil || open.Phase != EditRewinding || open.RewindCursor != "before:later" || open.ReplacesFrom != 9 || open.ReplacesThrough != 12 {
		t.Fatalf("open edit = %+v %v", open, err)
	}
	if err := s.CreateEdit(EditTransition{AgentID: id, RequestID: "edit-2", PayloadHash: "h", MessageJSON: `{}`, MessageSeq: 9}); !errors.Is(err, ErrEditOpen) {
		t.Fatalf("second edit while rewinding = %v", err)
	}
	// Rewinding is not a revision: the cursor is still selectable.
	if rev, _ := s.HistoryRevision(id); rev != 0 {
		t.Fatalf("revision while rewinding = %d", rev)
	}
	if _, err := s.DecideEdit(id, "edit-1", 9, 12, "s1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ActiveTurnCursor(id, 9); !errors.Is(err, ErrNotFound) {
		t.Fatalf("superseded cursor selected: %v", err)
	}
	if all, _ := s.ActiveTurnCursors(id); len(all) != 1 || all[5].CursorID != "before:new" {
		t.Fatalf("active cursors = %+v", all)
	}
	var retained int
	_ = s.DB().QueryRow(`SELECT COUNT(*) FROM turn_cursors WHERE agent_id=?`, id).Scan(&retained)
	if retained != 2 {
		t.Fatalf("retained cursors = %d", retained)
	}
	if err := s.DeleteAgent(id); err != nil {
		t.Fatal(err)
	}
	_ = s.DB().QueryRow(`SELECT COUNT(*) FROM turn_cursors WHERE agent_id=?`, id).Scan(&retained)
	if retained != 0 {
		t.Fatalf("cursors outlived their conversation: %d", retained)
	}
}

// A rewinding edit aborts only from a definite refusal or read-back.
func TestAbortRewindingEdit(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const id = "a_abort"
	if err := s.WriteAgent(Agent{AgentID: id, Name: "C", Project: "p", Role: "r", Backend: "b", Model: "m", Interface: "chat"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateEdit(EditTransition{AgentID: id, RequestID: "edit-1", PayloadHash: "h", MessageJSON: `{"text":"x"}`, MessageSeq: 4}); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginRewind(id, "edit-1", "before:x", 4, 6); err != nil {
		t.Fatal(err)
	}
	if err := s.AbortEdit(id, "edit-1", "Nothing was changed: refused"); err != nil {
		t.Fatal(err)
	}
	if offer, _ := s.EditRecovery(id); offer == nil || offer.Text != "x" {
		t.Fatalf("recovery = %+v", offer)
	}
}
