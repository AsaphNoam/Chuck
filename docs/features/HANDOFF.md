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
The v0.28.0 publication and subsequent CI fixture repair are archived in
[HANDOFF-through-2026-12-13](../archive/state/HANDOFF-through-2026-12-13.md).
Settled ARCH-POST028 and sidecar fixes from the active list are archived in
[HANDOFF-active-settled-2026-12-19](../archive/state/HANDOFF-active-settled-2026-12-19.md).
Prior release state and v0.30.0 preparation are archived in
[HANDOFF-through-2026-12-22](../archive/state/HANDOFF-through-2026-12-22.md).
Follow the selected skill. Archives are not live queues.

## Current position

- **Ubuntu on WSL 2 (2026-12-24)** — All six [review findings](#wsl-review)
  are closed. Both Go suites passed on macOS. The two separate
  [verification findings](#wsl-verification) remain open. The release owner
  has the [Windows acceptance matrix](ACCEPTANCE-GATES.md#wsl-2).

- **Ubuntu LTS releases (2026-12-24)** — All nine findings from the `d72572b7..4226c2d2` review
  are closed. The release owner has the [release gates](ACCEPTANCE-GATES.md#ubuntu-lts-releases),
  beginning with an unpublished hosted run, the first on x64. An ARM64 archive carrying the first
  round of repairs passed `verify-ubuntu.sh` with the final installer on Ubuntu 24.04 and 26.04,
  including the new fake-provider journey. Later Go changes to staging ownership and
  `dashboard start` passed the release and CLI suites on both, built from source. The independent
  Codex `gpt-6.3-astra` High check (`tk_5e0363a1f155727e`) found four findings incomplete. Those
  gaps were repaired, and undoing each repair fails its test. The full FTS5 Go suite passed on
  macOS. The untagged run failed one release fixture, since repaired, and two server tests,
  `TestCoalescedMailProducesOnePromptAndIsNeverReplayed` and
  `TestFormulationStartsWhileOwedCleanupsTimeOut`; both passed 10 of 10 on an idle machine and
  their code is unchanged. Nothing was pushed or published. The README describes Ubuntu
  installation, which works only once a release with Ubuntu assets is published.

- **Chat runtime band (2026-12-24)** — Implemented FS-03.R140/A108 from an operator request:
  styled Backend, Model and Effort dropdowns, and Permissions folded behind the current mode.
  Reviewed with [three open findings](#chat-runtime-review). All 1,778 UI tests, spec checks,
  the embedded build and a Chromium pass
  (four appearances at 1024 and 1440px, keyboard, mouse, a staged switch) passed with a fixture
  agent. No live provider session was used. The script and screenshot are in shared resources
  `chat-runtime-band/`.

- **Busy count on project tabs (2026-12-24)** — Implemented FS-02.R90/A72 and FS-12.R75/A45 from
  the operator's chosen design: a still number inside a slowly turning amber arc.
  [One menu finding](#busy-tabs-review) remains for /fix.
  All 1,774 UI tests, spec checks, the embedded build and a Chromium pass (four appearances
  at 1024, 1200, 1280 and 1440px, `+n` menu, live updates, reduced motion) passed with fixture
  agents. The script and screenshot are in shared resources `busy-project-tabs/`.

- **Inline launch choices (2026-12-24)** — Implemented FS-01.R65/A47 from the operator's chosen
  mockup: the desktop New Agent modal shows backend, model, effort, Fast mode and persona with
  Advanced closed. Reviewed with [three open findings](#inline-launch-review).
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
  [USABILITY-SECOND-20261223](#usability-second-20261223) after independent fix review.
  [Run report](../archive/reviews/usability-review-run-2026-12-23-second.md).

- **Initial factory pass (2026-12-23)** — The everyday-interaction and broad usability units,
  PHONE-REPORT-LINK-1, ARCH-POST029-4, AIR-SETTLE-1, SIDECAR-STDIN-VERIFY-1,
  STOPPED-RECENCY-VERIFY-1, UI-REMOTE-GAPS-1, CLI-PIPELINE-STOP-1 and MAC-MEMORY-1
  are closed on local main through `769269f3`. Remaining findings are evidence-gated:
  ATTACH-WAKE-1 needs the affected tab's
  loaded asset and original response; SKILL-PICK-IME-1 needs physical Android acceptance.
  Older uncorrelated reports await the incident evidence listed below. Signed-in/native/device
  qualification and Antigravity redistribution remain with their existing owners in
  [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md) and **Blocked on human**. The website stays
  excluded. This pass made no push. The new verification lock's Linux path still needs
  hosted or Linux execution; the local MAC-MEMORY-1 evidence covers macOS.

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
  [Investigation](../archive/reviews/phone-report-link-investigation-2026-12-23.md).

- **Usability review guidance (2026-12-23)** — Both provider skills now default
  to product-wide exploration. The [journey matrix](USABILITY-REVIEW.md) tracks
  coverage by user goal. Reviewers choose their paths and can draw on
  [optional examples](USABILITY-EXPLORATION.md). Checks are in the commit.
  The open findings below retain their existing owners.

<a id="usability-interactions-20261223"></a>

- **Everyday interactions (2026-12-23)** — `5e73e34a` closes all 21 findings from the
  [browser review](../archive/reviews/usability-interactions-2026-12-23.md).
  The fresh Codex `gpt-6.3-astra` Medium fix check (`tk_7e10451300dd7cb5`) found adjacent cases
  in Revisit feedback, form reuse, provider catalog and Archive state, which the repair addresses.
  Both Go variants, 1,744 UI tests, the FTS5 build, spec and diff checks, focused Go race checks,
  and 16 Chromium checks passed. Evidence is in shared resources `everyday-fix/`.

<a id="usability-wide-20261222"></a>

- **Broad usability review (2026-12-22–23)** — `40e297fe` and `dfa4bebd` close all eight findings
  from the [run report](../archive/reviews/usability-review-run-2026-12-22.md). The independent
  Codex `gpt-6.3-astra` Medium check (`tk_c417ee9169f65902`) found a dispatcher cursor regression
  and a capacity-release ordering case. The repair covers both with dispatcher regression tests.
  Both Go variants, 1,747 UI tests, the FTS5 build, focused Go race checks, fake-provider Chromium
  journeys and the CLI check passed. Evidence is in shared resources `broad-usability-fix/`.

- [Parallel supervision ideas](../ideas.md#supervising-parallel-work) recorded for discussion.
  Catch me up is the first candidate. The operator can evaluate loop and budget signals against
  existing history before choosing further work. No implementation queued. Docs checks in commit.

- **Release:** [v0.30.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.30.0) published
  on 2026-12-22 at `45f50ed3`. The macOS release workflow passed. Both local Go variants,
  1,737 UI tests and the versioned FTS5 build passed on the repaired product inputs.
  See the [release notes](../archive/state/RELEASE-v0.30.0-notes.md).
- **v0.30.0 publication verification (2026-12-22).** RELEASE-BOOTSTRAP-MODE-1 and
  CI-AGY-CONFIG-1 are closed on main in `4ccae237`. On the released v0.30.0 bytes, `bash install.sh` on
  a 0644 download still fails. `chmod u+x install.sh && ./install.sh` installed 0.30.0 into
  isolated roots, and the README now documents that command. On main, the installer runs its
  lock holder through `bash`, and a piped run removes its temporary copy on every exit. The
  Antigravity consent fixture supplies a disposable `agy`. [Hosted main CI on `4ccae237`](https://github.com/AsaphNoam/Chuck/actions/runs/51011489668)
  passed specs, both Go variants (including `internal/server`), the architecture gate tests
  and vet, closing CI-AGY-CONFIG-1 on hosted Linux. Its only failure was the UI recurrence of
  [CI-FIRSTCHAT-BUNDLE-1](#ci-firstchat-bundle-1--repaired-first-chat-bundle-selection-assertion-2026-12-22),
  an early test assertion repaired in `181256b1`. The [hosted retry on `181256b1`](https://github.com/AsaphNoam/Chuck/actions/runs/51016873884/attempts/2)
  passed specs, both Go variants, the architecture gate tests, vet, UI tests and UI build.
  The standalone website's install command remains a separate item. Evidence is in shared
  resources (`release-v0.30.0-bootstrap-mode-fix/`).
- **Architecture after v0.29.0:** reviewed prepared `150635e0` on 2026-12-22.
  [ARCH-POST029 prepared](#arch-post029-prepared) repairs are in `8c8e39e7`.
  Recovery pagination and retained-history scaling are verified. `302a6e2a` closes
  Switch refusal and rollback verification. See the [receipt](../archive/reviews/architecture/v0.29.0-next.json)
  and [fix evidence](../archive/reviews/architecture/v0.30.0-prepared-fix-evidence.md).
  Only SKILL-PICK-IME-1 has a v0.30.0 waiver. Physical Android evidence remains owed.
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

The Antigravity expansion design is complete. Its [implementation handoff](../ready-changes/README.md)
links the setup change, seven expansion units and their provider acceptance criteria.
- **Antigravity quota design review closed (`084641a5`).** **AGY-QUOTA-DESIGN-1** through **-3**
  are closed as design findings. The [active unit](../ready-changes/antigravity-quota.md)
  completed fixture-backed display and shared recovery verification with fake ACP.
  Live display is unavailable until an isolated candidate proves the bounded passive read,
  ACP account/route equivalence and exact native model-group membership. Known-reset and
  isolated-check recovery each require their own packaged signed-in acceptance.
  The provider qualification operator owns the remaining
  [FS-09.A61 gates](ACCEPTANCE-GATES.md#antigravity-quota-activation).

- **Antigravity Follow-ups design review closed.** Independent [verification](#antigravity-follow-ups-design-verification)
  of `db8946b3` closed **AGY-FOLLOWUP-DESIGN-1** through **-3** from `b60670f4`.
  The [fixture-backed implementation](#generate-follow-ups-in-isolated-antigravity-sessions)
  closed all four product review findings.
  Both production routes remain unavailable pending their own packaged signed-in receipts.
  The provider qualification operator owns the two [FS-09.A63 gates](ACCEPTANCE-GATES.md#antigravity-follow-up-activation).

- **Antigravity terminal lifecycle findings closed.** `02a48ab3` and `3951f814` repaired
  **AGY-TERMINAL-1** through **-5** after an independent fix check. All native operations remain
  unavailable. The provider qualification operator owns the separate [signed-in FS-09.A65 and external-driver FS-07.A12 gates](ACCEPTANCE-GATES.md#antigravity-terminal-activation).

- **Antigravity configuration design review closed.** Independent verification of `48325deb`
  against `fa16b6b6` closed **AGY-FEDERATION-DESIGN-1** and **-3**. Findings **-2**, **-4**
  and **-5** remain closed. `e06294c6` repaired the six
  [implementation findings](#antigravity-configuration-implementation-review) from `aa62a6a2`.
  The provider qualification operator owns the open signed-in Launch and Resume gate.
  [Design verification handoff](#antigravity-configuration-design-review) ·
  [FS-09.A66 gate](ACCEPTANCE-GATES.md#antigravity-configuration-activation)

- **Antigravity bundled runtime design review closed.** Independent verification of `ef9b8b6a`
  against `56cbb7c8` closed **AGY-DISTRIBUTION-DESIGN-2**. **-1** remains closed. The
  [fixture implementation review](#antigravity-distribution-review) closed four findings after
  an independent fix check (`d2800104..5580ccbb`). **AGY-DISTRIBUTION-STATE-1** closed by
  operator decision after independent verification of `b3d0026f`. Exact-artifact redistribution,
  native updater and write protection, and signed-in qualification remain open.
  [Design verification handoff](#antigravity-bundled-runtime-design)

## Active change

<a id="run-chuck-in-ubuntu-on-wsl-2"></a>

[Run Chuck in Ubuntu on WSL 2](../ready-changes/wsl-support.md) is implemented,
[reviewed and repaired](#wsl-review)
(FS-10.R34–R37, TS-06.R45–R47, TS-01.R55). Ubuntu 24.04 and 26.04 ARM64
passed the WSL marker, installer and dashboard fixtures. The release owner
owes [A20–A21](ACCEPTANCE-GATES.md#wsl-2) with the Ubuntu release artifacts.

<a id="ship-chuck-on-ubuntu-lts"></a>

[Ship Chuck on Ubuntu LTS](../ready-changes/ubuntu-support.md) is implemented, reviewed and
repaired (FS-10.R30–R33/A17–A19, TS-06.R40–R44). The release owner owes the hosted x64 run,
desktop, SSH, signed-in provider and Mac
[gates](ACCEPTANCE-GATES.md#ubuntu-lts-releases).

[Offer an explicit bundled Antigravity runtime](../ready-changes/antigravity-distribution.md)
implemented in `bf0c00cb..e3e46456`. The [fixture review](#antigravity-distribution-review) is
closed. The release owner owes redistribution and artifact evidence. The provider qualification
operator owns the [updater, write protection and signed-in gates](ACCEPTANCE-GATES.md#antigravity-distribution-activation).

Desktop stopped-agent recency (`428e1b85`, FS-02.R45/A28 and FS-12.R37/A13): `/fix` closed
STOPPED-RECENCY-1 and -2 in `9caf9dd8..18403184` and repaired the phone transcript-refresh
check ([closure](#desktop-stopped-agent-recency-review)).

<a id="connect-native-antigravity-configuration"></a>
<a id="antigravity-configuration-implementation-review"></a>

[Connect native Antigravity configuration](../ready-changes/antigravity-federation.md)
closed **AGY-FEDERATION-1** through **-6** from `aa62a6a2` in `e06294c6`.
Disposable-tree and fake-ACP fixtures checked archive preservation under running, status and
applied-identity write faults, cancellation, exit and changed setup at commit. They verified
Switch refusal with the original generation still live, report and watch ownership across
scope changes, project archival ordering for consent, and fixed diagnostics in logs and the
desktop and paired-phone transcripts. Chromium verified pending and failed binding lookups,
retained form input on Retry and an inherited launch.

The independent fix check (Codex `gpt-6.2-sol` High, Fast off, task `tk_cd11e121da52d172`)
confirmed **-2**, **-4** and **-5** and found three residual defects in **-1**, **-3** and **-6**.
The reviewer's reproductions passed after the repair. Offline reindex retained the admitted
selection after an injected resume-marker write failure. Both complete Go variants, the focused
FTS5 race checks, 1,703 UI tests, embedded build and diff check passed. The existing stopped-recency
finding format blocks the spec check, so the default and FTS5 Go suites ran directly.
Evidence is in shared project resources
under `antigravity-federation-fix/`. The provider qualification operator owns the
open [signed-in FS-09.A66 Launch and Resume receipts](ACCEPTANCE-GATES.md#antigravity-configuration-activation).

<a id="supervise-antigravity-terminal-sessions-and-hooks"></a>

[Supervise Antigravity terminal sessions and hooks](../ready-changes/antigravity-terminal.md)
is claimed after independent design closure in `a3ef6fe6`. The first slice carries the recorded
driver and native ID into Switch rollback, and shares owned teardown between Stop and abrupt
exit. The FTS5 Switch/server fixture set, focused race checks, terminal package and spec checks passed. The rollback
fixture observed the exact requested driver at the runtime boundary while using a disposable PTY.
The second slice records the actual driver in session metadata and uses it for Resume unless
explicitly overridden. Both terminal Switch directions and Launch/Resume preflight refuse Antigravity
with the projected reason. Isolated FTS5 HTTP verified the two catalog items, zero source change
on refusal and Stop after loss of eligibility. State, index and terminal package checks passed.
The startup slice reserves view ownership and binds the proved group before releasing the
bootstrap. Isolated PTY and driver fixtures exercised failed binding and running writes,
retirement, recovery before driver reply, interrupted Switch checkpoints, and the native root
and approval sequence. FTS5 focused server and terminal tests passed. Chromium captured the
disabled Launch, Switch and Resume controls. The desktop Launch fixture verified two Antigravity
items with different verdicts and a Resume receipt that supplies no Launch authority. All 1,690
UI tests passed. The iTerm2 race fixture now holds the unadmitted bootstrap while recovery checks
its machine mark. Its earlier premature fixture cleanup removed the view before the check. Three
repeat race runs and both terminal package variants passed. Full verification found an unused
generation-blind store writer left after teardown moved to a generation-scoped deletion.
The corrected state, index and terminal packages passed under FTS5. Both complete Go variants
passed in package batches with 15-minute package deadlines, and the focused FTS5 race checks
passed. A substituted executable at the same path was refused before the bootstrap permit.
Evidence is in shared resources (`antigravity-terminal/`).
Independent review of `a3ef6fe6..80d80785` raised **AGY-TERMINAL-1** through **-5**. `02a48ab3`
repaired them. The independent fix check (Codex gpt-6.2-sol high, Fast off, task
`tk_31afb4baa757eeef`) confirmed -1 and found eight defects in -2 through -5, which `3951f814`
repaired: identity-write and transcript-record archive restore, exec confirmation through a
close-on-exec FIFO, exact terminal-to-chat target ID, cross-item/primer refusal, preflight
selection binding, per-model/driver projection with the saved driver, and recovery publication
order. Every new regression fails with its repair reverted. Both Go variants, focused race checks,
1,693 UI tests and `make dist` passed. The FTS5 suite hit the known CLI-PIPELINE-STOP-1 race once.
Production evidence stays empty; fixtures qualify no live operation.
The provider qualification operator owns the [signed-in route gates](ACCEPTANCE-GATES.md#antigravity-terminal-activation).

<a id="support-antigravity-chat-controls-and-coordinated-work"></a>

[Support Antigravity chat controls and coordinated work](../ready-changes/antigravity-chat-coordination.md)
completed the isolated implementation in `6117342d..0b7426f5`. Fake ACP verified Steer
withdrawal and queue delivery, one host-owned idle successor, an uncertain lost reply, forms,
scoped activity and the model's attachment limits. The existing First Edit fixture verified
the retained local resource link and ordinary file-tool instructions. Chromium exercised
pending Stop, timeout feedback, Retry and terminal settlement through the desktop and
paired-phone handlers.

The scoped MCP fixture used the inventory sent on launch and again on wake. It refused
unbound, delayed and repeated reports, including after same-generation reassignment and on
a later turn with the same handle. Cancellation and exit retired pending approvals.
After a lost reply, a reopened store retained one result and recovered its release and
dependent. Shared mail, stage, standalone report and room checks passed.

Both Go variants, the focused FTS5 race suite, 1,689 UI tests and the embedded build passed at
implementation. Evidence and desktop and phone screenshots are in shared project resources
(`antigravity-chat-coordination/`).

**AGY-CHAT-1 and AGY-CHAT-2** from `c1faf2f1` closed together in `c1b92ea8`.
Qualified Stop settles after the correlated terminal event appends and syncs. Injected append
and sync failures preserve the running state and return bounded feedback. A repeated Stop
sends no provider request after terminal evidence arrives. The independent fix check (Codex
`gpt-6.2-sol` High, Fast requested, Chuck task `tk_9494ad31359b56df`) found that reload exposed
a complete but unconfirmed terminal line. The repair fences desktop and paired-phone hydration
at the journal boundary, verified while live and after detach.

Fake ACP received the structured file-report request with a current offer and received ordinary
input without it after withdrawal at the write slot. A delayed report from the previous turn
was refused. Ordinary file references and approvals passed. Both complete Go variants, the focused
FTS5 race checks, 11 Stop UI tests, the build, spec checks and `git diff --check` passed.
Evidence is in shared resources (`antigravity-chat-coordination-fix/`).
The provider qualification operator owns the
open [signed-in A56 and A64 checks](ACCEPTANCE-GATES.md#antigravity-chat-control-and-coordination-activation).

<a id="generate-follow-ups-in-isolated-antigravity-sessions"></a>

[Generate follow-ups in isolated Antigravity sessions](../ready-changes/antigravity-follow-ups.md)
closed **AGY-FOLLOWUP-1** through **-4** from `f2b8e9ed` in `11dc09dd`.
Fake ACP verified that an unconfirmed native prompt ends with one dispatch and no
publication. A definite pre-prompt refusal can fall back after cleanup. Deadline and
cancellation barriers preserved the raw capture. A late parent append continued the same
attempt on independently qualified fresh using the frozen prefix, while an Edit fenced it.
Crash fixtures held initialize in the worker and the reconciler, then verified exact local
teardown on restart with a second home's scratch present.

The independent fix check (Codex `gpt-6.2-sol` High, Fast requested, Chuck task
`tk_2823e6e8f148caaa`) found that an ordinary Send could advance the head between the final
check and commit. The fix holds the origin's turn lock for both. The regression passed
with the lock and failed in an overlay that removed it. Both Go variants, the focused
FTS5 race checks, spec checks and the embedded build passed. Evidence is in shared
project resources under `antigravity-follow-ups-fix/`. The provider qualification operator
owns the two open [FS-09.A63 gates](ACCEPTANCE-GATES.md#antigravity-follow-up-activation).

[Clone, fork and edit Antigravity conversations](../ready-changes/antigravity-history.md)
closed AGY-HISTORY-1 through -4 from `6c817576`. The independent check (Codex
`gpt-6.2-sol` high, Fast requested, Chuck task `tk_544d6eaeb266cba0`) confirmed earlier Fork
and exposed adjacent cleanup, SSE hydration and task-release gaps. Follow-up fixtures verified
that pending cleanup fences Resume and Switch, restart preserves newer selections, SSE hydration
refreshes stopped availability, and task release republishes the actions. Fake ACP verified
candidate disposal, source and draft retention, no replacement dispatch before commit, and
ordinary approvals. Chrome verified earlier Fork after a failed head and the stopped Resume
guidance. Evidence and screenshots are in shared project resources (`antigravity-history/`).
The provider qualification operator owns the four open
[FS-09.A62 gates](ACCEPTANCE-GATES.md#antigravity-history-activation).

[Display Antigravity quota and recover interrupted work](../ready-changes/antigravity-quota.md)
has a verified display slice. The runtime fixtures exercised exact model membership, route and
generation changes, stale observations, count-only zero and a fake ACP advertisement with zero
quota calls. The HTTP/SSE fixture exercised publication and loss of attribution. Chrome captured
desktop details, phone details and the bar, grouped project rings and the stopped fallback in
shared resources (`antigravity-quota/`). All 1,686 UI tests passed and the embedded FTS5 build
passed. The recovery slice persists the source selection and route, checks them before wake and
before original-work admission, and uses the existing task/room settlement. Fake ACP observed one
dispatch and one confirmed notice per admitted chat. Missing or changed proof, a receipt from the
other route, and an accepted cancellation during Resume each dispatched zero original turns.
The race checks passed for the Antigravity fixtures, room continuation, cancellation, restart and
ordinary approval. The full suite exposed two stale quota fixtures. The legacy migration fixture
now reapplies all quota schema upgrades, and the room restart fixture checks the provider boundary
already recorded atomically by room admission.
The final projection check also rejects a repeated group ID across different native models.
Both Go variants of `make test` and `make build` passed on the finished source.
AGY-QUOTA-1 through -3 are closed. Stopped legacy episodes resolve
the Resume provider before wake, and isolated-check readiness requires exact Antigravity
selection and settled disposal. Chromium showed the long group label and quota values fitting
at 360px and 1024px, with the phone Stop and composer actions reachable. The independent fix
check passed (Codex `gpt-6.2-sol` High, Fast requested, Chuck task `tk_3893a4681421f88f`).
Both Go variants, the focused race suite, the embedded build and 1,686 UI tests passed.
Evidence is in shared project resources
(`antigravity-quota-fix/` and `antigravity-quota-independent-check/`).
The signed-in and device gates remain in
[ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md#antigravity-quota-activation).

Native rewind Edit and cursor Fork from here: NATIVE-REWIND-1 through -4 are fixed and passed
the independent fix check. Slice 4 waits on the packaged Claude/Codex receipts and the rendered
desktop Edit journey in [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md). The Codex
`default_mode_request_user_input` precondition and credentialed question checks remain
in [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).

ACP adapter refresh: the five ACP-REFRESH findings from `e534cbbd` closed in `d372f364`
after an independent fix check. Credentialed FS-09.A57–A59 acceptance remains owed in
[ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md); implementation review is complete.

Answer agent questions: the seven QUESTION findings from `fd5ff4ef` closed in `d8ca0017`
after an independent fix check. Subsequent question findings ARCH-POST027-2/-3/-7/-8
also closed; the [architecture receipt](../archive/reviews/architecture/v0.27.0-next.json)
records the verification. Credentialed provider and paired-device acceptance remain owed in
[ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).

<a id="five-message-chat-queue"></a>

Five-message chat queue: **Fixed (2026-12-19).** CHAT-QUEUE-1 through -4 are closed. The
independent fix check (Codex Sol 6.2 High) confirmed CHAT-QUEUE-3 and identified follow-up
defects in draft ownership and receipt recovery. The resumed repair verified those follow-ups
and retained FS-03.A103's last-save rule for actual edits. Evidence is in shared project
resources (`five-message-chat-queue/fix-check/README.md`). The native paired-device gate in
[ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md) remains owed.

[Set up Antigravity and select models](../ready-changes/antigravity-setup.md): AGY-SETUP-1
and AGY-SETUP-2 are fixed. The independent check (Codex `gpt-6.2-sol` High, Fast requested)
confirmed scoped sign-in through HTTP and the CLI, and found that a later full advertisement
could leave withdrawn modes visible. After repair, the independent HTTP fixture returned empty
mode choices and rejected stale selections locally on start and resume. The ordinary approval
fixture passed. Evidence is in shared project resources (`antigravity-setup-fix/`).
Credentialed provider qualification and packaged physical Mac acceptance remain separate in
[ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).

[Follow-ups and contextual sidecars](../ready-changes/follow-ups-and-contextual-sidecars.md)
is in progress.
- **Done.** Runtime sidecar routes (TS-15): the Claude native fork, live-verified 2026-12-10;
  the same-model fresh route on both providers; fallback; and opt-in probes in
  `internal/runtime/sidecar_live_test.go`.
- **Done.** Follow-up backend (TS-16.R1–R8): migration 86, a project `follow_up_token`, the
  scoped service, a formulation worker on `RunSidecar`, the `/api/follow-ups` routes, four
  agent tools and `chuck follow-up`.
- **Done (2026-12-11).** Slice 3, desktop (TS-16.R9–R11): the file-viewer Follow-ups tab, the
  project modal, right-click capture and the Revisit composer. Revisit runs through a
  collection-scoped server receipt (migration 88, `POST/GET/DELETE /api/follow-ups/revisits`),
  which fixes FOLLOWUP-DESIGN-1 and -2. Retained collections are listed by
  `/api/follow-ups/collections`, `chuck follow-up collections` and the Archive page, which fixes
  FOLLOWUP-DESIGN-3.
- **Card alignment (2026-12-12).** Matched the Make disclosure icons, action positions,
  typography and spacing. The same-content Studio comparison in project resources
  (`followups-card-comparison/comparison.png`) uses fixture responses. Checked four
  appearances, 1024px chat, keyboard disclosure and selection clearing. Specs and embed
  passed. The full suite had one split-text assertion failure, corrected and verified
  with all 34 follow-up tests.
- **Presentation (2026-12-11).** Follow-ups now follows the Figma Make `src/follow-ups`
  composition: title/action rows, full-width descriptions, compact source chips, grouped
  project list and sectioned capture/Revisit dialogs. Capture uses the existing Radix Select
  with paged targets. Chuck semantic theme tokens remain authoritative. All 1,620 UI tests,
  spec checks, presentation checks and UI/embed build passed. Isolated fake-ACP Chromium
  captures at 1440px/1024px and all four project appearances are in project resources under
  `followups-fidelity`; these verify frontend presentation, not live-provider delivery.
- **Fixed (2026-12-11).** FOLLOWUP-REVIEW-1–9 and FOLLOWUP-DESIGN-1–3 passed the independent
  fix check, closing the sidecar post-start design review unit. Isolated Chromium and fake
  ACP recovered a settled Revisit after losing its response and restarting Chuck, with one recipient and one mail. Chromium also exercised
  an archived event locator, saved evidence for an edited file, and a later page with unchanged
  canonical counts. Capture added a source to an item beyond the first page. Evidence is under
  `follow-ups-desktop-fix` and `followup-desktop-fix-render` in project resources.
- **Acceptance (2026-12-11, `135d6695`).** FS-23.A2–A4 passed at the exercised boundaries.
  Chromium covered archived evidence and no wake, cross-project refusal, reload and generation
  recovery, concurrent edit feedback, all three Revisit destinations, and same-slug collection
  discovery. A dropped successful launch response and an injected post-launch mail failure
  each recovered to one mail for the reserved agent after restart. Signed-in Claude and Codex
  received 8,000-byte clipped payloads and read the full items. Claude received two maximum-text
  items in one send. Codex read a full item with 20 sources after all 2,000 instruction characters
  reached the recipient. Oversized refusal preserved an editable draft. All 24 focused FTS5
  state/server tests, `make check-specs` and `git diff --check` passed. The run report in shared
  project resources (`desktop-followups-acceptance/README.md`) records the fixture and evidence limits.
  FOLLOWUP-ACCEPTANCE-1/-2 are fixed and passed the independent fix check (2026-12-11). A native
  fork fenced out by a parent append or busy parent now completes the same attempt on the fresh
  route from the frozen prefix; an Edit, rewind or selection change stays stale (TS-15.R2). A
  pending tray annotation opens Follow-ups from its excerpt by pointer, context-menu key or
  Shift+F10 and is copied without being sent (FS-23.R2, TS-16.R9).
- **Acceptance rerun (2026-12-12, `759f5a40`).** The remaining rendered FS-23.A1 /
  TS-16.R12 capture gate passed in desktop Chromium against the FTS5 build with fake ACP.
  Right-click and Shift+F10 preserved the pending file annotation and copied its excerpt,
  anchor and instruction with the separate follow-up note. The parent replied during the
  native hold. Across browser reload and release, the five original captures completed
  without Retry, with one fresh-route publication for the held passage on its original
  attempt. Screenshots and the receipt are in shared project resources
  (`desktop-followups-capture-rerun-759f5a40/README.md`).
- **Fixed (2026-12-12).** PROJECT-FU-1–4 passed the independent fix check, closing the Project
  Follow-ups attribution review unit. Project-view creates name the project with the chosen
  chat. A committed request still replays, but otherwise admission requires a running,
  unarchived chat bound to the project's current collection. The list response returns a read-only
  `origin_agents` roster, so a chat from a replaced project with the same slug is never offered.
  A chat that stops while its form is open leaves the form blocked, with its text kept. Drafts
  outlive their group's last item. The Revisit summary counts only actual origin chats. Evidence
  is from fake ACP and MSW; live-provider delivery remains unverified.
- **Done (2026-12-11).** TS-15.R3/R4: the Codex native route via the new codex-acp
  ephemeral-fork patch, plus attempt-scoped read-only retrieval (`/mcp/sidecar`,
  `search_conversation`/`read_conversation`) with an exact-name sink allow-list. Follow-up
  formulation grants retrieval on the transcript prefix at admission. Live runtime probes
  passed on both native forks, both fresh routes and retrieval on both providers (TS-15 §5).
- **Fixed (2026-12-11).** SIDECAR-RETRIEVAL-1–5 passed the independent fix check. The grant
  ends with the attempt's context and closes its own MCP sessions. Reads report sequence
  clipping. Search passages are page-bounded and the prefix fold is cancellable. The sink
  trusts only each provider's adapter-assigned tool identity. Known limits that predate the
  fix: Codex refuses parallel retrieval approvals as uncorrelated.
- **Done (2026-12-11).** TS-15.R1/R5 freeze and revalidate origin provenance and use one
  folded transcript prefix for excerpts and retrieval. SIDECAR-PROVENANCE-1/2/3 are repaired
  and independently checked. Admission reads the settled revision in one SQLite snapshot,
  retained annotation quotes inherit a historical marker from their superseded transcript
  anchors, and the warm probe requires successful retrieval of a withheld checksum.
  FS-24.A2 passed through credentialed process restarts and stale completion injection on
  both providers, with fake ACP evidence for busy-parent and unavailable-native paths.
  The tightened FS-24.A1 live run passed on both providers on `6028d8d3` (Codex on its third
  run, after one search-free answer and one uncompacted parent). See [TS-15 §5](../specs/tech/TS-15-contextual-sidecars.md#5-deviations--open-decisions).

## Resolved decisions

- **HTML preview navigation (2026-12-21):** Keep sandboxed links. After an in-frame navigation,
  use Tab then Escape, Close or the backdrop. [Review evidence](#shared-user-file-reader-review).
- **v0.29.0 downgrade (2026-12-21):** Application rollback preserves the database. The v0.29.0
  dashboard may be used with compatible state. A home migrated beyond that version's support
  requires returning to a compatible release. [Review evidence](#antigravity-predecessor-state-compatibility).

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

- Antigravity terminal: FS-01.R15 and FS-07.R2 describe the shipped Claude-only matrix.
  When the planned R97 exception is activated, reconcile those clauses with the qualified
  Antigravity routes. FS-09.R26 already distinguishes chat support from terminal eligibility.

- Sidecar post-start review (2026-12-10): FS-24's Claude provider paragraph and TS-15 §5's
  opening feasibility language predate the private Claude fork receipt later in TS-15.
  Reconcile those statements when updating the implementation specifications. This is a
  page-only note; the tool-bearing warm-parent/cache and retrieval acceptance gates remain owed.

- Annotations sidebar Figma Make refresh (2026-12-10): desktop `AnnotationTray` now uses
  source cards, an overall-instruction disclosure, segmented recipients and transcript switches.
  Styling is isolated in `annotation-drawer.css`; agent chat and room annotations keep their
  existing presentation. FS-13.R22 / TS-08.R53 updated. Verification: 141 UI test files
  passed (1583 tests, 1 skipped), style contract passed, `make embed` passed. Rendered desktop,
  recipient, overall-instruction, collapse and narrow views used an isolated Vite browser with
  stubbed API responses; no live-provider claim. Evidence lives in project resources under
  `annotations-evidence/`. Reviewed; ANN-SIDEBAR-1/-2 fixed and closed 2026-12-11.
  Follow-up: header now offers direct Discard all via a labeled trash icon. Send and
  enabled switches use the theme primary/primary-ink pair; recipient segments and draft
  count use neutral surface/text tokens. Browser verification passed across Core,
  Sky & Grove, Studio and Boring Night, including hover text and direct discard.
  Updated full suite: 1582 passed, 1 skipped, 1 failed in the untouched phone
  `AnnotationDelivery.test.tsx:165` because it expects an Annotate button on an assistant
  bubble; the current phone implementation deliberately excludes bubble rows from that button.
  Style/spec checks and embedded build passed. Theme screenshots: `annotations-evidence/theme-*.png`.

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

Earlier: none. The operator removed the standalone website on 2026-12-22. Reconciliation against
the landed review and fix commits confirmed that the ready-change summaries for native
rewind, ACP refresh and agent questions were stale. Their implementation reviews are complete;
remaining acceptance and native-rewind slice 4 work are recorded separately above and in
[ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).

## Confirmed investigations

### QUOTA-PROGRESS-1 — Continuing and recovery while work resumes (2026-12-24)

**Confirmed under the previous requirements.** Desktop screenshot of Small Design
Touchups showed “Quota reached / Continuing…” and “Send recovered message”
while Claude was working. macOS, installed CLI 0.30.0 (`45f50ed3`), dashboard
build unverified. For `a_04b35f` the dashboard logged a quota refusal on turn 14
at 13:48 UTC+2. Its original request `bba031be…` remained `unknown` on the
same quota chain. At 14:31 transcript events 1912–1914 show assistant output,
Chuck's notice and more output, followed by tool calls. At 14:42 turn 15 was
still busy, with provider start and notice confirmed but no successful finish.

**Operator-approved change.** Hide the recovery offer only for uncertain input
owned by automatic continuation, including checks, waits and retries. Restore it
on failure or unavailability. Confirmed progress clears the banner on desktop
and phone, while successful completion settles the input (FS-01.R42/R44/R50,
FS-03.R100, TS-03.R60/R74/R99, INV §§1/5/8/15/17/18/19). Independent review
caught lost-response retries directing the person to resend. The HTTP test
also exposed replay cancelling the schedule. Both now preserve the pending
request and its continuation. Three focused race runs passed.

**Reopened after review** with [one replay finding](#quota-progress-review).
At implementation, all 1,782 UI tests, the production UI build, embedded
build, spec checks and untagged Go suite passed with the installed runtime
override unset for Go. All FTS5 packages passed except the unrelated credential
probe below, which passed separately. Chromium with a fake provider verified
waiting, resumed work, reload and completion. Screenshots and harness are in
shared resources under `quota-progress-1/`. No live agent was used.

### IDLE-QUEUE-1 — Idle chat shows a queue notice (2026-12-24)

**Confirmed, working as specified.** Operator reported “message delivered into queue”
on each Send to idle Codex chat `a_0f2681` (macOS, installed CLI 0.30.0
`45f50ed3`, dashboard build unverified). Read-only state showed idle chat with
assignment `tk_03f7f14149df011e` waiting on running child `tk_050ac4108f639794`.
Idle describes the current turn. The assignment stays open (FS-16.R3).
Dashboard logs at 14:02, 14:08, 14:11 and 14:27 UTC+2 show four prompt requests
queued against that waiting assignment. All four matching receipts reached
`submitted` in 10–27 ms. No live test message or lifecycle action.

`internal/server/queued_input.go` retains Send for the assignment's next turn
(FS-14.R100, TS-10.R29). `useInputDelivery.ts` showed a three-second desktop
toast on that acceptance even if submission follows immediately (FS-03.R48/R50).
The exact client display was unobserved. No subsequent change to either path
through `a53ba977`. The isolated Go test
`TestPromptToWaitingAssigneeIsDeliveredByContinuation` and 88 Composer and
useInputDelivery tests passed in the working tree. The operator subsequently
requested suppression for fast handoffs. Desktop now waits 300 ms for matching
delivery or a complete queue read before showing the notice. The four new
Composer cases caught the immediate toast before the change. All 91 focused
tests passed afterward. See [desktop queue review](#idle-queue-review) for repairs.

### CI-FIRSTCHAT-BUNDLE-1 — repaired first-chat bundle selection assertion (2026-12-22)

Closed locally the trivial/easy test defect confirmed in `18c5788d`. After **Use Chuck bundle**,
the R62 default replaces the automatic Codex preselection in a passive effect one commit after
the Claude option is enabled. `FirstChatSetup.test.tsx` read the value synchronously at that
intermediate commit when React's scheduler yielded, as on hosted CI runs
[49077455834](https://github.com/AsaphNoam/Chuck/actions/runs/49077455834) and
[51011489668](https://github.com/AsaphNoam/Chuck/actions/runs/51011489668). Both tests now wait
for `claude`. The form-input and one-backend request assertions are unchanged. The forced-yield
regression is unskipped. Before the change, it failed 3 of 3 with `codex`; after it, the file
passed 5 of 5. Product code is unchanged. [Hosted CI on `181256b1`](https://github.com/AsaphNoam/Chuck/actions/runs/51016873884/attempts/2)
passed all 10 tests in `FirstChatSetup.test.tsx` and the full UI suite and build. Evidence is in
shared resources (`ci-firstchat-bundle-1/`).

### ANN-RECIPIENT-OVERFLOW-1 — repaired another-agent annotation footer overflow (2026-12-20)

Closed the trivial/easy unit investigated in `67856213`. Long native-select options forced
the desktop footer's auto grid column wider than its tray, clipping New agent and switches.
The footer now uses a bounded column and its select can shrink within that column.
FS-13.A10 adds rendered long-recipient coverage for R18/R20/R22 (TS-08.R53, INV §§13/17).
Phone selects already have a zero minimum and full width; room trays use the older flex
layout rather than this redesigned grid. Those sibling paths were inspected, not restyled.

Pre-fix Chromium reproduced a 330px column inside 254px of available space with New agent
not hit-testable. The repaired source passed seven pointer/geometry cases: agent docked
1024×900 and 1600×1000, dashboard overlay 1280×720, short 1024×600 and all four skins.
Both the reported label and a much longer option fit; all target choices, switches and Send
remained reachable. The dashboard fixture required scrolling its card into the viewport.
Shared resources `annotation-recipient-overflow/regression.mjs`, `regression.json` and
`fixed-annotation-recipient.png` retain the checks and screenshot; API calls were mocked.

Checks: `npm run build` (including style contract), `make -o ui embed`, `make check-specs`
and `git diff --check` passed. Full `npm test`: 1,704 passed, one existing UI-REMOTE-GAPS-1
failure; the whole unchanged AgentScreen file then passed 106/106. That separate recovery
finding remains open. No independent check is required at this unit's trivial/easy band.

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

### Hosted Antigravity withdrawal test — single failure (2026-12-22)

[Attempt 1 on `181256b1`](https://github.com/AsaphNoam/Chuck/actions/runs/51016873884/attempts/1)
failed `TestAntigravityChatSteerProofAndWithdrawal/withdrawn` at `antigravity_chat_test.go:82`
with `runtime: a turn is already in flight`. Attempt 2 passed both runtime suites on the same
commit. The cause of the first failure remains unconfirmed. Keep the run evidence for a focused
investigation if the failure recurs.

The same fixture's early next-prompt race was subsequently reproduced on an unchanged
baseline and repaired in `a0d8e918` (AGY-STEER-WITHDRAWAL-FIXTURE-1). It now waits for
prompt settlement after the turn-end event. This closes the reproduced fixture defect;
the original hosted attempt has no timing trace establishing exact incident attribution.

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

## Antigravity quota design verification

Closed **AGY-QUOTA-DESIGN-1**. TS-04.R131 traces the selected `ProviderExecutable` from
`providerLaunchLayer` through launch composition to ACP. It requires a bounded standalone
read, positive account/route equivalence across auth rebind and an exact native ID join to
one model group. Lost attribution clears the old projection, even with a read in flight.
Stopped views use attributable memory or show unavailable, with zero provider calls.
The isolated Darwin arm64 `agy` 1.5.20 probe matched the recorded binary hash and reproduced
identical 3,511-byte generic stderr help with status zero. Google documents standalone
`agy usage --json` from 1.5.22 and excludes Gemini API-key sign-in.
[Google model quota reference](https://antigravity.google/docs/cli/commands/usage/)

Closed **AGY-QUOTA-DESIGN-2**. R131 qualifies terminal exhaustion on the current root
turn before using the existing classifier and `ObserveOwnedQuota`. It requires applicable
reset evidence for all blocking windows and keeps R96/R111 precedence. An optional snapshot
can fill absent reset evidence or defer to a strictly later qualified reset. A separate check
needs provider-enforced isolation, the same selection, a typed target-model result and exact
cleanup or proven non-persistence. Uncertain evidence holds for attention. Existing limits
apply, including reset plus 60 seconds and the hourly, six-check chain allowance.

Closed **AGY-QUOTA-DESIGN-3**. R131 extends the check-ready selection guard in
`internal/server/quota_dispatch.go` to both recovery paths. The durable episode binds the
source selection and owner, with revalidation before wake and again after Resume at the
original-work admission boundary. Accepted controls invalidate the claim and refused
controls preserve it. Restart and late callbacks follow TS-10.R43/R47 with exact cleanup
and no replay of uncertain delivery. The fixture matrix asserts dispatch count and current
chat, task, stage and room ownership. R117 ordinary approvals still apply, including when
a Chuck tool's origin is ambiguous.

FS-20.R64/R66 and TS-03.R85 now refer to the planned group projection. Design review is complete.
Fixture-backed work can cover the shared API/SSE projection, all four displays and disabled
fallbacks, plus the shared recovery guards and settlement through fake ACP. The signed-in
provider contracts for display, terminal exhaustion, reset and isolated check remain open in
[Acceptance gates](ACCEPTANCE-GATES.md#antigravity-quota-activation).

<a id="antigravity-history-design-review"></a>

## Antigravity history design verification

Independent review of `88ecf821` against `e8ac4997` closed all four findings in the Clone,
Fork and Edit design (FS-09.R94/A62, TS-04.R132).

Closed **AGY-HISTORY-DESIGN-1**. TS-04.R132 intersects qualification for the exact
executable, interface and auth scope with live support and current source evidence. The same
route decision informs projection and direct admission, with a recheck at the executing peer.
Fresh start, Resume, reconnect and withdrawal republish support. Clone and latest-reply Fork
share the head route. Earlier Fork has its own point and proof. Both Edits retain the native
fork advertisement prerequisite and separately require original-context replacement or
conversation-only rewind with read-back, respectively.

Closed **AGY-HISTORY-DESIGN-2**. The lifecycle claim and idle-turn fence preserve the frozen
prefix through publication. The provider must prove a stable successful native head. A child
must belong to the attempt, be distinct from existing sessions, and pass boundary, frozen
setup, fresh MCP and effective model checks on final open. The durable attempt owns cleanup
across a lost reply or restart. Delete requires proved ownership in scope. Unresolved cleanup
holds retries, and a lost publication response resolves to the committed child on refresh.

Closed **AGY-HISTORY-DESIGN-3**. Each historical profile uses one qualified point format.
The proof binds the source, active selected turn, complete native prefix and final child,
including trailing tools. FS-09.A62 independently checks retained and excluded context with
identical replies and injected cuts on both sides of the target. Missing or stale proof
withholds that action while the other routes retain their own eligibility.

Closed **AGY-HISTORY-DESIGN-4**. Antigravity reuses the R127 reservation and R69 receipt,
with qualified same-session load that positively distinguishes the complete uncut and cut
boundaries. A definite refusal or proved uncut history restores Edit again/Discard with zero
replacement submissions. A proved cut commits one revision. Ambiguity holds the reservation
and admits zero input. Restart reconciles running chats, Resume reconciles stopped chats,
and a sent rewind survives Stop or Cancel. A lost replacement acknowledgement belongs to the
ordinary receipt and requires explicit recovery.

The [implementation unit](../ready-changes/antigravity-history.md) exercises the four routes
with independently qualified test profiles. Head Clone/latest-reply Fork and first-message
Edit use neither a historical point nor rewind. Earlier Fork and later Edit verify complete
native boundaries through fake ACP, state and HTTP.

Native activation remains gated per route under
[FS-09.A62](ACCEPTANCE-GATES.md#antigravity-history-activation). An isolated, initialize-only
probe of the installed Darwin arm64 `agy` 1.5.20 on `acp --process-per-session` returned ACP v1
load, resume, list, close and additional directories. Fork and AIR `sessionRewind` were absent.
The release notes identify head fork (1.5.23) and per-turn fork (1.5.28) candidates. Those
documented features still need the R132 interruption and final-session proofs. The CLI's
transcript mode documents conversation-only rewind. An ACP write and read-back contract
remains unproven. The provider qualification operator owns the four packaged signed-in receipts.
[CLI changelog](https://antigravity.google/docs/changelog/?tab=cli) ·
[ACP sessions](https://antigravity.google/docs/ide/extensions/acp/#sessions) ·
[CLI conversation management](https://antigravity.google/docs/cli/conversations/)

## Antigravity Follow-ups design verification

Independent review of `db8946b3` against `b60670f4` (FS-09.R95/A63, TS-04.R133).

- Closed **AGY-FOLLOWUP-DESIGN-1**. At design review, the type-only `SidecarRoutes` and shared fresh guard
  in `internal/runtime/sidecar.go` gave Antigravity neither route. R133 requires independent
  native and fresh receipts and admission checks at allocation and prompt. The resolved executable
  must reach the shared isolated launcher and match the bound executor, ACP interface, profile and
  account scope. The allocated session must confirm the exact effective model before prompting.
  Receipt withdrawal or an executable, account or model mismatch fences the affected route.
- Closed **AGY-FOLLOWUP-DESIGN-2**. At design review, the `sidecar_cleanups` record started at the returned
  session ID and the worker cleared rows by attempt. R133 requires an allocation reservation
  before the provider call, positive child ownership under the creating scope and durable
  settlement per allocation. Verified non-persistence or correlated, idempotent disposal can
  settle a lost reply. A source-ID echo confers no deletion authority. Definitive absence must
  exclude delayed allocation. The worker hands owed cleanup to the reconciler, and uncertainty
  blocks retry and fallback. Native settlement precedes the fresh reservation.
- Closed **AGY-FOLLOWUP-DESIGN-3**. The local Follow-ups revision, session and byte-head checks
  still fence stale delivery. R133 additionally requires the provider-bound complete source cut
  through the tool tail, tied to the exact private child under a lifecycle fence or atomic provider
  snapshot proof. The result rechecks native head eligibility. A busy or advanced parent can use
  independently qualified fresh execution over the frozen prefix after settlement. Edit, rewind
  and selection or generation replacement make the attempt stale.

The review cleared implementation of the fake-ACP, state and HTTP matrix using the Follow-ups
worker, isolated sink and cleanup ledger. It allowed independently qualified bounded retrieval
or excerpt-only execution. The [review unit](#generate-follow-ups-in-isolated-antigravity-sessions)
records the implemented profile and fixture evidence.

Production activation remains blocked on separate packaged signed-in **fresh** and **native**
[FS-09.A63 receipts](ACCEPTANCE-GATES.md#antigravity-follow-up-activation). The recorded Darwin
arm64 `agy` 1.5.20 initialize-only baseline advertised close and lacked fork. Google documents
ACP fork from 1.5.23 and per-turn fork from 1.5.28. Provider-enforced isolation, effective model,
and disposal across a lost allocation reply and restart remain unproved for both routes. The
native route also owes complete child context and independent lifetime proof. The provider
qualification operator owns both gates. [CLI changelog](https://antigravity.google/docs/changelog/?tab=cli) ·
[ACP sessions](https://antigravity.google/docs/ide/extensions/acp/#sessions)

## Antigravity chat controls and coordinated work design verification

Independent source and fixture review of `8a3f1444` against `8730d7da` (Chuck task
`tk_4ed270fd1d9d4781`) closed two design findings for the
[waiting change](../ready-changes/antigravity-chat-coordination.md). Planned FS-09.R96/A64
and TS-04.R134 close the remaining ordinary task report finding as verified below.

- Closed **AGY-CHAT-DESIGN-1**. R134 requires operation-specific proof tied to the selected
  executable and ACP contract plus a current advertisement at projection and admission.
  Validated inbound frames have their own negotiation and scope. The shared fixtures verified
  zero Steer calls with missing proof, queued delivery without a Steer advertisement, a single
  host-owned idle successor and the uncertain receipt after lost acknowledgement. Antigravity
  still uses the generic artifact check in `internal/backend/adapter.go`; the stronger rule
  is implementation scope. Keep command snapshots replace-only, attachments bound to the
  executing session/model and inline skill syntax gated on a real project task.
- Closed **AGY-CHAT-DESIGN-2**. R134 carries the issuing generation and normalized target
  from the Stop projection to HTTP and the captured transport. It requires current running and
  stoppable eligibility at dispatch and independent evidence for the provider address and
  terminal carrier. Acceptance starts a bounded wait. One correlated terminal event settles it;
  refusal or expiry preserves the last reported state. The two fake-ACP negative controls
  reproduced Stop reaching a non-stoppable activity and a reused raw ID stopping its replacement
  on current source. The positive acceptance, correlated event and refusal fixtures passed.
- The **AGY-CHAT-DESIGN-3** repair names the durable mail activation, stage result/cleanup gate
  and current room turn with published judge synthesis. Shared fixtures passed for mail wake
  and lost wake reply, task cancellation and restart, stage result publication and restart,
  room judging and stale exit, and preserving a borrowed agent's private turn. The ordinary
  report boundary required the additional repair below. R117 sends ambiguous Antigravity tool
  identity through ordinary approval. The title-only, approve/deny/cancel, child permission and host human
  decision fixtures passed. Scoped HTTP caller identity remains independent of provider approval.

The implementation owner can start the isolated FS-09.A64 matrix using the existing ACP, chat,
task, stage and room seams. This includes inbound event handling,
qualification and withdrawal at both control boundaries, current-target Stop on desktop,
phone and API, and approval and post-commit interruption through the existing owners.
Focused backend/runtime, FTS5 state and FTS5 loopback server checks passed. The negative
controls were overlays. Logs are in shared project resources under
`antigravity-chat-coordination-design-verification/`.

The provider qualification operator owns the open [packaged signed-in FS-09.A56 gate](ACCEPTANCE-GATES.md#other-gates)
and the separate [FS-09.A64 receipts](../specs/features/FS-09-backends.md#expanded-antigravity-support)
for real project skill invocation through coordinated work, including an unrelated approval,
and for each optional native operation on the selected executable and negotiated ACP contract.
Production activation requires those receipts.

### AGY-CHAT-DESIGN-3 closed

Independent review of `1c0a7ffc` against `2873139b` (Chuck task `tk_5d9ba303ff272686`)
verified planned FS-09.R96/A64 and TS-04.R134 against the existing registration, assignment
confirmation, permission and result paths. The baseline fixture showed why agent and launch
generation alone are insufficient when a borrowed runtime takes another assignment.

- The host selects strict admission for the lifetime of the authenticated registration,
  including between assignments, and borrows only a strict registration for this route.
  The confirmed assignment supplies the existing handle and originating `execution_turn`.
  R117 relays the ordinary approval decision for the original invocation. Provider
  qualification must prove exact argument preservation and no delivery on denial or cancel.
- The shared acceptance path resolves the supplied binding and holds the live turn fence
  through the result transaction. It refuses unbound, superseded, cancelled and already
  settled reports before result, release or dependent effects. An older turn also fails
  when a later turn retains its handle. A current report commits its result and cleanup
  intent together, so recovery can finish release after a lost reply or restart.
- TS-10.R31 keeps handle-less standalone reports outside the strict route and retains the
  stage contract. Focused FTS5 state, scoped MCP and fake-provider tests passed for existing
  execution-turn, stage-result, standalone compatibility and ordinary approval guards.
  `make check-specs` and `git diff --check` passed for the handoff closure.

The [fixture-backed implementation](#support-antigravity-chat-controls-and-coordinated-work)
covers the scoped MCP boundary, including same-generation reassignment after approval,
a later turn under the same handle and durable result, release and dependent assertions.
The provider qualification operator owns the open signed-in FS-09.A56/A64 checks before activation.

## Antigravity terminal design verification

Independent review of `c1df4047` against `8bdfe963` (Chuck task `tk_7e298d66691a2899`)
closed all five design findings under FS-09.R97/A65 and TS-04.R135.

- **AGY-TERMINAL-DESIGN-1 closed.** Display and admission share a verdict for the selected
  item, effective provider and actual driver on Launch, Resume and both Switch directions.
  The lifecycle owner rechecks proof before teardown and binds the start to those identities.
  Omitted drivers default to xterm for new terminal targets. Resume and terminal-to-terminal
  Switch inherit the saved or current driver. A65 checks output on each driver's own surface.
- **AGY-TERMINAL-DESIGN-2 closed.** The shared LaunchSpec feeds a provider-owned profile with
  effective input and hook evidence. The current Antigravity adapter has no terminal hook
  arguments and the shared terminal argv uses Claude flags. R135 requires launch-scoped
  hook admission, separately scoped authority for any approved coordination, ordinary
  terminal approvals and mailbox exclusion.
- **AGY-TERMINAL-DESIGN-3 closed.** One bounded, authenticated startup candidate joins proved
  process ownership and effective inputs before the root ID commits. This fences the current
  SessionStart overwrite path. Resume and each Switch direction require exact native
  acknowledgement. One correlated root prompt resets budgets once. Correlated approval,
  completion and interruption evidence owns status across multiple model invocations.
- **AGY-TERMINAL-DESIGN-4 closed.** Target and exact-source restoration preflight precede
  Cancel/Stop. The claim spans teardown, startup and rollback. A rolled-back response requires
  confirmed restoration of the source interface, actual driver, frozen inputs and native ID.
  Failed restoration preserves history and exposes its stage and any unresolved ownership.
- **AGY-TERMINAL-DESIGN-5 closed.** A generation reserves the exact view before opening it and
  durably binds view and group proof before child execution. The existing bootstrap reports
  proof and execs immediately, so the fixture work must exercise the new admission gate.
  Shared teardown retires registration and retains actionable ownership across partial writes,
  leaderless groups, uncertain view cleanup and restart until cleanup is proved.

The [implementation unit](../ready-changes/antigravity-terminal.md) can proceed with synthetic
receipts, fake provider events, isolated PTYs and driver fixtures. The scope includes shared
preflight, exact rollback and cleanup, API and desktop eligibility, and startup, hook, archive,
turn and restart behavior. Convert the two deliberate failure probes into passing regressions.
The probes reproduced that rollback changes the recorded `tmux` selection to `xterm` and
that abrupt exit settles without calling driver close. Focused FTS5 Go and 55 mocked UI
checks cover the shipped baseline. Rerun logs are in shared project resources under
`antigravity-terminal-design-review/verification-c1df4047/`. `make check-specs` and
`git diff --check` passed.

**Native activation remains blocked.** The pinned Darwin arm64 CLI 1.5.20 evidence leaves
launch-scoped hook loading, additive persona, root prompt and approval correlation, and
exact resumed identity unproved. Google's hook reference documents `rootConversationId`
from CLI 1.5.22 and a model-call `PreInvocation`. Its CLI reference documents session-only
settings overrides, while hook discovery lists workspace, global and installed-plugin files.
Every live route remains unavailable until the provider
qualification operator records packaged signed-in A65 receipts for the exact provider,
driver and operation, with both Switch directions checked separately and FS-07.A12 for
external drivers. [Hook reference](https://antigravity.google/docs/hooks/?tab=cli) ·
[CLI flag reference](https://antigravity.google/docs/cli/reference/)

<a id="antigravity-configuration-design-review"></a>

## Connect native Antigravity configuration — design verification

Independent documentation review of `48325deb` against the residual cases in `fa16b6b6`
closes the design review. This handoff supersedes the pending review status in the
[ready change](../ready-changes/antigravity-federation.md). Fixture implementation can start.

- Closed **AGY-FEDERATION-DESIGN-1**. Desktop New Agent defaults to **Use connected configuration**,
  omits `model` for that choice and sends the catalog key for a deliberate selection of the
  default. The shared composer preserves omission through catalog composition. A stale displayed
  binding revision refuses at admission, including after unlink, and the form keeps unrelated
  input. The fixture traces distinct override, catalog and inherited IDs from the desktop request
  to fresh readback from the same ACP session. Google's schema describes a saved display label
  and fallback when the label is unavailable. The design requires a unique, available mapping
  for the executing route, version and account, then a matching readback. Only an absent field
  or empty string permits a fresh inherited default without a label match. Missing, ambiguous,
  unavailable or mismatched proof refuses before a turn can dispatch (FS-08.R39–R41/A15,
  TS-03.R22, TS-04.R136, TS-07.R22/R24, INV §§8/17/20/24).
  [Desktop defaults](../../ui/src/features/launch/NewAgentModal.tsx#L138) ·
  [Launch request](../../ui/src/features/launch/NewAgentModal.tsx#L272) ·
  [Execution choice](../../internal/server/launch.go#L390) ·
  [Provider settings schema](https://antigravity.google/schemas/v1/settings.json)
- Closed **AGY-FEDERATION-DESIGN-3**. Apply and Reset use `set_model_override` with the current
  binding revision. A successful edit renews that revision and the refresh owner while preserving
  the manifest's source approval identity and ordinary Resume's frozen choice across restart.
  `connect` consumes current preview consent on commit, preserves the override and renews source
  approval even for identical inputs. A session frozen under the prior approval then requires
  **Resume with latest setup**. The existing catalog lock fences backend incarnation and binding
  revision before preview reads, at token issuance and through Connect commit. Deletion or retarget
  retires the incarnation even for an unbound item. Both catalog insertion and item creation assign
  a fresh incarnation, so reused IDs and types cannot inherit consent. The fixture plan covers
  held reads and tokens, competing edits, the Connect-versus-override race, failed manifest writes
  and restart (FS-08.R38/R39/A15, TS-03.R22, TS-07.R21–R23, INV §§5/15/23).
  [Apply/Reset](../../ui/src/features/settings/ConfigSourcePanel.tsx#L246) ·
  [Bind request](../../internal/server/config_sources.go#L173) ·
  [Source manifest](../../internal/config/sources.go#L17) ·
  [Catalog replacement](../../internal/server/config_handlers.go#L656) ·
  [Backend creation](../../internal/server/backend_create.go#L119)

**AGY-FEDERATION-DESIGN-2** remains closed. TS-07.R20 and TS-04.R136 replace the
separate path check and read with scoped handles and common bounded bytes for parse and
fingerprint. The matrix checks user-only opens, A-to-B scope, root/component/file substitution,
links and non-regular entries, malformed/oversized input, budgets, cancellation and unproved
discovery. An omitted project supplies no project authority.
[Existing reader seam](../../internal/configsource/security.go#L21)

**AGY-FEDERATION-DESIGN-4** remains closed. FS-08.R42 and TS-07.R23 give successful and failed
resolutions the same owner and order check, including cache, watches and publication. The matrix holds results
across unlink, identical rebind and a newer request, checks first-failure repair after bind and
restart, and races revoke against a start while preserving already-admitted sessions.
[Existing manager](../../internal/configsource/manager.go#L157) ·
[Watcher refresh](../../internal/configsource/watch.go#L138)

**AGY-FEDERATION-DESIGN-5** remains closed. FS-08.R41, TS-03.R22 and TS-07.R24 require a shared
allowlisted report and fixed diagnostics, evidence-gated model controls, and the existing phone policy.
The sentinels cover success and failure, cache and snapshot output, events and logs. The existing
remote route guard denies source routes. [Refresh response seam](../../internal/server/config_sources.go#L336) ·
[Remote route guard](../../internal/server/remote_routes.go#L163)

The review traced refusal, retry, restart and startup cleanup through the planned contracts and
existing ownership seams. The provider qualification operator still owes packaged installed Launch
and Resume evidence for inherited and overridden models, including actual scope and precedence,
fresh model readback and native file preservation. Bound native execution stays unavailable pending
the applicable [signed-in FS-09.A66 receipt](ACCEPTANCE-GATES.md#antigravity-configuration-activation).
[ACP route](https://antigravity.google/docs/ide/extensions/acp/) ·
[Customization discovery](https://antigravity.google/docs/customization-discovery/?tab=cli)

<a id="antigravity-bundled-runtime-design"></a>

## Antigravity bundled runtime design verification

Independent design verification on 2026-12-20 compared `ef9b8b6a` with the residual finding
in `56cbb7c8` and traced the tagged `v0.29.0` code at `79bd249a`.
**AGY-DISTRIBUTION-DESIGN-2 is closed at design level.** This satisfies the pending review in
the [ready change](../ready-changes/antigravity-distribution.md). The requirements stay planned.

**Per-target evidence.** `darwin-arm64` is the sole Chuck release target under FS-10.R1,
TS-06.R13 and `internal/release/layout.go`. Google publishes CLI `1.6.1`, build
`5833254750781440`, at storage generation `1797617392446287`. The official installer text
maps Darwin and arm64 to the updater manifest. The pinned archive returned HTTP 200 and
106,988,835 bytes. Offline streaming inspection matched the manifest's SHA-512
`d520f3b82986213f36b05220ce6fd4b249b4d41a5ac6b18de3db81631d79bbb6cf996550ebe74e7c46c638e11e9e01a3af05a9d95c375df4be956aac4c961e78`.
Its sole member was the regular executable `antigravity` (0755, 300,404,064 bytes), with a
64-bit Mach-O ARM64 header and SHA-256
`dac8e7543ff4327494157505beac2f0ceb9f4f36c8a2040a7508da451c3c202f`.
The temporary download was removed. Version provenance comes from the Google manifest and
changelog. Runtime behavior and sign-in for this build remain unqualified. The repository's
installed `agy` 1.5.20 discovery receipt covers a different binary.
[Installer text](https://antigravity.google/cli/install.sh) ·
[Updater manifest](https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/darwin_arm64.json) ·
[Pinned archive](https://storage.googleapis.com/antigravity-public/antigravity-cli/1.6.1-5833254750781440/darwin-arm/cli_mac_arm64.tar.gz?generation=1797617392446287) ·
[CLI changelog](https://antigravity.google/docs/changelog/?tab=cli&version=1.6.1) ·
[Installed discovery receipt](../ready-changes/antigravity-quota.md).

**Inclusion blocked for `darwin-arm64`.** The Google Antigravity terms incorporate Google's
universal terms, whose downloadable software clause gives personal, non-assignable use rights
and prohibits distribution, subject to applicable overrides. The FAQ permits an unmodified
runtime through supported interfaces such as ACP. The reviewed terms and Chuck records supply
no redistribution grant for the CLI binary. The release owner needs an applicable grant for
the exact target and artifact before real assembly. Other macOS architectures, Linux and Windows
are outside the Chuck release scope. [Antigravity terms](https://antigravity.google/terms/) ·
[Google software terms](https://policies.google.com/terms?hl=en#toc-software) ·
[Supported third-party use](https://antigravity.google/docs/faq/).

**AGY-DISTRIBUTION-DESIGN-1 verified at design level.** The `v0.29.0` reader and validator
accept schema 2, an absent or Installed `provider_mode`, and the backend `env` map. Its Settings
schema retains string env entries, and `BackendsEditor.tsx` carries them through both same-row
edits and whole-catalog saves. `handlePutBackends` checks the full-catalog ETag before atomically
writing the document. Removing a row removes its env. The revised TS-04.R138 projects only a
matching Antigravity row marker on return, strips it from supporting API env and child env,
retains the choice on omitted mode, and clears it on explicit Installed or row removal. Invalid
markers get row-specific repair guidance. Supporting writes reconcile an uncertain publication
before acknowledging or starting a probe. Legacy Settings shows the marker and legacy children
can inherit it. FS-09.R101/A69 cover disclosure and the real predecessor read/save/return journey,
including delete/recreate, stale writes and persistence faults. The fixture journey remains owed.

**Predecessor command and first activation.** The tagged shim execs `current/bin/chuck` and
the wrapper resolves the physical release root before execing `libexec/chuck`. The legacy
`update --rollback` holds `install.lock`, checks that the old `previous` directory exists and
writes `current` before `previous`. For an update, `InstallWithLock` reaches `StageArchive`
before pointer or shim publication. `StageArchive` requires the extracted internal
`manifest.json` before it checks the same-version destination. With only `runtime-manifest.json`
in the supporting archive, the legacy updater refuses before either pointer changes, including
when a same-name directory already exists. The external manifest and `libexec/chuck` entrypoint
let the supporting bootstrap reuse the checksum and locked `release install` handoff. The
incoming verified Chuck binary owns initial activation and seals the separate effective pair
before publishing the shim. [Tagged shim](https://github.com/AsaphNoam/Chuck/blob/79bd249a/internal/release/wrapper.go#L20-L55) ·
[Tagged rollback](https://github.com/AsaphNoam/Chuck/blob/79bd249a/internal/release/pointers.go#L64-L91) ·
[Tagged stage ordering](https://github.com/AsaphNoam/Chuck/blob/79bd249a/internal/release/stage.go#L19-L64) ·
[Tagged layout check](https://github.com/AsaphNoam/Chuck/blob/79bd249a/internal/release/manifest.go#L13-L31) ·
[Tagged bootstrap](https://github.com/AsaphNoam/Chuck/blob/79bd249a/scripts/release/install.sh#L207-L232)

**Downgrade and return.** With the fixture Bundled release current and the predecessor previous,
the retained writer verifies the predecessor baseline and records both pairs before publication.
If interrupted after `current` changes, both raw effective pointers temporarily select the
predecessor. Ordinary commands then run the predecessor while `update` still reaches the
verified writer outside either version root. The writer or supporting installer observes the
committed predecessor identity under lock, sets `previous` to the Bundled release, and reports
recovery without applying the requested move. A later explicit rollback can return to an intact
Bundled release. Changed retained bytes or conflicting same-version archive or directory bytes
refuse before either pointer or writer selection changes. Legacy pointer edits cannot change the
sealed effective pair. The installer restores the shim from the sealed record if needed.
[FS-10.R28/R29](../specs/features/FS-10-macos-installation.md) ·
[TS-06.R38/R39](../specs/tech/TS-06-build-test.md#2-design--constraints)

**Dummy acceptance.** FS-10.A16 and the ready-change plan specify the actual tagged stable
command before cutover and writer dispatch after downgrade, with dummy release components and
local archives. The checks cover intact return, altered retained bytes, both forms of
same-version conflict and idempotent verified reuse. They read the raw partial pair, then
independently check the settled pair and writer identity from disk through stable-command and
outer-installer recovery. Recovery faults, a lock contender and a stale writer exercise ownership.
The installer reports recovery only and does not start the dashboard. Expected identities come
from the prepared fixtures. The fixture runs are implementation acceptance and remain owed.
[FS-10.A16](../specs/features/FS-10-macos-installation.md#5-acceptance-criteria) ·
[Fixture scenarios](../ready-changes/antigravity-distribution.md#how-we-will-know-it-works)

**Provider qualification.** Supporting writers have a defined verifier
from assembly through staging, reuse, rollback and process admission. The physical release root,
archive-verified identity, protected directory entries and exec handoff address path replacement.
Qualification requires a real background update opportunity, explicit update attempts on every
reachable native route, effective suppression after every child env layer, and a real macOS
write boundary through driver handoff and updater helpers. Installed keeps its own updater.
Unavailable saved Bundled refuses before exec even with Installed present. Switch preflights
target and source restoration before generation teardown and uses the frozen source on late
failure. If exact restoration cannot be proved, the archive survives with an explicit recovery
failure. These are design checks under FS-09.R99/A67, TS-04.R137, TS-06.R38 and INV §6.
[Provider updater documentation](https://antigravity.google/docs/cli/troubleshooting/) ·
[Explicit CLI update](https://antigravity.google/docs/cli/reference/).

**Fixture qualification.** Reuse `providerexec`, Settings' provider section and the existing
`PackageRelease`/`StageArchive` admission flow. The direct Antigravity resolver currently ignores
mode, `providerLaunchLayer` has its own Installed-only branch, and `providerRuntimeFor` gates
bundle availability on an override key. Route these through one verified per-release selection
and compare markers in Settings checks, `chuck auth`, model import and qualified usage, ACP and
terminal starts (including Resume and Switch rollback). The source changes only on an explicit
save and applies to subsequent starts. Existing lifecycle and operation-specific receipts still
govern sessions, composition, fan-out, messaging, turns, reconciliation, hooks and teardown
(INV §6). An unavailable saved Bundled choice remains visible and repairable. Its request
refuses before starting a process even when a working `agy` is discoverable. Keep omitted mode
Installed and keep readiness observations tied to the selected executable. Exercise sparse PATH
and existing user PATH layers. The physical wrapper root already pins a running dashboard to its
release across pointer changes.

Extend manifest and layout admission together. Legacy manifests and installed-only packages
without the component remain valid. A declared component must match the recorded target, version
and verified executable bytes. Reject undeclared, absent, wrong-architecture or altered managed
payloads before publishing bundle availability or changing `current`. Check both assembly and
shared package/install/update paths, including reuse of an existing directory, an interrupted or
competing update, and rollback to both an old manifest and a known bundled release. Verify the
operator's executable, settings and fake sign-in sentinels survive every transition. Actual
Keychain access, auth/home compatibility and preservation of native sign-in in both switch
directions remain owed in separately authorized pinned-provider qualification. Keep credentials
provider-owned and outside archives. [Google CLI authentication](https://antigravity.google/docs/install/?tab=cli).

**Next owner.** Engineering can start fixture implementation. Its acceptance scope is the real
predecessor catalog and stable command journey, package and pointer checks, Settings and resolver
admission, and lifecycle checks with Chuck-owned dummy binaries and archives, fake ACP and
disposable homes.
The release owner still owns exact-artifact `darwin-arm64` redistribution authorization before
real assembly. The provider qualification operator still owns separately authorized exact-build
updater and write-protection evidence, plus packaged signed-in home/session compatibility and
operation-specific receipts before real routes are enabled.

**Independent review checks.** Static comparison of `ef9b8b6a` with `56cbb7c8` and tagged source
at `79bd249a`. `git diff --check` passed. `make check-specs` still reports the two existing
`STOPPED-RECENCY-VERIFY-1` formatting errors (finding prefix and fix-model mapping).

## Review findings

<a id="quota-progress-review"></a>

### QUOTA-PROGRESS-1 — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Reviewed `36bce30c`. The three focused Go tests for live progress, interruption
settlement and recovery availability passed, as did 94 UI tests across QuotaBanner,
ChatPanel and useInputDelivery. Shared resources contain the failing HTTP reproducer
`quota-progress-1/review_replay_test.go` for package `internal/server`.

1. **Must fix · medium · FS-01.R42/R43, FS-03.R100, TS-03.R99, INV §§15/17/19.**
   In `internal/server/quota_controls.go`, `quotaControlHandler` exempts only
   `quotaPending` responses from schedule cancellation. Have fake ACP stream output
   before the quota refusal (`FAKEACP_PROMPT_REJECT_AFTER_OUTPUT=1`), lose the
   original response, then repeat the same prompt and request ID after scheduling.
   Output proves consumption, so `writeAttachmentAcceptance` in `attachments.go`
   returns 202 sent/submitted. I observed one provider prompt and the schedule
   changing from scheduled to cancelled. Work will never resume automatically.
   The existing replay test covers only unknown delivery. Carry replay identity
   independently of delivery status through prompt, recovery, Steer and Send now
   responses. Assert the same episode and revision survive replay, including
   replay of an older accepted request, while a fresh manual Send still supersedes
   pending automation.

<a id="inline-launch-review"></a>

### Inline launch choices — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Reviewed `d72572b7`. All 45 NewAgentModal tests passed. Chromium at 1024px in four
appearances confirmed keyboard selection, focus and fit. Full configured labels follow
FS-01.R37/R65 and long names wrapped. Shared resources `inline-review/check.mjs`
reproduces findings 1–2 with fixture catalogs via the launch options Retry button.
Annotations, follow-up revisit and Think Tank participants and judges share this modal.

1. **Must fix · medium · FS-01.R65/A47, INV §§1/8/17.** In
   `ui/src/features/launch/NewAgentModal.tsx` the backend reset effect also runs when
   `backendEntry?.default_model` changes. Remove selected default Sol and make Luna
   the default on refetch. Chromium switched the draft to Luna, which Launch would
   submit without a deliberate change. The removal test deletes only a nondefault.
   Separate initial hydration and deliberate backend changes from catalog updates.
   Verify the removed model stays checked as unavailable, and changing only the
   catalog default preserves an explicit model, effort and Fast mode.
2. **Must fix · medium · FS-01.R65, FS-09.R61, INV §§3/8.** In the same modal,
   `offerEffort` gates the entire effort track and the submitted value. Select Medium,
   then remove all levels from the model on refetch. Only “No effort setting” remains
   and Apply changes can erase the saved effort in a Think Tank draft. Removing just
   Medium while Low remains correctly shows Medium as unavailable. Preserve visible
   unavailable state even at zero levels, keep unsupported options out of launch
   requests and test explicit recovery in both launch and edit flows.
3. **Worth fixing · easy · FS-01.R65, INV §8.** The Runs with branch checks
   `backendsData` before `backendsError`. After a successful load, a failed refetch
   retains cached data, hiding the failure and catalog Retry. The existing 503 test
   starts empty. Test a successful load followed by a 503 and recovery. Show the
   refresh failure alongside retained choices and preserve the draft through Retry.

<a id="busy-tabs-review"></a>

### Busy count on project tabs — **Fix model:** trivial/easy — cheapest advertised capable model.

Reviewed `229e3873`. All 14 ActiveProjectNav and VisualMatrix tests and the ChatPanel
keyboard overflow test passed. Chromium fixtures covered four appearances at 1024, 1200
and 1440px, keyboard access, two hidden counts totaling 14 and reduced motion.
Scripts and screenshots are in shared resources `busy-tabs-review/`.

- **Must fix** — BUSY-MENU (easy, FS-12.R39/R58/R75, FS-02.R90, INV §13).
  In `ui/src/styles/features/shell.css`, the right-aligned `.project-nav-menu` grid sizes
  to its longest title. Busy padding adds 20px. At 1024px with five long tabs, hide
  “Research” followed by 55 Ws and “Zed” under +2. With Zed busy, starting work in
  Research moves the menu's left edge from x=2 to x=−18 (`edge.mjs` checks the reverse).
  The underlying unbounded width also affects idle titles. With a valid 120-character
  title, Zed's name disappears entirely while its ring still reads 12 (`long1024.png`).
  Bound the menu to available space, allow rows to shrink and ellipsize the title
  while preserving the full accessible name. Verify both names remain identifiable
  beside their rings through live updates at 1024px.

<a id="chat-runtime-review"></a>

### Chat runtime band — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Reviewed `40056a41`. All 75 ChatPanel and PermissionModeToggle tests passed. Independent
Chromium checks used fixture APIs in all four appearances at 1024 or 1440px. Pointer
selection folded Permissions and returned focus. Three must fixes for `/fix` follow.

- **Must fix** — BAND-FOCUS (medium, FS-03.R88/R140/A108, INV §8, INV §13, INV §17).
  In `PermissionModeToggle.tsx`, Tab into Auto and press ArrowRight. Disabling the
  pending fieldset drops focus to the body. After success all five modes remain open
  but another arrow and Escape no longer reach the group. Retain keyboard focus through
  settlement, including refusal, without stealing it back after deliberate navigation.
  Verify consecutive arrows then Escape in Chromium. The test dispatches Escape directly
  to a radio, bypassing actual focus.
- **Must fix** — BAND-EFFORT (medium, FS-03.R47/R140, TS-08.R55, INV §1, INV §8, INV §17).
  `ChatPanel.tsx` (303, 418–440) shares staged and live effort. Start at Low with a
  Medium model default, choose another model, then reselect the running one. Switch
  disappears and Effort reads Medium despite no settings request. Also, while staged,
  choosing High only changes local state and Switch sends effort. Separate live effort
  from the draft and verify the actual settings and switch bodies. The existing
  ChatPanel test expects effort on Switch, contrary to TS-08.R55's header rule.
  Preserve API support for combined switches (FS-03.R47). This coupling predates the restyle.
- **Must fix** — BAND-MENU (easy, FS-03.A108, INV §13). At 1024×500 with 32 models,
  `agent.css`'s `.chat-runtime-menu` opens at y=219 with height 300, clipping its
  bottom by 19px. Cap height by Radix's available space as well as the existing limits.
  Check the last option is visible and selectable after End in a short window.

<a id="idle-queue-review"></a>

### IDLE-QUEUE-1 — Desktop queue notice grace period — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Reviewed `26884d98` in isolation. All 203 existing Composer, useInputDelivery
and AgentScreen tests passed, including fast delivery, complete and truncated
reads and phone feedback. Two temporary Composer probes failed. Keep the
repairs together under one request-scoped notice owner (FS-03.R48/R50,
INV §§1/8/19). Extend the timing cases to check 299 and 300 ms with a
controlled clock. The current immediate and 400 ms samples would also
accept a much shorter grace period (TS-06.R35, INV §17).

- **Must fix** — Lost acknowledgment (INV §8). In `ui/src/components/chat/useInputDelivery.ts:41–48`,
  changing agents or unmounting clears the timer even when the send remains
  queued. After the accepted draft clears and the queue lists the request,
  rerender Composer for another agent during the grace period. At 400 ms
  there was no toast. Hand off pending feedback to a persistent owner keyed
  by the original agent and request so navigation cannot lose or misattribute it.
- **Must fix** — Stale acknowledgment (INV §19). The timer in `useInputDelivery.ts:223–236`
  checks only the latest snapshot, then pushes a generic toast with no
  request identity. Append matching sequenced user text at 400 ms. The toast
  still claimed queued a second later. Treat three seconds as the maximum
  lifetime and settle on the first matching delivery or complete post-acceptance
  read missing the request, even after display. Check that unrelated delivery
  and truncated reads leave it alone and cannot revive a settled notice.

<a id="wsl-review"></a>

### Run Chuck in Ubuntu on WSL 2 — closed — **Fix model:** difficult — Codex Sol 6.1/6.2 or Claude Opus 5.5.

All six findings from `36ba8f67..195678f1` closed together.

**WSL-OWNER-1, WSL-ROUTE-1, WSL-WITHDRAW-1.** Linux checks the recorded
  process's port lock in the selected home and pins one dashboard per command.
  Every listener close revokes routing even if record removal fails.

**WSL-START-1.** Publication precedes HTTP and background dispatch.
  Failed startup shuts down runtimes created during recovery.

**WSL-DRIVE-1, WSL-TEST-1.** Unreadable drive evidence blocks installed
  selection with repair guidance. Installer tests cover manual Windows access
  and native Ubuntu browser and SSH guidance.

The independent Codex `gpt-6.3-astra` High check (`tk_1803da5016bd68ea`)
identified two gaps in adapter errors and restart cleanup. Both were repaired
and their regressions failed before the repairs. The macOS build, both Go
suites and focused race checks passed. Ubuntu 24.04 ARM64 passed focused
race and release checks including a simulated Microsoft kernel marker.
Ubuntu 26.04 ARM64 passed focused checks before the two follow-up repairs.
[Windows 11 acceptance](ACCEPTANCE-GATES.md#wsl-2) remains with the release owner.

<a id="wsl-verification"></a>

### WSL verification — open — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Investigated the failures recorded at `195678f1` on macOS arm64, Go 1.26.6.
Both untagged journeys passed 3/3 unmodified. The original reports lack
admission traces. Both mechanisms predate the WSL changes and neither
requires WSL. No subsequent repair or requirement gap found. The fix owner
can replay the Go overlays in shared resources `wsl-verification-195678f1/`.

**WSL-CLI-1, must fix, medium.** During WSL verification on macOS, the untagged CLI
suite failed `TestOperatorBuiltBinaryRealServerJourney` at
`internal/cli/operator_process_test.go:567`. With concurrent suites running,
the first standing stage still showed `queued`, revision 1 after the ten-second
wait. This prevents verification of stale pipeline controls (FS-22.A7,
TS-06.R34, TS-10.R2, INV §§17, 20). Both CLI variants later passed.

**Confirmed product defect, original timeout attribution undetermined.**
`internal/server/pipeline_handlers.go:218` passes the HTTP request context to
`dispatchReadyTasks`. The handler returns, cancelling work admitted by the
asynchronous dispatcher. This can affect any ready task in that batch.
All six instrumented journeys without artificial delay spent one of three
starts before succeeding on retry. Three traced the reason to cancellation
in workspace acquisition or ACP initialize (`task_dispatcher.go`,
`startLaunchedTask` → `failTaskStart`, FS-16.R25, TS-10.R4, TS-04.R22).
With a 9.5 s fake adapter delay the deadline showed run queued/1, task
starting/4, one failed attempt and a live second reservation. It reached
running/2 at 11.89 s. Suppressing request cancellation for the same delay
gave running/2 at 9.83 s with zero failures. The original run lacks task
state, attempt count and failure reason to distinguish late retry from
missed admission. Give committed dispatch the server's shutdown lifetime
across Start, Continue, Retry and Replace (lines 218, 244, 259, 279).
Test handler return during launch, zero spent attempts, shutdown cancellation
and stale Stop 409 with unchanged run. Keep the deadline diagnostic.

**WSL-QUOTA-1, must fix, trivial/easy.** The untagged server shard failed
`TestQuotaContinuationSettlesInterruptedInputOnly` in
`internal/server/quota_recovery_offer_test.go:86`. After the fixture forced
the scheduled continuation due, it saw only the initial prompt in ten seconds.
The test could not verify settlement of the interrupted request (FS-01.R42,
FS-03.R100, INV §§17–18). It passed with FTS5 and five times in isolation
without tags.

**Confirmed fixture race, probable incident cause.** Three of 36 concurrent
instrumented runs without injected delay reproduced the timeout. Each went
from scheduled/1 with the prior turn still owned, through claimed/2 with a
token, to deferred/3 (busy) with ownership released and no provider start.
`internal/runtime/chat.go` writes error status in `finishTurn` before releasing
the turn. `StartActivation` can still decline, so `quota_dispatch.go` defers
as required by TS-10.R40. The routes-only `wakeTestServer` lacks the periodic
dispatcher. A 250 ms pause after status reproduced it and a second dispatch
when due completed the chain. Add `waitTurnReleased` before the first forced
dispatch as already done for the second. With the pause and this wait, 36/36
concurrent runs passed including exact receipt and event assertions. The
original timeout lacks the quota row and turn ownership needed for certainty.

<a id="usability-second-20261223"></a>

### CODEX-PROBE-TIMING-1 — FTS5 readiness fixture — **Fix model:** trivial/easy — cheapest advertised capable model.

**Worth fixing, cause probable.** During QUOTA-PROGRESS-1 verification on macOS,
`internal/backend/credcheck/credcheck_test.go:291` reported skipped/no_api_key
instead of ok in `TestCodexProberAcceptsNativeLoginWithoutAPIKey` at exactly
2.00 s. The FTS5 package passed alone. The fake executable appears to have
missed `codex.go`'s two-second deadline (FS-09.R34, TS-04.R15, INV §§12/17).
Capture elapsed time, context error and whether the fake received login status
under load before changing the fixture. Preserve the real provider deadline.

### USABILITY-SECOND-20261223 — closed — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Closed by `/fix` after verification of all 24 findings from the
[second broad usability review](../archive/reviews/usability-review-run-2026-12-23-second.md).

**PIPELINE-SHARED-CONFIRM-1, PIPELINE-EDITOR-LOSS-1, SETTINGS-DRAFT-LOSS-1, QUEUE-EDIT-LOSS-1,
  CSV-HEADER-SORT-1.** Shared workspace confirmation uses the warning panel's foreground.
  Template navigation asks before discarding edits. Settings keeps drafts across section changes.
  Queued edits retain the original entry revision, text and attachments across navigation and reload.
  CSV keeps the first row as data until the person selects it as the header. Sorting then uses only data rows.

**PARKED-REASON-1, STOP-FINISHED-TOAST-1, TOAST-COVERS-SEND-1, TOAST-LONG-NAME-1,
  RECOVERY-ORDER-1.** Parked reasons use the recorded prerequisite condition. Stops do not announce
  completion. Toasts wrap within their cards and leave the composer controls free. Recovery pages use
  oldest-first order.

**FOLLOWUP-CAPTURE-LOSS-1, CARD-PREVIEW-SPACE-1, DIALOG-FOCUS-1, PHONE-BACK-1.** Follow-up
  instructions require discard confirmation. Preview text preserves spaces at streaming boundaries.
  Agent and Settings dialogs restore focus, editors receive focus, and phone overlays close on system Back.

**WORKSPACES-WIDE-1, WORKSPACES-PROJECT-CHECKOUT-1, ARCHIVE-PAGING-1, CLI-READABLE-1,
  CLI-RESULT-OUTCOME-1.** Workspaces bounds the project filter and identifies project checkouts. Returning
  from an archive result restores loaded pages and scroll position. CLI lists and task detail have readable
  summaries and task result help names the accepted outcomes.

**CODE-PADDING-1, ANNOTATE-FOCUS-1, ROOM-STALE-ERROR-1, ONBOARD-ACTIONS-1, ERROR-PREFIX-1.**
  Code blocks have padding, the new annotation instruction scrolls into view, room validation reflects
  the current setup, onboarding recovery buttons are outlined and left aligned, and schedule and
  shared-workspace refusals are actionable.

Independent check `tk_8115a568b2abcdd9` used a fresh Chuck blankslate on Codex
`gpt-6.3-astra` Medium. Its residuals were repaired and checked at the template-library refresh,
queue-draft retention, archive return and live-preview release boundaries. Invariants
§§1–3, 5, 8, 10–11, 13, 16–17, 19 and 24 apply.

`make check-specs`, 1,759 UI tests, 211 focused UI tests, `make dist`, and `git diff --check` passed.
Chromium exercised the five Must fixes, recovery order, focus return, follow-up discard and notification
and Workspaces geometry. Phone Back was exercised through browser history in the UI suite. The Go
default retry and SQLite FTS5 variant passed. The initial default run's baseline fixture timeout
was repaired under **AGY-STEER-FIXTURE-1**. Browser evidence is in shared resources
`usability-second-fix/`.

### ATTACH-WAKE-1 — unconfirmed-send warning after successful stopped-agent image Send — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

- **Must fix** — attribution **undetermined** (FS-03.R35/R83/A64, INV §§11/19/22).
  Operator report on 2026-12-22, running v0.30.0: sending text with an image to a stopped
  desktop chat agent shows “Delivery could not be confirmed. The draft remains available
  to retry.” and “Retry previous send”, although the transcript shows the message and
  an assistant response. Screenshot supplied in the investigation conversation.
  **Confirmed incident delivery:** read-only inspection matched the reported text to
  agent `a_0d3879`, request `ab43e7cc-ec42-4ecc-9f16-fd024a03d434`, one attachment.
  Local `dashboard.log` records resume history suppression at 11:36:41 +02:00,
  POST `/api/sessions/a_0d3879/prompt` HTTP 202 at 11:36:41.261 (1262ms), and
  `submitted/provider_result` at 11:37:46.530. The stored receipt is `submitted`.
  This establishes successful delivery, not the receipt state in the original reply.
  **Mechanism undetermined:** `useInputDelivery.ts` emits that exact warning after a
  successful response when attachments exist but `attachment_delivery` is absent or
  outside claimed/writing/submitted/held/queued. The current and tagged v0.30.0 client
  accept claimed and writing; `writeAttachmentAcceptance` supplies the state. The running
  index references `startDiagnostics-ki0CTqmv.js`, matching the checkout's embedded asset.
  A stale already-open browser bundle or an unexpected response shape remains possible;
  neither is established. No relevant repair landed between v0.30.0 and `3154cb28`.
  Existing fake-ACP stopped-image wake acceptance and capability-refusal tests pass
  (`go test ./internal/server -run TestStoppedAgentWithPreImageSnapshotDoesNotRefuseImages
  -count=1 -v`, isolated GOCACHE, CHUCK_RUNTIME_ROOT unset). They do not reproduce this
  browser warning. The 16 focused UI delivery/attachment tests, `make check-specs`
  and `git diff --check` also pass.
  Product/spec files remain unchanged.
  Next owner: `/investigate-bug ATTACH-WAKE-1`; capture the loaded browser asset URL and
  original POST response's request ID, delivery and attachment_delivery on the affected
  tab before reloading. Compare a fresh tab against that tab. Use a disposable stopped
  fake-ACP agent for further sends; do not replay this live message to reproduce it.
  The missing observation distinguishes a stale client from a server response or client
  classification defect. Fix routing remains medium pending attribution; no contract gap
  was identified. Evidence: shared resources `attachment-wake-investigation/`.

<a id="arch-post029-prepared"></a>

### ARCH-POST029 prepared — recovery pages and lifecycle verification — **Fix model:** difficult — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Independent review of `v0.29.0..150635e0` on 2026-12-22.
[Probes and checks](../archive/reviews/architecture/v0.30.0-prepared-evidence.md).
Closed ARCH-POST029-3 and -5 in `8c8e39e7`, verified at both app consumers and on
existing SQLite data. Independent check `tk_afd0f973026b45ce` confirmed both repairs.
[Fix evidence](../archive/reviews/architecture/v0.30.0-prepared-fix-evidence.md) ·
[Original receipt](../archive/reviews/architecture/v0.29.0-next.json).

Closed **ARCH-POST029-4** in `302a6e2a` (FS-01.R13/R54, FS-07.R16,
TS-02.R54, INV §§4/6/9/15/17/23). Switch preserves the live terminal's hook,
PTY and generation after a pre-signal ownership refusal, and retry can proceed
after proof returns. A controlled Darwin fixture reproduced the old HTTP 409
when the pre-Stop interrupt caused the child to be reaped between the liveness
and birth reads. The repair reached rollback in the same fixture and in 25
repeated runs of the recorded-driver test. The original log lacks the kernel
read data needed to confirm its exact timing. Independent check `tk_a4732c802fbd096f`
confirmed live refusal/retry, interrupted recovery and the recorded driver
request during rollback with a disposable xterm process. Evidence is in shared
resources `arch-post029-4/`.

<a id="arch-post029"></a>

**ARCH-POST029 — Chat recovery across devices and restart**

Explicit architectural review of `v0.29.0..13169ed2` on 2026-12-21.
[Reproduction and scope](../archive/reviews/architecture/v0.29.0-next-evidence.md).

**Closed by `/fix` (2026-12-21)** in `d8a7381245099d04b46d5fec0af2b42e2664899f`.

**ARCH-POST029-1** (FS-03.R133/A103, TS-02.R73, INV §§1/5/16/19). The timer
and recovery reads and mutations share an expiry publisher. A two-chat fixture
confirmed one notification on an attached phone, one offer, refusal of late
acknowledgement, and publication on recovery Send and dismiss.

**ARCH-POST029-2** (FS-03.R134, TS-01.R54, TS-02.R73, INV §§7/16). One startup
traverses 1,002 pending receipts past healthy, failing and malformed first-page
inputs. It repairs the later unsent marker and written prompt index, and retries
failed transcript work on the next startup after the transcript is repaired.

The independent check (Codex `gpt-6.2-sol` High, Fast off, task `tk_e5b866b62b6d75e5`)
confirmed -1 and found a malformed unused queue-order value could still abort -2.
The final repair queries only the fields needed for reconciliation. The specific
regression fails against the interim reader. Both `make test` variants,
`make build`, focused FTS5 race checks, and 61 desktop and phone tests passed.
The [earlier evidence](../archive/reviews/architecture/v0.29.0-next-evidence.md) retains
these closures and those of COMPACT-WAIT-1 and MISC-FOLDER-1/-2 before preparation.

<a id="desktop-chat-header-quota-meter-review"></a>

**Closed by `/fix` (2026-12-20):** DESKTOP-QUOTA-1 through -4 from `47f8ba79` (review of
`c65c7e4c`) in `33d2a71e` and `38185306`. The summary and panel rows arm the reset wake beside
the minute tick, so a reset between ticks ages the share at once. The heading row carries a
hidden ", not current", which keeps the stale state in the narrow header's closed summary. A
header holding Resume switches to the heading-row form below 66rem instead of 56rem. Healthy
tracks use the secondary text fill over a faint track, and the healthy figure uses the same
colour (FS-20.R64). FS-09.R100/A68 and TS-08.R187 were updated. The independent fix check
(Codex `gpt-6.2-sol` High, Fast off, task `tk_ef9ac7cc4b0c9b32`) confirmed -1, -2 and -4.
It found that a held "Resuming…" still wrapped at a 1024.39 px header (1363 px window),
repaired in `38185306`. The two new Vitest regressions fail without the `33d2a71e` component
change. Checks: `git diff --check`, `make check-specs`, 1,727 UI tests and `npm run build`.
Chromium with synthetic snapshots passed 47 of 47 assertions. They cover reset aging
with no request, then a fresh snapshot; stale and current accessibility trees at 1024 px;
running and stopped sweeps from 1024 to 1440 px; held "Resuming…" from 1240 to 1480 px; and
level fill, track and figure colours on the summary and panel. They also confirm unchanged
390 px phone rows and the runtime line. Evidence is in shared project resources
`desktop-quota-fix/` (reviewer: `desktop-quota-fixcheck/`). Limits: Core skin and
Chromium only; no Safari, other skins, physical phone or live provider read. The Resume
cutoff assumes the Files and Follow-ups controls, so without Follow-ups the narrow form
starts earlier than needed.

<a id="shared-user-file-reader-review"></a>

### Shared user-file reader — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Reviewed `2678c2a8`, `8807b3cc` and `82a865b5` on `a13237a3` against FS-03.R82 and the
shared presentation contract. The unit uses the conversation's retained upload endpoint and omits
edit and Reload. The real Go route passed a disposable two-conversation fixture with the same
filename in both conversations. Each retained copy returned its own bytes, and a request using
the other conversation's attachment ID returned 404. Focused Go storage and HTTP tests passed.

Chromium ran the current agent page at 1024px in Core, Sky & Grove and Studio, the expanded
project dashboard chat at 1280px, and the phone app at 390px in Core with touch and reduced
motion. The Markdown fixture verified the segmented
selected states, keyboard switching, focus containment, Escape, backdrop and Close focus return,
draft preservation, explicit missing/invalid UTF-8/binary errors and recovery on reopen. A pending
GET was canceled on dismissal and on a conversation switch on both surfaces. The desktop
oversized stream verified the 1 MiB clipping notice. The 143 focused UI tests and the existing
Chromium dialog error regression for Focus file, Project Files and the phone saved-tab reader
passed. Browser harness, results, Go overlay and screenshots are in shared project resources
under `shared-file-reader-review/`. The browser used Vite with fixture APIs and a simulated paired
state. Physical-device pairing, the packaged app and native Finder were outside this verification.

`/fix` (2026-12-20) closed SHARED-FILE-1 (upload readers offer no workspace path actions; link
menus mount inside the modal and report failures there), SHARED-FILE-3 (shared 44px icon Close)
and SHARED-FILE-2 for the file's own HTML document (the preview's Escape bridge; Focus file and
the phone saved-tab reader share it). A fresh Codex gpt-6.2-sol High check confirmed both
repairs and found two further defects. The hidden Copy link failure was repaired. Evidence is in
shared project resources `shared-file-reader-fix/` (harnesses, `review/` reproductions, screenshots).

**Closed by operator decision (2026-12-21): SHARED-FILE-2** (INV §§10/13). Independent review of
`b3d0026f` verified FS-03.R82/R109 and A85 against the desktop and phone Chromium receipts.
Escape dismisses from the file's own preview. After a link loads another document inside the
sandboxed frame, Escape leaves the modal open while focus is in that document. Tab returns focus
to Chuck so Escape can dismiss the modal. Close and backdrop dismissal still return focus to the
opener. See `shared-file-reader-fix/out-nav/results.json` and
`shared-file-reader-fix/out/results.json` in shared project resources. The native browser receipt
and physical-device gates remain open.

<a id="antigravity-predecessor-state-compatibility"></a>
<a id="antigravity-distribution-review"></a>

### Offer an explicit bundled Antigravity runtime — **Fix model:** difficult — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Reviewed `bf0c00cb..e3e46456` and the verification in `115d9375` and `73d800e3` against
FS-09.R99/R101/A67/A69, FS-10.R28/R29/A16 and TS-04.R137/R138, TS-06.R38/R39.
The production policy refuses an Antigravity component and supplies no protection policy.
The dummy overlay supplies both only for its fixture identity. The recorded release checks
use the tagged updater with a local download substitute and compare archive digests, writer
identity, and raw pointers. They cover refusal before reuse, sealed cutover, interruption
before and after current publication, shim/writer repair, and stale and competing writers.
The Settings screenshots independently inspected from Chromium show the selected source,
version and repair. The fake ACP, auth, usage and xterm evidence exercises the shared resolver,
final updater environment, and source selection on the tested routes. Both Go variants,
`make build`, focused race checks and 1,703 UI tests passed in the supplied logs. The initial
FTS5 compile overlapped an embed rebuild, and the retry passed. Evidence is in shared project
resources under `antigravity-distribution/verification.md`. The
[production gates](ACCEPTANCE-GATES.md#antigravity-distribution-activation) stay open.

**Closed by operator decision (2026-12-21): AGY-DISTRIBUTION-STATE-1** (INV §§9/24). Independent
review of `b3d0026f` verified the ready change, operator CLI guidance, FS-09.R101/A69 and
FS-10.R28/A16 against the recorded fixtures. In the same-home test, stable rollback retained
the writer and preserved the database and catalog byte-for-byte through pointer publication.
The shim reported v0.29.0, the tagged dashboard from `79bd249a` refused migration 101 because
it supports through 89, and the stable command returned to v0.30.0. The independent schema-89
control opened the database before hitting a loopback-bind restriction. The recorded Settings/API
round trip used a separate compatible home and copied the catalog across homes. It verified marker
encoding, preserved edits, restored Bundled, stale-save refusal and delete/recreate. The production
gates remain open.

**Closed by `/fix` (2026-12-20):** AGY-DISTRIBUTION-WRITER-1, -RECOVERY-1, -SOURCE-1 and
-VERIFY-1 in `d2800104`, `fb25d37a`, `5fdf5ad9` and `5580ccbb`. A managed update entry binds to the
application root that physically contains it and refuses a conflicting override. `update --check`
reads pending state before any manifest, then reports each pointer, the intent and the repair. The
Installed identity is carried to the ACP start and terminal bootstrap, rechecked before handshake
and exec, and refused with typed `provider_executable_invalid` when unreadable or changed. The
verified physical file is the one executed. Sync-fault and dummy-updater disk oracles, with a
negative control, replace the counting fixtures. The resolver assertion returned through an
external test package. The independent fix check (Codex `gpt-6.2-sol` High, Fast off, task
`tk_e8f207c8e2ef37d9`) confirmed WRITER-1 and VERIFY-1. It found residuals in RECOVERY-1 and
SOURCE-1, and its reproductions passed after `5fdf5ad9`. Both Go variants, `make build`,
`make check-specs` and `git diff --check` pass at `5580ccbb`. Evidence is in shared project
resources under `antigravity-distribution-fix/verification.md`. Limits: the protection profile
is the dummy overlay. Sidecar, quota and follow-up children keep their own selection checks without
the Installed recheck. The production gates stay open.

<a id="desktop-stopped-agent-recency-review"></a>

**Closed by `/fix` (2026-12-20):** STOPPED-RECENCY-1 and -2 from `b8a33ad8` (review of
`428e1b85`) in `9caf9dd8` and `18403184`. Desktop and phone `/api/events` streams now carry
the same `message_recency` seed and live `last_message_at` (renamed from `phone_recency`). One
reducer feeds the desktop agent store and the shared worker, which replays current values to a
joining tab. Each stream generation starts without recency, and archive or removal drops it. A
collapsed stopped card's grip reads “Move [name] to another group”. TS-03.R8, TS-08.R118 and
FS-02.A28 were updated. The independent fix check (Codex `gpt-6.2-sol` High, Fast off, task
`tk_8680053b4e7f728a`) confirmed -2 and found two recency residuals: stale values after
reconnect and an archived value replayed by the worker. Both were repaired in `18403184`, and
the updated tests fail on `9caf9dd8`. Checks: `make test` with both Go variants on `9caf9dd8`,
`make dist`, 1,725 UI tests, `make check-specs`, `go test -race` for the SSE tests, and
`git diff --check`. Chromium replayed captured real desktop wire at 1024px and passed 17 of 17
assertions: initial load, live delivery, revision, reconnect, group scope, Resume, cross-group
drag, group-header overflow, grip names and zero layout writes. Evidence is in shared project
resources `stopped-recency-fix/`. Limits: the browser replay uses a fake EventSource with
SharedWorker removed. Worker join replay is covered by a unit test and the reviewer's Chromium
run. `TestClaudeProberUsesTheSelectedExecutable` fails on clean HEAD when `CHUCK_RUNTIME_ROOT`
is set by an installed runtime, so the Go suites ran with it unset.

**Closed by `/fix` (2026-12-23):** STOPPED-RECENCY-VERIFY-1. The phone transcript retention test
waits for each of seven near-2 MiB mocked HTTP responses and its rendered question before advancing
the fixture, with a three-second liveness bound per revision (TS-13.R18, FS-20.R13, INV §17).
It still verifies one cached window under 2 MiB and an empty cache after unmount. The repaired test
passed with the sixth response delayed 1,250 ms, which exceeded the original deadline. Suppressing
the sixth revision failed the delivery check, and disabling cache eviction failed with seven
retained windows. All 1,748 UI tests, `npm run build`, `make check-specs` and `git diff --check`
passed. The original incident's delayed phase remains undetermined. Evidence is in shared
resources `stopped-recency-verify-1/`.

### Five-message chat queue design (independent review of `e8d0231d` against `271b653d`) — **Fix model:** difficult — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Closed **CHAT-QUEUE-DESIGN-1**. TS-01.R54, TS-02.R73 and TS-03.R99 leave the receipt `claimed`
through marker append, sync and the write-slot wait. The journal separates append from sync
(`internal/runtime/journal.go:506–519`), and the transport can refuse before reaching the
writer (`internal/runtime/transport.go:218–244,266–304`). A readable marker with failed sync,
or a synced marker followed by registration, slot or final cancellation refusal, stays hidden
and recovers as `unsent`. The pre-write hook commits `writing` after sync and after clearing
those gates. Only that receipt makes the exact prompt visible in live history, transcript reads
and search. That includes the invalidation for a tail cursor beyond the hidden event and
exclusion from adjacent search snippets before the commit. A partial frame or restart from
`writing` settles `unknown` without consumption evidence. A successful frame with consumption
evidence settles `submitted`. A restart from `claimed` releases the receipt as unsent, and
`index_pending` covers unsent cleanup and re-indexing after a failed index write. Original Send
and Send now replay the same current receipt, including `delivery_uncertain` after a quota
refusal with no correlated output. FS-03.A102 and the ready change cover these cases.

Closed **CHAT-QUEUE-DESIGN-3**. TS-02.R73 and TS-03.R99 store the original text, action,
recovery source and ordered selectors with the descriptor metadata used by
`messagePayloadHash` (`internal/server/attachments.go:422–438,536–540`). Looking up that
receipt before resolving JSON attachment IDs makes replay independent of the revised payload
and pruned files. FS-22.A12 covers both exact replay and content conflict after pruning.

Closed **CHAT-QUEUE-DESIGN-2** against `9ba90320`. TS-01.R54, TS-02.R73 and TS-03.R99 give
the current generation's quota reservation precedence over the ordinary busy refusal. Before
`provider_started`, Send and Send now wait on the head and cancel the attempt, so
`AdmitQuotaTurn` loses its compare-and-set. After `provider_started`, the same requests wait
through exact settlement, and a request after the hold can take the free-gate path. The
head's pending admission survives `observeQuotaTx` replacing the episode and token, and gate
release claims it once against the current block. The ready change tests these barriers on a
live generation and keeps the ordinary-turn `turn_active` control (FS-03.A102).

Both stale-writer cases from `c3ab299c` pass the design trace. When B's accepted cleanup
fails, stale A reads the shared pre-POST reservation and subtracts X on its own write. If exact
status is unavailable, A still withholds X and can save Y and its unsent edits. After cleanup
and pruning, missing X tags fail the range intersection while Y's available ranges and merge
revision survive. The expired DELETE reply cannot recreate a slot. A lost reply can resolve
through the exact receipt or a same-ID replay, including after delivery release. A recorded
refusal makes withheld ranges available once at a fresh merge revision and preserves newer
edits (FS-03.R133/A103, TS-02.R73, TS-03.R99, TS-08.R186).

Closed **CHAT-QUEUE-DESIGN-4** against `e8d0231d`. Desktop and phone already share
`useInputDelivery` and `sendPrompt`. Withdraw X, paste 65 KiB of text and attach a valid PNG.
The shared encoder checks the final UTF-8 multipart `message` bytes before reserving X or
issuing a POST. Reload keeps X, the pasted text and the image editable. Shorten the pasted text
and Send with one new request ID. Admission consumes X's captured ranges once. The encoding
check exercised multipart at 65,536 and 65,537 bytes and JSON at 1,048,576 and 1,048,577 bytes
through serialization, including multibyte text, escaping and multipart file declarations.

For a tracked POST that reaches a size guard, the validated early ID is scoped to the authorized
prompt route and conversation before the body is read. A proven overrun commits terminal
refusal against the same decision as admission. With the reply lost, reload reads exact
`refused`, releases X's reservation and restores eligible ranges once, preserving newer edits.
A corrected Send uses a fresh ID. Same-ID replay of the refused request remains refused. If
admission won the race, its receipt survives and the browser cleans up the accepted ranges.
The paired-phone JSON guard currently runs before the allowlisted mux
(`internal/server/remote_routes.go:346,467–491`). Its refusal write must use the matched prompt
route and conversation scope while retaining the body bound.

An interruption before proof of oversize, upload contention, a failed receipt write or a
mismatched header supplies no terminal refusal. If exact status is unresolved or unavailable,
the snapshot still fences X across reload, autosave and other Sends. The user can edit unrelated
text, check status or replay the exact payload under its original ID. A later attempt error
cannot undo accepted admission (FS-03.R133/A103, TS-02.R73, TS-03.R63/R99, TS-08.R186,
INV §§5/14/15/16/18/19/24).

The design review is closed. The implementation review unit (CHAT-QUEUE-1 to -4) is fixed; see
the [ready change](../ready-changes/five-message-chat-queue.md).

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
  keyboard verification remains owed in [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).
  The operator approved publishing v0.30.0 with this check waived for that version only.

  **SKILL-PICK-PAINT-1 repaired.** The active-pick selector now overrides the phone's default
  textarea color. The rendered phone matrix verifies transparent native text under the blue layer
  at 360, 390 and 430px (TS-08.R180, INV §§13/17). The rendered suite went from 41/45 to 45/45.

## Blocked on human

**Chat runtime band appearance.** The operator asked for a mockup after `40056a41` landed and
has yet to choose: the committed outlined buttons, Quiet (no outlines until hover or open), or
One bar (joined outline). Undoing the commit is also open. The working comparison is
`runtime-mockup.html` in shared resources `chat-runtime-band/`. Until the choice is made, the
[three review findings](#chat-runtime-review) and v0.31.0 preparation are held. The chosen look and
those repairs then proceed as one unit in the single implementation slot.

Antigravity inclusion for `darwin-arm64` needs an applicable redistribution grant from Google
or a repository record of such a grant. The release owner owns that decision and evidence before
real assembly. [Artifact and permission review](#antigravity-bundled-runtime-design).

The published `v0.11.0` release body remains empty; its notes are in
[`RELEASE-v0.11.0-notes.md`](../archive/state/RELEASE-v0.11.0-notes.md).
Editing that older release is separate publication work.

## Release record

Latest published version is [v0.30.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.30.0)
at `45f50ed3`. The annotated tag `Release v0.30.0` and main (`ebaea186..45f50ed3`, 167 commits)
were pushed atomically on 2026-12-22. The [release notes](../archive/state/RELEASE-v0.30.0-notes.md)
record publication, artifact verification, the failed downloaded-script and main CI checks,
and the single Android waiver.
