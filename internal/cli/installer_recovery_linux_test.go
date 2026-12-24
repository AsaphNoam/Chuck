package cli

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/release"
)

func (h *ubuntuHost) mustInstall(version string) {
	h.t.Helper()
	if out, err := h.install("--version", version, "--non-interactive"); err != nil {
		h.t.Fatalf("install %s: %v\n%s", version, err, out)
	}
}

func (h *ubuntuHost) state(name string) string { return filepath.Join(h.app, "release-state", name) }

// --no-start asks nothing even on a terminal where the command is not on PATH
// (FS-10.R31, A17). Nothing is typed, so a prompt would never finish.
func TestUbuntuNoStartAsksNothing(t *testing.T) {
	h := newUbuntuHost(t)
	out := h.installTTY("", "--version", "1.0.0", "--no-start")
	h.want(out, "is not on your PATH", `Start Chuck when ready: "`+filepath.Join(h.app, "bin/chuck")+`" dashboard start --detach`)
	if strings.Contains(out, "[y/N]") || h.dashboardPID() != 0 {
		t.Errorf("prompted or started:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(h.home, ".bashrc")); !os.IsNotExist(err) {
		t.Error("wrote a shell profile")
	}
}

// The dashboard an install starts is the one it activated, even when another
// update commits first (TS-06.R43). The PATH question holds the install at
// exactly that point.
func TestUbuntuInstallLaunchesWhatItActivated(t *testing.T) {
	h := newUbuntuHost(t)
	install := h.startTTY("--version", "1.0.0")
	install.waitFor("[y/N]")
	h.want(h.mustChuck("update", "--yes"), "updated 1.0.0 -> 2.0.0")
	install.answer("n\n")
	h.want(install.finish(), "The Chuck 1.0.0 dashboard is running on port "+strconv.Itoa(h.port))
	if h.pair() != "2.0.0,1.0.0" || h.healthVersion(h.port) != "1.0.0" {
		t.Fatalf("pair %s, health %s", h.pair(), h.healthVersion(h.port))
	}
}

// A slow start is waited for, and the browser opens only once Chuck answers
// (FS-10.R31, TS-06.R43).
func TestUbuntuInstallWaitsForADelayedDashboard(t *testing.T) {
	h := newUbuntuHost(t)
	unpacked := t.TempDir()
	name := release.VersionDirName("1.0.0")
	if out, err := exec.Command("tar", "-xzf", filepath.Join(h.releaseDir("1.0.0"), release.HostTarget().ArchiveName("1.0.0")),
		"-C", unpacked).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	const delay = 3 * time.Second
	slow := `#!/bin/bash
case " $* " in *" --__daemon "*) sleep ` + strconv.Itoa(int(delay.Seconds())) + ` ;; esac
exec -a "$0" "` + filepath.Join(unpacked, name, "libexec/chuck") + `" "$@"
`
	archive, manifest := buildArchiveWith(t, "1.0.0", []byte(slow), false)
	h.publish("1.0.0", archive, manifest)
	h.extraEnv = []string{"DISPLAY=:0"}
	writeBootstrapCommand(t, h.bin, "xdg-open", `/usr/bin/curl -fsS "$1"api/health > "$HOME/opened"`)
	start := time.Now()
	out := h.installTTY("n\n", "--version", "1.0.0")
	h.want(out, "The Chuck 1.0.0 dashboard is running")
	if strings.Contains(out, "Retry with") || time.Since(start) < delay {
		t.Errorf("did not wait for the dashboard (%s):\n%s", time.Since(start), out)
	}
	if got := h.healthVersion(h.port); got != "1.0.0" {
		t.Fatalf("dashboard version: %s", got)
	}
	if h.wslKernel() {
		h.wantManual(out)
		return
	}
	h.want(out, "Opening http://")
	if got, _ := os.ReadFile(filepath.Join(h.home, "opened")); !strings.Contains(string(got), `"version":"1.0.0"`) {
		t.Errorf("the browser opened before Chuck answered: %q", got)
	}
}

// A distribution upgraded out of support, and a source command aimed at the
// Chuck home, change nothing, whether or not recovery is pending (FS-10.R30,
// TS-06.R40, R42).
func TestUbuntuRefusesUpdatesBeforeChanging(t *testing.T) {
	h := newUbuntuHost(t)
	h.mustInstall("1.0.0")
	h.mustInstall("2.0.0")
	setOSRelease(t, "25.10")
	for _, pending := range []bool{false, true} {
		if pending {
			if err := os.WriteFile(h.state("intent.json"), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chmod(filepath.Join(h.app, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		before := homeState(t, h.app)
		for _, flag := range []string{"--yes", "--rollback"} {
			if out, err := h.chuck("update", flag); err == nil || !strings.Contains(out, "detected ubuntu 25.10") {
				t.Errorf("update %s, pending %t: %v\n%s", flag, pending, err, out)
			}
		}
		if out, err := h.chuck("update", "--check"); pending && (err != nil || !strings.Contains(out, "pending release recovery")) {
			t.Errorf("--check: %v\n%s", err, out)
		}
		if after := homeState(t, h.app); after != before {
			t.Errorf("pending %t: a refusal changed the installation", pending)
		}
	}

	setOSRelease(t, "24.04")
	source := exec.Command(filepath.Join(h.app, "versions", release.VersionDirName("1.0.0"), "libexec/chuck"), "update", "--rollback")
	data, err := os.ReadFile(source.Path)
	if err != nil {
		t.Fatal(err)
	}
	source.Path = filepath.Join(t.TempDir(), "chuck") // outside any application root
	if err := os.WriteFile(source.Path, data, 0o755); err != nil {
		t.Fatal(err)
	}
	source.Env = append(h.env(), "CHUCK_APP_ROOT="+h.chuckHome)
	before := homeState(t, h.chuckHome)
	if out, err := source.CombinedOutput(); err == nil || !strings.Contains(string(out), "overlaps the Chuck home") {
		t.Errorf("source command: %v\n%s", err, out)
	}
	if after := homeState(t, h.chuckHome); after != before {
		t.Errorf("source command changed the Chuck home:\n%s", after)
	}
}

// The real writer, killed on either side of its commit point, leaves one
// recoverable selection. Checking reports it without changing anything, and the
// next request settles it without applying another transition (FS-10.R29, A19,
// TS-06.R39).
func TestUbuntuWriterKilledAroundItsCommit(t *testing.T) {
	h := newUbuntuHost(t)
	h.mustInstall("1.0.0")
	h.mustInstall("2.0.0")
	saved := filepath.Join(t.TempDir(), "state")
	copyTree := func(from, to string) {
		t.Helper()
		if err := os.RemoveAll(to); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("cp", "-a", from, to).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	copyTree(h.state(""), saved)
	pending := func() bool { _, err := os.Lstat(h.state("intent.json")); return err == nil }
	current := func() string { target, _ := os.Readlink(h.state("current")); return filepath.Base(target) }
	committed := release.VersionDirName("1.0.0")

	for _, tc := range []struct {
		name, settled string
		reached       func() bool
		landed        func() bool
	}{
		{"before commit", "2.0.0,1.0.0", pending, func() bool { return pending() && current() != committed }},
		{"after commit", "1.0.0,2.0.0", func() bool { return current() == committed }, func() bool { return pending() && current() == committed }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The kill races the writer's next step, so try until it lands on
			// this side of the commit.
			hit := false
			for try := 0; try < 60 && !hit; try++ {
				copyTree(saved, h.state(""))
				cmd := exec.Command(filepath.Join(h.app, "bin/chuck"), "update", "--rollback")
				cmd.Env = h.env()
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				done := make(chan struct{})
				go func() { _ = cmd.Wait(); close(done) }()
				for running := true; running && !tc.reached(); {
					select {
					case <-done:
						running = false
					default:
					}
				}
				_ = cmd.Process.Kill()
				<-done
				hit = tc.landed()
			}
			if !hit {
				t.Fatal("never stopped the writer there")
			}
			before := homeState(t, h.state(""))
			h.want(h.mustChuck("update", "--check"), "pending release recovery")
			if homeState(t, h.state("")) != before {
				t.Error("--check changed the pending state")
			}
			h.want(h.mustChuck("update", "--rollback"), "Release recovery completed")
			if h.pair() != tc.settled || pending() {
				t.Fatalf("settled %s, pending %t; want %s", h.pair(), pending(), tc.settled)
			}
		})
	}

	// A result nobody saw is read back from the selection, not guessed.
	copyTree(saved, h.state(""))
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	lost := exec.Command(filepath.Join(h.app, "bin/chuck"), "update", "--rollback")
	lost.Env, lost.Stdout, lost.Stderr = h.env(), w, w
	_ = lost.Run()
	w.Close()
	h.want(h.mustChuck("update", "--check"), "1.0.0 -> 2.0.0")
	if h.pair() != "1.0.0,2.0.0" || pending() {
		t.Fatalf("after a lost result: %s, pending %t", h.pair(), pending())
	}
}

// When the installer dies while the stable writer is working for it, the
// writer keeps every contender out until it finishes (TS-06.R42, R44). The
// manifest is a FIFO, which holds the real writer at a known point.
func TestUbuntuWriterKeepsTheLockWhenItsInstallerDies(t *testing.T) {
	h := newUbuntuHost(t)
	h.mustInstall("1.0.0")
	work := t.TempDir()
	archive := filepath.Join(h.releaseDir("2.0.0"), release.HostTarget().ArchiveName("2.0.0"))
	if out, err := exec.Command("tar", "-xzf", archive, "-C", work).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	manifest, err := os.ReadFile(filepath.Join(h.releaseDir("2.0.0"), release.HostTarget().Manifest))
	if err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(work, "manifest")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	// feed waits for a reader, so it also proves one has the manifest open.
	feed := func(who string) {
		t.Helper()
		var f *os.File
		eventually(t, 20*time.Second, who+" reading the manifest", func() bool {
			f, err = os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0)
			return err == nil
		})
		if _, err := f.Write(manifest); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	log, err := os.Create(filepath.Join(work, "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	installer := exec.Command("bash", "-c", `exec 9<>"$1"; flock -n 9 || exit 9
"$2" release install --archive "$3" --manifest "$4" --lock-fd 9; echo finished`, "bash",
		filepath.Join(h.app, "install.lock"), filepath.Join(work, release.VersionDirName("2.0.0"), "libexec/chuck"), archive, fifo)
	installer.Env = append(h.env(), "CHUCK_APP_ROOT="+h.app)
	installer.Stdout, installer.Stderr = log, log
	if err := installer.Start(); err != nil {
		t.Fatal(err)
	}
	feed("the installer")

	writer, parent := 0, 0
	eventually(t, 20*time.Second, "the stable writer", func() bool {
		writer, parent = processRunning(h.state("writer-"))
		return writer != 0
	})
	defer func() { _ = syscall.Kill(writer, syscall.SIGKILL) }()
	for _, pid := range []int{parent, installer.Process.Pid} {
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
			t.Fatalf("kill %d: %v", pid, err)
		}
	}
	_ = installer.Wait()
	layout := release.NewLayout(h.app)
	if _, err := layout.Lock(); !errors.Is(err, release.ErrLocked) {
		t.Fatalf("the lock was free while the writer ran: %v", err)
	}
	if out, err := h.chuck("update", "--yes"); err == nil || !strings.Contains(out, "in progress") {
		t.Fatalf("a contending update ran: %v\n%s", err, out)
	}
	if h.pair() != "1.0.0,-" {
		t.Fatalf("pair changed early: %s", h.pair())
	}
	feed("the writer")
	eventually(t, 20*time.Second, "the writer finishing", func() bool {
		lk, err := layout.Lock()
		if err == nil {
			_ = lk.Release()
		}
		return err == nil
	})
	if h.pair() != "2.0.0,1.0.0" {
		_, _ = log.Seek(0, io.SeekStart)
		body, _ := io.ReadAll(log)
		t.Fatalf("pair %s\n%s", h.pair(), body)
	}
}

// processRunning finds the process executing a file with this path prefix, and
// its parent.
func processRunning(prefix string) (pid, parent int) {
	links, _ := filepath.Glob("/proc/[0-9]*/exe")
	for _, link := range links {
		if exe, err := os.Readlink(link); err != nil || !strings.HasPrefix(exe, prefix) {
			continue
		}
		stat, err := os.ReadFile(filepath.Join(filepath.Dir(link), "stat"))
		if err != nil {
			continue
		}
		pid, _ = strconv.Atoi(filepath.Base(filepath.Dir(link)))
		// The fields after the parenthesized command are state and parent.
		fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
		parent, _ = strconv.Atoi(fields[1])
		return pid, parent
	}
	return 0, 0
}
