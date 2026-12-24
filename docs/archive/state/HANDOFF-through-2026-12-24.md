# Handoff archive through 2026-12-24

Units settled between v0.30.0 publication and v0.31.0 preparation, moved verbatim from
[Current position](../../features/HANDOFF.md#current-position) with links adjusted. Not a live queue.

- **Busy count on project tabs (2026-12-24)** — Implemented FS-02.R90/A72 and FS-12.R75/A45 from
  the operator's chosen design: a still number inside a slowly turning amber arc.
  Reviewed; its one finding, the `+n` menu running off screen with long titles, is closed.
  Chromium evidence for the repair is in shared resources `busy-tabs-fix/`.
  All 1,774 UI tests, spec checks, the embedded build and a Chromium pass (four appearances
  at 1024, 1200, 1280 and 1440px, `+n` menu, live updates, reduced motion) passed with fixture
  agents. The script and screenshot are in shared resources `busy-project-tabs/`.

- **Inline launch choices (2026-12-24)** — Implemented FS-01.R65/A47 from the operator's chosen
  mockup: the desktop New Agent modal shows backend, model, effort, Fast mode and persona with
  Advanced closed. All three review findings and
  the three same-cause gaps from the independent fix check are closed; evidence is in shared
  resources `inline-fix/`.
  All 1,769 UI tests, spec checks, the embedded build and a Chromium
  pass (four appearances at 1024px, keyboard, long names, 480px) passed. `persona-journey.mjs`
  passed its Core desktop and phone launches with fake ACP, then stopped in onboarding waiting for
  **Validate & Continue**; that later part and its other appearances did not run. Onboarding was
  not changed here and the cause is not diagnosed. Evidence is in shared resources
  `new-agent-inline/`; mockups are in `new-agent-toggles/`.

- **Resumed factory pass (2026-12-24)** — All 24 USABILITY-SECOND-20261223 findings
  closed in `ce392e71`; all three usability-review units are now closed (53 findings).
  Folder attachment review findings 1–6 closed in `d073908c`, both toolbar findings in
  `45ef12f3`, annotation typing scroll in `7412b05b`, and the Antigravity Steer and withdrawal
  fixture races in `4407f5a3` and `a0d8e918`. Medium units received fresh Codex
  `gpt-6.3-astra` Medium checks. The final UI checks passed 1,766 tests; the last fixture
  repairs passed focused Go checks and failure controls. A broader Go stress run hit disk
  exhaustion, so the final withdrawal repair reused the cache and verified only its fixture.
  No implementation or review unit is currently waiting to start. Remaining findings and
  acceptance gates need the browser, physical-device, provider or permission evidence recorded
  below. Physical Finder drag and live-provider ZIP extraction remain unverified for folders.
  The website stays excluded; nothing was pushed.

- **Antigravity Steer fixture (2026-12-23)** — Closed **AGY-STEER-FIXTURE-1**
  (FS-03.R56/A38, TS-06.R5/R35, INV §§5/17/19). fakeacp's receipt of the
  original prompt now gates Steer, and its prompt-completion gates have a
  five-second deadline. The baseline timed out under `GOMAXPROCS=1`. With the
  repair, a withheld completion marker failed with the fixture diagnostic
  before the package timeout. Independent Codex `gpt-6.3-astra` Medium review
  (`tk_957503138b31cf22`) passed by inspection. Focused default, SQLite FTS5 and
  race-detector runs passed. Closed **AGY-STEER-WITHDRAWAL-FIXTURE-1**
  (TS-06.R5/R35, INV §§5/17). The withdrawal fixture waits for the turn
  admission gate to reopen after `EvTurnEnd`. With `GOMAXPROCS=1`, 8 of 10
  baseline runs refused the next prompt. All 10 repaired runs and all three
  subtests of `TestAntigravityChatSteerProofAndWithdrawal` passed.

- **Annotation typing scroll (2026-12-23)** — Closed **ANNOTATION-TYPE-SCROLL-1**
  (FS-13.R18/R20/R29/A30, FS-02.R66, TS-08.R88, INV §§2/13/17). Textarea measurement
  no longer collapses the visible field. The rendered regression reproduced a
  140px phone jump before the fix and verified repeated typing, focus, growth and
  shrinkage in desktop and phone trays, plus caret reveal in the capped phone
  composer. The independent Codex `gpt-6.3-astra` Medium check
  (`tk_865eebd2771e3859`) passed. Screenshots are in shared resources
  `annotation-type-scroll-fix/`. Physical phone keyboards and Safari remain unverified.

- **Compact icon reader toolbar (2026-12-23)** — Closed both findings from the
  `a36d19b5` review (FS-03.R139/A107, INV §§8/13/17). Cited JSON, CSV and HTML
  keep Source selected and name the unavailable mode in its tooltip alongside
  instructions for opening it. A107 specifies actions for docked chat, Focus file,
  rooms and Project Files individually. All three added tooltip assertions failed
  before the repair. Chromium checked the three cited formats at 1024 and 1440px
  with fixture APIs. Evidence is in shared resources under `compact-toolbar-fix/`.

- **Folder chat attachments (2026-12-23)** — Closed findings 1–6 from the
  `12d023f0` review (FS-03.R86/A65, TS-06.R35, TS-08.R123, INV §§1/7/8/11/13/16/17/19/22).
  Desktop and phone admit dropped items in order through a bounded queue and preserve
  refusal reasons and usable siblings. The independent Chuck check (`tk_68d454082f549a77`,
  Codex `gpt-6.3-astra` Medium) caught a saved-draft restoration race, repaired by gating
  attachment intake until restoration completes. The 1,766 UI tests, focused Go name/size
  validation, spec checks, embed build and diff checks passed. Chromium verified overlapping
  refusals and saved attachment preservation through delayed IndexedDB restore and reload
  with fixture APIs. Capture in shared resources `folder-attachment-refusals.png`.

- **Broad usability review, second pass (2026-12-23)** — Closed all 24 findings in
  [USABILITY-SECOND-20261223](../../features/HANDOFF.md#usability-second-20261223) after independent fix review.
  [Run report](../reviews/usability-review-run-2026-12-23-second.md).

- **Local UI verification (2026-12-23)** — Closed **MAC-MEMORY-1**
  (TS-06.R3–R5/R8, TS-08.R17, INV §§4/5/16/17). Make, the source installer and the
  npm verification commands share a checkout-local lock. Vitest defaults to one fork.
  On macOS, the dependency overlap, interrupted-run retry, serialized embed and full
  UI suite (1,748 tests) passed. The full suite had no overlapping sampled fork
  lifetimes. All owned process groups exited. The independent Codex `gpt-6.3-astra`
  Medium check (`tk_308a8a8119993e1c`) confirmed that the old Make recipe fails
  the dependency-preservation assertion. `make check-specs` and `git diff --check`
  passed. Evidence is in shared resources `mac-memory-1/fix/`. Attribution for the
  November resets remains undetermined. The incident records are in
  `memory-incident-2026-11-29/` and `mac-memory-1/`.

- **Pipeline Stop CLI journey (2026-12-23)** — Closed **CLI-PIPELINE-STOP-1**
  (FS-14.R70, FS-22.A5/A7, TS-09.R12, INV §§5/17). The journey waits for the
  standing stage to start, verifies HTTP 409 for an older positive revision and
  checks that the run state and revision are preserved. It stops with a fresh
  revision and retains the cleanup checks. The built-binary journey passed five
  runs in each Go variant. Reproduction and verification logs are in shared
  resources `cli-pipeline-stop-1/`.

<a id="ui-remote-gaps-1"></a>

- **Successive phone gap recovery (2026-12-23)** — Closed **UI-REMOTE-GAPS-1**
  (FS-20.R13, TS-13.R18, INV §§16/17). Small transcript windows verify the failed
  bridge-read retry and complete, ordered, duplicate-free history after each gap.
  The separate bounded-rebase test passed. A disposable fixture that forces a
  second-gap rebase failed the repaired assertion. Evidence is in shared resources
  `ui-remote-gaps-1/`.

<a id="sidecar-stdin-verify-1"></a>

- **Sidecar stalled input (2026-12-23)** — Closed **SIDECAR-STDIN-VERIFY-1**. The
  fake ACP fixture requires a partial prompt frame before accepting a timeout
  and gives setup three seconds of attempt budget. Both focused Go variants,
  the tagged race check, delayed-start control and adjacent server cleanup checks passed.
  Disabling stdin interruption in an overlay exceeded the disposal bound and failed.
  The independent Codex `gpt-6.3-astra` Medium check (`tk_08ad0aaab4b85ce8`)
  passed. Evidence is in shared resources `sidecar-stdin-verify-1/`.

- **Carried assignment input (2026-12-23)** — Closed **AIR-SETTLE-1**. A silent terminal
  AIR failure now offers deliberate recovery for the exact carried receipt, including after
  startup reconciliation. Provider output and a clean command result preserve submitted
  delivery through cancellation or continuation failure. The independent Codex
  `gpt-6.3-astra` Medium check (`tk_19377f170b42ca32`) found the late-Cancel case, which
  now has a regression test. Both full Go variants, focused race tests, 48 recovery-stream
  UI tests and the FTS5 build passed. Fake ACP verified the path. The original incident's
  provider attribution remains undetermined. Evidence is in shared resources `air-settle-1/`.

- **Phone report links (2026-12-23)** — Closed **PHONE-REPORT-LINK-1**. An absolute
  link under the resolved session workspace opens by its tracked spelling, including
  restored tabs and Reload, and preserves line citations. Paired-route tests verified
  exact-path and no-follow enforcement. Both Go variants, 1,748 UI tests, the
  production build and the independent Codex `gpt-6.3-astra` Medium check
  (`tk_b85a6a532989f485`) passed. Evidence is in shared resources `phone-report-link-fix/`.
  [Investigation](../reviews/phone-report-link-investigation-2026-12-23.md).

- **Usability review guidance (2026-12-23)** — Both provider skills now default
  to product-wide exploration. The [journey matrix](../../features/USABILITY-REVIEW.md) tracks
  coverage by user goal. Reviewers choose their paths and can draw on
  [optional examples](../../features/USABILITY-EXPLORATION.md). Checks are in the commit.
  The open findings below retain their existing owners.

<a id="usability-interactions-20261223"></a>

- **Everyday interactions (2026-12-23)** — `5e73e34a` closes all 21 findings from the
  [browser review](../reviews/usability-interactions-2026-12-23.md).
  The fresh Codex `gpt-6.3-astra` Medium fix check (`tk_7e10451300dd7cb5`) found adjacent cases
  in Revisit feedback, form reuse, provider catalog and Archive state, which the repair addresses.
  Both Go variants, 1,744 UI tests, the FTS5 build, spec and diff checks, focused Go race checks,
  and 16 Chromium checks passed. Evidence is in shared resources `everyday-fix/`.

<a id="usability-wide-20261222"></a>

- **Broad usability review (2026-12-22–23)** — `40e297fe` and `dfa4bebd` close all eight findings
  from the [run report](../reviews/usability-review-run-2026-12-22.md). The independent
  Codex `gpt-6.3-astra` Medium check (`tk_c417ee9169f65902`) found a dispatcher cursor regression
  and a capacity-release ordering case. The repair covers both with dispatcher regression tests.
  Both Go variants, 1,747 UI tests, the FTS5 build, focused Go race checks, fake-provider Chromium
  journeys and the CLI check passed. Evidence is in shared resources `broad-usability-fix/`.
