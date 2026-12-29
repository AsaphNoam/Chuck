#!/usr/bin/env bash
#
# install.sh — install Chuck from GitHub Releases on an Apple-silicon Mac or
# Ubuntu 24.04/26.04 LTS (x64 or ARM64).
#
# This bootstrap downloads a pre-built, self-contained release (the Chuck
# binary, a private Node runtime, the official Claude/Codex ACP adapters, and
# one bundled Claude Code/Codex a backend may explicitly choose; by default
# backends use the user's own installed providers, FS-10.R23),
# verifies its SHA-256, and hands off to the bundled binary's own verified,
# atomic install transaction (`chuck release install`). It never compiles Go,
# runs npm, builds the UI, or installs anything globally (FS-10.R1–R3, TS-06.R17).
#
# Requirements: bash, curl, tar, gzip and the system's own checksum and locking
# tools (shasum and lockf on macOS; coreutils and util-linux on Ubuntu). Go,
# Node, npm, Homebrew, and admin rights are NOT required. Release archives are
# checksum-verified but intentionally unsigned: the checksum detects a corrupt
# download, not a compromised release. macOS may ask you to approve an
# unidentified developer on first open (FS-10.R9, TS-05.R12).
#
# Usage:
#   ./install.sh [--version X.Y.Z] [--no-start] [--non-interactive]
#
# Environment overrides:
#   CHUCK_VERSION   pin a version (same as --version)
#   CHUCK_REPO      GitHub owner/repo (default: AsaphNoam/Chuck)
#   CHUCK_APP_ROOT  application root (default: ~/Library/Application Support/Chuck
#                   on macOS, ~/.local/share/chuck on Ubuntu)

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
NO_START=0
NONINTERACTIVE=0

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

# append_path_entry PROFILE adds exactly one Chuck-owned PATH entry. The
# installer only calls it after an interactive confirmation, never in CI or a
# piped run (FS-10.R12, R31). The root is emitted in a double-quoted shell string
# with the special characters escaped first, so a custom CHUCK_APP_ROOT cannot
# alter the shell profile syntax.
append_path_entry() {
  profile="$1"
  marker="# Added by Chuck installer"
  escaped_root="$(printf '%s' "$app_root/bin" | sed 's/[\\$`"]/\\&/g')"
  entry="export PATH=\"${escaped_root}:\$PATH\""
  if [ -f "$profile" ] && grep -Fqx "$marker" "$profile"; then
    if grep -Fqx "$entry" "$profile"; then
      echo "==> Chuck PATH entry is already in ${profile}. Open a new terminal to use 'chuck'."
      return 0
    fi
    echo "${profile} already has a Chuck PATH entry for another location; it was not changed."
    return 1
  fi
  parent="$(dirname "$profile")"
  [ -d "$parent" ] || mkdir -p "$parent" || return 1
  printf '\n%s\n%s\n' "$marker" "$entry" >>"$profile" || return 1
  echo "==> Added ${app_root}/bin to PATH in ${profile}. Open a new terminal to use 'chuck'."
}

# within PARENT PATH reports whether PATH is PARENT or lies inside it.
within() {
  case "${2%/}/" in "${1%/}/"*) return 0 ;; *) return 1 ;; esac
}

# os_release KEY prints the one value /etc/os-release gives KEY. A missing or
# repeated key fails: an ambiguous host is unsupported (TS-06.R40).
os_release() {
  [ "$(grep -c "^$1=" /etc/os-release 2>/dev/null)" = 1 ] || return 1
  sed -n "s/^$1=//p" /etc/os-release | sed "s/^\"\(.*\)\"\$/\1/; s/^'\(.*\)'\$/\1/"
}

exists() { [ -e "$1" ] || [ -L "$1" ]; }

version_pattern='[0-9]+\.[0-9]+\.[0-9]+([-+][A-Za-z0-9.-]+)?'

# owns_staging PATH reports whether an interrupted run left this staging entry.
# This script's own download directory may hold nothing, at any depth, but the
# files it downloads and extracts; partial cleanup still leaves only those.
owns_staging() {
  case "${1##*/}" in
    stage-*) return 0 ;;
    bootstrap.??????) [ -d "$1" ] && [ ! -L "$1" ] || return 1 ;;
    *) return 1 ;;
  esac
  build="chuck-${version_pattern}-${TARGET}"
  contents="$(cd "$1" && find . -type d -exec printf 'd %s\n' {} + -o -type f -exec printf 'f %s\n' {} + \
    -o -exec printf 'other %s\n' {} +)" || return 1
  ! grep -Evqx "d \.(/${build}(/libexec)?)?|f \./(${MANIFEST}|${build}\.tar\.gz|${build}/libexec/chuck)" <<<"$contents"
}

# clear_staging PATH removes an owned download directory by its known names.
# It never recurses, so anything that appears meanwhile stays.
clear_staging() {
  rm -f -- "$1/$MANIFEST" "$1"/chuck-*-"$TARGET".tar.gz "$1"/chuck-*-"$TARGET"/libexec/chuck
  rmdir -- "$1"/chuck-*-"$TARGET"/libexec "$1"/chuck-*-"$TARGET" "$1" 2>/dev/null || true
}

# What a first install interrupted before its seed has recorded as selected.
empty_pair='{"current":{"name":"","tree":""},"previous":{"name":"","tree":""}}'

# resolve_ubuntu_root sets app_root to the same physical directory the Go
# transaction uses and refuses one that is not safe to manage, before anything
# in it changes. Layout.CheckDestination repeats these rules (TS-06.R42).
resolve_ubuntu_root() {
  app_root="${CHUCK_APP_ROOT:-$HOME/.local/share/chuck}"
  chuck_home="${CHUCK_HOME:-$HOME/.chuck}"
  case "$app_root" in
    [[:space:]]* | *[[:space:]] | *$'\n'*) die "CHUCK_APP_ROOT has unsupported whitespace: ${app_root}" ;;
  esac
  case "$app_root" in "~") app_root="$HOME" ;; "~/"*) app_root="$HOME/${app_root#"~/"}" ;; esac
  case "$chuck_home" in "~") chuck_home="$HOME" ;; "~/"*) chuck_home="$HOME/${chuck_home#"~/"}" ;; esac
  app_root="$(realpath -m -- "$app_root")"
  chuck_home="$(realpath -m -- "$chuck_home")"
  refuse="cannot install in ${app_root}"
  if within "$app_root" "$chuck_home" || within "$chuck_home" "$app_root"; then
    die "${refuse}: it overlaps the Chuck home ${chuck_home}; choose another CHUCK_APP_ROOT"
  fi
  if within "$app_root" "$(realpath -m -- "$HOME")"; then
    die "${refuse}: it contains your home directory; choose another CHUCK_APP_ROOT"
  fi
  [ -e "$app_root" ] || return 0
  [ -d "$app_root" ] || die "${refuse}: it is not a directory; choose another CHUCK_APP_ROOT"
  [ -O "$app_root" ] || die "${refuse}: another user owns it; choose another CHUCK_APP_ROOT"
  for path in "$app_root"/* "$app_root"/.[!.]* "$app_root"/..?*; do
    [ -e "$path" ] || [ -L "$path" ] || continue
    case "${path##*/}" in
      admissions | bin | release-state | staging | versions)
        [ -d "$path" ] && [ ! -L "$path" ] || die "${refuse}: its ${path##*/} is not a directory; choose another CHUCK_APP_ROOT" ;;
      current | install.lock | previous | .pointer-*) ;;
      *) die "${refuse}: it contains ${path##*/}, which is not part of a Chuck installation; choose another CHUCK_APP_ROOT" ;;
    esac
  done
  # Familiar names prove nothing. Chuck creates its empty lock file before it
  # puts anything into a root, and seals a seed before it writes the command.
  lock="$app_root/install.lock"
  seed="$app_root/release-state/seed.json"
  if exists "$lock"; then
    [ -f "$lock" ] && [ ! -L "$lock" ] && [ ! -s "$lock" ] \
      || die "${refuse}: its install.lock was not created by Chuck; choose another CHUCK_APP_ROOT"
  elif ! exists "$seed"; then
    stray="$(find "$app_root" -mindepth 1 ! \( -type d \( -path "$app_root/admissions" -o -path "$app_root/bin" \
      -o -path "$app_root/release-state" -o -path "$app_root/staging" -o -path "$app_root/versions" \) \) -print -quit)"
    [ -z "$stray" ] \
      || die "${refuse}: it contains ${stray#"$app_root/"}, but Chuck has not installed anything there; choose another CHUCK_APP_ROOT"
  fi
  if ! exists "$seed"; then
    # Without its seed a live installation looks like a fresh one. Linux has no
    # older layout to import, so any selection here means a seed was lost.
    state="$app_root/release-state"
    evidence=""
    if exists "$state/intent.json"; then
      evidence="a release change is pending"
    elif exists "$app_root/bin/chuck"; then
      grep -qFx 'state="$CHUCK_APP_ROOT/release-state"' "$app_root/bin/chuck" 2>/dev/null \
        || die "${refuse}: its bin/chuck was not installed by Chuck; choose another CHUCK_APP_ROOT"
      evidence="the stable Chuck command is installed"
    elif exists "$state/current" || exists "$state/previous"; then
      evidence="it selects a release"
    elif exists "$state/pair.json" && ! grep -qFx "$empty_pair" "$state/pair.json" 2>/dev/null; then
      evidence="it records a selected release"
    fi
    # Another run may have sealed its seed while this one was looking.
    [ -z "$evidence" ] || exists "$seed" || die "the installation record ${seed} is missing, although ${evidence}; nothing was changed.
Restore that file from a backup, or install into a separate application root by setting CHUCK_APP_ROOT"
  fi
  for path in "$app_root"/staging/* "$app_root"/staging/.[!.]*; do
    exists "$path" || continue
    owns_staging "$path" || die "${refuse}: it contains staging/${path##*/}, which Chuck did not create; choose another CHUCK_APP_ROOT"
  done
  for path in "$app_root"/versions/* "$app_root"/versions/.[!.]*; do
    exists "$path" || continue
    [[ "${path##*/}" =~ ^chuck-${version_pattern}-${TARGET}$ ]] \
      || die "${refuse}: it holds ${path##*/}, which is not a ${TARGET} release; choose another CHUCK_APP_ROOT"
  done
}

# fetch URL FILE downloads one release asset. A release that lacks this
# platform's asset returns 3, distinct from a network failure (FS-10.R14, R30).
fetch() {
  if code="$(curl -fSL --proto '=https' -w '%{http_code}' "$1" -o "$2")"; then
    return 0
  fi
  case "$code" in *404) return 3 ;; *) return 1 ;; esac
}

# no_build ASSET explains a release that lacks one of this platform's assets,
# which retrying cannot fix (FS-10.R14, R30).
no_build() {
  die "release ${tag} has no Chuck build for ${TARGET}: ${1} is missing. Choose a version that lists
it at https://github.com/${REPO}/releases and pass it with --version."
}

# manifest_field NAME PATTERN prints the one value of a manifest field.
manifest_field() {
  [ "$(grep -o "\"$1\"[[:space:]]*:" "$manifest_file" | wc -l | tr -d ' ')" = 1 ] || return 1
  sed -n "s/.*\"$1\"[[:space:]]*:[[:space:]]*$2.*/\1/p" "$manifest_file"
}

# --- Parse arguments -------------------------------------------------------
while [ "$#" -gt 0 ]; do
  case "$1" in
    --version) VERSION="${2:-}"; shift 2 ;;
    --version=*) VERSION="${1#*=}"; shift ;;
    --no-start) NO_START=1; shift ;;
    --non-interactive) NONINTERACTIVE=1; shift ;;
    -h|--help) sed -n '2,28p' "$0"; exit 0 ;;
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

# --- Platform guard (FS-10.R1, R30) ----------------------------------------
# Targets and manifest names match releaseTargets in internal/release/target.go
# (TestBootstrapSelectsEachPublishedTarget).
os="$(uname -s)"
arch="$(uname -m)"
MANIFEST=""
case "$os/$arch" in
  Darwin/arm64) TARGET="darwin-arm64" MANIFEST="manifest.json" ;;
  Linux/x86_64) TARGET="linux-amd64" MANIFEST="manifest-linux-amd64.json" ;;
  Linux/aarch64) TARGET="linux-arm64" MANIFEST="manifest-linux-arm64.json" ;;
esac
detected="${os}/${arch}"
if [ "$os" = "Linux" ]; then
  distro="$(os_release ID)" || distro="unidentified"
  release="$(os_release VERSION_ID)" || release="unidentified"
  detected="${distro} ${release} on ${arch}"
  case "$distro $release" in "ubuntu 24.04" | "ubuntu 26.04") ;; *) MANIFEST="" ;; esac
fi
if [ -z "$MANIFEST" ]; then
  die "Chuck releases support macOS on Apple silicon, and Ubuntu 24.04 or 26.04 LTS on x64 or ARM64.
Detected: ${detected}. Build from source instead: https://github.com/${REPO}/blob/main/docs/development.md"
fi

# --- Tool check ------------------------------------------------------------
if [ "$os" = "Linux" ]; then
  tools="curl tar gzip flock realpath sha256sum mktemp grep sed find"
else
  tools="curl shasum tar mktemp lockf"
fi
for tool in $tools; do
  command -v "$tool" >/dev/null 2>&1 || {
    [ "$os" = "Linux" ] && echo "On Ubuntu, the packages curl, tar, gzip, coreutils, findutils and util-linux provide the required tools." >&2
    die "required tool not found: ${tool}"
  }
done

# Claim the shared install lock before resolving a release or downloading any
# bytes. macOS's standard lockf keeps the flock alive for this child script;
# the bundled binary receives --lock-held when it takes over activation. A
# contender therefore exits before it can change the selected runtime or stage
# another release (FS-10.R13, TS-06.R19).
#
# Ubuntu needs no re-exec: this shell holds util-linux's flock on descriptor 9,
# and Go verifies that same descriptor before it changes anything. A leftover
# marker from the environment therefore proves nothing there (TS-06.R42).
if [ "$os" = "Linux" ]; then
  unset CHUCK_INSTALL_LOCK_HELD
  resolve_ubuntu_root
  mkdir -p "$app_root" || die "could not create application root: ${app_root}"
  chmod 700 "$app_root" || die "could not secure application root: ${app_root}"
  lock="$app_root/install.lock"
  exec 9<>"$lock" || die "could not open the install lock"
  flock -n 9 || die "another Chuck install or update is in progress; try again when it finishes"
else
  app_root="${CHUCK_APP_ROOT:-$HOME/Library/Application Support/Chuck}"
fi
if [ "$os" = "Darwin" ] && [ "${CHUCK_INSTALL_LOCK_HELD:-}" != "1" ]; then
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
latest_headers=""
bootstrap_file=""
case "${CHUCK_BOOTSTRAP_FILE:-}" in
  */chuck-bootstrap.??????)
    if [ -f "$CHUCK_BOOTSTRAP_FILE" ] && [ "$CHUCK_BOOTSTRAP_FILE" = "$0" ]; then
      bootstrap_file="$CHUCK_BOOTSTRAP_FILE"
    fi
    ;;
esac
cleanup() {
  if [ -n "$latest_headers" ]; then
    rm -f "$latest_headers"
  fi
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
  latest_headers="$(mktemp "${TMPDIR:-/tmp}/chuck-latest.XXXXXX")"
  if latest="$(curl -fsSL --proto '=https' -D "$latest_headers" "${api}/releases/latest" 2>/dev/null)"; then
    rm -f "$latest_headers"
    latest_headers=""
  else
    # curl follows redirects. Only the final response can describe this failure.
    read -r status remaining reset < <(LC_ALL=C awk '
      /^HTTP\// {
        status = $2; sub(/\r$/, "", status)
        remaining = reset = "-"; nr = nt = 0
      }
      tolower($0) ~ /^x-ratelimit-remaining:/ {
        sub(/^[^:]*:[ \t]*/, ""); sub(/[ \t\r]+$/, "")
        remaining = (++nr == 1 && $0 == "0") ? "0" : "-"
      }
      tolower($0) ~ /^x-ratelimit-reset:/ {
        sub(/^[^:]*:[ \t]*/, ""); sub(/[ \t\r]+$/, "")
        reset = (++nt == 1 && $0 ~ /^[0-9]+$/ && length($0) <= 12) ? $0 : "-"
      }
      END { printf "%s %s %s\n", status, remaining, reset }
    ' "$latest_headers")
    choose="Choose a release at https://github.com/${REPO}/releases and pass it with --version."
    if [[ "$status" =~ ^(403|429)$ ]] && [ "$remaining" = 0 ]; then
      retry="retry later"
      if [[ "$reset" =~ ^[0-9]+$ ]] && (( 10#$reset <= 253402300799 && 10#$reset > $(date +%s) )); then
        if reset_utc="$(date -u -d "@$reset" '+%Y-%m-%d %H:%M:%S UTC' 2>/dev/null ||
          date -u -r "$reset" '+%Y-%m-%d %H:%M:%S UTC' 2>/dev/null)"; then
          retry="retry after $reset_utc"
        fi
      fi
      die "could not resolve the latest release (HTTP $status): GitHub API quota exhausted; $retry. $choose"
    fi
    if [[ "$status" =~ ^[45][0-9]{2}$ ]]; then
      die "could not resolve the latest release (HTTP $status); retry the installer. $choose"
    fi
    die "could not reach GitHub to resolve the latest release (check your network and retry). $choose"
  fi
  tags="$(grep -Eio '"tag_name"[[:space:]]*:[[:space:]]*("[^"]*")?' <<<"$latest")" \
    || die "no published release found for ${REPO}"
  [ "$(wc -l <<<"$tags" | tr -d ' ')" = 1 ] || die "GitHub's latest release names more than one version; choose one with --version"
  VERSION="$(cut -d'"' -f4 <<<"$tags")"
fi
VERSION="${VERSION#v}"
[[ "$VERSION" =~ ^${version_pattern}$ ]] || die "invalid release version: ${VERSION}"
tag="v${VERSION}"
archive_name="chuck-${VERSION}-${TARGET}.tar.gz"

# --- Download to a same-run staging dir ------------------------------------
if [ "$os" = "Linux" ]; then
  # Servers often mount /tmp noexec, so stage beside the versions. Only the lock
  # holder gets here, so no other run is using a download directory of ours.
  mkdir -p "$app_root/staging"
  for path in "$app_root"/staging/bootstrap.??????; do
    ! exists "$path" || ! owns_staging "$path" || clear_staging "$path"
  done
  staging="$(mktemp -d "$app_root/staging/bootstrap.XXXXXX")"
else
  staging="$(mktemp -d "${TMPDIR:-/tmp}/chuck-install.XXXXXX")"
fi
manifest_file="${staging}/${MANIFEST}"

echo "==> Downloading Chuck ${VERSION} (${TARGET})"
status=0
fetch "${dl}/${tag}/${MANIFEST}" "$manifest_file" 2>/dev/null || status=$?
[ "$status" != 3 ] || no_build "$MANIFEST"
[ "$status" = 0 ] || die "could not download the release manifest of ${tag} (check your network and retry)"
fetch "${dl}/${tag}/${archive_name}" "${staging}/${archive_name}" || status=$?
[ "$status" != 3 ] || no_build "$archive_name"
[ "$status" = 0 ] || die "download failed for ${archive_name} (check your network and retry)"

# --- Verify the download before touching anything (TS-05.R12, TS-06.R42) ----
# The manifest may be compact one-line JSON or pretty-printed JSON. Extract each
# named field rather than relying on its position among other quoted fields.
text='"\([^"]*\)"'
[ "$(manifest_field version "$text")" = "$VERSION" ] || die "the release manifest is not for version ${VERSION}"
[ "$(manifest_field target "$text")" = "$TARGET" ] || die "the release manifest is not for ${TARGET}"
[ "$(manifest_field archive "$text")" = "$archive_name" ] || die "the release manifest does not name ${archive_name}"
want="$(manifest_field sha256 "$text")" && [ -n "$want" ] || die "release manifest is missing a sha256 field"
if [ "$os" = "Linux" ]; then
  got="$(sha256sum <"${staging}/${archive_name}" | cut -d' ' -f1)"
else
  got="$(shasum -a 256 "${staging}/${archive_name}" | cut -d' ' -f1)"
fi
if [ "$want" != "$got" ] || [ "$(manifest_field size '\([0-9]*\)')" != "$(wc -c <"${staging}/${archive_name}" | tr -d ' ')" ]; then
  die "checksum or size mismatch for ${archive_name}
  expected ${want}
  got      ${got}
Refusing to install a corrupt or tampered download; your current installation is unchanged."
fi
echo "==> Checksum verified"

# --- Extract just enough to run the bundled binary -------------------------
# The bundled binary re-verifies the archive and performs the real atomic,
# staged install into the application root (INV §2: one verified transaction).
entry_dir="chuck-${VERSION}-${TARGET}"
tar -xzf "${staging}/${archive_name}" -C "${staging}" "${entry_dir}/libexec/chuck" \
  || die "release archive is missing its bundled binary (corrupt download)"
bundled="${staging}/${entry_dir}/libexec/chuck"
if [ -L "${staging}/${entry_dir}" ] || [ -L "${staging}/${entry_dir}/libexec" ] || [ -L "$bundled" ] \
  || [ ! -f "$bundled" ] || [ ! -x "$bundled" ]; then
  die "the release archive's bundled binary is not a regular executable"
fi

echo "==> Installing"
# A recovery-only handoff exits 4 after printing the effective pair. Preserve
# that status so the installation banner and dashboard startup are skipped.
if [ "$os" = "Linux" ]; then
  CHUCK_APP_ROOT="$app_root" "$bundled" release install \
    --archive "${staging}/${archive_name}" --manifest "$manifest_file" --lock-fd 9
  # Nothing after activation may hold the lock, least of all the dashboard.
  exec 9>&-
else
  "$bundled" release install \
    --archive "${staging}/${archive_name}" --manifest "$manifest_file" --lock-held
fi

# --- Report the stable command --------------------------------------------
shim="${app_root}/bin/chuck"
echo
echo "Chuck ${VERSION} is installed."
echo "  command: ${shim}"
echo

profile="${ZDOTDIR:-$HOME}/.zshrc"
offer=1
if [ "$os" = "Linux" ]; then
  profile="$HOME/.bashrc"
  # Offer the one Bash entry only to Bash users, and never in front of another
  # chuck command such as a source build (FS-10.R31).
  case "${SHELL:-}" in */bash) ;; *) offer=0 ;; esac
  case "$app_root" in *:*) offer=0 ;; esac
  other="$(type -P chuck || true)"
  if [ -n "$other" ] && [ "$(realpath -m -- "$other")" != "$shim" ]; then
    offer=0
    echo
    echo "note: 'chuck' already runs ${other}, which was left in place."
  fi
fi
if ! on_path "${app_root}/bin"; then
  echo
  echo "note: ${app_root}/bin is not on your PATH."
  # On Ubuntu --no-start asks nothing and edits nothing (FS-10.R31).
  [ "$os" != "Linux" ] || [ "$NO_START" = 0 ] || offer=0
  if [ "$offer" = "1" ] && [ "$INTERACTIVE" = "1" ] && confirm "Add the Chuck command directory to ${profile}?"; then
    append_path_entry "$profile" || echo "Could not update ${profile}; use the absolute command path above."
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
if [ "$os" = "Linux" ]; then
  # Start the version this run activated even if another update has already
  # moved the stable command on. It confirms readiness itself and prints the
  # next step for every outcome (TS-06.R43).
  CHUCK_APP_ROOT="$app_root" "${app_root}/versions/${entry_dir}/bin/chuck" release launch --command "$shim" \
    || echo "Installation succeeded. Start Chuck with: \"${shim}\" dashboard start --detach"
  exit 0
fi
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
