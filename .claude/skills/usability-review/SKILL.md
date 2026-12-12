---
name: usability-review
description: "Explicit invocation only. Exercise acceptance journeys on explicit `/usability-review`."
---

# Usability reviews

`$ARGUMENTS` may specify a journey or scope.

Narrow the requested surface to its FS acceptance items. Use the [browser setup](../../../docs/features/BROWSER-SETUP.md) and the matching [journey charters and evidence protocol](../../../docs/features/USABILITY-REVIEW.md). Confirm user-impact findings in the running product. Route source-only risks to [code review](../review/SKILL.md).

## Scope, bar, and severity

**The bar:** *a first-time or daily user hits this.* If an observed normal-use expectation is not
covered by an FS requirement/acceptance item, note that the requirement may be missing alongside the
finding so the fix can decide whether behavior or the specification must change.

**Severity taxonomy** (every finding gets exactly one):

| Severity | Meaning |
|---|---|
| **BLOCKER** | A core journey cannot be completed (crash, dead UI, wrongly failed gate, unusable surface). |
| **MAJOR** | The journey completes but with data loss, wrong/stale information, or a dead-end the user can't self-diagnose. |
| **MINOR** | Friction: unclear copy, missing feedback, surprising-but-recoverable behavior. |
| **POLISH** | Cosmetic. Report only when trivially fixable. |

When recording a finding: BLOCKER/MAJOR → **Must fix**; MINOR → **Worth fixing**; POLISH is worth
recording only when the fix is obvious and tiny.

**Non-goals** (do not spend tokens here): code-quality opinions, naming/style, performance
micro-audits, redesign proposals, or unverified feature ideas. The diff review and
`INVARIANTS.md` own code-level classes; this review owns *experienced behavior*.

## Evidence

Select only journeys and state variants relevant to the requested FS acceptance IDs or surface.
An explicitly broad review covers the matrix; a focused review does not require every fixture,
static sweep, provider, or search build. Exercise the untagged fallback when search behavior is in
scope. Real-CLI branches without credentials are `SKIPPED(reason)`.

Include the fixture, steps, expected and observed results, and evidence. Tag acceptance mismatches with the FS acceptance ID. Leave product code, specifications and invariants unchanged.

## Reporting and handoff

Record confirmed **Must fix** / **Worth fixing** findings in the handoff using [finding and fix routing](../../../docs/features/FINDINGS.md), with
journey IDs and evidence. Leave possible systemic causes for the fixer to validate.

Keep a run summary when breadth or retained evidence warrants one; a narrow pass may record its
checks and evidence directly in the handoff. Distinguish passed from unexercised checks. The human
update states scope, material findings, and blocked/skipped coverage, linking a report if retained.
Commit the handoff and any retained report. Push only with explicit authorization.
