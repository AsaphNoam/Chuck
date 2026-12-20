package release

import "testing"

// BuildRunnableVersionForTest lets the external resolver test assemble a
// verified layout without an import cycle through providerexec.
func BuildRunnableVersionForTest(t *testing.T, root, version string) (*Layout, string) {
	t.Helper()
	l := NewLayout(root)
	return l, buildRunnableVersion(t, l, version)
}
