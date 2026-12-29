package agentknowledge

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// FS-18.A1/A3/A4, TS-11.R1-R2/R10.
func TestInstallPublishesVerifiedOwnerOnlyProviderViews(t *testing.T) {
	home := t.TempDir()
	installation, err := Install(home)
	if err != nil {
		t.Fatal(err)
	}
	if !installation.Available {
		t.Fatal("installation is unavailable")
	}
	want, err := embeddedFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, provider := range []string{".agents", ".claude"} {
		base := filepath.Join(installation.Root, provider, "skills", SkillName)
		for rel, expected := range want {
			path := filepath.Join(base, filepath.FromSlash(rel))
			info, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
				t.Fatalf("%s mode = %v", path, info.Mode())
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(expected) {
				t.Fatalf("%s differs from embedded package", path)
			}
		}
	}
	info, err := os.Stat(installation.Root)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("managed root mode = %v", info.Mode())
	}

	unknown := filepath.Join(installation.Root, ".agents", "skills", SkillName, "unknown.md")
	if err := os.WriteFile(unknown, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := Install(home)
	if err != nil || !second.Available {
		t.Fatalf("refresh = %+v, %v", second, err)
	}
	if _, err := os.Stat(unknown); !os.IsNotExist(err) {
		t.Fatalf("refresh retained unknown entry: %v", err)
	}
}

func TestInstallRejectsSymlinkedCache(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink permissions vary on Windows")
	}
	home := t.TempDir()
	target := t.TempDir()
	if err := os.Symlink(target, filepath.Join(home, "cache")); err != nil {
		t.Fatal(err)
	}
	installation, err := Install(home)
	if err == nil || installation.Available {
		t.Fatalf("symlinked cache install = %+v, %v", installation, err)
	}
	entries, readErr := os.ReadDir(target)
	if readErr != nil || len(entries) != 0 {
		t.Fatalf("symlink target changed: entries=%v err=%v", entries, readErr)
	}
}

func TestEmbeddedSkillUsesBoundedProgressiveReferences(t *testing.T) {
	files, err := embeddedFiles()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"SKILL.md",
		"references/build-and-run-pipelines.md",
		"references/coordinate-work.md",
		"references/operate-agents.md",
		"references/think-tanks.md",
		"references/worker-basics.md",
	}
	if len(files) != len(want) {
		t.Fatalf("inventory size = %d, want %d", len(files), len(want))
	}
	for _, name := range want {
		if _, ok := files[name]; !ok {
			t.Errorf("missing %s", name)
		}
	}
	core := string(files["SKILL.md"])
	for _, link := range want[1:] {
		if !strings.Contains(core, "("+link+")") {
			t.Errorf("SKILL.md does not route %s", link)
		}
	}
	for _, forbidden := range []string{"per-turn mail budget of 15", "human Continue", "propose_pipeline_template", "chuck release"} {
		if strings.Contains(core, forbidden) {
			t.Errorf("SKILL.md contains reference-owned detail %q", forbidden)
		}
	}
	for name, data := range files {
		if strings.Contains(string(data), "call `get_assigned_task` first") || strings.Contains(strings.ToLower(string(data)), "call get_assigned_task") {
			t.Errorf("%s carries a mandatory get_assigned_task first step", name)
		}
	}
	// FS-18.R23: worker job lives in worker basics, not coordination.
	worker := string(files["references/worker-basics.md"])
	for _, phrase := range []string{"validation, conflict, stale-generation and retry", "not a required first step", "`wake: false`", "duplicate completion mail"} {
		if !strings.Contains(worker, phrase) {
			t.Errorf("worker basics reference is missing %q", phrase)
		}
	}
	coordination := string(files["references/coordinate-work.md"])
	for _, absent := range []string{"`report_task_result`", "duplicate completion mail", "Act on direct user instructions"} {
		if strings.Contains(coordination, absent) {
			t.Errorf("coordination reference still holds worker procedure %q", absent)
		}
	}
	for _, phrase := range []string{
		"budget of 50 combined sends and reads",
		"`send_message` `wake` option defaults to `true`",
		"Set `wake: false` for a deferred FYI",
		"creates no turn,\n  wake, continuation, or retry opportunity",
		"receive a bounded batch of pending mail directly",
		"attributed to its sender",
		"`check_messages` remains available for deliberate mailbox reads",
		"Failed or ambiguous delivery preserves the message",
		"same stable id",
	} {
		if !strings.Contains(coordination, phrase) {
			t.Errorf("coordination reference is missing %q", phrase)
		}
	}
	// FS-18.R19: the room reference names the current tools and frames the
	// ceiling as a maximum and explains independent setup and inspection.
	room := string(files["references/think-tanks.md"])
	for _, phrase := range []string{"`read_think_tank`", "`submit_think_tank_turn`", "ceiling, not a quota",
		"`create_think_tank`", "`inspect_think_tank`", "`request_id`", "`save_think_tank_template`",
		"`control_think_tank`", "`send_think_tank_message`", "`annotate_think_tank`", "`confirm_room_id`",
		"including a nonmember", "by an agent or the person"} {
		if !strings.Contains(room, phrase) {
			t.Errorf("think tank reference is missing %q", phrase)
		}
	}
	if !strings.Contains(string(files["SKILL.md"]), "[Set up, inspect and join Think Tanks](references/think-tanks.md)") {
		t.Error("Think Tank setup and inspection are missing from the installed skill index")
	}
	pipeline := string(files["references/build-and-run-pipelines.md"])
	for _, phrase := range []string{"`blocked`", "Continue", "Chucky", "one new worktree for the whole run"} {
		if !strings.Contains(pipeline, phrase) {
			t.Errorf("pipeline reference is missing %q", phrase)
		}
	}
	// FS-19.R12: a run-owned worktree isolates a run inside its project, so
	// the checkout rule names that exception (ARCH-NEXT-4).
	if agents := string(files["references/operate-agents.md"]); !strings.Contains(agents, "pipeline run started with its own new worktree") {
		t.Error("operate-agents reference omits the run-worktree exception to the shared project checkout")
	}
}

// FS-18.A14: the published package is operating-chuck and its authored text
// carries no pre-rename branding.
func TestEmbeddedSkillCarriesCurrentBranding(t *testing.T) {
	if SkillName != "operating-chuck" {
		t.Fatalf("SkillName = %q", SkillName)
	}
	files, err := embeddedFiles()
	if err != nil {
		t.Fatal(err)
	}
	for path, data := range files {
		if strings.Contains(strings.ToLower(string(data)), "agent"+"deck") {
			t.Errorf("%s still names the old product", path)
		}
	}
}

// TS-11.R24: an installation names its package by a stable content digest.
func TestInstallRecordsPackageDigest(t *testing.T) {
	installation, err := Install(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(installation.Digest) != 64 {
		t.Fatalf("digest = %q", installation.Digest)
	}
	if again, _ := PackageDigest(); again != installation.Digest {
		t.Fatalf("digest not stable: %q vs %q", again, installation.Digest)
	}
}
