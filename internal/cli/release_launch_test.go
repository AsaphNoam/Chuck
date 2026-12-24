package cli

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/config"
	"github.com/AsaphNoam/Chuck/internal/hooks"
)

// olderDashboard gives a Chuck home a live dashboard from another release: its
// own hook bytes, and a provider catalog this release would import.
func olderDashboard(t *testing.T) (home string, port int) {
	t.Helper()
	user := t.TempDir()
	home = filepath.Join(user, ".chuck")
	t.Setenv("HOME", user)
	t.Setenv("CHUCK_HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(user, ".codex"))
	store, err := config.New()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.EnsureLayout(); err != nil {
		t.Fatal(err)
	}
	if err := store.SeedIfAbsent(); err != nil {
		t.Fatal(err)
	}
	if err := hooks.Install(home); err != nil {
		t.Fatal(err)
	}
	scripts, err := os.ReadDir(hooks.Dir(home))
	if err != nil || len(scripts) == 0 {
		t.Fatalf("no hooks: %v", err)
	}
	for _, script := range scripts {
		if err := os.WriteFile(filepath.Join(hooks.Dir(home), script.Name()), []byte("#!/bin/sh\n# earlier release\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.WriteBackends(config.BackendsConfig{Version: 2, Backends: map[string]config.Backend{
		"claude": {Type: "claude-acp", AutoSyncModels: true, DefaultModel: "sonnet",
			Models: map[string]config.Model{"sonnet": {Name: "Claude Sonnet", Model: "sonnet"}}},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(user, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(user, ".claude", "settings.json"), []byte(`{"availableModels":["opus"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"status":"ok","version":"0.0.1"}`)
	}))
	t.Cleanup(srv.Close)
	port = srv.Listener.Addr().(*net.TCPAddr).Port
	if err := writePidfile(home, pidInfo{PID: os.Getpid(), Port: port}); err != nil {
		t.Fatal(err)
	}
	// No browser may open from a test.
	bin := t.TempDir()
	writeBootstrapCommand(t, bin, "open", "exit 0")
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	return home, port
}

// Looking for a dashboard belongs to no release's startup: the one already
// running keeps its hooks and catalogs, whether a reinstall or a second start
// finds it (FS-10.R33, TS-06.R43, INV §15).
func TestFindingALiveDashboardWritesNothing(t *testing.T) {
	home, port := olderDashboard(t)
	before := homeState(t, home)
	var out bytes.Buffer
	root := NewRootCmd()
	root.SetOut(&out)
	root.SetArgs([]string{"release", "launch", "--command", "/app/bin/chuck"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "already running: Chuck 0.0.1") {
		t.Errorf("port %d not reported:\n%s", port, out.String())
	}
	if after := homeState(t, home); after != before {
		t.Errorf("release launch changed the Chuck home:\n%s\nwas\n%s", after, before)
	}

	for _, args := range [][]string{{"dashboard", "start"}, {"dashboard", "start", "--detach"}} {
		root := NewRootCmd()
		root.SetArgs(args)
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		if after := homeState(t, home); after != before {
			t.Errorf("%v changed the Chuck home:\n%s\nwas\n%s", args, after, before)
		}
	}
}

// A home that holds only the record of a live process stays exactly as it was:
// no layout, no log, no tightened mode. On Ubuntu a process that does not
// answer as Chuck is refused without giving its address.
func TestStartingBesideARecordedProcessPreparesNothing(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	if err := os.Mkdir(home, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CHUCK_HOME", home)
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := silent.Addr().(*net.TCPAddr).Port
	_ = silent.Close()
	if err := writePidfile(home, pidInfo{PID: os.Getpid(), Port: port}); err != nil {
		t.Fatal(err)
	}
	before := homeState(t, home)
	for _, args := range [][]string{{"dashboard", "start"}, {"dashboard", "start", "--detach"}} {
		root := NewRootCmd()
		root.SetArgs(args)
		err := root.Execute()
		if goruntime.GOOS == "linux" {
			if err == nil || !strings.Contains(err.Error(), "did not answer as Chuck") || strings.Contains(err.Error(), "http://") {
				t.Errorf("%v: %v", args, err)
			}
		} else if err != nil {
			t.Error(err)
		}
		if after := homeState(t, home); after != before {
			t.Errorf("%v changed the Chuck home:\n%s\nwas\n%s", args, after, before)
		}
	}
}

// An unreadable record of a dashboard is reported without preparing the home.
func TestReleaseLaunchLeavesAnUnreadableRecordAlone(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CHUCK_HOME", home)
	if err := os.WriteFile(pidfilePath(home), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := homeState(t, home)
	var out bytes.Buffer
	root := NewRootCmd()
	root.SetOut(&out)
	root.SetArgs([]string{"release", "launch", "--command", "/app/bin/chuck"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "unreadable") || homeState(t, home) != before {
		t.Errorf("output %q, home:\n%s", out.String(), homeState(t, home))
	}
}
