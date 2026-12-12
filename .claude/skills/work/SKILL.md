---
name: work
description: "Explicit invocation only. Implement one named or available change on explicit `/work`."
---

# Make a change

Use `$ARGUMENTS` to select a change when supplied.

For `/work`, resume the selected handoff unit or take a named or available **Waiting to start** change from `docs/ready-changes/`; move it into the active handoff. If none is available, report that. Use [AGENTS.md](../../../AGENTS.md#when-to-ask-the-user) for unresolved decisions.

Read the relevant specifications before the code. Implement large changes in independently verifiable slices. Record the next slices and dependencies in the handoff. Update the governing [specification](../../../docs/specs/README.md) before changing behavior or architecture; a restoration of specified behavior needs no spec change. Extend an existing seam where it satisfies the requirement. Use [write-tests](../write-tests/SKILL.md) when new evidence or materially changed tests are needed. For material presentation changes use [design](../design/SKILL.md); for a changed task flow or consequential interaction use [UX](../ux/SKILL.md).

Run focused checks while iterating. At each verified checkpoint, inspect the scoped diff, update the [handoff](../../../docs/features/CHANGE-STATE.md), commit, and continue while the selected unit has actionable work. On completion, add one substantive unit to the review queue alongside existing units.

When `/work` adds or changes visible UI, include a labeled screenshot of the finished UI in the final update, embedded or linked where the user can open it. Capture the running working tree using the [browser setup](../../../docs/features/BROWSER-SETUP.md). Include a few views when an interaction, state transition, or responsive layout takes more than one image to show. If capture is blocked, say which view is missing and why.
