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
  passed the v0.27.0 gate. The §18 review of prepared v0.28.0 candidate `55f258ec` is
  complete. Its [receipt](../archive/reviews/architecture/v0.27.0-next.json) and
  [evidence](../archive/reviews/architecture/v0.27.0-next-evidence.md) record the
  release blockers below.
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

None. The v0.28.0 architecture repair unit is in **Review findings**. The Codex
`default_mode_request_user_input` precondition and credentialed question checks remain
in [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).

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

None open.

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

### ARCH-v028 — v0.28.0 architectural review

Reviewed `55f258ec` against `v0.27.0`. **Fix model:** difficult — Codex Sol 6.1/6.2 or Claude Opus 5.5.
Use [the review evidence](../archive/reviews/architecture/v0.27.0-next-evidence.md) for
reproduction and closure scope.

- **Must fix** **ARCH-POST027-1** — Antigravity is exposed in Settings and can be selected for
  unattended work. With ordinary approvals, `agy` 1.5.20 provides a display title and flattened
  name without the identity needed to prove the registered Chuck MCP server owns a task-report
  call. The correct fail-closed approval prevents unattended settlement. TS-04.R117 explicitly
  requires the packaged, signed-in FS-09.A56 result and unrelated-server control before shipping.
  Obtain trustworthy identity and both signed-in proofs, or defer the integration from the
  release with an approved scope change. Preserve ordinary approval for unproved origin.
- **Must fix** **ARCH-POST027-2** — A busy agent asking a question causes a generic
  `waiting_input` notification and a `question_required` notification. The generic event bypasses
  the permission mute when Needs input is enabled. `internal/runtime/question.go:216` publishes
  waiting status before the request is committed and `internal/bus/bus.go:151` treats that state
  as an ordinary reply wait. Fake ACP and the real server bus reproduced both kinds. Publish
  one question-specific attention event after commit and prove permission mute, unmuted delivery,
  genuine reply waits, and the failed-append case (FS-03.R128/A99, TS-04.R118, INV §§2/8/15).
- **Must fix** **ARCH-POST027-3** — The already-recorded Claude refusal-fallback deviation
  violates FS-03.R124 and TS-04.R118. After acceptance, `config_option_update` is handled only
  for mode in `internal/runtime/chat.go:2449` and `internal/runtime/session_mode.go:131`. The
  confirmed fallback model never updates the header, quota attribution or saved resume selection.
  Drive a model-category update through the live generation and verify all three consumers,
  then verify the pinned provider's fallback report.
- **Must fix** **ARCH-POST027-4** — Deleting the selected Think Tank removes the only tab bar and
  leaves the transcript hidden. A stale Think Tank address can also strand an explicit file URL.
  The selection in `ui/src/components/chat/ChatPanel.tsx:97` outlives the room-gated content at
  line 417. Chromium reproduced both paths. Recover to Transcript when a selection becomes
  unavailable and prove explicit file URLs still open (FS-03.R71/R103, INV §§1/10).
- **Must fix** **ARCH-POST027-5** — Archiving an agent while its phone reader is open removes the
  dialog but leaves body scrolling locked. Restoring the agent on the same phone route leaves the
  transcript unscrollable until navigation. A restored reader also has no Back control while the
  tracked-file request is pending, and a slow transcript file lookup can open over Manage after
  the reader's originating view was left. Chromium reproduced all three in
  `ui/src/remote/AgentScreen.tsx:408`, line 427 and line 988. Tie document overflow to the mounted
  modal, keep Back during loading, and discard file intents after departure
  (FS-20.R39/R56/A28, INV §§1/4/8/10).
- **Worth fixing** **ARCH-POST027-6** — The millisecond event format reaches SQLite session
  recency. `internal/index/indexer.go:225` compares it lexically with whole-second metadata, so
  a launch at `10:00:00Z` sorts ahead of work at `10:00:00.750Z`. A fresh launch and same-second
  event reproduced stale `updated_at` and wrong archive order. Normalize or compare timestamps
  chronologically at the session index and cover live writes, replay, and quota-counter repair
  across both formats (FS-05.R25/R36, INV §11).
- **Must fix** **ARCH-POST027-7** — A newly pending child question stays hidden in a manually
  collapsed child because the override wins over pending activity in
  `ui/src/components/chat/renderers/ChildActivity.tsx:38`. A component probe collapsed a live
  child and added a question. Keep the pending card visible and preserve the person's normal
  disclosure choice after resolution (FS-03.R124, TS-08.R183, INV §18).
- **Must fix** **ARCH-POST027-8** — When the phone loses a Submit race and the request predates
  its transcript window, refetch removes the pinned card and the fold discards the orphan
  `question_resolved`. The person gets no outcome. The source path runs from
  `QuestionCard.tsx:108` to `AgentScreen.tsx:1054` and `transcriptStore.ts:265`. Reproduce with a
  pending request outside the window and a second device answering first. Retain its
  authoritative outcome across the refetch (FS-20.R63/A35, TS-08.R183, INV §§8/19).

## Blocked on human

The published `v0.11.0` release body remains empty; its notes are in
[`RELEASE-v0.11.0-notes.md`](../archive/state/RELEASE-v0.11.0-notes.md).
Editing that older release is separate publication work.

## Release record

Prepared notes: [v0.28.0](../archive/state/RELEASE-v0.28.0-notes.md), provisional minor
(new capability) pending the operator's version confirmation. Agent questions changed agent-facing
behavior; `operate-agents.md` now says a question skips after five minutes, unlike gated tool calls.
README and release component pins are unchanged.
Latest published version: [v0.27.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.27.0).
