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

- **Answer agent questions** ([ready change](../ready-changes/answer-agent-questions.md)).
  **Slice 1 done (runtime gate):** `internal/runtime/question.go` holds `elicitation/create`
  forms in the permission registry under the question kind, with the chat-only `elicitation.form`
  offer, `$/cancel_request` withdrawal, turn-end withdrawal, kind-aware Cancel/Stop/exit drains
  and status-detail recompute. `question_request`/`question_resolved` are synced journal events
  with search/context projection; secrets are hidden before append. Fake-ACP tests in
  `question_test.go` cover every outcome, the races, child scope, unrenderable/URL declines and
  secret redaction.
  **Slice 2 done (HTTP/events/CLI, TS-03.R97):** `POST /api/sessions/{id}/question` with
  400/404/409/422 `invalid_answer` (`details.field`) responses. It is phone-allowlisted, as
  TS-13.R33 requires. The full and windowed reads carry `pending_questions` from the live registry.
  The bus sends `question_required` with the title only, muted with `permission_required` and
  merged with `waiting_input` in `uiStore`. The CLI adds `questions`, `answer` and
  `skip-question`. The answers flag is `--answers-file`, not `--json`, which is the shared output
  flag; TS-03.R97 is updated. TS types and the `answerQuestion` client are in place.
  **Slice 3 done (desktop card, TS-08.R183):** `QuestionCard` renders one fieldset per field in
  schema order, with a masked secret, a countdown, Skip/Submit and Cmd/Ctrl+Enter. It marks the
  field a 422 names and refetches on 409; unsaved input survives a remount. `transcriptStore`
  folds `question_resolved` into its request and folds an unresolved request missing from
  `pending_questions` as **Cancelled**. Resolved cards show the outcome and read-only answers, with
  **Hidden** for secrets. The browser check covered the four skins at 1024/1280 px, focus order,
  answer and skip: no overflow, and the secret is not rendered
  (`project-resources/…/question-card-2026-12-02/shots/question-card-labeled.png`). fakeacp now
  forwards the question params with their raw key order.
  **Next:** slice 4, the phone attention flow, push and `agent_question` (TS-13.R33). Still owed
  from R118: record the model from a model-category
  `config_option_update` (Claude refusal fallback) and check the Codex
  `default_mode_request_user_input` precondition. Credentialed provider acceptance also remains owed.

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

None.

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
