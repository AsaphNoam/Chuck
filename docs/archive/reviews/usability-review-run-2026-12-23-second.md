# Broad usability review — 2026-12-23, second pass

## Outcome

The operator ran `/usability-review` with no scope. The primary reviewer and three independent
subreviewers (Sonnet) found **24 issues: 5 MAJOR, 14 MINOR and 5 POLISH**. No BLOCKER was
confirmed. Four of the five MAJOR findings lose typed work or hide a required control. The fifth sorts
numbers incorrectly. The [live handoff](../../features/HANDOFF.md#usability-second-20261223) owns
the fix queue. Product code, specifications and invariants are unchanged.

## Baseline and evidence

Reviewed `2bddf09b`, exported and built outside the checkout: Vite UI, FTS5, untagged and
`sqlite_fts5 dev` binaries, and fakeacp. The desktop reader toolbar landed during the run, so
`a36d19b5` was built separately for that surface only. Headless Chromium drove the embedded UI.
Each lane had its own home, repository and port under `/private/tmp/chuck-ux-1223b`.
Replies, permissions and task results came from fixtures and qualify no provider. All review
servers were stopped.

Evidence paths are relative to [`ux-1223b`](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-1223b/>). Lane logs:
[chat](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-1223b/chat/report.md>), [coordination](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-1223b/coord/report.md>),
[settings, archive and files](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-1223b/settings/report.md>). Lane severities were reconciled here:
PARKED-REASON-1 went from MAJOR to MINOR because the state and repair actions stay correct, and
QUEUE-EDIT-LOSS-1 from MINOR to MAJOR because the superseded text is what gets sent.

## Findings

### PIPELINE-SHARED-CONFIRM-1 — MAJOR

**J14.** In Pipelines → Start run → Review, start a run while an agent is active in the same directory. In Core and Studio the required "Confirm shared workspace and start" label is near-black on a dark warning panel, so the only way forward looks like an empty bar. Boring Night is readable. Give the button the panel's foreground in every appearance.

Reproduced by the primary reviewer. Evidence: `main/v-shared.png`, `coord/p9-run.png`, `coord/t25-warning-studio.png`.

### PIPELINE-EDITOR-LOSS-1 — MAJOR

**J14.** Type a new template's name and stage instructions, open Tasks, then press Back. The fields are empty, with no warning. Leaving a saved template through All templates also discards edits. Preserve the draft or ask before leaving. FS-14 has no explicit navigation-loss item; add one with the repair.

Reproduced by the primary reviewer. Evidence: `main/vpipe.mjs`, `coord/p3-nav-away.png`, `coord/scripts/p6.mjs`.

### SETTINGS-DRAFT-LOSS-1 — MAJOR

**J9.** Change the Tasks limit or a backend name or environment row, open another Settings section and return. The edit is gone with no warning. Preserve drafts across sections or ask before leaving. FS-04 protects unrelated drafts within Add backend only; the section-change requirement is missing.

Reproduced by the primary reviewer. Evidence: `main/vset.mjs`, `settings/loss-before-1.png`, `settings/loss-after-1.png`.

### QUEUE-EDIT-LOSS-1 — MAJOR

**J17/J23, FS-03.R36/R135.** While an agent is busy, choose Edit on a queued message, change it, then leave the chat and return, or reload. The correction is gone and the original text stays queued for delivery. The composer draft beside it survives. Keep the unsaved queue edit recoverable in the same way.

Reproduced by the primary reviewer. Evidence: `main/v-edit.png`, `main/v-edit-back.png`, `main/vchat.mjs`, `chat/e.mjs`.

### CSV-HEADER-SORT-1 — MAJOR

**J19, FS-03.R120/A95.** Open a CSV with a header row and sort a numeric column. The values 10, 9, 100, 2 sort as 10, 100, 2, 9, and the header row sorts among the data. The same file without a header sorts correctly. R120 requires numeric sorting and also shows the first row as data, so the repair must settle how a header row is treated.

Reproduced by the primary reviewer. Evidence: `main/vcsv.mjs`, `main/v-csv-amounts.csv.png`, `settings/csv-amounts.png`.

### PARKED-REASON-1 — MINOR

**J15, FS-16.R8/R44.** Let a prerequisite park its dependent, then re-arm the prerequisite. The dependent now says "Draft notes ended Running" or "ended Ready to start". Show the recorded cause; the text follows the prerequisite's current state.

Reproduced by the primary reviewer. Evidence: `main/v-parked.png`, `coord/r6-stale-reason.png`.

### STOP-FINISHED-TOAST-1 — MINOR

**J7, FS-02.R22/R23.** Stop or archive an agent, busy or idle. A green toast says it "finished", with stale text such as "thinking". A person who abandoned work is told it completed. Describe the stop, or raise no completion toast for it.

Reproduced by the primary reviewer. Evidence: `main/stop-busy.png`, `main/archive-busy.png`, `main/stop2.mjs`.

### TOAST-COVERS-SEND-1 — MINOR

**J3/J4, FS-02.R23.** Stay in a chat while its agent asks permission. For about six seconds the toast covers Send and Cancel at 1024×720, 1280×720 and 1440×900, and a click there activates the notification. Keep toasts clear of composer actions.

Reproduced by the primary reviewer. Evidence: `main/v-toast-1280.png`, `main/vtoast.mjs`, `chat/j1.png`.

### TOAST-LONG-NAME-1 — MINOR

**J15, FS-02.R23.** Raise a toast for an agent whose name holds a long unbroken identifier. The title runs past the card and the close control sits on top of it. Wrap the name inside the card.

Reproduced by the lane reviewer; the primary reviewer checked retained evidence only. Evidence: `coord/t23-toast-1024.png`, `coord/t20-toast.png`.

### RECOVERY-ORDER-1 — MINOR

**J23, FS-03.R133/R134.** Queue steps A, B and C, then stop the agent. The undelivered cards read C, B, A, although the live queue read A, B, C. Resending from the top reverses the work. R134 does not state an order; list them oldest first.

Reproduced by the primary reviewer. Evidence: `main/v-stopped.png`, `chat/Rec1-stop.png`, `chat/i.mjs`.

### FOLLOWUP-CAPTURE-LOSS-1 — MINOR

**J13, FS-23.** Right-click a reply, choose Follow-ups and type Instructions, then click outside or press Escape. Reopening shows an empty field. Revisit cancellation preserves its text (R5); capture cancellation is unspecified. Keep the text or ask first.

Reproduced by the primary reviewer. Evidence: `main/vfollow.mjs`, `main/v-follow.png`, `chat/w1.png`.

### CARD-PREVIEW-SPACE-1 — MINOR

**J5, FS-02.R5, INV §2.** Watch a dashboard card while a reply streams. "Sure, I'll do that." appears as "Sure,I'lldo that." and stays that way after the turn. The preview trims each accumulated part before adding the next, so whitespace at the end of a chunk is lost (`ui/src/store/transcriptStore.ts`, `updatePreview`). Trim for display only.

Reproduced by the primary reviewer. Evidence: `main/project-busy-1280.png`, `main/preview.mjs`.

### DIALOG-FOCUS-1 — MINOR

**J5/J9/J18.** Open New agent, Think Tank, a card's Rename, Move to group or Switch runtime, or the New role, New project and Add backend forms, then press Escape. Focus falls to the page and the next Tab starts at the logo. Files and Follow-ups return correctly. Choosing Edit on a queued message or in the file reader also drops focus. FS-12 states focus return only for Files and Commands; extend it.

Reproduced by the primary reviewer. Evidence: `main/focus.mjs`, `main/focus2.mjs`, `settings/dd.mjs`.

### PHONE-BACK-1 — MINOR

**J20, FS-20.R56.** On a paired Android-size phone, open a cited file and use system Back. Chuck leaves the conversation for the project instead of closing the reader. System Back with New agent open leaves the project as well. The on-screen Back works. R56 does not mention system Back; add it. Physical device behavior is unverified.

Reproduced by the primary reviewer. Evidence: `main/ph4.mjs`, `main/pbdialog.mjs`, `main/ph-back-system.png`.

### WORKSPACES-WIDE-1 — MINOR

**J14.** With a project title of about 55 characters, open Pipelines → Workspaces. The Project selector runs past the right edge and the page scrolls sideways at 1280 and 1440px. Tasks, Runs and Archive stay in bounds. Bound the selector.

Reproduced by the primary reviewer. Evidence: `main/v-ws-long-1280.png`, `main/vws.mjs`.

### WORKSPACES-PROJECT-CHECKOUT-1 — MINOR

**J14, FS-14.R96.** Run a pipeline in the project checkout and open Workspaces. The page says it lists checkouts that runs created and keeps "until you remove them", but includes the person's own repository once per run. List run-owned checkouts only, or label these rows correctly.

Reproduced by the primary reviewer. Evidence: `main/v-ws-long-1280.png`, `coord/t29-workspaces.png`.

### ARCHIVE-PAGING-1 — MINOR

**J8, FS-05.A19.** With more than 50 archived agents in one project, choose Load more agents, open a later one and go back. The list returns to the first 50 at the top and the opened agent is missing. A19 restores the query only; restore the loaded rows and position too.

Reproduced by the lane reviewer; the primary reviewer checked retained evidence only. Evidence: `settings/paging-before-1.png`, `settings/paging-after-1.png`, `settings/xx.mjs`.

### CLI-READABLE-1 — MINOR

**J21, FS-22.R2.** `chuck think-tank list`, `task list`, `task show` and `follow-up list` print raw JSON without `--json`. `chuck agent list` omits the state that identifies busy and stopped agents. R2 requires concise readable output with the resulting state for new commands; confirm which defaults are legacy before changing them.

The primary reviewer confirmed part of it (Think Tank list, Agent list and the help text); the rest is lane evidence. Evidence: `coord/report.md`.

### CLI-RESULT-OUTCOME-1 — MINOR

**J21, FS-22.R3.** `chuck task result --help` offers `cancelled`, but the server refuses it with "outcome must be success, failure, or blocked". Remove it from the help.

The primary reviewer confirmed part of it (Think Tank list, Agent list and the help text); the rest is lane evidence. Evidence: `coord/report.md`.

### CODE-PADDING-1 — POLISH

**J3.** Read a reply with a code block. The code starts flush against the dark block's rounded edge, with no padding on any side, in full chat, dashboard panes and the phone.

Reproduced by the primary reviewer. Evidence: `main/code-1280.png`, `main/ph-pre.png`, `main/code.mjs`.

### ANNOTATE-FOCUS-1 — POLISH

**J13, FS-13.R18.** At 1280×720, choose Annotate whole event on a long reply. The focused Instruction field opens mostly below the visible tray.

Reproduced by the primary reviewer. Evidence: `main/annot-1.png`, `chat/Ann1-typed.png`.

### ROOM-STALE-ERROR-1 — POLISH

**J18, FS-21.** In Think Tank setup, submit without a title or participants, then correct them. Both errors remain until the next submit.

Reproduced by the lane reviewer; the primary reviewer checked retained evidence only. Evidence: `coord/t26-stale-alert.png`.

### ONBOARD-ACTIONS-1 — POLISH

**J1/J2, FS-04.** On first run, Check again and Add Antigravity appear as small centered text in a left-aligned form and do not read as buttons.

Observed by the primary reviewer. Evidence: `main/onboard-1.png`.

### ERROR-PREFIX-1 — POLISH

**J14/J15/J21.** A bad schedule time shows "state: invalid schedule rule: invalid recurrence rule: time…". `chuck pipeline run start` in a busy directory fails without naming `--ack-shared-workspace`. Show the plain cause and the repair.

Reproduced by the lane reviewer; the primary reviewer checked retained evidence only. Evidence: `coord/report.md`.

## Journey results

PASS covers only the branches named.

| Journey | Result |
| --- | --- |
| J1 first open | PASS isolated start, styled setup, no page errors. FAIL ONBOARD-ACTIONS-1. Managed installation SKIPPED. |
| J2 first chat | PASS signed-out guidance, bad then valid folder, launch. Missing CLI and setup deferral not repeated. |
| J3 conversation | PASS long replies, diagram, tools, subagents, scroll position during new output, file citation, attachments. FAIL CODE-PADDING-1, TOAST-COVERS-SEND-1. |
| J4 decisions | PASS approve and answer from cards while typing elsewhere, reload and two tabs. Timeout and denial not repeated by the primary reviewer. |
| J5 dashboard | PASS groups, pointer reorder and reload, pane draft through collapse, search, menus. FAIL CARD-PREVIEW-SPACE-1, DIALOG-FOCUS-1. |
| J6 terminal | PASS typing, resize and reload with a shell shim. Native drivers SKIPPED. |
| J7 lifecycle | PASS stop, crash, rename, group move, Claude to Codex switch. FAIL STOP-FINISHED-TOAST-1. |
| J8 archive | PASS 69 agents, special characters, restore, untagged fallback. FAIL ARCHIVE-PAGING-1. Resume from Archive not covered. |
| J9 settings | PASS validation, masking, forced deletion, unrelated values on save, four appearances. FAIL SETTINGS-DRAFT-LOSS-1. Provider connections and two-tab edits not covered. |
| J10 messaging | PASS mail delivery. Unread badge, context sharing and revocation not covered. |
| J11 recovery | PASS killed server, reconnecting state, blocked send, crashed agent. |
| J12 restart | PASS chat draft, undelivered and uncertain sends, tasks, room turn and pipeline. |
| J13 feedback | PASS annotation to another agent with a receipt, tray persistence, follow-up creation. FAIL FOLLOWUP-CAPTURE-LOSS-1, ANNOTATE-FOCUS-1. Revisit and resolve not covered. |
| J14 pipelines | PASS template save, start, approval, stop, proposals. FAIL five findings above. Repair visits and run deletion not covered. |
| J15 tasks | PASS dependencies, capacity, cancel, interrupted Retry, schedules and signals. FAIL PARKED-REASON-1, TOAST-LONG-NAME-1. Clock-driven firing not covered. |
| J16 projects | PASS worktree creation, branch errors, dirty warning, project archive. Changing capacity under load not covered. |
| J17 drafts | PASS composer drafts across navigation, tabs and restart. FAIL QUEUE-EDIT-LOSS-1. |
| J18 Think Tanks | PASS create, message, retry, contribution, end, delete. FAIL ROOM-STALE-ERROR-1. Pause and concurrent rooms not covered. |
| J19 files | PASS previews, filters, removed files, external conflict; compact toolbar, Focus file and automatic refresh at `a36d19b5`. FAIL CSV-HEADER-SORT-1. |
| J20 phone | PASS mistyped then valid code, approval, attention list, question, permission, queue, Manage, empty project. FAIL PHONE-BACK-1. Reconnect with a live phone draft and revocation not covered. Physical devices and tailnet SKIPPED. |
| J21 CLI | PASS usage errors, `--yes` guards and common commands. FAIL two findings above. |
| J22 quota | PASS unavailable state only. |
| J23 messages | PASS five-message queue, withdraw, cancel, edit last message, fork confirmation. FAIL RECOVERY-ORDER-1. Steer SKIPPED (fixture offers none). |

## Observations not filed

- A card's preview line disappears after reload until a later status update. FS-02.R5 permits it.
- A pairing code typed with a space loses its last character and is refused. The same code then
  works, though the message says to show a new one.
- Backends and Tasks saves give no confirmation beyond the button label.
- Deleting the default role leaves its id in `default_role` (FS-04.R11). One run then preselected
  another persona. This was not isolated and needs `/investigate-bug` before it becomes a finding.
- A 157-character backend name pushes Launch out of the New agent dialog. The input is unrealistic.
- The composer is not focused after launching a new agent.
