package providerexec

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// An ordinary Installed CLI update after preflight changes the file the
// launcher resolves to. The final admission refuses it, whether the update
// rewrites bytes in place or repoints the launcher to identical bytes
// elsewhere, and leaves Bundled to its own digest check (TS-04.R137,
// AGY-DISTRIBUTION-SOURCE-1).
func TestAdmitAntigravityInstalledRefusesChangedLauncher(t *testing.T) {
	dir := t.TempDir()
	v1 := filepath.Join(dir, "agy-1")
	if err := os.WriteFile(v1, []byte("#!/bin/sh\necho one\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(dir, "bin", "agy")
	if err := os.MkdirAll(filepath.Dir(launcher), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(v1, launcher); err != nil {
		t.Fatal(err)
	}
	sel := Selection{Provider: adapters["antigravity-acp"], Source: SourceDetected, Path: launcher, State: StateAvailable}
	identity := sel.AntigravityExecutionIdentity()
	if identity == "" || identity != AntigravityInstalledIdentity(SourceDetected, launcher) {
		t.Fatalf("identity %q does not match the boundary computation", identity)
	}
	if err := AdmitAntigravityInstalled(SourceDetected, launcher, launcher, identity); err != nil {
		t.Fatalf("unchanged launcher refused: %v", err)
	}
	// The child may exec the launcher's resolved target, but not another file.
	if err := AdmitAntigravityInstalled(SourceDetected, launcher, v1, identity); err != nil {
		t.Fatalf("resolved target refused: %v", err)
	}
	other := filepath.Join(dir, "other")
	if err := os.WriteFile(other, []byte("#!/bin/sh\necho one\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := AdmitAntigravityInstalled(SourceDetected, launcher, other, identity); !errors.Is(err, ErrAntigravityExecutableChanged) {
		t.Fatalf("different exec path admitted: %v", err)
	}
	if err := AdmitAntigravityInstalled(SourceBackend, launcher, launcher, identity); !errors.Is(err, ErrAntigravityExecutableChanged) {
		t.Fatalf("different source admitted: %v", err)
	}

	// Same bytes at another physical path.
	v2 := filepath.Join(dir, "agy-2")
	if err := os.WriteFile(v2, []byte("#!/bin/sh\necho one\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(launcher); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(v2, launcher); err != nil {
		t.Fatal(err)
	}
	if err := AdmitAntigravityInstalled(SourceDetected, launcher, launcher, identity); !errors.Is(err, ErrAntigravityExecutableChanged) {
		t.Fatalf("repointed launcher admitted: %v", err)
	}

	// Original path, rewritten bytes.
	if err := os.Remove(launcher); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(v1, launcher); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(v1, []byte("#!/bin/sh\necho two\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := AdmitAntigravityInstalled(SourceDetected, launcher, launcher, identity); !errors.Is(err, ErrAntigravityExecutableChanged) {
		t.Fatalf("rewritten launcher admitted: %v", err)
	}
	if err := os.Remove(v1); err != nil {
		t.Fatal(err)
	}
	if err := AdmitAntigravityInstalled(SourceDetected, launcher, launcher, identity); !errors.Is(err, ErrAntigravityExecutableChanged) {
		t.Fatalf("missing launcher admitted: %v", err)
	}
	if err := AdmitAntigravityInstalled(SourceBundled, launcher, launcher, identity); err != nil {
		t.Fatalf("Bundled is checked by AntigravityChild, got %v", err)
	}
}
