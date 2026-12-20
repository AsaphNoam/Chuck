package release_test

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/AsaphNoam/Chuck/internal/backend/providerexec"
	"github.com/AsaphNoam/Chuck/internal/release"
)

// The verified layout names exactly the bundle the resolver selects: an
// explicit Bundle choice under the published root finds both providers and
// ignores Installed overrides, without any global install (TS-06.R30,
// FS-09.A45). This runs the real resolver, so a layout path that launch does
// not use, or an override that wins in Bundled mode, fails here.
func TestPublishedRootSelectsTheBundledProviders(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the release bundle exists only for macOS (TS-06.R13)")
	}
	l, name := release.BuildRunnableVersionForTest(t, t.TempDir(), "1.0.0")
	if err := release.VerifyLayout(l.VersionDir(name)); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(l.VersionDir(name), "runtime")
	for _, typ := range []string{"claude-acp", "codex-acp"} {
		sel, _ := providerexec.Resolve(providerexec.Input{BackendType: typ, Mode: "bundled", ProcessEnv: []string{
			"PATH=/usr/bin:/bin", providerexec.RuntimeRootEnv + "=" + root, "CLAUDE_CODE_EXECUTABLE=/custom", "CODEX_PATH=/custom",
		}})
		if !sel.Available() || sel.Source != providerexec.SourceBundled ||
			!strings.HasPrefix(sel.Path, root+string(filepath.Separator)) {
			t.Errorf("%s bundle = %+v", typ, sel)
		}
	}
}
