# Handoff archive through 2026-12-25

The Current position and Active change sections as they stood when v0.31.0 was tagged, moved
from the [handoff](../../features/HANDOFF.md#current-position) with links adjusted. Not a live
queue. Owed checks remain in [ACCEPTANCE-GATES.md](../../features/ACCEPTANCE-GATES.md).

## Current position

- **v0.31.0 preparation (2026-12-24)** — The operator approved v0.31.0. The
  [release notes](RELEASE-v0.31.0-notes.md) record scope, checks and limits.
  Independent architectural review of `59838a06` is complete. The six
  [ARCH-POST030 repairs](../../features/HANDOFF.md#arch-post030) are verified in the
  [receipt](../reviews/architecture/v0.30.0-next.json).
  The operator waived two sets of checks for v0.31.0 only on 2026-12-24: SKILL-PICK-IME-1 on a
  physical Android phone, and the Ubuntu desktop, SSH and signed-in provider
  [rows](../../features/ACCEPTANCE-GATES.md#ubuntu-lts-releases). All remain unverified. Pushing main and the
  tag is authorized once the automated checks and receipt pass.
  Main was pushed through `395ac313` on 2026-12-24, and [main CI](https://github.com/AsaphNoam/Chuck/actions/runs/51659000306)
  passed there. The [unpublished release run](https://github.com/AsaphNoam/Chuck/actions/runs/51659001273)
  passed on the same commit: Mac assembly and fresh installation, both Ubuntu assemblies, all four
  Ubuntu install jobs and the complete asset-set check. Its Mac job needed six attempts because
  GitHub had no Mac runner for the first five. Nothing is tagged or published.
  The publication worker is next.

- **Ubuntu on WSL 2 (2026-12-24)** — All six [review findings](../../features/HANDOFF.md#wsl-review)
  and both [verification findings](../../features/HANDOFF.md#wsl-verification) are closed. The closure
  records the Go verification and its limits. The release owner has the
  [Windows acceptance matrix](../../features/ACCEPTANCE-GATES.md#wsl-2).

- **Ubuntu LTS releases (2026-12-24)** — All nine findings from the `d72572b7..4226c2d2` review
  are closed. The hosted Ubuntu run passed on both CPUs and both releases. The release owner has the
  remaining [release gates](../../features/ACCEPTANCE-GATES.md#ubuntu-lts-releases). An ARM64 archive carrying the first
  round of repairs passed `verify-ubuntu.sh` with the final installer on Ubuntu 24.04 and 26.04,
  including the new fake-provider journey. Later Go changes to staging ownership and
  `dashboard start` passed the release and CLI suites on both, built from source. The independent
  Codex `gpt-6.3-astra` High check (`tk_5e0363a1f155727e`) found four findings incomplete. Those
  gaps were repaired, and undoing each repair fails its test. The full FTS5 Go suite passed on
  macOS. The untagged run failed one release fixture, since repaired, and two server tests,
  `TestCoalescedMailProducesOnePromptAndIsNeverReplayed` and
  `TestFormulationStartsWhileOwedCleanupsTimeOut`; both passed 10 of 10 on an idle machine and
  their code is unchanged. The README describes Ubuntu
  installation, which works only once a release with Ubuntu assets is published.

- **Chat runtime band (2026-12-24)** — Withdrawn from v0.31.0 at the operator's request. The
  header has its earlier controls again, and the restyle is a
  [paused change](../../ready-changes/chat-runtime-band.md). The
  [review findings](../../features/HANDOFF.md#chat-runtime-review) are closed, so this unit no longer holds v0.31.0.

- **Factory passes (2026-12-23–24)** — All units and findings are closed. Physical Finder drag and
  live-provider ZIP extraction for folders remain unverified. Details are in the
  [archive](HANDOFF-through-2026-12-24.md). The website stays excluded.

- **Initial factory pass (2026-12-23)** — The everyday-interaction and broad usability units,
  PHONE-REPORT-LINK-1, ARCH-POST029-4, AIR-SETTLE-1, SIDECAR-STDIN-VERIFY-1,
  STOPPED-RECENCY-VERIFY-1, UI-REMOTE-GAPS-1, CLI-PIPELINE-STOP-1 and MAC-MEMORY-1
  are closed on local main through `769269f3`. Remaining findings are evidence-gated:
  SKILL-PICK-IME-1 needs physical Android acceptance.
  Older uncorrelated reports await the incident evidence listed below. Signed-in/native/device
  qualification and Antigravity redistribution remain with their existing owners in
  [ACCEPTANCE-GATES.md](../../features/ACCEPTANCE-GATES.md) and **Blocked on human**. The website stays
  excluded. This pass made no push. The new verification lock's Linux path still needs
  hosted or Linux execution; the local MAC-MEMORY-1 evidence covers macOS.

- [Parallel supervision ideas](../../ideas.md#supervising-parallel-work) recorded for discussion.
  Catch me up is the first candidate. The operator can evaluate loop and budget signals against
  existing history before choosing further work. No implementation queued. Docs checks in commit.

- **Release:** [v0.30.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.30.0) published
  on 2026-12-22 at `45f50ed3`. The macOS release workflow passed. Both local Go variants,
  1,737 UI tests and the versioned FTS5 build passed on the repaired product inputs.
  See the [release notes](RELEASE-v0.30.0-notes.md).
- **v0.30.0 publication verification (2026-12-22).** RELEASE-BOOTSTRAP-MODE-1 and
  CI-AGY-CONFIG-1 are closed on main in `4ccae237`. On the released v0.30.0 bytes, `bash install.sh` on
  a 0644 download still fails. `chmod u+x install.sh && ./install.sh` installed 0.30.0 into
  isolated roots, and the README now documents that command. On main, the installer runs its
  lock holder through `bash`, and a piped run removes its temporary copy on every exit. The
  Antigravity consent fixture supplies a disposable `agy`. [Hosted main CI on `4ccae237`](https://github.com/AsaphNoam/Chuck/actions/runs/51011489668)
  passed specs, both Go variants (including `internal/server`), the architecture gate tests
  and vet, closing CI-AGY-CONFIG-1 on hosted Linux. Its only failure was the UI recurrence of
  [CI-FIRSTCHAT-BUNDLE-1](../../features/HANDOFF.md#ci-firstchat-bundle-1--repaired-first-chat-bundle-selection-assertion-2026-12-22),
  an early test assertion repaired in `181256b1`. The [hosted retry on `181256b1`](https://github.com/AsaphNoam/Chuck/actions/runs/51016873884/attempts/2)
  passed specs, both Go variants, the architecture gate tests, vet, UI tests and UI build.
  The standalone website's install command remains a separate item. Evidence is in shared
  resources (`release-v0.30.0-bootstrap-mode-fix/`).
- **Architecture after v0.29.0:** reviewed prepared `150635e0` on 2026-12-22.
  [ARCH-POST029 prepared](../../features/HANDOFF.md#arch-post029-prepared) repairs are in `8c8e39e7`.
  Recovery pagination and retained-history scaling are verified. `302a6e2a` closes
  Switch refusal and rollback verification. See the [receipt](../reviews/architecture/v0.29.0-next.json)
  and [fix evidence](../reviews/architecture/v0.30.0-prepared-fix-evidence.md).
  SKILL-PICK-IME-1 was waived for v0.30.0, then separately for v0.31.0. Physical Android
  evidence remains owed.
- **Verification:** Native, provider and device gates in
  [ACCEPTANCE-GATES.md](../../features/ACCEPTANCE-GATES.md) remain owed, including FS-09.A56 for Antigravity.
- **Gemini CLI research (2026-11-29):** General onboarding deferred. The
  [ACP wait-list](../../ideas.md#acp-wait-list) records the v0.71.1 protocol checks, launch and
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

The Antigravity expansion design is complete. Its [implementation handoff](../../ready-changes/README.md)
links the setup change, seven expansion units and their provider acceptance criteria.
- **Antigravity quota design review closed (`084641a5`).** **AGY-QUOTA-DESIGN-1** through **-3**
  are closed as design findings. The [active unit](../../ready-changes/antigravity-quota.md)
  completed fixture-backed display and shared recovery verification with fake ACP.
  Live display is unavailable until an isolated candidate proves the bounded passive read,
  ACP account/route equivalence and exact native model-group membership. Known-reset and
  isolated-check recovery each require their own packaged signed-in acceptance.
  The provider qualification operator owns the remaining
  [FS-09.A61 gates](../../features/ACCEPTANCE-GATES.md#antigravity-quota-activation).

- **Antigravity Follow-ups design review closed.** Independent [verification](../../features/HANDOFF.md#antigravity-follow-ups-design-verification)
  of `db8946b3` closed **AGY-FOLLOWUP-DESIGN-1** through **-3** from `b60670f4`.
  The [fixture-backed implementation](#generate-follow-ups-in-isolated-antigravity-sessions)
  closed all four product review findings.
  Both production routes remain unavailable pending their own packaged signed-in receipts.
  The provider qualification operator owns the two [FS-09.A63 gates](../../features/ACCEPTANCE-GATES.md#antigravity-follow-up-activation).

- **Antigravity terminal lifecycle findings closed.** `02a48ab3` and `3951f814` repaired
  **AGY-TERMINAL-1** through **-5** after an independent fix check. All native operations remain
  unavailable. The provider qualification operator owns the separate [signed-in FS-09.A65 and external-driver FS-07.A12 gates](../../features/ACCEPTANCE-GATES.md#antigravity-terminal-activation).

- **Antigravity configuration design review closed.** Independent verification of `48325deb`
  against `fa16b6b6` closed **AGY-FEDERATION-DESIGN-1** and **-3**. Findings **-2**, **-4**
  and **-5** remain closed. `e06294c6` repaired the six
  [implementation findings](#antigravity-configuration-implementation-review) from `aa62a6a2`.
  The provider qualification operator owns the open signed-in Launch and Resume gate.
  [Design verification handoff](../../features/HANDOFF.md#antigravity-configuration-design-review) ·
  [FS-09.A66 gate](../../features/ACCEPTANCE-GATES.md#antigravity-configuration-activation)

- **Antigravity bundled runtime design review closed.** Independent verification of `ef9b8b6a`
  against `56cbb7c8` closed **AGY-DISTRIBUTION-DESIGN-2**. **-1** remains closed. The
  [fixture implementation review](../../features/HANDOFF.md#antigravity-distribution-review) closed four findings after
  an independent fix check (`d2800104..5580ccbb`). **AGY-DISTRIBUTION-STATE-1** closed by
  operator decision after independent verification of `b3d0026f`. Exact-artifact redistribution,
  native updater and write protection, and signed-in qualification remain open.
  [Design verification handoff](../../features/HANDOFF.md#antigravity-bundled-runtime-design)

## Active change

<a id="run-chuck-in-ubuntu-on-wsl-2"></a>

[Run Chuck in Ubuntu on WSL 2](../../ready-changes/wsl-support.md) is implemented,
[reviewed and repaired](../../features/HANDOFF.md#wsl-review)
(FS-10.R34–R37, TS-06.R45–R47, TS-01.R55). Ubuntu 24.04 and 26.04 ARM64
passed the WSL marker, installer and dashboard fixtures. The release owner
owes [A20–A21](../../features/ACCEPTANCE-GATES.md#wsl-2) with the Ubuntu release artifacts.

<a id="ship-chuck-on-ubuntu-lts"></a>

[Ship Chuck on Ubuntu LTS](../../ready-changes/ubuntu-support.md) is implemented, reviewed and
repaired (FS-10.R30–R33/A17–A19, TS-06.R40–R44). The hosted run passed. The release owner owes the
desktop, SSH, signed-in provider and Mac
[gates](../../features/ACCEPTANCE-GATES.md#ubuntu-lts-releases).

[Offer an explicit bundled Antigravity runtime](../../ready-changes/antigravity-distribution.md)
implemented in `bf0c00cb..e3e46456`. The [fixture review](../../features/HANDOFF.md#antigravity-distribution-review) is
closed. The release owner owes redistribution and artifact evidence. The provider qualification
operator owns the [updater, write protection and signed-in gates](../../features/ACCEPTANCE-GATES.md#antigravity-distribution-activation).

Desktop stopped-agent recency (`428e1b85`, FS-02.R45/A28 and FS-12.R37/A13): `/fix` closed
STOPPED-RECENCY-1 and -2 in `9caf9dd8..18403184` and repaired the phone transcript-refresh
check ([closure](../../features/HANDOFF.md#desktop-stopped-agent-recency-review)).

<a id="connect-native-antigravity-configuration"></a>
<a id="antigravity-configuration-implementation-review"></a>

[Connect native Antigravity configuration](../../ready-changes/antigravity-federation.md)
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
open [signed-in FS-09.A66 Launch and Resume receipts](../../features/ACCEPTANCE-GATES.md#antigravity-configuration-activation).

<a id="supervise-antigravity-terminal-sessions-and-hooks"></a>

[Supervise Antigravity terminal sessions and hooks](../../ready-changes/antigravity-terminal.md)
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
The provider qualification operator owns the [signed-in route gates](../../features/ACCEPTANCE-GATES.md#antigravity-terminal-activation).

<a id="support-antigravity-chat-controls-and-coordinated-work"></a>

[Support Antigravity chat controls and coordinated work](../../ready-changes/antigravity-chat-coordination.md)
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
open [signed-in A56 and A64 checks](../../features/ACCEPTANCE-GATES.md#antigravity-chat-control-and-coordination-activation).

<a id="generate-follow-ups-in-isolated-antigravity-sessions"></a>

[Generate follow-ups in isolated Antigravity sessions](../../ready-changes/antigravity-follow-ups.md)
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
owns the two open [FS-09.A63 gates](../../features/ACCEPTANCE-GATES.md#antigravity-follow-up-activation).

[Clone, fork and edit Antigravity conversations](../../ready-changes/antigravity-history.md)
closed AGY-HISTORY-1 through -4 from `6c817576`. The independent check (Codex
`gpt-6.2-sol` high, Fast requested, Chuck task `tk_544d6eaeb266cba0`) confirmed earlier Fork
and exposed adjacent cleanup, SSE hydration and task-release gaps. Follow-up fixtures verified
that pending cleanup fences Resume and Switch, restart preserves newer selections, SSE hydration
refreshes stopped availability, and task release republishes the actions. Fake ACP verified
candidate disposal, source and draft retention, no replacement dispatch before commit, and
ordinary approvals. Chrome verified earlier Fork after a failed head and the stopped Resume
guidance. Evidence and screenshots are in shared project resources (`antigravity-history/`).
The provider qualification operator owns the four open
[FS-09.A62 gates](../../features/ACCEPTANCE-GATES.md#antigravity-history-activation).

[Display Antigravity quota and recover interrupted work](../../ready-changes/antigravity-quota.md)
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
[ACCEPTANCE-GATES.md](../../features/ACCEPTANCE-GATES.md#antigravity-quota-activation).

Native rewind Edit and cursor Fork from here: NATIVE-REWIND-1 through -4 are fixed and passed
the independent fix check. Slice 4 waits on the packaged Claude/Codex receipts and the rendered
desktop Edit journey in [ACCEPTANCE-GATES.md](../../features/ACCEPTANCE-GATES.md). The Codex
`default_mode_request_user_input` precondition and credentialed question checks remain
in [ACCEPTANCE-GATES.md](../../features/ACCEPTANCE-GATES.md).

ACP adapter refresh: the five ACP-REFRESH findings from `e534cbbd` closed in `d372f364`
after an independent fix check. Credentialed FS-09.A57–A59 acceptance remains owed in
[ACCEPTANCE-GATES.md](../../features/ACCEPTANCE-GATES.md); implementation review is complete.

Answer agent questions: the seven QUESTION findings from `fd5ff4ef` closed in `d8ca0017`
after an independent fix check. Subsequent question findings ARCH-POST027-2/-3/-7/-8
also closed; the [architecture receipt](../reviews/architecture/v0.27.0-next.json)
records the verification. Credentialed provider and paired-device acceptance remain owed in
[ACCEPTANCE-GATES.md](../../features/ACCEPTANCE-GATES.md).

<a id="five-message-chat-queue"></a>

Five-message chat queue: **Fixed (2026-12-19).** CHAT-QUEUE-1 through -4 are closed. The
independent fix check (Codex Sol 6.2 High) confirmed CHAT-QUEUE-3 and identified follow-up
defects in draft ownership and receipt recovery. The resumed repair verified those follow-ups
and retained FS-03.A103's last-save rule for actual edits. Evidence is in shared project
resources (`five-message-chat-queue/fix-check/README.md`). The native paired-device gate in
[ACCEPTANCE-GATES.md](../../features/ACCEPTANCE-GATES.md) remains owed.

[Set up Antigravity and select models](../../ready-changes/antigravity-setup.md): AGY-SETUP-1
and AGY-SETUP-2 are fixed. The independent check (Codex `gpt-6.2-sol` High, Fast requested)
confirmed scoped sign-in through HTTP and the CLI, and found that a later full advertisement
could leave withdrawn modes visible. After repair, the independent HTTP fixture returned empty
mode choices and rejected stale selections locally on start and resume. The ordinary approval
fixture passed. Evidence is in shared project resources (`antigravity-setup-fix/`).
Credentialed provider qualification and packaged physical Mac acceptance remain separate in
[ACCEPTANCE-GATES.md](../../features/ACCEPTANCE-GATES.md).

[Follow-ups and contextual sidecars](../../ready-changes/follow-ups-and-contextual-sidecars.md)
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
  run, after one search-free answer and one uncompacted parent). See [TS-15 §5](../../specs/tech/TS-15-contextual-sidecars.md#5-deviations--open-decisions).
