# Broad usability review — 2026-12-22–23

## Outcome

The operator explicitly requested a product-wide review with subagents. Four reviewers exercised
all 23 journey families, with additional coverage for current acceptance items beyond the matrix.
This is a review of experienced behavior, not a code review or release qualification.

Eight confirmed findings: three **MAJOR / Must fix** and five **MINOR / Worth fixing**. No
BLOCKER was confirmed. Edit can omit the revised user message from the live transcript, and two
Notifications save paths lose saved choices. Settings read feedback, form labels, task admission
order, runtime-choice explanation and CLI argument validation have smaller defects. All findings are live in the
[handoff](../state/HANDOFF-through-2026-12-24.md#usability-wide-20261222). Product code, specifications and
invariants were unchanged. Fix routing is **medium — Codex Sol 6.1/6.2 or Claude Opus 5.5**;
concurrent preference preservation requires at least medium complexity.

## Baseline and evidence

Reviewed `b380fa7d` on `main`, with its existing embedded assets. Real `make build` produced the
FTS5 server; additional builds produced the untagged fallback, fakeacp, and the existing dev-only
local HTTPS tailnet fixture. Chromium 153.0.8010.12 drove actual embedded desktop and phone
handlers. Fixture-injected reads/saves are explicitly identified below. Supplemental mocked
presentation scripts do not qualify backend behavior.

Each reviewer used separate temporary homes, projects, provider doubles and loopback ports under
`/private/tmp/chuck-usability-20261222`. Initial inherited executable overrides were detected during
readiness setup; those observations were discarded and subsequent standalone servers used clean
explicit environments. No real model prompt, operator-home mutation, push or live-device action
was performed. Existing untracked `dist/` and `website.zip` were preserved.

Retained evidence root:
`/Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/usability-2026-12-22/`.
Paths below are relative to this root. It contains the reviewers' reports, screenshots, JSON
receipts, reproduction scripts and logs. Credentials and temporary pairing tokens are not needed
to read the reports. Primary reports:

- [Main reviewer](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/usability-2026-12-22/main/report.md>)
- [Chat/lifecycle reviewer](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/usability-2026-12-22/chat/report.md>)
- [Settings/history/files reviewer](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/usability-2026-12-22/settings/report.md>)
- [Coordination reviewer](</Users/mcnoam/.chuck/project-resources/agentdeck-20261007t221535z/usability-2026-12-22/coordination/REPORT.md>)

## Confirmed findings

### USABILITY-EDIT-LIVE-1 — MAJOR

**J23; FS-01.A43/A45; INV §1.** On a fresh fake-backed `numbered_turns` conversation, send two
messages with 500ms between sends and after the second. Edit the latest message and choose
Save and regenerate. Three seconds later the reply has regenerated, but the replacement user
message is absent from the live transcript. The server journal contains it; reload restores it.
Expected: both the revised prompt and regenerated reply appear without a reload. Reproduced by
the chat reviewer and independently by the primary reviewer. A 700ms variant and editing an
already revised conversation passed; preserve this timing distinction. No durable content loss
was observed. Complexity medium; the fixer should establish the responsible revision/stream
boundary rather than assume a cause.

Evidence: `chat/edit-confirmation.json`, `chat/edit-live-confirmed.png`,
`chat/edit-reload-confirmed.png`, `main/confirm-first-edit.json` and matching PNGs.

### NOTIFICATIONS-LOAD-RESET-1 — MAJOR

**J9; FS-04.R10/A9; FS-02.A10; INV §§3/8.** Seed desktop notifications off and all six notification
types muted. In a fresh browser, fail only GET `/api/config` with a controlled 503. Open Settings
→ Notifications. It displays active default toggles with no read error. Click Desktop notifications
once. The actual successful PUT changes every unrelated mute flag from true to false. Expected:
a missing configuration read must not authorize writing guessed defaults over saved choices.
Repeated by the settings reviewer and independently confirmed. This is saved-preference loss,
beyond the false-empty feedback finding below. Complexity medium when repaired with the shared
notification mutation ownership. FS-04 has no explicit acceptance example for this read-failure
case; the fixer should decide whether to add one.

Evidence: `settings/notifications-repeat-receipt.json`, `settings/budget-failure-receipt.json`,
`main/confirm-notifications.json`, `main/confirm-notification-{before,after}.png`.

### NOTIFICATIONS-TOGGLE-LOSS-1 — MAJOR

**J9; FS-04.R10/A9; FS-02.A10; INV §§3/5.** With all types muted and a successful configuration read,
enable Done. Delay that successful PUT response by 700ms after the real server commits it. Before
the response arrives, enable Permission. The second real PUT restores Done to muted while enabling
Permission. The final UI and stored document retain only the second choice; neither save reports
an error. Expected: consecutive ordinary choices are both retained. Repeated by the settings
reviewer and independently confirmed. Complexity medium: concurrent writers preserving user
choices, even if the eventual code change is small.

Evidence: `settings/notifications-repeat-receipt.json`,
`settings/notifications-consecutive-toggle-loss.png`, `main/confirm-toggle-loss.json`,
`main/confirm-notification-toggle-loss.png`.

The settings subreport names this `NOTIFICATIONS-CONCURRENT-1`; it is the same finding.

### SETTINGS-READ-EMPTY-1 — MINOR

**J9; FS-04 settings surface; INV §8.** Fail only the Roles, Projects or Backends collection GET
with a controlled 503 in a fresh context. Each screen says no entries exist and offers creation,
without read-error feedback or Retry. Roles also suggests repairing a supposedly missing Default.
Expected: distinguish unavailable data from an empty collection. Confirmed independently for all
three collections. No data-loss claim is made for these forms. An explicit FS-04 read-error
acceptance example may be missing. Complexity easy at existing query/error seams.

Evidence: `settings/settings-{roles,projects,backends}-503-false-empty.png`,
`main/confirm-settings.json` and matching PNGs.

### SETTINGS-LABEL-1 — MINOR

**J9; FS-04.A1/A3 form journeys; INV §13.** Open New role or New project. Click the visible Title
label while another element has focus. The title field does not receive focus. Accessibility
inspection exposes unnamed or placeholder-named controls; rendered labels are not associated
with the title, prompt, path and select fields. Wrapping checkbox labels that work are excluded.
Expected: field names identify and activate their controls. Independently confirmed. FS-04 does
not explicitly spell out this semantic form requirement. Complexity easy using native form
associations; no redesign required.

Evidence: `settings/settings-{roles,projects}-accessibility.txt`,
`settings/settings-{roles,projects}-label-unbound.png`, `main/confirm-labels.json` and PNGs.

### TASK-READY-FIFO-1 — MINOR

**J15/J16; FS-16.R7/R21/A9; TS-10.R17; INV §8.** Set task capacity to one, occupy it, then submit
eight launch-spec tasks sequentially within one second. Release the holder. In two batches, item
4 and item 5 respectively start while item 1 remains ready. Client millisecond timestamps record
sequential submission; durable ready times share one second. Expected: admission follows the
order tasks became ready. The UI exposes the incorrect order. The main reviewer checked both
receipts and the governing promise; no internal repair mechanism is prescribed. Complexity
medium because durable admission ordering must remain coherent across restart and paging.

Evidence: `coordination/task-fifo.json`, `coordination/task-fifo-round-{1,2}.png` and `.txt`.
The coordination subreport calls this `TASK-FIFO-1`; it is the same finding.

### CLI-THINK-TANK-ARGS-1 — MINOR

**J21; FS-22.R2/R3/A5; INV §8.** Run `chuck think-tank list stray` against the isolated dashboard.
It returns rooms and exits 0, silently ignoring `stray`. Expected: a person-readable usage error
and nonzero exit. Repeated and independently confirmed with the real binary. Scope is this
observed read command; no destructive-command claim is made. Complexity easy at argument
validation.

Evidence: `coordination/cli-results.json`, `main/confirm-cli.json`.
The coordination subreport calls this `CLI-STRAY-1`; it is the same finding.

### USABILITY-SWITCH-REASON-1 — MINOR

**J7; FS-09.R63; INV §8.** In a running chat's Switch runtime dialog, choose Terminal,
then change Backend to Codex. Interface silently returns to Chat and Terminal becomes disabled
without a reason, title or accessible description. The direct API correctly refuses the target
and preserves the source. Expected: explain the support restriction beside the affected choice.
The explicit explanatory acceptance item may be missing. Complexity easy using the existing
support reason. This is distinct from an initial terminal-shim status problem, which was
withdrawn after the shim emitted the required native SessionStart hook and both directions passed.

Evidence: `chat/switch-codex-terminal-disabled.png`, `chat/switch-disabled-feedback.json`,
`chat/switch-checks.json`.

## Journey coverage

PASS below applies to the named branches, not every acceptance item in the feature. FAIL points
to a confirmed finding. Native/provider gates and remaining branches are separated below.

| Journey | Result and exercised branches |
| --- | --- |
| J1 install/paint | PASS real build/start, fresh browser shell/setup, computed styling and zero console errors. Managed installation itself SKIPPED. |
| J2 onboarding | PASS missing/sign-in/incompatible guidance, Check again, folder retention, invalid/missing folders, explicit first chat, saved defaults/completion, Escape gate, Set up later/reload. Native picker, bundle and real login SKIPPED. |
| J3 launch/chat | PASS real send/stream/replay; Mermaid streaming/source/theme/reload, inert injection; file links/dock/line/source/reload/narrow width/outside-root refusal. Expanded-pane file-link branch unexercised. |
| J4 permissions | PASS approve/deny/cancel/configured timeout, reload consistency, fake tool executes only after approval. |
| J5 grid | PASS empty/six-agent groups, title/zero meter, density/collapse/reload/restart, pointer reorder, running/stopped boundary, panes/drafts/focus, permission auto-open/eviction draft recovery; two-device groups and widths. Keyboard reorder attempt inconclusive. |
| J6 terminal | PASS real xterm backed by review-owned shell: input/output, resize, detach/reattach, Stop/Resume. Native CLI/driver qualification SKIPPED. |
| J7 lifecycle | FAIL explanatory feedback above. PASS Stop/wake/Resume/model switch, Claude↔Codex and chat↔xterm Switch, retained history and observed frozen prompt/cwd/add_dirs; unsupported target refused with source intact. |
| J8 archive/search | PASS empty archive, tagged archive/transcript search/Restore/restart and actual untagged metadata fallback; retained-source search across four appearances, 1024/1440, exact source/keyboard/back/reload/failure recovery. |
| J9 settings | FAIL findings above. PASS normal role/project/backend saves, catalog merge/create, federation link/override/provenance/reset/unlink, appearance/permission/default-persona controls, concurrency validation/save/reload/merge. |
| J10 messaging | PASS real scoped MCP deferred/waking mail, retained recipient mail, cross-agent annotation; full stopped-recipient/read-badge matrix remains partial. |
| J11 recovery | PASS agent crash, repeated Stop, server SIGKILL/disconnect/reconnect; invalid forms within owned surfaces. “Every form” is not claimed. |
| J12 durability | PASS chat/history/layout/browser drafts and tasks across crash/restart; phone pairing/layout, saved settings/backend/budget and restored stopped archive/search across restart. Unread permutations partial. |
| J13 annotate/assign | PASS whole-event and standalone diff lines, tray edit/reload, self/another/new-agent delivery and archived annotation; scoped context share/read/hide/revoke/outsider refusal with no wake/transcript effect. |
| J14 pipelines | PASS template/edit/four stages, actual scripted success/failure/revisit/completion, ordered timeline, recovery, workspace confirmation, legacy route, exact 121-run pagination, 32-stage proposal review/consent/decline/delete/reload, reduced motion. Scripted results are identified in coordination report. |
| J15 dependent work | FAIL FIFO ordering. PASS empty/create/prerequisite/result/live start/cancel/failure/re-arm/retry/delete, budget wait and restart state; one-time and recurring schedule forms/validation/edit/pause/resume/delete. Actual elapsed-time/DST/catch-up firing unexercised. |
| J16 attention/budget/worktrees | FAIL FIFO. PASS live attention, budget capacity/restart, canvas/project menus under current requirements, worktree title/branch/create/process cwd/delete/recreate feedback/dirty archive/default Keep/branch survival. |
| J17 drafts | PASS independent multiline/Unicode drafts, navigation/reload, send clearing without resurrection. |
| J18 Think Tanks | PASS empty/create/independent rooms, template load/repair, failed-turn Retry, pause acknowledgement, paused message, scripted allowance completion/closing/reload, delete with participant identities retained. Independent openings and restart during a held turn unexercised. Native agents' tool use is not qualified by scripted contributions. |
| J19 Project Files | PASS folders/search/empty/many/removed/unsupported, Markdown/CSV and sandboxed HTML, keyboard navigation; live/archive/room editing, exact saves/conflicts/reload recovery/Focus discard, saved tab order/mode/scroll. Type-filter, binary/containment and clipboard permutations partial; native Finder SKIPPED. |
| J20 phone | PASS pair/wrong/decline/approve/revoke/iPhone gate, home/project/groups/chat, permission, all supported structured-question field types/Submit/Skip, draft isolation, queue/Steer/Cancel, Stop/Resume, name/theme, restart recovery. Four appearances at 360/390/430. Real devices/tailnet/push SKIPPED. |
| J21 CLI | FAIL stray argument. PASS isolated no-dashboard refusals, owned agent/task/pipeline/room operations and confirmation guards, with exact tested commands in coordination report. |
| J22 quota | PASS actual provider-double complete/partial/null/empty/unavailable/failed/retained/Codex states, disclosure keyboard/dismissal, desktop and paired-phone widths/themes, stale/reset handling as qualified in settings report. Signed-in quota read SKIPPED. |
| J23 message actions | FAIL Edit. PASS full-source Unicode Copy/clipboard, Fork separation, five-message queue/sixth refusal/Edit/withdraw/reload/Stop recovery and cancellation delivery. Packaged real-adapter branches SKIPPED. |

Additional checks covered Follow-ups capture/generation/edit/revisit/resolve, scoped context grants,
current file editing/tabs/HTML, normal composer undo/redo/list editing/skill acceptance, and missing bookmark targets.
Exact supplemental coverage and limits remain in the owner reports.

The schedule supplement covered keyboard Pause/Resume in all four appearances at 1024/1440;
invalid project/time/duplicate/no-weekday/end-before-start submissions wrote nothing. A future
one-time task became armed, while a past start was refused. These are form/state checks, not
elapsed-time or DST scheduler qualification.

## Limits and maintenance observations

- No signed-in Claude, Codex, Antigravity or OpenCode qualification; no native sidecar cache-affinity,
  redistribution/updater, iTerm2/tmux/Finder, physical Android/iPhone, real tailnet or push receipt.
  Existing [acceptance gates](../../features/ACCEPTANCE-GATES.md) remain owed.
- Not every combinatorial state, accessibility technology, multi-tab race, long-history window,
  clock/DST case or runtime capability was exercised. Empty/first/many/restart variants were used
  where fixture support made them meaningful; read the owner reports before treating any whole
  feature as passed.
- Current requirements supersede three stale charter details: J14 now uses Setup/Review;
  zero task attention is hidden; the scoped-header worktree action was removed. No defect is
  reported against those superseded expectations. Specifications/matrix were left unchanged.
- Several existing supplemental scripts use obsolete Annotate wording, background rows, missing
  Follow-ups fixture responses, or old pinned-tab counts. Corrected real-server checks take
  precedence; blocked script branches do not become usability findings. Raw receipts retain
  harness failures with explanations in the reports.
- Composer draft checks distinguish the visible skill chip label from its stored exact invocation.
  Repeated checks with 0/100/1000ms before reload retained `/$review `; an initial comparison of
  plain textarea projection against the invocation was not a persistence oracle. No composer
  defect was promoted from that initial result.
- State-only closure: `make check-specs` and `git diff --check` passed for the review report and
  live handoff. Review-owned servers and children were stopped. No product repair or release claim belongs to this review. Next owner is `/fix`
  on the broad usability unit; prioritize the three Must fix findings and preserve the
  reproduction/evidence distinctions above.
