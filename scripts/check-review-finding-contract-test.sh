#!/bin/sh
# Mutation evidence for the Review findings fix-model contract (INV §17).

set -u

ROOT=$(CDPATH= cd "$(dirname "$0")/.." && pwd)
checker="$ROOT/scripts/check-specs.sh"
errors=0

fail() {
  printf 'review finding contract test: %s\n' "$*" >&2
  errors=$((errors + 1))
}

work=$(mktemp -d) || exit 1
trap 'rm -rf "$work"' EXIT

write_handoff() {
  file=$1
  shift
  mkdir -p "$(dirname "$file")"
  {
    printf '# Fixture\n\n## Review findings\n\n'
    printf '%s\n' "$@"
  } > "$file"
}

expect_pass() {
  name=$1
  file=$2
  if ! output=$("$checker" --file "$file" 2>&1); then
    fail "$name: valid finding failed: $output"
  fi
}

expect_failure() {
  name=$1
  expected=$2
  file=$3
  if output=$("$checker" --file "$file" 2>&1); then
    fail "$name: invalid finding passed"
    return
  fi
  case "$output" in
    *"$expected"*) ;;
    *) fail "$name: expected '$expected'; got: $output" ;;
  esac
}

file="$work/valid/HANDOFF.md"
# Derive current recommendations from their sole policy source.
recommendations=$(awk -F '|' '/^\| (trivial\/easy|medium|difficult) \|/ { value=$3; sub(/^ +/, "", value); sub(/ +$/, "", value); print value }' "$ROOT/docs/features/MODEL-ROUTING.md")
index=0
while IFS= read -r recommendation; do
  index=$((index + 1))
  file="$work/current-$index/HANDOFF.md"
  write_handoff "$file" "### current — **Fix model:** $recommendation" '' '- **Must fix** — Localized.'
  expect_pass 'current recommendation' "$file"
done <<EOF
$recommendations
EOF
[ "$index" -eq 3 ] || fail 'model map must define three recommendations'

file="$work/valid/HANDOFF.md"
write_handoff "$file" \
  '### grouped-review — **Fix model:** difficult — Codex Sol.' \
  '' \
  '- **Must fix** — Localized.' \
  '- **Worth fixing** — Architectural.'
expect_pass 'group uses highest fix complexity' "$file"

file="$work/missing/HANDOFF.md"
write_handoff "$file" '### missing' '' '- **Must fix** — Missing recommendation.'
expect_failure 'missing recommendation' 'finding unit must contain exactly one **Fix model:** recommendation' "$file"

file="$work/mismatch/HANDOFF.md"
write_handoff "$file" \
  '### mismatch — **Fix model:** trivial/easy — Codex Sol.' '' '- **Must fix** — Wrong mapping.'
expect_failure 'invalid mapping' 'finding unit has an invalid fix-model band or model mapping' "$file"

file="$work/duplicate/HANDOFF.md"
write_handoff "$file" \
  '### duplicate — **Fix model:** medium — Codex Terra or Claude Opus. **Fix model:** difficult — Codex Sol.' \
  '' '- **Must fix** — Duplicate.'
expect_failure 'duplicate recommendation' 'finding unit must contain exactly one **Fix model:** recommendation' "$file"

file="$work/per-item/HANDOFF.md"
write_handoff "$file" \
  '### grouped-review — **Fix model:** difficult — Codex Sol.' '' \
  '- **Must fix** — Item duplicates routing. **Fix model:** trivial/easy — Claude Sonnet or Codex Luna.'
expect_failure 'per-item recommendation' 'finding must not contain a per-item **Fix model:** recommendation' "$file"

file="$work/ungrouped/HANDOFF.md"
write_handoff "$file" '- **Must fix** — No originating unit.'
expect_failure 'ungrouped finding' 'finding is not grouped under a ### finding unit' "$file"

# Only live finding citations are checked; historical text remains compatible.
for citation in 'INV §3' 'INV §3/§5' 'INV §3/5' 'INV §3, §5' 'INV §§3/5' \
  'INV §§2, 3, 7–11, 14–15, 17' 'INV §3 and §5' 'INV §3-5' \
  'INV §3, §5, and §7' 'INV §§3, 5, and 7' \
  'INV §3, 500 ms elapsed' '(no invariant class)'; do
  file="$work/invariant-valid/HANDOFF.md"
  write_handoff "$file" '### invariant — **Fix model:** difficult — Codex Sol.' '' \
    "- **Must fix** — Repair example.go. $citation."
  expect_pass "$citation" "$file"
done

for citation in 'INV §999' 'INV §3/§999' 'INV §3, §999' 'INV §999; INV §3' \
  'INV §999 (no invariant class)' 'INV §3–999' 'INV §3-999' \
  'INV §3 and §999' 'INV §§3, 999' 'INV §3/999' \
  'INV §3, §5, and §999' 'INV §§3, 5, and 999'; do
  file="$work/invariant-invalid/HANDOFF.md"
  write_handoff "$file" '### invariant — **Fix model:** difficult — Codex Sol.' '' \
    "- **Must fix** — Repair example.go. $citation."
  expect_failure "$citation" 'finding cites unknown invariant class: INV §999' "$file"
done

file="$work/invariant-missing/HANDOFF.md"
write_handoff "$file" '### invariant — **Fix model:** difficult — Codex Sol.' '' \
  '- **Must fix** — Repair example.go.'
expect_failure 'missing code invariant' 'finding cites code but has no INV §n tag or (no invariant class)' "$file"

file="$work/invariant-history/HANDOFF.md"
write_handoff "$file" '### invariant — **Fix model:** difficult — Codex Sol.' '' \
  '- **Must fix** — Documentation only.' '' '## Historical notes' '' 'INV §999: example.go.'
expect_pass 'historical citation outside live findings' "$file"

[ "$errors" -eq 0 ] || exit 1
