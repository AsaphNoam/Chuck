package release

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestProviderFreeInstallerTakesWriterOwnershipOnce(t *testing.T) {
	withTarget(t, "linux-amd64")
	l := NewLayout(filepath.Join(t.TempDir(), "root"))
	oldArchive, old := releaseFrom(t, buildFakeVersion(t, t.TempDir(), "1.0.0"), "1.0.0")
	if _, err := l.Install(oldArchive, old); err != nil {
		t.Fatal(err)
	}
	oldWriter, err := l.SelectedWriter()
	if err != nil {
		t.Fatal(err)
	}
	dir := buildFakeVersion(t, t.TempDir(), "2.0.0")
	for _, scope := range []string{"@anthropic-ai", "@openai"} {
		if err := os.RemoveAll(filepath.Join(dir, "runtime", "node_modules", scope)); err != nil {
			t.Fatal(err)
		}
	}
	m, err := ReadInternalManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	m.Layout = "installed-providers-v1"
	delete(m.Components, "claude")
	delete(m.Components, "codex")
	if err := WriteInternalManifest(dir, m); err != nil {
		t.Fatal(err)
	}
	incoming := filepath.Join(dir, "libexec", "chuck")
	if err := os.WriteFile(incoming, []byte("#!/bin/sh\n# new writer\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	archive, manifest := releaseFrom(t, dir, "2.0.0")
	lock, err := l.Lock()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Release() })
	interruptedArchive, interrupted := releaseFrom(t, buildFakeVersion(t, t.TempDir(), "1.1.0"), "1.1.0")
	name, err := l.StageArchive(interruptedArchive, interrupted)
	if err != nil {
		t.Fatal(err)
	}
	before, err := l.committedPair()
	if err != nil {
		t.Fatal(err)
	}
	after, err := l.checkedPair(name, before.Current.Name)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeReleaseRecord(l.statePath("intent.json"), releaseIntent{Before: before, After: after}); err != nil {
		t.Fatal(err)
	}
	if err := l.publishEffectivePointer("current", name); err != nil {
		t.Fatal(err)
	}
	withExecutable(t, oldWriter)
	if allowed, err := l.CanInstallProviderFreeWithLock(archive, manifest); err == nil || allowed {
		t.Fatalf("mismatched executable: %t, %v", allowed, err)
	}
	withExecutable(t, incoming)
	if allowed, err := l.CanInstallProviderFreeWithLock(archive, manifest); err != nil || !allowed {
		t.Fatalf("verified first transition: %t, %v", allowed, err)
	}
	if _, err := l.InstallWithLock(archive, manifest); !errors.Is(err, ErrRecovered) {
		t.Fatalf("pending intent must settle before a new transition: %v", err)
	}
	if _, err := os.Stat(l.VersionDir("chuck-2.0.0-linux-amd64")); !os.IsNotExist(err) {
		t.Fatalf("new release was staged during recovery: %v", err)
	}
	if _, err := l.InstallWithLock(archive, manifest); err != nil {
		t.Fatal(err)
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	writer, err := l.SelectedWriter()
	if err != nil || writer == oldWriter {
		t.Fatalf("writer after transition: %s, %v", writer, err)
	}
	if err := l.Rollback(); err != nil {
		t.Fatal(err)
	}
	if got, err := l.SelectedWriter(); err != nil || got != writer {
		t.Fatalf("writer after rollback: %s, %v", got, err)
	}
	withExecutable(t, writer)
	if running, err := l.RunningWriter(); err != nil || !running {
		t.Fatalf("writer after restart: %t, %v", running, err)
	}
	if _, err := l.Install(archive, manifest); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := l.Current(); err != nil || !ok || got != "chuck-2.0.0-linux-amd64" {
		t.Fatalf("current after forward update: %s, %t, %v", got, ok, err)
	}
}
