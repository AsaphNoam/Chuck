#!/usr/bin/env bash
# Prove an assembled or extracted release runs on this computer: every shared
# library resolves, and both ACP adapters start against their bundled provider
# (TS-06.R41). Assembly runs it before packaging; the release workflow repeats
# it on the packaged archive under each supported Ubuntu release.
set -euo pipefail

die() { echo "error: $*" >&2; exit 1; }
[ $# = 1 ] && [ -x "$1/libexec/chuck" ] || die "usage: check-runtime.sh VERSION_DIRECTORY"
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
root="$(cd "$1" && pwd)"
{ read -r _ && read -r _ && read -r claude && read -r codex; } < <("$root/libexec/chuck" release target) \
  || die "this release does not match this computer"

if [ "$(uname -s)" = Linux ]; then
  for exe in libexec/chuck runtime/node/bin/node "runtime/$claude" "runtime/$codex"; do
    # ldd fails for a static executable, which has nothing to resolve.
    libraries="$(ldd "$root/$exe" 2>&1 || true)"
    ! grep -q 'not found' <<<"$libraries" || die "$exe needs a library this computer does not have: $libraries"
  done
fi
"$root/runtime/node/bin/node" "$here/test-adapter-startup.mjs" "$root/runtime" "$claude" "$codex"
