package release

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func withExecutable(t *testing.T, path string) {
	t.Helper()
	prev := executablePath
	executablePath = func() (string, error) { return path, nil }
	t.Cleanup(func() { executablePath = prev })
}

func touchExecutable(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// A managed update entry addresses the application root that physically
// contains it, never the default root or an ambient override naming another
// installation (TS-06.R39, AGY-DISTRIBUTION-WRITER-1).
func TestOpenForUpdateBindsTheContainingApplicationRoot(t *testing.T) {
	work := t.TempDir()
	rootA, rootB := filepath.Join(work, "root A"), filepath.Join(work, "root B")
	home := filepath.Join(work, "home")
	t.Setenv("HOME", home)
	entryA := touchExecutable(t, filepath.Join(rootA, "versions", VersionDirName("0.30.0"), "libexec", "chuck"))
	writerA := touchExecutable(t, filepath.Join(rootA, "release-state", "writer-"+strings.Repeat("a", 64)))
	touchExecutable(t, filepath.Join(rootB, "versions", VersionDirName("0.30.0"), "libexec", "chuck"))
	link := filepath.Join(work, "alias")
	if err := os.Symlink(rootA, link); err != nil {
		t.Fatal(err)
	}
	want := NewLayout(rootA).Root()

	for _, exe := range []string{entryA, writerA, filepath.Join(link, "versions", VersionDirName("0.30.0"), "libexec", "chuck")} {
		withExecutable(t, exe)
		for _, override := range []string{"", rootA, link} {
			t.Setenv(appRootEnv, override)
			l, err := OpenForUpdate()
			if err != nil || l.Root() != want {
				t.Fatalf("exe %s override %q: root %v, %v; want %s", exe, override, l, err, want)
			}
		}
		t.Setenv(appRootEnv, rootB)
		if l, err := OpenForUpdate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("exe %s conflicting override: %v, %v; want refusal naming %s", exe, l, err, want)
		}
	}

	// A source build or extracted installer keeps ordinary root resolution.
	withExecutable(t, touchExecutable(t, filepath.Join(work, "src", "chuck")))
	t.Setenv(appRootEnv, rootB)
	if l, err := OpenForUpdate(); err != nil || l.Root() != NewLayout(rootB).Root() {
		t.Fatalf("unmanaged override: %v, %v", l, err)
	}
	t.Setenv(appRootEnv, "")
	if l, err := OpenForUpdate(); err != nil || l.Root() != NewLayout(filepath.Join(home, defaultAppRootSuffix())).Root() {
		t.Fatalf("unmanaged default: %v, %v", l, err)
	}
}

// Look-alike paths are not managed entries.
func TestManagedRootRejectsLookAlikes(t *testing.T) {
	work := t.TempDir()
	for _, rel := range []string{
		filepath.Join("versions", "chuck-bad", "libexec", "chuck"),
		filepath.Join("other", VersionDirName("0.30.0"), "libexec", "chuck"),
		filepath.Join("versions", VersionDirName("0.30.0"), "bin", "chuck"),
		filepath.Join("release-state", "writer-short"),
		filepath.Join("state", "writer-"+strings.Repeat("a", 64)),
	} {
		withExecutable(t, touchExecutable(t, filepath.Join(work, rel)))
		if root, ok, err := managedRoot(); ok || err != nil {
			t.Fatalf("%s: managed root %q, %v, %v", rel, root, ok, err)
		}
	}
}
