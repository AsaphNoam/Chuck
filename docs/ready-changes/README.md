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

- [Asynchronous Codex questions](asynchronous-codex-questions.md) — answer during work
  or explicitly start a follow-up, with longer question notifications.

- [Think Tank desktop cleanup](think-tank-desktop-cleanup.md) — wider discussion, tinted
  bubbles, separate participant cards, room input, setup, dialogs and agent membership tab.

These five architecture changes preserve existing behavior. Start with execution fixtures
and the session opener. Provider characterization, frontend work and service ordering
tests can proceed in parallel. Land changes to shared runtime paths one at a time.

| Change | Coordination between slices |
|---|---|
| [Provider decisions and prompt interpretation](provider-architecture-and-outcome-interpretation.md) | Integrate startup policy with the shared opener. Supply desktop eligibility to the form work. |
| [Conversation and frontend](conversation-frontend-architecture.md) | Start shared reply examples here. Keep phone history independent of desktop streaming. |
| [Chat turn reservations](chat-turn-reservations.md) | Preserve turn settlement and Stop ordering. Coordinate changes to runtime admission with submission. |

## Changes in progress

- [Application services and server composition](application-services-and-server-composition.md) —
  composition-order and listener-scope characterization. Room progression requires guarded
  execution operations. Submission requires reviewed frontend examples and stable admission.

- [Agent execution and lifecycle](agent-execution-and-lifecycle.md) — fixture isolation and
  opener characterization. The opener extraction waits for TURN-TRIAL and shared integration
  coordination. Prove wake, discard and rollback behavior before migrating callers.

- [Ship Chuck on Ubuntu LTS](ubuntu-support.md) — review findings closed after
  independent checking. Published in v0.31.0; hosted and Mac gates passed. Desktop, SSH and
  signed-in provider gates are owed.

- [Run Chuck in Ubuntu on WSL 2](wsl-support.md) — review findings closed.
  Windows 11 walkthroughs with the Ubuntu archives remain open.

- [Support Antigravity chat controls and coordinated work](antigravity-chat-coordination.md) —
  AGY-CHAT-1/-2 repaired in `c1b92ea8` after independent checking. Signed-in A56/A64 gates remain.

- [Supervise Antigravity terminal sessions and hooks](antigravity-terminal.md) —
  AGY-TERMINAL-1–5 repaired in `02a48ab3` and `3951f814` after independent checking.
  Signed-in and external-driver gates remain.

- [Connect native Antigravity configuration](antigravity-federation.md) —
  AGY-FEDERATION-1–6 closed in `e06294c6`. Signed-in Launch and Resume evidence remains owed.

- [Offer an explicit bundled Antigravity runtime](antigravity-distribution.md) — fixture review
  closed. Redistribution, updater, write protection and signed-in qualification are owed.

- [Generate follow-ups in isolated Antigravity sessions](antigravity-follow-ups.md) — fixture-backed
  repairs verified. Separate fresh and native activation receipts are owed.

- [Clone, fork and edit Antigravity conversations](antigravity-history.md) — fixture-backed
  repairs verified. Four separate live qualifications remain open.

- [Display Antigravity quota and recover interrupted work](antigravity-quota.md) — fixture-backed
  implementation reviewed; AGY-QUOTA-1–3 repairs passed the independent fix check. Three live qualifications
  remain open.

- [Set up Antigravity and select models](antigravity-setup.md) — installed setup and model
  selection implemented with fixtures. Packaged acceptance and additional ACP setting
  qualification remain.

- [`follow-ups-and-contextual-sidecars.md`](follow-ups-and-contextual-sidecars.md) — sidecar
  routes, desktop UI, retrieval and the Codex native patch landed. Desktop, retrieval,
  provenance and Project Follow-ups findings passed independent fix checks; later architecture
  repairs are also recorded in the handoff and its settled-state archive. Remaining provider
  and device acceptance is tracked in ACCEPTANCE-GATES.md.

- [`native-rewind-edit-and-cursor-fork.md`](native-rewind-edit-and-cursor-fork.md) — reviewed;
  NATIVE-REWIND-1–4 repaired and independently checked in `5180da4b`. Packaged receipts,
  the rendered desktop Edit journey and retirement of the complete-turn fork path remain.

- [`refresh-acp-adapters-and-upstream-delivery.md`](refresh-acp-adapters-and-upstream-delivery.md)
  — reviewed; all five ACP-REFRESH findings repaired and independently checked in `d372f364`.
  Credentialed A57–A59 acceptance remains owed.

- [`answer-agent-questions.md`](answer-agent-questions.md) — reviewed; all seven QUESTION
  findings repaired and independently checked in `d8ca0017`. Subsequent question architecture
  repairs also landed. Credentialed provider and paired-device acceptance remains owed.

- [`five-message-chat-queue.md`](five-message-chat-queue.md) — implemented; CHAT-QUEUE-1–4
  repairs independently checked. Native paired-device acceptance remains owed.

## Paused changes

- [Restyle the chat runtime controls](chat-runtime-band.md) — withdrawn from v0.31.0; waiting for
  the operator to choose a look.

- [`migrate-internal-actions-from-mcp.md`](migrate-internal-actions-from-mcp.md) — replace only
  Chuck's internal MCP action delivery with the packaged direct-action command, preserving
  provider/user MCP support; waiting for a safe direct transport supported by packaged Codex/ACP.
