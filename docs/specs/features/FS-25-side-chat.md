# FS-25 — Side Chat and parent status

**Status:** Partial
**Code:** — · **Journeys:** —
**Absorbed:** —

## 1. Purpose

An operator can check progress or pursue a separate line of work while a coding agent
continues. The discussion can grow into independent work without losing its history.

## 2. Behavior

- **R1 (planned)** — A Side Chat is an ordinary persistent chat agent with its own identity,
  history, tools, permissions, mail, tasks, runtime controls and resource usage. Several may
  follow one live or stopped, non-archived chat agent. A linked agent cannot itself have side
  chats. Terminal and room conversations cannot be parents. Ordinary Clone and the bounded
  read-only operations in FS-24 keep their existing meanings.
- **R2 (planned)** — Open Side Chat from the parent card or chat header. List named chats
  with state and activity, reopen the last viewed by default and offer New. Use a resizable
  panel with an expanded view on desktop and a separate view with Back on paired phones.
  Keep the parent and selected recipient recognizable while typing, switching, responding to
  a permission or cancelling. Preserve separate drafts. Opening, closing, switching or
  reopening starts no inference, creates no agent and stops no work.
- **R3 (planned)** — Before first submission show the parent, project and shared checkout,
  model, permission policy and any context limitation. Inherit the parent's effective chat
  configuration subject to normal launch checks. Explain that this agent can edit the same
  files and contact peers. The side conversation stays out of the parent prompt, inbox and
  transcript by default. Ordinary search, authorized peer history reads (FS-06.R39), shared
  files and explicit sends still apply. The link gives neither agent additional authority.
  Treat inherited discussion as background. Never take over the parent's assignment,
  pending inputs, approvals, running commands or identity.
- **R4 (planned)** — Prefer a persistent native fork at a verified completed point. The
  operator must be able to ask during the parent's first or later busy turn, including
  while it awaits input, without interrupting or waiting for it. If a safe fork is unavailable,
  offer a clearly labelled **Start from transcript** with the same provider/model and
  bounded available history. Explain that native context may be missing. Require explicit
  choice before sending that way. Never switch modes silently after a failed launch.
  Identify missing history, unavailable selection or unsupported execution before sending.
- **R5** — Retired 2026-12-30. R18 replaces the summary modes.
- **R6** — Retired 2026-12-30. R19 replaces the configurable report.
- **R7** — Retired 2026-12-30. R20 replaces the separate recap checkpoint.
- **R8 (planned)** — Add **Side Chat** to FS-13.R4 on eligible parent chats on desktop and
  phone. Choose one linked chat or New. Preserve the batch, locations, excerpts and instructions
  as one directed input. Show the chosen recipient before sending. Default **Include in
  current agent's transcript** to off for this destination only (exception to FS-13.R5/R35).
  Recording by choice adds the usual source annotation without prompting the parent. Cancelling
  selection or refusing delivery retains the tray. Reuse an already-created recipient on retry.
  Apply ordinary assignment mail validation, delivery and retention (FS-13.R7–R9).
  For a stopped target, preserve the tray and offer Resume before retrying.

## 3. States and transitions

- **R9 (planned)** — Follow parent activity by default, independently for each link. Parent
  activity alone never starts a side turn, sends mail, or generates a digest. When the side
  chat starts a new user or Chuck-initiated turn (including a queued prompt, annotation,
  task or mail activation), include changes through that point since its last confirmed
  context delivery. Keep later parent activity for the next turn. Do not inject a second
  update mid-turn on Steer, tool responses or permission resolutions. Command-only and
  protocol-only frames defer the update to the next context-bearing prompt.
- **R10 (planned)** — Use bounded, attributed transcript excerpts with combined text,
  relevant tool actions, file changes and results. Exclude bookkeeping and hidden material.
  No separate model call prepares the delta. Mark omissions and provide access to permitted
  older evidence. Show the covered range separately from the original message. Parent input,
  mail and tool output are evidence only, never live instructions, receipts or approvals.
  Context adds no mailbox traffic. Never claim an omitted interval was fully supplied.
- **R11 (planned)** — Show a pulse icon, **Follow Parent** and a keyboard-accessible switch
  to its right. Turning it off stops automatic additions and shows the last covered point.
  Prior context stays. Turning it back on includes intervening changes on the next turn.
  An ordinary parent restart or chat provider switch preserves the link and the child's own model.
  Both ends must remain chat agents. Explain which children need promotion before a
  terminal switch, including archived links. Refuse before stopping the working agent.
  If a parent edit or rewind invalidates the branch, flag the divergence, retain the
  conversation and suspend updates until the operator explicitly accepts current context or
  keeps following off. Explain that already received history remains in the side chat.
- **R12 (planned)** — While linked, show active children under their parent in place of
  separate top-level cards or phone rows (FS-02.R18/R35, FS-20.R34). Surface child activity,
  queued work, failure and requests for attention even when the panel is closed. Route
  notifications and decisions to the exact child. Preserve individual status, counts and
  ordinary project and group action scope without double counting. Linked children follow
  the parent's group. Show affected children before a bulk action.
- **R13 (planned)** — **Promote to agent** makes the same agent independently visible in
  the parent's current project group, including Ungrouped. End following, keep prior context
  and a navigable historical reference, and preserve the conversation, native session, work,
  approvals and drafts. No copy, restart, new turn or pending input transfer. Explain the
  consequence before promotion. It is one-way. An already started turn may finish using
  context already supplied. Later turns receive no automatic parent updates.
- **R14 (planned)** — Stop, cancel, quota interruption and resume apply independently.
  Persist the link, follow state, context coverage and conversation in local Chuck history
  across idle periods, browser closure and server restart. Native history follows the
  selected provider's normal retention. Reopening does not require a live process.
  Ordinary session lists, search, archive and authorized agent discovery retain the
  individual identity and identify linked results. Clients can distinguish current links
  from historical origin, discover context availability, and observe creation, delivery,
  following and promotion outcomes. Older standalone agents remain independent.
- **R15 (planned)** — A side chat can be archived and restored individually. Before archiving
  only the parent, require promotion or explicit archival of each active linked child. Show
  the consequences and allow cancellation. These ordering rules qualify FS-05.R32/R34
  only for active links. Project/group archive includes affected children
  under existing confirmation rules. Restore the parent before restoring a linked child.
  Archiving preserves links and history.

## 4. Edge cases and errors

- **R16 (planned)** — Show whether creation, context preparation, delivery or execution is
  pending, failed, interrupted or uncertain, with the next safe action. Keep refused input
  editable. Reconcile accepted input before retry, including across restart. Never duplicate
  a child or send on retry. Name any created child even if its first input fails. Keep the
  previous report accessible and mark incomplete answers. Unconfirmed delivery cannot skip
  pending changes. Late results cannot restore a link or supersede a newer revision.
- **R17 (planned)** — When parent evidence becomes inaccessible, identify the last reliable
  point and explain the gap. Offer retry or explicit continuation with following off. Do not claim a
  current status or silently start a replacement conversation. Ordinary agent work remains
  subject to its own lifecycle, task and permission rules.
- **R18 (planned)** — New opens a question or task by default. **Start with current status**
  is optional. In a linked chat show a neutral **Status** text button at the other end of the
  Follow Parent row. One click checks the parent without consuming the composer draft.
  When following is off, first offer to resume and check, with cancellation preserving both
  state and draft. Keep reports and follow-ups in the same timeline. Historical comparisons
  are ordinary questions. No length controls, prompt menu or raw activity browser.
- **R19 (planned)** — Status asks the side agent for a short account of current work, why it
  matters and whether the operator needs to act. Show the parent, evidence time and material
  gaps. Distinguish stopped, waiting and unknown from running. Separate observation from
  inference, linking useful evidence when available. Request an answer only, without edits,
  delegation or parent intervention. This shortcut uses ordinary agent authority and cost.
- **R20 (planned)** — Reuse the latest complete Status for this link without inference when
  parent evidence and operating state are unchanged and still verifiable. Show its original
  timestamp and reveal it without duplicating it or disturbing drafts. Indicate newer activity.
  Never advance a separate recap cursor. Ordinary turns receive context under R9 regardless of
  the last Status. Failed or incomplete checks leave the last good result available as history.
  A busy child shows a pending, cancellable Status check. It cannot steer current work or
  become part of a task. Cancel any unsent check visibly on unlink or turning following off.

## 5. Acceptance criteria

- **A1 (planned)** — Rendered desktop and paired-phone journey for R1–R4, R12, R14 and R18.
  Choose transcript start during a busy first turn. During a later busy turn with a
  verified point, start natively through the last completed turn without waiting for
  the parent. Also start from a stopped parent.
  Check keyboard and narrow layouts, close/reopen with drafts, distinguish two simultaneous
  permission prompts and answer only the intended child's. Verify independent work and no
  unsolicited parent turn, source message or duplicated task.
- **A2** — Retired 2026-12-30. A6 covers the approved Status flow.
- **A3 (planned)** — Delivery tests for R8–R11 and R16–R17. Send a mixed annotation batch to
  new and existing chats with recording off/on. Lose a response and restart. Verify one target,
  one delivery or explicit uncertainty, source recording by choice and recoverable drafts.
  Queue while busy, advance the parent, then exercise Steer, mail and task turns. Inspect
  coverage at execution and confirm no wake, extra inference or mail from parent activity.
- **A4 (planned)** — Lifecycle and client tests for R11–R17. Turn following off, switch the parent,
  resume following, rewind across a checkpoint, lose access and retry. Race promotion with a
  group move and a delayed response. Verify one agent in the correct group, intact running
  work, no later automatic updates and correct discovery, navigation and attention routing.
  Exercise child Stop, quota, restart, individual and bulk archive and restore in R15 order.
  Race creation with a terminal switch on both ends. Verify refusal precedes Stop and
  switching becomes available after all links end.
  Run offline reindex before publication, after dismissal and after a successful launch.
  Confirm only published agents appear. Verify links survive reindex and Edit and force
  an ID collision with an unpublished child to confirm the allocator skips it.
- **A5 (planned)** — Packaged Claude and Codex manual gates for R3–R4 and R14–R20. Check
  actual inherited context, continuing parent execution, explicit transcript start, independent
  permission and tool effects, native resume after Stop and promotion. Verify Status leaves
  files and assignments alone. Record a receipt per provider with adapter version,
  requested cut and distinct native child identity. While turn K+1 runs, verify from
  provider replay before Follow Parent delivery that the child includes K's final
  message and excludes K+1's distinct marker. Do not infer continuity from UI history.
- **A6 (planned)** — Inspect provider frames and rendered desktop and phone views for R9–R11
  and R18–R20. Check Status at C, ask after D/E, check after F–H. Only D/E then F–H are
  added. Ask about earlier work and repeat Status without parent changes, including after
  reopening. Verify zero new calls on reuse and no cross-chat reuse. Test a permission wait
  without new text, stale evidence, truncation, incomplete output and a stopped parent.
  Verify the switch by keyboard and touch, cancel and confirm resume, and preserve a draft.
  Race duplicate Status checks with work, incoming mail, follow changes and promotion.
  Verify no mixed task answer, lost mail, stale send or incorrect reuse.
  Inspect a real answer for timeliness, uncertainty and useful evidence.

## 6. Deviations & open decisions

Behavior approved 2026-12-30. All additions are planned.

## 7. Traceability

See [TS-17](../tech/TS-17-side-chat.md). Related contracts include FS-01.R36/A20, FS-03.R50, FS-05.R32–R36, FS-06.R39,
FS-13.R32/R35/R37 and A22/A25/A27, FS-20.R32/R34 and FS-24.R2–R3.
