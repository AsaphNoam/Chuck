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

None. **Answer agent questions** findings were repaired and independently checked. Open follow-ups from TS-04.R118:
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

### Agent Files in the viewer; quieter headers (`3dde90af`, 2026-12-02) — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

- **Must fix** — FILES-DRAFT-1. The header **Files** switch (`ChatPanel.tsx:147`) and the pinned
  **Files** tab (`ReaderWorkspace.tsx:76`) set list state directly and unmount the visible editor
  without going through its leave guard. With IndexedDB denied, both switches bypassed the leave
  confirmation that **Focus file** displayed for the same draft. With 50 retained drafts, a new
  edit refused by the draft store disappeared after selecting the pinned tab and returning to
  the file. Use the existing draft confirmation when leaving a file for the list, including in
  Focus file. Test both entry points with refused storage and assert Cancel retains the exact
  draft in the editor (FS-03.R112/A88, INV §8/§10).
- **Must fix** — FILES-KEYBOARD-1. In `FileTabs.tsx:182–234,253–259`, the tablist's roving focus
  visits file tabs only. With a file open, Home stays on the first file and Right on the pinned
  **Files** tab leaves focus there. Closing the list (`ReaderWorkspace.tsx:83`) selects the
  file but drops focus to the page body. Include the pinned tab in the shared keyboard order
  while keeping it outside the sort and Delete targets. Verify arrow navigation and activation
  in both directions and focus return on list closure with and without an active file
  (TS-08.R145, FS-03.R102, INV §10/§13).
- **Must fix** — FILES-LEGACY-1. `ChatPanel.tsx:99,146` seeds list selection only on mount and
  clears it on file open. In a fresh browser context, open `?tab=files`, open a tracked file,
  and use Browser Back. The URL again reads `?tab=files` but the viewer is absent. Apply the
  legacy list selection when the address is revisited, preserving normal file-free Back and
  file-address Forward behavior. Verify the round trip with the real router (FS-05.R54,
  FS-03.R106, INV §1/§10).

Independent checks passed: spec lint, diff checks and 155 focused UI tests across 13 files.
Chromium on the real UI with stubbed APIs at 1024px and 1440px verified pointer open/select/close,
initial legacy deep links, healthy/reconnecting connection transitions and idle task-attention
suppression. The failing journeys and screenshots are in shared resources
`review-agent-files-3dde90af/`. The project header layout still awaits the operator's pick
among `project-q1..q3.png` in `header-files-2026-12-01/`.

## Blocked on human

The published `v0.11.0` release body remains empty; its notes are in
[`RELEASE-v0.11.0-notes.md`](../archive/state/RELEASE-v0.11.0-notes.md).
Editing that older release is separate publication work.

## Release record

Prepared notes: [v0.27.0](../archive/state/RELEASE-v0.27.0-notes.md).
Latest published version: [v0.27.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.27.0).
