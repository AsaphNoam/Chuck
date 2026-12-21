# Chuck ready changes

This directory holds changes that are fully described, approved to start, and waiting for an agent
to begin. The linked feature and technical specifications remain the source of truth for what to
build.

Each change has one short Markdown file with a descriptive name, such as
`improve-archive-search.md`. Create it only after the needed specifications and acceptance checks
are clear and implementation is wanted.

A change is either:

- **Waiting to start** — it is in this directory and is not in the handoff.
- **In progress** — an agent has started it. `HANDOFF.md` names the unit and records its next step;
  other units may be in design, work, review, or fix at the same time.
- **Paused** — it remains here with the decision or blocker needed to continue.
- **Finished or cancelled** — remove the file; the specifications and Git history record the result.

## Change-file template

```md
# <Plain-language change title>

**State:** Waiting to start | In progress | Paused
**Why:** <direct human request or link to the related idea>
**Relevant requirements:** FS-nn.Rk, TS-nn.Rk, INV §n

## Outcome
<What someone will be able to do or what problem will be solved.>

## Included work
<What is included and what is intentionally not included.>

## How we will know it works
<Linked acceptance criteria, tests, user journeys, or manual checks.>

## State and ownership
<Only when durable state, waits, or effect ownership changes (`/design-feature` lifecycle design); delete otherwise.
Keep only reachable event columns; add events when relevant. Each cell: next state / durable owner /
observable result. An unresolved reachable cell is an open question. Independent design review is
required for actual ownership or recovery risk, not every local state addition.>

| State | Restart | Stop or cancel | Owner replaced | Input refused or failed | Quota or timeout hold | Late callback from previous owner |
|---|---|---|---|---|---|---|

## Waiting on
<Only a decision or dependency that prevents starting.>
```

Keep this file short. It points to the specifications; it does not repeat them or become a detailed
implementation plan. A large change may have a temporary plan in `docs/plans/` for sequencing.

## Changes waiting to start

### Antigravity support

Select by scope. Each item owns a separate implementation and review unit.

- [Support Antigravity chat controls and coordinated work](antigravity-chat-coordination.md)
- [Supervise Antigravity terminal sessions and hooks](antigravity-terminal.md)
- [Connect native Antigravity configuration](antigravity-federation.md)

## Changes in progress

- [Offer an explicit bundled Antigravity runtime](antigravity-distribution.md) — fixture review
  closed. Redistribution, updater, write protection and signed-in qualification are owed.

- [Generate follow-ups in isolated Antigravity sessions](antigravity-follow-ups.md) — fixture-backed
  repairs verified. Separate fresh and native activation receipts are owed.

- [Clone, fork and edit Antigravity conversations](antigravity-history.md) — fixture-backed
  repairs verified. Four separate live qualifications remain open.

- [Display Antigravity quota and recover interrupted work](antigravity-quota.md) — fixture-backed
  projection and shared recovery await independent product review. Three live qualifications
  remain open.

- [Set up Antigravity and select models](antigravity-setup.md) — installed setup and model
  selection implemented with fixtures. Packaged acceptance and additional ACP setting
  qualification remain.

- [`follow-ups-and-contextual-sidecars.md`](follow-ups-and-contextual-sidecars.md) — sidecar
  routes and the follow-up backend (service, CLI, agent tools, formulation) landed; desktop UI
  next. Retrieval tools and the Codex native patch are owed.

- [`native-rewind-edit-and-cursor-fork.md`](native-rewind-edit-and-cursor-fork.md) — awaiting
  review: Edit rewinds the same provider conversation; Fork from here uses standard cursor
  forks. Packaged receipts and retirement of the complete-turn fork path remain.

- [`refresh-acp-adapters-and-upstream-delivery.md`](refresh-acp-adapters-and-upstream-delivery.md)
  — awaiting review: packaged Claude ACP 0.115.1 / Codex ACP 2.13.0 on ACP v1; credentialed
  acceptance owed. Seven larger capabilities remain ideas.

- [`answer-agent-questions.md`](answer-agent-questions.md) — answer or skip Claude and Codex
  questions on desktop, phone and the CLI. A question is skipped after five minutes.

## Paused changes

- [`migrate-internal-actions-from-mcp.md`](migrate-internal-actions-from-mcp.md) — replace only
  Chuck's internal MCP action delivery with the packaged direct-action command, preserving
  provider/user MCP support; waiting for a safe direct transport supported by packaged Codex/ACP.
