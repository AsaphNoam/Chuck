#!/bin/sh
set -eu

cd "$(dirname "$0")/.."

# Keep the inode across runs. The kernel releases the lock when the last
# owning descriptor closes, including on interruption.
exec 9>>.verification.lock
case "$(uname -s)" in
  Darwin) lockf -s -t 0 9 || lock_status=$? ;;
  *) flock -n -E 75 9 || lock_status=$? ;;
esac
case "${lock_status:-0}" in
  0) ;;
  75) echo "Chuck UI verification is already running in this checkout. Retry after it exits." >&2; exit 75 ;;
  *) echo "Could not lock Chuck UI verification (requires lockf on macOS or flock on Linux)." >&2; exit "$lock_status" ;;
esac

action=$1
shift

check_styles() {
  ./node_modules/.bin/stylelint "src/**/*.css" --max-warnings 0
  node --test scripts/*.test.mjs
  node scripts/check-presentation-contract.mjs
}

build() {
  check_styles
  ./node_modules/.bin/tsc -b
  ./node_modules/.bin/vite build "$@"
}

case "$action" in
  install) exec npm ci "$@" ;;
  test) exec ./node_modules/.bin/vitest run "$@" ;;
  styles) check_styles ;;
  build) build "$@" ;;
  rebuild|embed)
    npm ci
    build
    if [ "$action" = embed ]; then
      embed_dir=../internal/server/ui/dist
      rm -rf "$embed_dir"
      mkdir -p "$embed_dir"
      cp -R dist/. "$embed_dir/"
    fi
    ;;
  *) echo "Unknown Chuck UI verification command: $action" >&2; exit 2 ;;
esac
