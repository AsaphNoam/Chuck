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
<Only when durable state, waits, or effect ownership changes (workflow §11); delete otherwise.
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

- [`answer-agent-questions.md`](answer-agent-questions.md) — answer or skip Claude and Codex
  questions on desktop, phone and the CLI. A question is skipped after five minutes. *Paused:*
  waiting for the operator's choice on Codex **Other** answers.

- [`shared-file-mentions.md`](shared-file-mentions.md) — offer the project's shared files on `@`
  as blue file-name picks that open in the file viewer from the transcript.

- [`phone-skill-autocomplete.md`](phone-skill-autocomplete.md) — complete skills and commands
  with `/`, `#`, `$`, or `@` on phone and show blue names for picked entries on desktop and phone.

- [`message-hover-actions-and-current-conversation-edit.md`](message-hover-actions-and-current-conversation-edit.md)
  — subtle Copy/Fork icons on every desktop message, last-message Edit in the current
  conversation, and revision-aware recovery and readers.

- [`file-viewer-refresh-and-editing.md`](file-viewer-refresh-and-editing.md) — settled file updates
  with an unobtrusive spinner, desktop source editing and recoverable local drafts/conflicts.

- [`optional-annotation-source-recording.md`](optional-annotation-source-recording.md) — default-on
  checkbox for recording annotation assignments in the source transcript, with **New agent** naming.

- [`quiet-quota-recovery.md`](quiet-quota-recovery.md) — verified structured/text reset scheduling
  and bounded isolated quota checks; preserve the original conversation, with non-persistent
  Claude sessions and approved named Codex native archive records.

- [`continue-chats-after-quota-reset.md`](continue-chats-after-quota-reset.md) — default-on global
  quota indication and same-work continuation for every chat, with explicit Cancel targeting,
  durable restart recovery and an attributed Chuck notice; unknown reset evidence stays manual.

- [`agents-without-a-persona-by-default.md`](agents-without-a-persona-by-default.md) — show No
  persona by default, place persona selection in Advanced, and allow a persona-only Chuck-awareness
  opt-out while preserving existing sessions and explicit choices.

- [`open-and-annotate-any-local-file.md`](open-and-annotate-any-local-file.md) — let conversation
  links open any process-readable local text file and feed file selections into the existing
  annotation tray and assignment flow.
- [`share-creative-workspace-layout.md`](share-creative-workspace-layout.md) — finish Figma-directed
  composition, project tabs and status badges, then share the layout across all three palettes.

- [`simplify-agent-and-automation-setup.md`](simplify-agent-and-automation-setup.md) — reduce setup
  overhead for experienced operators across New Agent, native linking, Tasks and pipeline start.
- [`phone-desktop-flow-and-agent-management.md`](phone-desktop-flow-and-agent-management.md) —
  give the phone the desktop's dashboard → project → chat flow, New agent with runtime choice,
  project-page pipeline start, agent management, and tracked-file views; remove phone task UI.

- [`think-tank-workspace-and-live-controls.md`](think-tank-workspace-and-live-controls.md) — titled
  room cards, standard chat composition and shared mentions, stable speaker tints, concurrent
  isolated openings, live ceilings, retained judge-chat results and grouping of new room agents.

- [`native-quota-snapshot-and-message-fork.md`](native-quota-snapshot-and-message-fork.md) —
  complete 5-hour/Weekly quota per backend through a typed adapter read, Edit and Fork from here
  at a turn boundary, and snapshot-informed quota recovery with the current behavior as fallback.

- [`share-desktop-and-phone-input-delivery.md`](share-desktop-and-phone-input-delivery.md) — one
  Send/Steer/retry/withdraw/recovery implementation for desktop chat and the phone.

- [`give-agent-execution-one-owner.md`](give-agent-execution-one-owner.md) — one place a turn
  begins and ends with a durable row, one function that chooses status, one that decides whether
  a plane may use an agent, and one that brings an agent up; no product change. Owns CR-A10-1 to
  -5 and the 2026-11-14 assessment findings.

## Paused changes

- [`running-background-work-indicator.md`](running-background-work-indicator.md) — replace the
  transcript Background tasks list with a desktop composer **N running** indicator/popover; the
  desktop card count shipped. Waiting on the operator: the popover's jump target holds no command
  output.

- [`migrate-internal-actions-from-mcp.md`](migrate-internal-actions-from-mcp.md) — replace only
  Chuck's internal MCP action delivery with the packaged direct-action command, preserving
  provider/user MCP support; waiting for a safe direct transport supported by packaged Codex/ACP.
