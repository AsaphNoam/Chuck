package state

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// statusTableWriters pins how many transition statements write each lifecycle
// table in each non-test source file under internal/. These lifecycle tables
// carry status or ownership transitions across features, so every new writer
// is another place a transition rule can diverge (INV §2, §5, TS-01.R78).
//
// When this test fails because a count rose: route the change through an
// existing writer if one fits, otherwise raise the number here in the same
// commit and say why the new writer is needed. When a count fell, lower it —
// the inventory only ratchets down for free.
var statusTableWriters = map[string]map[string]int{
	"activations": {
		"internal/state/activations.go": 5,
	},
	"attachment_receipts": {
		"internal/state/attachment_receipts.go": 12,
		"internal/state/chat_queue.go":          16,
		"internal/state/pipeline_tasks.go":      1,
		"internal/state/question_receipts.go":   3, // Own possible dispatch, peer settlement and verified retirement on the same question receipt (TS-04.R146).
		"internal/state/quota.go":               2,
		"internal/state/side_chat_context.go":   2, // Released schema text and its migration retiring undelivered Status checks (TS-17.R10).
		"internal/state/side_chats.go":          1, // Adopt the first prompt receipt in the child publication transaction (TS-17.R4).
	},
	"think_tank_attempts": {
		"internal/state/quota_owners.go":        1,
		"internal/state/think_tank_activity.go": 1,
		"internal/state/think_tank_turns.go":    5,
		"internal/state/think_tanks.go":         2,
	},
	"quota_intents": {
		"internal/index/indexer.go":          1,  // Acknowledge only the exact notice in the session counter transaction.
		"internal/state/quota.go":            17, // Includes the due-owner hold, fenced before a claim exists; MarkQuotaNoticeConfirmed was uncalled and removed (TS-01.R50).
		"internal/state/quota_checks.go":     5,  // Retain exact probe cleanup when the started claim no longer authorizes prompting (TS-10.R47).
		"internal/state/quota_controls.go":   1,
		"internal/state/quota_success.go":    1,
		"internal/state/think_tank_turns.go": 1,
	},
	"quota_retired_notices": {
		"internal/state/quota_notices.go": 1, // Transfer the outstanding notice in the episode replacement transaction.
		"internal/index/indexer.go":       1, // Consume the exact retired notice in the session counter transaction.
	},
	"tasks": {
		"internal/state/attachment_receipts.go": 1,
		"internal/state/pipeline_tasks.go":      4,
		"internal/state/quota.go":               1,
		"internal/state/quota_admission.go":     2,
		"internal/state/task_continuation.go":   1, // Same execution, new turn for quota/stall continuation; handle and state are unchanged (TS-10.R65).
		"internal/state/task_time.go":           2,
		"internal/state/task_waits.go":          4,
		"internal/state/tasks.go":               16, // Execution-turn binding folded into ConfirmTaskExecution (TS-10.R64).
		"internal/state/schema.go":              4,  // Historic markers, readiness backfill, and two readiness triggers.
	},
	"pipeline_runs": {
		"internal/state/pipeline_decisions.go": 1,
		"internal/state/pipeline_tasks.go":     13,
		"internal/state/pipelines.go":          3,
		"internal/state/schema.go":             1,
		"internal/state/task_waits.go":         1,
		"internal/state/tasks.go":              1,
	},
}

func TestStatusTableWriterInventory(t *testing.T) {
	root := filepath.Join("..", "..")
	got := map[string]map[string]int{}
	patterns := map[string]*regexp.Regexp{}
	for table := range statusTableWriters {
		got[table] = map[string]int{}
		verbs := "UPDATE"
		if table == "quota_retired_notices" {
			verbs = "(?:INSERT\\s+INTO|UPDATE|DELETE\\s+FROM)"
		}
		patterns[table] = regexp.MustCompile(`(?i)\b` + verbs + `\s+` + table + `\b`)
	}

	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		for table, re := range patterns {
			if n := len(re.FindAll(src, -1)); n > 0 {
				got[table][rel] = n
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk source: %v", err)
	}

	var diffs []string
	for table, want := range statusTableWriters {
		files := map[string]bool{}
		for f := range want {
			files[f] = true
		}
		for f := range got[table] {
			files[f] = true
		}
		for f := range files {
			if got[table][f] != want[f] {
				diffs = append(diffs, fmt.Sprintf("%s in %s: inventory says %d, source has %d", table, f, want[f], got[table][f]))
			}
		}
	}
	if len(diffs) > 0 {
		sort.Strings(diffs)
		t.Fatalf("status-table writers changed:\n  %s\nA new writer should reuse an existing one where it fits; otherwise update statusTableWriters in this commit and say why (INV §2).", strings.Join(diffs, "\n  "))
	}
}
