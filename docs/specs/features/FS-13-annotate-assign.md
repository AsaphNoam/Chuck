# FS-13 — Annotate and assign

**Status:** Partial
**Code:** `ui/src/components/chat/`, `ui/src/features/archive/`, `internal/server/`, `internal/runtime/`, `internal/state/` · **Journeys:** J13
**Absorbed:** —

## 1. Purpose

Instead of describing a location in prose, a person points at the thing itself: select lines inside
a rendered diff or a whole transcript event, attach a short instruction, and send the result to the
current agent, another running chat agent, or a newly launched agent. Chuck preserves each
annotation as structured, located context — captured excerpt, anchor, instruction, target — never as
hand-pasted chat text. The chat surface belongs to FS-03, the archived view to FS-05, mail delivery
to FS-06, and launch to FS-01; this spec owns the annotation interaction, its records, and its
delivery behavior. Agent-session and room-source requirements through R27 are shipped;
R28–R31/A19–A21 extend phone capture, batch controls and delivery presentation; they shipped 2026-10-17.

## 2. Behavior

Requirements are user- and API-observable. R-item numbering is continuous through §4.

### 2.1 Selecting and capturing

- **R1.** In a live chat transcript and in the archived read-only transcript view, a user
  can select a contiguous line range inside a rendered diff block, or highlight text inside one
  transcript event (for example a message, tool call, tool result, or error) — or take the whole
  event — and choose **Annotate** on the selection. The transcript carries no standing per-event
  **Annotate** control; the action is reached by right-clicking the event (R19).
- **R2.** Annotating captures a structured record: the source `agent_id`, the anchored
  transcript event `seq`, the diff's file path, side, and 1-based line range when the selection is
  diff lines, the selected excerpt text verbatim (clipped at 2,000 characters with a visible
  truncation marker), and a required instruction of at most 2,000 characters. The user never types a
  file path, line number, or location description; Chuck derives the anchor from the selection.
- **R3.** Annotations accumulate in a pending tray scoped to the source session. The tray
  shows each entry's excerpt and instruction and supports editing an instruction, removing an entry,
  and discarding the tray. It holds at most 20 entries. The tray is per-browser draft state: it
  survives a reload of the same browser, is not visible from other browsers or the API, and creates
  no durable server data until send. A successful send clears it; a failed send preserves it.
- **R4.** The tray is sent as one batch to exactly one target — the current agent, another
  running chat agent, or a new agent (R9) — with an optional overall instruction of at most 2,000
  characters.

### 2.2 Delivery

- **R5.** By default, every successful send appends one durable `annotation` event to the **source**
  session's transcript — whether that session is active or inactive — recording the batch and its
  target. The event is appended **before** the batch is delivered, so no agent ever receives
  annotations the source transcript does not record, except for an explicit R35 opt-out. When delivery itself fails after that append,
  the batch is undelivered and the tray is preserved (R3); same-command retry reuses the source
  event and delivers exactly once under R32. Legacy sends without an identity retain their
  append-on-send behavior. Live chat and
  archive replay render it as quoted-excerpt annotation cards with their
  instructions, not as pasted user prose; rendering is sanitized under the same rules as other
  transcript content (FS-03.R20).
- **R6.** Target **current agent** requires the source agent to be a running, idle chat
  agent. The send starts one ordinary prompt turn (FS-03.R8) whose agent-visible content is a
  machine-generated annotation block: for each annotation, the file path and line range when
  present, the quoted excerpt, and its instruction, plus the overall instruction. A busy,
  waiting, stopped, or terminal source returns a typed error and the tray is preserved. *R37
  supersedes the busy, waiting and stopped refusals.*
- **R7.** Target **another agent** requires a running chat-interface recipient
  (FS-06.R4, FS-06.R17). The batch is delivered as coordination mail from the reserved user sender
  (FS-06.R21) with the annotation block as its body; normal unread indicators, idle nudging, reading,
  and retention rules apply unchanged. A stopped or invalid recipient returns a typed error and the
  tray is preserved.
- **R8.** Mail delivery may clip excerpts (with a visible marker) to fit the FS-06.R5 body
  limit; anchors and instructions are never clipped. A batch whose anchors and instructions alone
  cannot fit returns `422 validation` naming the constraint, and the tray is preserved.
- **R9.** Target **New agent** opens the existing New Agent modal prefilled with the source
  agent's role and project (name auto-suggest per FS-01.R1/R4). When that launch succeeds, the batch
  is delivered to the new agent as reserved-sender mail (R7), whose idle-nudge wakes the fresh agent
  so processing the annotations is its first activity, and the source session's annotation event
  (R5, unless omitted under R35) records the new agent as target. Cancelling the modal preserves the tray. The batch is
  validated for mail delivery before launch; an invalid batch leaves the tray open without creating
  an agent. If delivery fails after launch, the tray names the launched agent and retries delivery
  to that same agent without reopening the launch modal.

### 2.3 Structure and search

- **R10.** Annotation instructions and captured excerpts are transcript content: on an
  FTS5 build they are searchable from the archive (FS-05.R25-R27); the untagged fallback build limits
  search per FS-05.R6.

**R32 — Annotation delivery retries reuse one command.** Desktop and phone allocate
one stable command ID for an attempted batch before its first request and keep it through lost
responses, reload and launched-recipient recovery. TS-03.R74 binds it to the exact canonical source,
target and payload hash; the same ID returns the retained result without duplicate source event,
mail, self prompt or task. Changed payload under the same ID conflicts without effects; a deliberate
new delivery gets a new ID. Temporary derived-index failure is an explicit degraded projection of
the committed command, not permission to redeliver. Room annotations retain their existing command
identity and authority; no common receipt grants broader target/source access.

## 3. States & transitions

- **Tray:** empty → drafting (add/edit/remove entries) → sending → cleared on acknowledged send. A
  failed or rejected send returns to drafting with all content intact.
- **Tray presentation:** a drafting tray is docked or floating purely as a function of the
  current transcript width (R20), so a resize moves it between the two forms without touching the
  drafts. A docked tray is additionally expanded or collapsed (R21); leaving the docked form and
  returning restores the remembered collapsed flag. Clearing the tray ends both.
- **Delivery:** current agent → one prompt turn under the normal FS-03 busy lifecycle; another agent
  → unread mail following FS-06 pending → nudged → read; New agent → prefilled modal → launch →
  reserved-sender mail nudges the new agent's first turn.
- **Durability:** the annotation event follows the source transcript's lifetime; a mail copy follows
  FS-06.R8 retention independently.

## 4. Edge cases & errors

- **R11.** An empty tray, an empty or whitespace-only instruction, or an over-limit
  instruction, excerpt count, or overall instruction returns `422 validation` naming the violated
  constraint. An unknown source agent returns `404`.
- **R12.** Annotations are point-in-time captures. The excerpt is authoritative for what
  the user saw; delivery does not re-read the file on disk, and the anchor may reference content
  that has since changed. No revalidation or live link is implied.
- **R13.** Terminal-interface agents are neither an annotation surface nor a valid target
  (FS-03.R22, FS-06.R17). Files on disk, screenshots, and rendered web pages are not selectable
  surfaces; no such viewing surface exists in the product.
- **R14.** There are no comment threads, replies, or resolve/re-open workflow. Once
  recorded, an annotation event is immutable like every other transcript event.
- **R15.** From an archived (inactive) source session, the current-agent target is
  unavailable; another-agent and New agent targets remain, and the tray selects one by default
  (another agent when a running chat agent exists, otherwise New agent) rather than leaving the
  disabled current-agent choice selected. The archived view stays composer-free
  (FS-05.R14); annotating never sends a prompt to the archived session itself.
- **R16.** Pending trays are bounded browser-local drafts, not durable data. Deleting an
  agent discards its tray, because no target can accept a batch from a source that no longer exists
  (R11). Independently, stored trays expire 30 days after their last edit and only the 20
  most-recently-edited sources are retained; both are applied when the browser reloads the stored
  trays. This keeps a session's own tray across reloads (R3) — including an archived session's,
  which is not in the live agent list — while bounding what accumulates in browser storage. If a
  retained tray's source can no longer be found, its missing-agent route identifies the pending
  draft count and offers a direct discard action rather than trapping the retained slot. Because
  that discard is destructive, the route treats a source as missing only after the browser's first
  agent hydration has completed; until then a deep link or reload shows a loading state and offers
  no discard.
- **R17.** A selectable diff block labels its line numbers as the selection control and presents
  them with a pointer cursor. Clicking one line starts a selection; clicking another line on the
  same side extends the contiguous range before **Annotate** captures it (R1–R2).
- **R18.** The pending tray keeps its header and delivery controls visible within its bounded
  overlay while the draft list and overall instruction scroll independently. Multiple detailed
  drafts therefore cannot push target selection, errors, or **Send annotations** below the tray's
  visible edge. A short transcript region, such as the dashboard's embedded chat pane, may give the
  overlay up to 360px of its height. When space runs out, the drafts shrink to a usable floor.
  The recipient controls can then scroll in the footer above a separate block that keeps errors,
  **Send annotations** and **Steer** visible.
  Opening a new annotation scrolls its focused instruction into view within the tray.
- **R19.** Right-clicking an annotatable transcript event opens a context menu holding the
  **Annotate** action instead of the browser's own menu. When the right-click follows a text
  highlight inside that same event, the menu captures the highlighted text as the excerpt; with no
  highlight in that event, it captures the whole event as before. The menu closes on **Escape**, on
  a click outside it, and after the action is taken. Events that cannot be annotated (R13 terminal
  surfaces, and the session, permission-resolution, turn-end, and annotation events) keep the
  browser's own menu.
- **R20.** While a source session holds at least one pending draft and its transcript
  region is at least a defined width, the tray renders as a full-height column along the right edge
  of that region and the transcript reflows into the remaining width instead of being overlapped by
  it. The width is measured on the transcript region itself, not on the browser window, so the
  dashboard's embedded chat pane (FS-02.R55) keeps the bounded floating overlay even inside a wide
  window while the agent page docks. Below the threshold the tray keeps that overlay unchanged.
  R18's guarantee — header, target selection, errors, and **Send annotations** stay visible while
  the draft list and overall instruction scroll — holds in both forms.
- **R21.** A docked tray offers a collapse control that reduces it to a narrow strip
  naming the pending draft count and returns the freed width to the transcript; expanding restores
  the column. The collapsed flag is browser-local per source and is stored, expired, and capped with
  that source's tray (R3, R16), so it survives a reload, is invisible to other browsers and to the
  API, and creates no durable server data. The overlay form offers no collapse control. Sending or
  discarding the tray removes the column and returns the transcript to its full width.
- **R22.** In the docked form each pending draft presents its anchor as its own heading
  element, distinct from the draft's controls; presents its excerpt with room to wrap rather than
  clipped to the overlay's width; and presents an instruction field taller than the overlay's.
  The desktop tray uses an Annotations heading with draft-count metadata, source cards,
  and a footer with segmented recipient choices. Discard all is a directly accessible trash
  icon button in the header, labeled and titled Discard all.
  An empty overall instruction is revealed by Add an overall instruction; a saved overall
  instruction remains visible. These presentation choices preserve delivery and collapse behavior.
- **R24.** With the rename (FS-00.R19) the annotation block's first line is
  `[Chuck annotations]`, and recognition accepts only that line. Recognition of the pre-rename
  first line was retired 2026-11-22; blocks recorded before the rename render as ordinary prompts.
- **R23.** In live chat and in archived replay, the transcript does not render the machine
  annotation block a self-targeted send produces (R6): a user prompt event carrying that block and
  immediately following its own `annotation` event is not drawn, because that event's card already
  shows the same excerpts and instructions. The
  suppression is display-only: the event is still appended, still replayed, still returned by the
  transcript API unchanged, and still searchable (R10), and the target agent still receives the
  block verbatim. Because it is evaluated when the transcript renders, sessions recorded before this
  behavior shipped are quieted too. A prompt a person typed, a prompt that does not immediately
  follow an annotation event, and a prompt following an annotation event that was sent to a
  different target all render normally — including the message a person types straight after
  assigning a batch to another agent.
- **R25 (shipped 2026-09-30) — A loaded conversation file is a first-class annotation source.** This
  supersedes R13's file exclusion when it ships; terminal agents, screenshots, and unrelated web
  pages remain excluded. A file annotation is anchored to the normalized path shown by the viewer,
  not to the transcript event that happened to open it, so a link, a rendered-file link, a reload,
  and a hand-edited `?file=` address produce the same record. Source-mode capture adds the
  contiguous 1-based line range containing the exact selection; rendered-Markdown capture keeps
  the path and selected excerpt but no line range. Neither invents a transcript-event sequence or
  a diff side, and neither offers whole-file capture. File drafts join the source session's existing
  bounded browser-local tray and use every existing edit, target, send, failure, retention, and
  archive rule unchanged. The captured excerpt and anchor are point-in-time under R12: reload,
  replacement, file edits, deletion, or losing read access never changes or invalidates a draft.
  Sending makes the selected excerpt and path durable in the source transcript's annotation event,
  makes the excerpt and instruction searchable under R10, and exposes the record to the chosen
  target through the existing prompt or mail delivery; the file itself is never reread and
  unselected content is never persisted.

- **R26** — Think Tank room contributions, displayed diffs and loaded conversation
  files are annotation sources under FS-21.R26. The familiar selection, excerpt/instruction bounds,
  point-in-time capture and bounded browser-local tray behavior apply, with drafts scoped to the
  room source. Captures identify the actual room entry and originating participant/project when
  applicable; a room entry is not represented as an unrelated event in a participant's private
  transcript. Equal relative paths in different participant workspaces remain distinct. Successful
  room-source sends record the annotation in the canonical room history before delivery; failure
  preserves the tray. R27 defines room delivery targets and completed-room behavior; this does
  not change R1–R25's ordinary agent-session contract.
- **R27** — A room-source batch can target Room, a selected agent, or New agent under
  FS-21.R30. Room delivery is shared user input between participant turns, preserving correct source
  attribution rather than privately prompting all participants. Selected-agent delivery uses the
  normal recipient availability and annotation delivery contract. New agent retains R9's meaning:
  launch a new normal agent through the existing New Agent flow and deliver the batch as its initial
  work, with the chosen normal role/project/runtime configuration. Cancelling launch preserves the
  tray. After discussion ends, selected-agent and New agent delivery remain available; Room delivery
  is unavailable and cannot silently resume the room.

- **R28 — Phone selection supports the existing agent-session sources.** On a
  chat-interface agent's phone screen, a touch-accessible **Annotate** action captures highlighted
  text within one eligible transcript event. For user and assistant text bubbles, a non-empty
  selection shows a floating pencil fixed on the right at about 45% up from the bottom of the viewport,
  with an accessible name and a 44×44px touch target. Other eligible events retain their
  whole-event action. Tapping the floating pencil captures the selection and opens the tray. The same event
  eligibility and derived event anchor as R1/R19 apply. This supersedes
  R1/R19's right-click-only entry on the phone; desktop entry is unchanged. Native text selection,
  ordinary link taps, and transcript scrolling remain usable. Existing diff-line selection keeps
  its current interaction. A selection in the phone's loaded tracked-file text captures the shown
  file path and contiguous 1-based line range under R25, without whole-file capture or a fabricated
  event sequence. A tracked Markdown preview offers Source and Rendered selection with R25's
  line-range and path-only anchors respectively. Selection text and its anchor are captured before
  moving focus to an instruction field; subsequent transcript updates, file changes, or closing the
  preview do not change them.
- **R29 — Phone sources share one reachable batch.** Transcript, diff, and file drafts
  from the same agent accumulate in its existing browser-local tray, with the same entry and text
  limits, instruction editing, removal, discard, reload survival, expiry and source-deletion rules.
  Both Chat and Files expose the pending count and a way to open that batch without losing the
  person's reading place. The phone also offers R4's optional overall instruction. The draft list
  can scroll while target selection, errors and send remain reachable with the phone keyboard open.
  Sending uses the existing current-agent, another-agent and New agent destinations, availability
  rules, source recording and prompt/mail content; no new agent/API record shape or retention is
  introduced. Acknowledged success clears the submitted batch without a confirmation notice; a draft
  captured while that send was pending stays in the tray. A rejected or failed
  send preserves all drafts and the overall instruction. Disconnection disables delivery without
  discarding drafts or sending automatically on reconnect.
- **R30 — Phone New agent has the Mac's reviewable launch step.** A phone batch's
  **New agent** destination follows R9: validate the batch and mail size before opening New agent,
  prefill the source's persona and project, and let the person review or change name, persona,
  existing project, group and the phone-supported backend/model/effort/fast choices before launch.
  This supersedes FS-20.R32's immediate default-only launch. It remains a normal chat-agent launch,
  with no terminal or worktree controls. While a launch request is pending, the launch step cannot
  be cancelled or dismissed, so one batch never starts two launches. Cancelling returns to the
  intact tray; launch failure
  preserves both batch and entered launch values. After launch, delivery failure names the created
  agent and offers retry to that same agent without another launch. Only acknowledged delivery
  clears the batch and opens the new agent's conversation.
- **R31 — Phone conversations show recorded annotation cards.** Annotation events in
  a phone conversation render the same structured target, anchor, quoted excerpt, individual
  instructions and overall instruction as Mac live/replay under R5. R23–R24's display-only
  suppression of a self-targeted machine prompt applies unchanged, including legacy blocks.
  Receiving an annotation card does not create a draft or a new selectable annotation source.

- **R33 — Desktop annotation entry.** Instruction and overall instruction fields use the
  regular application text font at the standard input size. A newly mounted draft instruction
  receives keyboard focus in agent and room trays so typing can begin immediately. Editing
  existing fields does not move focus.

- **R34 — Project-first recipients.** Desktop/phone annotation recipient lists
  default to the source agent's project, or the originating project for room annotations.
  An unchecked **Include other projects** control explicitly reveals other eligible agents,
  labelled by project. Reset the control on source change/reopening; hiding a selected outside
  recipient clears that selection. Existing eligibility, delivery and New agent behavior remain.

- **R35 — Optional source recording for assignments.** Desktop and phone
  agent-session annotation trays show a checked-by-default **Include in current agent's
  transcript** checkbox when targeting another existing agent or a newly launched agent.
  Checked preserves R5's source annotation event and normal target delivery. Unchecked delivers
  the same batch to the target without appending its annotation event or a substitute assignment
  notice to the source transcript; this supersedes R5's unconditional source-recording rule for
  this case only. Self delivery keeps its existing recording and prompt behavior and does not
  offer the checkbox. The choice belongs to the pending batch, survives reload, cancelled launch
  and delivery failure/retry, and resets to checked for a fresh batch. Successful delivery still
  clears the submitted drafts. Target mail and its retention stay
  unchanged; an omitted source event contributes no source archive-search content. Existing
  transcript events are never removed. Room-source recording is outside this change.
- **R36 — New agent terminology.** Rename the annotation destination **New task**
  to **New agent** throughout desktop, phone and room annotation assignment controls and their
  related user-facing launch/retry text. It retains the existing reviewable launch and same-agent
  retry behavior in R9/R27/R30; this is not a rename of the separate durable task capability.
- **R37 — Current-agent delivery follows ordinary chat messages.** This supersedes R6's
  idle-only refusal on desktop and phone. A live chat source accepts its own batch in any state an
  ordinary chat message is accepted: an idle source starts the prompt turn; a stopped source that
  passes the message-wake gates (FS-01.R33) is woken and then receives it; a `busy` or
  `waiting_input` source holds it as the agent's one queued follow-up (FS-03.R48–R49, replacing
  any earlier hold and withdrawable like one). While the source's turn is running and its runtime
  advertises steering, the tray also offers **Steer**, which delivers the batch into that turn under
  FS-03.R50 instead of queueing it. The source event is still appended before delivery (R5). The
  batch follows ordinary assignment admission and paused-run continuation when required, with
  accepted pending input visible through the existing conversation input display. A delivered
  annotation only clears its matching held block; steering another batch leaves the earlier hold
  visible and withdrawable. Steer reports whether it joined the running turn or started a new
  one, with feedback that survives clearing the tray on desktop and phone. The agent receives
  the same annotation block, and R23 quiets that block's prompt wherever it lands —
  after the turn ends or inside a steered turn — by pairing it with the nearest earlier self-targeted
  annotation event not yet paired. An archived source keeps R15; a stopped source the wake gates
  exclude, or a failed wake, returns a typed error and preserves the tray.

- **R38 — Jump to the annotation source.** On desktop chat and archived replay,
  and in the phone conversation, activate a sent card's quoted excerpt to reveal and
  scroll to its source in that conversation. Open collapsed turn and tool activity, and
  reveal an annotated diff inline at the saved line when needed. Use the retained quote
  to locate the passage when it matches uniquely in the source row, otherwise focus and show the row.
  File snapshots and sources outside the loaded conversation keep a plain excerpt.

- **R39 — Send annotations from the keyboard.** In a desktop chat, file reader, or Think
  Tank annotation tray, Command+Enter in an individual or overall instruction activates
  the primary action when available. Enter alone continues to insert a newline.

## 5. Acceptance criteria

Each acceptance item names its delivered verification.

- **A1** (R1–R4) — Selecting diff lines and a whole transcript event captures anchors and
  excerpts without typing a location; the tray edits, survives a reload, and clears on send:
  `ui/src/store/annotationStore.test.ts` plus chat component coverage.
- **A2** (R5–R6) — A self-targeted batch produces one prompt turn and one durable
  annotation event that renders as annotation cards identically live and after reload: focused
  fake-ACP integration check plus transcript-store replay coverage.
- **A3** (R7–R8) — Assigning to a second agent inserts reserved-sender mail that raises
  the unread badge and nudges an idle recipient; an unfittable batch is rejected `422` with the tray
  preserved: `internal/server/annotations_test.go` and existing messaging/state nudge coverage.
- **A4** (R9) — New agent opens the prefilled New Agent modal only for a valid batch and, after launch,
  the new agent's first activity is processing the delivered annotations. A failed delivery leaves
  the tray intact and retries against that same agent: `AnnotationTray.test.tsx`,
  `NewAgentModal.test.tsx` launch coverage, and the annotation delivery integration test.
- **A5** (R10) — An annotation instruction is findable through archive search on the FTS5
  build: `internal/index/indexer_test.go::TestAnnotationFlushesSearchableContent`.
- **A6** (R1–R15) — A user annotates a diff and a message, sends to self, to a second
  agent, and to a new agent, and sees structured cards and mail arrive: journey **J13** in
  `docs/features/USABILITY-REVIEW.md`.
- **A7** (R5) — A failed source-transcript append delivers no mail, and the preserved tray's
  retry delivers exactly one copy:
  `internal/server/annotations_test.go::TestAnnotationAppendFailureDeliversNoMailAndRetrySendsOnce`.
- **A8** (R16) — Deleting an agent drops its pending tray, stored trays are capped and expired on
  rehydration, and a missing-agent route can discard its retained tray only after hydration
  completes (pre-hydration, present-after-hydration, and absent-after-hydration are covered):
  `ui/src/store/annotationStore.test.ts`, `ui/src/api/sse.test.ts`, and
  `ui/src/components/chat/ChatPanel.test.tsx`.
- **A9** (R1–R2, R17) — A diff block visibly explains line-number selection and applies the pointer
  affordance while the library-shaped id regression captures the selected range:
  `ui/src/components/chat/renderers/DiffBlock.test.tsx`.
- **A10** (R3–R4, R18) — A tray with three drafts renders them in the scrollable body and keeps its
  target and Send action in a separate fixed footer: `ui/src/components/chat/AnnotationTray.test.tsx`.
  In a rendered browser, choosing Another agent with long name/persona/project options keeps
  the recipient dropdown, all three target choices, switches and Send within the tray's width.
  Verify pointer reach in docked and overlay forms, including a long composer draft with the
  file reader open at 1024 × 720 and the supported skins;
  footer controls may scroll vertically under R18 but must not widen or clip horizontally.
- **A12** (R20–R21) — With drafts pending, a wide transcript region renders the tray as a
  docked column beside the transcript and a narrow one renders the floating overlay; the collapse
  control reduces the column to its pending-count strip, expands again, and the collapsed flag
  survives a reload and is discarded with its tray, including when the tray ends by having its
  final draft removed:
  `ui/src/components/chat/AnnotationTray.test.tsx` and `ui/src/store/annotationStore.test.ts`.
- **A13** (R22) — A docked draft row renders its anchor as a heading element separate from
  its controls, alongside the excerpt and the instruction field:
  `ui/src/components/chat/AnnotationTray.test.tsx`.
- **A15** (R24) — A newly sent annotation writes `[Chuck annotations]` and the client recognizes
  that line: `internal/server/annotations_test.go` pins the emitted block to the client sentinel.
- **A14** (R23) — A self-targeted send renders the annotation card and no user message
  carrying the annotation block, identically live and after a replay, while the transcript endpoint
  still returns that prompt event: `ui/src/components/chat/TranscriptView.test.tsx` and
  `internal/server/annotations_test.go`.
- **A11** (R1, R19) — No standing **Annotate** control renders on transcript events; a right-click
  after highlighting captures the highlighted text, a right-click with no highlight captures the
  whole event, and a non-annotatable transcript keeps the browser menu:
  `ui/src/components/chat/TranscriptView.test.tsx`.
- **A16 (shipped 2026-09-30) (R2–R12, R16, R19–R23, R25)** — Source and rendered-Markdown file selections
  create path/line and path-only drafts respectively in the same tray as transcript drafts; the
  mixed batch survives reload, edits and removes normally, preserves excerpts when the file changes
  or disappears, and sends through the existing self, other-agent, and New agent paths. Its durable
  annotation card, agent block, mail, and archive replay name a file anchor rather than `Event 0`,
  while existing transcript and diff records remain byte-compatible and render unchanged. Empty or
  invalid file anchors return the structured validation error with the tray preserved. *Verify by*
  file-viewer/tray/store tests, annotation endpoint and formatter compatibility tests, transcript
  live/replay tests, and journey J13 with a mixed transcript/file batch.

- **A17** (R26) — Annotate a Think Tank message, a displayed diff selection, and a loaded
  file excerpt from participants in different projects, including identical relative paths. Reload
  with drafts pending, then exercise failed and successful delivery. Verify preserved excerpts,
  distinct source attribution, bounded drafts, failure preservation, and a canonical room annotation
  recorded before successful delivery. Ordinary agent-session annotation checks continue to pass.
  *Verified by:* room annotation integration/component tests and the FS-21.A15 rendered journey;
  A18 additionally covers target routing and completed-room cases.
- **A18** (R26–R27) — Send room-source batches to Room, a selected agent, and New agent.
  Verify that Room input is shared at a participant-turn boundary, selected-agent delivery reaches
  the chosen normal session, and New agent creates a new normal agent with the batch as its initial
  work. Cancel the new-agent flow and preserve the tray. Complete the room and repeat selected-agent
  and New agent sends while Room delivery remains unavailable. Ordinary session-source destinations
  are unchanged. *Verified by:* room annotation/launch integration tests and FS-21.A20's rendered
  three-destination journey.

- **A19 (planned)** (R28–R29) — At 360/390/430px, capture selected text and a whole eligible non-message phone
  transcript event, a diff range, and source/rendered-Markdown text in opened tracked files into one
  batch. Verify exact excerpts and event/file/line anchors, exclusion of ineligible events, continued native selection,
  link taps and scrolling, editing/removal and overall instruction, Chat/Files access with reading
  position preserved, reload survival and point-in-time capture after new events or changed files.
  In a long message, select text, then use the floating pencil
  to capture the passage without scrolling the transcript.
  Check that keyboard-open editing leaves delivery and errors reachable. *Verify by:* phone
  component/store tests and a rendered touch-input journey in all three appearances; real paired
  iPhone and Android selection/keyboard checks remain explicit device gates.
- **A20 (planned)** (R28–R31) — Send a mixed phone batch to the current idle agent, another running
  chat agent and a newly launched agent; check the same structured source cards and target
  prompt/mail as desktop, including after replay. Exercise current-agent refusal for busy/stopped
  sources, invalid recipient, validation failure, source-append failure, offline/reconnect and failed delivery after
  launch. Drafts and overall instruction survive failures, reconnect sends nothing automatically,
  and a post-launch retry targets the same launched agent. *Verify by:* phone delivery component
  tests, annotation endpoint/formatter regression tests and a fake-provider phone browser journey.
- **A21 (planned)** (R30–R31) — An invalid batch creates no agent and opens no launch dialog.
  A valid New agent opens the source-prefilled form; change persona/project/name/group/runtime,
  cancel and reopen, then exercise launch failure and delivery failure after successful launch.
  Verify preserved drafts, editable launch values after launch refusal, same-agent delivery retry,
  and navigation only after successful delivery. Render transcript, diff and both file-anchor forms
  in phone annotation cards live and after reload, including overall instructions and old/new
  self-targeted blocks, with no duplicate machine prompt. Existing Mac launch and card behavior
  remains covered. *Verify by:* shared delivery and phone launch/card component tests plus the
  rendered fake-provider phone journey.

**A22** (R32) — Discard a successful response, reload/retry the same batch and verify
one canonical annotation plus one target effect for peer mail, self, New agent and launched targets,
desktop and phone. Test payload mismatch, target refusal before effects, index repair and caller
authorization; use real handler/receipt paths rather than a mock that deduplicates only requests.

- **A23** (R33) — Desktop annotation instruction and overall instruction fields use the regular
  input font and size. Adding a draft focuses its instruction immediately, including in a
  room tray; editing an existing draft does not move focus.

- **A24** (R34) — With eligible agents in two projects, open agent/room annotation
  recipient lists: only the source project appears until Include other projects is enabled.
  Verify attribution, selection clearing and reset on reopening/source change without losing
  drafts. *Verify:* recipient tests and desktop/phone browser journeys. — `AnnotationTray.test.tsx`
  "lists the source project's recipients…" and "resets outside recipients when a fresh
  agent/room batch opens" (rendered discard-to-empty/recapture, retaining the existing batch
  on additions); desktop agent tray and phone sheet in `ui/scripts/project-scope-journey.mjs`.
  The room tray has component coverage but no separate browser-rendered receipt.

- **A25** (R35) — On desktop and phone, send to an existing recipient and a newly
  launched recipient with the checkbox checked and unchecked. Checked produces the existing
  source card live and after replay; unchecked produces neither a source annotation event nor
  a substitute source notice, while target content and delivery remain equivalent. Verify reload,
  cancelled launch, failure/retry and fresh-batch defaults, unchanged self delivery, and no
  duplicate delivery after a lost response. *Verify by:* tray/store/delivery tests, real annotation
  handler/transcript/mail assertions and a focused desktop/phone browser journey.
  `annotation_source_recording_test.go` covers real receipt/mail/transcript rollback, restart and
  replay; store/delivery/control tests cover batch lifetime and self delivery. The rendered
  `project-scope-journey.mjs` and `phone-render.mjs --annotation-check` verify controls and
  destination feedback; their assignment responses are stubbed, so persistence proof comes from
  handler tests, not browser fixtures.
- **A26** (R36) — Desktop, phone and room annotation controls offer **New agent**;
  prefilled launch, cancellation and post-launch delivery retry retain their existing behavior.
  *Verify by:* annotation control/launch component tests and the focused assignment journey.
- **A27** (R37) — Send a self-targeted batch to a stopped agent (woken, then one
  turn), a busy agent (held, sent after the turn) and a busy steerable agent with **Steer**; each
  records one source card and renders no duplicate prompt. An archived source and an unwakeable
  stopped source still refuse with the tray intact. *Verify by:* real annotation handler tests
  against the fake chat runtime and transcript-store/tray tests.
  `internal/server/annotations_self_delivery_test.go` (wake, archived/stopped-steer refusal with no
  source event, hold then send, steer); `AnnotationTray.test.tsx` "queues or steers…" and "shows a
  queued self batch…"; `TranscriptView.test.tsx` "quiets a held batch's later prompt once per card".
  The phone form shares the delivery hook; no rendered browser journey was run.

- **A28** (R38) — Activate a quote from a sent card whose source is in a
  collapsed turn. The turn opens, the source receives focus, and the conversation
  scrolls to the passage. `TranscriptView.test.tsx` and `AgentScreen.test.tsx` cover
  source resolution from retained events. A rendered Chrome fixture verified passage
  geometry, diff lines, and tool disclosure on desktop and at a phone viewport.

- **A29** (R39) — Command+Enter sends from both instruction fields in the desktop tray.
  Plain Enter and composition remain available for editing. In a Think Tank, the shortcut
  follows the room send path and preserves drafts on refusal. Covered by `AnnotationTray.test.tsx`
  and `ThinkTankPage.test.tsx`.

- **A30** (R18, R20, R29) — In a long desktop or phone annotation batch, repeated
  typing with the caret already visible keeps the panel at its reading position when
  the field height is unchanged. The per-draft and overall instruction still grow
  and shrink. Verified by `ui/scripts/annotation-scroll-render.mjs`.

## 6. Deviations & open decisions

- R37/A27 were implemented on 2026-11-02 (TS-03.R78). A queued batch shows the raw annotation
  block in the pending tail and, when withdrawn, in the composer, as any held message would.

- R35–R36/A25–A26 were implemented on 2026-10-30 by the finished
  `optional-annotation-source-recording` change (Git history).
  TS-03.R75, TS-02.R60 and TS-08.R148 define delivery, receipts and the shared batch choice.

- R28–R31 shipped 2026-10-17 (`ui/src/remote/AnnotationForm.tsx`, `remote/NewAgentForm.tsx`,
  `components/chat/annotationDelivery.ts`). A19–A21's component tests and the stubbed-API
  `phone-render.mjs --annotation-check` journey (360/390/430px, three appearances) pass; that
  journey uses programmatic selection ranges and a short viewport for the keyboard, so paired
  iPhone/Android selection and keyboard checks keep A19–A21 planned. No phone archive or Think
  Tank surface; remote file reads are not widened.

- R26–R27/A17–A18 shipped 2026-10-06 (`ui/src/features/thinktank/RoomAnnotationTray.tsx`,
  `internal/server/think_tank_annotations.go`); FS-21.R35/R39 and TS-14 govern boundary input and retained room sources.

- The numeric limits in R2, R3, and R4 are initial values and may be tuned only through a
  spec-first update.
- R20's dock threshold and the docked column's width are initial values on the same footing:
  `860px` of transcript region and `min(30%, 460px)` respectively, tunable only spec-first.
- R23 quiets the duplicate prompt but leaves the annotation card's own wording alone. On 2026-09-06
  the operator was offered, and declined, stripping the card's `Event <seq>` anchor and resolving
  its raw target agent id to a name; both remain as shipped.

## 7. Traceability

Delivered anchors: annotation endpoint in `internal/server`;
`annotation` event kind in `internal/runtime/event.go`; `runtime.FormatAnnotationBlock` used by prompt and mail delivery; tray and card components under `ui/src/components/chat/`; reserved-sender mail in
`internal/state/messages.go`; index wiring in `internal/index/indexer.go`; the docked column, its
container query, and the collapsed strip in `ui/src/styles/features/agent.css`; the collapsed flag on
the tray record in `ui/src/store/annotationStore.ts`; prompt suppression in `appendRenderedEvent`
(`ui/src/store/transcriptStore.ts`) against `annotationBlockSentinel` in `ui/src/lib/annotations.ts`.
