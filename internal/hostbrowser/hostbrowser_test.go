package hostbrowser

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOpenDesktopOutcomes(t *testing.T) {
	bin := t.TempDir()
	opened := filepath.Join(bin, "opened")
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	t.Setenv("OPENED", opened)
	opener := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, "xdg-open"), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	session := func(display, ssh string) {
		t.Setenv("DISPLAY", display)
		t.Setenv("WAYLAND_DISPLAY", "")
		t.Setenv("SSH_CONNECTION", ssh)
	}
	const url = "http://127.0.0.1:5000/"

	opener(`printf %s "$1" > "$OPENED"`)
	session("", "")
	if err := openDesktop(url, time.Second); !errors.Is(err, ErrNoDesktop) {
		t.Fatalf("headless: %v", err)
	}
	session(":10", "10.0.0.2 50000 10.0.0.1 22")
	if err := openDesktop(url, time.Second); !errors.Is(err, ErrNoDesktop) {
		t.Fatalf("SSH session: %v", err)
	}
	if _, err := os.Stat(opened); err == nil {
		t.Fatal("ran an opener without a local desktop")
	}
	session(":0", "")
	if err := openDesktop(url, 5*time.Second); err != nil {
		t.Fatalf("desktop: %v", err)
	}
	if got, _ := os.ReadFile(opened); string(got) != url {
		t.Fatalf("opener received %q", got)
	}
	opener("exit 3")
	if err := openDesktop(url, 5*time.Second); err == nil || errors.Is(err, ErrUnconfirmed) {
		t.Fatalf("failed opener: %v", err)
	}
	opener("exec sleep 2")
	start := time.Now()
	if err := openDesktop(url, 100*time.Millisecond); !errors.Is(err, ErrUnconfirmed) {
		t.Fatalf("stuck opener: %v", err)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("stuck opener blocked the caller for %s", waited)
	}
}
