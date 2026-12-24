package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/AsaphNoam/Chuck/internal/release"
)

// ubuntuHost runs the shipped bootstrap and real Chuck binaries against a local
// release server. The provider payloads are inert; nothing else is simulated.
type ubuntuHost struct {
	t                    *testing.T
	assets               string // served as the GitHub release host
	bin                  string // curl redirected to the release server
	home, app, chuckHome string
	port                 int
	extraEnv             []string
}

func newUbuntuHost(t *testing.T) *ubuntuHost {
	t.Helper()
	if err := release.CheckHost(); err != nil {
		t.Skip(err)
	}
	work := t.TempDir()
	h := &ubuntuHost{t: t, assets: filepath.Join(work, "assets"), bin: filepath.Join(work, "bin"),
		home: filepath.Join(work, "home")}
	h.app, h.chuckHome = filepath.Join(h.home, ".local/share/chuck"), filepath.Join(h.home, ".chuck")
	for _, dir := range []string{h.assets, h.bin, h.chuckHome} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(h.assets)))
	t.Cleanup(srv.Close)
	realCurl, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("curl is a documented prerequisite")
	}
	writeBootstrapCommand(t, h.bin, "curl", `
echo "$*" >> `+filepath.Join(work, "curl.log")+`
n=$#
while [ "$n" -gt 0 ]; do
  a="$1"; shift; n=$((n-1))
  case "$a" in
    --proto) shift; n=$((n-1)); continue ;;
    https://github.com/*) a="`+srv.URL+`/${a#https://github.com/}" ;;
    https://api.github.com/*) a="`+srv.URL+`/${a#https://api.github.com/}" ;;
  esac
  set -- "$@" "$a"
done
exec `+realCurl+` "$@"`)
	h.port = freePort(t)
	h.setPort(h.port)
	for _, v := range []string{"1.0.0", "2.0.0"} {
		h.build(srv.URL, v)
	}
	t.Cleanup(func() { _, _ = h.chuck("dashboard", "stop") })
	return h
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func (h *ubuntuHost) setPort(port int) {
	h.t.Helper()
	path := filepath.Join(h.chuckHome, "config.json")
	cfg := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &cfg); err != nil {
			h.t.Fatal(err)
		}
	}
	cfg["port"] = port
	data, _ := json.Marshal(cfg)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		h.t.Fatal(err)
	}
}

func (h *ubuntuHost) releaseDir(version string) string {
	return filepath.Join(h.assets, release.DefaultRepo, "releases/download/v"+version)
}

// build links a real Chuck reporting version, reading releases from server,
// and publishes it. The latest release is whichever was published last.
func (h *ubuntuHost) build(server, version string) {
	h.t.Helper()
	binary := filepath.Join(h.t.TempDir(), "chuck")
	pkg := "github.com/AsaphNoam/Chuck/internal/"
	cmd := exec.Command("go", "build", "-tags", "sqlite_fts5", "-o", binary, "-ldflags",
		"-X "+pkg+"version.Version="+version+" -X "+pkg+"release.githubAPI="+server+" -X "+pkg+"release.githubWeb="+server, "../../cmd/chuck")
	if out, err := cmd.CombinedOutput(); err != nil {
		h.t.Fatalf("build: %v\n%s", err, out)
	}
	data, err := os.ReadFile(binary)
	if err != nil {
		h.t.Fatal(err)
	}
	archive, manifest := buildArchiveWith(h.t, version, data, false)
	h.publish(version, archive, manifest)
}

func (h *ubuntuHost) publish(version, archive, manifest string) {
	h.t.Helper()
	dir := h.releaseDir(version)
	latest := filepath.Join(h.assets, "repos", release.DefaultRepo, "releases")
	for _, d := range []string{dir, latest} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			h.t.Fatal(err)
		}
	}
	for src, dst := range map[string]string{archive: filepath.Base(archive), manifest: release.HostTarget().Manifest} {
		data, err := os.ReadFile(src)
		if err != nil {
			h.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, dst), data, 0o600); err != nil {
			h.t.Fatal(err)
		}
	}
	// One line each, as the bootstrap's grep and cut expect from GitHub.
	if err := os.WriteFile(filepath.Join(latest, "latest"), []byte("{\n  \"tag_name\": \"v"+version+"\"\n}\n"), 0o600); err != nil {
		h.t.Fatal(err)
	}
}

func (h *ubuntuHost) env() []string {
	return append([]string{"PATH=" + h.bin + ":/usr/bin:/bin", "HOME=" + h.home, "SHELL=/bin/bash", "LANG=C.UTF-8",
		// A leftover marker must never stand in for the lock.
		"CHUCK_INSTALL_LOCK_HELD=1"}, h.extraEnv...)
}

func (h *ubuntuHost) install(args ...string) (string, error) {
	cmd := exec.Command("bash", append([]string{"../../scripts/release/install.sh"}, args...)...)
	cmd.Env = h.env()
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// installTTY runs an interactive install and answers its prompts.
func (h *ubuntuHost) installTTY(answer string, args ...string) string {
	h.t.Helper()
	cmd := exec.Command("bash", append([]string{"../../scripts/release/install.sh"}, args...)...)
	cmd.Env = h.env()
	tty, err := pty.Start(cmd)
	if err != nil {
		h.t.Fatal(err)
	}
	defer tty.Close()
	_, _ = io.WriteString(tty, answer)
	var out bytes.Buffer
	copied := make(chan struct{})
	go func() { _, _ = io.Copy(&out, tty); close(copied) }()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err = <-done:
	case <-time.After(60 * time.Second):
		_ = cmd.Process.Kill()
		h.t.Fatalf("interactive install did not finish")
	}
	<-copied
	if err != nil {
		h.t.Fatalf("interactive install: %v\n%s", err, out.String())
	}
	return strings.ReplaceAll(out.String(), "\r\n", "\n")
}

func (h *ubuntuHost) chuck(args ...string) (string, error) {
	cmd := exec.Command(filepath.Join(h.app, "bin/chuck"), args...)
	cmd.Env = h.env()
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (h *ubuntuHost) mustChuck(args ...string) string {
	h.t.Helper()
	out, err := h.chuck(args...)
	if err != nil {
		h.t.Fatalf("chuck %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

// pair reads the writer's selection from disk, independently of Chuck.
func (h *ubuntuHost) pair() string {
	name := func(which string) string {
		target, err := os.Readlink(filepath.Join(h.app, "release-state", which))
		if err != nil {
			return "-"
		}
		return strings.TrimSuffix(strings.TrimPrefix(filepath.Base(target), "chuck-"), "-"+release.HostTarget().ID)
	}
	return name("current") + "," + name("previous")
}

func (h *ubuntuHost) want(got string, wants ...string) {
	h.t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			h.t.Errorf("output lacks %q:\n%s", w, got)
		}
	}
}

func (h *ubuntuHost) healthVersion(port int) string {
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/health", port))
	if err != nil {
		return err.Error()
	}
	defer resp.Body.Close()
	var body struct{ Version string }
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return body.Version
}

func (h *ubuntuHost) dashboardPID() int {
	info, _, _ := readPidfile(h.chuckHome)
	return info.PID
}

// The published flow on a real Ubuntu host (FS-10.A17, A19, TS-06.R44).
func TestUbuntuReleaseJourney(t *testing.T) {
	h := newUbuntuHost(t)
	sentinel := filepath.Join(h.chuckHome, "sentinel")
	profile := filepath.Join(h.home, ".bashrc")
	const profileBody = "# mine\n"
	for path, body := range map[string]string{sentinel: "keep", profile: profileBody} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	layout := release.NewLayout(h.app)
	lockFree := func() {
		t.Helper()
		lk, err := layout.Lock()
		if err != nil {
			t.Fatalf("install lock is still held: %v", err)
		}
		_ = lk.Release()
	}

	// Missing release, contention and a scripted install change nothing else.
	out, err := h.install("--version", "9.9.9", "--non-interactive")
	if err == nil {
		t.Fatal("installed a release that does not exist")
	}
	h.want(out, "has no Chuck build for "+release.HostTarget().ID)
	held, err := layout.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := h.install("--version", "1.0.0", "--non-interactive"); err == nil || strings.Contains(out, "Downloading") {
		t.Fatalf("installed while Go held the lock: %v\n%s", err, out)
	}
	_ = held.Release()
	out, err = h.install("--version", "1.0.0", "--non-interactive")
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	h.want(out, "Chuck 1.0.0 is installed.", "Start Chuck when ready")
	if h.pair() != "1.0.0,-" || h.dashboardPID() != 0 {
		t.Fatalf("scripted install: pair %s, dashboard %d", h.pair(), h.dashboardPID())
	}
	if body, _ := os.ReadFile(profile); string(body) != profileBody {
		t.Fatalf("scripted install edited the profile: %q", body)
	}
	h.want(h.mustChuck("--version"), "chuck version 1.0.0")
	if left, _ := filepath.Glob(filepath.Join(h.app, "staging", "*")); len(left) != 0 {
		t.Fatalf("staging leftovers: %v", left)
	}
	lockFree()

	// Interactive reinstall delegates to the stable writer over the inherited
	// lock, adds one consented PATH entry and confirms the dashboard.
	out = h.installTTY("y\n", "--version", "1.0.0")
	h.want(out, "The Chuck 1.0.0 dashboard is running on port "+strconv.Itoa(h.port),
		fmt.Sprintf("ssh -N -L 127.0.0.1:%d:127.0.0.1:%d", h.port, h.port))
	first := h.dashboardPID()
	if h.pair() != "1.0.0,-" || h.healthVersion(h.port) != "1.0.0" {
		t.Fatalf("after reinstall: pair %s, health %s", h.pair(), h.healthVersion(h.port))
	}
	lockFree() // the dashboard must not have inherited the lock
	login := exec.Command("bash", "-ic", "command -v chuck")
	login.Env = h.env()
	if got, _ := login.Output(); strings.TrimSpace(string(got)) != layout.ShimPath() {
		t.Fatalf("a new shell finds %q", got)
	}

	// An update leaves the live dashboard on its own release.
	h.want(h.mustChuck("update", "--check"), "1.0.0 -> 2.0.0")
	if h.pair() != "1.0.0,-" {
		t.Fatalf("--check changed the pair to %s", h.pair())
	}
	h.mustChuck("update", "--yes")
	if h.pair() != "2.0.0,1.0.0" || h.dashboardPID() != first || h.healthVersion(h.port) != "1.0.0" {
		t.Fatalf("after update: pair %s, dashboard %d (was %d), health %s", h.pair(), h.dashboardPID(), first, h.healthVersion(h.port))
	}

	// A prior dashboard is reported as itself, on its actual port.
	h.setPort(freePort(t))
	out = h.installTTY("n\n", "--version", "2.0.0")
	h.want(out, fmt.Sprintf("already running: Chuck 1.0.0 on port %d", h.port), "dashboard stop", "--port "+strconv.Itoa(h.port))
	if strings.Contains(out, "The Chuck 2.0.0 dashboard is running") || h.dashboardPID() != first {
		t.Fatalf("attributed the prior dashboard to 2.0.0:\n%s", out)
	}
	if body, _ := os.ReadFile(profile); strings.Count(string(body), "# Added by Chuck installer") != 1 {
		t.Fatalf("profile entries:\n%s", body)
	}
	h.setPort(h.port)
	h.mustChuck("dashboard", "stop")
	h.mustChuck("dashboard", "start", "--detach")
	for deadline := time.Now().Add(15 * time.Second); h.healthVersion(h.port) != "2.0.0"; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("after restart: %s", h.healthVersion(h.port))
		}
	}

	h.want(h.mustChuck("update", "--rollback"), "rolled back to 1.0.0")
	if h.pair() != "1.0.0,2.0.0" {
		t.Fatalf("after rollback: %s", h.pair())
	}

	// A crossed manifest and corrupt bytes leave the pair alone.
	archive, manifest := buildArchive(t, "3.0.0")
	h.publish("3.0.0", archive, manifest)
	served := filepath.Join(h.releaseDir("3.0.0"), release.HostTarget().Manifest)
	good, _ := os.ReadFile(served)
	for name, bad := range map[string][]byte{
		"checksum": bytes.Replace(good, []byte(`"sha256":"`), []byte(`"sha256":"0`), 1),
		"target":   bytes.ReplaceAll(good, []byte(release.HostTarget().ID), []byte("darwin-arm64")),
	} {
		if err := os.WriteFile(served, bad, 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := h.install("--non-interactive"); err == nil {
			t.Errorf("%s: installed\n%s", name, out)
		}
		if out, err := h.chuck("update", "--yes"); err == nil {
			t.Errorf("%s: updated\n%s", name, out)
		}
		if h.pair() != "1.0.0,2.0.0" {
			t.Errorf("%s: pair %s", name, h.pair())
		}
	}
	if err := os.Remove(served); err != nil {
		t.Fatal(err)
	}
	if out, err := h.chuck("update", "--check"); err == nil || !strings.Contains(out, "no Chuck build for this platform") {
		t.Errorf("missing asset: %v\n%s", err, out)
	}
	if body, _ := os.ReadFile(sentinel); string(body) != "keep" {
		t.Errorf("user data changed: %q", body)
	}
}

// Readiness is confirmed on the actual port: a foreign listener is never
// opened, a source build keeps its command, and nothing is adopted from a
// recorded PID alone (TS-06.R43).
func TestUbuntuInstallReportsUnconfirmedDashboards(t *testing.T) {
	h := newUbuntuHost(t)
	writeBootstrapCommand(t, h.bin, "chuck", "echo source build")
	foreign, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(h.port))
	if err != nil {
		t.Fatal(err)
	}
	defer foreign.Close()
	go func() {
		_ = http.Serve(foreign, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"status":"ok"}`)
		}))
	}()
	out := h.installTTY("", "--version", "1.0.0")
	h.want(out, "another program is using port "+strconv.Itoa(h.port), "Retry with:", "dashboard.log",
		"'chuck' already runs "+filepath.Join(h.bin, "chuck"))
	if strings.Contains(out, "Opening") || strings.Contains(out, "ssh -N") {
		t.Fatalf("directed the person to a foreign service:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(h.home, ".bashrc")); !os.IsNotExist(err) {
		t.Fatal("shadowed the existing chuck command")
	}

	sleeper := exec.Command("sleep", "60")
	if err := sleeper.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sleeper.Process.Kill(); _ = sleeper.Wait() }()
	if err := writePidfile(h.chuckHome, pidInfo{PID: sleeper.Process.Pid, Port: h.port}); err != nil {
		t.Fatal(err)
	}
	out = h.installTTY("", "--version", "1.0.0")
	h.want(out, "did not answer as Chuck", "dashboard.log")
	if strings.Contains(out, "already running") || strings.Contains(out, "ssh -N") {
		t.Fatalf("trusted a recorded PID:\n%s", out)
	}
	if err := sleeper.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("the unrelated process was signaled: %v", err)
	}
	_ = removePidfile(h.chuckHome)
	// With a desktop, the confirmed dashboard opens once in its browser.
	_ = foreign.Close()
	opened := filepath.Join(h.home, "opened")
	writeBootstrapCommand(t, h.bin, "xdg-open", `echo "$1" >> "$HOME/opened"`)
	h.extraEnv = []string{"DISPLAY=:0"}
	out = h.installTTY("", "--version", "1.0.0")
	url := fmt.Sprintf("http://127.0.0.1:%d/", h.port)
	h.want(out, "Opening "+url+" in your browser")
	if got, _ := os.ReadFile(opened); string(got) != url+"\n" {
		t.Fatalf("opener received %q", got)
	}
}
