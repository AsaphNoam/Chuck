# Chuck — Implementation handoff

Settled history through v0.23.0 preparation is archived in
[HANDOFF-through-2026-11-08](../archive/state/HANDOFF-through-2026-11-08.md).
Settled review units in the v0.24.0 range are archived in
[HANDOFF-through-2026-11-16](../archive/state/HANDOFF-through-2026-11-16.md).
What v0.25.0 settled is archived in
[HANDOFF-through-2026-11-22](../archive/state/HANDOFF-through-2026-11-22.md).
What v0.26.0 settled is archived in
[HANDOFF-through-2026-11-26](../archive/state/HANDOFF-through-2026-11-26.md).
What v0.27.0 settled is archived in
[HANDOFF-through-2026-11-28](../archive/state/HANDOFF-through-2026-11-28.md).
Use [AGENT-WORKFLOW.md](AGENT-WORKFLOW.md) for role rules; archives are not live queues.

## Current position

- **Release:** [v0.27.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.27.0) published
  on 2026-11-28 at `da1c4640` ([notes](../archive/state/RELEASE-v0.27.0-notes.md)).
  [Release CI](https://github.com/AsaphNoam/Chuck/actions/runs/46193808761) passed; the
  downloaded archive's size and SHA-256 match the manifest, and the installer is attached.
  **Mobile conversation recency**, shipped before review by operator authorization, has since
  been reviewed (`b65d30f0`) and fixed (`49cb87d1`).
- **Architecture:** the [post-v0.26.0 receipt](../archive/reviews/architecture/v0.26.0-next.json)
  passed the v0.27.0 gate. The next review records `v0.27.0-next.json`.
- **Verification:** Native, provider and device gates in
  [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md) remain owed.
- **Gemini CLI research (2026-11-29):** General onboarding deferred. The
  [ACP wait-list](../ideas.md#acp-wait-list) records the v0.71.1 protocol checks, launch and
  resume gaps, and when to revisit Gemini CLI.
- **Installed runtime:** managed current is v0.27.0 (previous v0.26.0), installed 2026-11-29.
  The active dashboard runs the managed v0.27.0 `libexec/chuck` with its packaged Claude and
  Codex adapters (checked 2026-12-02). The earlier “This adapter version cannot read
  subscription quota.” report came from a source-runtime dashboard using PATH adapters, the
  expected TS-04.R109 fallback. The credentialed quota-read gate remains owed.
- **Checks:** unset CHUCK_RUNTIME_ROOT; use GOFLAGS=-p=1 and a writable isolated GOCACHE.
  Full Go suites need loopback-capable execution.
- **Public docs:** the README was rewritten for newcomers with screenshots and a tour video
  captured from the scripted demo fixture. Reference material moved to `docs/configuration.md`,
  `docs/development.md` and `docs/operator-cli.md`. The AgentDeck cutover guide and compatibility
  shims were retired 2026-11-22 (FS-10.R25, FS-13.R24, TS-08.R58).

## Active change

None. **Answer agent questions** awaits repair (Review findings). Open follow-ups from TS-04.R118:
record the model that a model-category `config_option_update` reports after Claude's
refusal-fallback offer, and verify the Codex `default_mode_request_user_input` precondition
(TS-04 §5 deviation). The credentialed run is in ACCEPTANCE-GATES.md.

## Decisions needing input

None.

## Resolved decisions

- Keep the current HTTP error envelopes and provider model-ID ownership. Revisit each
  compatibility contract when there is a concrete caller need and a migration plan.
- Keep **Open agent** hidden after a failed launch or resume. Explain the pause and offer
  **Retry stage**, consistent with restart recovery.
- Treat an unechoed model or effort request as **Unconfirmed** where confirmation evidence is
  available. The current launch path discards that distinction before the UI sees it, so the
  display change is deferred. The operator approved using existing evidence only.

## Design consistency notes

- Desktop and phone share compact, menu, reading/form, and input text sizes (TS-08.R11).
  Annotation labels and prose use the reading family, source references retain mono, and the
  shared pointer menu styles load in both entries.

- Next presentation review: decide whether crisp asymmetric technical-surface radii are deliberate
  under FS-12.R52.
- When direct-action work resumes, align TS-01.R25/TS-03.R32 with TS-04.R40 and scope FS-17
  section 6's opening sentence to the planned boundary.
- Injected-steer lifetime edge case needs `/investigate-bug` before `/fix`.
- The shared dialog entrance (`ad-dialog-enter`, `ui/src/styles/components/primitives.css`) ignores
  `prefers-reduced-motion` in every dialog, including Project Files.
- The phone agent header still repeats the model as text under the name now that the model
  switch shows it above the composer.

## Review queue

- **Agent Files in the viewer; quieter headers** (2026-12-02) — FS-05.R54/A33, FS-02.R84/A65,
  FS-12.R73/A43. The desktop agent page drops the Transcript/Files bar (kept only for Think Tank or
  Terminal); a **Files** button beside the context meter opens the reader on a pinned, unsortable
  **Files** tab ahead of file tabs (`FileTabsReader` `listTab`/`renderList`). A zero task-attention
  count and a healthy connection indicator render nothing. Spec lint, all 1,505 UI tests (two
  workers), UI build and diff checks pass. Stubbed-API screenshots and harness are in shared
  resources `header-files-2026-12-01/` (`after-*.png`). Open: the project-page header layout awaits
  the operator's pick among `project-q1..q3.png` (New agent and Files most prominent).

- **Weekly-only quota disclosure** (2026-12-02) — FS-09.R80/A49 amended: the desktop
  Subscription quota disclosure omits the 5-hour row when the provider reports no 5-hour
  percentage, and omits an unknown 5-hour reset line; Weekly keeps its Unknown text. The phone
  HP bar already fell back to Weekly. Checks: `make check-specs`, `npm test` (137 files, 1502
  tests), `npm run build`, `git diff --check`; matrix-route screenshot only, the live
  credentialed weekly-only read is unverified.

## Investigations awaiting evidence

### MAC-MEMORY-1 — two resets during Ungrouped verification (2026-11-29)

**Confirmed:** macOS Jetsam snapshots at 22:37:43/22:39:41 show compressor-space exhaustion,
with Node as the largest process; two button-reset records appear at 22:41:57/22:50:26.
Agent `a_1ede5d` repeatedly overlapped full UI tests with `make embed`/`npm ci`, producing
missing-package and worker-exit errors, then retried heavy verification. **Probable:** this
verification load contributed alongside existing Chrome memory use. **Undetermined:** largest
Node PID ownership, implicated Chrome tabs, and the second reset's precise memory state.
No retained argv/PPID or second memory snapshot establishes a product-runtime leak.

Evidence and analysis: shared project resources
`memory-incident-2026-11-29/REPORT.md`, original Jetsam/reset reports and bounded logs.
No browser/test reproduction attempted, no product/spec edits. Next verification owner must
serialize install/build/tests, confirm prior workers exited, and capture process ownership and
memory under a capped test run. **Worth fixing:** verification resource budgeting and the
test/install race; no numeric UI-worker memory budget is specified today (TS-06.R4/R5,
INV §4/§16). **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

### MIDTURN-SEND — regular message appeared delivered without a pending tail (2026-11-24)

The ANNOTATION-QUEUE report also described a regular mid-turn message appearing as a notification
and then an ordinary transcript row without Withdraw. No affected agent, time, clicked action,
notification wording or installed version was supplied. Fresh Send still queues behind an active
turn; explicit Steer and Send received after turn completion deliver immediately. Cause remains
undetermined, with no established code defect. Correlate the incident before selecting a fix;
the separately reproduced annotation queue-display defect is closed.

### TAB-BLANK — Chrome shows only the theme background on tab return (2026-11-17)

Cause undetermined; native Chrome painting is unverified. Its findings were fixed: desktop browser
failures and a lost shell on foreground return now log `browser diagnostic` records
(TS-03.R92), and settled Markdown is no longer re-parsed on each streamed update (jsdom, 900
messages: ~300 ms to ~8 ms per update). The synthetic Chrome long-task fixture was not rerun;
the event projection and row render still run over the whole history per delta. Next evidence
from the next incident: those `dashboard.log` records for the time, plus a screenshot taken before
clicking. No records with the shell present points to a paint problem; the CSS comparison of
`ui/src/styles/base.css:16–26` is then the next step.

### EFFORT-BUDGET — worker infers a work budget from its own configuration (2026-11-05)

**Report (verbatim):** “agents in a pipeline read the implementation manifest, saw their reasoning
was set to low, and decided to self limit on an imaginary budget, which made them fail the task
because 'the budget ran out'”. No run/agent identity, timestamp, manifest path, version or logs
were supplied. Investigated source at `47268443` on macOS and read-only local Chuck state and
recorded conversations. No matching incident was identified; the report's “implementation
manifest” must not be assumed to mean Chuck's runtime `ExecutionManifest`.
**Clarification (verbatim):** “The worker one the one that saw its own config and made up it's
own additional budget”. The reported initial failure is the worker's self-imposed constraint;
coordinator acceptance and subsequent recovery exhaustion have not been established.

**Expected behavior / classification:** FS-14.R97–R99 authorizes the work needed to meet the goal,
requires the owner to evaluate failed/blocked child evidence, and reserves human attention for
a real unavailable decision, permission, checkpoint or exhausted operation. FS-18.R15/R21 and
TS-11.R24 define runtime facts and requested-delivery metadata; TS-09.R68 explicitly leaves
semantic completion judgment with the owner. Low effort does not change those obligations.
The reported premature stop would violate that completion contract. **Diagnosis: undetermined.**
The absence of an explicit warning against this particular inference does not establish a prompt
defect or justify adding standing context. The earlier probable guidance finding, mandatory fix
classification and model recommendation are withdrawn. No code defect, specification gap or
missing diagnostic at the actual failure point has been demonstrated from the available evidence.

**Evidence and limits:** no effort-to-work-budget conversion was found in the inspected source.
Actual recovery is `pipeline.recovery.used/limit`, default three
(`internal/state/pipeline_decisions.go:27,229–244`), charged on repeat/backward/recovery
transitions (`internal/pipeline/decisions.go:67–87`), independently of effort or report prose.
`internal/state/pipeline_tasks.go:317–388` validates report authority/structure, as specified;
acceptance does not certify the truth of a claimed blocker. The existing
`TestRecoveryExhaustionPausesAndResumeRenewsTheAllowance` and
`TestQuestionPausesAndTheAnswerContinuesTheRun` pass (focused `go test ./internal/pipeline`,
2026-11-05). They verify genuine recovery/pause mechanics, not the reported model behavior.
No behavioral reproduction or skipped regression is claimed. Next evidence needed is the affected
worker's exact assignment, config/manifest tool result, and recorded explanation/report of the
stop. Inspect those before choosing a remedy; determine whether an instruction, misleading
metadata presentation, actual provider limit, or unsupported model inference supplied the alleged
budget. Any proposed change needs a bounded comparison with independently checkable completion
evidence; prompt delivery alone cannot establish improvement. History separates manifest recording
(`90f27319`, expanded `0f89e683`) from goal-led
recovery (`fb410fdb`); it does not establish when the reported inference began. No product code,
specs, live user state or unrelated dirty files changed.

## Review findings

### TASK-STOP-404 — desktop offers Stop for a command from before Resume (2026-12-02) — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Report from desktop chat, Dec 1 at 13:56:13 local time:
`{"time":"2026-12-01T13:56:13.253791+02:00","level":"INFO","msg":"request","method":"POST","path":"/api/sessions/a_39d2c1/background-task-stop","status":404,"dur_ms":0}`

**Confirmed behavior.** The Stop handler returns 404 for a missing live agent handle
(`agent not started`) or a normalized task ID missing from the current generation's
running set (`that background task is not running`). Both checks precede the provider RPC.
The desktop sends the transcript's normalized ID unchanged. A missing or invalid request ID
returns 422, and a provider refusal returns 409. v0.27.0 includes the earlier child-session
addressing repair (`4beabb06`), which addressed a 409.

- **Must fix** — TASK-STOP-6 (confirmed, FS-03.R59/R107, TS-03.R44, TS-04.R64/R104,
  INV §1/§17). Stop an agent with an unfinished command, resume the agent, then open or
  reload its desktop conversation. The default transcript read used by desktop
  (`ui/src/api/sse.ts`, `refetchTranscript`) filters out `session_meta`
  (`internal/transcript/reader.go`). That removes the `resumed_at` marker
  `collectTasks` needs to close old running rows. The old row offers Stop even though
  the new runtime has no matching task, so the exact ID returns 404. Ensure the desktop
  read and live projection can close rows at the real generation boundary. Verify from
  default desktop transcript fetch through the popover with one pre-resume command and
  a new-generation command whose Stop still works. Related TASK-STOP-3/4/5 in
  [Ideas](../ideas.md) already track generic retry feedback and missing reason diagnostics.

**Incident attribution undetermined.** The supplied line is absent from the available
dashboard log, and `a_39d2c1` is absent from the local session store and Chuck's transcript
lookup. The incident build, submitted `task_id`, 404 response body, and task and agent
lifecycle records are unavailable. The body would distinguish a missing handle from an
unknown or finished task. Pair the submitted ID with the transcript lifecycle and any
resume marker to establish the source of a stale row or an ID mismatch.

**Checks.** In-process HTTP probe with fake ACP on `fd5ff4ef` and release source
`da1c4640` (v0.27.0) reproduced both 404 bodies and verified that only the
metadata-inclusive transcript read returned the resume marker.
Focused runtime Stop tests and desktop `BackgroundTaskList.test.tsx` passed. The normal
socket-based HTTP tests could not bind loopback in the sandbox. Probe and Go overlay are
in shared project resources as `task_stop_404_resume_probe_test.go` and
`task-stop-404-overlay.json`.

### Answer agent questions (`1f4cc8c3`, `2366f65f`, `c4ba5e00`, `b496adf2`) — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

[Change record](../ready-changes/answer-agent-questions.md). Reviewed FS-03.R124–R130/A98–A101,
FS-20.R63/A35, FS-22.R14/A11, TS-02.R71, TS-03.R97, TS-04.R118, TS-08.R183 and TS-13.R33.

- **Must fix** — QUESTION-PUBLISHED-1 (INV §5, §15, §17). `internal/runtime/question.go`
  (`onQuestionRequest`, `PendingQuestions`) adds a question to the registry before the required
  journal write. The live projection excludes abandoned requests only after the append returns.
  A fake ACP probe held the append, observed the question in the pending list, then failed the
  write and verified the peer got Decline. Transcript reads expose that list to the phone's
  pinned card and the CLI even with no committed request (TS-03.R97, TS-04.R118).
  Verify that a blocked or failed commit never exposes a question and that a successful
  commit publishes the pending state in step with the journal event.
- **Must fix** — QUESTION-LIVE-1 (INV §1, §5, §17). `ui/src/store/transcriptStore.ts`
  (`setTranscript`) keeps question events delivered over SSE after a transcript request began
  but replaces their liveness with the older HTTP snapshot. A store probe delivered a new
  request while the response was outstanding and retained its event with an empty live list.
  The card treats that state as Cancelled while the agent still awaits an answer
  (FS-03.R124/R127, TS-03.R97).
  Reconcile newer request and resolution events with the snapshot and test both orderings.
- **Must fix** — QUESTION-ARCHIVE-1 (INV §1, §8, §10). `ui/src/features/archive/ArchiveAgentPage.tsx`
  (`getTranscript` response) discards `pending_questions`. A fresh archive reader can show
  Submit and Skip for a historical request left open by a crash, restart or failed resolution
  append. This reader never joins live refetch, so no later snapshot corrects the card
  (FS-03.R129, TS-02.R71, TS-03.R97). Test an orphan archive request beside an answered one.
- **Must fix** — QUESTION-ROOM-1 (INV §8, §10, §17). `ui/src/features/thinktank/ThinkTankPage.tsx`
  (`AttemptActivity`) checks for the existence of any resolution of the same event kind. When
  a live attempt resolves Q1 and then asks Q2, Q1's resolution means the new pending card can
  remain inside collapsed activity (FS-03.R124/R128). Test Q1 request and resolution followed by
  Q2 in the same attempt, and match pending gates by their request identity.
- **Must fix** — QUESTION-DATETIME-1 (INV §8, §11, §17). `ui/src/lib/questionForm.ts`
  (`initialValues`) passes an RFC3339 default directly to the `datetime-local` input in
  `QuestionCard.tsx`. The DOM displays an empty input while the form considers the default
  valid and submits it. A DOM and form probe reproduced this with `2026-12-02T10:30:00Z`
  (FS-03.R125/A98, TS-04.R118). Verify visible defaults, offset handling and the submitted instant.
- **Must fix** — QUESTION-OPTIONAL-BOOL-1 (INV §8, §11, §17). `ui/src/lib/questionForm.ts`
  (`initialValues`, `buildAnswers`) submits false for an untouched optional yes/no field
  whose schema supplied no default. The checkbox in `QuestionCard.tsx` cannot leave that field
  blank as FS-03.R125 promises. The form probe produced `{"opt_in":false}` without input.
  Test omission, explicit false and a supplied false default as distinct cases.
- **Must fix** — QUESTION-NUMBER-TYPE-1 (INV §11, §17). `internal/runtime/question.go`
  (`decodeAnswer`) decodes into `json.Number`, which also accepts a quoted numeral. A validator
  probe submitted `"3"` for an integer and got the numeric content `3` with no error.
  TS-03.R97 and TS-04.R118 require rejection of values of the wrong JSON type. Verify an HTTP
  422 naming the field that leaves the question pending, then submit a JSON number.

Independent checks of `b496adf2` passed the UI build and Go build, 116 focused UI tests, focused
runtime, server, CLI, pipeline and transcript Go tests, focused runtime race tests, and Chromium desktop at 1024/1280 px
across four appearances. Desktop used the embedded UI, isolated Chuck and fake ACP, and covered
tab order, submit, skip and secret masking. Chromium phone at 360 px passed 44 checks across
four appearances with stubbed HTTP and SSE, including a reduced viewport for the keyboard and
a lost answer race. Think Tank activity was inspected in source. Screenshots, reports and probes
are in shared project resources under `answer-agent-questions-review-b496adf2/`.
The Claude fallback model readback remains unimplemented per TS-04 §5. Credentialed provider
verification, including Codex's default-mode precondition, and paired iPhone acceptance remain owed
in [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).

### Mobile full-screen file reader (`7682d448`) — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

[Change record](../ready-changes/mobile-full-screen-file-reader.md). Reviewed FS-20.R56/A28,
FS-03.R101–R106/A80–A82, TS-08.R140–R145 and TS-13.R22.

- **Must fix** — PHONE-READER-RESTORE-1 (INV §10, §13, §17). In
  `ui/src/remote/AgentScreen.tsx` (`readerOpen`, Agent views tab handler and Files dialog),
  entering Files after navigating away or reloading mounts the saved active file in a closed
  dialog. There is no entry point to resume it directly. Opening a row changes the active tab
  to that row, and saved tabs are unreachable when there are no indexed rows. Chromium Studio
  at 390 px confirmed the browser had persisted B as active with Source mode and a scroll
  anchor, but Files showed only the list after reload. The existing journey explicitly
  reopens B before checking that B is active. Verify direct restoration of the active file,
  mode and position on Files entry, including a saved file whose tracked row has disappeared.
  Preserve Back to the list and keep Chat entry free of automatic reader opening.
- **Must fix** — PHONE-READER-PATH-1 (INV §10, §17). In `AgentScreen.tsx`
  (`openTranscriptFile`) and `ui/src/features/fileTabs/model.ts` (`openTab`), a transcript
  link to `./docs/a.md:45` supplies `./docs/a.md` to the byte-equal remote filter while the
  index exposes `docs/a.md` (`internal/index/indexer.go`, `normalizePath`). The new saved
  descriptor keeps the refused spelling. A subsequent click on the exact Files row matches
  that descriptor by normalized identity and sends the refused spelling again.
  Chromium Core at 360 px confirmed both requests against a stub enforcing tracked-path
  equality. Use the actual indexed spelling for matched targets, including recovery of
  existing affected descriptors, and preserve the citation, tab identity and position.
  Verify an alias opened before the exact row, an untracked target, and the real remote filter.
- **Must fix** — PHONE-READER-CAP-1 (INV §8, §13). In `AgentScreen.tsx` (`openTranscriptFile`
  and the modal effect) and `ui/src/features/fileTabs/useFileTabSet.ts` (`open`), admission
  refusal still sets `readerOpen` and locks body scrolling. Chromium Core at 360 px with 500 tabs
  across other owners showed the capacity notice and no dialog. Dismissing the notice left the
  body locked. Use the shared admission result to open and lock only when there is a reader,
  and make refusal feedback visible when File options is closed. Verify both empty-owner and
  existing-reader refusals, preserved selection and working scroll.
- **Worth fixing** — PHONE-READER-SPEC-1 (INV §10). FS-03.R104 and TS-08.R143
  still place the reader above the tracked-file list. FS-20.R56 and TS-13.R22 place it in a
  full-screen modal over the originating view. Align the phone presentation and restoration
  wording across the requirements and check both the Files and transcript entry points.

Independent checks on the reviewed UI: AgentScreen 75/75, `make check-specs`, and
`TestRemoteTrackedFileRead` passed. Chromium Core at 360 px passed the existing 22-check phone
journey. The Studio probe passed modal Escape/focus return and in-reader missing-file handling.
The targeted restore, tracked spelling and capacity checks reproduced the findings above.
Browser evidence uses real UI with stubbed HTTP. Paired-device and physical-phone checks
remain owed in [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).
The implementation record's desktop StrictMode read-count failures were outside the reproduced
phone findings and were not independently resolved in this review.
Reports, screenshots and probes are in shared project resources under
`mobile-reader-review-2026-12-02/`.

## Blocked on human

The published `v0.11.0` release body remains empty; its notes are in
[`RELEASE-v0.11.0-notes.md`](../archive/state/RELEASE-v0.11.0-notes.md).
Editing that older release is separate publication work.

## Release record

Prepared notes: [v0.27.0](../archive/state/RELEASE-v0.27.0-notes.md).
Latest published version: [v0.27.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.27.0).
