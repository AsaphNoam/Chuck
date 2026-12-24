#!/usr/bin/env bash
# Install built Ubuntu release assets on this computer the way a person does and
# use the result (TS-06.R44). The shipped installer runs from its documented
# piped form; only its GitHub downloads are redirected to the given directory.
# Everything happens in a temporary home, which is removed afterwards.
#
#   verify-ubuntu.sh ASSET_DIRECTORY VERSION
set -euo pipefail

die() { echo "error: $*" >&2; exit 1; }
[ $# = 2 ] && [ -d "$1" ] || die "usage: verify-ubuntu.sh ASSET_DIRECTORY VERSION"
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
assets="$(cd "$1" && pwd)"
version="$2"

work="$(mktemp -d "${TMPDIR:-/tmp}/chuck-verify.XXXXXX")"
export HOME="$work/home"
unset CHUCK_APP_ROOT CHUCK_HOME CHUCK_REPO CHUCK_VERSION
chuck="$HOME/.local/share/chuck/bin/chuck"
cleanup() {
  [ ! -x "$chuck" ] || "$chuck" dashboard stop >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT
mkdir -p "$HOME/.chuck" "$work/bin"
printf 'keep\n' > "$HOME/.chuck/sentinel"

cat > "$work/bin/curl" <<'SHIM'
#!/usr/bin/env bash
args=()
while [ $# -gt 0 ]; do
  case "$1" in
    --proto) shift ;;
    https://github.com/*/releases/*) args+=("file://$VERIFY_ASSETS/${1##*/}") ;;
    https://*) echo "unexpected download: $1" >&2; exit 1 ;;
    *) args+=("$1") ;;
  esac
  shift
done
exec /usr/bin/curl "${args[@]}"
SHIM
chmod 755 "$work/bin/curl"

echo "==> Installing Chuck ${version}"
VERIFY_ASSETS="$assets" PATH="$work/bin:$PATH" \
  bash -s -- --version "$version" --non-interactive < "$assets/install.sh"
[ "$("$chuck" --version | grep -cF "chuck version ${version}")" = 1 ] || die "the installed command does not report ${version}"
[ "$(cat "$HOME/.chuck/sentinel")" = keep ] || die "installation changed the Chuck home"
installed="$(readlink -f "$HOME/.local/share/chuck/release-state/current")"
[ "${installed##*/}" != current ] || die "no release is selected"
"$installed/libexec/chuck" release verify-assets --host-only --dir "$assets" --version "$version"

echo "==> Starting the packaged adapters and providers"
"$here/check-runtime.sh" "$installed"
{ read -r _ && read -r _ && read -r claude && read -r codex; } < <("$installed/libexec/chuck" release target)
for provider in "$claude" "$codex"; do
  "$installed/runtime/$provider" --version
done

echo "==> Using the dashboard"
port="$(shuf -i 20000-60000 -n 1)"
"$chuck" dashboard start --detach --port "$port"
base="http://127.0.0.1:${port}"
for _ in $(seq 60); do
  ! /usr/bin/curl -fsS "$base/api/health" -o "$work/health" 2>/dev/null || break
  sleep 0.5
done
grep -qF "\"version\":\"${version}\"" "$work/health" || die "the dashboard did not report ${version}"
/usr/bin/curl -fsS "$base/" | grep '<html data-host-os="linux"' >/dev/null || die "the packaged page does not name its host"
/usr/bin/curl -fsS "$base/api/archive?q=chuck" | grep '"search_mode":"full_text"' >/dev/null || die "packaged archive search is not full text"

# TS-06.R24: nothing installed spells the old product name.
old='agent''deck'
! find "$HOME/.local/share/chuck" -iname "*${old}*" | grep . || die "the installed tree carries the old product name"
echo "==> Chuck ${version} works on $(. /etc/os-release && echo "$PRETTY_NAME") $(uname -m)"
