package providerexec

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/wsl"
)

// FS-10.A21: model an extensionless npm shim on a drive mount and a Linux
// symlink to it, ahead of the real provider. No mounted drive is required.
func TestWSLDriveDiscovery(t *testing.T) {
	drive, links, linux := t.TempDir(), t.TempDir(), t.TempDir()
	drive, err := filepath.EvalSymlinks(drive)
	if err != nil {
		t.Fatal(err)
	}
	shim := writeExe(t, filepath.Join(drive, "codex"))
	link := filepath.Join(links, "codex")
	if err := os.Symlink(shim, link); err != nil {
		t.Fatal(err)
	}
	valid := writeExe(t, filepath.Join(linux, "codex"))
	drives := wsl.Drives{drive}
	if !windowsLauncher(link, drives) || !windowsLauncher(shim, drives) {
		t.Fatal("accepted a mounted override")
	}
	if got := lookPath("codex", []string{drive, links, linux}, "", drives); got != valid {
		t.Fatalf("selected %q", got)
	}
}

// FS-10.A21: exercise the production environment boundary and actual commands.
func TestWSLSelection(t *testing.T) {
	t.Setenv("WSL_DISTRO_NAME", "fixture")
	if !wsl.Active() {
		t.Skip("Linux host required")
	}
	root, linux := fixture(t)
	first := t.TempDir()
	win := writeExe(t, filepath.Join(first, "windows.EXE"))
	for _, name := range []string{"codex", "agy", "codex-acp"} {
		if err := os.Symlink(win, filepath.Join(first, name)); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(linux, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho linux-$0\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	pathEnv := "/mnt/c/npm:" + first + ":" + linux
	t.Setenv("PATH", pathEnv)
	in := Input{BackendType: "codex-acp", ProcessEnv: []string{"PATH=" + pathEnv, RuntimeRootEnv + "=" + root}}
	check := func(path, name string) {
		t.Helper()
		if path != filepath.Join(linux, name) {
			t.Fatalf("selected %q for %s", path, name)
		}
		if out, err := exec.Command(path).Output(); err != nil || string(out) != "linux-"+path+"\n" {
			t.Fatalf("%s: %q %v", name, out, err)
		}
	}
	sel, _ := Resolve(in)
	check(sel.Path, "codex")
	in.ModelEnv = map[string]string{"CODEX_PATH": "codex"}
	sel, _ = Resolve(in)
	check(sel.Path, "codex")
	for _, value := range []string{win, filepath.Join(first, "codex"), "/mnt/c/npm/codex", "codex.exe", `C:\bin\codex`} {
		in.ModelEnv["CODEX_PATH"] = value
		if sel, _ := Resolve(in); sel.State != StateInvalid || sel.Source != SourceModel || sel.Path != "" {
			t.Fatalf("override %q: %+v", value, sel)
		}
	}
	in.Mode = "bundled"
	if sel, _ := Resolve(in); !sel.Available() || sel.Path != BundledPath(root, "codex") {
		t.Fatalf("bundle: %+v", sel)
	}
	in.Mode, in.BackendType = "", "antigravity-acp"
	sel, _ = ResolveAdapter(in)
	check(sel.Path, "agy")
	path, err := LookCommand("codex-acp")
	if err != nil {
		t.Fatal(err)
	}
	check(path, "codex-acp")
	if os.Getenv("PATH") != pathEnv {
		t.Fatal("changed PATH")
	}
}

func TestUnknownDriveMounts(t *testing.T) {
	root, _ := fixture(t)
	drive, links := t.TempDir(), t.TempDir()
	for _, name := range []string{"codex", "agy", "login"} {
		shim := writeExe(t, filepath.Join(drive, name))
		if err := os.Symlink(shim, filepath.Join(links, name)); err != nil {
			t.Fatal(err)
		}
	}
	path := drive + ":" + links
	t.Setenv("PATH", path)
	old := windowsDrives
	defer func() { windowsDrives = old }()
	windowsDrives = func() (wsl.Drives, error) { return nil, io.ErrUnexpectedEOF }
	in := Input{BackendType: "codex-acp", ProcessEnv: []string{"PATH=" + path, RuntimeRootEnv + "=" + root}}
	for _, override := range []string{"", "codex", filepath.Join(links, "codex")} {
		in.ModelEnv = map[string]string{"CODEX_PATH": override}
		if sel, _ := Resolve(in); sel.State != StateInvalid || sel.Path != "" || sel.Problem == "" {
			t.Fatalf("unverified provider: %+v", sel)
		}
	}
	in.Mode = "bundled"
	if sel, _ := Resolve(in); !sel.Available() || sel.Path != BundledPath(root, "codex") {
		t.Fatalf("bundle: %+v", sel)
	}
	in.Mode, in.BackendType = "", "antigravity-acp"
	if sel, _ := ResolveAdapter(in); sel.State != StateInvalid || sel.Path != "" {
		t.Fatalf("unverified adapter: %+v", sel)
	}
	for _, name := range []string{"login", filepath.Join(links, "login")} {
		if selected, err := LookCommand(name); err == nil || selected != "" {
			t.Fatalf("unverified login: %q %v", selected, err)
		}
	}
}
