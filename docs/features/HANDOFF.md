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

None.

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

**Independent Thinking disclosures** — awaiting review of this implementation commit
(FS-03.R73/A54, operator request 2026-11-30). A live Thinking disclosure's collapse is keyed by
turn, child scope and its own span (`thoughtScope(turn, activity, span)` with the reasoning row's
`message_id`), so toggling one no longer opens or closes others; that span's later chunks still
respect the choice and a new turn starts open. Desktop and phone share the change. The phone
window-slide test now proves turn identity by the collapsed span staying collapsed. Spec lint, UI
build, diff checks and the focused suites pass; the full UI suite passed except that phone test,
since updated and passing. Phone browser screenshots (Chromium, Core) are in shared resources
`thinking-individual-2026-11-30/`.

**Paperclip Attach files button** — awaiting review of this implementation commit
(FS-02.R67/A49, FS-03.R81). The desktop/dashboard composer and phone composer replace the text
Attach button with a paperclip icon button named and titled “Attach files”; the picker,
drag/drop and paste are unchanged. Spec lint, all 1,460 UI tests (two workers), UI build and diff
checks pass. Stubbed-API Vite screenshots (desktop composer, iPhone 13 phone composer) and the
harness are in shared resources `paperclip-attach-2026-11-30/`; other appearances not captured.

**Subscription quota shows amount left; local times without zone** — awaiting review of this
implementation commit (FS-09.R80/A49, FS-01 quota reset display). The disclosure shows
`100 − used_percent` as “N% left” with the meter filled to the remaining share; quota times
(disclosure and quota banner) drop the timezone label. Spec lint, all 1,460 UI tests, UI build
and diff checks pass. Visual-matrix screenshot is in shared resources `quota-left/`.

**Ungrouped Stop/Archive actions** — awaiting review of this implementation commit
(FS-02.R75/A57, TS-03.R57/R58). Desktop and phone expose the existing scoped actions for
Ungrouped, submit an explicit blank group, and retain confirmations, counts, pending/failure
handling and conversation preservation. Empty desktop drag targets have no bulk actions.
All 1,460 UI tests passed with one worker; `make embed`, tagged build and the full FTS5-tagged
Go suite passed. The untagged server suite passed; full `make test` failed only at the unrelated
Antigravity timeout test recorded below. Spec lint and diff checks passed. The real embedded
desktop and authenticated loopback phone routes passed 89 fake-provider browser assertions across
all four appearances at 1024/360 px, including Cancel, Stop, Archive of stopped members,
project/named-group isolation and retained feedback. Screenshots, logs, harness and resource limits
are in shared resources `ungrouped-safe-2026-11-29/`. The monitored runs were sequential;
UI tests peaked at 656 MiB sampled descendant RSS. This does not establish a cause for MAC-MEMORY-1
or replace native-provider/device acceptance.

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

### Phone 5-hour quota bar — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Reviewed `73d6950e` and the fifths/shape follow-up `0d9e99fa` for FS-20.R64/A36.
All 73 AgentScreen tests passed. At 360 px, independent Chromium checks with stubbed
quota snapshots verified placement, fill, thresholds, the accessible percentage, model-to-effort
keyboard focus and absence for an unknown 5-hour value, no view, or a stopped agent. The
review probe, log and screenshots are in shared resources `review-phone-quota-2026-12-01/`.
Paired-device and live-provider checks were not run.

- **Must fix** — **PHONE-QUOTA-FRESHNESS-1** — [QuotaHpBar](../../ui/src/remote/QuotaHpBar.tsx)
  ignores the projected freshness evidence. When [the backend quota read](../../internal/runtime/quota_snapshot.go)
  times out or fails, the server retains the previous windows and publishes a reason.
  At 62% left, both failures kept the same green bar and accessible name. With the
  disclosure closed, the composer still presents the old share as current. Carry freshness
  from the quota projection into a visible, text-free cue and its accessible equivalent.
  Verify a successful value, a failed read with retained windows, and a subsequent successful
  read through live state updates, including the post-reset pending read (FS-09.R80/R83,
  FS-20.R64, INV §8/§20).
- **Must fix** — **PHONE-QUOTA-WIDTH-1** — The [bar's 9rem cap](../../ui/src/styles/features/phone.css)
  still applies when the selected model offers no effort control. At 360 px the bar uses
  144 px and leaves an 85 px gap after the model button although the row's normal gap
  is 8 px. Let the bar fill the available space in that state. Verify the effort-free
  and three-control layouts from the runtime catalog at 360 px (FS-20.R64/A36, INV §13).
- **Must fix** — **PHONE-QUOTA-COLOUR-1** — The [low fill](../../ui/src/styles/features/phone.css)
  uses the running-state token, which resolves to coral (`#e99a87`) in Boring Night
  alongside the critical pink (`#f0a8a4`), so the low state loses its amber cue.
  At 0% left the fill also has zero width and the entire critical bar uses neutral track
  colours. Use an amber semantic treatment for the low state and preserve a visible
  critical signal on an empty track. Verify rendered colours at 25%, 10% and 0% left
  across all four appearances (FS-20.R64/A36, FS-12.R72, INV §13/§17).

### Startup configuration refusals — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Found during the ANTIGRAVITY-ERROR-1 fix check on 2026-11-29. This behavior predates the
Antigravity change.

- **Worth fixing** — **STARTUP-CONFIG-ERROR-1** — Redact Claude and Codex model and effort
  refusals at startup. The generic branch of
  [`setConfigOptionReadback`](../../internal/runtime/chat.go) returns the peer's
  `error.message` with `ErrSettingRejected`. It writes no correlated diagnostic.
  [Launch](../../internal/server/launch.go) and [resume](../../internal/server/resume.go)
  forward that text. Live setting changes share the branch through
  [`sessionConfigError`](../../internal/server/session_config.go). Separate the startup
  path, or redact both, while keeping a useful repair for an unknown model or level. On a
  startup timeout, the current "Stop and Resume" repair names no backend or stage. Verify with a
  marker in the peer message and data for start, resume and a live change (TS-04.R12/R47,
  INV §8).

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
