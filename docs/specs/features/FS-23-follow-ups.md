# FS-23 — Follow-ups

**Status:** Partial

## 1. Purpose

Park a question, concern or idea while the conversation continues. A follow-up belongs to the
project and records the originating chat. An operator can later discuss it with the source
agent, send it to another or new agent, or mark it addressed.

## 2. Behavior

- **R1** — The chat file viewer has an always reachable Follow-ups tab at the right end (FS-03.R146),
  including with no files open. The project has a Follow-ups button beside Files. Both show the
  open count, including zero. The tab lists this chat's items. The project modal lists the
  project's existing follow-ups grouped by originating agent, including stopped and archived
  origins, with project-wide items in their own **Project** group. An agent with no follow-ups
  has no group. With none at all, the modal says so and offers **New follow-up**. Both surfaces
  support capture, editing, source navigation, revisit and resolution.
- **R2** — From a message, selected passage, file selection or existing chat/file
  annotation, including one still pending in the annotation tray, choose **Follow-ups** in the right-click menu. This opens an interactive menu
  like Annotations, showing the selection, an optional instructions field and **Create follow-up**.
  Activate Create immediately or enter instructions first. Preserve the exact selection, annotation instruction if present,
  and optional new input separately from generated prose. Confirm dismissal when the instructions
  field contains unsaved input.
  Taking a copy leaves the annotation
  available for its existing workflow. Provide keyboard access. In the Follow-ups tab or project
  modal, **New follow-up** lets the operator enter a rough thought without selecting a source.
  In project view, creating inside an agent group uses that origin. Otherwise, choose a running
  chat agent in the project or **Entire project** before saving. Never guess from the last active
  chat. An Entire project item has no origin and no chat to formulate from, so the operator writes
  its title and optional description and it is saved finished, without generation or Retry.
- **R3** — Once saved, the open item and its count appear immediately in both views.
  Show the submitted material while the contextual sidecar formulates a self-contained title and
  description explaining what to revisit and why. The initial description may use discussion
  that happened between the pinned passage and generation. Subsequent chat turns do not trigger
  updates. People and agents may explicitly edit or resolve the item.
  Preserve the input on save failure. A failed generation leaves the saved item usable, with
  Retry and manual editing. Refresh, restart and retry preserve a single capture. Late results
  cannot overwrite a human or agent edit or reopen a resolved item.
- **R4** — Each item can carry zero or more individually labeled source references.
  Support adding another source from the same project to an existing item while keeping the
  original capture and originating agent. Link to the originating conversation and each specific
  passage, file range or annotation where available. If a file changes or an exact passage is
  gone, show the saved excerpt and explain the missing match. Opening a source never resumes an agent.
- **R5** — Select one or more follow-ups and choose **Revisit**. In an
  annotation-style composer, review the selected items and source links, optionally add
  instructions and choose **Source agent**, **Another agent** or **New agent**. For items
  from multiple chats, or including a project-wide item, choose a single recipient explicitly. Send to the source or another
  eligible agent using the corresponding annotation delivery behavior. For **New agent**, use
  the usual annotation launch step and deliver the selection to the newly launched agent.
  After confirmed delivery, show the recipient's name and a link to its conversation.
  Cancelling preserves the selection and instructions. Sending leaves each item's status intact.
  The recipient gets a bounded summary of each item, with clipping marked, and reads the full
  item through its follow-up tools. Before launching or delivering, Chuck refuses a selection
  that cannot fit and keeps it editable. If a send's outcome is unknown, reopening Revisit on
  those items shows the earlier recipient and state. The operator retries that same send or
  discards it; Chuck never launches a second agent or sends twice on its own.
- **R6** — People and authorized project agents can list open or resolved items, read
  the full item and its evidence, create, edit and resolve. An agent supplies its own finished
  title and description directly. Two editors cannot silently overwrite each other's changes.
  Resolved items remain in collapsed history and can be reopened. Retain items with project
  history across restart, agent stop, archive and project definition removal. Reuse of a display
  name or project slug must not grant access to another project's retained captures. The operator
  can find every retained collection without a saved ID: the Archive page and
  `chuck follow-up collections` list collections whose project definition is gone or replaced,
  each distinguished by title, creation date and ID.
- **R7** — Management stays outside chat delivery. Creating, reading, editing or
  resolving an item does not wake an agent, add transcript entries or insert items into prompts.
  Agent tools support deliberate discovery without standing instructions to generate follow-ups.
  Operator CLI access covers the same nonvisual operations under FS-22. Follow-ups have no
  assignment, deadline, schedule or priority. Annotation enrichment is outside this design.

## 3. Acceptance criteria

- **A1 (planned)** — In a desktop browser, start with no files and zero open items. Right-click
  a passage, open **Follow-ups**, and check that dismissing the menu creates nothing. Save a
  selected passage with the instructions field empty, then a file annotation using the same
  action with instructions filled in. Use **New follow-up** in the chat tab and project modal
  with no source selected. Hold generation. Check the exact inputs, counts, group identity,
  focus and continued parent chat use, then reload and finish generation.
- **A2 (planned)** — Add a second source, change the file and archive the origin. Navigate to the
  retained conversation and both references from the project view. Check the original evidence
  survives and no wake occurs. Reject a cross-project reference or unauthorized agent read.
- **A3 (planned)** — Exercise generation failure, retry, restart, overlapping edits and resolution
  during generation. Check the inputs survive, edits win, no duplicate appears, counts agree
  and resolved history can be reopened. Exercise agent creation with generation unavailable.
- **A4 (planned)** — Revisit one item with its source agent, send two items from different
  origins to another agent with instructions, and try the New agent route. Cancel its launch,
  verify the selection is retained, then launch with the generated name and verify one delivery
  and a visible recipient link in Follow-ups. Lose the response after
  launch, reload the browser and server, and reopen Revisit. Check it shows the same recipient,
  and that retrying delivers once without a second launch. Send maximum-size items with
  instructions, and check an oversized selection is refused while it stays editable. Remove and
  recreate a project with the same slug, then find and open an old follow-up from a fresh session. Check every item
  retains its status and subsequent recipient replies leave its description unchanged. Exercise
  discovery and explicit resolution from an agent after reviewing evidence of an answer.

- **A5** (R1, R2, R5) — In a project with two running chats and one stopped chat, where only
  one running chat and the stopped chat have items, the project modal shows exactly those two
  groups. Create an Entire project item with a title only, and check it appears at once in a
  **Project** group as finished, with no Retry and no formulation. Check the New follow-up
  attribution list offers each running chat and Entire project, but not the stopped chat. Revisit
  the project item and check Send stays disabled until a recipient is chosen. Source agent is
  unavailable while Another agent and New agent work.
  *Verify:* `FollowUps.test.tsx`, `TestFollowUpProjectWideCreate`.

## 4. Deviations & open decisions

The first release covers the desktop chat and project views. Phone capture and project browsing
are deferred. Promotion to work uses the annotation-style recipient and New agent flows.

## 5. Traceability

Planned implementation contract: [TS-16](../tech/TS-16-follow-ups.md).
Adjacent contracts cover chat drafts (FS-03), archive navigation (FS-05), capture
(FS-13), context references (FS-15) and contextual sidecars (FS-24).
