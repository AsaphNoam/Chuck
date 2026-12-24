package release

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// wrapperScript is the private-runtime wrapper shipped inside every archive at
// bin/chuck. It publishes the release's managed runtime root and execs the
// FTS5 Go binary. It deliberately leaves PATH and every provider executable
// override untouched: managed adapters launch through absolute private
// Node/entrypoint paths, and the shared resolver chooses the user's installed
// provider or this release's bundle per backend (TS-06.R30, TS-04.R75). It
// resolves its own location, so it works both directly and through the current
// pointer (TS-06.R15). pwd -P resolves the physical version directory (not the
// current symlink), so a running process keeps using its own immutable runtime
// even if an update repoints current mid-run (FS-10.R7).
const wrapperScript = `#!/bin/sh
# Chuck private-runtime wrapper (generated; do not edit).
set -e
here="$(cd "$(dirname "$0")" && pwd -P)"
root="$(cd "$here/.." && pwd -P)"
CHUCK_RUNTIME_ROOT="$root/runtime"
export CHUCK_RUNTIME_ROOT
exec "$root/libexec/chuck" "$@"
`

// WriteWrapper writes the private-runtime wrapper into a version directory being
// assembled (versionDir/bin/chuck). Assembly and tests share it (INV §2).
func WriteWrapper(versionDir string) error {
	bin := filepath.Join(versionDir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(bin, "chuck"), []byte(wrapperScript), 0o755)
}

// WriteShim writes the stable user command shim at <appRoot>/bin/chuck. The
// shim bakes in the absolute path to the current pointer, so a fixed PATH entry
// (the one directory Chuck owns) always resolves to the active release
// (TS-06.R16, FS-10.R3). It is rewritten idempotently on every install/update.
func (l *Layout) WriteShim() error {
	return publishFile(l.ShimPath(), 0o755, func(w io.Writer) error {
		_, err := io.WriteString(w, l.shimScript())
		return err
	})
}

func (l *Layout) shimMatches() bool {
	info, err := os.Lstat(l.ShimPath())
	return err == nil && info.Mode().Perm()&0o111 != 0 && bytes.Equal(l.readShim(), []byte(l.shimScript()))
}

// isStableShim reports whether bin/chuck is the command Chuck installs after a
// cutover, whichever root path it was written for.
func (l *Layout) isStableShim() bool {
	return bytes.HasSuffix(l.readShim(), []byte("\nexport CHUCK_APP_ROOT\n"+stableShimBody()))
}

func (l *Layout) readShim() []byte {
	info, err := os.Lstat(l.ShimPath())
	if err != nil || !info.Mode().IsRegular() || info.Size() > 8192 {
		return nil
	}
	data, _ := os.ReadFile(l.ShimPath())
	return data
}

func (l *Layout) shimScript() string {
	if !l.Converted() {
		return "#!/bin/sh\nexec " + shellSingleQuote(filepath.Join(l.CurrentLink(), "bin", "chuck")) + " \"$@\"\n"
	}
	return "#!/bin/sh\nCHUCK_APP_ROOT=" + shellSingleQuote(l.root) + "\nexport CHUCK_APP_ROOT\n" + stableShimBody()
}

// stableShimBody uses the host's fixed system digest tool. The Mac text must
// not change: shimMatches treats any difference as a shim needing repair.
func stableShimBody() string {
	if hostTarget.GOOS == "linux" {
		return strings.Replace(macShimBody, "/usr/bin/shasum -a 256", "/usr/bin/sha256sum", 1)
	}
	return macShimBody
}

const macShimBody = `state="$CHUCK_APP_ROOT/release-state"
repair() {
  echo "Chuck release writer is unavailable. Run the supporting Chuck installer to repair this application root." >&2
  exit 1
}
if [ "${1:-}" = update ]; then
  [ ! -L "$state" ] && [ -d "$state" ] || repair
  [ ! -L "$state/writer" ] && [ -f "$state/writer" ] || repair
  IFS=' ' read -r digest version rest < "$state/writer" || repair
  [ "${#digest}" -eq 64 ] && [ -z "$rest" ] && [ -n "$version" ] || repair
  case "$digest" in *[!0-9a-f]*) repair ;; esac
  writer="$state/writer-$digest"
  [ ! -L "$writer" ] && [ -f "$writer" ] && [ -x "$writer" ] || repair
  sum="$(/usr/bin/shasum -a 256 < "$writer")" || repair
  [ "${sum%% *}" = "$digest" ] || repair
  unset CHUCK_RUNTIME_ROOT
  exec "$writer" "$@"
fi
exec "$state/current/bin/chuck" "$@"
`
