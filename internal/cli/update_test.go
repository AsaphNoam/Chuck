package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/release"
)

// fakeFetcher serves a prebuilt archive and manifest without any network.
type fakeFetcher struct {
	m       release.ReleaseManifest
	archive string
}

func (f fakeFetcher) Latest(context.Context) (release.ReleaseManifest, error) { return f.m, nil }

func (f fakeFetcher) Download(_ context.Context, m release.ReleaseManifest, destDir string) (string, error) {
	dest := filepath.Join(destDir, m.Archive)
	in, err := os.Open(f.archive)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.Create(dest)
	if err != nil {
		return "", err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return dest, err
}

// observedFetcher records whether an updater reached the release network
// boundary. It proves a lock contender exits before metadata resolution.
type observedFetcher struct {
	fakeFetcher
	latestCalls int
}

func (f *observedFetcher) Latest(ctx context.Context) (release.ReleaseManifest, error) {
	f.latestCalls++
	return f.fakeFetcher.Latest(ctx)
}

// manifestOf reads a manifest.json path into a ReleaseManifest.
func manifestOf(t *testing.T, path string) release.ReleaseManifest {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m release.ReleaseManifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// installBase builds version and installs it as the current runtime in appRoot.
func installBase(t *testing.T, appRoot, version string) {
	t.Helper()
	macOnly(t)
	archive, manifest := buildArchive(t, version, true)
	if _, err := release.NewLayout(appRoot).Install(archive, manifestOf(t, manifest)); err != nil {
		t.Fatalf("install base %s: %v", version, err)
	}
}

func withFetcher(t *testing.T, f release.Fetcher) {
	t.Helper()
	prev := newFetcher
	newFetcher = func(string) release.Fetcher { return f }
	t.Cleanup(func() { newFetcher = prev })
}

func runUpdateCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := NewRootCmd()
	var buf strings.Builder
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetIn(strings.NewReader("")) // non-terminal input → non-interactive
	root.SetArgs(append([]string{"update"}, args...))
	err := root.Execute()
	return buf.String(), err
}

// --check reports availability without installing (FS-10.R7).
func TestUpdateCheckReportsAvailable(t *testing.T) {
	appRoot := t.TempDir()
	t.Setenv("CHUCK_APP_ROOT", appRoot)
	installBase(t, appRoot, "1.0.0")

	archive, manifest := buildArchive(t, "2.0.0", true)
	withFetcher(t, fakeFetcher{m: manifestOf(t, manifest), archive: archive})

	out, err := runUpdateCmd(t, "--check")
	if err != nil {
		t.Fatalf("update --check: %v", err)
	}
	if !strings.Contains(out, "1.0.0 -> 2.0.0") {
		t.Fatalf("check output = %q", out)
	}
	// --check must not install: current stays 1.0.0.
	if v, _, _ := release.NewLayout(appRoot).CurrentVersion(); v != "1.0.0" {
		t.Fatalf("--check installed an update: current = %s", v)
	}
}

// --check reports up-to-date when latest equals current.
func TestUpdateCheckUpToDate(t *testing.T) {
	appRoot := t.TempDir()
	t.Setenv("CHUCK_APP_ROOT", appRoot)
	installBase(t, appRoot, "1.0.0")

	archive, manifest := buildArchive(t, "1.0.0", true)
	withFetcher(t, fakeFetcher{m: manifestOf(t, manifest), archive: archive})

	out, err := runUpdateCmd(t, "--check")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "up to date") {
		t.Fatalf("check output = %q", out)
	}
}

// --yes installs the new version and records the old one as previous (FS-10.R7).
func TestUpdateYesInstalls(t *testing.T) {
	appRoot := t.TempDir()
	t.Setenv("CHUCK_APP_ROOT", appRoot)
	installBase(t, appRoot, "1.0.0")

	archive, manifest := buildArchive(t, "2.0.0", true)
	withFetcher(t, fakeFetcher{m: manifestOf(t, manifest), archive: archive})

	if _, err := runUpdateCmd(t, "--yes"); err != nil {
		t.Fatalf("update --yes: %v", err)
	}
	l := release.NewLayout(appRoot)
	if v, _, _ := l.CurrentVersion(); v != "2.0.0" {
		t.Fatalf("current = %s, want 2.0.0", v)
	}
	if prev, ok, _ := l.Previous(); !ok || prev != release.VersionDirName("1.0.0") {
		t.Fatalf("previous = %s ok=%v, want 1.0.0 dir", prev, ok)
	}
}

// --rollback restores the previous release (FS-10.R7, TS-06.R18).
func TestUpdateRollback(t *testing.T) {
	appRoot := t.TempDir()
	t.Setenv("CHUCK_APP_ROOT", appRoot)
	installBase(t, appRoot, "1.0.0")
	installBase(t, appRoot, "2.0.0")

	out, err := runUpdateCmd(t, "--rollback")
	if err != nil {
		t.Fatalf("update --rollback: %v", err)
	}
	if !strings.Contains(out, "rolled back to 1.0.0") {
		t.Fatalf("rollback output = %q", out)
	}
	if v, _, _ := release.NewLayout(appRoot).CurrentVersion(); v != "1.0.0" {
		t.Fatalf("current after rollback = %s, want 1.0.0", v)
	}
}

// A bare `update` with an available release in a non-interactive context refuses
// rather than blocking on a prompt, and installs nothing (FS-10.R7).
func TestUpdateNonInteractiveRefusesWithoutYes(t *testing.T) {
	appRoot := t.TempDir()
	t.Setenv("CHUCK_APP_ROOT", appRoot)
	installBase(t, appRoot, "1.0.0")

	archive, manifest := buildArchive(t, "2.0.0", true)
	withFetcher(t, fakeFetcher{m: manifestOf(t, manifest), archive: archive})

	out, err := runUpdateCmd(t) // no --yes; test stdin is not a terminal
	if err == nil {
		t.Fatal("bare update in a non-interactive context should refuse")
	}
	if !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("refusal should point at --yes, got %q / %q", err.Error(), out)
	}
	if v, _, _ := release.NewLayout(appRoot).CurrentVersion(); v != "1.0.0" {
		t.Fatalf("refused update still changed current to %s", v)
	}
}

// A corrupt download preserves the current runtime (FS-10.R8, TS-05.R12).
func TestUpdateCorruptDownloadPreservesCurrent(t *testing.T) {
	appRoot := t.TempDir()
	t.Setenv("CHUCK_APP_ROOT", appRoot)
	installBase(t, appRoot, "1.0.0")

	// The manifest advertises 2.0.0 but carries a wrong checksum, so the served
	// archive fails verification during Install.
	archive, manifest := buildArchive(t, "2.0.0", true)
	m := manifestOf(t, manifest)
	m.SHA256 = "0000000000000000000000000000000000000000000000000000000000000000"
	withFetcher(t, fakeFetcher{m: m, archive: archive})

	if _, err := runUpdateCmd(t, "--yes"); err == nil {
		t.Fatal("update accepted a checksum-mismatched download")
	}
	if v, _, _ := release.NewLayout(appRoot).CurrentVersion(); v != "1.0.0" {
		t.Fatalf("failed update changed current to %s, want 1.0.0", v)
	}
}

// A competing update exits before it contacts the release endpoint, so it
// cannot prepare an archive that activates after the holder finishes
// (FS-10.A4, FS-10.R13, TS-06.R19).
func TestUpdateContenderExitsBeforeReleaseLookup(t *testing.T) {
	appRoot := t.TempDir()
	t.Setenv("CHUCK_APP_ROOT", appRoot)
	installBase(t, appRoot, "1.0.0")

	archive, manifest := buildArchive(t, "2.0.0", true)
	fetcher := &observedFetcher{fakeFetcher: fakeFetcher{m: manifestOf(t, manifest), archive: archive}}
	withFetcher(t, fetcher)

	layout := release.NewLayout(appRoot)
	lk, err := layout.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer lk.Release()

	if _, err := runUpdateCmd(t, "--yes"); !errors.Is(err, release.ErrLocked) {
		t.Fatalf("contending update err = %v, want ErrLocked", err)
	}
	if fetcher.latestCalls != 0 {
		t.Fatalf("contending update resolved release metadata %d time(s)", fetcher.latestCalls)
	}
}

// recoverySnapshot captures every byte and pointer an ordinary check must not
// change: intent, committed pair, raw pointers and writer selection.
func recoverySnapshot(t *testing.T, appRoot string) map[string]string {
	t.Helper()
	state := filepath.Join(appRoot, "release-state")
	got := map[string]string{}
	entries, err := os.ReadDir(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		p := filepath.Join(state, e.Name())
		if target, err := os.Readlink(p); err == nil {
			got[e.Name()] = "-> " + target
			continue
		}
		sum, err := release.ChecksumFile(p)
		if err != nil {
			t.Fatal(err)
		}
		got[e.Name()] = sum
	}
	return got
}

// An interrupted rollback whose effective selection has an unreadable
// manifest still reports the raw selection, pending intent and repair action,
// and the check changes nothing (TS-06.R39, AGY-DISTRIBUTION-RECOVERY-1).
func TestUpdateCheckReportsPendingRecoveryWithUnreadableSelection(t *testing.T) {
	appRoot := t.TempDir()
	t.Setenv("CHUCK_APP_ROOT", appRoot)
	layout := release.NewLayout(appRoot)
	for _, v := range []string{"1.0.0", "2.0.0"} {
		archive, manifest := buildArchive(t, v)
		if _, err := layout.Install(archive, manifestOf(t, manifest)); err != nil {
			t.Fatalf("install %s: %v", v, err)
		}
	}
	state := filepath.Join(layout.Root(), "release-state")
	var pair struct {
		Current, Previous json.RawMessage
	}
	data, err := os.ReadFile(filepath.Join(state, "pair.json"))
	if err != nil || json.Unmarshal(data, &pair) != nil {
		t.Fatalf("read pair: %v %s", err, data)
	}
	// Rollback committed current to 1.0.0 and was interrupted before
	// settling previous; the intent remains.
	intent := []byte(`{"before":{"current":` + string(pair.Current) + `,"previous":` + string(pair.Previous) +
		`},"after":{"current":` + string(pair.Previous) + `,"previous":` + string(pair.Current) + `}}`)
	if err := os.WriteFile(filepath.Join(state, "intent.json"), intent, 0o600); err != nil {
		t.Fatal(err)
	}
	old := release.VersionDirName("1.0.0")
	if err := os.Remove(filepath.Join(state, "current")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../versions/"+old, filepath.Join(state, "current")); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(layout.VersionDir(old), "runtime-manifest.json")
	if err := os.Chmod(manifest, 0o200); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(manifest, 0o644) })
	if _, _, err := layout.CurrentVersion(); err == nil {
		t.Fatal("fixture: the effective manifest is still readable")
	}

	before := recoverySnapshot(t, appRoot)
	f := &observedFetcher{}
	root := NewRootCmd()
	var buf strings.Builder
	root.SetOut(&buf)
	root.SetErr(&buf)
	if err := runUpdate(root, layout, f, true, false); err != nil {
		t.Fatalf("check: %v\n%s", err, buf.String())
	}
	out := buf.String()
	for _, want := range []string{
		"pending release recovery",
		"Effective selection: current 1.0.0 (unverified: verify " + old,
		"Pending intent: current 2.0.0, previous 1.0.0 -> current 1.0.0, previous 2.0.0.",
		"Run 'chuck update' or the supporting Chuck installer",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("check output missing %q:\n%s", want, out)
		}
	}
	if f.latestCalls != 0 {
		t.Errorf("check with pending recovery contacted the release source %d times", f.latestCalls)
	}
	after := recoverySnapshot(t, appRoot)
	if len(before) != len(after) {
		t.Fatalf("check changed release state entries:\nbefore %v\nafter  %v", before, after)
	}
	for k, v := range before {
		if after[k] != v {
			t.Errorf("check changed %s: %s -> %s", k, v, after[k])
		}
	}

	// An unreadable previous pointer must not hide the known current.
	prev := filepath.Join(state, "previous")
	if err := os.Remove(prev); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../elsewhere/target", prev); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	if err := runUpdate(root, layout, f, true, false); err != nil {
		t.Fatalf("check with broken previous: %v\n%s", err, buf.String())
	}
	out = buf.String()
	for _, want := range []string{"Effective selection: current 1.0.0 (unverified: verify " + old, "previous unreadable (", "Pending intent:"} {
		if !strings.Contains(out, want) {
			t.Errorf("broken-previous output missing %q:\n%s", want, out)
		}
	}
}

// Updating or rolling back where nothing is installed creates neither the
// layout nor a lock, including in the Chuck home (TS-06.R42).
func TestUpdateWithoutAnInstallationCreatesNothing(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHUCK_HOME", home)
	for _, root := range []string{home, filepath.Join(home, "..", "absent")} {
		t.Setenv("CHUCK_APP_ROOT", root)
		before := homeState(t, filepath.Dir(home))
		for _, flag := range []string{"--yes", "--rollback"} {
			if out, err := runUpdateCmd(t, flag); err == nil {
				t.Errorf("%s in %s succeeded: %s", flag, root, out)
			}
			if after := homeState(t, filepath.Dir(home)); after != before {
				t.Errorf("%s in %s changed:\n%s", flag, root, after)
			}
		}
	}
}
