package release

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// treeState records every path, mode, link target and file's bytes below root,
// so a refusal that touched anything is visible.
func treeState(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		content := ""
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			content, err = os.Readlink(path)
		case info.Mode().IsRegular():
			content, err = ChecksumFile(path)
		}
		fmt.Fprintln(&b, path, info.Mode(), content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(rel, "/") {
			if err := os.MkdirAll(path, 0o755); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func fakeRelease(t *testing.T, version string) (string, ReleaseManifest) {
	t.Helper()
	return releaseFrom(t, buildFakeVersion(t, t.TempDir(), version), version)
}

func mustInstall(t *testing.T, l *Layout, version string) {
	t.Helper()
	archive, m := fakeRelease(t, version)
	if _, err := l.Install(archive, m); err != nil {
		t.Fatalf("install %s: %v", version, err)
	}
}

// Names Chuck also uses do not make a directory Chuck's: a source build's
// bin/chuck and somebody's staging area are refused before anything in the
// tree changes, while everything an interrupted install leaves is accepted
// (TS-06.R42).
func TestCheckDestinationRequiresChuckOwnership(t *testing.T) {
	withTarget(t, "linux-arm64")
	home := t.TempDir()
	t.Setenv("HOME", home)
	manifest := hostTarget.Manifest
	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"source command":              {map[string]string{"bin/chuck": "mine"}, "has not installed anything there"},
		"source command and lock":     {map[string]string{"bin/chuck": "mine", "install.lock": ""}, "bin/chuck was not installed by Chuck"},
		"other commands":              {map[string]string{"bin/tool": "mine"}, "has not installed anything there"},
		"unrelated staging":           {map[string]string{"staging/bootstrap.abcdef/notes": "mine"}, "has not installed anything there"},
		"unrelated staging and lock":  {map[string]string{"staging/bootstrap.abcdef/notes": "mine", "install.lock": ""}, "staging/bootstrap.abcdef"},
		"notes in an extracted build": {map[string]string{"staging/bootstrap.abcdef/" + VersionDirName("1.0.0") + "/notes": "mine", "install.lock": ""}, "staging/bootstrap.abcdef"},
		"notes in a familiar folder":  {map[string]string{"staging/bootstrap.abcdef/chuck-personal-linux-arm64/libexec/chuck": "mine", "install.lock": ""}, "staging/bootstrap.abcdef"},
		"folder named like a file":    {map[string]string{"staging/bootstrap.abcdef/" + manifest + "/notes": "mine", "install.lock": ""}, "staging/bootstrap.abcdef"},
		"another program's lock":      {map[string]string{"install.lock": "1234"}, "install.lock was not created by Chuck"},
		"file named like a folder":    {map[string]string{"versions": "mine", "install.lock": ""}, "versions is not a directory"},

		"empty": {map[string]string{"bin/": "", "versions/": "", "staging/": "", "admissions/": "", "release-state/": ""}, ""},
		"interrupted download": {map[string]string{"install.lock": "", "staging/bootstrap.abcdef/" + manifest: "{",
			"staging/bootstrap.abcdef/" + hostTarget.ArchiveName("1.0.0"): "x", "staging/bootstrap.ghijkl/": "",
			"staging/bootstrap.abcdef/" + VersionDirName("1.0.0") + "/libexec/chuck": "x"}, ""},
		"interrupted activation": {map[string]string{"install.lock": "", "bin/": "", "versions/" + VersionDirName("1.0.0") + "/x": "",
			"staging/stage-12/" + VersionDirName("1.0.0") + "/x": "", "release-state/writer": "x"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "root")
			writeFiles(t, root, tc.files)
			before := treeState(t, root)
			err := NewLayout(root).CheckDestination(filepath.Join(home, ".chuck"))
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("error %v, want %q", err, tc.want)
			}
			if after := treeState(t, root); after != before {
				t.Errorf("the check changed the tree:\n%s\nwas\n%s", after, before)
			}
		})
	}

	// A converted root keeps its shim repair: whatever replaced the command.
	l := NewLayout(filepath.Join(t.TempDir(), "root"))
	mustInstall(t, l, "1.0.0")
	writeFiles(t, l.Root(), map[string]string{"bin/chuck": "replaced"})
	if err := l.CheckDestination(filepath.Join(home, ".chuck")); err != nil {
		t.Fatalf("shim repair refused: %v", err)
	}
	archive, m := fakeRelease(t, "1.0.0")
	if _, err := l.Install(archive, m); !errors.Is(err, ErrRecovered) || !l.shimMatches() {
		t.Fatalf("shim repair: %v", err)
	}
}

// Losing only the sealed seed must not turn a live installation into a fresh
// one, whichever release is installed over it (TS-06.R39).
func TestMissingSeedPreservesTheLiveSelection(t *testing.T) {
	for _, id := range []string{"darwin-arm64", "linux-amd64"} {
		t.Run(id, func(t *testing.T) {
			withTarget(t, id)
			for name, lose := range map[string][]string{
				"seed":           {"release-state/seed.json"},
				"seed and shim":  {"release-state/seed.json", "bin/chuck"},
				"seed and links": {"release-state/seed.json", "release-state/current", "release-state/previous", "release-state/pair.json"},
			} {
				l := NewLayout(filepath.Join(t.TempDir(), "root"))
				mustInstall(t, l, "1.0.0")
				mustInstall(t, l, "2.0.0")
				for _, rel := range lose {
					if err := os.Remove(filepath.Join(l.Root(), rel)); err != nil {
						t.Fatal(err)
					}
				}
				before := treeState(t, l.Root())
				for _, version := range []string{"3.0.0", "2.0.0", "1.0.0"} {
					archive, m := fakeRelease(t, version)
					if _, err := l.Install(archive, m); err == nil || !strings.Contains(err.Error(), "seed.json is missing") ||
						!strings.Contains(err.Error(), appRootEnv) {
						t.Errorf("%s: installing %s: %v", name, version, err)
					}
				}
				if err := l.Rollback(); err == nil || errors.Is(err, ErrNoPrevious) {
					t.Errorf("%s: rollback: %v", name, err)
				}
				if after := treeState(t, l.Root()); after != before {
					t.Errorf("%s: a refusal changed the tree:\n%s\nwas\n%s", name, after, before)
				}
			}
		})
	}
}

// An installation interrupted before its seed was sealed is still a first
// install, and an interrupted Mac cutover still imports the legacy pair as it
// is on retry (TS-06.R39).
func TestInterruptedCutoverStillInstalls(t *testing.T) {
	unseal := func(t *testing.T, l *Layout, pair releasePair) {
		t.Helper()
		for _, rel := range []string{"release-state/seed.json", "bin/chuck", "release-state/current", "release-state/previous"} {
			if err := os.Remove(filepath.Join(l.Root(), rel)); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
		if err := l.publishEffectivePointer("current", pair.Current.Name); err != nil {
			t.Fatal(err)
		}
		if err := writeReleaseRecord(l.statePath("pair.json"), pair); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("first install", func(t *testing.T) {
		withTarget(t, "linux-arm64")
		l := NewLayout(filepath.Join(t.TempDir(), "root"))
		mustInstall(t, l, "1.0.0")
		unseal(t, l, releasePair{})
		mustInstall(t, l, "2.0.0")
		if cur, _, _ := l.Current(); cur != VersionDirName("2.0.0") {
			t.Fatalf("current = %s", cur)
		}
	})
	t.Run("legacy import", func(t *testing.T) {
		withTarget(t, "darwin-arm64")
		l := NewLayout(filepath.Join(t.TempDir(), "root"))
		legacy := func(version string) {
			dir := buildFakeVersion(t, t.TempDir(), version)
			if err := os.Rename(filepath.Join(dir, internalManifestName), filepath.Join(dir, legacyManifestName)); err != nil {
				t.Fatal(err)
			}
			archive, m := releaseFrom(t, dir, version)
			if _, err := l.Install(archive, m); err != nil {
				t.Fatal(err)
			}
		}
		legacy("0.1.0")
		// The retry is of the same archive, as the published one would be.
		archive, m := releaseFrom(t, buildFakeVersion(t, t.TempDir(), "1.0.0"), "1.0.0")
		install := func() {
			t.Helper()
			if _, err := l.Install(archive, m); err != nil {
				t.Fatal(err)
			}
		}
		install()
		first, err := l.checkedSelection(VersionDirName("0.1.0"))
		if err != nil {
			t.Fatal(err)
		}
		unseal(t, l, releasePair{Current: first})
		legacy("0.2.0") // the old command stays usable until the retry
		install()
		cur, _, _ := l.Current()
		prev, _, _ := l.Previous()
		if cur != VersionDirName("1.0.0") || prev != VersionDirName("0.2.0") {
			t.Fatalf("pair = %s, %s", cur, prev)
		}
	})
}

// Every mutation shares one preflight, and it only reads (TS-06.R40, R42).
func TestPreflightRefusesWithoutChanging(t *testing.T) {
	withTarget(t, "linux-amd64")
	home := t.TempDir()
	t.Setenv("HOME", home)
	chuckHome := filepath.Join(home, ".chuck")
	writeFiles(t, chuckHome, map[string]string{"config.json": "{}"})
	l := NewLayout(filepath.Join(home, "app"))
	mustInstall(t, l, "1.0.0")
	mustInstall(t, l, "2.0.0")
	if err := os.Chmod(l.BinDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	ubuntu := "ID=ubuntu\nVERSION_ID=\"24.04\"\n"
	for _, tc := range []struct {
		name, osRelease, root, want string
	}{
		{"supported", ubuntu, l.Root(), ""},
		{"upgraded distribution", "ID=ubuntu\nVERSION_ID=\"25.10\"\n", l.Root(), "detected ubuntu 25.10"},
		{"Chuck home", ubuntu, chuckHome, "overlaps the Chuck home"},
	} {
		withOSRelease(t, tc.osRelease)
		before := treeState(t, home)
		err := NewLayout(tc.root).Preflight(chuckHome)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		}
		if after := treeState(t, home); after != before {
			t.Errorf("%s: changed the tree", tc.name)
		}
	}
}

// A field given twice could name one release to the bootstrap and another to
// Go, so every reader refuses it in either order (TS-06.R40).
func TestReleaseMetadataMustBeUnambiguous(t *testing.T) {
	withTarget(t, "linux-arm64")
	const pre, post = `"version":"2.0.0",`, `"archive":"chuck-2.0.0-linux-arm64.tar.gz","size":1,"sha256":"` + "%s" + `"`
	body := func(target string) string {
		return "{" + pre + target + "," + fmt.Sprintf(post, strings.Repeat("a", 64)) + "}"
	}
	const own, other = `"target":"linux-arm64"`, `"target":"linux-amd64"`
	cases := map[string]struct {
		body string
		ok   bool
	}{
		"single":         {body(own), true},
		"trailing space": {body(own) + "\n", true},
		"host last":      {body(other + "," + own), false},
		"host first":     {body(own + "," + other), false},
		"same twice":     {body(own + "," + own), false},
		"other case":     {body(`"Target":"linux-amd64",` + own), false},
		"folded letter":  {body(own + `,"ver` + "\u017f" + `ion":"2.0.0"`), false},
		"escaped name":   {body(`"\u0074arget":"linux-amd64",` + own), false},
		"nested":         {body(own + `,"extra":{"a":1,"a":2}`), false},
		"trailing value": {body(own) + body(other), false},
		"trailing junk":  {body(own) + "x", false},
	}
	served := ""
	latest := `{"tag_name":"v2.0.0"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/latest") {
			fmt.Fprint(w, latest)
			return
		}
		fmt.Fprint(w, served)
	}))
	defer srv.Close()
	api, web := githubAPI, githubWeb
	githubAPI, githubWeb = srv.URL, srv.URL
	t.Cleanup(func() { githubAPI, githubWeb = api, web })
	for name, tc := range cases {
		served = tc.body
		if _, err := NewGitHubFetcher("o/r").Latest(context.Background()); (err == nil) != tc.ok {
			t.Errorf("fetcher, %s: %v", name, err)
		}
		path := filepath.Join(t.TempDir(), "m.json")
		writeFiles(t, filepath.Dir(path), map[string]string{"m.json": tc.body})
		if _, err := ReadReleaseManifest(path); (err == nil) != tc.ok {
			t.Errorf("installer, %s: %v", name, err)
		}
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{internalManifestName: tc.body})
		if _, err := ReadInternalManifest(dir); (err == nil) != tc.ok {
			t.Errorf("internal manifest, %s: %v", name, err)
		}
	}
	served = body(own)
	latest = `{"tag_name":"v2.0.0","tag_name":"v2.0.0"}`
	if _, err := NewGitHubFetcher("o/r").Latest(context.Background()); err == nil {
		t.Error("accepted an ambiguous latest release")
	}
}

// A release that lost only its archive cannot be fixed by retrying, unlike an
// unreachable server (FS-10.R14, R30).
func TestDownloadSeparatesAMissingArchiveFromAFailure(t *testing.T) {
	withTarget(t, "linux-arm64")
	status := http.StatusNotFound
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
	defer srv.Close()
	web := githubWeb
	githubWeb = srv.URL
	t.Cleanup(func() { githubWeb = web })
	m := ReleaseManifest{Version: "2.0.0", Archive: hostTarget.ArchiveName("2.0.0")}
	_, err := NewGitHubFetcher("o/r").Download(context.Background(), m, t.TempDir())
	if !errors.Is(err, ErrNoPlatformRelease) || !strings.Contains(err.Error(), m.Archive) || !strings.Contains(err.Error(), "--version") {
		t.Errorf("missing archive: %v", err)
	}
	status = http.StatusBadGateway
	if _, err := NewGitHubFetcher("o/r").Download(context.Background(), m, t.TempDir()); err == nil || errors.Is(err, ErrNoPlatformRelease) {
		t.Errorf("server failure: %v", err)
	}
}
