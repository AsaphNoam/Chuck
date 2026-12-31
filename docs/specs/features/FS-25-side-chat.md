# FS-25 — Side Chat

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
- **R2 (planned)** — On the full agent page, a bordered **Side chat** button follows Files and
  Follow-ups. It shows how many side chats are open and turns to the attention color when one
  needs the operator. The project card carries a quiet **Side chat** link that reads **2 side
  chats** or **Side chat needs you**. Both open the panel, on the chat that needs the operator if
  there is one. The panel is a card beside the conversation, of the same height, resizable by
  pointer and keyboard. Its header names the parent, the chat and its state. The chat's name opens
  a menu of the other chats with their states. The header also offers New, Close and a menu with
  Open as full page, Promote to agent, Stop and Archive. The panel opens on the last viewed chat,
  or on the start screen (R18) when there is none. Paired phones list the chats on a separate view
  with Back. Preserve separate drafts. Opening, closing, switching or reopening starts no
  inference, creates no agent and stops no work.
- **R3 (planned)** — Before first submission state in one short line the model and effort, the shared
  folder, the permission policy, and that the agent can edit files and message other agents.
  Inherit the parent's effective chat configuration subject to normal launch checks. The side
  conversation stays out of the parent prompt, inbox and
  transcript by default. Ordinary search, authorized peer history reads (FS-06.R39), shared
  files and explicit sends still apply. The link gives neither agent additional authority.
  Treat inherited discussion as background. Never take over the parent's assignment,
  pending inputs, approvals, running commands or identity.
- **R4 (planned)** — Chuck chooses the starting context. It uses a persistent native fork at a
  verified completed point whenever one is available, and otherwise the parent's bounded available
  history. There is no selector and no notice. The operator must be able to ask during the
  parent's first or later busy turn, including while it awaits input, without interrupting or
  waiting for it. A fork that provably left no provider session continues from the transcript as the
  same side chat with the same first input. An attempt whose outcome is unknown never does (R16).
  Refuse unreadable parent history, an unavailable selection or unsupported execution before
  sending, with the reason.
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
- **R11 (planned)** — Under the chat's header show one row with a pulse icon, **Follow Parent**, a
  keyboard-accessible switch and a few words of coverage, such as "Up to date, 2:13 PM", "New
  activity since 2:13 PM" or "Paused at 2:13 PM". Turning it off stops automatic additions.
  Prior context stays. Turning it back on includes intervening changes on the next turn.
  An ordinary parent restart or chat provider switch preserves the link and the child's own model.
  Both ends must remain chat agents. Explain which children need promotion before a
  terminal switch, including archived links. Refuse before stopping the working agent.
  If a parent edit or rewind invalidates the branch, flag the divergence, retain the
  conversation and suspend updates until the operator explicitly accepts current context or
  keeps following off. Explain that already received history remains in the side chat.
- **R12 (planned)** — While linked, reach active children through their parent in place of
  separate top-level cards or phone rows (FS-02.R18/R35, FS-20.R34): the project card's link (R2)
  and rows under the parent on the phone. Surface requests for attention even when the panel is
  closed. The card link's tooltip names each child and its state. Route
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
  a child or send on retry. Reopening the start screen looks up a saved start without sending it.
  Name any created child even if its first input fails. Unconfirmed delivery cannot skip
  pending changes. Late results cannot restore a link or supersede a newer revision.
- **R17 (planned)** — When parent evidence becomes inaccessible, identify the last reliable
  point and explain the gap. Offer retry or explicit continuation with following off. Do not claim a
  current status or silently start a replacement conversation. Ordinary agent work remains
  subject to its own lifecycle, task and permission rules.
- **R18 (planned)** — The start screen says that a side chat asks about the work without
  interrupting it, starts from what the parent has done and stays out of the main chat. The
  composer has focus. Enter starts on desktop. **What's the current status?** is a suggestion that
  sends exactly that text as an ordinary first message. It hides once the operator types. A side
  chat is named after its first message, shortened to 48 characters. One started from annotations
  takes the ordinary suggested name. There is no Status action, report type or answer reuse.
- **R19** — Retired 2026-12-31. The operator removed the Status action. R18 keeps the question.
- **R20** — Retired 2026-12-31 with R19. There is no answer to reuse.

## 5. Acceptance criteria

- **A1 (planned)** — Rendered desktop and paired-phone journey for R1–R4, R12, R14 and R18.
  Start during a busy first turn, where only the transcript is available. During a later busy
  turn with a verified point, start natively through the last completed turn without waiting for
  the parent. Refuse that fork and verify one side chat with one first message, started from the
  transcript. Also start from a stopped parent. No screen offers a context choice.
  Check keyboard and narrow layouts, close/reopen with drafts, distinguish two simultaneous
  permission prompts and answer only the intended child's. Verify independent work and no
  unsolicited parent turn, source message or duplicated task.
- **A2** — Retired 2026-12-30.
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
- **A5 (planned)** — Packaged Claude and Codex manual gates for R3–R4 and R14–R18. Check
  actual inherited context, continuing parent execution, the transcript start of a first busy
  turn, independent permission and tool effects, native resume after Stop and promotion. Record a
  receipt per provider with adapter version,
  requested cut and distinct native child identity. While turn K+1 runs, verify from
  provider replay before Follow Parent delivery that the child includes K's final
  message and excludes K+1's distinct marker. Do not infer continuity from UI history.
- **A6 (planned)** — Inspect provider frames and rendered desktop and phone views for R9–R11 and
  R18. Send a first message at C, ask again after D/E, then after F–H. Only D/E then F–H are
  added. Test a permission wait without new text, stale evidence, truncation and a stopped parent.
  Verify the switch by keyboard and touch. Race follow changes and promotion with work and
  incoming mail. Upgrade a database that holds Status requests and verify that links, following
  and ordinary queued input survive and no Status request is sent.

## 6. Deviations & open decisions

Behavior approved 2026-12-30. The operator approved the panel design and removed Status and the
starting-context choice on 2026-12-31.

## 7. Traceability

See [TS-17](../tech/TS-17-side-chat.md). Related contracts include FS-01.R36/A20, FS-03.R50, FS-05.R32–R36, FS-06.R39,
FS-13.R32/R35/R37 and A22/A25/A27, FS-20.R32/R34 and FS-24.R2–R3.
