# Chuck — Implementation handoff

Settled history through v0.23.0 preparation is archived in
[HANDOFF-through-2026-11-08](../archive/state/HANDOFF-through-2026-11-08.md).
Settled review units in the v0.24.0 range are archived in
[HANDOFF-through-2026-11-16](../archive/state/HANDOFF-through-2026-11-16.md).
What v0.25.0 settled is archived in
[HANDOFF-through-2026-11-22](../archive/state/HANDOFF-through-2026-11-22.md).
What v0.26.0 settled is archived in
[HANDOFF-through-2026-11-26](../archive/state/HANDOFF-through-2026-11-26.md).
Use [AGENT-WORKFLOW.md](AGENT-WORKFLOW.md) for role rules; archives are not live queues.

## Current position

- **Release:** [v0.26.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.26.0) published
  on 2026-11-26 at `b4104c25` ([notes](../archive/state/RELEASE-v0.26.0-notes.md)).
  [Release CI](https://github.com/AsaphNoam/Chuck/actions/runs/45761027002) passed; the
  downloaded archive's size and SHA-256 match the manifest, and the installer is attached. The
  operator authorized shipping with the review queue, ARCH-POST025-2/3/4 and AUTH-TRUST-3 open.
- **Architecture:** the [post-v0.25.0 receipt](../archive/reviews/architecture/v0.25.0-next.json)
  passed the v0.26.0 gate. The next receipt is `v0.26.0-next.json`; no post-v0.26.0 review yet.
- **Verification:** Native, provider and device gates in
  [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md) remain owed.
- **Installed runtime:** managed current is v0.25.0 (previous v0.20.0), checked 2026-11-27;
  v0.26.0 is not installed locally. Global PATH adapters remain unpatched.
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

**Phone launch runtime cycling** — implemented 2026-11-27, awaiting `/review`. Covers
FS-20.R61–R62/A33, TS-08.R181 and INV §13. The shared phone `NewAgentForm` drops the Advanced
runtime selects for a Runtime group above Advanced, in both the project and annotation launch.
Backend, Model and Effort cycle in place and wrap; a single value is plain text. Fast mode is an
`aria-pressed` toggle. Untouched fields still send blank values, so the server resolves defaults.
An effort or Fast override binds the displayed backend and model. The summary line no longer
repeats runtime values. Review focus:
- a blank effort shown as the model's `default_effort`;
- **Model default** is a cycle stop only when the model has no configured default.
Rendered evidence: `ui/scripts/phone-launch-runtime-journey.mjs` at 360/390/430px in four
appearances. Checks are listed in the implementing commit.

**Phone skill autocomplete and inline skill names** — implemented 2026-11-27, awaiting `/review`.
Covers FS-20.R57–R58/A29–A30, FS-03.R121–R122/A96, TS-03.R95, TS-13.R32, TS-08.R176–R177/R180,
TS-04.R24 and INV §1/§2/§8/§10/§11/§13/§14/§16/§17/§23. The server adds the opt-in
`?purpose=composer` projection: Codex returns `$` skills only, Claude returns its full list, and
both set `inline_names`. The projection uses the adapter type captured at launch, so custom backend
IDs work. The paired-phone listener now allows the GET. Workspace `file-search` stays refused. On
desktop and phone, an accepted pick covers its name and separating space in the visible text.
The saved and sent draft expands it to the exact `/$name ` invocation. `InlinePickLayer` paints the
blue names over a transparent-text textarea. The phone uses commands only on `/ # $ @`, one read per
open token, keyed to the agent and runtime. TS-08 is now **Current**. Review focus:
- the caret-anchored diff in `shiftPicks`;
- picks in undo/redo history;
- IME deferral on Android, recorded as a device gate;
- the phone picker sitting outside the `<label>` so the textarea's accessible name stays clean.
Checks are listed in the implementing commit. Device and live-adapter gates are in
[ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).

**Native-style bottom refresh gesture** — closed by independent `/review` on 2026-11-27;
implementation `2712dc2a`, reviewed at `07babcf8`. No findings against FS-20.R59–R60/A31–A32,
TS-08.R179 and INV §4/§13/§17. Fresh checks: 7 focused touch tests; native Chromium capture,
reversal through the start, cancellation, resumed scrolling and one reload per armed release;
rendered inspection of all four appearances; committed refreshing status and normal/reduced-motion
spin checks. A separate hook reviewer confirmed listener cleanup on disable, callback replacement
and unmount, plus regression sensitivity to the parent behavior and removal of `flushSync`.
`make check-specs` and `git diff --check` pass. Implementation's full UI suite and embed/build
results remain recorded in shared project resources `phone-refresh-2026-11-27/results.md`.
Fresh review evidence: `phone-refresh-review-2026-11-27/results.md` and adjacent screenshots.
Browser APIs are stubbed and navigation intercepted; paired iPhone/Android gates remain in
[ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md). No product edits or installed runtime change.

**Streamlined developer workflows** is closed. Review restored the full release test requirement
and added regression checks for empty launcher destinations.
See the [matched review/fix replay results](../archive/reviews/workflow-skills-2026-11-25.md).

**Start a first chat with Claude or Codex** is closed; its remaining same-cause completion/default
questions are an entry in `docs/ideas.md`.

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

### BUSY-AFTER-FINAL — Worker modal agent remains busy after its final answer (2026-11-27)

**Confirmed incident; cause undetermined.** Agent `a_c8d20a` is busy in the server, not just the
phone cache. Claude's native session records `end_turn` at 16:59:20 UTC; Chuck stops at event 646
without a corresponding `turn_end`. Owned mail turn `t_000000000002` remains running, started
16:58:29 UTC after native background notifications. Detected PATH Claude adapter is `0.59.0`.
Probable provider/adapter completion handoff problem; no captured SDK terminal result or ACP
response establishes the exact failing boundary. Preserve the distinction between native assistant
completion and RPC settlement (FS-03.R8, FS-01.R19/R52; INV §1/§6/§8/§12/§20).
Evidence: shared project resources `busy-after-final-2026-11-27.md`. Next investigator should trace
SDK result origin and ACP response ownership through overlapping notifications and waking mail,
comparing detected and packaged adapters. No process recovery or product fix was performed.
Focused turn-end/late-background lifecycle tests pass; they do not reproduce the native overlap.
**Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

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

### AUTH-TRUST — a person's authorization reaches the agent only as tool output (investigated 2026-11-16 at `3f1700d3`) — **Fix model:** medium — Codex Terra or Claude Opus.

**Report (verbatim):** “Bug: Chuck’s user authorization is not recognized by automatic execution
review. Reproduction: A user approves scoped tests or instructs the agent to push branches/open
PRs. Chuck delivers that response inside get_assigned_task → Human continuation input. The agent
then calls create_task to perform the action. Actual: Automatic review rejects the call, saying
“the transcript contains no trusted user message explicitly authorizing” it. No child task is
created. Repeating approval through the same pipeline channel does not resolve it. Impact: Blocks
fixture tests, Git pushes/PR creation and keystore retrieval despite explicit user direction.”
No Chuck version, provider, run/agent identity or logs were supplied.

**Diagnosis.** The refusal text exists nowhere in Chuck; the reviewer is the agent CLI's own
automatic approval review, which runs before the `create_task` call reaches Chuck (which provider:
undetermined). **Confirmed from code and history:** through v0.23.0 a person's Continue text was
written only into the assignment's `Human continuation input:` section
(`v0.23.0:internal/pipeline/actions.go:156,166`; `v0.20.0:…:83`), which the agent reads as the
`get_assigned_task` tool result, while the turn's actual prompt was the fixed payload-free
instruction (`internal/runtime/activation_kinds.go:57–61`). A reviewer that trusts only user turns
could never see the approval, and repeating it used the same path. `0a8bda69` (2026-11-13, first
released in v0.24.0) moved the person's text into the continuation turn's own prompt
(`internal/pipeline/actions.go:16–24,138–152`, `internal/runtime/message.go:79–97`,
`internal/runtime/chat.go:1247–1250`); `TestConversationAnswerContinuesQuestionPause` and
`TestQueuedInputSurvivesStartRetry` cover that delivery. **Probable:** the report is the
pre-v0.24.0 behavior — the managed runtime was v0.20.0 at the last audit — and v0.24.0 removes it
for run-page and conversation Continue. Not reproduced against a live provider reviewer; no
skipped test was added because the reported path no longer fails at HEAD. First step for whoever
picks this up: install v0.24.0 and repeat the report's approval through Continue.

- **Worth fixing** (undetermined) — AUTH-TRUST-3: the preamble that now accompanies the person's
  text in the prompt says it “does not approve a permission request or a pipeline checkpoint”
  (`internal/runtime/message.go:77`). Whether a provider reviewer reads that sentence as negating
  an explicit “push the branch and open the PR” is unknown. Evidence needed: on v0.24.0, with the
  provider's automatic review on, approve a push through Continue and record whether
  `create_task` is allowed. Reword only if that fails. The refusal happens inside the provider
  CLI, so Chuck has no log line for it; the agent's transcript is the only trace. INV §21.


## Blocked on human

- **AUTH-TRUST-3** (2026-11-27 `/fix`): managed current is now v0.25.0 and includes the prompt
  delivery from `0a8bda69`, so the install step is done. Still needed from the operator: enable
  the provider's automatic review, approve a push/PR through Continue, and record whether
  `create_task` is allowed. The fix agent did not change backend approval modes or push from the
  live service. The finding stays open in **Review findings** until then.

The file reader's withdrawal test already matches the exact recovery error.
The full UI suite passed all 1,294 tests on 2026-11-19.

The published `v0.11.0` release body remains empty; its notes are in
[`RELEASE-v0.11.0-notes.md`](../archive/state/RELEASE-v0.11.0-notes.md).
Editing that older release is separate publication work.

## Release record

Prepared notes: [v0.26.0](../archive/state/RELEASE-v0.26.0-notes.md).
Latest published version: [v0.26.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.26.0).
