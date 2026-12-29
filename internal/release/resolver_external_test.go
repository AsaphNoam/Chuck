package release_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/release"
)

// A retained predecessor still verifies for rollback, but its private paths
// cannot serve as installed providers for the current resolver (TS-04.R148).
func TestPredecessorLayoutDoesNotSupplyInstalledProviders(t *testing.T) {
	if release.HostTarget().Platform == "" {
		t.Skip("no release packages this platform")
	}
	l, name := release.BuildRunnableVersionForTest(t, t.TempDir(), "1.0.0")
	if err := release.VerifyLayout(l.VersionDir(name)); err != nil {
		t.Fatal(err)
	}
	previous := filepath.Join(l.VersionDir(name), "runtime")
	root := filepath.Join(l.VersionDir(release.VersionDirName("2.0.0")), "runtime")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{"claude-acp", "codex-acp"} {
		p, _ := providerexec.ForBackendType(typ)
		target := release.HostTarget()
		executable := filepath.Join(previous, release.BundledRelPath(p.ID, target.GOOS, target.GOARCH))
		links, external := t.TempDir(), t.TempDir()
		if err := os.Symlink(executable, filepath.Join(links, p.Command)); err != nil {
			t.Fatal(err)
		}
		installed := filepath.Join(external, p.Command)
		if err := os.WriteFile(installed, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		privatePaths := []string{filepath.Dir(executable), links}
		alternate := strings.Replace(executable, "/versions/", "/Versions/", 1)
		if alternate != executable {
			if _, err := os.Stat(alternate); err == nil {
				aliasLinks := t.TempDir()
				if err := os.Symlink(alternate, filepath.Join(aliasLinks, p.Command)); err != nil {
					t.Fatal(err)
				}
				privatePaths = append(privatePaths, filepath.Dir(alternate), aliasLinks)
			}
		}
		for _, private := range privatePaths {
			resolve := func(path string) providerexec.Selection {
				sel, _ := providerexec.Resolve(providerexec.Input{BackendType: typ, ProcessEnv: []string{
					"PATH=" + path, providerexec.RuntimeRootEnv + "=" + root,
				}})
				return sel
			}
			if sel := resolve(private); sel.State != providerexec.StateMissing {
				t.Errorf("%s resolved a private predecessor: %+v", typ, sel)
			}
			if sel := resolve(private + string(os.PathListSeparator) + external); sel.Path != installed {
				t.Errorf("%s selected %q, want %q", typ, sel.Path, installed)
			}
		}
	}
}
