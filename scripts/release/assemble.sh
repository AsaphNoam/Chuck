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
ANTIGRAVITY_EXECUTABLE="${ANTIGRAVITY_EXECUTABLE:-}"
ANTIGRAVITY_COMPONENT="${ANTIGRAVITY_COMPONENT:-}"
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
CLAUDE_ACP_VERSION="0.115.1"
CLAUDE_ACP_COMPONENT_VERSION="${CLAUDE_ACP_VERSION}+chuck.1"
# Claude ACP ships its v1 agent as dist/v1/acp-agent.js and the fork helper as
# dist/fork-session.js; every patched file is pinned before and after patching.
CLAUDE_ACP_SOURCE_SHA256="8c0ffac5908ce1d875b06a9667451d048579955a60987d56eb1db9cb4aee035d"
# Each adapter patch is applied in order with a pinned output; *_PATCHED_SHA256
# is the final artifact after every patch.
CLAUDE_ACP_BACKGROUND_QUOTA_SHA256="72d718baa8b86ffc8b711c7d4d436b9cb3e64359d273c39c592c8672368ac92f"
CLAUDE_ACP_QUOTA_READ_SHA256="a31b1f0b76146dfee2221e89cd863eaefd578efb5a96d472b28f4976fec89d3a"
CLAUDE_ACP_COMPLETE_TURN_SHA256="a8bc23c1f6bec6250dbc405a6500a195448e27eefcedfddf461255dfa731a3ab"
CLAUDE_ACP_PATCHED_SHA256="b094d2ca66bd0bfba3ff12f86d8bf95115899a05c0371a58ce6568fe3a935308"
CLAUDE_ACP_FORK_SOURCE_SHA256="42797d5fadc27c23d6183cc447bcad1f7b9a9505ccd56d8158ba1818175098fc"
CLAUDE_ACP_FORK_PATCHED_SHA256="32024a6d4fc5278da1a35afbd42f7414ab0ffa6faec7c9ad0d27af30a146a15b"
CODEX_ACP_VERSION="2.13.0"
CODEX_ACP_COMPONENT_VERSION="${CODEX_ACP_VERSION}+chuck.1"
CODEX_ACP_SOURCE_SHA256="a1c465ed2667750c1edf30dd459889bb975f7e011a48ea5f64463687ffe4a23b"
CODEX_ACP_QUOTA_READ_SHA256="22d616f378e07092f91f9e025fe8ec9f5cbbfd438c19960f4ceb1603784b6c10"
CODEX_ACP_COMPLETE_TURN_SHA256="8e2fa1704986953eb8f8175f16f86df188ac653a5af47c2284db498d3b8d7f1a"
CODEX_ACP_PATCHED_SHA256="4d8deb311deefff1bdc754405eb28945c927646ad2ca6265806b369bda9ed683"
# The Codex CLI is a direct runtime dependency, not just codex-acp's transitive
# one: its platform binary is the single managed Codex a backend can explicitly
# select as the Chuck bundle (TS-06.R30). Keep in step with
# scripts/release/package.json.
CODEX_CLI_VERSION="0.172.0"
OUT_DIR="${OUT_DIR:-$ROOT/dist/release}"

die() { echo "error: $*" >&2; exit 1; }
sha256() {
  if [ "$(uname -s)" = Darwin ]; then shasum -a 256 "$1"; else sha256sum "$1"; fi | awk '{print $1}'
}
[ -n "$VERSION" ] || die "set VERSION or pass the release version as the first argument"
[ -n "$NODE_TARBALL" ] || die "set NODE_TARBALL to a verified Node ${NODE_VERSION} tarball for this computer"
[ -f "$NODE_TARBALL" ] || die "NODE_TARBALL does not exist: $NODE_TARBALL"
if [ -n "$ANTIGRAVITY_EXECUTABLE" ] || [ -n "$ANTIGRAVITY_COMPONENT" ]; then
  [ -f "$ANTIGRAVITY_EXECUTABLE" ] && [ -f "$ANTIGRAVITY_COMPONENT" ] \
    || die "Antigravity staging needs both the approved executable and its component manifest"
fi
if [ "$(uname -s)" = Linux ]; then
  [ -z "$ANTIGRAVITY_EXECUTABLE$ANTIGRAVITY_COMPONENT" ] || die "Linux releases do not include Antigravity"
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
# The built executable owns the target table: archive and npm platform names,
# then the bundled providers inside the managed runtime root, which are the
# same paths the resolver selects and layout verification requires.
{ read -r TARGET && read -r PLATFORM && read -r CLAUDE_NATIVE && read -r CODEX_NATIVE; } \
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

echo "==> Installing pinned ACP adapters and Codex CLI"
cp scripts/release/package.json scripts/release/package-lock.json "$stage/runtime/"
"$stage/runtime/node/bin/npm" ci --omit=dev --prefix "$stage/runtime"
[ -f "$stage/runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist/index.js" ] || die "Claude ACP adapter was not installed"
[ -f "$stage/runtime/node_modules/@agentclientprotocol/codex-acp/dist/index.js" ] || die "Codex ACP adapter was not installed"
# The lockfile does not say which C library a package needs, so npm also
# installs the musl build of Claude Code, which Ubuntu cannot use.
rm -rf "$stage/runtime/node_modules/@anthropic-ai/claude-agent-sdk-${PLATFORM}-musl"
[ -x "$stage/runtime/$CLAUDE_NATIVE" ] || die "bundled Claude Code was not installed"
[ -x "$stage/runtime/$CODEX_NATIVE" ] || die "bundled Codex CLI was not installed"

# Claude ACP drops root quota refusals from held-turn background followups.
# Keep this repair tied to the complete reviewed upstream artifact (TS-04.R86).
claude_acp_source="$stage/runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist/v1/acp-agent.js"
claude_acp_sum="$(sha256 "$claude_acp_source")"
[ "$claude_acp_sum" = "$CLAUDE_ACP_SOURCE_SHA256" ] \
  || die "Claude ACP ${CLAUDE_ACP_VERSION} source does not match the reviewed patch input"
patch --fuzz=0 -p1 -d "$stage/runtime" < "scripts/release/patches/claude-acp-${CLAUDE_ACP_VERSION}-background-quota.patch"
claude_acp_sum="$(sha256 "$claude_acp_source")"
[ "$claude_acp_sum" = "$CLAUDE_ACP_BACKGROUND_QUOTA_SHA256" ] \
  || die "Claude ACP quota patch did not produce the complete reviewed output"
"$stage/runtime/node/bin/node" scripts/release/test-claude-quota-patch.mjs "$stage/runtime"

# Chuck's read-only quota passthrough (`_chuck/quota/read`, TS-04.R109) applies
# on top of the patch above; the contract test runs against the final bundle.
patch --fuzz=0 -p1 -d "$stage/runtime" < "scripts/release/patches/claude-acp-${CLAUDE_ACP_VERSION}-quota-read.patch"
claude_acp_sum="$(sha256 "$claude_acp_source")"
[ "$claude_acp_sum" = "$CLAUDE_ACP_QUOTA_READ_SHA256" ] \
  || die "Claude ACP quota-read patch did not produce the complete reviewed output"
"$stage/runtime/node/bin/node" scripts/release/test-claude-quota-read-patch.mjs "$stage/runtime"
"$stage/runtime/node/bin/node" scripts/release/test-claude-quota-patch.mjs "$stage/runtime"

# Chuck's complete-turn fork proof (`_meta.chuck.completeTurn`, TS-04.R113)
# extends R110's fork point on top of the quota-read patch. The quota-read test
# above pins that patch's exact initialize `_meta`, so it runs before this one.
claude_fork_source="$stage/runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist/fork-session.js"
claude_fork_sum="$(sha256 "$claude_fork_source")"
[ "$claude_fork_sum" = "$CLAUDE_ACP_FORK_SOURCE_SHA256" ] \
  || die "Claude ACP ${CLAUDE_ACP_VERSION} fork source does not match the reviewed patch input"
patch --fuzz=0 -p1 -d "$stage/runtime" < "scripts/release/patches/claude-acp-${CLAUDE_ACP_VERSION}-complete-turn-fork.patch"
claude_acp_sum="$(sha256 "$claude_acp_source")"
claude_fork_sum="$(sha256 "$claude_fork_source")"
[ "$claude_acp_sum" = "$CLAUDE_ACP_COMPLETE_TURN_SHA256" ] && [ "$claude_fork_sum" = "$CLAUDE_ACP_FORK_PATCHED_SHA256" ] \
  || die "Claude ACP complete-turn fork patch did not produce the complete reviewed output"
"$stage/runtime/node/bin/node" scripts/release/test-claude-complete-turn-patch.mjs "$stage/runtime"
"$stage/runtime/node/bin/node" scripts/release/test-claude-quota-patch.mjs "$stage/runtime"

# A queued prompt the CLI folds into another cycle gets no echo or result of
# its own; settle it at its own uuid's `completed` frame (TS-04.R114).
patch --fuzz=0 -p1 -d "$stage/runtime" < "scripts/release/patches/claude-acp-${CLAUDE_ACP_VERSION}-absorbed-prompt.patch"
claude_acp_sum="$(sha256 "$claude_acp_source")"
[ "$claude_acp_sum" = "$CLAUDE_ACP_PATCHED_SHA256" ] \
  || die "Claude ACP absorbed-prompt patch did not produce the complete reviewed output"
"$stage/runtime/node/bin/node" scripts/release/test-claude-absorbed-prompt-patch.mjs "$stage/runtime"
"$stage/runtime/node/bin/node" scripts/release/test-claude-complete-turn-patch.mjs "$stage/runtime"
"$stage/runtime/node/bin/node" scripts/release/test-claude-quota-patch.mjs "$stage/runtime"

# Codex ACP's upstream idle-safe steering replaces Chuck's former patch
# (TS-04.R120); its contract test runs against the final artifact below.
codex_acp_source="$stage/runtime/node_modules/@agentclientprotocol/codex-acp/dist/index.js"
codex_acp_sum="$(sha256 "$codex_acp_source")"
[ "$codex_acp_sum" = "$CODEX_ACP_SOURCE_SHA256" ] \
  || die "Codex ACP ${CODEX_ACP_VERSION} source does not match the reviewed patch input"

# Chuck's read-only quota passthrough (`_chuck/quota/read`, TS-04.R109) applies
# first; the final hash below is the steering-verified artifact.
patch --fuzz=0 -p1 -d "$stage/runtime" < "scripts/release/patches/codex-acp-${CODEX_ACP_VERSION}-quota-read.patch"
codex_acp_sum="$(sha256 "$codex_acp_source")"
[ "$codex_acp_sum" = "$CODEX_ACP_QUOTA_READ_SHA256" ] \
  || die "Codex ACP quota-read patch did not produce the complete reviewed output"
"$stage/runtime/node/bin/node" scripts/release/test-codex-quota-read-patch.mjs "$stage/runtime"

# Chuck's complete-turn fork proof (`_meta.chuck.completeTurn`, TS-04.R113)
# applies last; the quota-read test above pins that patch's exact `_meta`.
patch --fuzz=0 -p1 -d "$stage/runtime" < "scripts/release/patches/codex-acp-${CODEX_ACP_VERSION}-complete-turn-fork.patch"
codex_acp_sum="$(sha256 "$codex_acp_source")"
[ "$codex_acp_sum" = "$CODEX_ACP_COMPLETE_TURN_SHA256" ] \
  || die "Codex ACP complete-turn fork patch did not produce the complete reviewed output"
"$stage/runtime/node/bin/node" scripts/release/test-codex-complete-turn-patch.mjs "$stage/runtime"

# Chuck's ephemeral sidecar fork (`_meta.chuck.ephemeralFork`, TS-15.R3) applies
# last; the complete-turn test above pins the earlier initialize `_meta`.
patch --fuzz=0 -p1 -d "$stage/runtime" < "scripts/release/patches/codex-acp-${CODEX_ACP_VERSION}-ephemeral-fork.patch"
codex_acp_sum="$(sha256 "$codex_acp_source")"
[ "$codex_acp_sum" = "$CODEX_ACP_PATCHED_SHA256" ] \
  || die "Codex ACP ephemeral fork patch did not produce the complete reviewed output"
"$stage/runtime/node/bin/node" scripts/release/test-codex-ephemeral-fork-patch.mjs "$stage/runtime"
"$stage/runtime/node/bin/node" scripts/release/test-codex-steering-contract.mjs "$stage/runtime"
"$stage/runtime/node/bin/node" scripts/release/test-codex-async-question-contract.mjs "$stage/runtime"

# The direct Codex pin and codex-acp's range must dedupe. A nested second copy
# recreates the catalog/runtime contradiction that the private pin closes.
codex_package_count="$(find "$stage/runtime/node_modules" -path '*/@openai/codex/package.json' -type f | wc -l | tr -d ' ')"
[ "$codex_package_count" = "1" ] || die "private runtime resolved ${codex_package_count} Codex packages; expected exactly one"

# Prove both bundled providers run directly, without Node, before packaging:
# an explicit Bundle choice executes exactly these binaries (TS-06.R30).
codex_probe="$("$stage/runtime/$CODEX_NATIVE" --version 2>&1)" \
  || die "bundled Codex CLI is not runnable: $codex_probe"
case "$codex_probe" in
  *"$CODEX_CLI_VERSION"*) ;;
  *) die "bundled Codex CLI does not report expected version ${CODEX_CLI_VERSION}: $codex_probe" ;;
esac
claude_probe="$(HOME="$work" "$stage/runtime/$CLAUDE_NATIVE" --version 2>&1)" \
  || die "bundled Claude Code is not runnable: $claude_probe"
CLAUDE_CLI_VERSION="$(printf '%s\n' "$claude_probe" | awk 'NR==1 {print $1}')"
case "$CLAUDE_CLI_VERSION" in
  [0-9]*.[0-9]*.[0-9]*) ;;
  *) die "bundled Claude Code reported an unparseable version: $claude_probe" ;;
esac

# Codex starts these beside its own executable; a missing one fails only later,
# in the middle of a person's work.
codex_vendor="$(dirname "$(dirname "$stage/runtime/$CODEX_NATIVE")")"
codex_helpers=(bin/codex-code-mode-host codex-path/rg)
[ "$(uname -s)" != Linux ] || codex_helpers+=(codex-resources/bwrap)
for helper in "${codex_helpers[@]}"; do
  [ -x "$codex_vendor/$helper" ] || die "bundled Codex CLI is missing its ${helper} helper"
done
"$codex_vendor/codex-path/rg" --version >/dev/null || die "bundled Codex search helper is not runnable"
if [ "$(uname -s)" = Linux ]; then
  "$codex_vendor/codex-resources/bwrap" --version >/dev/null || die "bundled Codex sandbox helper is not runnable"
fi
scripts/release/check-runtime.sh "$stage"

"$stage/libexec/chuck" release wrapper --dir "$stage"
antigravity_args=()
if [ -n "$ANTIGRAVITY_EXECUTABLE" ]; then
  antigravity_args=(--antigravity-executable "$ANTIGRAVITY_EXECUTABLE" --antigravity-manifest "$ANTIGRAVITY_COMPONENT")
fi
# The release verifier checks the compiled artifact approval before staging
# any optional Antigravity bytes. The provider executable is never run here.
"$stage/libexec/chuck" release manifest --dir "$stage" --version "$VERSION" \
  --node "$NODE_VERSION" --claude-acp "$CLAUDE_ACP_COMPONENT_VERSION" --codex-acp "$CODEX_ACP_COMPONENT_VERSION" \
  --claude "$CLAUDE_CLI_VERSION" --codex "$CODEX_CLI_VERSION" ${antigravity_args[@]+"${antigravity_args[@]}"}

mkdir -p "$OUT_DIR"
"$stage/libexec/chuck" release package --dir "$stage" --output-dir "$OUT_DIR" --version "$VERSION"
echo "==> ${TARGET} release assets written to ${OUT_DIR}"
