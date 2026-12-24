package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/AsaphNoam/Chuck/internal/release"
	"github.com/creack/pty"
)

// buildBootstrapFixture makes the small self-contained release the shell
// bootstrap needs in order to exercise its platform/download/activation path.
// Its fake binary records post-install calls, letting this test prove that a
// non-interactive install never signs in, starts the dashboard, opens a browser,
// or edits a shell profile (FS-10.A1, A5).
func buildBootstrapFixture(t *testing.T, version, dir string) (archive, manifest string) {
	t.Helper()
	versionDir := filepath.Join(dir, release.VersionDirName(version))
	files := map[string]string{
		"libexec/chuck": `#!/bin/sh
set -eu
case "${1:-}:${2:-}" in
release:install)
  mkdir -p "$CHUCK_APP_ROOT/bin"
  cp "$0" "$CHUCK_APP_ROOT/bin/chuck"
  version="$(basename "$(dirname "$(dirname "$0")")")"
  mkdir -p "$CHUCK_APP_ROOT/versions/$version/bin"
  cp "$0" "$CHUCK_APP_ROOT/versions/$version/bin/chuck"
  ;;
release:launch|auth:*|dashboard:*) printf '%s\n' "$*" >> "$CHUCK_TEST_CALL_LOG" ;;
--version:*) echo "chuck version test" ;;
esac
`,
		"runtime/node/bin/node": "#!/bin/sh\n",
		"runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist/index.js": "#!/bin/sh\n",
		"runtime/node_modules/@agentclientprotocol/codex-acp/dist/index.js":        "#!/bin/sh\n",
		"runtime/" + bundledRel("claude"):                                          "#!/bin/sh\n",
		"runtime/" + bundledRel("codex"):                                           "#!/bin/sh\n",
	}
	for rel, body := range files {
		path := filepath.Join(versionDir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := release.WriteWrapper(versionDir); err != nil {
		t.Fatal(err)
	}
	if err := release.WriteInternalManifest(versionDir, release.InternalManifest{
		Version: version, Target: release.HostTarget().ID,
		Components: map[string]string{"node": "22.0.0", "claude-agent-acp": "0.85.1", "codex-acp": "2.1.1+chuck.1", "claude": "2.1.286", "codex": "0.159.3", "chuck": version},
	}); err != nil {
		t.Fatal(err)
	}
	archive = filepath.Join(dir, "chuck-"+version+"-"+release.HostTarget().ID+".tar.gz")
	if err := release.CreateArchive(versionDir, archive); err != nil {
		t.Fatal(err)
	}
	sum, err := release.ChecksumFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(archive)
	if err != nil {
		t.Fatal(err)
	}
	m := release.ReleaseManifest{Version: version, Target: release.HostTarget().ID, Archive: filepath.Base(archive), Size: info.Size(), SHA256: sum}
	manifest = filepath.Join(dir, release.HostTarget().Manifest)
	data, _ := json.Marshal(m)
	if err := os.WriteFile(manifest, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return archive, manifest
}

func writeBootstrapCommand(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// fakeBootstrapHost makes the bootstrap see this test binary's own release
// target. Ubuntu runs its real tools. A Mac gets a lockf stub that records the
// lock it was given and then runs the guarded command, so only the contention
// test depends on real lockf timing.
func fakeBootstrapHost(t *testing.T, fakeBin string) {
	t.Helper()
	if err := release.CheckHost(); err != nil {
		t.Skip(err)
	}
	if runtime.GOOS == "darwin" {
		writeBootstrapCommand(t, fakeBin, "lockf", `
while [ "$#" -gt 0 ]; do
  case "$1" in -k) shift ;; -t) shift 2 ;; *) break ;; esac
done
[ -z "${CHUCK_TEST_LOCK_LOG:-}" ] || printf '%s\n' "$1" >> "$CHUCK_TEST_LOCK_LOG"
shift
exec "$@"`)
	}
}

func TestBootstrapNonInteractiveDoesNotStartOrEditProfile(t *testing.T) {
	fixture := t.TempDir()
	archive, manifest := buildBootstrapFixture(t, "1.0.0", fixture)
	fakeBin := filepath.Join(fixture, "bin")
	if err := os.MkdirAll(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeBootstrapHost(t, fakeBin)
	writeBootstrapCommand(t, fakeBin, "curl", `
out=""
while [ "$#" -gt 0 ]; do
  case "$1" in -o) out="$2"; shift 2 ;; *) url="$1"; shift ;; esac
done
case "$url" in */manifest*.json) cp "$CHUCK_TEST_MANIFEST" "$out" ;; *) cp "$CHUCK_TEST_ARCHIVE" "$out" ;; esac`)

	home := filepath.Join(fixture, "home")
	appRoot := filepath.Join(fixture, "app")
	callLog := filepath.Join(fixture, "calls")
	installer := filepath.Join("..", "..", "scripts", "release", "install.sh")
	cmd := exec.Command("bash", installer, "--version", "1.0.0", "--non-interactive")
	cmd.Env = append(os.Environ(),
		"PATH="+fakeBin+":"+os.Getenv("PATH"),
		"HOME="+home,
		"CHUCK_APP_ROOT="+appRoot,
		"CHUCK_TEST_ARCHIVE="+archive,
		"CHUCK_TEST_MANIFEST="+manifest,
		"CHUCK_TEST_CALL_LOG="+callLog,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("bootstrap install: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(appRoot, "bin", "chuck")); err != nil {
		t.Fatalf("stable shim missing: %v", err)
	}
	// FS-10.A7: no old-named command or path anywhere in the install tree.
	if err := filepath.WalkDir(appRoot, func(path string, _ fs.DirEntry, err error) error {
		if err == nil && strings.Contains(strings.ToLower(filepath.Base(path)), "agentdeck") {
			return fmt.Errorf("old-named install entry %s", path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if calls, err := os.ReadFile(callLog); err == nil && strings.TrimSpace(string(calls)) != "" {
		t.Fatalf("non-interactive install invoked post-install commands: %q", calls)
	}
	if _, err := os.Stat(filepath.Join(home, ".zshrc")); !os.IsNotExist(err) {
		t.Fatalf("non-interactive install edited a shell profile: %v", err)
	}
	if !strings.Contains(string(out), "Start Chuck when ready") {
		t.Fatalf("missing manual-start guidance: %s", out)
	}
}

// downloadedInstaller copies the bootstrap the way `curl -o install.sh` leaves
// it: a regular file without execute permission, in its own directory.
func downloadedInstaller(t *testing.T) (dir, path string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "scripts", "release", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	dir = t.TempDir()
	path = filepath.Join(dir, "install.sh")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, path
}

// RELEASE-BOOTSTRAP-MODE-1: the documented download followed by
// `bash install.sh` must reach the lock-holding child even though the
// downloaded file is not executable, and must leave the download, the Chuck
// home and the shell profile untouched (FS-10.R1/R2/R12, TS-06.R17/R21).
func TestDownloadedNonExecutableBootstrapReachesLockHolder(t *testing.T) {
	fixture := t.TempDir()
	archive, manifest := buildBootstrapFixture(t, "1.0.0", fixture)
	fakeBin := filepath.Join(fixture, "bin")
	if err := os.MkdirAll(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeBootstrapHost(t, fakeBin)
	writeBootstrapCommand(t, fakeBin, "curl", `
out=""
while [ "$#" -gt 0 ]; do
  case "$1" in -o) out="$2"; shift 2 ;; *) url="$1"; shift ;; esac
done
case "$url" in */manifest*.json) cp "$CHUCK_TEST_MANIFEST" "$out" ;; *) cp "$CHUCK_TEST_ARCHIVE" "$out" ;; esac`)

	downloadDir, installer := downloadedInstaller(t)
	before, err := os.ReadFile(installer)
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(fixture, "home")
	chuckHome := filepath.Join(home, ".chuck")
	if err := os.MkdirAll(chuckHome, 0o700); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(home, ".zshrc")
	profileBody := []byte("# existing profile\n")
	homeMarker := filepath.Join(chuckHome, "existing-state")
	homeBody := []byte("existing chuck home\n")
	for path, body := range map[string][]byte{profile: profileBody, homeMarker: homeBody} {
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	appRoot := filepath.Join(fixture, "app")
	lockLog := filepath.Join(fixture, "locks")
	callLog := filepath.Join(fixture, "calls")
	cmd := exec.Command("bash", "install.sh", "--version", "1.0.0", "--non-interactive")
	cmd.Dir = downloadDir
	cmd.Env = append(os.Environ(),
		"PATH="+fakeBin+":"+os.Getenv("PATH"),
		"HOME="+home,
		"CHUCK_HOME="+chuckHome,
		"CHUCK_APP_ROOT="+appRoot,
		"CHUCK_INSTALL_LOCK_HELD=",
		"CHUCK_TEST_ARCHIVE="+archive,
		"CHUCK_TEST_MANIFEST="+manifest,
		"CHUCK_TEST_CALL_LOG="+callLog,
		"CHUCK_TEST_LOCK_LOG="+lockLog,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("bash install.sh on a non-executable download: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(appRoot, "bin", "chuck")); err != nil {
		t.Fatalf("stable shim missing: %v\n%s", err, out)
	}
	if runtime.GOOS == "darwin" {
		locks, err := os.ReadFile(lockLog)
		if err != nil || strings.TrimSpace(string(locks)) != filepath.Join(appRoot, "install.lock") {
			t.Fatalf("install did not run under the shared lock: %q %v", locks, err)
		}
	}
	if calls, err := os.ReadFile(callLog); err == nil && strings.TrimSpace(string(calls)) != "" {
		t.Fatalf("non-interactive install invoked post-install commands: %q", calls)
	}
	info, err := os.Stat(installer)
	if err != nil {
		t.Fatalf("install removed the downloaded installer: %v", err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("downloaded installer mode changed to %v", info.Mode().Perm())
	}
	if after, err := os.ReadFile(installer); err != nil || !bytes.Equal(after, before) {
		t.Fatalf("downloaded installer changed: %v", err)
	}
	for path, body := range map[string][]byte{profile: profileBody, homeMarker: homeBody} {
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, body) {
			t.Fatalf("%s changed: %q %v", path, got, err)
		}
	}
}

// The documented curl | bash form gives Bash no script filename. The bootstrap
// must materialize itself before lockf re-execs it; otherwise the child can
// resume reading the pipe mid-script without helpers such as die and on_path.
func TestPipedBootstrapMaterializesBeforeLockReexec(t *testing.T) {
	fixture := t.TempDir()
	archive, manifest := buildBootstrapFixture(t, "1.0.0", fixture)
	fakeBin := filepath.Join(fixture, "bin")
	if err := os.MkdirAll(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeBootstrapHost(t, fakeBin)
	writeBootstrapCommand(t, fakeBin, "curl", `
out=""
while [ "$#" -gt 0 ]; do
  case "$1" in -o) out="$2"; shift 2 ;; *) url="$1"; shift ;; esac
done
case "$url" in
  *install.sh) cp "$CHUCK_TEST_BOOTSTRAP" "$out" ;;
  */manifest*.json) cp "$CHUCK_TEST_MANIFEST" "$out" ;;
  *) cp "$CHUCK_TEST_ARCHIVE" "$out" ;;
esac`)

	home := filepath.Join(fixture, "home")
	appRoot := filepath.Join(fixture, "app")
	callLog := filepath.Join(fixture, "calls")
	// A private TMPDIR makes the bootstrap's and staging dir's temporary files
	// observable: `exec` discards the EXIT trap that was meant to remove them.
	tmpDir := filepath.Join(fixture, "tmp")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		t.Fatal(err)
	}
	installer := filepath.Join("..", "..", "scripts", "release", "install.sh")
	source, err := os.Open(installer)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	cmd := exec.Command("bash", "-s", "--", "--version", "1.0.0", "--non-interactive")
	cmd.Stdin = source
	cmd.Env = append(os.Environ(),
		"PATH="+fakeBin+":"+os.Getenv("PATH"),
		"HOME="+home,
		"TMPDIR="+tmpDir,
		"CHUCK_APP_ROOT="+appRoot,
		"CHUCK_TEST_BOOTSTRAP="+installer,
		"CHUCK_TEST_ARCHIVE="+archive,
		"CHUCK_TEST_MANIFEST="+manifest,
		"CHUCK_TEST_CALL_LOG="+callLog,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("piped bootstrap install: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(appRoot, "bin", "chuck")); err != nil {
		t.Fatalf("stable shim missing: %v", err)
	}
	if calls, err := os.ReadFile(callLog); err == nil && strings.TrimSpace(string(calls)) != "" {
		t.Fatalf("non-interactive piped install invoked post-install commands: %q", calls)
	}
	leftovers, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range leftovers {
		t.Errorf("piped install left a temporary file behind: %s", entry.Name())
	}
}

// A piped bootstrap that exits before any lock holder runs, because another
// install holds the lock or the caller asked for --help, still removes its
// private temporary copy (FS-10.R2, invariant §4).
func TestPipedBootstrapRemovesCopyOnEarlyExit(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		wantFail bool
	}{
		{name: "lost lock", args: []string{"--version", "1.0.0", "--non-interactive"}, wantFail: true},
		{name: "help", args: []string{"--help"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := t.TempDir()
			fakeBin := filepath.Join(fixture, "bin")
			if err := os.MkdirAll(fakeBin, 0o755); err != nil {
				t.Fatal(err)
			}
			fakeBootstrapHost(t, fakeBin)
			wantCode := 1
			appRoot := filepath.Join(fixture, "app")
			if runtime.GOOS == "darwin" {
				// A contended lockf exits 75 without running the guarded command.
				writeBootstrapCommand(t, fakeBin, "lockf", `echo "lockf: install.lock: already locked" >&2; exit 75`)
				wantCode = 75
			} else {
				held, err := release.NewLayout(appRoot).Lock()
				if err != nil {
					t.Fatal(err)
				}
				defer held.Release()
			}
			writeBootstrapCommand(t, fakeBin, "curl", `
out=""
while [ "$#" -gt 0 ]; do
  case "$1" in -o) out="$2"; shift 2 ;; *) url="$1"; shift ;; esac
done
case "$url" in *install.sh) cp "$CHUCK_TEST_BOOTSTRAP" "$out" ;; *) exit 22 ;; esac`)
			tmpDir := filepath.Join(fixture, "tmp")
			if err := os.MkdirAll(tmpDir, 0o700); err != nil {
				t.Fatal(err)
			}
			installer := filepath.Join("..", "..", "scripts", "release", "install.sh")
			source, err := os.Open(installer)
			if err != nil {
				t.Fatal(err)
			}
			defer source.Close()
			cmd := exec.Command("bash", append([]string{"-s", "--"}, tc.args...)...)
			cmd.Stdin = source
			cmd.Env = append(os.Environ(),
				"PATH="+fakeBin+":"+os.Getenv("PATH"),
				"HOME="+filepath.Join(fixture, "home"),
				"TMPDIR="+tmpDir,
				"CHUCK_APP_ROOT="+appRoot,
				"CHUCK_INSTALL_LOCK_HELD=",
				"CHUCK_BOOTSTRAP_FILE=",
				"CHUCK_TEST_BOOTSTRAP="+installer,
			)
			out, err := cmd.CombinedOutput()
			if tc.wantFail {
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) || exitErr.ExitCode() != wantCode {
					t.Fatalf("contended piped install: %v, want exit %d\n%s", err, wantCode, out)
				}
			} else if err != nil {
				t.Fatalf("piped --help: %v\n%s", err, out)
			}
			leftovers, err := os.ReadDir(tmpDir)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range leftovers {
				t.Errorf("piped %s left a temporary file behind: %s", tc.name, entry.Name())
			}
		})
	}
}

// Run each bootstrap mode through a pseudo-terminal: this is the path that
// exposed the lockf re-exec losing parsed flags. A plain pipe would make the
// child non-interactive even when it accidentally dropped --non-interactive.
func TestBootstrapInteractiveStartupAndLockReexecModes(t *testing.T) {
	for _, tc := range []struct {
		name      string
		args      []string
		wantCalls string
		// Ubuntu starts the activated version, which confirms its own readiness.
		linuxCalls string
	}{
		{name: "interactive", args: []string{"--version", "1.0.0"}, wantCalls: "dashboard start --detach\ndashboard open", linuxCalls: "release launch"},
		{name: "no start", args: []string{"--version", "1.0.0", "--no-start"}},
		{name: "non interactive", args: []string{"--version", "1.0.0", "--non-interactive"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := t.TempDir()
			archive, manifest := buildBootstrapFixture(t, "1.0.0", fixture)
			fakeBin := filepath.Join(fixture, "bin")
			if err := os.MkdirAll(fakeBin, 0o755); err != nil {
				t.Fatal(err)
			}
			fakeBootstrapHost(t, fakeBin)
			writeBootstrapCommand(t, fakeBin, "curl", "out=\"\"\nwhile [ \"$#\" -gt 0 ]; do\n  case \"$1\" in -o) out=\"$2\"; shift 2 ;; *) url=\"$1\"; shift ;; esac\ndone\ncase \"$url\" in */manifest*.json) cp \"$CHUCK_TEST_MANIFEST\" \"$out\" ;; *) cp \"$CHUCK_TEST_ARCHIVE\" \"$out\" ;; esac")

			home := filepath.Join(fixture, "home")
			appRoot := filepath.Join(fixture, "app")
			callLog := filepath.Join(fixture, "calls")
			installer := filepath.Join("..", "..", "scripts", "release", "install.sh")
			cmd := exec.Command("bash", append([]string{installer}, tc.args...)...)
			cmd.Env = append(os.Environ(),
				"PATH="+fakeBin+":"+filepath.Join(appRoot, "bin")+":"+os.Getenv("PATH"),
				"HOME="+home,
				"CHUCK_APP_ROOT="+appRoot,
				"CHUCK_TEST_ARCHIVE="+archive,
				"CHUCK_TEST_MANIFEST="+manifest,
				"CHUCK_TEST_CALL_LOG="+callLog,
			)
			ptmx, err := pty.Start(cmd)
			if err != nil {
				t.Fatal(err)
			}
			defer ptmx.Close()
			// Keep a rejected answer queued in case a regression makes the locked
			// child interactive. The regression must then continue far enough to
			// expose its forbidden auth/dashboard call instead of hanging the test.
			if _, err := ptmx.Write([]byte("n\n")); err != nil {
				t.Fatal(err)
			}
			var output bytes.Buffer
			go func() { _, _ = io.Copy(&output, ptmx) }()
			wait := make(chan error, 1)
			go func() { wait <- cmd.Wait() }()
			select {
			case err = <-wait:
			case <-time.After(5 * time.Second):
				_ = ptmx.Close()
				t.Fatalf("bootstrap install did not finish: %s", output.String())
			}
			if err != nil {
				t.Fatalf("bootstrap install: %v", err)
			}
			calls, err := os.ReadFile(callLog)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			want := tc.wantCalls
			if runtime.GOOS == "linux" && tc.linuxCalls != "" {
				want = tc.linuxCalls + " --command " + filepath.Join(appRoot, "bin", "chuck")
			}
			if strings.TrimSpace(string(calls)) != want {
				t.Fatalf("%s bootstrap commands = %q, want %q", tc.name, calls, want)
			}
		})
	}
}

// A second bootstrap exits while the first holds the shared lock through its
// download, so it cannot independently reach activation (FS-10.R13, TS-06.R19).
func TestBootstrapContenderExitsDuringDownload(t *testing.T) {
	if err := release.CheckHost(); err != nil {
		t.Skip(err)
	}
	fixture := t.TempDir()
	archive, manifest := buildBootstrapFixture(t, "1.0.0", fixture)
	fakeBin := filepath.Join(fixture, "bin")
	if err := os.MkdirAll(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeBootstrapCommand(t, fakeBin, "curl", `
if [ -n "${CHUCK_TEST_CURL_STARTED:-}" ]; then
  : > "$CHUCK_TEST_CURL_STARTED"
  sleep 2
fi
out=""
while [ "$#" -gt 0 ]; do
  case "$1" in -o) out="$2"; shift 2 ;; *) url="$1"; shift ;; esac
done
case "$url" in */manifest*.json) cp "$CHUCK_TEST_MANIFEST" "$out" ;; *) cp "$CHUCK_TEST_ARCHIVE" "$out" ;; esac`)

	home := filepath.Join(fixture, "home")
	appRoot := filepath.Join(fixture, "app")
	started := filepath.Join(fixture, "curl-started")
	// Exercise the real system lock through the documented entry point: a downloaded,
	// non-executable copy run with `bash` (RELEASE-BOOTSTRAP-MODE-1).
	_, installer := downloadedInstaller(t)
	baseEnv := append(os.Environ(),
		"PATH="+fakeBin+":"+os.Getenv("PATH"),
		"HOME="+home,
		"CHUCK_APP_ROOT="+appRoot,
		"CHUCK_TEST_ARCHIVE="+archive,
		"CHUCK_TEST_MANIFEST="+manifest,
	)
	first := exec.Command("bash", installer, "--version", "1.0.0", "--non-interactive")
	first.Env = append(baseEnv, "CHUCK_TEST_CURL_STARTED="+started)
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = first.Process.Kill()
			t.Fatal("first bootstrap did not begin downloading")
		}
		time.Sleep(20 * time.Millisecond)
	}

	second := exec.Command("bash", installer, "--version", "1.0.0", "--non-interactive")
	second.Env = baseEnv
	out, err := second.CombinedOutput()
	if err == nil {
		t.Fatalf("contending bootstrap unexpectedly succeeded: %s", out)
	}
	// The contender must lose the lock, not fail on the download's mode.
	if strings.Contains(string(out), "Permission denied") || strings.Contains(string(out), "Downloading") {
		t.Fatalf("contending bootstrap failed for the wrong reason: %s", out)
	}
	if err := first.Wait(); err != nil {
		t.Fatalf("first bootstrap: %v", err)
	}
}

// homeState records every path, mode and file's contents below root.
func homeState(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	if err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		var content []byte
		if info.Mode().IsRegular() {
			content, err = os.ReadFile(path)
		} else if info.Mode()&fs.ModeSymlink != 0 {
			var target string
			target, err = os.Readlink(path)
			content = []byte(target)
		}
		fmt.Fprintf(&b, "%s %s %x\n", path, info.Mode(), sha256.Sum256(content))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// bootstrapFor copies the installer with its os-release path pointed at a
// fixture, and puts the platform's commands on a private PATH. On a Mac the
// Ubuntu-only tools are stand-ins; the transaction itself is covered by the
// Ubuntu journey.
func bootstrapFor(t *testing.T, osName, arch, osRelease string) (installer, fakeBin string) {
	t.Helper()
	dir := t.TempDir()
	fakeBin = filepath.Join(dir, "bin")
	if err := os.Mkdir(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "scripts", "release", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(dir, "os-release")
	if err := os.WriteFile(fixture, []byte(osRelease), 0o600); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("/etc/os-release")) {
		t.Fatal("the installer no longer reads /etc/os-release")
	}
	installer = filepath.Join(dir, "install.sh")
	if err := os.WriteFile(installer, bytes.ReplaceAll(data, []byte("/etc/os-release"), []byte(fixture)), 0o600); err != nil {
		t.Fatal(err)
	}
	writeBootstrapCommand(t, fakeBin, "uname", `case "$1" in -s) echo `+osName+` ;; -m) echo `+arch+` ;; esac`)
	writeBootstrapCommand(t, fakeBin, "curl", `printf '%s\n' "$*" >> "$CHUCK_TEST_CURL_LOG"; printf 404; exit 22`)
	writeBootstrapCommand(t, fakeBin, "lockf", `shift 4; exec "$@"`)
	if runtime.GOOS == "darwin" {
		writeBootstrapCommand(t, fakeBin, "flock", "exit 0")
		writeBootstrapCommand(t, fakeBin, "sha256sum", "exit 1")
		writeBootstrapCommand(t, fakeBin, "realpath", `shift 2; HOME=/nonexistent exec /usr/bin/python3 -I -B -c 'import os,sys; print(os.path.realpath(sys.argv[1]))' "$1"`)
	}
	return installer, fakeBin
}

// The standalone bootstrap repeats the target mapping because it runs before
// any Chuck code exists; this holds it to the Go definition (TS-06.R40).
func TestBootstrapSelectsEachPublishedTarget(t *testing.T) {
	uname := map[string][2]string{
		"darwin-arm64": {"Darwin", "arm64"}, "linux-amd64": {"Linux", "x86_64"}, "linux-arm64": {"Linux", "aarch64"},
	}
	for _, target := range release.Targets() {
		for _, version := range []string{"24.04", "26.04"} {
			host, ok := uname[target.ID]
			if !ok {
				t.Fatalf("no host identity for %s", target.ID)
			}
			installer, fakeBin := bootstrapFor(t, host[0], host[1], "NAME=\"Ubuntu\"\nVERSION_ID=\""+version+"\"\nID=ubuntu\n")
			curlLog := filepath.Join(fakeBin, "curl.log")
			cmd := exec.Command("bash", installer, "--version", "v1.0.0", "--non-interactive")
			cmd.Env = append(os.Environ(), "PATH="+fakeBin+":"+os.Getenv("PATH"), "HOME="+t.TempDir(),
				"CHUCK_APP_ROOT="+filepath.Join(t.TempDir(), "app"), "CHUCK_HOME=", "CHUCK_INSTALL_LOCK_HELD=", "CHUCK_TEST_CURL_LOG="+curlLog)
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("%s: a missing release installed\n%s", target.ID, out)
			}
			for _, want := range []string{"has no Chuck build for " + target.ID, target.Manifest, "--version"} {
				if !strings.Contains(string(out), want) {
					t.Errorf("%s: output lacks %q:\n%s", target.ID, want, out)
				}
			}
			calls, _ := os.ReadFile(curlLog)
			if got := strings.TrimSpace(string(calls)); strings.Count(got, "\n") != 0 || !strings.Contains(got, "/releases/download/v1.0.0/"+target.Manifest+" ") {
				t.Errorf("%s requested %q", target.ID, got)
			}
		}
	}
}

// A retry clears what an interrupted run downloaded and keeps everything else,
// including a first install that stopped before its seed (TS-06.R42).
func TestBootstrapClearsOnlyItsOwnDownloads(t *testing.T) {
	installer, fakeBin := bootstrapFor(t, "Linux", "aarch64", "ID=ubuntu\nVERSION_ID=\"24.04\"\n")
	app := filepath.Join(t.TempDir(), "app")
	for path, body := range map[string]string{
		"install.lock":            "",
		"release-state/pair.json": `{"current":{"name":"","tree":""},"previous":{"name":"","tree":""}}` + "\n",
		"staging/bootstrap.abcdef/manifest-linux-arm64.json":             "{",
		"staging/bootstrap.abcdef/chuck-1.0.0-linux-arm64.tar.gz":        "x",
		"staging/bootstrap.abcdef/chuck-1.0.0-linux-arm64/libexec/chuck": "x",
		"staging/stage-12/chuck-1.0.0-linux-arm64/libexec/chuck":         "x",
	} {
		path = filepath.Join(app, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(app, "staging/bootstrap.ghijkl"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", installer, "--version", "1.0.0", "--non-interactive")
	cmd.Env = append(os.Environ(), "PATH="+fakeBin+":"+os.Getenv("PATH"), "HOME="+t.TempDir(),
		"CHUCK_APP_ROOT="+app, "CHUCK_HOME=", "CHUCK_TEST_CURL_LOG="+filepath.Join(fakeBin, "curl.log"))
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "has no Chuck build") {
		t.Fatalf("the retry did not reach its download: %v\n%s", err, out)
	}
	left, err := os.ReadDir(filepath.Join(app, "staging"))
	if err != nil || len(left) != 1 || left[0].Name() != "stage-12" {
		t.Fatalf("staging holds %v, %v", left, err)
	}
	if _, err := os.Stat(filepath.Join(app, "staging/stage-12/chuck-1.0.0-linux-arm64/libexec/chuck")); err != nil {
		t.Fatal(err)
	}
}

// The latest release has one tag; the bootstrap never picks between two
// (TS-06.R40).
func TestBootstrapNeedsOneLatestVersion(t *testing.T) {
	for _, tc := range []struct{ name, latest, want string }{
		{"one", `{"tag_name":"v1.0.0","body":"says \"tag_name\": \"v3.0.0\""}`, "release v1.0.0 has no Chuck build"},
		{"spread out", "{\n  \"tag_name\" : \"v1.0.0\"\n}", "release v1.0.0 has no Chuck build"},
		{"two on one line", `{"tag_name":"v1.0.0","tag_name":"v2.0.0"}`, "more than one version"},
		{"two lines", "{\"tag_name\":\"v1.0.0\",\n\"Tag_Name\":\"v2.0.0\"}", "more than one version"},
		{"second document", `{"tag_name":"v1.0.0"}{"tag_name":"v1.0.0"}`, "more than one version"},
		{"other type", `{"tag_name":null,"tag_name":"v2.0.0"}`, "more than one version"},
		{"none", `{"message":"none"}`, "no published release"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			installer, fakeBin := bootstrapFor(t, "Linux", "aarch64", "ID=ubuntu\nVERSION_ID=\"24.04\"\n")
			if err := os.WriteFile(filepath.Join(fakeBin, "latest"), []byte(tc.latest), 0o600); err != nil {
				t.Fatal(err)
			}
			writeBootstrapCommand(t, fakeBin, "curl", `case "$*" in *releases/latest*) cat "${0%/*}/latest" ;; *) printf 404; exit 22 ;; esac`)
			cmd := exec.Command("bash", installer, "--non-interactive")
			cmd.Env = append(os.Environ(), "PATH="+fakeBin+":"+os.Getenv("PATH"), "HOME="+t.TempDir(),
				"CHUCK_APP_ROOT="+filepath.Join(t.TempDir(), "app"), "CHUCK_HOME=", "CHUCK_VERSION=")
			if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), tc.want) {
				t.Fatalf("err %v, want %q:\n%s", err, tc.want, out)
			}
		})
	}
}

// Unsupported hosts and unsafe destinations stop before a download or any
// change to the destination (FS-10.R30, TS-06.R40, R42).
func TestBootstrapRefusesBeforeDownloadOrChange(t *testing.T) {
	const ubuntu = "ID=ubuntu\nVERSION_ID=\"24.04\"\n"
	for _, tc := range []struct{ name, os, arch, release, root, want string }{
		{"Intel Mac", "Darwin", "x86_64", "", "new", "Detected: Darwin/x86_64"},
		{"32-bit ARM", "Linux", "armv7l", ubuntu, "new", "Detected: ubuntu 24.04 on armv7l"},
		{"interim Ubuntu", "Linux", "x86_64", "ID=ubuntu\nVERSION_ID=\"25.10\"\n", "new", "Detected: ubuntu 25.10"},
		{"derivative", "Linux", "x86_64", "ID=linuxmint\nID_LIKE=ubuntu\nVERSION_ID=\"24.04\"\n", "new", "Detected: linuxmint 24.04"},
		{"ambiguous version", "Linux", "aarch64", ubuntu + "VERSION_ID=\"26.04\"\n", "new", "Detected: ubuntu unidentified"},
		{"no os-release", "Linux", "aarch64", "", "new", "Detected: unidentified"},
		{"inside Chuck home", "Linux", "x86_64", ubuntu, ".chuck/app", "overlaps the Chuck home"},
		{"user home", "Linux", "x86_64", ubuntu, ".", "overlaps the Chuck home"},
		{"someone's files", "Linux", "x86_64", ubuntu, "docs", "not part of a Chuck installation"},
		{"another CPU's releases", "Linux", "aarch64", ubuntu, "foreign", "not a linux-arm64 release"},
		{"source command", "Linux", "aarch64", ubuntu, "source", "has not installed anything there"},
		{"source command beside a lock", "Linux", "aarch64", ubuntu, "locked", "bin/chuck was not installed by Chuck"},
		{"unrelated staging", "Linux", "aarch64", ubuntu, "staged", "staging/bootstrap.abcdef"},
		{"notes in an extracted build", "Linux", "aarch64", ubuntu, "nested", "staging/bootstrap.abcdef"},
		{"notes in a familiar folder", "Linux", "aarch64", ubuntu, "personal", "staging/bootstrap.abcdef"},
		{"lost seed", "Linux", "aarch64", ubuntu, "unsealed", "seed.json is missing"},
		{"lost seed and command", "Linux", "aarch64", ubuntu, "selected", "seed.json is missing"},
		{"lost seed, pending change", "Linux", "aarch64", ubuntu, "pending", "seed.json is missing"},
		{"lost seed, recorded pair", "Linux", "aarch64", ubuntu, "paired", "seed.json is missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			installer, fakeBin := bootstrapFor(t, tc.os, tc.arch, tc.release)
			home := t.TempDir()
			for _, dir := range []string{".chuck", "docs/letters", "foreign/versions/chuck-1.0.0-linux-amd64"} {
				if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for path, body := range map[string]string{
				"foreign/install.lock": "", "source/bin/chuck": "mine",
				"locked/install.lock": "", "locked/bin/chuck": "mine",
				"staged/install.lock": "", "staged/staging/bootstrap.abcdef/notes": "mine",
				"nested/install.lock": "", "nested/staging/bootstrap.abcdef/chuck-1.0.0-linux-arm64/notes": "mine",
				"personal/install.lock": "", "personal/staging/bootstrap.abcdef/chuck-personal-linux-arm64/libexec/chuck": "mine",
				"selected/install.lock": "", "selected/release-state/writer": "x",
				"pending/install.lock": "", "pending/release-state/intent.json": "{}",
				"paired/install.lock":            "",
				"paired/release-state/pair.json": `{"current":{"name":"chuck-1.0.0-linux-arm64","tree":"x"},"previous":{"name":"","tree":""}}` + "\n",
				"unsealed/install.lock":          "", "unsealed/bin/chuck": "#!/bin/sh\nstate=\"$CHUCK_APP_ROOT/release-state\"\n",
			} {
				path = filepath.Join(home, path)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink("../versions/chuck-1.0.0-linux-arm64", filepath.Join(home, "selected/release-state/current")); err != nil {
				t.Fatal(err)
			}
			before := homeState(t, home)
			curlLog := filepath.Join(fakeBin, "curl.log")
			cmd := exec.Command("bash", installer, "--version", "1.0.0", "--non-interactive")
			cmd.Env = append(os.Environ(), "PATH="+fakeBin+":"+os.Getenv("PATH"), "HOME="+home,
				"CHUCK_APP_ROOT="+filepath.Join(home, tc.root), "CHUCK_HOME=", "CHUCK_INSTALL_LOCK_HELD=1", "CHUCK_TEST_CURL_LOG="+curlLog)
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), tc.want) {
				t.Fatalf("err %v, want %q:\n%s", err, tc.want, out)
			}
			if calls, err := os.ReadFile(curlLog); err == nil {
				t.Errorf("downloaded before refusing: %s", calls)
			}
			if after := homeState(t, home); after != before {
				t.Errorf("changed the destination:\nbefore\n%s\nafter\n%s", before, after)
			}
		})
	}
}
