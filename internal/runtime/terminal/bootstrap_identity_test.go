package terminal

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	rt "github.com/AsaphNoam/Chuck/internal/runtime"
)

func installedLauncher(t *testing.T, marker string) (string, string) {
	t.Helper()
	launcher := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\ntouch '"+marker+"'\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	identity := providerexec.AntigravityInstalledIdentity(providerexec.SourceDetected, launcher)
	if identity == "" {
		t.Fatal("fixture identity unavailable")
	}
	return launcher, identity
}

func replaceLauncher(t *testing.T, launcher, marker string) {
	t.Helper()
	// An ordinary installed CLI update: same path, new bytes, still executable.
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\ntouch '"+marker+".updated'\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// The frozen Installed identity is rechecked after the driver handoff and
// before exec. A launcher updated while the view waits for admission is
// refused, and neither the old nor the new bytes run (TS-04.R137,
// AGY-DISTRIBUTION-SOURCE-1).
func TestBootstrapRefusesInstalledAntigravityChangedDuringHandoff(t *testing.T) {
	useTestBootstrap(t)
	marker := filepath.Join(t.TempDir(), "ran")
	launcher, identity := installedLauncher(t, marker)
	launch, command, err := prepareOwnedLaunch(TabSpec{Command: []string{launcher}, Cwd: t.TempDir(),
		Env: []string{"PATH=/usr/bin:/bin"}, AntigravitySource: providerexec.SourceDetected, AntigravityIdentity: identity})
	if err != nil {
		t.Fatal(err)
	}
	defer launch.cleanup()
	startInOwnedView(t, command, true)
	if _, err := launch.await(5 * time.Second); err != nil {
		t.Fatalf("await: %v", err)
	}
	replaceLauncher(t, launcher, marker)
	err = launch.admit()
	var typed *rt.APIError
	if !errors.As(err, &typed) || typed.Code != rt.CodeProviderExecutableInvalid {
		t.Fatalf("admit = %v, want typed Installed identity refusal", err)
	}
	time.Sleep(100 * time.Millisecond)
	for _, path := range []string{marker, marker + ".updated"} {
		if _, err := os.Stat(path); err == nil {
			t.Fatalf("refused bootstrap still ran %s", path)
		}
	}
}

// A launcher changed before the bootstrap starts is refused before the
// handshake publishes the view; an unchanged launcher still runs.
func TestBootstrapChecksInstalledAntigravityBeforeHandshake(t *testing.T) {
	useTestBootstrap(t)
	marker := filepath.Join(t.TempDir(), "ran")
	launcher, identity := installedLauncher(t, marker)
	spec := TabSpec{Command: []string{launcher}, Cwd: t.TempDir(), Env: []string{"PATH=/usr/bin:/bin"},
		AntigravitySource: providerexec.SourceDetected, AntigravityIdentity: identity}

	launch, command, err := prepareOwnedLaunch(spec)
	if err != nil {
		t.Fatal(err)
	}
	defer launch.cleanup()
	startInOwnedView(t, command, true)
	if _, err := launch.await(5 * time.Second); err != nil {
		t.Fatalf("unchanged launcher: %v", err)
	}
	if err := launch.admit(); err != nil {
		t.Fatalf("unchanged launcher admit: %v", err)
	}
	waitForFile(t, marker)

	replaceLauncher(t, launcher, marker)
	launch2, command2, err := prepareOwnedLaunch(spec)
	if err != nil {
		t.Fatal(err)
	}
	defer launch2.cleanup()
	startInOwnedView(t, command2, true)
	_, err = launch2.await(5 * time.Second)
	var typed *rt.APIError
	if !errors.As(err, &typed) || typed.Code != rt.CodeProviderExecutableInvalid {
		t.Fatalf("await = %v, want typed Installed identity refusal", err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(marker + ".updated"); err == nil {
		t.Fatal("refused bootstrap ran the updated launcher")
	}
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		}
	}
	t.Fatalf("%s never appeared", path)
}
