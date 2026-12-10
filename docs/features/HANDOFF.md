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
What v0.28.0 settled is archived in
[HANDOFF-through-2026-12-03](../archive/state/HANDOFF-through-2026-12-03.md).
Use [AGENT-WORKFLOW.md](AGENT-WORKFLOW.md) for role rules; archives are not live queues.

## Current position

- **Release:** [v0.28.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.28.0) published
  on 2026-12-03 at `9ca49a5d` ([notes](../archive/state/RELEASE-v0.28.0-notes.md)), with
  ARCH-POST027-1 open under the operator exception.
  [Release CI](https://github.com/AsaphNoam/Chuck/actions/runs/47184005070) passed; the
  downloaded archive's size and SHA-256 match the manifest, and the installer is attached.
  [Main CI](https://github.com/AsaphNoam/Chuck/actions/runs/47184007186) failed on the same
  commit; see CI-QPAUSE-1.
- **Architecture:** the [post-v0.26.0 receipt](../archive/reviews/architecture/v0.26.0-next.json)
  passed the v0.27.0 gate. The §18 review of prepared v0.28.0 candidate `55f258ec` is
  complete. Its [receipt](../archive/reviews/architecture/v0.27.0-next.json) and
  [evidence](../archive/reviews/architecture/v0.27.0-next-evidence.md) record its findings.
  ARCH-POST027-2 to -8 are closed. On 2026-12-09 the operator closed ARCH-POST027-1 by accepting
  Antigravity's ordinary-approval scope (TS-04.R117); it was not fixed.
- **Verification:** Native, provider and device gates in
  [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md) remain owed, including FS-09.A56 for Antigravity.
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

Native rewind Edit and cursor Fork from here: NATIVE-REWIND-1 through -4 are fixed and passed
the independent fix check. Slice 4 waits on the packaged Claude/Codex receipts and the rendered
desktop Edit journey in [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md). CI-QPAUSE-1 needs `/investigate-bug`. The Codex
`default_mode_request_user_input` precondition and credentialed question checks remain
in [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).

[Follow-ups and contextual sidecars](../ready-changes/follow-ups-and-contextual-sidecars.md)
is in progress.
- **Post-start design review (2026-12-10).** SIDECAR-DESIGN-1–3 below are open. The
  Codex route's isolation premise and cleanup ownership need repair before acceptance;
  the earlier design sign-off does not close these findings.
- **Follow-ups design review (2026-12-11).** FOLLOWUP-DESIGN-1–3 below are open for
  FS-23/TS-16. Close Revisit recovery and payload admission and make retained collections
  discoverable before accepting the desktop slice.
- **Done.** Runtime sidecar routes (TS-15): the Claude native fork, live-verified 2026-12-10;
  the same-model fresh route on both providers; fallback; and opt-in probes in
  `internal/runtime/sidecar_live_test.go`.
- **Done.** Follow-up backend (TS-16.R1–R8): migration 86, a project `follow_up_token`, the
  scoped service, a formulation worker on `RunSidecar`, the `/api/follow-ups` routes, four
  agent tools and `chuck follow-up`.
- **Next.** Slice 3, desktop: the file-viewer Follow-ups tab, the project modal, right-click
  capture and annotation-style Revisit (TS-16.R9–R11), with rendered journeys.
- **Owed.** TS-15.R4/R5 attempt-scoped retrieval tools (search, and turn reads that include
  pre-compaction history) need a token-bound read-only MCP surface plus a `sidecarSink`
  allow-list. The codex-acp ephemeral-fork patch is approved but not built. The live Codex fresh
  answer is owed because the account was at its usage limit on 2026-12-10. The slice 4
  credentialed gates are authorized.

## Decisions needing input

None.

## Resolved decisions

- Native sidecar routes (FS-24.R2), approved 2026-12-10: a new codex-acp patch exposing an
  ephemeral `thread/fork`, and Claude's `_meta.claudeCode.options` `resume`+`forkSession`
  with `persistSession:false`. Each must be verified live and fall back to the fresh
  same-model route. The operator also authorized credentialed sidecar probes and gates.

- Follow-up capture opens the interactive **Follow-ups** menu. Revisit uses the annotation
  destinations **Source agent**, **Another agent** and **New agent**. Contextual formulation
  runs once per capture or explicit retry (FS-23/FS-24).
- Keep the current HTTP error envelopes and provider model-ID ownership. Revisit each
  compatibility contract when there is a concrete caller need and a migration plan.
- Keep **Open agent** hidden after a failed launch or resume. Explain the pause and offer
  **Retry stage**, consistent with restart recovery.
- Treat an unechoed model or effort request as **Unconfirmed** where confirmation evidence is
  available. The current launch path discards that distinction before the UI sees it, so the
  display change is deferred. The operator approved using existing evidence only.

## Design consistency notes

- Annotations sidebar Figma Make refresh (2026-12-10): desktop `AnnotationTray` now uses
  source cards, an overall-instruction disclosure, segmented recipients and transcript switches.
  Styling is isolated in `annotation-drawer.css`; agent chat and room annotations keep their
  existing presentation. FS-13.R22 / TS-08.R53 updated. Verification: 141 UI test files
  passed (1583 tests, 1 skipped), style contract passed, `make embed` passed. Rendered desktop,
  recipient, overall-instruction, collapse and narrow views used an isolated Vite browser with
  stubbed API responses; no live-provider claim. Evidence lives in project resources under
  `annotations-evidence/`. Source changes are in the Annotations sidebar refresh review unit.
  Follow-up: header now offers direct Discard all via a labeled trash icon. Send and
  enabled switches use the theme primary/primary-ink pair; recipient segments and draft
  count use neutral surface/text tokens. Browser verification passed across Core,
  Sky & Grove, Studio and Boring Night, including hover text and direct discard.
  Updated full suite: 1582 passed, 1 skipped, 1 failed in the untouched phone
  `AnnotationDelivery.test.tsx:165` because it expects an Annotate button on an assistant
  bubble; the current phone implementation deliberately excludes bubble rows from that button.
  Style/spec checks and embedded build passed. Theme screenshots: `annotations-evidence/theme-*.png`.

- Sidecar post-start review (2026-12-10): FS-24's Claude provider paragraph and TS-15 §5's
  opening feasibility language predate the private Claude fork receipt later in TS-15.
  Reconcile those statements when updating the implementation specifications. This is a
  page-only note; the tool-bearing warm-parent/cache and retrieval acceptance gates remain owed.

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

### Annotations sidebar refresh

- **Scope** — Human-requested Figma Make annotations-only redesign, FS-13.R22 / TS-08.R53:
  source cards, optional overall instruction, segmented recipients, direct Discard all trash
  button and theme primary/ink colors. Trash and collapse icons share flex centering;
  browser measurements confirm identical vertical centers in all four appearances.
- **Verification** — `make check-specs`, `make embed` (including style/contract checks) and
  23 AnnotationTray tests passed. Final full UI suite: 1582 passed, 1 skipped, 1 unrelated
  failure in phone `AnnotationDelivery.test.tsx:165` (expects an Annotate button excluded
  from assistant bubbles by the current phone implementation). Isolated browser checks used
  stubbed APIs; theme screenshots and aligned headers are in shared project resources under
  `annotations-evidence/`. No live-provider acceptance is claimed.
- **Boundary** — Agent chat source, concurrent Follow-ups work and mixed generated embedded
  assets are excluded from this source commit. The current working tree embed was regenerated.

### Concise subagent chat activity

- **Scope** — FS-03.R137/A105 and TS-08.R185. Shared transcript presentation hides child
  thinking, tool calls and results, even before an announcement. Child status, task, responses,
  nesting, approvals/questions and explicit file-diff reveals remain. Desktop/phone Working
  indicators use root tool labels only. The root consolidation from `e7581451` remains intact.
- **Verification** — Pre-change regression tests failed on exposed child tools/thoughts.
  Focused transcript/phone checks passed. Spec checks, production build/style contract and
  `make embed` passed. Chromium desktop (1440px) and phone (390px) fixture journeys passed
  running/completed/reopened child and nested-child responses, hidden details, root keyboard
  disclosure and overflow checks. Evidence: shared resources `subagent-details-browser.mjs`
  and `subagent-details/`; no live-provider or physical-phone claim.
- **Check limitation** — Full UI suite has one unrelated failing test in
  `ui/src/remote/AnnotationDelivery.test.tsx:165`: it clicks the per-message **Annotate** button
  removed by `acdb5c47`. Its root-only fixture reproduces the failure in isolation. Concurrent
  follow-up/sidecar/annotation edits and regenerated embedded assets remain uncommitted.
- **Next** — `/review` this unit; repair the unrelated stale phone annotation test separately.

### Consecutive chat thinking and tool consolidation

- **Scope** — FS-03.R136/A104 and TS-08.R184. The shared desktop/dashboard/phone grouping
  renders uninterrupted thought/tool sequences under one control, preserves chronological
  details and per-call results, and retains collapse while activity grows. Standalone thinking,
  assistant messages, child attribution and actionable permissions keep their existing boundaries.
  Ephemeral choices reset with the runtime generation; completed turns still start closed.
- **Verification** — `make check-specs`, full UI suite (141 files; 1,583 passed, one existing
  skipped BUG-PHONE-JITTER-1 reproduction), production build, presentation/style checks and
  `git diff --check` passed. Working-tree Chromium desktop (1440 px) and phone (390 px) fixtures
  passed disclosure, chronology, collapse-on-append, keyboard reopen and overflow checks.
  Shared resources: `chat-consolidation-browser.mjs` and `chat-consolidation/` screenshots/results.
  Browser evidence uses fixture API/reasoning data; live providers and physical phones were not
  exercised. Unrelated follow-up/sidecar edits and their dirty embedded bundle remain uncommitted.
- **Next** — `/review` this unit. BUG-PHONE-JITTER-1 remains independently open below; grouping
  does not repair its sliding-window history recovery cause.

### Floating phone annotation pencil

- **Scope** — FS-13.R28/A19 and TS-08.R133. Selecting text inside one eligible phone
  transcript event shows a right-edge pencil. Press captures the excerpt before touch can
  clear it, and release opens the existing tray without moving the conversation.
- **Verification** — 1,569 UI tests passed, with one existing skipped test. Production UI
  build, spec checks and diff checks passed. An emulated Chromium phone tap captured the exact selection
  without scrolling in a long message. Screenshots are in shared resources under
  `floating-annotation-pencil/`. Physical phone selection checks remain under FS-13.A19.
  The embedded bundle is being changed separately in the working tree.

### Chuck standalone product website

- **Scope** — human-requested README-based page in `website/`, revised into a conversation
  walkthrough in Chuck's light blue/white/green UI. Scrolling types composer drafts, sends
  user messages, streams replies and Think Tank turns through a verdict, selects a transcript
  sentence, composes/routes an annotation, and opens the reviewer's response. The same example
  project continues through pipelines, a live backend switch, and paired-phone permission.
  All README capabilities and installation/update/privacy guidance remain covered. This is a
  standalone static site; the dashboard and application contracts are unchanged.
- **Verification** — `make check-specs`, `node --check website/app.js`, and `git diff --check`
  passed. Chromium asserted draft/sent/streamed states, sequential debate/judge, annotation
  selection/input/recipient/send/reviewer states, backend menu/continuation, phone approval,
  chapter/Next controls, reduced motion, full transcript, copying and overflow at 1440×1000,
  1024×768, 390×844 and 320×568; no page errors. Independent rendered critique inspected desktop
  and phone views. Shared resources retain `conversation-*.png`,
  `conversation-website-check.cjs`, `conversation-website-results.json`, and the browser
  recording `chuck-conversation-walkthrough.mp4`.
- **Delivery** — local static source only; hosting was not selected. Run instructions are
  in `website/README.md`. The UI is labeled a recreated walkthrough with an example project.
  Show complete steps, reduced-motion preferences, a linear transcript, and keyboard step
  controls provide alternatives to scroll animation. Unused screenshot copies were removed.
- **Presentation follow-up** — new bubbles fade in once over 240 ms, retaining their arrival
  time through streaming updates. Reduced motion and complete steps show them immediately.
  Progress now resets for each narrated moment and sits below its caption in the text column.
  Chromium verified fade continuity, static history, moment reset and placement, and reduced
  motion at 1440×1000, 390×844 and 320×568. Shared evidence:
  `website-arrival-progress-check.cjs`, `website-arrival-progress-results.json`, and
  `moment-progress-*.png`.

## Confirmed investigations

### PHONE-MARKDOWN-OVERFLOW-1 — repaired phone Markdown scrolling (2026-12-09)

Android Chrome showed the table and its following prose panning together. The phone's implicit
annotation grid column grew to fit wide Markdown, and the transcript row scrolled around the
entire message. The grid column now fits the row, and assistant Markdown uses its own scroll
frames (FS-03.R79, TS-08.R108, INV §§13/17).

`node scripts/phone-render.mjs '' <screenshot> --markdown-overflow-check` reproduced the
overflow before repair and passed afterward at 320px and 390px in Chromium. It verified local
table and code scrolling, stationary prose, and a Mermaid diagram fitting its frame. The
paired Android swipe remains unverified.

### PHONE-SCREENSHOT-LINK-1 — local screenshot links refused on phone (2026-12-05)

**Report:** “that file is not tracked by this agent” in the phone's full-screen reader after
tapping the screenshot links for `509a16d3`. Phone build unverified. The relevant routes are
the same at v0.28.0 and at the investigated source revision.

**Confirmed:** Both PNGs exist in the project resource directory. The live local `tracked_files`
index has zero rows for either absolute screenshot path or resolved path. The phone transcript
passes an unmatched path to the reader, and the paired route returns `404 remote_file_not_tracked`
before reading the file. Inline local Markdown images use `/image`, which applies the same filter.
This matched FS-20.R56 and TS-13.R22 at the time of the report. FS-20.R65 now covers the
same-project links that were refused. See the project shared-resource review unit above.

**Evidence:** Read-only query against the local state database, PNG signature checks, and
`TestRemoteTrackedFileRead` against the paired route fixture. The reported phone error is
visible in the operator's screenshot.

## Investigations awaiting evidence

### SKILL-PICK-DUPLICATE-1 — leading letter doubles after a blue skill pick (2026-12-04)

**Report (verbatim):** “using the skills dropdown autocomplete sometimes has a weird bug where
after it replaces the text with the blue text it duplicates the first letter so for / work it
does wwork after you hit space and type something else”. **Clarified sequence:** start with an
empty draft, type `/work` in full, click the suggestion, type `after` using the inserted space,
then press Space. The 2026-12-05 screenshot confirms the phone agent composer on Android,
with a Codex session and the software keyboard open. The draft reads `wwork after wwork after`
in plain text. The attached recording identifies Chrome. The device keyboard version and input
trace remain unknown. The local managed install points to v0.28.0. The `ui` source at `50ad4a1e`
matches that tag.

**Initial controls.** FS-03.R121/A96 and TS-08.R177/R180 require accepted names to preserve
surrounding input and their invocation. On macOS 15.7.7, the rendered app passed 102 runs in
Chromium 153 with stubbed APIs. The desktop agent page, expanded dashboard, and emulated phone
kept a single `work` in the textarea and paint layer and `/$work` in the saved draft after accepting
`/w` or `/work`, pressing Space, and continuing to type. Covered click/tap, Tab and Enter, with
and without a pause after acceptance. A desktop Chromium composition probe also passed. Space
while the dropdown is still open inserts whitespace and closes it.

**Exact-sequence follow-up.** On the same UI source, 144/144 browser runs passed in installed
Chrome 158 and Playwright WebKit 26.6 with stubbed Claude `work` and Codex `$work` command
entries. Across all four appearances, the desktop agent page, expanded dashboard and emulated
phone preserved a single blue `work`, textarea `work after `, caret at 11, and the exact provider
invocation in the saved draft. Keystrokes were browser-automated. Native Safari automation was
disabled, and physical keyboard and phone input remain unverified. The shared traces and
`exact-probe.mjs` record the sequence and observations.

**Android follow-up.** Chrome 158 with a Pixel profile and DevTools composition events
preserved `/$work after ` whether `/work` itself was composed or typed normally. During a
reported composition the picker closed, and it reopened at commit. A deliberately forced native
replacement of picked `work` with `wwork` yielded plain `wwork after ` and saved the same text.
This control confirms that an edit overlapping the pick removes its formatting. The device's
unsolicited edit remains unreproduced. `android-ime-probe.json` and `android-ime-probe.mjs` hold
the controlled traces.

**Confirmed on-device reproduction, probable cause.** `Screen_Recording_20261205_122247_Chrome.mp4`
shows blue `work` and plain `after` until about 5.7 seconds. The keyboard simultaneously shows
`workafter` and suggests `work after`. On the final Space, at about 5.8 seconds, the draft changes
to plain `wwork after` and the keyboard shows an undo icon. The keyboard likely retained the
word it began after the slash despite Chuck's replacement of `/work` by `work ` at the same caret
offset. The displayed `workafter` is nine characters and the draft `work after` is ten. Replacing
the last nine with `work after ` leaves the original `w`. Chromium describes Gboard's correction
as a deletion followed by a commit in its [Android IME adapter](https://chromium.googlesource.com/chromium/src/+/refs/heads/main/content/public/android/java/src/org/chromium/content/browser/input/ImeAdapterImpl.java).
A Pixel-profile Chrome replay using that inferred deletion and the keyboard's displayed
correction produced plain `wwork after ` and saved it without the invocation. Both a normal Space
and a replacement limited to `after` retained the blue pick and `/$work after `. The replay models
the suspected input range. An actual device input trace is still needed to establish the range
and event order. The cropped frame sequence and `android-keyboard-correction-replay` script and
trace are in `skill-space-investigation/`.

**Distinguishing check.** Capture one on-device reproduction from the suggestion tap through the
final Space. Record
`compositionstart/update/end`, `beforeinput/input` types and data, and the textarea value and
selection on both sides of the first unexpected edit. This isolates whether the keyboard delivers
a replacement over the skill, or the app introduces text after intake. A separate confirmed
paint conflict is in Review findings. Traces are in `skill-space-investigation/`.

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

### Sidecar post-start design review — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Operator-requested late `/review-design` of
[Follow-ups and contextual sidecars](../ready-changes/follow-ups-and-contextual-sidecars.md),
FS-24/TS-15 and the FS-23/TS-16 consumer lifecycle, at `02f769b3` plus the concurrent
retrieval work. Product code, specifications and the change file were kept read-only.
Independent runtime and consumer reviews were integrated and their findings checked locally.

- **Must fix** **SIDECAR-DESIGN-1 — The Codex isolation strategy is overridden before execution.**
  TS-15 §5 relies on `CODEX_CONFIG` read-only/never plus disabled features
  (`internal/runtime/sidecar.go`, `withCodexSidecarIsolation`). In the ordinary configuration
  without a matching custom permission profile or explicit initial mode, packaged Codex ACP
  2.13.0 instead chooses its default Agent mode. Each prompt explicitly sends that mode's
  workspace-write sandbox, on-request approvals and auto reviewer, overriding the overlay.
  Codex 0.172.0 independently offers `apply_patch` for supporting models even with shell tools
  disabled, and auto-approves patches within writable paths, including temporary directories.
  A formulation can therefore modify unrelated temporary files before the private sink rejects
  the answer as `isolation_violated`. Discarding a result does not prevent the effect.
  Verified against staged adapter SHA-256
  `8e2fa1704986953eb8f8175f16f86df188ac653a5af47c2284db498d3b8d7f1a`, matching
  `scripts/release/assemble.sh`; adapter `dist/index.js:44042`, `:44142`, `:46135`, `:56784`.
  Upstream `rust-v0.172.0`: `core/src/tools/spec_plan.rs:1483`, `core/src/safety.rs:106`,
  `core/src/apply_patch.rs:30`. Enforce and verify the effective restriction before any
  model turn; refuse admission when tool effects cannot be prevented. Distinguishing check:
  assert the actual `turn/start` policy and attempt a controlled forbidden patch against a
  protocol/provider harness; no file may change. No live exploit was run.
  FS-24.R3, TS-15.R3/R4/R10; INV §12/§14/§17/§20.
- **Must fix** **SIDECAR-DESIGN-2 — Cleanup loses its original owner before disposal is confirmed.**
  `internal/state/follow_ups.go` retains only the current `gen_session`; supersession moves
  the item out of `running` (`MutateFollowUp`), startup scans only `running`
  (`InterruptFollowUpGenerations`), and retry clears the old handle. A crash after an edit
  or resolve but before disposal leaves an owned child outside restart reconciliation.
  Cleanup also calls `quotaCheckSpec` for the parent's current selection
  (`internal/server/follow_ups.go:461`). After a Codex-to-Claude switch,
  `CleanupQuotaCheckSession` returns success for Claude without deleting the old Codex session.
  Failed cleanup only logs, and the next restart skips the already-interrupted attempt.
  Retain attempt-scoped cleanup identity and the frozen backend/routing independently of
  formulation state until disposal is acknowledged; retries must preserve unresolved cleanup.
  This needs bounded cleanup accounting, not another job engine. Distinguishing check: record
  a Codex child, supersede and crash before disposal, change the parent provider, then restart
  twice and retry. The original child must be disposed with its original authority, or remain
  visibly owed. This is an implementation/ownership gap against the existing design contract.
  FS-24.R3/A2, TS-15.R8/R9, TS-16.R7/R8; INV §4/§9/§23.
- **Must fix** **SIDECAR-DESIGN-3 — Lazy collection identity rejects valid replacement-project agents.**
  TS-16.R1 creates the collection at first use and treats an unbound agent predating it as
  ambiguous when the slug has multiple retained collections. Recreate a project with an old
  retained collection, create a legitimate new agent, then make its first follow-up request:
  `followUpCollectionForAgent` (`internal/server/follow_ups.go:141`) creates the new collection
  after that agent's creation and refuses it as `ambiguous_origin`. Operator capture from
  that agent is refused too. No creation/admission seam records its project incarnation;
  the only origin binding occurs in this lazy resolver. The existing recreation test creates
  the replacement collection before the replacement agent and misses this order.
  Establish durable incarnation membership at agent creation/admission; reserve conservative
  migration refusal for genuinely unproven legacy origins. Distinguishing check: create the
  replacement agent before any follow-up access, verify new collection access succeeds, and
  verify old origins still cannot acquire it. FS-23.R6, TS-16.R1/R4; INV §10/§23.

Review limits / next: static contract and pinned-provider inspection, without new
credentialed runs or product suites. Frozen provenance/revalidation, retrieval, native Codex
admission, live provider/cache evidence and documented desktop Revisit deviations are
already open implementation gates, not additional design findings. `/fix` this unit before
acceptance; the design review is complete with these findings open. No redesign of the
consumer/runtime separation or retained-item model is requested.

#### Follow-ups post-start design review (2026-12-11)

Independent FS-23/TS-16 review at `ec5d5c97`, with concurrent desktop code inspected to
verify the available seams. The findings below extend the same originating review unit.

- **Must fix** **FOLLOWUP-DESIGN-1 — A durable Revisit receipt needs a recoverable operator command.**
  TS-16.R11 defines a caller request ID and a server-side launch reservation, but leaves
  recovery from a lost response and composer reload without an owner. After New agent
  launches and the response is lost, reopening Revisit can submit a fresh ID for the
  same intent and launch again. The current `FollowUpRevisitDialog` keeps both the
  request and launched ID in refs. The existing annotation tray persists its command
  and submitted batch in `annotationStore.ts`. Specify how the reopened UI finds and
  reconciles the original receipt before allowing another launch or delivery for that
  command. Recovery must distinguish a reserved identity from a confirmed launch:
  `launchAgent` writes the agent row before the runtime handshake, and the task launcher
  already passes both reserved ID and generation. Check by dropping the response after
  launch, reloading both browser and server, and reopening the flow. Show the same
  recipient and delivery outcome, or an explicit uncertain state, without a second
  launch or send. FS-23.R5/A4, TS-16.R11/R12; INV §5/§15/§18/§19/§23.
- **Must fix** **FOLLOWUP-DESIGN-2 — Valid items can exceed the Revisit delivery budget.**
  TS-16.R10/R11 freeze a multi-item payload but define no shared admission or representation
  at the delivery boundary. A single valid 8,000-byte description
  (`internal/server/follow_ups.go`) already consumes the annotation mail budget
  (`maxAnnotationMailBytes`, `internal/server/sessions.go`) before its title or links.
  The annotation formatter clips excerpts only and refuses oversized instructions and
  anchors. An operator following the normal Another agent or New agent flow could be
  refused for a saved item or silently receive a reduced payload if the formatter is
  reused literally. Specify a bounded delivery representation with access to full
  authorized evidence, and check aggregate size and count before launch or delivery.
  Exercise maximum-sized valid items and optional instructions against the actual peer
  transport, including a visible, editable refusal for a selection over the limit.
  FS-23.R5/A4, TS-16.R10–R12; INV §8/§15/§16/§19.
- **Must fix** **FOLLOWUP-DESIGN-3 — Removing a project makes its retained collection undiscoverable.**
  TS-16.R4 requires an explicit opaque collection ID once the definition is gone.
  The operator can list using an already known ID, but the design provides no route to
  recover that ID. The current desktop query uses the active project slug
  (`ui/src/api/followUps.ts`), and `chuck follow-up list` requires a project or collection.
  The service's removed-definition error points to a retained collection without a
  discovery seam. An operator returning after project removal or slug reuse can no
  longer find their captures from the ordinary project view or CLI without a previously
  saved ID. Define an operator-only retained-history entry point with distinguishable
  collection identities. Reuse retained archive navigation where it fits. Check by
  removing and recreating a definition with the same slug, then finding and reopening an
  old follow-up from a fresh operator session with no saved IDs while keeping agents
  scoped to their own incarnation. FS-23.R1/R6/R7, TS-16.R1/R4/R12; INV §8/§10/§23.

Review limits: static design and code inspection. Desktop journeys and provider acceptance
remain open. Route these findings with the existing sidecar unit.

### BUG-PHONE-JITTER-1 — phone chat flickers while a long turn runs (2026-12-10) — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

- **Must fix** **BUG-PHONE-JITTER-1** — Report: a 4-second phone recording of agent
  `a_8dc71d` while it was working. Several times a second, the current turn (the latest prompt,
  "Ran N tools" and its image tile) disappears, leaving "Working…" under the previous reply, and
  then returns. The image tile reloads ("Loading image preview…") each time. No logs were
  supplied. **Mechanism confirmed** by a jsdom reproduction. **Probable cause of this incident**:
  the recorded turn holds 1,815 events after its prompt (seq 3804+), more than the 1,500-event live
  window. When View more has been opened, `remote/AgentScreen.tsx` reads the live window
  `since_seq=earlier.anchor`. Once more than 1,500 events follow the anchor, the server sets
  `has_more`. Each new event then advances `liveStart`, so `gap` turns true again. The gap branch
  in `events` (`gap ? []`) drops the whole live window, and the recovery effect cuts `earlier`
  back to `seq <= anchor`. Until the bridge read lands, only history through the anchor renders.
  Every live event repeats the loop, along with a 1,500-event bridge read. This hides the live
  tail rather than preserving contiguous loaded history (FS-20.R13, TS-13.R18). Distinguishing
  check: the skipped regression
  `AgentScreen.test.tsx` “keeps the live tail on screen while a recovered gap keeps sliding
  (BUG-PHONE-JITTER-1)” fails when unskipped. At the hidden moment it shows seq 1 and 1501 (the
  anchor) and not 1502 or later. A second recording (agent `a_f53172`, 7 s at 18:21 UTC on
  2026-12-07, while seq 1931–2003 were written) matches the same mechanism. Its view alternates
  between the newest turn (seq ~1950, "The batches can't be resumed…" plus live thinking) and an
  older state that ends at seq ~470 ("…report back, or in 30 minutes."). That state is older
  history ending at a View more anchor. The count of events after seq ~470 crosses 1,500
  (about 1,460→1,530) during that minute, while their size (about 1.7 MB) stays under the 2 MiB
  cap. No other path drops the tail, because the plain latest window never hides events after
  its start. View more was not confirmed directly: the probable cause rests on this match and
  the reproduction.
  Suggested repair: when a recovered live window slides, keep showing the previous live
  events and append the slid-over span to the bridge. Do not discard the bridge and tail and then
  re-read them. Also check the repair against the three-read recovery limit, which a long turn
  would otherwise exhaust. INV §1/§8.

### SKILL-PICK-DUPLICATE-1 — Android phone skill picker investigation — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

- **Must fix** **SKILL-PICK-IME-1** — The Android Chrome recording reproduces text corruption
  and loss of the selected command on the final Space after `/work` → tap Work → type `after`.
  `AgentScreen.tsx` replaces the focused textarea's token and sets the caret without changing the
  offset in this case. The Android keyboard appears to retain the original word and then applies
  a correction over the selected command. See the probable mechanism and modeled input above.
  Validate a phone acceptance path that updates the keyboard's editing context while preserving
  focus, normal text correction, and the exact command invocation. The distinguishing acceptance
  case is this sequence on Android Chrome with the software keyboard open, including one normal
  text correction after the inserted separator (FS-20.R58/A29, TS-08.R177/R180, INV §§13/17).
  The Android acceptance path now focuses a fresh textarea with the committed value and caret.
  Chromium with a Pixel profile verifies node replacement, focus, caret, the retained blue name,
  and canonical saved draft. Independent fix review found no material defects. Physical Android
  keyboard verification remains open in [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).

  **SKILL-PICK-PAINT-1 repaired.** The active-pick selector now overrides the phone's default
  textarea color. The rendered phone matrix verifies transparent native text under the blue layer
  at 360, 390 and 430px (TS-08.R180, INV §§13/17). The rendered suite went from 41/45 to 45/45.

### CI-QPAUSE-1 — hosted CI fails the question-pause continuation test (2026-12-03) — **Fix model:** difficult — Codex Sol 6.1/6.2 or Claude Opus 5.5.

- **Must fix** **CI-QPAUSE-1** — On `9ca49a5d` (v0.28.0), hosted
  [main CI](https://github.com/AsaphNoam/Chuck/actions/runs/47184007186) failed
  `TestConversationAnswerContinuesQuestionPause` in `internal/server` on both attempts. Both the
  `prompt` and `annotations` subtests fail at `goal_led_input_test.go:181` with “provider prompts
  = 2, want 1”, so the continued visit may reach the provider twice. The test passed in local
  `make test` on `827262f2`, 20/20 locally and 10/10 under `-race` on the v0.28.0 tree. Release CI
  does not run this package's test. The cause is undetermined; diagnose it with
  `/investigate-bug` before `/fix`. Candidate classes: a duplicate dispatch race or a
  test-oracle timing defect (INV §§5/17/19). A passing rerun cannot close it (completion checks).

## Blocked on human

The published `v0.11.0` release body remains empty; its notes are in
[`RELEASE-v0.11.0-notes.md`](../archive/state/RELEASE-v0.11.0-notes.md).
Editing that older release is separate publication work.

## Release record

Latest published version: [v0.28.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.28.0),
tag `v0.28.0` (annotated, `Release v0.28.0`) at `9ca49a5d`. It was pushed with main
(`22d7dc88..9ca49a5d`, 83 commits) on 2026-12-03. `6222231c` refreshed the generated embed
index. Its independently verified coverage is recorded in the receipt (`9ca49a5d`). The release
page body is empty, as for v0.27.0; the notes live in the repository. The installed app was not
changed.
