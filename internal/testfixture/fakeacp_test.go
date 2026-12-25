package testfixture

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFakeACPUnused(t *testing.T) {
	var fixture FakeACP
	t.Setenv("TMPDIR", t.TempDir())
	if err := fixture.Close(); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(os.TempDir()); err != nil || len(entries) != 0 {
		t.Fatalf("unused fixture allocated resources: %v, %v", entries, err)
	}
}

func TestFakeACPCopiesSurviveOtherTests(t *testing.T) {
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	var fixture FakeACP
	t.Cleanup(func() {
		if err := fixture.Close(); err != nil {
			t.Error(err)
		}
	})

	var original, readerCopy []byte
	t.Run("concurrent first callers", func(t *testing.T) {
		for _, name := range []string{"writer", "reader"} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				path := fixture.Copy(t)
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				if filepath.Base(path) != "fakeacp" || info.Mode().Perm()&0o100 == 0 {
					t.Fatalf("fixture %q has mode %v", path, info.Mode())
				}
				if name == "writer" {
					original = readFixture(t, path)
					if err := os.WriteFile(path, []byte("modified"), 0o600); err != nil {
						t.Fatal(err)
					}
					return
				}
				readerCopy = readFixture(t, path)
			})
		}
	})
	path := fixture.Copy(t)
	if !bytes.Equal(readerCopy, original) {
		t.Fatal("concurrent reader did not get the original executable")
	}
	if content := readFixture(t, path); len(original) == 0 || !bytes.Equal(content, original) {
		t.Fatal("later caller did not get the original executable")
	}
	suiteDirs, err := filepath.Glob(filepath.Join(temp, "chuck-fakeacp-*"))
	if err != nil || len(suiteDirs) != 1 {
		t.Fatalf("fixture build directories: %v, %v", suiteDirs, err)
	}
	if err := fixture.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(suiteDirs[0]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("suite fixture still present after Close: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("suite cleanup removed a private copy: %v", err)
	}
}

func TestFakeACPRetainsBuildFailure(t *testing.T) {
	dir := t.TempDir()
	goPath := filepath.Join(dir, "go")
	if err := os.WriteFile(goPath, []byte("#!/bin/sh\nprintf 'fixture build diagnostic\\n' >&2\nexit 42\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	var fixture FakeACP
	t.Cleanup(func() {
		if err := fixture.Close(); err != nil {
			t.Error(err)
		}
	})
	_, first := fixture.copy(t.TempDir())
	if first == nil || !strings.Contains(first.Error(), "fixture build diagnostic") {
		t.Fatalf("missing build diagnostic: %v", first)
	}
	if err := os.Remove(goPath); err != nil {
		t.Fatal(err)
	}
	_, later := fixture.copy(t.TempDir())
	if later != first {
		t.Fatalf("later caller received %v, want %v", later, first)
	}
}

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
