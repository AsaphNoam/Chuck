# Agent workflow documents

This directory contains process and live state, not product specifications.

- [Repository rules](../../AGENTS.md) apply to every task. Role procedures live in each
  [Codex skill](../../.agents/skills/) and its identical [Claude copy](../../.claude/skills/).
- Shared procedures cover [completion checks](CHECKS.md), [handoff and commits](CHANGE-STATE.md),
  [finding and fix routing](FINDINGS.md) and the [architectural receipt](ARCHITECTURAL-RECEIPT.md).
- [`HANDOFF.md`](HANDOFF.md) — current resumable work, decisions, gates, and findings.
- [`BRIEFS.md`](BRIEFS.md) — retired session-response history; no longer updated or read to resume.
- [`USABILITY-REVIEW.md`](USABILITY-REVIEW.md) — verification protocol derived from feature-spec
  acceptance criteria.
- [`INVARIANTS.md`](INVARIANTS.md) — normative technical-spec appendix for recurring bug classes,
  governed by TS-01 and cited as `INV §n`.
- [`../ideas.md`](../ideas.md) — new ideas and known things to improve; neither is automatically
  selected for work.
- [`../ready-changes/`](../ready-changes/README.md) — specified changes approved to start;
  `HANDOFF.md` is used only after a change is in progress.

Product truth lives only in [`../specs/`](../specs/README.md). Superseded phase plans, review runs,
and snapshot guides live under [`../archive/`](../archive/README.md).
