#!/usr/bin/env bash
# Shared adapter preparation for release assembly and the Ubuntu CI check.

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
CODEX_ACP_COMPONENT_VERSION="${CODEX_ACP_VERSION}+chuck.4"
CODEX_ACP_SOURCE_SHA256="a1c465ed2667750c1edf30dd459889bb975f7e011a48ea5f64463687ffe4a23b"
CODEX_ACP_QUOTA_READ_SHA256="22d616f378e07092f91f9e025fe8ec9f5cbbfd438c19960f4ceb1603784b6c10"
CODEX_ACP_COMPLETE_TURN_SHA256="8e2fa1704986953eb8f8175f16f86df188ac653a5af47c2284db498d3b8d7f1a"
CODEX_ACP_EPHEMERAL_FORK_SHA256="4d8deb311deefff1bdc754405eb28945c927646ad2ca6265806b369bda9ed683"
CODEX_ACP_INSTALLED_STEERING_SHA256="72eb8c8f27dd36894db979de4048705e9be5b38437dda9090bd4e479b8122d50"
CODEX_ACP_PATCHED_SHA256="337b29b2d3664cfc87a3902a62eb779d47d9f707b9cf6a63a1ebf5de968e157c"

die() { echo "error: $*" >&2; exit 1; }
sha256() {
  if [ "$(uname -s)" = Darwin ]; then shasum -a 256 "$1"; else sha256sum "$1"; fi | awk '{print $1}'
}

prepare_release_adapters() (
  set -euo pipefail
  runtime="$1"
  cd "$(dirname "${BASH_SOURCE[0]}")/../.."

  echo "==> Installing pinned ACP adapters and SDKs"
  cp scripts/release/package.json scripts/release/package-lock.json "$runtime/"
  # The lockfile's optional dependencies are provider platform packages. Codex
  # ACP also depends on the CLI's JavaScript launcher. Remove it and its bin link
  # at every dependency depth. The adapter receives the user's CODEX_PATH.
  npm ci --omit=dev --omit=optional --prefix "$runtime"
  find "$runtime/node_modules" \( -path '*/node_modules/@openai/codex' \
    -o -path '*/node_modules/.bin/codex' \) -prune -exec rm -rf {} +
  [ -f "$runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist/index.js" ] || die "Claude ACP adapter was not installed"
  [ -f "$runtime/node_modules/@agentclientprotocol/codex-acp/dist/index.js" ] || die "Codex ACP adapter was not installed"

  # Claude ACP drops root quota refusals from held-turn background followups.
  # Keep this repair tied to the complete reviewed upstream artifact (TS-04.R86).
  claude_acp_source="$runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist/v1/acp-agent.js"
  claude_acp_sum="$(sha256 "$claude_acp_source")"
  [ "$claude_acp_sum" = "$CLAUDE_ACP_SOURCE_SHA256" ] \
    || die "Claude ACP ${CLAUDE_ACP_VERSION} source does not match the reviewed patch input"
  patch --fuzz=0 -p1 -d "$runtime" < "scripts/release/patches/claude-acp-${CLAUDE_ACP_VERSION}-background-quota.patch"
  claude_acp_sum="$(sha256 "$claude_acp_source")"
  [ "$claude_acp_sum" = "$CLAUDE_ACP_BACKGROUND_QUOTA_SHA256" ] \
    || die "Claude ACP quota patch did not produce the complete reviewed output"
  node scripts/release/test-claude-quota-patch.mjs "$runtime"

  # Chuck's read-only quota passthrough (`_chuck/quota/read`, TS-04.R109) applies
  # on top of the patch above; the contract test runs against the final bundle.
  patch --fuzz=0 -p1 -d "$runtime" < "scripts/release/patches/claude-acp-${CLAUDE_ACP_VERSION}-quota-read.patch"
  claude_acp_sum="$(sha256 "$claude_acp_source")"
  [ "$claude_acp_sum" = "$CLAUDE_ACP_QUOTA_READ_SHA256" ] \
    || die "Claude ACP quota-read patch did not produce the complete reviewed output"
  node scripts/release/test-claude-quota-read-patch.mjs "$runtime"
  node scripts/release/test-claude-quota-patch.mjs "$runtime"

  # Chuck's complete-turn fork proof (`_meta.chuck.completeTurn`, TS-04.R113)
  # extends R110's fork point on top of the quota-read patch. The quota-read test
  # above pins that patch's exact initialize `_meta`, so it runs before this one.
  claude_fork_source="$runtime/node_modules/@agentclientprotocol/claude-agent-acp/dist/fork-session.js"
  claude_fork_sum="$(sha256 "$claude_fork_source")"
  [ "$claude_fork_sum" = "$CLAUDE_ACP_FORK_SOURCE_SHA256" ] \
    || die "Claude ACP ${CLAUDE_ACP_VERSION} fork source does not match the reviewed patch input"
  patch --fuzz=0 -p1 -d "$runtime" < "scripts/release/patches/claude-acp-${CLAUDE_ACP_VERSION}-complete-turn-fork.patch"
  claude_acp_sum="$(sha256 "$claude_acp_source")"
  claude_fork_sum="$(sha256 "$claude_fork_source")"
  [ "$claude_acp_sum" = "$CLAUDE_ACP_COMPLETE_TURN_SHA256" ] && [ "$claude_fork_sum" = "$CLAUDE_ACP_FORK_PATCHED_SHA256" ] \
    || die "Claude ACP complete-turn fork patch did not produce the complete reviewed output"
  node scripts/release/test-claude-complete-turn-patch.mjs "$runtime"
  node scripts/release/test-claude-quota-patch.mjs "$runtime"

  # A queued prompt the CLI folds into another cycle gets no echo or result of
  # its own; settle it at its own uuid's `completed` frame (TS-04.R114).
  patch --fuzz=0 -p1 -d "$runtime" < "scripts/release/patches/claude-acp-${CLAUDE_ACP_VERSION}-absorbed-prompt.patch"
  claude_acp_sum="$(sha256 "$claude_acp_source")"
  [ "$claude_acp_sum" = "$CLAUDE_ACP_PATCHED_SHA256" ] \
    || die "Claude ACP absorbed-prompt patch did not produce the complete reviewed output"
  node scripts/release/test-claude-absorbed-prompt-patch.mjs "$runtime"
  node scripts/release/test-claude-complete-turn-patch.mjs "$runtime"
  node scripts/release/test-claude-quota-patch.mjs "$runtime"

  # Codex ACP's upstream idle-safe steering replaces Chuck's former patch
  # (TS-04.R120); its contract test runs against the final artifact below.
  codex_acp_source="$runtime/node_modules/@agentclientprotocol/codex-acp/dist/index.js"
  codex_acp_sum="$(sha256 "$codex_acp_source")"
  [ "$codex_acp_sum" = "$CODEX_ACP_SOURCE_SHA256" ] \
    || die "Codex ACP ${CODEX_ACP_VERSION} source does not match the reviewed patch input"

  # Chuck's read-only quota passthrough (`_chuck/quota/read`, TS-04.R109) applies
  # first; the final hash below is the steering-verified artifact.
  patch --fuzz=0 -p1 -d "$runtime" < "scripts/release/patches/codex-acp-${CODEX_ACP_VERSION}-quota-read.patch"
  codex_acp_sum="$(sha256 "$codex_acp_source")"
  [ "$codex_acp_sum" = "$CODEX_ACP_QUOTA_READ_SHA256" ] \
    || die "Codex ACP quota-read patch did not produce the complete reviewed output"
  node scripts/release/test-codex-quota-read-patch.mjs "$runtime"

  # Chuck's complete-turn fork proof (`_meta.chuck.completeTurn`, TS-04.R113)
  # applies last; the quota-read test above pins that patch's exact `_meta`.
  patch --fuzz=0 -p1 -d "$runtime" < "scripts/release/patches/codex-acp-${CODEX_ACP_VERSION}-complete-turn-fork.patch"
  codex_acp_sum="$(sha256 "$codex_acp_source")"
  [ "$codex_acp_sum" = "$CODEX_ACP_COMPLETE_TURN_SHA256" ] \
    || die "Codex ACP complete-turn fork patch did not produce the complete reviewed output"
  node scripts/release/test-codex-complete-turn-patch.mjs "$runtime"

  # Chuck's ephemeral sidecar fork (`_meta.chuck.ephemeralFork`, TS-15.R3) applies
  # after complete-turn fork; its contract test pins the updated initialize `_meta`.
  patch --fuzz=0 -p1 -d "$runtime" < "scripts/release/patches/codex-acp-${CODEX_ACP_VERSION}-ephemeral-fork.patch"
  codex_acp_sum="$(sha256 "$codex_acp_source")"
  [ "$codex_acp_sum" = "$CODEX_ACP_EPHEMERAL_FORK_SHA256" ] \
    || die "Codex ACP ephemeral fork patch did not produce the complete reviewed output"

  # An installed Codex app-server may predate turn/steer. Preserve its exact
  # method-not-found refusal, including when the original turn just ended.
  patch --fuzz=0 -p1 -d "$runtime" < "scripts/release/patches/codex-acp-${CODEX_ACP_VERSION}-installed-steering.patch"
  codex_acp_sum="$(sha256 "$codex_acp_source")"
  [ "$codex_acp_sum" = "$CODEX_ACP_INSTALLED_STEERING_SHA256" ] \
    || die "Codex ACP installed steering patch did not produce the complete reviewed output"

  # Preserve definite app-server method absence at the targeted Stop boundary.
  patch --fuzz=0 -p1 -d "$runtime" < "scripts/release/patches/codex-acp-${CODEX_ACP_VERSION}-installed-background-stop.patch"
  codex_acp_sum="$(sha256 "$codex_acp_source")"
  [ "$codex_acp_sum" = "$CODEX_ACP_PATCHED_SHA256" ] \
    || die "Codex ACP installed background Stop patch did not produce the complete reviewed output"
  node scripts/release/test-codex-ephemeral-fork-patch.mjs "$runtime"
  node scripts/release/test-codex-steering-contract.mjs "$runtime"
  node scripts/release/test-codex-async-question-contract.mjs "$runtime"
)
