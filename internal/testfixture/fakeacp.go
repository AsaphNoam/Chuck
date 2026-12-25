// Package testfixture provides fixtures shared by Chuck's Go test binaries.
package testfixture

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

// FakeACP builds one standard ACP peer per test binary. Close must run after
// all tests finish. Each test owns the executable returned by Copy.
type FakeACP struct {
	once sync.Once
	dir  string
	err  error
}

func (f *FakeACP) Copy(t testing.TB) string {
	t.Helper()
	path, err := f.copy(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func (f *FakeACP) copy(dir string) (string, error) {
	f.once.Do(func() {
		f.dir, f.err = os.MkdirTemp("", "chuck-fakeacp-")
		if f.err != nil {
			return
		}
		cmd := exec.Command("go", "build", "-o", filepath.Join(f.dir, "fakeacp"),
			"github.com/AsaphNoam/Chuck/internal/runtime/testdata/fakeacp")
		if output, err := cmd.CombinedOutput(); err != nil {
			f.err = fmt.Errorf("build fakeacp: %w\n%s", err, output)
		}
	})
	if f.err != nil {
		return "", f.err
	}
	content, err := os.ReadFile(filepath.Join(f.dir, "fakeacp"))
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "fakeacp")
	if err := os.WriteFile(path, content, 0o755); err != nil {
		return "", err
	}
	return path, nil
}

func (f *FakeACP) Close() error {
	if f.dir == "" {
		return nil
	}
	return os.RemoveAll(f.dir)
}
