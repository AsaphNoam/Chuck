#!/usr/bin/env bash
# TS-06.R52. Verify the current CLI in isolation. Never install or update it.
set -euo pipefail
[[ $(uname -s) == Darwin && $(uname -m) == arm64 ]] || {
  echo "Antigravity release check requires an Apple silicon Mac" >&2
  exit 1
}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
base=https://antigravity-cli-auto-updater-974169037036.us-central1.run.app
curl -fsS --max-time 30 "$base/manifests/darwin_arm64.json" -o "$work/manifest.json"
python3 - "$work/manifest.json" > "$work/fields" <<'PY'
import json, re, sys
with open(sys.argv[1]) as f:
    m = json.load(f)
if not (re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", m["version"])
        and re.fullmatch(r"[a-fA-F0-9]{128}", m["sha512"])
        and re.fullmatch(r"https://storage\.googleapis\.com/antigravity-public/antigravity-cli/[\w.-]+/darwin-arm/cli_mac_arm64\.tar\.gz", m["url"])):
    sys.exit("Unrecognized agy release manifest")
print(m["version"], m["sha512"], m["url"])
PY
read -r version digest url < "$work/fields"
echo "Checking agy $version ($digest)"
curl -fsS --max-time 180 "$url" -o "$work/agy.tar.gz"
(cd "$work" && echo "$digest  agy.tar.gz" | shasum -a 512 -c -)
tar -xOzf "$work/agy.tar.gz" antigravity > "$work/agy"
chmod 700 "$work/agy"
codesign --verify -R='anchor apple generic and certificate leaf[subject.OU] = "EQHXZ8M8AV"' "$work/agy"
CHUCK_TEST_AGY="$work/agy" CHUCK_TEST_AGY_VERSION="$version" \
  go test -tags sqlite_fts5 -count=1 -timeout=90s -v ./internal/runtime -run '^TestInstalledAntigravityModel$' \
  | tee "$work/test.log"
if ! grep -Eq '^--- PASS: TestInstalledAntigravityModel \([0-9.]+s\)$' "$work/test.log"; then
  echo "Antigravity release check requires a pass from TestInstalledAntigravityModel" >&2
  exit 1
fi
