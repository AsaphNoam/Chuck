# Chuck usability review, 29 December 2026

Four reviewers exercised all 23 journeys. We confirmed **four MINOR findings** and no
BLOCKER, MAJOR or POLISH findings. The [handoff](../../features/HANDOFF.md#usability-20261229)
owns the repair unit. No product changes were made.

## Setup

Headless Chromium ran against isolated loopback homes and ports on macOS. We used the
checkout's embedded UI and a working-tree FTS5 build during the quota extraction at
`c5a6fae5`. The first build encountered a missing quota helper during concurrent edits.
The retry passed. Stable server fixtures used an isolated export of `c5a6fae5` with the
same embedded assets. UI source was unchanged through `75c66382`. An untagged build
covered fallback search. This was a usability pass, not release verification.

[Local evidence directory](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-dec29/>) contains the screenshots and logs
named below. Chat and team lanes used the stress fixture with fake ACP. Phone and
quota used the group browser fixture with a test identity and TLS. No live provider
turns were submitted. The primary reviewer checked the reported screenshots and
responses against the applicable requirements.

## Worth fixing

### EDIT-VIEW-1 · J23 · MINOR

In Core at 1024×690 and 1024×720, send three short turns to a rewind-capable agent
and leave a draft in the ordinary composer. Scroll up about 160 px from the bottom
so the last user message sits near the transcript edge. Select its pencil and type.
The inline field receives focus, but both **Save and regenerate** and **Cancel** sit
below the clip edge. The only visible send action belongs to the separate draft.
Clicking it sent that draft and made the pending edit stale. Scrolling the transcript
first recovers both actions. Reproduced three times.

FS-01.R61/R63/A45 and INV §13. Bring the edit explanation and actions into view
with the field while preserving the separate draft. Check both heights with and
without a draft. [Before](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-dec29/chat/original690.png>) ·
[Editing](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-dec29/chat/clipped690.png>) ·
[After sending the separate draft](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-dec29/chat/stale.png>).

### DASH-PANE-1 · J5 · MINOR

Use three columns with five chat cards in Core at 1280×760 or 1024×690.
Expand South and West in row one and Spare in row two. From West press
Ctrl+Alt+Down, type in Spare and press Ctrl+Alt+Up. Focus and typed text go
to the correct panes, but scrolling hides the focused agent's name and status.
The visible names belong to other cards. Verifying the recipient takes another scroll.
No misdelivery observed.

FS-02.R50/A33 and INV §13 cover focus and scrolling. Add a visible recipient check
when a whole pane cannot fit. [Start](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-dec29/dash/across-start.png>) ·
[Down](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-dec29/dash/across-end.png>) · [Up](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-dec29/dash/across-back.png>).

### CONTEXT-RECEIPT-1 · J10 · MINOR

Send a normal prompt and share the current turn with another agent via
`share_context`. Read it as that recipient with `read_context_link`. Both senders
produced an unknown-event warning for `prompt_written` between the user text
and reply, despite a complete read. Sharing the latest completed turn did too.
The warning suggests the recipient is missing evidence.

FS-15.A5 requires known events to be rendered or deliberately skipped. Classify
this delivery receipt as metadata and verify a genuinely unknown event still gets
a marker. [Two current turns](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-dec29/teams/context.json>) ·
[Completed turn](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-dec29/teams/completed.json>).

### PIPELINE-CANCEL-STATUS-1 · J14 · MINOR

In Core at 1024×768, occupy the only task slot, save a one-stage manual template,
start a run in the project checkout and confirm **Stop run** while queued. The
run says **CANCELLED** but the standing owner still says **Starting / unknown**
after two reloads. A green toast says the run completed with “cancelled” underneath.
Stopping an active run reproduced the toast. The correct badge and detail text
allow recovery, but the operator has to reconcile contradictory outcomes.

FS-14.R29/R65 and INV §8. Reserve completion notifications for success and failure.
Show that no owner started when a queued run was cancelled, preserving historical
identity when one did. [Stop](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-dec29/teams/stopped-again.png>) ·
[Reload](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/ux-dec29/teams/stopped-reload2.png>).

## Journey record

PASS and FAIL refer to the specific branches observed. Unless marked CLI, API or
script, observations were made in Chromium. Evidence paths are relative to the
local directory above. SKIPPED throughout were live provider execution and login,
packaged installation, native terminals, physical phones, push, tailnet and IME.

| Journey | Observed | Limits |
|---|---|---|
| J1 | PASS fresh home, loopback startup, styled shell with computed Instrument Sans and no initial console errors (`start.png`). | SKIPPED installer. |
| J2 | PASS missing Claude guidance, installed Codex readiness, typed folder, Advanced, Set up later and empty Projects. | SKIPPED provider-backed first chat and native folder selection result. |
| J3 | PASS launch, streamed diagram, tool disclosure and replay (`chat/diagram.png`, `chat/replay.png`). | SKIPPED browser attachments and citations. |
| J4 | PASS repeated approve, deny and cancel with persisted permission results and replay (`chat/decisions.png`). | SKIPPED deadline and structured questions. |
| J5 | FAIL DASH-PANE-1. PASS running order, invalid drop, persistent reorder, pane limit and evicted draft recovery (`dash/drag.png`). | SKIPPED permission auto-open. |
| J6 | PASS xterm local echo, resize from 19×102 to 30×133, retained output and partial input through Transcript and back (`dash/reattach.png`). | SKIPPED driver switch. |
| J7 | PASS API stop, stopped model and draft visible, Enter woke same agent with history (`chat/stopped.png`). | SKIPPED process arguments and switch. |
| J8 | PASS empty Archive, FTS5 transcript hit, project search and resume, 53 archived agents, query and page two scroll restored. Untagged search explained metadata scope and excluded transcript (`dash/back.png`, `dash/plain.png`). | SKIPPED return from file. |
| J9 | PASS invalid role corrected with prompt intact, pending directory refused then corrected, project saved. Claude edit survived Codex refresh and reload after save. Boring Night persisted (`bad-role.png`, `role-success.png`, `night.png`). | SKIPPED federation binding and stale simultaneous edits. |
| J10 | FAIL CONTEXT-RECEIPT-1. PASS deferred and waking mail, revoked context refused (`teams/mail.png`). | SKIPPED unread counts across restart. |
| J11 | PASS fake provider exit with recovery instructions, connection loss, branch collision and retry (`dash/disconnect.png`, `collision.png`). | SKIPPED hard crash during a write. |
| J12 | PASS graceful restart retained stopped sessions, four panes, two drafts and transcript through reload (`dash/after.png`). | SKIPPED interrupted mailbox and in-flight work. |
| J13 | PASS whole-event annotation, retained instruction on reload, self delivery and resulting turn, empty Follow-ups (`chat/annot.png`). | SKIPPED archived selections, diff, other recipients and sidecars. |
| J14 | FAIL PIPELINE-CANCEL-STATUS-1. PASS manual template, project checkout warning and start (`teams/review.png`). | SKIPPED Chucky proposals, approvals and repair. |
| J15 | PASS dependency failure, parked state, weekly schedule and pause/resume (`teams/parked.png`, `teams/schedule-created.png`). | SKIPPED scheduled firing and retry. |
| J16 | PASS attention routing, capacity wait and admission, branch collision then successful fork, dirty checkout warning and default keep preserved draft on disk (`teams/admitted.png`, `petal.png`, `archive-confirm.png`). | SKIPPED missing checkout recreation and deletion. |
| J17 | PASS Alpha and Bravo restored separate drafts. Only accepted text cleared (`chat/draft.png`). | SKIPPED failed asynchronous send. |
| J18 | PASS mixed roster, independent openings, pause, mentions, limits, judge and archive. | SKIPPED restart and deletion. See script limits below. |
| J19 | PASS empty root, Refresh, duplicate paths, mixed-case search and type filter, focused row restored, removed-file recovery, link unavailable, sandboxed HTML, CSV table and exact copied path (`removed.png`, `return.png`, `html.png`, `csv.png`). | SKIPPED Finder reveal and unreadable subtree. |
| J20 | PASS authenticated 375×667 emulation, project to new agent, send, reload and API revocation returned open phone to pairing (`sent.png`, `revoked.png`). | SKIPPED initial approval, offline writes and phone decisions. |
| J21 | PASS CLI no dashboard exit 3, invalid send and unconfirmed delete exit 2, missing target exit 1, status and lists. Built-client real-server test passed including tasks, attachments, queue, archive and pipelines (`cli.log`, `operator.log`). | SKIPPED live provider changes. |
| J22 | PASS unavailable allowance, unknown reset, next check and six checks left. Cancelling on phone updated desktop and survived reload (`quota-phone.png`, `quota-desktop.png`, `reconnected.png`). | SKIPPED timed reset and live allowance. |
| J23 | FAIL EDIT-VIEW-1. PASS repeated rewind Edit with draft preserved, Fork availability, withdrawal with newer text, Steer and cancellation (`chat/revised.png`, `chat/steer.png`). | SKIPPED executing Fork. |

### Script limits

- FAIL `quota-journey.mjs` expected an unscheduled unknown reset. The first fixtures
  omitted fake ACP capability advertisement. With `FAKEACP_CAPS=1`, the server
  scheduled a check with no reset timestamp (`quota3/receipt.json`). FS-01.A33
  distinguishes next check from reset. The manual J22 pass verified both displays.
- BLOCKED phone launch script at the annotation selector after the 360 px launch
  form checks. Ordinary authenticated phone launch and send were tested separately.
- FAIL room script scroll movement and exact composer geometry checks
  (`teams/room/report.json`). Controls remained anchored with content at the bottom,
  and the ended room scrolled. No additional user-visible failure confirmed.

Review-owned servers and browsers were stopped. Local evidence remains outside Git.
