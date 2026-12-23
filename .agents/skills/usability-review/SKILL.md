---
name: usability-review
description: "Explicit /usability-review only. Explore running Chuck for broken interactions, visual defects and usability problems."
---

# Usability review

Find problems a first-time or daily user would encounter while working with Chuck.

With no scope, review the whole product, including established features. Use independent
subreviewers when available for breadth and different perspectives. With a scope in
`$ARGUMENTS`, concentrate on that experience and the interactions that affect it.

## Explore the running product

Use the [isolated browser setup](../../../docs/features/BROWSER-SETUP.md).
Pursue realistic goals and let state accumulate. Prioritize problems people are
likely to notice in ordinary use, especially unintended actions, lost work,
confusing behavior and conspicuous visual glitches. Follow uncommon failures
when the consequences warrant it.

Choose your own paths. Explore how features interact when they share space, state or
user input. A form can work when filled all at once but break while typing or
correcting a value. After an action, can the user tell what happened, who was
affected and how to continue?

Inspect actual screenshots and use the controls at realistic sizes, including
constrained laptop windows. Look for unreadable content, awkward layout, lost
focus or position, and actions that become hard to reach.

Use current feature specs to judge expected behavior and the
[journey matrix](../../../docs/features/USABILITY-REVIEW.md) to check coverage.
A broad review covers every journey family. Keep exploring beyond acceptance cases.
Flag missing requirements alongside observed normal-use problems.

## Findings

Confirm user impact in the running product. Route source-only concerns to
[code review](../review/SKILL.md). Exclude speculative features, design preferences
and insignificant imperfections.

| Severity | User impact |
|---|---|
| BLOCKER | A core journey cannot be completed. |
| MAJOR | Lost work, unintended action, disclosure, wrong or stale information, or a material obstruction that's hard to diagnose or recover from. |
| MINOR | Recoverable broken behavior, confusion, friction or meaningful visual problems. |
| POLISH | Conspicuous cosmetic defects without material functional impact. |

Assign one severity independently of repair difficulty. Record BLOCKER and MAJOR
under **Must fix**, MINOR and worthwhile POLISH under **Worth fixing**.

## Evidence and handoff

Follow the [evidence protocol](../../../docs/features/USABILITY-REVIEW.md#execution-and-evidence)
and [finding and fix routing](../../../docs/features/FINDINGS.md). Consolidate duplicates
and preserve existing finding ownership. Keep a run report for broad reviews.
For focused reviews the handoff can hold the evidence directly.

Tell the operator the scope, severity counts and material coverage gaps. Explain each
finding in 1–3 plain-language sentences covering where and when it happens,
what the user does and what goes wrong.
Link illustrative screenshots and any retained report.

Leave product code, specifications and invariants unchanged. Stop review-owned processes.
Commit the handoff and any retained report. Push only with explicit authorization.
