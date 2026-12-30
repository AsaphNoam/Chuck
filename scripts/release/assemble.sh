#!/usr/bin/env bash
# Assemble this computer's self-contained release runtime. This is a release
# builder tool, not the end-user installer: it requires Go, npm, and a verified
# Node distribution archive supplied by CI or the release operator. Linux
# archives are built on Ubuntu 24.04, the oldest supported system, so their C
# library requirement also holds on later releases (TS-06.R41).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

VERSION="${VERSION:-${1:-}}"
NODE_TARBALL="${NODE_TARBALL:-}"
NODE_VERSION="${NODE_VERSION:-22.22.0}"
# Published by nodejs.org for each node-v22.22.0-<platform>.tar.gz. These pins
# keep the private runtime input reproducible; changing them is a deliberate
# release dependency update and requires refreshing the matching Node archive.
node_sha256() {
  case "$1" in
    darwin-arm64) echo 5ed4db0fcf1eaf84d91ad12462631d73bf4576c1377e192d222e48026a902640 ;;
    linux-x64) echo c33c39ed9c80deddde77c960d00119918b9e352426fd604ba41638d6526a4744 ;;
    linux-arm64) echo 25ba95dfb96871fa2ef977f11f95ea90818c8fa15c0f2110771db08d4ba423be ;;
    *) return 1 ;;
  esac
}
# Defines the adapter versions used by the manifest and the shared staging step.
source scripts/release/prepare-adapters.sh
OUT_DIR="${OUT_DIR:-$ROOT/dist/release}"

[ -n "$VERSION" ] || die "set VERSION or pass the release version as the first argument"
[ -n "$NODE_TARBALL" ] || die "set NODE_TARBALL to a verified Node ${NODE_VERSION} tarball for this computer"
[ -f "$NODE_TARBALL" ] || die "NODE_TARBALL does not exist: $NODE_TARBALL"
if [ "$(uname -s)" = Linux ]; then
  (. /etc/os-release && [ "$ID" = ubuntu ] && [ "$VERSION_ID" = 24.04 ]) \
    || die "assemble Linux releases on Ubuntu 24.04"
fi
command -v go >/dev/null || die "Go is required to assemble a release"
command -v npm >/dev/null || die "npm is required to build the embedded UI"

work="$(mktemp -d "${TMPDIR:-/tmp}/chuck-release.XXXXXX")"
cleanup() { rm -rf "$work"; }
trap cleanup EXIT

echo "==> Building embedded Chuck ${VERSION}"
make dist VERSION="$VERSION"
{ read -r TARGET && read -r PLATFORM; } \
  < <(bin/chuck release target) || die "this computer has no release target"
NODE_SHA256="$(node_sha256 "$PLATFORM")" || die "no pinned Node ${NODE_VERSION} for ${PLATFORM}"

stage="$work/chuck-${VERSION}-${TARGET}"
mkdir -p "$stage/libexec" "$stage/runtime"
cp bin/chuck "$stage/libexec/chuck"

echo "==> Installing private Node ${NODE_VERSION}"
node_sum="$(sha256 "$NODE_TARBALL")"
[ "$node_sum" = "$NODE_SHA256" ] || die "NODE_TARBALL checksum does not match the pinned Node ${NODE_VERSION} distribution"
tar -xzf "$NODE_TARBALL" -C "$work"
node_source="$work/node-v${NODE_VERSION}-${PLATFORM}"
[ -x "$node_source/bin/node" ] || die "NODE_TARBALL is not the Node ${NODE_VERSION} ${PLATFORM} distribution"
mv "$node_source" "$stage/runtime/node"

PATH="$stage/runtime/node/bin:$PATH" prepare_release_adapters "$stage/runtime"

scripts/release/check-runtime.sh "$stage"

"$stage/libexec/chuck" release wrapper --dir "$stage"
"$stage/libexec/chuck" release manifest --dir "$stage" --version "$VERSION" \
  --node "$NODE_VERSION" --claude-acp "$CLAUDE_ACP_COMPONENT_VERSION" --codex-acp "$CODEX_ACP_COMPONENT_VERSION"

mkdir -p "$OUT_DIR"
"$stage/libexec/chuck" release package --dir "$stage" --output-dir "$OUT_DIR" --version "$VERSION"
echo "==> ${TARGET} release assets written to ${OUT_DIR}"
