#!/usr/bin/env bash
#
# install.sh — install Chuck from GitHub Releases on an Apple-silicon Mac.
#
# This bootstrap downloads a pre-built, self-contained release (the Chuck
# binary, a private Node runtime, the official Claude/Codex ACP adapters, and
# one bundled Claude Code/Codex a backend may explicitly choose; by default
# backends use the user's own installed providers, FS-10.R23),
# verifies its SHA-256, and hands off to the bundled binary's own verified,
# atomic install transaction (`chuck release install`). It never compiles Go,
# runs npm, builds the UI, or installs anything globally (FS-10.R1–R3, TS-06.R17).
#
# Requirements: macOS on Apple silicon (arm64) and the standard command-line
# tools curl, shasum, tar, mktemp, and lockf. Go, Node, npm, Homebrew, and admin rights
# are NOT required. Release archives are checksum-verified but intentionally
# unsigned and unnotarized: macOS may ask you to approve an unidentified
# developer on first open (FS-10.R9, TS-05.R12).
#
# Usage:
#   ./install.sh [--version X.Y.Z] [--no-start] [--non-interactive]
#
# Environment overrides:
#   CHUCK_VERSION   pin a version (same as --version)
#   CHUCK_REPO      GitHub owner/repo (default: AsaphNoam/Chuck)
#   CHUCK_APP_ROOT  application root (default: ~/Library/Application Support/Chuck)

# The documented `curl | bash` form gives Bash no script path: `$0` is simply
# `bash`. The operation lock must re-execute the entire bootstrap, so first
# materialize that input as a private temporary file. Running a downloaded file
# directly skips this small bootstrap step.
if [ ! -f "$0" ]; then
  bootstrap="$(mktemp "${TMPDIR:-/tmp}/chuck-bootstrap.XXXXXX")" || {
    echo "error: could not create a temporary installer file" >&2
    exit 1
  }
  trap 'rm -f "$bootstrap"' EXIT
  bootstrap_repo="${CHUCK_REPO:-AsaphNoam/Chuck}"
  if ! curl -fsSL --proto '=https' \
    "https://github.com/${bootstrap_repo}/releases/latest/download/install.sh" \
    -o "$bootstrap"; then
    echo "error: could not download the Chuck installer (check your network and retry)" >&2
    exit 1
  fi
  chmod 700 "$bootstrap" || {
    echo "error: could not prepare the temporary installer file" >&2
    exit 1
  }
  # Run the copy as a child and wait, so the EXIT trap above removes it on every
  # exit path, including a lost lock or --help before any lock holder runs
  # (invariant §4). The lock holder also removes it when it finishes. Bash has
  # already parsed this whole `if` block, so a child reading stdin cannot make
  # this shell run more of the piped input.
  export CHUCK_BOOTSTRAP_FILE="$bootstrap"
  bash "$bootstrap" "$@"
  exit $?
fi

set -euo pipefail
umask 077

REPO="${CHUCK_REPO:-AsaphNoam/Chuck}"
VERSION="${CHUCK_VERSION:-}"
TARGET="darwin-arm64"
NO_START=0
NONINTERACTIVE=0
app_root="${CHUCK_APP_ROOT:-$HOME/Library/Application Support/Chuck}"

die() { echo "error: $*" >&2; exit 1; }

on_path() {
  case ":${PATH}:" in *":${1}:"*) return 0 ;; *) return 1 ;; esac
}

confirm() {
  prompt="$1"
  printf '%s [y/N] ' "$prompt"
  IFS= read -r answer || return 1
  case "$answer" in y|Y|yes|YES|Yes) return 0 ;; *) return 1 ;; esac
}

# append_path_entry adds exactly one Chuck-owned PATH entry. The installer
# only calls it after an interactive confirmation, never in CI or a piped run
# (FS-10.R12). The root is emitted in a double-quoted shell string with the
# special characters escaped first, so a custom CHUCK_APP_ROOT cannot alter
# the shell profile syntax.
append_path_entry() {
  profile="${ZDOTDIR:-$HOME}/.zshrc"
  marker="# Added by Chuck installer"
  if [ -f "$profile" ] && grep -Fqx "$marker" "$profile"; then
    echo "==> Chuck PATH entry is already in ${profile}"
    return 0
  fi
  parent="$(dirname "$profile")"
  [ -d "$parent" ] || mkdir -p "$parent" || return 1
  escaped_root="$(printf '%s' "$app_root/bin" | sed 's/[\\\\$`\"]/\\\\&/g')"
  {
    printf '\n%s\n' "$marker"
    printf 'export PATH="%s:$PATH"\n' "$escaped_root"
  } >>"$profile" || return 1
  echo "==> Added ${app_root}/bin to PATH in ${profile}. Open a new terminal to use 'chuck'."
}

# --- Parse arguments -------------------------------------------------------
while [ "$#" -gt 0 ]; do
  case "$1" in
    --version) VERSION="${2:-}"; shift 2 ;;
    --version=*) VERSION="${1#*=}"; shift ;;
    --no-start) NO_START=1; shift ;;
    --non-interactive) NONINTERACTIVE=1; shift ;;
    -h|--help) sed -n '2,34p' "$0"; exit 0 ;;
    *) die "unknown argument: $1 (try --help)" ;;
  esac
done

# An install is interactive only with a real terminal and no override. A
# non-interactive install never prompts, never edits a shell profile, and never
# starts the dashboard (FS-10.R6, FS-10.R12).
INTERACTIVE=1
if [ ! -t 0 ] || [ "$NONINTERACTIVE" = "1" ]; then
  INTERACTIVE=0
fi

# --- Platform guard (FS-10.R1) --------------------------------------------
os="$(uname -s)"
arch="$(uname -m)"
if [ "$os" != "Darwin" ] || [ "$arch" != "arm64" ]; then
  die "Chuck's release installer currently supports only macOS on Apple silicon (arm64).
Detected: ${os}/${arch}. Build from source instead: https://github.com/${REPO}#build-from-source"
fi

# --- Tool check ------------------------------------------------------------
for tool in curl shasum tar mktemp lockf; do
  command -v "$tool" >/dev/null 2>&1 || die "required tool not found: ${tool}"
done

# Claim the shared install lock before resolving a release or downloading any
# bytes. macOS's standard lockf keeps the flock alive for this child script;
# the bundled binary receives --lock-held when it takes over activation. A
# contender therefore exits before it can change the selected runtime or stage
# another release (FS-10.R13, TS-06.R19).
if [ "${CHUCK_INSTALL_LOCK_HELD:-}" != "1" ]; then
  mkdir -p "$app_root" || die "could not create application root: ${app_root}"
  chmod 700 "$app_root" || die "could not secure application root: ${app_root}"
  : >"$app_root/install.lock" || die "could not create install lock"
  # Argument parsing above consumes the original argv, so rebuild the behavioral
  # flags for the lock-holding child. Without this, a TTY child would incorrectly
  # become interactive and start the dashboard despite the caller's explicit
  # --non-interactive or --no-start request (FS-10.R6, R12).
  set --
  if [ "$NO_START" = "1" ]; then
    set -- "$@" --no-start
  fi
  if [ "$NONINTERACTIVE" = "1" ]; then
    set -- "$@" --non-interactive
  fi
  # Re-run the script through Bash rather than as a program: a downloaded file
  # normally has no execute permission, and `bash install.sh` must still reach
  # the lock-holding child.
  exec lockf -k -t 0 "$app_root/install.lock" env \
    CHUCK_INSTALL_LOCK_HELD=1 CHUCK_VERSION="$VERSION" bash "$0" "$@"
fi

# Only the lock holder reaches this point, and it is the last process to read the
# script, so it owns both temporary artifacts: the staging directory it is about
# to create and the piped bootstrap's temporary copy of this file. One teardown
# registered before either can fail covers every exit path (invariant §4). The
# bootstrap path is accepted only when it matches the name this script's own
# mktemp produces, so a real `bash install.sh` can never delete its own input.
staging=""
bootstrap_file=""
case "${CHUCK_BOOTSTRAP_FILE:-}" in
  */chuck-bootstrap.??????)
    if [ -f "$CHUCK_BOOTSTRAP_FILE" ] && [ "$CHUCK_BOOTSTRAP_FILE" = "$0" ]; then
      bootstrap_file="$CHUCK_BOOTSTRAP_FILE"
    fi
    ;;
esac
cleanup() {
  if [ -n "$staging" ]; then
    rm -rf "$staging"
  fi
  if [ -n "$bootstrap_file" ]; then
    rm -f "$bootstrap_file"
  fi
}
trap cleanup EXIT

api="https://api.github.com/repos/${REPO}"
dl="https://github.com/${REPO}/releases/download"

# --- Resolve version -------------------------------------------------------
if [ -z "$VERSION" ]; then
  echo "==> Resolving latest release"
  tag="$(curl -fsSL "${api}/releases/latest" \
    | grep '"tag_name"' | head -1 | cut -d'"' -f4)" \
    || die "could not reach GitHub to resolve the latest release (check your network)"
  [ -n "$tag" ] || die "no published release found for ${REPO}"
  VERSION="${tag#v}"
fi
tag="v${VERSION}"
archive_name="chuck-${VERSION}-${TARGET}.tar.gz"

# --- Download to a same-run staging dir ------------------------------------
staging="$(mktemp -d "${TMPDIR:-/tmp}/chuck-install.XXXXXX")"

echo "==> Downloading Chuck ${VERSION} (${TARGET})"
curl -fSL --proto '=https' "${dl}/${tag}/${archive_name}" -o "${staging}/${archive_name}" \
  || die "download failed for ${archive_name} (release ${tag} may not exist for this platform)"
curl -fsSL --proto '=https' "${dl}/${tag}/manifest.json" -o "${staging}/manifest.json" \
  || die "download failed for the release manifest of ${tag}"

# --- Verify checksum before touching anything (TS-05.R12) ------------------
# The manifest may be compact one-line JSON or pretty-printed JSON. Extract the
# named field rather than relying on its position among other quoted fields.
want="$(sed -n 's/.*"sha256"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "${staging}/manifest.json" | head -1)"
[ -n "$want" ] || die "release manifest is missing a sha256 field"
got="$(shasum -a 256 "${staging}/${archive_name}" | cut -d' ' -f1)"
if [ "$want" != "$got" ]; then
  die "checksum mismatch for ${archive_name}
  expected ${want}
  got      ${got}
Refusing to install a corrupt or tampered download; your current installation is unchanged."
fi
echo "==> Checksum verified"

# --- Extract just enough to run the bundled binary -------------------------
# The bundled binary re-verifies the archive and performs the real atomic,
# staged install into the application root (INV §2: one verified transaction).
tar -xzf "${staging}/${archive_name}" -C "${staging}"
bundled="${staging}/chuck-${VERSION}-${TARGET}/libexec/chuck"
[ -x "$bundled" ] || die "release archive is missing its bundled binary (corrupt download)"

echo "==> Installing"
# A recovery-only handoff exits 4 after printing the effective pair. Preserve
# that status so the installation banner and dashboard startup are skipped.
"$bundled" release install \
  --archive "${staging}/${archive_name}" \
  --manifest "${staging}/manifest.json" \
  --lock-held

# --- Report the stable command --------------------------------------------
shim="${app_root}/bin/chuck"
echo
echo "Chuck ${VERSION} is installed."
echo "  command: ${shim}"
echo

if ! on_path "${app_root}/bin"; then
  echo
  echo "note: ${app_root}/bin is not on your PATH."
  if [ "$INTERACTIVE" = "1" ] && confirm "Add the Chuck command directory to ${ZDOTDIR:-$HOME}/.zshrc?"; then
    append_path_entry || echo "could not update your zsh profile; use the absolute command path above."
  else
    echo "Use the absolute command path above, or add it to your shell profile later."
  fi
fi

if [ "$NO_START" = "1" ] || [ "$INTERACTIVE" != "1" ]; then
  echo
  echo "Start Chuck when ready: \"${shim}\" dashboard start --detach"
  exit 0
fi

echo
echo "==> Starting the dashboard"
if "$shim" dashboard start --detach; then
  if "$shim" dashboard open; then
    echo "Dashboard is running and opening in your browser."
  else
    echo "Dashboard is running, but the browser could not be opened. Open http://127.0.0.1:4317/ yourself."
  fi
else
  home="${CHUCK_HOME:-$HOME/.chuck}"
  echo "Installation succeeded, but the dashboard did not start."
  echo "Retry with: \"${shim}\" dashboard start --detach"
  echo "Log: ${home}/dashboard.log"
fi
