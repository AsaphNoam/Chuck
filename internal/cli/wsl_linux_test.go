package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// FS-10.A20: test the release installer and stable shim with a custom port.
// A WSLg display must not cause browser automation.
func TestWSLDashboard(t *testing.T) {
	h := newUbuntuHost(t)
	h.extraEnv = []string{"WSL_DISTRO_NAME=Ubuntu-test", "DISPLAY=:0"}
	writeBootstrapCommand(t, h.bin, "xdg-open", `echo called > "$HOME/opened"`)
	out := h.installTTY("", "--version", "1.0.0", "--no-start")
	if strings.Contains(out, "Windows browser") || h.dashboardPID() != 0 {
		t.Fatalf("no-start: %s", out)
	}
	check := func(out string) {
		t.Helper()
		h.want(out, fmt.Sprintf("http://127.0.0.1:%d/", h.port), "Windows browser", "dashboard open", "forwarding", "--port")
		if strings.Contains(out, "ssh -N") || strings.Contains(out, "Opening") {
			t.Fatalf("desktop or remote instructions: %s", out)
		}
		if _, err := os.Stat(filepath.Join(h.home, "opened")); !os.IsNotExist(err) {
			t.Fatal("called browser opener")
		}
	}
	check(h.installTTY("n\n", "--version", "1.0.0"))
	check(h.mustChuck("dashboard", "open"))
	h.extraEnv = []string{"WSL_INTEROP=/run/WSL/test"}
	check(h.mustChuck("dashboard", "open"))
	address := fmt.Sprintf("http://127.0.0.1:%d/", h.port)
	h.want(h.mustChuck("dashboard", "start", "--detach"), address, "Windows browser", "dashboard open")
	h.mustChuck("dashboard", "stop")
	h.want(h.mustChuck("dashboard", "start", "--detach"), address, "Windows browser", "dashboard open")
}

// FS-10.A21: the login-only override must also stay inside Ubuntu.
func TestWSLLoginOverride(t *testing.T) {
	t.Setenv("WSL_DISTRO_NAME", "Ubuntu-test")
	paths := hermeticProviders(t)
	dir := t.TempDir()
	win := filepath.Join(dir, "login.exe")
	if err := os.WriteFile(win, []byte("#!/bin/sh\ntouch \"$0.called\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "login")
	if err := os.Symlink(win, link); err != nil {
		t.Fatal(err)
	}
	const key = "CHUCK_CLAUDE_LOGIN_CMD"
	for _, command := range []string{win, link, "/mnt/c/npm/login"} {
		t.Setenv(key, command)
		if out, err := runAuthCmd(t, "claude"); !errors.Is(err, errAuthFailed) || !strings.Contains(out, "Linux executable") {
			t.Fatalf("%s: %v %s", command, err, out)
		}
	}
	linux := filepath.Dir(paths["claude"])
	if err := os.Symlink(paths["claude"], filepath.Join(linux, "login")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+linux+":/usr/bin")
	t.Setenv(key, "login marker")
	if out, err := runAuthCmd(t, "claude"); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if got, err := os.ReadFile(filepath.Join(linux, "login.argv")); err != nil || !strings.HasSuffix(string(got), " marker\n") {
		t.Fatalf("Linux login: %v %q", err, got)
	}
	for _, path := range []string{link, win} {
		if _, err := os.Stat(path + ".called"); !os.IsNotExist(err) {
			t.Fatal("ran Windows login")
		}
	}
}
