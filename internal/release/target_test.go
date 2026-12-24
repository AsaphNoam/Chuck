package release

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func withTarget(t *testing.T, id string) {
	t.Helper()
	prev := hostTarget
	for _, target := range releaseTargets {
		if target.ID == id {
			hostTarget = target
			t.Cleanup(func() { hostTarget = prev })
			return
		}
	}
	t.Fatalf("no target %s", id)
}

func withOSRelease(t *testing.T, body string) {
	t.Helper()
	prev := osReleasePath
	osReleasePath = filepath.Join(t.TempDir(), "os-release")
	t.Cleanup(func() { osReleasePath = prev })
	if err := os.WriteFile(osReleasePath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The published names and pinned payload paths, written out from TS-06.R40 and
// the inspected npm packages rather than derived from the table under test.
func TestReleaseTargetsMatchPublishedNames(t *testing.T) {
	for _, tc := range []struct{ id, goos, goarch, manifest, claude, codex, root string }{
		{"darwin-arm64", "darwin", "arm64", "manifest.json",
			"node_modules/@anthropic-ai/claude-agent-sdk-darwin-arm64/claude",
			"node_modules/@openai/codex-darwin-arm64/vendor/aarch64-apple-darwin/bin/codex", "Library/Application Support/Chuck"},
		{"linux-amd64", "linux", "amd64", "manifest-linux-amd64.json",
			"node_modules/@anthropic-ai/claude-agent-sdk-linux-x64/claude",
			"node_modules/@openai/codex-linux-x64/vendor/x86_64-unknown-linux-musl/bin/codex", ".local/share/chuck"},
		{"linux-arm64", "linux", "arm64", "manifest-linux-arm64.json",
			"node_modules/@anthropic-ai/claude-agent-sdk-linux-arm64/claude",
			"node_modules/@openai/codex-linux-arm64/vendor/aarch64-unknown-linux-musl/bin/codex", ".local/share/chuck"},
	} {
		withTarget(t, tc.id)
		if hostTarget.Manifest != tc.manifest || VersionDirName("1.2.3") != "chuck-1.2.3-"+tc.id ||
			hostTarget.ArchiveName("1.2.3") != "chuck-1.2.3-"+tc.id+".tar.gz" {
			t.Errorf("%s names: %+v", tc.id, hostTarget)
		}
		if got := BundledRelPath("claude", tc.goos, tc.goarch); got != tc.claude {
			t.Errorf("%s claude = %s", tc.id, got)
		}
		if got := BundledRelPath("codex", tc.goos, tc.goarch); got != tc.codex {
			t.Errorf("%s codex = %s", tc.id, got)
		}
		t.Setenv(appRootEnv, "")
		t.Setenv("HOME", "/home/someone")
		if root, err := AppRoot(); err != nil || root != filepath.Join("/home/someone", tc.root) {
			t.Errorf("%s root = %s, %v", tc.id, root, err)
		}
	}
	if got := BundledRelPath("claude", "linux", "386"); got != "" {
		t.Errorf("unsupported platform names a bundle: %s", got)
	}
}

func TestCheckHostSupportsOnlyUbuntuLTS(t *testing.T) {
	withTarget(t, "linux-arm64")
	for body, want := range map[string]string{
		"NAME=\"Ubuntu\"\nID=ubuntu\nVERSION_ID=\"24.04\"\n":   "",
		"ID=ubuntu\nVERSION_ID='26.04'\nID_LIKE=debian\n":      "",
		"ID=ubuntu\nVERSION_ID=\"25.10\"\n":                    "detected ubuntu 25.10",
		"ID=ubuntu\nVERSION_ID=\"22.04\"\n":                    "detected ubuntu 22.04",
		"ID=linuxmint\nID_LIKE=ubuntu\nVERSION_ID=\"24.04\"\n": "detected linuxmint",
		"ID=ubuntu\n": "does not name one",
		"ID=ubuntu\nVERSION_ID=\"24.04\"\nVERSION_ID=\"26.04\"\n": "more than one VERSION_ID",
	} {
		withOSRelease(t, body)
		err := CheckHost()
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: %v, want %q", body, err, want)
		}
	}
	osReleasePath = filepath.Join(t.TempDir(), "absent")
	if CheckHost() == nil {
		t.Error("an unidentified host was accepted")
	}
}

// The complete transaction works for a Linux target: install, update, the
// writer-owned pair, and a shim using Ubuntu's digest tool (TS-06.R40, R42).
func TestLinuxTargetTransaction(t *testing.T) {
	for _, id := range []string{"linux-amd64", "linux-arm64"} {
		t.Run(id, func(t *testing.T) {
			withTarget(t, id)
			l := NewLayout(filepath.Join(t.TempDir(), "root"))
			for _, version := range []string{"1.0.0", "2.0.0"} {
				archive, m := releaseFrom(t, buildFakeVersion(t, t.TempDir(), version), version)
				if _, err := l.Install(archive, m); err != nil {
					t.Fatal(err)
				}
			}
			if err := l.Rollback(); err != nil {
				t.Fatal(err)
			}
			cur, _, _ := l.Current()
			prev, _, _ := l.Previous()
			if cur != "chuck-1.0.0-"+id || prev != "chuck-2.0.0-"+id {
				t.Fatalf("pair = %s, %s", cur, prev)
			}
			shim, err := os.ReadFile(l.ShimPath())
			if err != nil || !strings.Contains(string(shim), "/usr/bin/sha256sum <") || strings.Contains(string(shim), "shasum") {
				t.Fatalf("shim: %v\n%s", err, shim)
			}
		})
	}
}

// A Linux root never accepts the Mac's legacy layout, another CPU's archive or
// an Antigravity payload (TS-06.R40, R41).
func TestLinuxRefusesForeignReleases(t *testing.T) {
	withTarget(t, "linux-amd64")
	foreignArchive, foreign := releaseFrom(t, buildFakeVersion(t, t.TempDir(), "1.0.0"), "1.0.0")
	withTarget(t, "linux-arm64")
	l := NewLayout(filepath.Join(t.TempDir(), "root"))
	if _, err := l.Install(foreignArchive, foreign); err == nil {
		t.Fatal("installed another CPU's release")
	}
	// A manifest relabeled for this host still names the wrong contents.
	relabeled := foreign
	relabeled.Target, relabeled.Archive = "linux-arm64", "chuck-1.0.0-linux-arm64.tar.gz"
	if _, err := l.Install(foreignArchive, relabeled); err == nil || !strings.Contains(err.Error(), "top-level") {
		t.Fatalf("relabeled archive: %v", err)
	}
	if _, ok, _ := l.Current(); ok {
		t.Fatal("a refused install selected a release")
	}

	dir := buildFakeVersion(t, t.TempDir(), "1.0.0")
	if err := os.Rename(filepath.Join(dir, internalManifestName), filepath.Join(dir, legacyManifestName)); err != nil {
		t.Fatal(err)
	}
	if VerifyLayout(dir) == nil {
		t.Fatal("a Linux release accepted the legacy layout")
	}
	dir = buildFakeVersion(t, t.TempDir(), "1.0.0")
	payload := filepath.Join(dir, antigravityComponentPath)
	if err := os.MkdirAll(filepath.Dir(payload), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(payload, []byte("agy"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []*AntigravityComponent{nil, {Version: "1", Build: "1", Path: antigravityComponentPath}} {
		if verifyAntigravity(dir, c) == nil {
			t.Fatalf("a Linux release accepted Antigravity (%v)", c)
		}
	}
}

func TestCheckDestinationProtectsOtherData(t *testing.T) {
	withTarget(t, "linux-arm64")
	home := t.TempDir()
	t.Setenv("HOME", home)
	chuckHome := filepath.Join(home, ".chuck")
	mk := func(parts ...string) string {
		p := filepath.Join(append([]string{home}, parts...)...)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	mk(".chuck")
	mk("docs", "letters")
	mk("app", "versions", "chuck-1.0.0-linux-arm64")
	mk("app", "release-state")
	mk("foreign", "versions", "chuck-1.0.0-linux-amd64")
	for _, root := range []string{"app", "foreign"} {
		if err := os.WriteFile(filepath.Join(home, root, "install.lock"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(chuckHome, filepath.Join(home, "alias")); err != nil {
		t.Fatal(err)
	}
	for root, want := range map[string]string{
		"new/chuck": "", "app": "",
		".chuck": "overlaps", ".chuck/app": "overlaps", "alias/app": "overlaps",
		"":     "overlaps", // the user's home contains the Chuck home
		"docs": "not part of a Chuck installation", "foreign": "not a linux-arm64 release",
	} {
		err := NewLayout(filepath.Join(home, root)).CheckDestination(chuckHome)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: %v, want %q", root, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "new")); !os.IsNotExist(err) {
		t.Error("the check created the destination")
	}
}

// A release without this platform's assets is its own failure, never "up to
// date", and never falls through to another target's manifest.
func TestFetcherSelectsOnlyTheHostManifest(t *testing.T) {
	assets := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if body, ok := assets[r.URL.Path]; ok {
			_, _ = w.Write([]byte(body))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	api, web := githubAPI, githubWeb
	githubAPI, githubWeb = srv.URL, srv.URL
	t.Cleanup(func() { githubAPI, githubWeb = api, web })
	withTarget(t, "linux-arm64")
	manifest := func(version, target string) string {
		return `{"version":"` + version + `","target":"` + target + `","archive":"chuck-` + version + `-` + target +
			`.tar.gz","size":1,"sha256":"` + strings.Repeat("a", 64) + `"}`
	}
	const dir = "/o/r/releases/download/v2.0.0/"
	assets["/repos/o/r/releases/latest"] = `{"tag_name":"v2.0.0"}`
	assets[dir+"manifest.json"] = manifest("2.0.0", "darwin-arm64")
	assets[dir+"manifest-linux-amd64.json"] = manifest("2.0.0", "linux-amd64")
	if _, err := NewGitHubFetcher("o/r").Latest(context.Background()); !errors.Is(err, ErrNoPlatformRelease) {
		t.Fatalf("missing asset: %v", err)
	}
	assets[dir+"manifest-linux-arm64.json"] = manifest("2.0.0", "linux-amd64")
	if _, err := NewGitHubFetcher("o/r").Latest(context.Background()); err == nil {
		t.Fatal("accepted a crossed manifest")
	}
	assets[dir+"manifest-linux-arm64.json"] = manifest("1.9.0", "linux-arm64")
	if _, err := NewGitHubFetcher("o/r").Latest(context.Background()); err == nil {
		t.Fatal("accepted a manifest for another version")
	}
	assets[dir+"manifest-linux-arm64.json"] = manifest("2.0.0", "linux-arm64")
	if m, err := NewGitHubFetcher("o/r").Latest(context.Background()); err != nil || m.Target != "linux-arm64" {
		t.Fatalf("host manifest: %+v, %v", m, err)
	}
}

// An inherited descriptor confers the lock only when it is this root's lock
// file and nobody else holds it, and closing it leaves the parent's claim.
func TestAdoptLockVerifiesTheDescriptor(t *testing.T) {
	l := newLayout(t)
	open := func(path string) *os.File {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	dup := func(f *os.File) int {
		t.Helper()
		// A descriptor sharing the open file description, as a child inherits.
		fd, err := syscall.Dup(int(f.Fd()))
		if err != nil {
			t.Fatal(err)
		}
		return fd
	}
	other := open(filepath.Join(t.TempDir(), "install.lock"))
	defer other.Close()
	if _, err := l.AdoptLock(dup(other)); err == nil {
		t.Fatal("adopted another file as the install lock")
	}
	if _, err := l.AdoptLock(0); err == nil {
		t.Fatal("adopted standard input as the install lock")
	}
	held, err := l.Lock()
	if err != nil {
		t.Fatal(err)
	}
	stranger := open(l.LockPath())
	defer stranger.Close()
	if _, err := l.AdoptLock(dup(stranger)); !errors.Is(err, ErrLocked) {
		t.Fatalf("adopted a lock another process holds: %v", err)
	}
	adopted, err := l.AdoptLock(dup(held.f))
	if err != nil {
		t.Fatal(err)
	}
	if err := adopted.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Lock(); !errors.Is(err, ErrLocked) {
		t.Fatalf("releasing the adopted copy unlocked the holder: %v", err)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
}

// The final writer stays protected after its parent dies (TS-06.R42).
func TestHandedOffLockOutlivesTheParent(t *testing.T) {
	withTarget(t, "linux-amd64")
	l := newLayout(t)
	held, err := l.Lock()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command("sh", "-c", "read _")
	args := held.HandOff(child)
	if len(args) != 2 || args[0] != "--lock-fd" || args[1] != "3" {
		t.Fatalf("handoff args = %q", args)
	}
	stdin, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	_ = held.f.Close() // what a killed parent does: no LOCK_UN
	if _, err := l.Lock(); !errors.Is(err, ErrLocked) {
		t.Errorf("a contender took the lock from the live writer: %v", err)
	}
	stdin.Close()
	_ = child.Wait()
	after, err := l.Lock()
	if err != nil {
		t.Fatalf("lock after the writer exited: %v", err)
	}
	_ = after.Release()
}
