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
  downloaded archive's size and SHA-256 match the manifest, and the installer is attached. The
  operator authorized shipping with **Mobile conversation recency** awaiting review.
- **Architecture:** the [post-v0.26.0 receipt](../archive/reviews/architecture/v0.26.0-next.json)
  passed the v0.27.0 gate. The next review records `v0.27.0-next.json`.
- **Verification:** Native, provider and device gates in
  [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md) remain owed.
- **Gemini CLI research (2026-11-29):** General onboarding deferred. The
  [ACP wait-list](../ideas.md#acp-wait-list) records the v0.71.1 protocol checks, launch and
  resume gaps, and when to revisit Gemini CLI.
- **Installed runtime:** managed current is v0.26.0 (previous v0.25.0), checked 2026-11-27.
  The active dashboard runs the checkout's `bin/chuck` with `CHUCK_RUNTIME_ROOT` unset.
  **Phone subscription quota report, confirmed:** “This adapter version cannot read subscription
  quota.” is the shared `unsupported_adapter` state observed for Claude and Codex in live
  `/api/events`. Both active adapters come from PATH and omit `_meta.chuck.quotaRead` on
  initialize. Both installed v0.26.0 adapters advertise version 1 in direct initialize checks.
  This is the expected source-runtime fallback under TS-04.R109. The installed launcher selects
  the patched adapters for sessions it opens. The credentialed quota-read gate remains owed.
- **Checks:** unset CHUCK_RUNTIME_ROOT; use GOFLAGS=-p=1 and a writable isolated GOCACHE.
  Full Go suites need loopback-capable execution.
- **Public docs:** the README was rewritten for newcomers with screenshots and a tour video
  captured from the scripted demo fixture. Reference material moved to `docs/configuration.md`,
  `docs/development.md` and `docs/operator-cli.md`. The AgentDeck cutover guide and compatibility
  shims were retired 2026-11-22 (FS-10.R25, FS-13.R24, TS-08.R58).

## Active change

None.

## Decisions needing input

- **SHARED-MENTION-SPACE-1 — how to tell where a whitespace path ends (2026-12-01).** The sent
  text alone cannot separate `@<root>/notes/review plan.md` from a mention of `<root>/notes/review`
  followed by ` plan.md`. Both checkout and shared picks insert the bare `@<path> `, and the
  prompt carries no mention metadata. Options: (a) the picker inserts whitespace-containing paths
  as `@"<path>" ` and the renderer reads the quoted form as one mention. This changes the text
  the agent receives and amends TS-08.R182's invocation. (b) Record the picked mention ranges with
  the prompt. This adds a durable field, and typed mentions stay ambiguous. (c) Resolve candidates
  against the shared listing at render time. This is async, and the result changes when files are
  deleted or archived. **Recommendation:** (a). It is the smallest change and stays unambiguous
  in history. Until this is decided, the unit below stays open with that finding.

## Resolved decisions

- Keep the current HTTP error envelopes and provider model-ID ownership. Revisit each
  compatibility contract when there is a concrete caller need and a migration plan.
- Keep **Open agent** hidden after a failed launch or resume. Explain the pause and offer
  **Retry stage**, consistent with restart recovery.
- Treat an unechoed model or effort request as **Unconfirmed** where confirmation evidence is
  available. The current launch path discards that distinction before the UI sees it, so the
  display change is deferred. The operator approved using existing evidence only.
- AUTH-TRUST-1: keep the existing authority boundary. First reproduce the original failure
  with explicit Continue input on v0.24.0 or later and a live provider reviewer. Revisit
  assignment delivery if current evidence calls for it (INV §21).

## Design consistency notes

- Desktop and phone share compact, menu, reading/form, and input text sizes (TS-08.R11).
  Annotation labels and prose use the reading family, source references retain mono, and the
  shared pointer menu styles load in both entries.

- Next presentation review: decide whether crisp asymmetric technical-surface radii are deliberate
  under FS-12.R52.
- When direct-action work resumes, align TS-01.R25/TS-03.R32 with TS-04.R40 and scope FS-17
  section 6's opening sentence to the planned boundary.
- Injected-steer lifetime edge case needs `/investigate-bug` before `/fix`.
- The shared dialog entrance (`ad-dialog-enter`, `components/primitives.css`) ignores
  `prefers-reduced-motion` in every dialog, including Project Files.
- The phone agent header still repeats the model as text under the name now that the model
  switch shows it above the composer.

## Review queue

**Mobile bottom refresh indicator motion** — awaiting review of this implementation commit
(FS-20.R60/A32, TS-08.R179). The arrow rises from below the viewport and eases to a stop
12% above the bottom. Reversal lowers it while the thread stays fixed. Reduced motion
places the badge at rest. Spec lint, all 1,456 UI tests, `make embed` and diff checks pass.
The working-tree phone browser harness (`--refresh-check`) verified entry, slowdown, stop,
reversal, cancellation and reload with Chromium touch input across four appearances.
Screenshots are in shared project resources under `phone-refresh-2026-11-29/`.
Paired iPhone Home Screen and Android Chrome verification remains in
[ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).

**Mobile conversation recency** — awaiting review of this implementation commit
(FS-20.R45/A17, TS-08.R118). Phone groups order by the latest recorded user or assistant
message and update as messages arrive. Both Go test variants, all 1,456 UI tests and the
isolated embedded build passed. Phone-width Chromium confirmed initial and live ordering in
Core, Sky & Grove, Studio and Boring Night with a stubbed stream. Paired-device verification
remains open.

**Core reliability audit units (added 2026-11-13):** explicitly requested subsystem reviews of the
complete current implementation and callers, not of a commit. Read the charter, refresh fix
ownership and record the reviewed HEAD. Intended for a frontier reviewer; the charters' leads are
questions, not findings.

| Unit | Responsibility | Status |
|---|---|---|
| [CR-A10](CORE-RELIABILITY-REVIEW-A10.md) | Durable state transitions have one rule: status-writer inventory, unguarded and divergent writers, recommendation for a transition-rule design | reviewed at `8faec36f`; findings owned by [`give-agent-execution-one-owner.md`](../ready-changes/give-agent-execution-one-owner.md) |

CR-A10's five findings and its transition-rule recommendation moved on 2026-11-14 into the
waiting change [`give-agent-execution-one-owner.md`](../ready-changes/give-agent-execution-one-owner.md)
(TS-01.R48, R49 and R50), together with the findings of the 2026-11-14 adversarial assessment.
They are not queued for `/fix`. The recorded text is in
[`CR-A10-findings.md`](../archive/reviews/adversarial-2026-11-14/CR-A10-findings.md).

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

### Ungrouped Stop/Archive actions (`dd25a45a`) — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

- **Must fix** — **UNGROUPED-SCOPE-LABEL-1.** Give one running agent the valid group name
  `Ungrouped` and leave another running agent without a group in the same project. The two
  sections share the visible and accessible name because [groupAgents](../../ui/src/lib/groups.ts#L20)
  projects both labels as Ungrouped. [GroupActions](../../ui/src/components/groups/GroupActions.tsx#L43)
  renders identical confirmations and success feedback for both. Chromium reproduced this at
  1024 px on desktop and 360 px on phone. The two controls sent `{"group":""}` and
  `{"group":"Ungrouped"}` and archived different agents. A person can stop or archive the
  wrong set without receiving a cue in the confirmation or result. Preserve both valid identities
  and distinguish them in the shared header, accessible name, confirmation and result
  (FS-02.R72/R75/A57, FS-20.R46, TS-03.R57, INV §8/§10/§13). Verify both targets in a single
  project with identical counts and check the visible scope and affected members for each action.
- **Worth fixing** — **UNGROUPED-SCOPE-SPEC-1.** [FS-02.R20](../specs/features/FS-02-dashboard.md#task-groups)
  still says Ungrouped has no bulk control. Align it with R75–R76 so both requirements describe
  the shipped scope (INV §10).

Independent checks at `a612ae81` passed for 66 focused UI tests and tagged server tests covering
Ungrouped scoping, exact request body, Stop, Archive, archive persistence failure and mixed quota
members. The real embedded desktop and authenticated phone routes passed 89 ordinary action
assertions at 1024/360 px across all four appearances with an isolated fake ACP provider. The
collision reproduced on both routes. Logs, screenshots and harness are in shared resources
`ungrouped-review-07/`. The originating full-suite and build evidence is in
`ungrouped-safe-2026-11-29/`. Native-provider and paired-device acceptance remain outside this run.

### Shared-file `@` mentions (`f0c7818f`) — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

- **Must fix** — **SHARED-MENTION-SPACE-1.** Pick a shared file named `notes/review plan.md` and
  send it. The composer passes the exact path, but `findSharedMentions` in
  [SharedFileMentions.tsx](../../ui/src/components/chat/SharedFileMentions.tsx#L19) splits it at
  the first space. The sent row links `review` to a different path and leaves ` plan.md` beside
  it. Chromium opened the viewer's missing-file state for that prefix while the intended file
  existed. TS-08.R182 requires whitespace-containing paths to stay plain in the transcript
  (FS-03.R123/R131, INV §8/§11/§17). Settle how the renderer can recognize the whitespace path
  while preserving the exact sent text. Verify that picking it cannot create a button for a
  different file, including when the prefix itself is a real file. **Blocked on the decision in
  Decisions needing input** (2026-12-01).

SHARED-MENTION-COPY-1 was fixed on 2026-12-01; see the repair commit. The §8 independent fix check
is owed when this unit closes.

Independent checks at `3f2a7cd4` (feature source from `f0c7818f`): 115 focused UI tests and tagged
Go `TestFileSearchSharedFiles*` and `TestProjectResourceCatalogSubsecondOrder` passed. At 1024 px,
embedded Chromium with isolated fake ACP verified the picker, draft, exact ACP prompt and durable
`user_text`, native single-message copy, keyboard open live, pointer open from archive, and
the deleted-file refusal. The fake ACP recorded the prompt. An agent opening the received path
remains owed for FS-03.A97. Both findings reproduced in the same browser journey. Logs,
screenshots and harness are in shared resources `shared-file-mentions-review-2026-12-01/`.

## Blocked on human

AUTH-TRUST closed 2026-11-27 by the operator: the report is probably the pre-v0.24.0
behavior, and a recurrence will be reported as a new finding.

The file reader's withdrawal test already matches the exact recovery error.
The full UI suite passed all 1,294 tests on 2026-11-19.

The published `v0.11.0` release body remains empty; its notes are in
[`RELEASE-v0.11.0-notes.md`](../archive/state/RELEASE-v0.11.0-notes.md).
Editing that older release is separate publication work.

## Release record

Prepared notes: [v0.27.0](../archive/state/RELEASE-v0.27.0-notes.md).
Latest published version: [v0.27.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.27.0).
