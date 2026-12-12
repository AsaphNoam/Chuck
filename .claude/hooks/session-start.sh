#!/bin/sh
# SessionStart: inject the live handoff position so no session starts blind.
# AGENTS.md: this injection *is* the read. The agent opens other
# handoff sections by name only when this header or the task points at them.
H="${CLAUDE_PROJECT_DIR:-.}/docs/features/HANDOFF.md"
[ -f "$H" ] || exit 0
echo "Chuck handoff — current position and active change. This satisfies the AGENTS.md startup read. Open other sections by name as needed."
awk '/^## /{n++} n==3{exit} {print}' "$H"
exit 0
