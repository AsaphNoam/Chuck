---
name: fix
description: "Explicit invocation only. Close one review unit’s verified findings on explicit `/fix`."
---

# Fix review findings

`$ARGUMENTS` may narrow the unit by name, finding, priority or keyword.

Take the named scope or one available findings unit; handle Must fix first. The unit retains its [finding and fix routing](../../../docs/features/FINDINGS.md). Confirm each finding at the real entry point. Unskip and confirm a committed reproduction where available. For a false or already-fixed finding, remove it with the evidence. Otherwise repair the cause, examine sibling paths that share it and use [write-tests](../write-tests/SKILL.md) for meaningful regression evidence. Update the [spec](../../../docs/specs/README.md) when behavior changes or coverage was missing.

Run focused checks per repair and [completion checks](../../../docs/features/CHECKS.md) once per unit. For inventory findings, repair urgent loss or misdelivery first, inventory the writers, entry points and divergent rule, and attach remaining same-cause work to one idea for feature design. Other defects remain independent findings.

When a screenshot helps the user judge a UI repair, embed or link a labeled screenshot from verification in the final update. Add another view only when it shows a distinct state needed to understand the fix.

Use the [independent fix check](#independent-fix-check) when applicable. Remove verified findings and close only their originating unit. Record finding IDs, applicable invariants and checks in the repair commit. A blocked finding stays open. For architectural findings follow the [receipt and release gate](../../../docs/features/ARCHITECTURAL-RECEIPT.md): commit the verified repair before recording its exact commit and evidence in the original receipt.

## Independent fix check

Before closing a medium or difficult unit, give a fresh reviewer the finding, requirement and diff, without the fixer's justification. Use a model at the unit’s band or stronger. Check the real boundary, one adjacent consumer/restart path and whether the regression test can fail. Repair confirmed defects; record disputed ones with evidence. If an independent reviewer is unavailable, leave the check owed and the unit open. This check runs once within the unit, without another full suite or review cycle. Architectural receipt findings use the verified closure above.
