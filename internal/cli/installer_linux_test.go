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
	"sync"
	"sync/atomic"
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
	server := ubuntuServer(t, h.assets)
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
    https://github.com/*) a="`+server+`/${a#https://github.com/}" ;;
    https://api.github.com/*) a="`+server+`/${a#https://api.github.com/}" ;;
  esac
  set -- "$@" "$a"
done
exec `+realCurl+` "$@"`)
	h.port = freePort(t)
	h.setPort(h.port)
	for _, v := range []string{"1.0.0", "2.0.0"} {
		h.build(server, v)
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

// ubuntuShared keeps what every host test can reuse: linking and compressing a
// real Chuck takes far longer than any journey. Its release server serves the
// running test's assets.
var ubuntuShared struct {
	dir      string // private to this test process, removed by TestMain
	url      string
	assets   atomic.Value
	packaged map[string][2]string // version: archive and manifest contents
	names    map[string]string
}

func TestMain(m *testing.M) {
	code := m.Run()
	if ubuntuShared.dir != "" {
		_ = os.RemoveAll(ubuntuShared.dir)
	}
	os.Exit(code)
}

func ubuntuServer(t *testing.T, assets string) string {
	t.Helper()
	ubuntuShared.assets.Store(assets)
	if ubuntuShared.url == "" {
		dir, err := os.MkdirTemp("", "chuck-ubuntu-tests-")
		if err != nil {
			t.Fatal(err)
		}
		ubuntuShared.dir = dir
		// It lives as long as the test process.
		ubuntuShared.url = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.FileServer(http.Dir(ubuntuShared.assets.Load().(string))).ServeHTTP(w, r)
		})).URL
		ubuntuShared.packaged, ubuntuShared.names = map[string][2]string{}, map[string]string{}
	}
	setOSRelease(t, "24.04")
	return ubuntuShared.url
}

// osReleaseFixture is the os-release the test releases read, so a test can
// change the distribution under an installation.
func osReleaseFixture() string {
	return filepath.Join(ubuntuShared.dir, "os-release")
}

func setOSRelease(t *testing.T, version string) {
	t.Helper()
	if err := os.WriteFile(osReleaseFixture(), []byte("ID=ubuntu\nVERSION_ID=\""+version+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// build links a real Chuck reporting version, reading releases from server,
// and publishes it. The latest release is whichever was published last.
func (h *ubuntuHost) build(server, version string) {
	h.t.Helper()
	if packaged, ok := ubuntuShared.packaged[version]; ok {
		archive := filepath.Join(h.t.TempDir(), ubuntuShared.names[version])
		manifest := filepath.Join(h.t.TempDir(), "manifest")
		for path, body := range map[string]string{archive: packaged[0], manifest: packaged[1]} {
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				h.t.Fatal(err)
			}
		}
		h.publish(version, archive, manifest)
		return
	}
	binary := filepath.Join(h.t.TempDir(), "chuck")
	pkg := "github.com/AsaphNoam/Chuck/internal/"
	cmd := exec.Command("go", "build", "-tags", "sqlite_fts5", "-o", binary, "-ldflags",
		"-X "+pkg+"version.Version="+version+" -X "+pkg+"release.githubAPI="+server+" -X "+pkg+"release.githubWeb="+server+
			" -X "+pkg+"release.osReleasePath="+osReleaseFixture(), "../../cmd/chuck")
	if out, err := cmd.CombinedOutput(); err != nil {
		h.t.Fatalf("build: %v\n%s", err, out)
	}
	data, err := os.ReadFile(binary)
	if err != nil {
		h.t.Fatal(err)
	}
	archive, manifest := buildArchiveWith(h.t, version, data, false)
	h.publish(version, archive, manifest)
	var packaged [2]string
	for i, path := range []string{archive, manifest} {
		body, err := os.ReadFile(path)
		if err != nil {
			h.t.Fatal(err)
		}
		packaged[i] = string(body)
	}
	ubuntuShared.packaged[version], ubuntuShared.names[version] = packaged, filepath.Base(archive)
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

// The child environment omits inherited WSL markers. A Microsoft
// kernel still selects manual Windows guidance on its own.
func (h *ubuntuHost) wslKernel() bool {
	release, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		h.t.Fatal(err)
	}
	return strings.Contains(strings.ToLower(string(release)), "microsoft")
}

func (h *ubuntuHost) wantManual(out string) {
	h.t.Helper()
	h.want(out, fmt.Sprintf("http://127.0.0.1:%d/", h.port), "Windows browser")
	if strings.Contains(out, "ssh -N") || strings.Contains(out, "Opening") {
		h.t.Fatalf("unexpected browser guidance: %s", out)
	}
	if _, err := os.Stat(filepath.Join(h.home, "opened")); !os.IsNotExist(err) {
		h.t.Fatal("unexpected browser launch")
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
	i := h.startTTY(args...)
	i.answer(answer)
	return i.finish()
}

// ttyInstall is an interactive install in progress.
type ttyInstall struct {
	h      *ubuntuHost
	cmd    *exec.Cmd
	tty    *os.File
	mu     sync.Mutex
	out    bytes.Buffer
	copied chan struct{}
}

func (i *ttyInstall) Write(p []byte) (int, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.out.Write(p)
}

func (i *ttyInstall) output() string {
	i.mu.Lock()
	defer i.mu.Unlock()
	return strings.ReplaceAll(i.out.String(), "\r\n", "\n")
}

func (h *ubuntuHost) startTTY(args ...string) *ttyInstall {
	h.t.Helper()
	i := &ttyInstall{h: h, copied: make(chan struct{})}
	i.cmd = exec.Command("bash", append([]string{"../../scripts/release/install.sh"}, args...)...)
	i.cmd.Env = h.env()
	tty, err := pty.Start(i.cmd)
	if err != nil {
		h.t.Fatal(err)
	}
	i.tty = tty
	h.t.Cleanup(func() { _ = tty.Close() })
	go func() { _, _ = io.Copy(i, tty); close(i.copied) }()
	return i
}

func (i *ttyInstall) answer(text string) { _, _ = io.WriteString(i.tty, text) }

func (i *ttyInstall) waitFor(text string) {
	i.h.t.Helper()
	eventually(i.h.t, 60*time.Second, "output "+text, func() bool { return strings.Contains(i.output(), text) })
}

func (i *ttyInstall) finish() string {
	i.h.t.Helper()
	done := make(chan error, 1)
	go func() { done <- i.cmd.Wait() }()
	select {
	case err := <-done:
		<-i.copied
		if err != nil {
			i.h.t.Fatalf("interactive install: %v\n%s", err, i.output())
		}
	case <-time.After(60 * time.Second):
		_ = i.cmd.Process.Kill()
		i.h.t.Fatalf("interactive install did not finish:\n%s", i.output())
	}
	return i.output()
}

func eventually(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(limit); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never saw %s", what)
		}
	}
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
	h.want(out, "The Chuck 1.0.0 dashboard is running on port "+strconv.Itoa(h.port))
	if h.wslKernel() {
		h.wantManual(out)
	} else {
		h.want(out, fmt.Sprintf("ssh -N -L 127.0.0.1:%d:127.0.0.1:%d", h.port, h.port))
	}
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
	eventually(t, 15*time.Second, "2.0.0 after the restart", func() bool { return h.healthVersion(h.port) == "2.0.0" })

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
	// A release that lost its archive, then its manifest too.
	if err := os.WriteFile(served, good, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(h.releaseDir("3.0.0"), filepath.Base(archive))); err != nil {
		t.Fatal(err)
	}
	if out, err := h.install("--non-interactive"); err == nil || !strings.Contains(out, filepath.Base(archive)+" is missing") || !strings.Contains(out, "--version") {
		t.Errorf("installer, missing archive: %v\n%s", err, out)
	}
	if out, err := h.chuck("update", "--yes"); err == nil || !strings.Contains(out, "no Chuck build for this platform") || !strings.Contains(out, "--version") {
		t.Errorf("update, missing archive: %v\n%s", err, out)
	}
	if h.pair() != "1.0.0,2.0.0" {
		t.Errorf("missing archive: pair %s", h.pair())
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

	sleeper := sleeperRecord(t, h.port)
	if err := writePidfile(h.chuckHome, sleeper); err != nil {
		t.Fatal(err)
	}
	out = h.installTTY("", "--version", "1.0.0")
	h.want(out, "cannot verify the dashboard", "dashboard.log")
	if strings.Contains(out, "already running") || strings.Contains(out, "ssh -N") {
		t.Fatalf("trusted a recorded PID:\n%s", out)
	}
	// Opening by hand trusts the record no more than installing does.
	opened := filepath.Join(h.home, "opened")
	writeBootstrapCommand(t, h.bin, "xdg-open", `echo "$1" >> "$HOME/opened"`)
	h.extraEnv = []string{"DISPLAY=:0"}
	if out, err := h.chuck("dashboard", "open"); err == nil || !strings.Contains(out, "cannot verify the dashboard") ||
		strings.Contains(out, "http://") || strings.Contains(out, "ssh -N") {
		t.Fatalf("dashboard open on a foreign service: %v\n%s", err, out)
	}
	if got, err := os.ReadFile(opened); err == nil {
		t.Fatalf("opened %q", got)
	}
	stillRunning(t, sleeper.PID)
	_ = removePidfile(h.chuckHome)
	// With a desktop, the confirmed dashboard opens once in its browser.
	_ = foreign.Close()
	out = h.installTTY("", "--version", "1.0.0")
	url := fmt.Sprintf("http://127.0.0.1:%d/", h.port)
	if h.wslKernel() {
		h.wantManual(out)
		h.wantManual(h.mustChuck("dashboard", "open"))
		h.extraEnv = nil
		h.wantManual(h.mustChuck("dashboard", "open"))
		return
	}
	h.want(out, "Opening "+url+" in your browser")
	if got, _ := os.ReadFile(opened); string(got) != url+"\n" {
		t.Fatalf("opener received %q", got)
	}
	h.want(h.mustChuck("dashboard", "open"), "opening "+url)
	if got, _ := os.ReadFile(opened); string(got) != url+"\n"+url+"\n" {
		t.Fatalf("opener received %q", got)
	}
	h.extraEnv = nil
	if out, err := h.chuck("dashboard", "open"); err == nil || !strings.Contains(out, "Open "+url) || !strings.Contains(out, "ssh -N") {
		t.Fatalf("headless dashboard open: %v\n%s", err, out)
	}
}
