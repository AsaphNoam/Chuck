package release_test

import (
	"path/filepath"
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
	root := filepath.Join(l.VersionDir(name), "runtime")
	for _, typ := range []string{"claude-acp", "codex-acp"} {
		p, _ := providerexec.ForBackendType(typ)
		target := release.HostTarget()
		executable := filepath.Join(root, release.BundledRelPath(p.ID, target.GOOS, target.GOARCH))
		sel, _ := providerexec.Resolve(providerexec.Input{BackendType: typ, ProcessEnv: []string{
			"PATH=" + filepath.Dir(executable), providerexec.RuntimeRootEnv + "=" + root,
		}})
		if sel.State != providerexec.StateMissing {
			t.Errorf("%s resolver selected a private predecessor executable: %+v", typ, sel)
		}
	}
}
