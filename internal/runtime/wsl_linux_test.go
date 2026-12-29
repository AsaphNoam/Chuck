package runtime

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/backend"
	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
)

// FS-10.A21: the source-build adapter must run the filtered result, not
// perform another PATH search when constructing exec.Cmd.
func TestWSLAdapterStart(t *testing.T) {
	t.Setenv("WSL_DISTRO_NAME", "Ubuntu-test")
	t.Setenv(providerexec.RuntimeRootEnv, "")
	first, linux := t.TempDir(), t.TempDir()
	t.Setenv("PATH", first+":"+linux)
	ad, _ := backend.For("codex-acp")
	win := filepath.Join(first, "adapter.exe")
	if err := os.WriteFile(win, []byte("#!/bin/sh\necho windows\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(win, filepath.Join(first, "codex-acp")); err != nil {
		t.Fatal(err)
	}
	c := &ChatRuntime{}
	spec := LaunchSpec{ProviderExecutable: filepath.Join(linux, "codex")}
	if _, err := c.spawnCmd(ad, spec); err == nil {
		t.Fatal("accepted a Windows-only adapter")
	}
	if err := os.WriteFile(filepath.Join(linux, "codex-acp"), []byte("#!/bin/sh\necho linux\n"), 0755); err != nil {
		t.Fatal(err)
	}
	cmd, err := c.spawnCmd(ad, spec)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.Output(); err != nil || string(out) != "linux\n" {
		t.Fatalf("adapter: %q %v", out, err)
	}
}
