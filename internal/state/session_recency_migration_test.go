package state

import "testing"

// ARCH-POST027-6 (FS-05.R25/R36): rows written before millisecond
// normalization are rewritten to the fixed-width form, so a whole-second
// launch no longer sorts ahead of later work in the same second.
func TestSessionRecencyMigrationNormalizesLegacyTimestamps(t *testing.T) {
	home := t.TempDir()
	s, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`
DELETE FROM schema_migrations WHERE version=84;
INSERT INTO sessions (agent_id, name, role, project, backend, model, interface, cwd, system_prompt, created_at, updated_at) VALUES
 ('a_launch', 'A', 'r', 'p', 'claude', 'm', 'chat', '/', '', '2026-01-01T10:00:00Z', '2026-01-01T10:00:00Z'),
 ('b_work',   'B', 'r', 'p', 'claude', 'm', 'chat', '/', '', '2026-01-01T10:00:00Z', '2026-01-01T10:00:00.750Z'),
 ('c_offset', 'C', 'r', 'p', 'claude', 'm', 'chat', '/', '', '2026-01-01T10:00:00Z', '2026-01-01T12:00:00.5+02:00'),
 ('d_bad',    'D', 'r', 'p', 'claude', 'm', 'chat', '/', '', '2026-01-01T10:00:00Z', 'not a time');`)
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
	want := map[string]string{
		"a_launch": "2026-01-01T10:00:00.000Z",
		"b_work":   "2026-01-01T10:00:00.750Z",
		"c_offset": "2026-01-01T10:00:00.500Z",
		"d_bad":    "not a time",
	}
	for id, ts := range want {
		var got string
		if err := s.db.QueryRow(`SELECT updated_at FROM sessions WHERE agent_id=?`, id).Scan(&got); err != nil || got != ts {
			t.Fatalf("%s updated_at = %q (%v), want %q", id, got, err, ts)
		}
	}
	var first string
	if err := s.db.QueryRow(`SELECT agent_id FROM sessions WHERE agent_id IN ('a_launch','b_work') ORDER BY updated_at DESC, agent_id LIMIT 1`).Scan(&first); err != nil || first != "b_work" {
		t.Fatalf("most recent = %q (%v), want b_work", first, err)
	}
}
