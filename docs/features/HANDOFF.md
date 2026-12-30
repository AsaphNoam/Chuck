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
Units settled on 2026-12-22–24, before v0.31.0 preparation, are archived in
[HANDOFF-through-2026-12-24](../archive/state/HANDOFF-through-2026-12-24.md).
The v0.31.0 preparation state and earlier active units are archived in
[HANDOFF-through-2026-12-25](../archive/state/HANDOFF-through-2026-12-25.md).
The v0.32.0 preparation state and earlier active units are archived in
[HANDOFF-through-2026-12-26](../archive/state/HANDOFF-through-2026-12-26.md).
Follow the selected skill. Archives are not live queues.

## Current position

- **v0.33.0 candidate preparation (2026-12-30).** The isolated checkout starts at
  `9a63406d`. See the [candidate notes](../archive/state/RELEASE-v0.33.0-notes.md)
  for installer and database compatibility. Combined review of `a777b3e7` is complete.
  Seven [ARCH-POST032 findings](#review-findings) block release. Next owner is
  `/fix ARCH-POST032`, then the coordinator reruns the gate. The no-tag and no-push
  restriction applied only to preparation. The coordinator reports separate operator
  authorization for the final release agent to publish once all release gates pass.
- **v0.32.0 is published (2026-12-26).** [Release](https://github.com/AsaphNoam/Chuck/releases/tag/v0.32.0)
  from `8782f11e`. The architecture receipt, [release run](https://github.com/AsaphNoam/Chuck/actions/runs/51963389412)
  and [main CI](https://github.com/AsaphNoam/Chuck/actions/runs/51963414449) passed on that commit.
  The public Mac release installed over v0.31.0, rolled back and updated forward in isolated roots.
  [Release notes](../archive/state/RELEASE-v0.32.0-notes.md) hold checksums, evidence and limits.
- **Still owed.** None of these has been run. On 2026-12-30 the operator renewed the first two
  waivers for v0.33.0 only.
  - SKILL-PICK-IME-1 on a physical Android phone. The finding stays open.
  - Ubuntu desktop, SSH and signed-in provider [rows](ACCEPTANCE-GATES.md#ubuntu-lts-releases) on
    x64 and ARM64.
  - The [Windows 11 with WSL 2 matrix](ACCEPTANCE-GATES.md#wsl-2).
  - Physical Finder folder drag and live-provider ZIP extraction for folder attachments.
  - The remaining signed-in provider, paired-device and Antigravity
    [gates](ACCEPTANCE-GATES.md), with their existing owners.
- **Open findings.** The SKILL-PICK-IME-1 gate exception covers v0.33.0 after v0.32.0.
  See [Review findings](#review-findings). Older reports under
  **Investigations awaiting evidence** need incident evidence.
- **Website** stays excluded. The untracked `website.zip` and `dist/` in the main checkout
  predate this release and were left alone.
- **Ideas for discussion.** [Parallel supervision](../ideas.md#supervising-parallel-work): Catch me up
  is the first candidate; nothing is queued. Gemini CLI onboarding is deferred on the
  [ACP wait-list](../ideas.md#acp-wait-list).
- **Checks.** Unset CHUCK_RUNTIME_ROOT; use GOFLAGS=-p=1 and a writable isolated GOCACHE.
  Full Go suites need loopback-capable execution.

- **Combined R86 execution and Think Tank storage verification.** Isolated
  `f93d5429` plus the inventory repair `7edcd7ac` passed `make test` and
  `make build` with the committed embed. The snapshot includes the docs-only
  quota closure placement `3f12ebd6` and the corrected v47 migration fixture
  `da5dfc8a`. The pin covers the execution extraction
  `8a4e2a21`, Think Tank storage `68d8cc00`, and the quota repair `f93d5429`.
  The shared receipt and logs are under `server-package-extraction/exec-package-1/`
  in project resources.

- **Combined R87 room review and R88 task verification.** Isolated
  `633010dd` passed both SQLite variants in `make test` and `make build`
  with the committed embed. The pin includes R87 review tests `41839b3d`.
  The pin and logs are under `server-package-extraction/r88/` in
  project resources. The full Go and build slot is released.

- **Combined R88 review tests and R89 quota verification.** Isolated
  `75c66382` passed spec checks, both Go variants in `make test`, and
  `make build` with its committed embed. The pin contains the R88 review tests
  at `ee8a4931` and Antigravity import repair `c5a6fae5`. The shared receipt and
  logs are under `server-package-extraction/r89/` in project resources. The full
  Go/build slot is released.

- **R90 and final R91 verification.** Isolated `a9f0094a` passed
  `make test` with both SQLite variants and `make build` with its committed embed.
  The TS-08.R188 Go writer examples passed before and after the move. Desktop
  and phone client tests passed all 111 shared cases. Four isolated controls
  caught the forbidden tagged import, duplicate Stop and launch builder through
  aliases, and omitted Follow-up recovery pass. The receipt is under
  `server-package-extraction/r90/` in project resources. The Go/build slot is released.

## Active change

- [Antigravity model import](../ready-changes/antigravity-model-import.md) —
  the saved refresh replays issue #13's agy 1.6.5 help and tab-separated rows.
  The focused FTS5 race check passed with malformed listings and a same-ETag
  backend replacement. All 2,059 UI tests and the shared embed passed after
  Folder tabs. Both Go variants, the build and Chromium journeys passed on
  isolated `4d28529b` after the R88 verification slot released. Chromium verified
  restart retention, non-default launch, repeat Settings import and suppression
  of a superseded check. Evidence is under `antigravity-model-import/` in project resources.
  AGY-IMPORT-1 through -3 closed in `aeb7ea41` and `c5a6fae5`. Both full Go
  variants, the build, the matching embed and all 2,061 UI tests passed on
  `c5a6fae5`. Chromium verified reload after a confirmed save and failed
  catalog read, retained launch, keyboard focus and the catalog after restart.
  Signed-in Mac, WSL2 and ACP qualification remain separate acceptance gates.

- [Use installed provider CLIs only](../ready-changes/installed-provider-clis-only.md)
  — TS-06.R49–R50 layout checkpoint. The verifier distinguishes provider-free
  archives from predecessor layouts and rejects mixed inventories and nested
  provider payloads. Focused release layout, packaging and transaction tests passed.
  The bootstrap verifies the first provider-free archive and executing candidate
  before bypassing the predecessor writer. Plain and FTS5 focused release/CLI
  checks passed, including intent recovery before staging and rollback/forward
  writer ownership in a simulated Linux target.
  Assembly now builds the provider-free layout and the asset gate requires it.
  Mac assembly, asset verification and both Go suites with spec checks passed
  on isolated `c045b7ff` with matching embed and pinned Node 22.22.0.
  Published v0.31.0 refused the candidate without changing selection.
  The new installer took over and its writer retained ownership through
  rollback and forward install. The archive shrank from 446,280,075
  to 96,214,241 bytes (78.4%). The expanded tree shrank from 1,147,408 to
  341,340 KiB (70.3%). Evidence is under `installed-clis/c045b7ff/` in project
  resources. Both Ubuntu targets still need packaged verification.
  The installed resolver rejects absolute overrides into the managed runtime, including
  symlink launchers. Provider resolver tests passed. The chat and isolated ACP
  child builder requires the resolved absolute launcher and reapplies it after
  all adapter environment layers. Focused plain and FTS5 runtime checks passed.
  R86 leaves selection in Server while agentlife owns claimed execution.
  Settings and first chat now offer installed-provider repair and recheck.
  Catalog saves and backend creation reject bundle requests before mutation.
  Existing installed selections load with their custom settings and the former
  source selector is omitted from responses and subsequent writes.
  Focused Go catalog, auth and provider checks and 107 UI tests passed.
  Shared `make embed` passed on source pin `cc61d10b`, including CHAT-SLIDERS
  `cf99d232` and FILE-LIMITS `8cf264ba`.
  Runtime selection, auth, quota and Antigravity startup now use installed
  executables. Historical release layout validation stays available for
  rollback. Focused FTS5 resolver, launch, auth and catalog checks passed.
  The first TS-04.R149 check disables Steer for a live Claude/Codex process
  when the ACP adapter definitively refuses the method. Content rejection
  still retains the offer, and the persisted update matches generation and
  native session. Focused FTS5 tests passed. The pinned Codex adapter now
  forwards a definitive downstream method refusal without turning it into an
  idle retry. Its steering, ephemeral fork, async question and startup
  contracts passed on the patched artifact, including with pinned Node 22.22.0.
  The external Codex fixture
  reproduced the ambiguous response before the patch and verified the typed
  refusal afterwards. An explicit missing app-server subcommand is reported
  as provider incompatibility without inferring a minimum version. The pinned
  Claude adapter also refused a fixture CLI lacking stdin settings support.
  The Ubuntu journey now checks the observed version after external install
  and update, and proves the next agent starts the replacement executable.
  Shell and JavaScript syntax checked, target execution owed.
  Focused launch composition, missing-provider and phone redaction checks
  passed with loopback. All ten UPDATE-QUOTA-1 command regressions passed.
  Chromium on the packaged candidate verified the missing-provider install
  link, external installation and recheck with the project folder retained,
  native chat registration, and the Settings path, version and override.
  INSTALL-CLI-RETAINED-1, INSTALL-CLI-READINESS-1 and INSTALL-CLI-SETTING-1
  closed in `57d34463` and `7e454fc6` (FS-09.R102–R105, TS-04.R148–R149,
  INV §§2/8/11/12/17/19/20/22). A fresh Astra 6.3 medium check reproduced
  the original failures and found retained path aliases, status parsing and
  stopped-task wake edges. Focused regressions passed after those repairs.
  On combined product pin `7e454fc6`, both Go variants, isolated embed/build
  and all 2,054 UI tests passed. Chromium confirmed update guidance and a
  successful explicit retry in the retained project after a required effort
  refusal. Evidence is under `installed-cli-fix/7e454fc6/` in project resources.
  The TS-04.R149 adapter checkpoint uses pinned Node 22.22.0 with the
  packaged patch stack and no bundled provider CLI. External fixtures prove
  native resume on both replacement executables, native approval and denial
  replies, Claude Steer and background Stop, Codex settings delivery,
  questions, cancellation, native child evidence, incomplete file reports
  and structured Steer refusal. A Codex background Stop method refusal
  originally became a generic error. The pinned
  adapter preserves it and the server withdraws Stop for that live session.
  Focused FTS5 checks verified the actionable error, retained task display and
  renewed Stop offer on resume. The running-command popover distinguishes an
  unavailable Stop from a retryable refusal. Its 12 focused UI tests passed.
  Both full Go variants and all 2,056 UI tests passed on combined source
  `83dcaea9`. On `e6cf009b`, the embed matched all 79 hashes, Mac arm64
  assembly and asset verification passed, and the focused FTS5 Stop race
  check passed. Chromium kept the command visible after the refusal and the
  resumed session advertised Stop again. Evidence is under
  `installed-clis/r149-adapter-qualification/` in project resources. Ubuntu
  amd64 and arm64 packaging and signed-in provider acceptance remain owed.
  INSTALLED-STOP-1 closed in `0da2d68d` and `2edfa0ee`
  (FS-09.R78/R104–R105/A72, TS-04.R77/R149, INV §§1/8/11/20/22).
  The Codex refusal survives the 422, the live capability update and reopening
  the chat. The next start clears it. An independent Astra 6.3 medium check
  reproduced the original failures and verified the repair at the adapter,
  API and popover boundaries. Both full Go variants, all 2,057 UI tests,
  focused FTS5 race checks, the Mac package and matching shared embed passed
  on `2edfa0ee`. Chromium verified the guidance after reload with both
  commands running and the cleared reason on resume. Evidence and the
  screenshot are under `installed-stop-1/` in project resources.

- [Complete the server package extraction](../ready-changes/complete-server-package-extraction.md)
  — R86 review of `8a4e2a21` closed with the EXEC-PACKAGE-1 repair in `7edcd7ac`
  (TS-01.R56/R86/R91, TS-06.R35, INV §§2/10/17). Both inventories resolve
  package and receiver type identities. The displaced recovery pass, wrong
  room exit receiver and direct Stop through an alias each failed their guard.
  A legitimate same-name method passed. A fresh Astra 6.3 Medium check
  repeated those controls and passed the adjacent registration restart test
  with FTS5 and the race detector.
  `internal/agentlife` owns lifecycle claims and shutdown drain, archive leases and transitions,
  checkout holds and removal reservations, registration and exit retirement, claimed start,
  resume, Stop, discard, replacement, staged Edit and recovery. Its boundary also provides
  Edit and Fork controls, peer Stop claim transfer, and separate guards for sidecar admission
  and publication. Server composes one owner by reference and retains launch composition,
  authorization, origin receipts and sequencing, quota cancellation, workspace Git and transport.
  The original checkout alias, archive cancellation, Edit-to-peer-Stop, delayed exit, failed
  registration and Switch rollback integration cases characterize the move. Package tests
  cover archive cancellation, checkout aliases in both orders, Edit handoff with the
  checkout hold, shutdown drain, Follow-up exclusion and registration retirement on temporary SQLite.
  The execution control, launch builder, application import and recovery-order inventories
  include `agentlife`. Verification logs are under `server-package-extraction/r86/` in
  project resources. The combined verification is under [Current position](#current-position).
  The R86 review queue item is settled by `6243f9b1`.
  R87 moves matching capture, redaction, synchronous settlement, retained failure retry,
  progression, opening admission, setup, judge reservation and pipeline teardown into one
  `internal/rooms` owner. It holds the room claims, opening and dispatch limits,
  and missed-work kick. Ordinary and quota reservations call the same room admission
  operation. Server wires reserved launch, judge identity decoding, claimed activation,
  exact-turn Cancel and generation-scoped Stop. Server keeps authorization, transport,
  runtime hooks, loop order and pipeline acceptance.
  Pre-move characterization and final focused plain SQLite and FTS5 race checks passed,
  including uncommitted input, withheld openings, late judge launch, invalidated judge
  resume and a private successor. Package checks cover bounded dispatch, redaction,
  committed source and launch or activation outcomes. The typed inventories cover room
  dispatch, exit, settlement and teardown order. Isolated controls detected a forbidden
  Server import, duplicate runtime control and omitted failure retry. Evidence is under
  `server-package-extraction/r87/` in project resources. Both full Go variants
  and the build passed on the pin under [Current position](#current-position).
  R87 review of `c55039b2` closed with ROOM-DISPATCH-1 (TS-01.R87/R91,
  TS-06.R35, INV §§5/16/17). The slow setup test now checks the dispatch claim
  during and after launch. Busy-room and full-pool retries are checked separately.
  The original tests passed with early release or a missing full-pool retry.
  Both defects failed the revised tests in isolated copies. Both revised tests
  passed three times with FTS5 and the race detector. No production changes.
  R88 moves task Cancel, Retry and Re-arm, reservation planning and admission,
  start and assignment binding, wait registration and progression, refused start
  settlement, restart recovery and cleanup into `internal/tasks`. One owner holds
  task-start exclusion, admission and shutdown ordering, workers and capacity cursors.
  Server supplies the settings guard, execution and pipeline effects and retains
  transport, caller authorization, the tick and schedule processing.
  Pre-move characterization and final focused plain SQLite and FTS5 race checks passed
  for authorization, budget changes, assignment binding, wait recovery and exact
  cleanup. The R91 inventories cover task startup recovery, guarded execution, the
  dispatch tick and the application import boundary. Isolated controls detected a
  forbidden Server import, duplicate runtime control and omitted task-start retry.
  Evidence is under `server-package-extraction/r88/` in project resources. Both full Go variants
  and the build passed on the pin under [Current position](#current-position).
  R88 review of `633010dd` closed with TASK-RETRY-1 (TS-01.R88/R91,
  TS-06.R35, INV §§10/17). Removing the call from `recoverStartingTasks` to
  `RetryStarts` left both inventories green. The bounded-pass inventory now
  detects that omission. The restored pin passed the focused inventories and
  start recovery checks with plain SQLite and with FTS5 under the race detector.
  No production changes.
  R89 moves quota policy and episode handling into `internal/quota`. The owner
  reserves control targets and captures exact episodes, cancels and publishes,
  dispatches eligible checks and continuations, settles runtime outcomes and
  repairs refused writes and notices. Server retains request parsing and response
  buffering, provider selection, config writes and loop order. The owner acquires
  the config lease after policy exclusion for automatic admission. Turn settlement
  takes the config lease alone, and invalidated Resume releases both leases before
  stopping its generation through execution. Room admission and archive and
  lifecycle gates use their existing owners.
  Separate quota tests cover changed manual targets, bounded cleanup, exact probe
  disposal, refused settlement, restart, and policy exclusion through the room
  commit. Server tests exercise HTTP, fake-provider and restart integration.
  Baseline characterization and focused plain SQLite and FTS5 race checks passed.
  Isolated controls detected a forbidden Server import in a tagged file, duplicate
  runtime Stop through a typed alias, and a missing unstarted-claim retry.
  Evidence is under `server-package-extraction/r89/` in project resources. The
  combined Go and build pin includes R88 review tests `ee8a4931`.
  R89 review of `75c66382` closed QUOTA-CAPTURE-1. The repair passes one scoped
  identity to quota for the reservation and both snapshot reads. The registered
  Pipeline Stop check passed with plain SQLite and FTS5 under the race detector.
  A wrong lookup returned 200 where the test requires 409. The independent fix
  check covered Pipeline Stop and Think Tank Pause. Both Go variants in
  `make test` and `make build` passed on the isolated repair snapshot. Evidence is under
  `server-package-extraction/r89/quota-capture-1/` in project resources.
  R90 extracts Follow-up capture and retry decisions, formulation and publication,
  and Revisit into `internal/followups`. It also extracts Send, promotion, typed
  Steer and Send now into `internal/submission`. The two moves use existing
  scoped lookup, lifecycle, runtime and publication effects.

  **Final R91 owner inventory**

  | Package | Exported operations and decisions | Package and integration evidence | Server composition |
  |---|---|---|---|
  | `internal/agentlife` | `Owner` launch and resume execution, guarded Stop, Edit, Switch, archive and registration | Checkout alias exclusion, archive cancellation, late retirement, Edit to Stop, and Switch recovery | Launch specification, provider configuration, authorization, projections and hooks |
  | `internal/rooms` | `Owner.Dispatch`, `ProgressRoom`, `BeginTurn`, capture settlement and pipeline teardown | Bounded room opening, retained failure, committed input, judge launch racing Stop and private successors | Room transport, committed effects and loop order |
  | `internal/tasks` | `Owner` Cancel, Retry, Re-arm, ready admission, assignment, wait, recovery and release | Authorizations, crowded admission, refused starts, exact cleanup and waiter recovery | Settings, runtime and pipeline wiring, dispatcher tick and schedules |
  | `internal/quota` | `Owner` manual control, `Dispatch`, `SettleTurn`, `ConfirmProgress`, `Recover` and `Repair` | Registered Pipeline Stop, both policy paths, exact cleanup and restart | Request parsing, provider selection, config writes and loop order |
  | `internal/followups` | `Commands` capture and update, `Generation` admission and retry, `Worker.Run`, `Formulation.Publish`, `Revisit.Execute` and `Discard` | SQLite provider-write fencing and lost receipt recovery, fake-provider allocation and publication races, interrupted attempts and Revisit replay | HTTP and agent identity, collection binding and source qualification, provider selection and isolated transport, launch preparation and shared sidecar cleanup |
  | `internal/submission` | `Send.Submit`, `Promotion.Submit`, `TypedSteer.Submit`, `SendNow.Submit` and receipt decisions | Independent SQLite replay and file disposition tests, real Go writers for the reviewed TS-08.R188 examples, and queue and runtime races | Bounded parsing, upload slots and cleanup, reply projection and existing atomic runtime admission |

  Revisit launch encoding stays in Server alongside the ordinary launch request.
  The Revisit owner accepts a frozen launch payload produced for its chosen project.
  The shared sidecar cleanup loop composes provider disposal for multiple consumers.
  Follow-ups retains its exact attempt and allocation decisions.
  R91 guards all six packages for Server imports, runtime control and launch-spec
  construction, and tests periodic recovery and composition order by typed receiver.
  State writer and remote route inventories remain in their original suites.
  Evidence is under `server-package-extraction/r90/` in project resources.
  R90 and final R91 review of `a9f0094a` closed with R91-ORDER-1
  (TS-01.R83/R90/R91, INV §§10/17/19). The inventory now checks both
  startup recovery calls before dispatch and all four submission sequences.
  Removing the recovery retry and steering before receipt preparation passed
  the old inventory and failed the revised one. Both package suites and focused
  server checks passed, including provider admission, publication, restart,
  lost Revisit responses and both reviewed Go reply suites.

- [Agent Think Tank operations](../ready-changes/agent-think-tank-operations.md) —
  TS-14.R34/R36/R37 checkpoint. Migration 111 keeps legacy human and pipeline
  authorship and adds creator and saver snapshots. Room creation and template save
  share the existing SQLite writes. Agent replay has a separate caller scope.
  Deletion spends an agent create key in the room transaction.
  Focused plain Go and shuffled FTS5 race checks for state, server and messaging
  passed on isolated `f8cb695e` with this slice applied. The build, spec checks
  and 73 Think Tank UI tests passed.
  Independent review of storage checkpoint `68d8cc00` closed cleanly. Focused
  state and REST tests passed twice under shuffled FTS5 race checks. An isolated
  eight-way template save race returned one template and preserved the original
  saver after source deletion, restart and rename at one and four CPUs.
  Both full Go variants and the build passed for `68d8cc00` on the combined
  pin under [Current position](#current-position).
  The agent-access checkpoint adds catalog and template discovery, bounded room
  inspection and exact published synthesis, generation-fenced creation and template
  saves, and source-qualified file references. Migration 112 adds retained brief
  authorship, exact attachment cleanup and a durable room-list position. Desktop
  template drafts retain brief references across edits, and the installed skill
  covers the registered setup and inspection tools.
  Focused plain Go and shuffled FTS5 race checks passed on isolated `6243f9b1`
  with this checkpoint applied. Spec checks, TypeScript checking and all 73
  Think Tank UI tests passed. Logs are in project resources under
  `think-tank-agent-access/`.
  Independent Astra 6.3 medium review of agent access (`980909ea`) closed
  THINK-TANK-ACCESS after `e6690ece` and `089e643e` repaired effort presence
  and replay, refusal codes, launch inspection and installed guidance.
  The final pin `a3b79d14` removes the test-only store writer and passed both
  full Go variants, spec checks, 139 affected UI tests and the build with a
  matching isolated embed. The built desktop preserved an explicitly empty
  effort through a live template save. Evidence is under `think-tank-access-fix/`
  in project resources. LOAD-GUIDANCE-FIXTURE-1 repaired the initial FTS5
  initialize timeout in the fixture. The intentional timeout now starts at Load
  and both cases assert the peer received the requested session ID (TS-04.R22,
  INV §17). An 800 ms peer startup delay failed both original cases and passed
  both repaired cases three times. Logs are under `load-guidance-fixture-1/`
  in project resources. a_3c325a owns combined full verification.
  Controls checkpoint `83dcaea9` adds generation-fenced controls, judge repair,
  queued shared input and room, existing-chat and new-chat annotations. Migration
  113 retains authorship, control receipts and exact annotation recipient claims.
  Focused FTS5 race tests, 2,056 UI tests, the matching embed and build, and the
  built desktop attribution checks passed. Shared embed `43132789` matches the
  source pin. Both full Go variants and spec checks passed in the isolated
  checkout. The receipt and screenshots are under `think-tank-controls/` in
  project resources.
  THINK-TANK-CONTROLS closed at `397309a2` (TS-14.R36/R37/R39, FS-17.R23).
  Annotation admission now checks the launch and delivery records together.
  Turn reads preserve the sender of queued mentions. Member bypass and stale
  expectations return the specified codes and retry classes. The independent
  Astra 6.3 Medium check passed FTS5 race tests and reproduced all three defects
  on the original code. Both full Go variants, spec checks and the build
  passed on isolated `397309a2`, including Load fixture fix `413eb7c7` and a
  matching generated embed. Evidence is under `think-tank-controls-fix/` in
  project resources. R87 can use `397309a2`. Credentialed acceptance remains.

- Combined architectural review of `99d93c93` completed on 2026-12-26.
  [Assessment](../archive/reviews/architecture/v0.31.0-next-evidence.md) covers all five
  refactors. Application services remain in progress. ARCH-POST031 is closed.

- [Asynchronous Codex questions](../ready-changes/asynchronous-codex-questions.md) —
  design repair `83b21fcc` implemented for FS-03.R142–R143 and TS-04.R146–R147.
  Focused runtime, storage, loopback, CLI and UI checks passed. The bundled Codex
  ACP 2.13.0 probe verified active injection, idle consent, Stop, and a race in
  which a native reply outlives its HTTP caller. With the fence disabled, the
  answer reached the successor in the control. Desktop keyboard targeting and
  paired phone touch targeting passed in Chrome, including retained drafts and
  the stale phone outcome. The final phone refresh fix preserves draft input and
  disables actions on read failure. All 2,035 UI tests and the embed build passed
  on `e46b03a6`. Both full Go variants, the build and the spec checks passed on
  `f2df504a` after the R83 fixture repair. Evidence is in project resources under
  `async-codex-questions/`. Independent check `tk_4d024d3ddb4584ea` reviewed
  ASYNC-WITHDRAW-1, ASYNC-DISPLAY-1 and ASYNC-HISTORY-1 on `5bad0be1` and
  reopened ASYNC-CONSENT-1 for overlapping touch targets. The follow-up
  passed independent Chrome touch and Enter checks at 390, 430 and 768 px.
  The overlapping release regression failed on `5bad0be1` and the draft
  survived on the repair. All 2,038 UI tests, the embed and spec checks passed.
  Both full Go variants, spec checks and `make build` passed on isolated combined
  pin `c17f9ac8` with its verified UI assets. Logs and the embed manifest are in
  project resources under `r83-promotion/combined-c17f9ac8/`. Implementation review
  is closed. Signed-in Codex and physical phone push remain
  [release acceptance gates](ACCEPTANCE-GATES.md#other-gates).

- [Application services and server composition](../ready-changes/application-services-and-server-composition.md)
  — the first R78 read checkpoint moves startup attachment receipt enumeration into a
  streaming state read. The source and current owner queries, revised-original evidence,
  and per-conversation failure gate precede file pruning. On isolated `dce9b1ee` plus the
  three R78 Go files, four focused attachment recovery tests passed twice shuffled in
  plain SQLite and under FTS5 with the race detector. Spec checks passed. Ignoring
  visitor errors in the snapshot lost the attachment in both corrupt receipt cases.
  Review of `63021d1f` closed R78-SOURCE-1 and R78-PRUNE-1 (INV §§7/17/19).
  Omitting the moved receipt's source passed the old restart test and lost the
  pending original in the strengthened test. TS-02.R47/R73 now distinguish
  superseded upload cleanup from ownership under FS-22.A12. All four checks
  passed twice shuffled in plain SQLite and under FTS5 with the race detector.
  The tracked files and commands checkpoint moves both queries into cancellable state
  reads. The wire characterization passed before the move. Focused state and server
  checks passed twice shuffled in plain SQLite and under FTS5 with the race detector
  on isolated `38a579d9` plus the four scoped Go files. Spec checks passed there.
  Review of `78aeef2c` closed R78-COMMANDS-1 (INV §§11/17). The revised HTTP
  test caught reversed command order and another agent's rows independently.
  Focused tracking checks passed twice shuffled in plain SQLite and under FTS5
  with the race detector.
  The phone file and search-match checkpoint moves exact tracked-path authorization
  and bounded passage reads into state. Phone path verification stays at the access
  boundary, and passage reads retain the separate history connection. HTTP
  characterization passed before the move with FTS5. On isolated `b0e13cd6` plus
  the six scoped Go files, the focused server checks passed twice shuffled in plain
  SQLite and with FTS5 under the race detector. Spec checks passed. Independent
  review of `b883704e` closed cleanly. Focused server checks passed twice shuffled
  in plain SQLite and under FTS5 with the race detector. Temporary state probes
  verified exact spelling, multibyte limits, stale digests and cancellation in both
  variants. HTTP tests caught a writer-bound session lookup and a tracking error
  masked as a missing file. The operator coordinates combined Go suites and the build.
  Initial slice 1 tests cover invocation order, both listener muxes, publication failure,
  lost dispatch kicks and retained history across a permission append failure. Focused server and
  state tests and spec checks passed on an isolated `c4365d90` plus the scoped change. The
  dispatcher inventory catches an intentional due-time and schedule order reversal. Review of
  `a61b3468` closed cleanly. Two shuffled runs of the focused server and listener guard tests
  passed at that commit. The room-loop checkpoint verifies that a stored synthesis reaches its
  stage while another room's judge launch is blocked. Joining dispatched workers in an isolated
  overlay left the stage task ready. The bounded-pass inventory now crosses from server into
  pipeline and checks pipeline's server import boundary. The writer inventory also tracks
  activation, room attempt and attachment receipt updates across `internal/`. Focused checks
  passed twice shuffled, with SQLite FTS5, and twice with the race detector for the room loop
  and composition inventories. Independent review of `e5cbe54d` closed cleanly
  (`tk_d20b3c9974b19023`). Five focused tests passed twice shuffled. Review caught mutations
  that removed the pending-output read, introduced a forbidden import, and added a lowercase
  receipt writer. TURN-TRIAL repairs landed at `802f5293` and `6fcb935e`. The R61–R64 trial
  and review are complete after EXEC-RETIRE-1 closure at `f654e5b8`. The first R79 checkpoint
  gives one private room-turn service capture, failure fencing and synchronous settlement for
  ordinary and quota turns. Server owns the hook order, projection and pipeline kick. A direct
  SQLite test covers successful sealing and withholding after an uncommitted source event.
  Focused room and quota checks, focused races, `make build` and both Go variants in `make test`
  passed. Independent review of `15170fcc` found two inherited capture lifetime and size
  issues. ROOM-CAPTURE-1 and -2 closed after independent verification and the combined Go suites.
  The next R79 checkpoint moves reserved participant setup into private room progression.
  The room claims each slot before ordinary launch, records the outcome before publication,
  and returns the kick decision to server. Focused shuffled plain and SQLite FTS5 race checks
  passed across server, state and pipeline, including setup, room closure, wake and quota.
  A direct SQLite test caught a launch without a prior slot claim. Spec checks passed.
  Independent review of `7910bed9` closed cleanly. Eight shuffled setup, launch and Stop
  tests passed. The SQLite test rejected a launch with a different generation from its claim.
  The R79 opening and turn checkpoint in `916d9dc4` moves bounded starts, eligibility,
  guarded admission and start-refusal compensation into private room progression.
  ROOM-RESUME-1 and ROOM-HOLD-1 closed after independent check `tk_ed8bb69468ee70d1`
  on `1e766b79` (TS-01.R62–R63/R79, TS-14.R2/R6/R20/R23, FS-21.R32,
  INV §§4/5/15/17/18). Both regressions failed with the prior progression file.
  Committed refusals settle before resume releases the claim. Pre-admission holds
  check opportunity and pipeline ownership atomically. The R79 judge and teardown checkpoint
  moves judge reservation, launch outcome, and pipeline room closure into private room
  progression. Server supplies the guarded cancellation and owned-generation stop. Pipeline
  reconciliation retains `cleanup_run` until marked launches are settled. Before the fix the
  regression reached `stopped` with the teardown marker still set for both judge and participant.
  Focused shuffled plain SQLite and FTS5 race tests passed in server, pipeline and state.
  Spec checks passed.
  R79-JUDGE-STOP-1 closed after independent check `tk_b7323373689192ce` on `29da019d`
  (FS-21.R42, TS-01.R79, TS-09.R54, TS-14.R20, INV §§4/5/15/17/18/23).
  Ten focused tests passed. Both regressions failed before the repair, which retires
  the judge across both launch/close orders and fences stale resume while preserving
  private work and completed synthesis.
  Both full Go variants, spec checks, and `make build` passed on isolated pin
  `8d790a5a`, covering every Go checkpoint since `c17f9ac8`, including R83 typed
  Steer (`8cc9e9e4`), the Antigravity fixture (`67699b21`) and the initial R80
  due quota admission checkpoint (`18c3f6e6`). The embed matched the verified
  `c17f9ac8` assets. Evidence is in project resources under
  `r79-room-capture/combined-8d790a5a/`.
  The initial R80 checkpoint moves the due cursor, start cap, owner action keys
  and claim into private quota dispatch. The old path passed the SQLite contention
  and missing-owner characterization on `1992435c`, alongside running and stopped
  continuation, superseded wake cleanup and R79 room continuation and refusal.
  Focused shuffled plain SQLite and FTS5 race checks passed on `8cc9e9e4` plus
  this checkpoint, including the dispatch inventory, snapshot precheck and notice repair.
  Spec checks passed. Removing cursor advancement failed the contention test.
  Review of `18c3f6e6` passed focused shuffled plain SQLite and FTS5 race checks,
  including R79 room continuation and refusal. R80-STORE-1 closed after
  independent check `tk_21fdc83d02c307ae` and repairs `6156902a` and `953d140d`.
  The committed old-probe regression failed on `b95cb7f8` and passed on
  `953d140d`. Cleanup requeues either kind of unstarted claim and preserves
  started claims for settlement.
  Isolated `13502eee` passed both full Go suites, spec checks, and `make build`
  with the verified embed. The pin covers all Go checkpoints since `8d790a5a`,
  including R83 Send now extraction and request-ID repair, both R80 repairs,
  and R81 Cancel. Evidence is under `r80-store-1/combined-13502eee/` in project resources.
  The integration slot is released.
  The R80 check settlement checkpoint moves exact probe receipts, ready selection evidence
  and bounded cleanup into a private quota operation. A direct SQLite test verifies that
  cleanup skips a live probe and a late ready result cannot revive a cancelled claim.
  Focused quota characterization passed before the move on `6b7de9ff`. Spec checks and
  focused shuffled plain SQLite and FTS5 race checks cover the scoped change on
  `b8bfb246`.
  Independent check `tk_da52a8e254711ad4` closed R80-SETTLE-1 and R80-CLEANUP-1
  from review `7cad0d66` on repair `5aa5052d` (FS-01.R51, TS-01.R80,
  TS-04.R97, TS-10.R46–R47, INV §§7/15/17/18/23). Shuffled FTS5 race checks
  passed across server, state and runtime. The SQLite lock and prompt-refusal
  regressions failed before repair. The sweep retries settlement for the exact
  attempt and retains disposal ownership across refusal and restart. Checks
  covered cancellation, replacement, and protection of the successor's receipt.
  The build passed on isolated `5aa5052d`. Its plain suite found a stale
  writer inventory count. Main correction `5d768c08` records the cleanup-only
  write. Isolated `8bb4a958` adds only that inventory correction to `5aa5052d`.
  Both full Go suites, spec checks and `make build` passed there with the
  verified embed. It covers all Go checkpoints after `13502eee` through
  `5aa5052d`, with R80–R83 receipts in project resources under
  `r80-settlement/combined-5aa5052d-plus-5d768c08/`. The integration slot is released.
  The R80 continuation checkpoint moves progress, notice and success receipts
  and bounded repair into a private quota operation. A SQLite regression failed
  on the old path when notice acknowledgement was followed by a replacement claim.
  The repaired sweep leaves that claim eligible. Focused shuffled plain SQLite
  and FTS5 race checks passed, including live progress, append and index repair,
  interrupted input, refusal, room continuation and task restart. Both full
  Go variants and the build passed on isolated `86a5ec4d` with the continuation
  receipt repair `ac4afde6`.
  The R80 post-admission refusal checkpoint moves the hold into continuation
  settlement and fences it by the admitted generation and turn. The SQLite
  restart test preserves the hold and caught a mutation that accepted stale
  execution evidence. Focused plain SQLite and FTS5 race checks passed for
  refusal, room compensation, task restart, notice repair and startup order.
  Spec checks passed. R80-REFUSAL-1 closed after independent verification of
  `646e36d0`. The [review findings](#review-findings) record combined coverage on
  `b0e13cd6`. The R80 startup checkpoint moves claim recovery
  and the initial bounded repair into continuation settlement. The composition
  inventory covers the quota pass internally and its position before mail recovery.
  Focused shuffled plain SQLite and FTS5 race checks passed twice. Reversing
  the quota phases in a temporary overlay repaired a notice even though claim
  recovery failed, and the startup test caught it. Spec checks passed.
  Startup review of `25ba2c2b` closed clean. Focused shuffled SQLite and FTS5
  race checks passed twice on that isolated commit. Disposable probes confirmed
  a notice read failure blocked readiness and the ninth notice waited for the
  next pass. The inventory caught reversed quota phases and mail before quota.
  The terminal evidence checkpoint moves schedule policy, the owner commit and finished-turn
  outcomes into a private quota operation. Independent review of `97f64175` through
  `4659c9cb` closed cleanly. Focused shuffled server checks passed on that pin with
  plain SQLite and FTS5 under the race detector at one and four CPUs. Runtime checks
  passed for stale and cancelled turns and held successors. A route-only selection
  comparison caused the changed-selection regression to fail as expected.
  The combined check is recorded under [Current position](#current-position).
  R83 characterization compares all 44 reviewed R188 examples from `9bdf3a19` with
  actual Go receipt writers and HTTP handlers. The new tests cover exact wire fields,
  ID-less Send, and upload ownership on refusal and replay. Eight focused server tests
  passed shuffled in plain SQLite and with `-race -tags sqlite_fts5` on pinned
  `55796a1d` plus this checkpoint. Spec checks passed. Independent review of `af6c837d`
  passed seven focused tests and caught a mutation exposing consumed held IDs.
  R83-PROMOTION-REVISION-1 and R83-PROMOTION-LEGACY-1 closed after independent
  check `tk_1c71773f293c93ba` on `91eeac5b`. Both HTTP regressions failed on its
  parent and passed on the repair. The runtime fixtures in `f2df504a` select the
  displayed held ID and revision when a second entry is pending. Focused runtime
  FTS5 race checks passed. On pin `f2df504a`, spec checks, both full Go variants
  and `make build` passed with the verified `e46b03a6` UI assets. Logs are under
  `async-codex-questions/` in project resources.
  The ordinary Send checkpoint moves replay, recovery claims, assignment routing, wake and
  admission into a private operation. HTTP retains upload slots, cleanup and the reply writers.
  Runtime still owns atomic admission and asynchronous delivery. Focused shuffled server
  checks passed in plain SQLite and with the FTS5 race detector, including the R188 writers,
  multipart cleanup, moved assignment replay, recovery and promotion. Focused FTS5 race
  checks of quota admission, unwritten markers and the state writer inventory passed.
  Process-free SQLite tests cover claim-before-write, replay and draft refusal. A mutation
  that incorrectly transferred files on refusal failed its test. On combined pin `06726ad5`
  with R79, spec checks, the full FTS5 Go suite and `make build` passed. The plain
  Go suite stopped on AGY-INSTALLED-RESTORE-TEST-1. Logs and the embed manifest are under
  `r79-room-capture/combined-06726ad5/` in project resources. Independent review of ordinary Send at `a42f13d9`
  closed cleanly. Eleven focused server tests passed twice shuffled and two runtime
  FTS5 race checks passed. The replay test caught a dropped replay flag.
  The promotion checkpoint moves empty Steer selection and receipt settlement into a
  private operation. Runtime still claims the exact head and revision. HTTP projects
  the result, and typed Steer shares the receipt helpers. Focused plain and FTS5 race
  checks cover promotions, refusals, the R188 writers and the state writer inventory.
  R83-PROMOTION-CLAIM-1 and R83-PROMOTION-REFUSAL-1 closed after independent
  check `tk_51a3cfe5b270ee20` passed on `366bdf5b`. Both regressions failed on
  `4bd4ba63` and passed on the repair. Focused server and runtime checks passed
  in plain SQLite and twice under the FTS5 race detector. Both full Go variants,
  spec checks and `make build` passed on isolated combined pin `c17f9ac8`.
  Logs and the embed manifest are in project resources under
  `r83-promotion/combined-c17f9ac8/`.
  The typed Steer checkpoint moves legacy ID creation, receipt replay and preparation,
  marker retention, and runtime dispatch into a private operation. Promotion shares receipt
  settlement. HTTP retains upload slots, cleanup and reply writing. On `1992435c` plus this
  checkpoint, focused shuffled server and state checks passed in plain SQLite and with
  FTS5 and the race detector. Coverage includes the R188 reply examples, fallback,
  promotion, and file disposition on pre-admission refusal, provider refusal and uncertainty.
  Spec and diff checks passed. Independent review of `8cc9e9e4` found no defects. Focused
  Steer and R188 tests passed in plain SQLite and with FTS5 under the race detector.
  Disposable HTTP probes verified distinct legacy IDs, cleanup before admission,
  and one retained file and one provider call across uncertainty, retry and conflict.
  The Send now checkpoint moves admission replay, selector conflicts and the Stop race
  recheck into a private operation. It returns the original receipt or a typed refusal
  for HTTP projection. On `8d790a5a` plus this checkpoint, focused plain SQLite and FTS5 race
  checks passed for the R188 replies, quota reservation and replay, Stop, and queue recovery.
  Removing the Stop recheck failed the process-free test for an admission that wins before
  Stop. Combined Go suites and build passed on `13502eee`.
  R83-NOW-ID-1 closed after the independent check `tk_3bb3d672aa4c98e9` found a
  successor's Send now ID could replay a moved assignment receipt. The HTTP
  regression failed on `13502eee`. The follow-up returns the request-content
  conflict at the successor while preserving the original Send and Send now
  replays. Focused plain SQLite and FTS5 race checks covered the collision,
  moved-receipt restart recovery, Stop and submission replay. Combined Go suites
  and build passed on `8bb4a958` with the successor receipt repair `4a9147b0`.
  R81 Cancel (`3cc92e37`) shares the task-start-locked commit and post-commit
  cleanup, evaluation, publication and reread for REST and MCP. The operator
  route keeps its stage guard. Agent ownership is checked under the start lock.
  REST cleanup uses the request context and MCP cleanup has an independent context.
  The contention characterization passed before extraction. The focused plain
  SQLite and FTS5 race checks and `make check-specs` passed on `cf15c397` plus
  the three R81 files. Moving agent authorization ahead of the lock failed the
  contention test in that disposable snapshot.
  Independent review closed Cancel on `3cc92e37` without findings. Focused
  server checks passed before and after extraction. Plain SQLite and FTS5
  race checks passed across server, messaging and state. Removing the agent
  check failed the masked-refusal assertion. At `13502eee`, four FTS5 race checks
  passed for start-lock contention, REST cancellation and runtime release,
  agent authorization, and MCP creator lookup.
  The combined Go suites and build include Cancel at that pin.
  The R81 Retry and Re-arm checkpoint shares the assignee gate, durable
  transitions and post-commit publication across REST and MCP. Focused
  pre-extraction characterization passed against `4a9147b0`. Focused plain
  SQLite and shuffled FTS5 race checks passed across server, messaging and
  state, and `make check-specs` passed. Removing the archived-assignee check
  or Re-arm publication failed the corresponding regression. Combined Go suites
  and build included Retry and Re-arm on `8bb4a958`.
  Independent review closed Retry and Re-arm on `ef14dce2` without findings.
  Focused plain SQLite and shuffled FTS5 race tests passed across server,
  messaging and state. Omitting Retry publication in a disposable Go overlay
  failed the agent task update assertion.
  The R81 dispatch progression checkpoint gives one private operation the
  unsuccessful-start publications, result evaluation, recursive failure propagation,
  waiter notification and parked-source cursor. Live start, restart recovery and
  yield cleanup use it. Focused plain SQLite and shuffled FTS5 race checks passed,
  including dispatch order, assignment binding, restart, and owned and borrowed
  cleanup. A SQLite test without Server verifies that a missed park notification
  reaches a transitive dependent and wakes its yielded watcher once. Removing
  recursive propagation in a disposable overlay failed that test. Spec checks passed.
  Independent check `tk_bca978ee7ae11f4c` closed R81-PARK-1 from review `8dcdb44b`
  on repair `88b99af9` (FS-16.R8/R23/R33, TS-01.R81, TS-10.R29/R49, INV §§5/15/17/18/23).
  The repair re-evaluates the durable prerequisite and checks the current watch and source
  in the wake write. Both assertions failed against the parent: the old park blocked a child
  created after Retry and woke a waiter registered at the retried revision. Focused plain
  SQLite and shuffled FTS5 race checks passed. Combined Go suites and build
  included the R81 park repair on `8bb4a958`.
  The R81 startup recovery checkpoint moves interrupted-start settlement and its
  bounded retry queue into one private operation. The server supplies the shared
  task-start lock, runtime stop and post-commit progression. Focused plain SQLite
  and shuffled FTS5 race checks passed for startup contention, retry rotation,
  restart settlement, park propagation and waiter wake. A SQLite test without
  Server caught an obsolete retry reaping a replacement attempt when the
  attempt-ID guard was removed in a disposable overlay. Spec checks passed.
  Independent check `tk_47a38c07483b58f2` closed R81-INTERRUPT-1 after nine
  focused tests passed. The watcher regression failed on `c47afff0`.
  Ready admission moved into a private bounded operation in `47f52706`. Server
  still plans and starts the reserved execution and orders charged reservations with
  settings publication (FACTORY-031). The operation owns the cursor, worker slots
  and shutdown exclusion. Focused shuffled plain SQLite and FTS5 race checks passed
  on `38a579d9` plus the checkpoint. A SQLite control without the cursor reset
  admitted the youngest task before the oldest after capacity returned. Spec checks
  passed. Independent review `tk_183ffa770f490996` closed ready admission on
  `47f52706` with no findings. Focused shuffled plain SQLite and FTS5 race checks
  passed on `78aeef2c`. A control that reserved work with no free worker failed
  the oldest-first test at the premature reservation.
  Guarded runtime cleanup moved into a private operation in `64397a09`.
  Cancellation, person-recorded results, pipeline controls, turn end, dispatcher
  retries and startup share release and yield settlement under the task-start lock.
  Server supplies the guarded runtime effects and post-commit callbacks. On
  `b0e13cd6` plus the checkpoint, focused shuffled plain SQLite and FTS5 race
  checks passed across server, state, messaging and runtime. A SQLite control
  that let a busy yield release capacity early failed at the retained-claim
  assertion. Spec checks passed. Six focused restart, deletion, capacity and
  pipeline repair checks passed with FTS5 and race on `b883704e` plus the checkpoint.
  Independent check `tk_733d2b97b97df9d1` passed repair `de401295` and closed
  R81-CLEANUP-1–4. All four regressions failed on the old code.
  Assignment preparation and delivery remain in the dispatcher.
  Isolated `448589ed` passed both full Go suites, spec checks and `make build`
  with the default macOS temporary path and the verified embed. The pin covers
  every Go checkpoint after `86a5ec4d`, including R78 phone reads, R80 quota
  startup recovery, R81 cleanup, the R84 cwd fix and the R82 fixture repair.
  The receipt and logs are in project resources under
  `r81-cleanup/combined-448589ed/`. The integration slot is released.
  The R84 pipeline checkpoint injects late SQLite failures in room-stage creation and
  acceptance of a finalized judge entry. Reopening the store and manager recovers one room
  visit with frozen input provenance and one accepted synthesis at the approval gate.
  Both partial-commit overlays failed the regression. Six focused pipeline checks passed
  twice shuffled in plain SQLite and with the FTS5 race detector. Spec checks passed.
  Independent review of `4530cf14` closed the R84 pipeline checkpoint cleanly.
  Six focused tests passed twice shuffled in plain SQLite and under FTS5 race.
  The restart test caught both partial commits and missing judge entry provenance
  in three independent Go overlays. The workspace checkpoint moves planning, setup,
  verification, consented removal and restart reconciliation into a private workspace
  owner. Project and run removal share R60's lifecycle reservation and durable owner
  check. Restart restores surviving or uncertain checkouts to ready for fresh consent
  and records removal only on proven absence. All 31 focused plain and FTS5 race
  tests passed, including aliases, uncertain process identity, interrupted removal,
  preserved history, dirty consent and missing branches. Spec checks passed.
  Evidence is in project resources under `r84-workspace/`. The workspace repair
  `3d33db9b` and frozen provider cwd repair `88d9a3f4` passed independent checks.
  The [review findings](#review-findings) record the combined coverage.
  The initial R82 checkpoint moves guarded formulation publication and cleanup settlement
  into a private operation. The pre-extraction SQLite characterization passed for a current
  attempt, an active lifecycle claim, a replaced origin, cancellation, deadline and resolution.
  Focused shuffled plain SQLite and FTS5 race checks passed on `13502eee` plus the checkpoint.
  They include native head fallback, Edit, native-turn exclusion, disposal and lost Revisit
  replay. Removing the active lifecycle-claim check let stale prose commit and failed the
  characterization. Evidence is under `r82-publication/` in shared project resources.
  Independent review closed `b24f356e` without findings. The characterization passed
  against the parent and caught removal of the origin check. A disposable probe read
  the committed result inside both guards. Focused shuffled server and state checks
  passed in plain SQLite and FTS5 race runs.
  The R82 generation checkpoint owns durable capture and retry signals, interruption recovery,
  host and origin slots, and the claim check under the mutation lock. Server supplies execution
  and sequences sidecar cleanup. The two new characterizations passed before extraction.
  Focused shuffled plain SQLite and FTS5 race checks passed on `e3dc7420` plus the checkpoint.
  Increasing the host cap admitted the third capture and failed the saturation test.
  Evidence is under `r82-generation/` in shared project resources. Independent check
  `tk_a5ef304ed7a19d25` closed R82-RECOVERY-1 on repair `e7017815` (FS-23.R3,
  TS-01.R82, TS-15.R9, TS-16.R7, INV §§9/17/18/23). Four focused SQLite tests passed.
  A parent overlay left the old claim running and failed the regression. Combined Go
  suites and build included the R82 startup repair on `8bb4a958`.
  Independent check `tk_cfe41b77e38ed47d` closed R82-REVOKE-BARRIER-1 on
  `448589ed`. The fixture waits for the fake provider's formulation prompt
  before resolving the item and checking both retrieval paths during held disposal.
  The shared coordinator owns the combined Go verification.
  The R82 Revisit receipt checkpoint owns advancement, discard exclusion, launch
  confirmation and recovery from the accepted conversation input. Server retains selection
  admission and supplies launch under the lifecycle claim, conversation delivery,
  project-guarded mail commit and notification. The SQLite regression injects a write
  failure after input acceptance and checks recovery of the same effect and recipient.
  Focused shuffled plain SQLite and FTS5 race checks passed. Changing the input receipt
  lookup to miss the accepted prompt failed the regression. Spec checks passed.
  R82-DISCARD-1 closed on `c47afff0` after independent check
  `tk_6d89afc8c8d5d1dd` (FS-23.R5, TS-01.R75/R82, TS-16.R10–R11,
  INV §§5/15/17/18/19). Discard resolves stranded sends from the conversation
  receipt without dispatch, and the composer reports recovered delivery.
  The HTTP and composer regressions failed before repair. Shuffled plain SQLite,
  two shuffled FTS5 race runs, 33 focused Follow-ups UI tests and spec checks passed.
  The full UI suite passed all 2,039 tests in 158 files on the UI tree shared by
  `448589ed` and `da319830`. On `da319830`, `make embed` passed the UI build,
  the embedded files matched `ui/dist`, and `make build` passed. The combined
  Go suites for the receipt checkpoint remain with `a_2169c7`. Independent review
  and repair of the selection admission checkpoint closed on `1ee691c3`.
  The TS-16.R12 rendered desktop journeys passed on `81652887` with isolated SQLite
  and fake ACP in Chromium. FS-23.A1–A4 evidence covers capture and focus,
  held generation and reload, counts, archived-source fallback, received mail and
  one-recipient recovery after launch cancellation, response loss and restart.
  Focused FTS5 Go tests passed. Screenshots, scripts and logs are in project resources
  under `r82-desktop-acceptance/`. The combined check is recorded under
  [Current position](#current-position). Signed-in provider qualification remains in the acceptance gates.
  Independent review of `ae5456e4` closed R82-A4-EVIDENCE-1 (INV §§13, 15, 17).
  The Chromium rerun in `r82-desktop-acceptance/review/` verified exact descriptions
  and open statuses after recipient replies, then explicit MCP resolution. After
  restart the displayed name matched SQLite and replay kept one agent and one mail.

- **Provider decisions and prompt interpretation** ([change](../ready-changes/provider-architecture-and-outcome-interpretation.md)).
  Review of `b6ef9dda` closed PROVIDER-PRECEDENCE-1 (INV §17). Check and sidecar
  tests now distinguish equal-revision replacement from the quota override and
  exercise competing failure IDs in both directions. The later slices remain separate.
  The follow-up commit titled "Isolate provider reset date conventions" separates Claude and Codex
  time-only rules from shared clock validation. Focused reset and RPC-refusal tests passed.
  The commit titled "Share provider requirements for isolated sessions" records the common
  Claude setup and the disposal and title requirements. Focused check and sidecar tests passed.
  The commit titled "Isolate sidecar opening and read-back decisions" moves Claude and Codex
  opening parameters and Codex read-back refusal into the sidecar policy. Focused sidecar tests passed.
  The shared-checkout suite collected a mixed source tree. Loopback verification on
  pinned `157fcedd` records its statuses in shared resources `provider-architecture-evidence/`.
  Follow-on review of `a07f248c`, `510d61f5` and `157fcedd` closed after repair
  `6d1630f5` passed independent check `tk_b683f447495db76c`. This closes
  PROVIDER-DISPOSAL-1, PROVIDER-BINDING-1 and PROVIDER-PARITY-1. The reviewer
  verified the real allocation boundary, exact-session cleanup retry and regression
  failures under all three mutations. Focused ordinary and race checks, the Go build
  and spec checks passed. The runtime package passed in the pinned plain suite.
  Full Go closure remains tracked in shared resources `provider-fix-evidence/`.
  Signed-in acceptance remains in [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).
  The provider continuation used the reviewed TS-01.R57–R58 opener at `123e609d`.
  Independent review of `8c3396f0` closed PROVIDER-LOAD-1, PROVIDER-REWIND-1
  and PROVIDER-FORK-1 for `e3864208`. Seven focused sqlite_fts5 checks passed.
  Overlays caught the old Load and rewind decisions and an incorrect frozen
  persona on both fork routes. Antigravity history remains fixture-only.
  PROVIDER-PROMPT-INVENTORY-1 is closed in this unit. The stale Codex naming
  location reproduced in the focused inventory. The corrected inventory passed
  in both Go variants and still checks the exact set and counts of prompt calls.
  Shared Go coverage stays with `tk_efa6d2003d1db2af`.

- [Agent execution and lifecycle](../ready-changes/agent-execution-and-lifecycle.md) — slice 1
  shares a lazy fake ACP build per suite and gives each test a private executable.
  New, Load refusal/retry and Fork characterization passed focused checks. Runtime
  and fixture race checks, suite cleanup after a build failure, and focused server
  registration, launch recovery, and terminal bootstrap checks passed. Repeated normal,
  shuffled and race groups went from 14 peer builds to one in runtime and eight to one
  in server. Eleven server lifecycle barrier tests passed. Evidence is in project resources
  under `agent-execution-lifecycle/`. Review of `625661ef` closed in `e01e3824`
  after strengthening retry wire checks and private copy mutation coverage. Both caught
  injected defects. TURN-TRIAL released its files after `802f5293` and `6fcb935e`.
  Cancel repair `bf254c82` passed independent check `tk_4d27588323f841f1`. The opener
  checkpoint shares child preparation, initialization, New validation, and session
  configuration, with separate native Load and Fork and caller-owned publication and
  discard. Focused runtime race checks, server publication checks, spec checks and
  the build passed. The broader race group passed twice with the pre-existing
  AGY-WITHDRAWAL-VERIFY-1 case isolated separately. Both pinned Go variants passed
  runtime and terminal. Their server receipt assertions reproduced SENT-CHECK-SERVER-1.
  Evidence is under `agent-execution-lifecycle/opener/`.
  Provider has the shared startup slot after `123e609d`. Review of that opener
  checkpoint closed cleanly in `tk_098799d874cf149c`. It covered replay gating,
  Load refusal, configuration and caller-owned publication and cleanup.
  Independent review of archive and checkout (`1148f75f`, `c6943108`) closed
  ARCHIVE-CANCEL-1 at `507d4c1e` (TS-01.R59, INV §§5/17). Both cancellation
  regressions failed five times before repair and passed five shuffled FTS5
  race runs each at one and four CPUs after repair. Project cancellation
  preserves the stored flag and allows retry. Agent cancellation also releases
  the project transition. The checkout checkpoint moves canonical path
  resolution outside the lifecycle mutex and rejects a second removal through an alias.
  The alias test failed before the repair. Both full Go variants, focused race
  checks and the build passed on the combined archive and checkout snapshot.
  Evidence is under `agent-execution-lifecycle/archive-checkout/`. The per-agent
  lifecycle gate now owns claims, shutdown drain, Edit and Fork controls and
  checkout holds. Its focused FTS5, race, and registration characterization
  checks passed. The combined check is recorded under [Current position](#current-position).
  Review of `7fa48948` closed cleanly. On that pin, the checkout alias test and
  a temporary in-process test of competing claims, shutdown and hold release
  passed three FTS5 race runs each at one and four CPUs.
  Provider integration closed and the shared startup slot returned to this unit.
  R61 separates LaunchSpec composition and source preflight from generation-bound
  registration. Focused FTS5 loopback race checks and spec checks passed, including
  partial setup, stale exit, deferred registration, Switch rollback and shutdown.
  R62–R64 retain separate mail, task, room, quota and Switch sequences over the
  shared claimed operations. Wake reports attempt and runtime handoff separately.
  Quota discard and task or room cleanup check execution identity before reaping.
  Three shuffled FTS5 race trials passed for checkout refusal, both task origins,
  changed rooms, superseded quota wakes, restart orphans, Switch and rewind.
  Removing either generation fence failed its focused regression.
  The interrupted first Edit fixture now takes the production claim before
  staging its restart candidate. It passed three shuffled FTS5 race runs.
  At `5a3f1a53`, both Go variants, spec checks and the build passed sequentially.
  Evidence is in shared project resources under `agent-execution-lifecycle/registration-wake/`.
  Review of `8171c4e2` through `5a3f1a53` closed EXEC-RETIRE-1 (TS-01.R61,
  TS-06.R35, INV §§4/17/23). The first deferred callback after retirement now
  exercises the retirement guard independently of duplicate registration. Removing
  the guard passed the old test and failed the repaired test. Eight focused checks
  and two FTS5 race runs covering retirement, stale exit and launch recovery passed.
  R56 caller migration is implemented in `4110dc98` (Stop), `b28254ed`
  (resume and launch), `a999e7cd` (Switch) and `5a2014e0` (Edit).
  A private lifecycle owner without a Server reference holds the gate, registrations and
  claimed start, resume, stop, replacement, staged Edit and startup recovery operations.
  Server keeps admission, composition, receipts, quota cancellation and HTTP replies.
  Under R56's dependency test the owner stays in the server package, because Edit, Fork,
  peer Stop and follow-up publication decide under the gate's mutex. An inventory test
  rejects execution starts and stops outside the owner. Selected server tests passed
  shuffled on isolated snapshots of each commit with the FTS5 race detector, and in plain
  SQLite on the last. Seven injected defects were caught. The combined check is recorded
  under [Current position](#current-position). Independent R56 review
  closed cleanly. Fourteen focused server tests passed shuffled with FTS5 and
  the race detector, including journal-pending Stop, stale exit, Switch rollback
  and failure logging, and Edit interruption before and after the decision.
  Signed-in provider and driver [gates](ACCEPTANCE-GATES.md) remain.

- [Conversation and frontend architecture](../ready-changes/conversation-frontend-architecture.md)
  — R188-STEER-1 through -3 closed after independent check `tk_b7962c4b7d6c2e86`.
  Both shells retain the original ID after ambiguous Steer replies. A definite refusal
  preserves the draft and files and renews only its matching ID. The shared examples
  now include multipart refusal replay. The application-services owner compares the
  Go writers with the examples under TS-01.R83. The pinned UI suite (1,959 tests), embed build,
  spec checks and focused Go refusal and promotion checks passed.
  R188 is `14ad4032`; review is `tk_27366729bc560a08`. R189 reviewed at `8e9bce3e`.
  R189-STORAGE-1 and -2 closed in `1e695a44` and `83444d4f` after independent check
  `tk_1dd8039386558a43`. Refused index writes preserve the current draft and its warning on
  remount. A later index save clears the index warning and leaves any byte-write failure visible.
  The final repair passed all 2,017 UI tests, the UI build, spec checks and two Chromium probes.
  Its warning regression failed on `1e695a44`.
  Evidence is under `r189-storage/` in shared project resources. R190 reviewed at `14360114`.
  R190-CONFLICT-1 and -2 closed after independent check `tk_d563e8ebfeee2365`.
  The desktop preserves the reopened transcript and the phone keeps the known-closed
  question read-only across tabs until a bounded read recovers the recorded outcome.
  Regression evidence is under `conversation-frontend-r190/` in shared project resources.
  R191 history and screen extraction reviewed together at `e7e4d8a2` and `dac2542f`.
  R191-GAP-1 was repaired after independent check `tk_1930bbc199315561` identified a
  displaced first anchored window as well as the refresh gap. The phone hides disconnected
  placeholders in both cases. Physical paired-device acceptance remains open.
  R192 desktop routes query, room and notification events through shell handlers.
  Task invalidation precedes run-detail invalidation, and room deletion targets
  room-owned state. The R190 conflict reader and reconnect reconciliation stay
  with the stream owner (`ef14e405`). The phone routes snapshot and live state
  through shell handlers and checks source identity before dispatch, including
  reasoning. The stale-reasoning regression failed against the pre-R192 source.
  Fixture-backed Chromium checks passed for both shells, including durable room
  draft cleanup, phone foreground recovery and pairing revocation. At `dcd525ab`,
  all 2,023 UI tests passed, along with `npm run build`, `make embed` and spec
  checks. Independent review of `ef14e405` and `dcd525ab` closed cleanly.
  All 64 focused tests passed. Reversing task and run invalidation and admitting
  stale reasoning each failed the corresponding regression test in isolation
  from the shared checkout. Evidence is under `conversation-frontend-r192/`
  in shared project resources. R193 used the R144–R145 desktop evidence in
  `b6ef9dda` and the provider integration closure in `d3fbcbdf`. New Agent and
  Switch share terminal target eligibility. Switch checks source restoration
  separately. New Agent and pipeline setup share catalog default lookup and
  backend/model resets while keeping their own draft and payload rules.
  Three focused SQLite FTS5 provider checks and 88 focused UI tests passed.
  Both unexpected-request probes failed as intended. Spec checks and `make embed`
  passed. Chromium passed desktop Launch, saved-driver Resume and Switch
  with refused restoration, plus a phone project smoke check using fixture APIs.
  Captures are under `conversation-frontend-r193/` in shared project resources.
  Independent review at `9c386fa5` found gaps when the catalog disappears.
  All 2,029 tests in 157 files passed with `cd ui && npm test`.
  The focused SQLite FTS5 Antigravity API boundary test passed. The R193 repair
  passed independent verification, and review closed in `ada9525b`. Signed-in
  provider and physical phone gates remain.

These other changes are implemented and reviewed. Each waits on the acceptance named here.
[Ready changes](../ready-changes/README.md) has their status.

| Change | Waits on |
|---|---|
| [Ubuntu LTS](../ready-changes/ubuntu-support.md) | Release owner: [desktop, SSH, signed-in providers](ACCEPTANCE-GATES.md#ubuntu-lts-releases) |
| [Ubuntu on WSL 2](../ready-changes/wsl-support.md) | Release owner: [Windows 11 walkthroughs](ACCEPTANCE-GATES.md#wsl-2) |
| [Antigravity setup](../ready-changes/antigravity-setup.md), [quota](../ready-changes/antigravity-quota.md), [history](../ready-changes/antigravity-history.md), [Follow-ups](../ready-changes/antigravity-follow-ups.md), [chat coordination](../ready-changes/antigravity-chat-coordination.md), [terminal](../ready-changes/antigravity-terminal.md), [configuration](../ready-changes/antigravity-federation.md) | Provider qualification operator: signed-in [receipts](ACCEPTANCE-GATES.md); live routes stay unavailable until then |
| [Native rewind](../ready-changes/native-rewind-edit-and-cursor-fork.md) | Packaged Claude/Codex receipts and the desktop Edit journey, then slice 4 |
| [ACP adapter refresh](../ready-changes/refresh-acp-adapters-and-upstream-delivery.md) | Credentialed FS-09.A57–A59 |
| [Agent questions](../ready-changes/answer-agent-questions.md) | Credentialed provider and paired-device checks |
| [Five-message queue](../ready-changes/five-message-chat-queue.md) | Native paired-device check |
| [Follow-ups and sidecars](../ready-changes/follow-ups-and-contextual-sidecars.md) | Remaining provider and device checks |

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

No pending reviews.

Outstanding acceptance and human decisions are tracked in [ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md) and
[Blocked on human](#blocked-on-human).

The operator removed the standalone website on 2026-12-22. Reconciliation against
the landed review and fix commits confirmed that the ready-change summaries for native
rewind, ACP refresh and agent questions were stale. Their implementation reviews are complete;
remaining acceptance and native-rewind slice 4 work are recorded separately above and in
[ACCEPTANCE-GATES.md](ACCEPTANCE-GATES.md).

## Confirmed investigations

### AGY-IMPORT-13 — [GitHub #13](https://github.com/AsaphNoam/Chuck/issues/13) — **Fix model** none, working as specified

**Confirmed.** In Settings → Backends → Antigravity → Import models, Chuck v0.32.0
on WSL2 Linux amd64 reported signed in but discovery unavailable and added nothing.
The reporter supplied CLI excerpts for installed agy 1.6.5. Plain `agy models` returned
23 tab-separated rows with progress on stderr. Help listed only help flags and
`models --json` exited 1. No Chuck trace was attached.

On Darwin arm64 an isolated v0.32.0 (`8782f11e`) FTS5 replay in
`TestAntigravitySetupRefresh` with a signed-in stand-in and the reported help passed.
The saved-backend refresh returned credentials `ok`, catalog `unavailable` and the
original ETag. Calls ended at `models --help` before either listing command.
This explains the report independently of #11. Live WSL2 was unavailable.

TS-04.R130 explicitly requires advertised JSON for CLI import and preserves manual
entry for text-only providers (FS-09.R92/A60, TS-03.R53, INV §§8/12/20).
`internal/backend/providerexec/antigravity.go` still enforces that rule at `6c83c366`.
The operator confirmed [automatic first-chat import](../specs/features/FS-09-backends.md#antigravity-model-import)
and manual Settings refresh as a new feature. TS-03.R100 and TS-04.R150–R151
cover the planned change. The investigation is closed.

### UPDATE-QUOTA-1 — [GitHub #12](https://github.com/AsaphNoam/Chuck/issues/12) — closed

The updater and installer now explain exhausted GitHub API quota and when to retry
(FS-10.R7/R14/R30, TS-06.R19/R35/R40, INV §§8/10/17/22). Unrelated denials retain
their HTTP status and give retry guidance. The installer also offers `--version`.
Independent Astra 6.3 Medium check `tk_1747abfb7e849b67` passed. All ten regression
cases failed before the repair. Focused FTS5 checks covered the two entry points,
explicit-version selection, tag validation and missing assets. Both full Go variants,
spec checks and `make build` passed on isolated `86b3beb0` plus the quota repair and
its committed embed. The pin and logs are under `issue12/` in shared resources.
Verification used injected responses on Darwin arm64. WSL2 and live GitHub were unavailable
for this check.

### CODEX-ASYNC-1 — Question not shown in Misc (2026-12-25) — **Fix model** none, working as specified

**Confirmed.** The operator annotated event 3 of Codex chat `a_95e15b` (gpt-6.1-sol)
after a four-choice question about role preferences produced “Question not shown”
and “This agent asked for input Chuck cannot display.” The local Mac dashboard reported
v0.30.0 via health. The installed CLI was v0.31.0.

The Codex rollout recorded `request_user_input_async` at 13:58:53.617 UTC.
At 13:58:53.633 the dashboard logged `unsupported_async_delivery` for that agent and
transcript sequence 42 recorded the notice. Web search continued at sequence 43.
`internal/runtime/question.go` rejects async delivery before checking fields.
TS-04.R119 requires error `-32602` with no pending card because a decline or cancel
can steer the running turn. FS-03.R124–R126 still cover blocking questions.

No repair pending. The guard introduced in `0d1823be` is unchanged since v0.30.0.
At `3c3f231f`, runtime tests TestAsyncQuestionRefusedWithError and
TestQuestionMetadataOtherThanAsyncIsIgnored passed. Supporting answers while work
continues would require a separate product decision.

### AGY-HELP-1 — Antigravity help on stderr — closed (2026-12-25) — **Fix model:** trivial/easy — cheapest advertised capable model.

[Issue #11](https://github.com/AsaphNoam/Chuck/issues/11) reproduced in saved-backend
refresh and terminal login. Both regressions failed before repair and passed after.
Successful bounded help now accepts listings on either stream. Model JSON stays
stdout-only. FS-09.R92/A60, TS-04.R130, INV §§8, 12, 17. Build and spec checks
passed. Both Go variants reproduced SETUP-CLOSURE-RUNTIME-1 below. Provider
qualification still owes live WSL 2 verification with agy 1.6.4, including whether
it advertises a compatible structured catalog.

### CI-RETRIES-1 — repeated release attempts — closed (2026-12-25) — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

A release job that never got a hosted runner had no log, so its cause was visible only in check
annotations. The release run now names and links each failed job with its reason (TS-06.R44,
INV §17). `node scripts/release-diagnostics.mjs <run-id> [attempt]` gives the same report. It was
verified against the three unacquired Mac jobs in run 51659001273 and the gate failure in run
51638905730. The independent fix check found no defects. The hosted `diagnose` job first runs
when a release run next fails. The earlier CI test races from this investigation were already repaired
in `5c0f2c70`, `111d17a0`, `181256b1`, `4ccae237` and `a0d8e918`.

### ATTACH-WAKE-1 — false unconfirmed-send warning from a tab open across an upgrade (2026-12-24)

**Confirmed cause; no open defect on `6c43bc24`** (FS-03.R35/R83/A64, TS-03.R62/R99, INV §§11/19/22).
On 2026-12-22 an image Send to a stopped desktop agent showed “Delivery could not be confirmed.
The draft remains available to retry.” although it was delivered. The tab was still running
v0.29.0 against a v0.30.0 server.

- **Cause.** The v0.29.0 server answered an image wake with `attachment_delivery: submitted`, and
  its client accepted only submitted, held or queued. Since `a11bfd22`, first released in v0.30.0,
  the server answers at the claim (TS-03.R99) and the matching client accepts `claimed` and
  `writing`. The older client reads `claimed` as unconfirmed.
- **Incident attribution.** `dashboard.log` shows the last page load before the Send at 10:10,
  with v0.29.0's `main-C9bIZAVJ.js`. Chuck restarted at 11:33 and the Send returned 202 at
  11:36:41. The v0.30.0 script `main-CWQQrxBY.js` was first served at 11:37:29. From December 19
  until the Send, no other main script was served. The original response body was not captured,
  but it is no longer needed: `submitted` was recorded only at 11:37:46.
- **Reproduction.** Five disposable fake-ACP wakes per version answered `submitted` on v0.29.0 and
  `claimed` on v0.30.0 and `6c43bc24`. Given the captured `6c43bc24` reply, v0.29.0's delivery hook
  shows the exact warning and Retry on desktop and phone; v0.30.0's and the current hook clear the
  draft without a warning. Retry reuses the request ID, which the server replays without a second
  delivery, and then clears the warning.
- **Quota and delivery repairs.** They did not cause or fix this. The current hook also accepts an
  image Send held as `quota_pending`. A v0.30.0 tab left open across the next upgrade would show
  “Check the conversation for the recovered message” for that reply, without a usable Retry.
- **Requirement gap.** No requirement covers a tab left open across an upgrade. It is recorded in
  [ideas](../ideas.md) as “Tabs left open across an upgrade”. Reloading the tab avoids the problem.

Focused Go attachment, wake and quota replay tests, 120 focused UI tests and `make check-specs`
passed on `6c43bc24`. The hook runs used jsdom with a stubbed `fetch`; no browser or live provider
was used. The existing Composer test “clears the admitted draft and waits for canonical visibility”
covers the current client. Harness, replies and the log timeline are in shared resources
`attachment-wake-investigation/reassess-6c43bc24/`.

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

**Closed** with its [replay finding](#quota-progress-review) on 2026-12-24.
At implementation, all 1,782 UI tests, the production UI build, embedded
build, spec checks and untagged Go suite passed with the installed runtime
override unset for Go. All FTS5 packages passed except an unrelated credential
probe fixture, since repaired (CODEX-PROBE-TIMING-1). Chromium with a fake provider verified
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
tests passed afterward.

Both review findings of `26884d98` and the timing-test gap are closed (INV §§1/8/17/19).
`ui/src/lib/queuedNotice.ts` owns each desktop notice by agent and request from acceptance,
so leaving the chat keeps it. Matching delivery, including for a closed chat, or a complete
queue read settles it. The independent Codex `gpt-6.3-astra` Medium check
(`tk_a755757aedb46b5e`) passed navigation and the 299/300 ms cases and found that
attachment cleanup delayed tracking. That was repaired afterward; undoing it fails both
new cases. All 1,791 UI tests, spec checks and the embedded build passed. No live browser
was used.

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

### FACTORY-031 — Mac session loss investigation and closed task admission fix (2026-12-25)

**Confirmed** on macOS 15.7.7, 16 GB, times local (+02). During the post-v0.31 factory,
Spotlight logged low disk at 17:52:45 and AssetCache urgent need at 17:54:27.
Project resources `factory-post031-plan.md` records <200 MiB free and 705 MiB on
separate readings. Go compile writes failed with ENOSPC in `phone-paging-fix/loopback-enospc.log`
and `cancel-check-cli-1/infrastructure/*-enospc.log`. Bluetoothd reported **critical**
memory pressure at 17:56:45. Both resource problems were real. The later 11 GiB free
reading preceded the 18:46 cache cleanup. The watchdog swap-in/out counts are cumulative.

**Confirmed** WindowServer main thread hang (18:00:31 watchdog spin, 127 s without
check-in). launchd recorded WATCHDOG exit at 18:01:38 and respawn at 18:01:41.
Boot remained Nov 29 (`kern.boottime`). **Probable** desktop session loss explains
the apparent Mac crash. **Confirmed** dashboard restart. After a 17:56:22 log gap,
Chuck reconciled 20 exited rows at 18:11:24 and listened at 18:11:28. All 20 PIDs
appear as node in the WindowServer 18:01:38 IPS snapshot. PID matches alone cannot
prove generation, activity or task ownership. No matching Chuck crash report, panic
or orderly shutdown found. Installed CLI v0.31.0, prior server build unverified.

**Confirmed** the supervisor changed `task_concurrency` 7 → 4 → 6 **after** restart (factory plan,
supervisor transcript and dashboard config PUTs at 18:14:59 and 18:20:57). Fifteen
distinct agents started sessions between restart and the reduction. Eleven transcripts
(supervisor plus ten workers) show activity spanning 18:15:00 without intervening
turn ends. This supports the headcount. It does not establish eleven charged claims
or a new over-budget admission. The operator reports that they did not change the
setting and understood it to have been four for a while. The recorded post-restart
changes were attributed to the supervising agent.

FS-04.R43, FS-16.R4/R7/R17/R21 and TS-10.R15/R17/R19/R29/R30 match bounded checks.
`internal/state/tasks.go` counts install-wide created and task-woken claims through
pending cleanup. Lowering stops nothing. Borrowing an existing runtime, human launch
or resume, ordinary non-task mail wake and native build children consume no slot.
Mail continuing a waiting assignment goes through task admission. Startup never
adopts old processes. It interrupts ordinary running or ambiguous borrowed work,
reaps and retries eligible owned starts, finishes releases and recounts surviving
claims before dispatch. A total agent ceiling is outside this setting's contract.
Post-release `2316e4fc` drains starts on shutdown, without changing this budget.
At `79d78cd6` 12 focused state/server tests passed (shared warm cache, serial,
including mixed claims at two, manual launch and borrowing at one, lowering,
mail, quota and recovery). No stress reproduction or live setting changes.

**Undetermined** which pressure caused the hang, workload attribution, Chuck exit
reason and exact historical claim mix. No demonstrated over-admission in this incident.
The only dashboard session start observed between the two PUTs was a resume of
`a_ceaae2` at 18:15:05. Its task ended at 18:13:35. The messages table shows
wake-enabled mail at 18:14:58 and its transcript shows mail delivery at 18:15:06.
This fits ordinary mail wake. No surviving task row shows a start in that interval.

**Task admission finding closed in `20eecf17`** (FS-16.R21, TS-10.R17, INV §§5/17).
The ordinary dispatcher could admit a fifth charged task after the limit fell
from seven to four, or after a read failure restored the startup budget.
Charged reservations now share the settings publication lock, and a config
read failure defers charged work. Quota admission reuses its validated settings
snapshot under the same lock. Before the repair, both regression cases moved
the fifth task to running after the settings PUT lowered the limit. The repair
keeps the task ready at its original revision until capacity returns.
Two shuffled focused FTS5 race runs passed. Both sequential Go variants, spec
checks and the build passed on `99bf028c` plus the repair. Both admission
regressions also passed on `dd605a0a` plus the repair. Independent check
`tk_f156a1fff50b03f9` verified the lock through the SQL commit, passed five
focused tests including quota check and resume, and reproduced both failures
with the parent dispatcher in a temporary overlay. The incident link remains
undetermined.

On recurrence the operator should preserve aligned disk, swap, pressure and process
samples, dashboard exit status and admission-time budget, claim, generation and
release records to distinguish resource causes and test any excess admission.

## Investigations awaiting evidence

### LIFECYCLE-FIXTURE-RACES-1 — pipeline Continue timeout (2026-12-26) — **Fix model:** trivial/easy — cheapest advertised capable model.

`TestPipelineControlLaunchOutlivesItsRequest/continue` timed out once waiting 10 seconds for
the first owner on `5a2014e0`, in a plain SQLite build with 18 test processes running.
The two other fixture races in this unit closed in `157f452a`.

- **Confirmed for the incident.** The task was claimed within the second the run was created.
  It was still `starting` with its runtime claim created, zero start attempts and no attention
  reason when the wait expired. Dispatch was not the delay.
- **Confirmed by probe.** Delaying the fake peer by 11 seconds produces the same timeout and task
  state. The first launch execs a new private copy of the peer, and later launches reuse it.
  Median first exec of a new copy rose from 243 ms alone to 1,053 ms with eight at once
  (slowest 2,745 ms, seen alone). A second exec of the same copy took 6–7 ms. Warming the copy
  first cut the wait for the first owner from about 350 ms to 220–245 ms.
- **Probable cause.** Slow peer startup under load outlasted the fixture's 10-second wait. The
  product allows 30 seconds per startup call (TS-04.R22), so this wait is stricter than the contract.
  No evidence points to a product defect or the R56 migration. Both sides passed 96 loaded runs.
- **Undetermined.** Natural load never reproduced the timeout. The full failing log was
  overwritten by a rerun, and only excerpts remain. The file named `d-plain` in the R56 evidence is
  the later passing run. Nothing recorded whether the peer had started, so a stalled handshake
  is not excluded.

**Worth fixing**, test only: `gateAdapter` and `waitStage` in
`internal/server/dispatch_lifetime_test.go` (FS-16.R25, TS-10.R17, TS-06.R48). A loaded machine can
fail this test without a defect. Exec the copied peer once before the timed wait, and print on
timeout whether the gate started and the peer answered `initialize`. If it recurs, that output
separates slow exec from a stalled handshake. Keep the 10-second wait after the control request.
Probe evidence is in project resources under `agent-execution-lifecycle/continue-timeout/`.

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

## Application services and server composition design review

Closed at `15a67818` on 2026-12-25 with no design findings. The
[implementation owner](../ready-changes/application-services-and-server-composition.md)
can start with ordering and route characterization. TS-01.R75–R84 preserve the
separate remote allowlist, task cancellation contexts, synchronous room settlement
and durable recovery owners. In particular, `recoverThinkTanks` synchronizes phases
before pipeline startup, while the live room loop accepts outputs without waiting
for dispatched workers.

Keep room progression behind the guarded execution trial and submission behind
TS-08.R188 examples and stable admission. Recheck TURN-TRIAL-1 and TURN-TRIAL-2
before touching the affected paths. Those runtime findings remain separate.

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

## Provider architecture and outcome interpretation design review

Independent review of the [waiting change](../ready-changes/provider-architecture-and-outcome-interpretation.md)
at `15a67818` against `76663fd6` closes with no design findings. TS-04.R139–R145
are planned. R140 matches the existing callers. An older quota result cannot displace
a newer non-quota update with the same ID in chat, but can in checks and sidecars.
Only the sidecar accepts RPC quota over retained non-quota evidence. Keep settlement
with TS-01.R42 and cleanup with the existing operation owners.

Ten focused runtime tests passed for pinned schemas and negotiation, AIR, cancellation,
turn outcomes, resets and exact-session cleanup. The provider owner can begin characterization
and add the newer error case beside the warning fixture. Coordinate startup with the
TS-01.R57–R58 opener and desktop eligibility with TS-08.R193. Live gates remain separate.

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
or excerpt-only execution. The [review unit](../archive/state/HANDOFF-through-2026-12-25.md#generate-follow-ups-in-isolated-antigravity-sessions)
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

The [fixture-backed implementation](../archive/state/HANDOFF-through-2026-12-25.md#support-antigravity-chat-controls-and-coordinated-work)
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

Cancelled by operator decision. No redistribution authorization or production qualification
is outstanding. The stable release writer and installed Antigravity work remain in scope
under their own requirements.

## Agent execution and lifecycle design review

Closed the [design](../ready-changes/agent-execution-and-lifecycle.md) at `15a67818`
on 2026-12-25 with no design findings. TS-01.R56–R64 preserve the separate publication
points and recovery owners. In particular, a changed room can leave a resumed agent idle,
failed mail activation uses claimed Stop, and invalidated Antigravity quota admission
unlocks policy before discarding its own start. Keep those outcomes distinct in the trial.

The implementation owner can begin TS-06.R48 fixture isolation and characterize New,
Load and Fork. Recheck TURN-TRIAL-1 and TURN-TRIAL-2 before touching shared runtime
paths. Transport-loss policy remains a separate draft. All seven server tests named
in the change passed against `76663fd6`. Live provider and driver gates remain open.

## Conversation and frontend architecture — design verification

Independent review of the [waiting change](../ready-changes/conversation-frontend-architecture.md)
at `15a67818` against `76663fd6` is complete. No blocking design findings. TS-08.R188–R193
are marked planned. The Go receipt writer and UI client distinguish quota ownership from
ordinary uncertainty. Both composers already use the drop queue. QuestionCard currently
reads the desktop store even on phone, while AgentScreen owns bounded history and conflict
refresh. The proposed separation preserves those distinct read policies and keeps stream
recovery local. The frontend owner can start R188's shared examples. Retain R190 before
R191 and TS-04.R144–R145 before R193. The existing attachment loss below needs separate
repair and a regression check when migrating R189.

## TURN-TRIAL repair

**TURN-TRIAL-1** closed at `6fcb935e` (TS-01.R39/R45, FS-09.R83, INV §§4–5/15/17/23).
Stop preserves a claimed completion with final `done`, one live and retained
boundary and the same control outcome. Exit during a reservation-only idle Steer
emits no turn boundary. The independent check found a missed quota refresh when Stop
published first. The follow-up refreshes through a surviving session in the same
scope. The added assertion fails without the follow-up and passes under the race
detector with it.

**TURN-TRIAL-2** closed at `802f5293` (TS-01.R54, INV §§5/17–19). The independent
check confirmed the exact queued Send reached the provider once across runtime
restart after the Steer receipt write failed.

`make check-specs`, `make build` and focused runtime checks passed in isolation.
Both full runs on the initial repair exposed a test fixture that ended the same
turn twice. The test now holds the real terminal observation open and passes
under race and FTS5. Both full runs also reproduced `TestCancelEscalatesToSIGINT`
(SETUP-CLOSURE-RUNTIME-1). The plain run reported a bootstrap installer timeout.
Both server suites ran out of disk space building fake ACP fixtures for Antigravity
configuration tests and reached the ten-minute package timeout during
`TestAntigravityFollowUpRouteAdmission`. The
[server verification repair](#server-receipt-and-fork-verification-repair)
records the later pinned results. Evidence, including `full-plain.log` and `full-fts5.log`, is in
project resources
`turn-trial-verification/` and `architecture-384c4ffe/E-trial/`. The shared runtime
edit window is released to execution and provider integration.

## Cancel before prompt submission repair (`136cf28d`)

`bf254c82` repairs CANCEL-FALLBACK-1 and CANCEL-ESCALATION-1 (also
SETUP-CLOSURE-RUNTIME-1). Cancel releases the exact unwritten Steer receipt
for recovery. A different queue request receives its own turn. The escalation
fixture now waits for the peer to receive its prompt before cancelling.
(FS-03.R9/R56/A38, TS-01.R45/R54, TS-06.R35, INV §§5/17/19).

The independent check `tk_4d27588323f841f1` verified HTTP acceptance and restart
recovery. With the repair reverted, the regressions caught missing direct and
promoted Steer recovery, a lost queue successor and premature delivery on early
acknowledgement. Five focused race runs, the focused HTTP fallback and quota
replay tests, spec checks, the build, and both runtime package runs passed.

Both broad runs reached the server package's ten-minute timeout. The plain run
was in quota replay after 1 second of that subtest. FTS5 was entering the
rolled-back Switch logging case. The
[server verification repair](#server-receipt-and-fork-verification-repair)
records the later pinned results. Logs are in project
resources `cancel-before-submit/`. Execution has the shared runtime edit window.

## Server receipt and Fork verification repair

SENT-CHECK-SERVER-1 closed at `e09cc899` and `f48c3f18`
(TS-06.R5/R35, TS-09.R69, TS-01.R54, TS-04.R132, INV §§17/19).
The receipt tests check settlement after turn release and retain their wire
assertions. The Fork fixture publishes mode atomically, waits for explicit
release and proves the lost-reply child belongs to the recorded attempt.
The independent check passed. Delaying provider evidence reproduced the
sibling's early receipt read. The repaired sibling passed three delayed runs
per Go variant, and all four tests passed with the ordinary peer in both variants.

On tracked pin `a20ef932`, both full runs completed sequentially with
`-count=1 -timeout=16m`, `GOFLAGS=-p=1`, the shared Go cache and loopback.
The server runs finished in 338.437s plain and 348.989s FTS5, leaving
621.563s and 611.011s of the 16-minute budget. All four SENT tests passed on
that pin, which preceded the sibling repair. Both full runs exited 1 with
the provider inventory and Switch failures tracked under
PROVIDER-PROMPT-INVENTORY-1 and CANCEL-CHECK-CLI-1. Spec checks and the
build passed. Exact source, environment, logs and sibling probe evidence
are in `sent-check-server-1/final-verification.md` in project resources.

## CANCEL-CHECK-CLI-1 repair

Closed with `e50e7662`, `2316e4fc` and `c8a91601`
(FS-01.R13/R26, FS-22.A7, TS-01.R64, TS-04.R21, TS-06.R34/R35,
TS-10.R17/R64, INV §§4/6/17/18).
The CLI fixture pins a synthetic personal Codex profile and captures
launch and shutdown diagnostics. An admitted launch retains access to the
store until its task reservation and provisional identity settle during
shutdown. Switch cancellation before teardown preserves the source.
After teardown begins, cutover or recovery survives a client disconnect
and successor and rollback startup remain tied to server shutdown.

The independent check and its blocked-publication replay, focused race
checks and Switch context overlays are in `cancel-check-cli-1/repair-verification.md`
in project resources. The original `a20ef932` failed receipts remain under
`sent-check-server-1/`. On tracked pin `a093bcc7`, spec checks, both full Go
variants and the build passed. Plain and SQLite FTS5 ran sequentially with
`GOFLAGS=-p=1` and `-count=1 -timeout=16m`. Server elapsed 332.909s and
335.657s, respectively. The CLI journey and both sides of the Switch
cancellation boundary passed in each variant. Exact source, environment,
exits and logs are in `cancel-check-cli-1/completion-verification.md`
in project resources.

## ASYNC-TURN-1 design repair

Closed the finding from the review of `3391bd2c` after independent check
`tk_9c95698a7408f1b3` passed on the design in `83b21fcc`
(FS-03.R142/A111, TS-04.R146, INV §§4/5/19/23). The live generation owns answer
dispatch through peer settlement. If drain is uncertain, the durable reuse fence
survives restart until verified retirement. An uncertain answer cannot replay.
Spec checks and both pinned 2.13.0 stub-peer contracts passed. The bundled queue
probe delivered to B when the modeled host admitted B early and returned
`promptRequired` when admission waited. Evidence is under `async-turn-1/` in
project resources. The [ready change](../ready-changes/asynchronous-codex-questions.md)
retains host integration, live Codex and paired-phone verification for implementation.

## Review findings

### ARCH-POST032 — combined v0.33.0 candidate at `a777b3e7` — **Fix model:** difficult — Codex Sol 6.1/6.2 or Claude Opus 5.5.

One repair unit. Keep the [original receipt](../archive/reviews/architecture/v0.32.0-next.json)
and append verified fixes there. Reproduction tests and logs are in project resources
under `architecture-a777b3e7/`. These are combined-system findings, including inherited
failures. The Android exception remains separate.

- **Must fix** **ARCH-POST032-1** — A stopped task can keep its slot until restart.
  `internal/tasks/dispatch.go:444` logs a failed interruption and drops the exit.
  Abort the running → interrupted update during HTTP Stop, then restore writes.
  Stop returned 200 twice in separate runs. After three cleanup, wait, recovery and
  dispatch passes each task was still running with a created claim and no free slot
  at budget one. Startup retry never receives this live exit. Retain the exact
  failed exit for bounded reconciliation, preserving quota holds, replacement safety,
  pipeline stop cause and waiter publication (FS-16.R16, TS-01.R77/R88, INV §§18/23).
- **Must fix** **ARCH-POST032-2** — Replaying an agent command against another room
  can deliver twice. `internal/state/think_tank_commands.go:199–228` and
  `think_tank_annotation_commands.go:22–24` narrow the caller/operation key by
  room. With two live rooms and the same caller and request ID per tool, changing
  only room ID published two messages, launched and mailed two recipients and
  ended both rooms at revision 5. Check ownership across retained rooms atomically
  in both receipt paths, including concurrent claims. Expect `room_command_conflict`
  with retry class `never` before the second effect. Preserve exact replay and
  deletion rules (TS-14.R36/R39, FS-17.R23, INV §§5/15/19).
- **Must fix** **ARCH-POST032-3** — A confirmed annotation recipient can lose its
  delivery worker. In `internal/server/think_tank_agent_annotations.go:33–38,78–90,126–141`,
  refuse writes clearing `active` during delivery and deferred release. The tool
  reported inactive and delivery pending. After writes recovered, three room passes
  and exact retries still reported active, confirmed and no input. This also bars
  deletion. Reconcile failed releases against live ownership without relaunching
  or stealing a later retry. Verify one delivery to the original target and truthful
  status through release failure (TS-14.R39, INV §§8/18/23).
- **Must fix** **ARCH-POST032-4** — Four paused rooms can starve the next room and
  keep SQLite busy. `internal/state/think_tanks.go:1227` lists all active IDs from
  the oldest. `internal/rooms/rooms.go:54–105` restarts there whenever overflow
  sets missed and a worker releases. With one kick, four paused rooms and a fifth
  missing a speaker, 3,896 owner passes in 500 ms never held the fifth. Three paused
  rooms took one pass. The real server loop also missed the hold. Bound and rotate
  the scan, preserve genuine missed work and quiesce after idle passes. Test later
  ready work, held rooms and concurrent releases (FS-21.R37, TS-01.R76/R87, INV §§16/18).
- **Must fix** **ARCH-POST032-5** — Installed status failures and help can mark a
  provider ready. In `internal/backend/credcheck/{native,claude,codex}.go`, Codex
  “Failed to determine whether you are logged in” (exit 1), help mentioning “logged
  in” (exit 0) and Claude loggedIn true (exit 2) all produced ok. FirstChatSetup
  can preselect that result. Codex “unknown command 'status'” without a key became
  no_api_key on desktop and cli_incompatible in CLI. Require successful affirmative
  evidence, preserve signed-out results and independent key fallback, and carry
  proven incompatibility through Refresh (TS-04.R15/R148, FS-09.R104, INV §§12/20).
- **Must fix** **ARCH-POST032-6** — `internal/backend/credcheck/native.go:71`
  collects unrestricted stdout and stderr with CombinedOutput on every native
  status probe. A fake installed CLI supplied 4 MiB and the probe retained all of
  it. The timeout leaves memory unbounded. Limit capture at the writer, drain or
  terminate safely and classify overflow as unknown even with a positive prefix
  (INV §16, TS-04.R15).
- **Must fix** **ARCH-POST032-7** — `internal/cli/auth.go:126–128` discards an
  explicit model when no backend matches. With a Codex-only catalog, `chuck auth
  claude --model work-only` ran ambient Claude auth login and reported success.
  Refuse invalid selectors before any spawn for login and check. Preserve ambient
  setup without selectors (FS-10.R21, TS-04.R71, INV §24).
- **Worth fixing** **ARCH-POST032-8** — `docs/wsl.md:120–132` sends existing WSL
  users straight to update. The predecessor rejects the provider-free archive.
  Put the one-time installer instruction before the normal commands and correct
  the selectable-bundle claim in `scripts/release/install.sh:6–9`. Check the guide
  from both sides of the layout transition (FS-10.R34/R41, INV §10).

### MOBILE-QUESTION-ANSWER-1 — [Mobile answered question investigation](../archive/reviews/mobile-question-answer-investigation-2026-12-29.md) — closed — **Fix model:** trivial/easy — cheapest advertised capable model.

The shared resolved card bounds the title column and wraps long text in both columns
(FS-03.R126/R129, FS-20.R63, TS-08.R183/R190, INV §§13/17). The Chromium regression
failed with a 0px answer at 360px before the repair. It passed at 360/390/430px
and in a narrow desktop pane, checking multiple fields, long text and masked values.
Evidence and a 390px screenshot are in project resources under `mobile-question-answer-1/`.

<a id="usability-20261229"></a>

### USABILITY-20261229 — [Broad usability review](../archive/reviews/usability-review-run-2026-12-29.md) — closed — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

`0212610f` repaired EDIT-VIEW-1, DASH-PANE-1, CONTEXT-RECEIPT-1 and
PIPELINE-CANCEL-STATUS-1. The independent fix check passed. Chromium verified Edit
and cross-row composer focus at laptop heights and both queued and active pipeline
cancellation through reload. Both SQLite variants of `make test` and `make build`
passed on isolated `32541875` with the matching shared embed. The UI suite passed
2,062 tests and the final focused rerun passed 105. Screenshots and logs are in
project resources under `usability-20261229-fix/`.

### AGY-IMPORT — [Antigravity model import](../ready-changes/antigravity-model-import.md) `4d28529b` — closed — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

AGY-IMPORT-1 and -2 reject recognizable header and progress rows and retain JSON
selection across wrapped descriptions and aligned long options. The saved-route
tests assert unchanged ETags, exact listing arguments and refusal after JSON
failure (FS-09.R107–R108/A74, TS-04.R150, INV §§12/17/20/24).
AGY-IMPORT-3 waits for saved choices before directing selection. After a confirmed
save and failed read, the setup shows the saved count and offers a catalog-only
reload with existing choices still launchable (FS-09.R108/A73, TS-03.R100,
TS-08.R165, INV §§1/8/17). The independent fix check reproduced the original
failures, found the aligned-option and overlapping-read cases, and verified the
final focused regressions and adjacent Settings reconciliation. Full closure
passed on `c5a6fae5`. Logs and screenshots are in project resources under
`antigravity-model-import/fix/` and `antigravity-model-import/independent-fix-check/`.
Signed-in Mac, WSL2 and pre-session ACP acceptance remain open.

### FOLDER-TABS — desktop file-viewer folder tabs `823efd99` — closed — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

FOLDER-TABS-1 and FOLDER-TABS-2 are repaired (FS-03.R146/A115, TS-08.R198, INV §§13, 17).
Pointer and keyboard moves focus and reveal the moved tab by ID with the selection and
address preserved. List-width changes reveal the selected file, prioritizing the moved
tab while it has focus. Wheel scrolling preserves the user's chosen position.

Independent Sol 6.2 check passed. The added Chromium checks failed before repair and
the overflow journey passed all 124 checks across four appearances at 1024 and 1440 px.
The room journey passed 9 checks and the emulated 360 px phone passed 24. The broader
desktop journey passed the move checks and reproduced the same four duplicate-read
assertion failures on the repair and on `6d092303` with development StrictMode enabled.
Logs and screenshots are in project resources under `folder-tabs-fix/`.

### FILE-LIMITS — large source views (`ed054ef6`, 2026-12-29) — closed — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Dense source opens in navigable ranges of at most 200,000 lines. Citations open their
range, the tail is reachable from Last, and Reload restores the source position.
Grouped annotations use the selected characters to derive the inclusive line range.
Copy keeps the selected newline; selections spanning UI notices and source do not
produce a file draft (FS-03.R52/R65/R144/A46/A113, TS-08.R131, INV §§8/13/16/17).

Independent Astra 6.3 Medium check `tk_8b98e64ea6aca0b8` verified the 2,100,000-line
citation, manual tail navigation, Reload, and selection within and across groups in
Chromium at desktop and phone widths. Both original regressions failed before repair.
Removing the CSV notice containment guard also failed its new regression.
All 47 focused viewer tests passed. The isolated `cf99d232` UI with FILE-LIMITS applied
passed all 2,049 tests and the production build. Spec checks and whitespace checks passed.
Shared resources `file-limits-fix/` hold the browser probe, screenshots, logs and UI inputs.
Installed CLIs owns the shared embed.

### ARCH-POST031 — combined architecture through `99d93c93` — closed — **Fix model:** difficult — Codex Sol 6.1/6.2 or Claude Opus 5.5.

ARCH-POST031-1 through -6 closed in `fc340137` and `9b877853` (TS-01.R49/R80–R82,
TS-10.R15, TS-16.R7, INV §§5/7/15–18/23). [Receipt](../archive/reviews/architecture/v0.31.0-next.json).
Independent check `tk_9f2f25319dfbae7c` on the first commit saw all six guards fail under
mutation. It found unbounded retained settlements, pages stopped by a NULL id, a wake from
an older version released beside its live process, and a failed agent read held as archived.
The second commit repairs these. Each new regression failed with its guard removed. The fixer
verified that commit.

**Disputed.** The check asked that a deferral the store refused spend no attempt after a
restart. Nothing durable separates it from an interrupted start, and FS-16.R17 returns
every interrupted start within its attempt limit. The reproduced sequence now stays
`starting` with no attempt spent while the other process lives.

### Application services R82 Revisit selection admission (`4f7dd76a`) — closed — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Independent check `tk_45f0f551bd215e17` closed R82-RESERVE-1 and R82-CLIP-1
on repair `1ee691c3` (FS-23.R5, TS-01.R82, TS-16.R10–R11, INV §§5/15/16/17/23).
Concurrent admissions reserved distinct New-agent IDs under a forced collision.
Replay kept the reserved ID, and the shared allocator skipped both reservations.
At the delivery limit, HTTP returned an editable refusal with no receipt when the
markers could not fit. The admitted case kept all ten markers and intact instructions.
Both repair regressions failed on parent `4659c9cb`. Focused ordinary and FTS5 race
checks and spec checks passed. The independent FTS5 race checks passed three times.
Evidence is in project resources under `r82-selection-fix/`. The combined check is
recorded under [Current position](#current-position).

### Application services R81 guarded runtime cleanup (`64397a09`) — closed — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Independent check `tk_733d2b97b97df9d1` passed `de401295` and closed
R81-CLEANUP-1–4 (FS-16.R4/R34, TS-10.R19/R28/R29/R35/R48, INV §§5/15/17/18/23).
All four regressions failed on the old code. The repair rechecks the turn-end
identity and unsafe retry eligibility under task-start serialization. Deferred
borrowed reports and watched yields retain their claims until turn end, verified
quiescence or verified exit. Busy lifecycle claims preserve the failure streak.
Focused plain SQLite and FTS5 race checks passed twice shuffled, including
restart and pipeline repair.

### Application services R80 post-admission refusal (`1d3d1a73`) — closed — **Fix model:** difficult — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Independent check `tk_09809b43cac1990b` on `78aeef2c` closed R80-REFUSAL-1
on repair `646e36d0` (FS-01.R44, TS-01.R80, TS-10.R43, INV §§5/17/18/23).
All three recovery regressions failed with the pre-fix overlay. The repair
retries only the refused admission's hold, preserves its reason, and fences
replacement and progress. The independent check covered the live refusal
boundary and adjacent recovery. Removing the identity check failed the
replacement regression. Focused plain SQLite and FTS5 race checks passed.

Combined verification at isolated `b0e13cd6` covers all Go checkpoints
after `86a5ec4d`, including the R84 workspace repair, R78 attachment and
tracked reads, and R81 ready admission. The embed matched the last verified
manifest. Spec checks, `make build`, and the full FTS5 suite with canonical
`TMPDIR` passed. Untagged verification found the two alias failures below.
With canonical `TMPDIR`, untagged verification reached the separate R82
follow-up fixture failure recorded below. The receipt and logs are in
project resources under `r80-refusal/combined-b0e13cd6/`. The integration slot is released.

### Application services R84 provider cwd under aliases (`b0e13cd6`) — closed — **Fix model:** difficult — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Independent check `tk_dfca1b234d134d2f` passed on `88d9a3f4` and closed
R84-CWD-WIRE-1 (FS-05.R43/A26, TS-12.R4/R14, TS-01.R60, INV §§6/12/17/23).
ACP New, Fork and Load send the frozen cwd spelling. Process startup and
durable publication retain the admitted checkout identity. The explicit
symlink wire regression and failed-reindex Resume passed on the repair and
failed on the parent overlay. Focused plain SQLite and FTS5 checks passed,
including checkout exclusion after restart. Combined Go verification passed
on `448589ed` with the default macOS temporary path.

### Application services R82 retrieval revocation fixture (`b0e13cd6`) — closed — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Independent check `tk_cfe41b77e38ed47d` passed on `448589ed` and closed
R82-REVOKE-BARRIER-1 (TS-15.R9, TS-16.R8, TS-06.R35, INV §§4/17/23).
The repaired fixture observes the provider's formulation prompt before Resolve
and checks that the revoked token cannot connect or read during held disposal.
The delayed-start control reproduced the original timeout and passed three runs
after the repair. A late-revocation control failed the repaired fixture as expected.
Focused plain SQLite and FTS5 race checks passed. The original integration evidence
is under `r80-refusal/combined-b0e13cd6/` in project resources.

### Application services R84 workspace operations (`01be35a2`) — closed — **Fix model:** difficult — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Independent check `tk_dbc9f7e83a84d85e` passed on `3d33db9b` and closed
R84-IDENTITY-1, R84-ROLLBACK-1 and R84-PLAN-1 (TS-01.R60/R84, TS-12.R7/R12–R15,
INV §§5/7/9/15/17/23). The repair carries directory identity through start
and durable publication, preserves ambiguous or modified checkout artifacts,
uses an expected-commit check for branch deletion, and surfaces project
ownership read failures in Preview and Start. All five server regressions
failed on `01be35a2`. Focused shuffled FTS5 race and untagged checks passed
on the repair. The shared coordinator owns the broad Go runs.

### Application services R80 continuation settlement (`f630c526`) — closed — **Fix model:** difficult — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Independent check `tk_4d449488c3d3f47a` closed R80-SUCCESS-1, R80-PROGRESS-1
and R80-BATCH-1 on repair `ac4afde6` (TS-01.R80, TS-02.R45, TS-10.R42–R44,
FS-01.R44–R45/A27, INV §§7/15–19/23). All three regressions failed on
`c2a963aa`. The repair commits success and its notice key together, recovers
legacy success-only receipts, preserves outstanding notices through holds and
episode replacement, and advances a bounded cursor past unavailable writers.
The [ownership inventory](../ready-changes/application-services-and-server-composition.md#r80-continuation-receipt-ownership)
and composition checks record receipt writers, state transitions and recovery calls.
Focused shuffled plain and FTS5 race checks passed, including live notice delivery,
input recovery and task restart. Evidence is in project resources under
`r80-continuation-repair/`. Isolated `86a5ec4d` passed `make test` (spec checks
and both full Go variants) and `make build`, with logs under
`r80-continuation-repair/combined-86a5ec4d/`.

### Application services R81 startup recovery (`d91d496e`) — closed — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

R81-INTERRUPT-1 closed after independent check `tk_47a38c07483b58f2`
(FS-16.R4/R17/R33, TS-01.R75/R81, TS-10.R15/R29, INV §§5/7/15/16/17/18/23).
The bounded startup pass retains failed interruptions for borrowed starts
and running assignments. It checks assignment identity and running quota
holds before releasing claims. Watchers wake after commit even when the
detail read fails. Both startup states reproduced stranded claims before
the repair. The independent watcher regression failed on `c47afff0`.
Nine independent focused tests passed, alongside shuffled plain SQLite,
FTS5 race, spec and whitespace checks. Both full Go variants and
`make build` passed on isolated `fdd944b6`, including R82 Revisit `c47afff0`,
R80 continuation `f630c526` and the composition inventory correction from
`6db52181`. Evidence is in project resources under
`r81-interrupt-1/combined-6942e777-plus-inventory/`.

### Installed Antigravity restore test (`06726ad5`) — closed — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

AGY-INSTALLED-RESTORE-TEST-1 closed after independent check `tk_8a681bf2fcf0aa23`
on `67699b21` (TS-04.R137, INV §§4/17/18). The plain Go failure on `06726ad5`
returned HTTP 502 during ACP initialization after restoring the fixture in place.
The macOS crash diagnostic recorded a code-signing kill. The native control
reproduced four kills in 24 in-place restores with identical bytes. All 24
restores by rename launched. The repair preserves the in-place launcher change
after preflight and restores the signed fixture by rename before Resume.
All three focused HTTP tests passed 20 shuffled repetitions in plain Go. The
independent check passed all three in a shuffled run. Removing the frozen identity
failed the changed-launcher refusal assertion at line 51. Evidence is under
`agy-installed-restore-test-1/` in project resources. The fixture repair is included
in combined verification on `8d790a5a`.

### Conversation and frontend architecture R193 (`9c386fa5`, TS-08.R193, TS-04.R144–R145) — closed — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Independent check `tk_fd0bbe029964f60a` verified R193-CATALOG-1, R193-CATALOG-2,
R193-TEST-1 and R193-MSW-1 (INV §§1/2/8/17/20/24). Desktop Switch preserves
withdrawn Terminal targets for Retry and withholds unverified requests. Desktop Resume
and Switch require evidence for the saved terminal source. The saved-driver regression
detects a forced refusal, and all three suites detect a caught POST after handler reset.
The scoped patch, browser capture, and check logs are in shared project resources under
`r193-repair/`.

### [Chat turn reservations](../archive/state/chat-turn-reservations.md) (`2b579996^..328d7c32`, TS-01.R65–R66) — closed — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

TURN-RESET-1 closed after independent check `tk_3ff0f7740bce7997` (INV §§5/17/23).
Permission retries retain the prior resolution during a pending native Steer reply and
after consumption without a fresh claim. The parent reproduced both conflicts, and
removing either reset failed the ready fallback or fresh queue claim check.
Focused plain Go, three shuffled FTS5 race runs and 135 UI tests passed. Both full Go
variants, spec checks and the build passed on `4472eaae` plus the scoped R79 and
TURN-RESET-1 patches. Evidence is under `chat-turn-reservations/turn-reset-1/`
and `r79-room-capture/combined-4472eaae/` in project resources.

### Application services R79 private room turns (`15170fcc`) — closed — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

ROOM-CAPTURE-1 and -2 closed after independent check `tk_1bbca4950720b161`.
The repairs bound Chuck tool correlation before room projection and retire the exact capture
after a committed quota interruption. Both regression tests failed before repair. Focused plain
and FTS5 race checks passed. Both Go variants in `make test` and `make build` passed on
`4472eaae` with the scoped R79 and TURN-RESET-1 patches. Evidence is in project resources under
`r79-room-capture/combined-4472eaae/`.

### Think Tank desktop cleanup design (`c4365d90`) — closed — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

`a22a6eff` closed TANK-ROW-1 (FS-21.R62/R65, TS-08.R196, INV §3).
Existing-chat additions allocate a fresh row key. A47 replaces a chat and re-adds
the original, verifies independent limits and instructions through save and start,
and checks that removal leaves the replacement intact.

Design review checked the planned items against room controls, autocomplete, setup,
dialog focus, speaker slots and membership summaries. Independent review of `4c72f030`
closed TANK-SOURCE-1 (INV §8). The [closed implementation review](../ready-changes/think-tank-desktop-cleanup.md#review-closure)
covers publication and the participant read.

<a id="arch-post030"></a>

### ARCH-POST030 — v0.31.0 prepared candidate — closed — **Fix model:** difficult — Codex Sol 6.1/6.2 or Claude Opus 5.5.

All six findings from [the prepared review](../archive/reviews/architecture/v0.31.0-prepared-evidence.md)
are closed by `5b8f2167`. The [original receipt](../archive/reviews/architecture/v0.30.0-next.json)
records the exact commit and checks. The independent Chuck blankslate Codex
`gpt-6.3-astra` High check (`tk_56e739b28c7eebba`) found three further gaps.
Regression tests reproduced and now cover consumption of late assignment input,
FIFO across pages for the same agent and cleanup of legacy sidecar records.
Both Go suites, the build, focused race checks and 78 UI tests passed on Darwin ARM64.
Linux ARM64 was cross-compiled only. The release owner still owes the
[WSL clock-correction check](ACCEPTANCE-GATES.md#wsl-2). SKILL-PICK-IME-1 remains open.

<a id="quota-progress-review"></a>

### QUOTA-PROGRESS-1 — closed — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

The one finding from `36bce30c` is closed (FS-01.R42/R43, FS-03.R100, TS-03.R99,
INV §§15/17/19). Replies to repeated requests now carry replay identity separately
from delivery status, so repeating an accepted Send, recovery Send, Steer or Send now
leaves the quota schedule in place even when the input was delivered. The HTTP
regression covers all four routes, an older request and an oversized retry, and that a
fresh Send still cancels the schedule. All four routes failed it before the repair.
The independent Codex `gpt-6.3-astra` Medium check (`tk_84ccc1a1e06b168b`) found no
defect. Its own probe covered first requests on each route and paired-phone retries.
Replay across a server restart was not tested. No live provider was used.

<a id="chat-runtime-review"></a>

### Chat runtime band — closed — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

Reviewed `40056a41`; its restyle and folding are withdrawn. All three findings are settled
against the restored controls.

**BAND-FOCUS** repaired (FS-03.R88/A109). The earlier control also dropped focus while a
change was pending. The group now stays focusable and ignores input until it settles.

**BAND-EFFORT** repaired (FS-03.R47/A30, TS-08.R55). It predated the restyle. Live effort has
its own state, the control is disabled while a model is staged, and Switch omits effort.

**BAND-MENU** no longer applied after the withdrawal. The sliders that replaced the native selects
(FS-03.R140) wrap and scroll within a bounded height; A108 covers 32 models at 1024×500.

The independent Codex `gpt-6.3-astra` Medium check (`tk_3d24c6a04cce1e3d`) passed the withdrawal,
focus, menu and request bodies. It found that a delayed settings reply could replace a newer
agent update. That is repaired, along with the same stale restore after a failed Switch. New
tests fail on the earlier code, and the check's Chromium reproduction now keeps the newer values.
All 1,809 UI tests and a 35-check Chromium pass in four appearances succeeded with fixture
agents. No live provider was used. Scripts and screenshots are in shared resources
`chat-runtime-band/`.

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

### WSL verification — closed — **Fix model:** medium — Codex Sol 6.1/6.2 or Claude Opus 5.5.

**WSL-CLI-1** (`8926c5de`, `93d1c12b`). Work dispatched by pipeline Start, Continue,
Retry and Replace runs for the server's lifetime, so the end of the request no
longer cancels a launch or spends an attempt. Shutdown cancels in-flight launches
and admits no more (TS-10.R17). The original timeout's cause stays unproven; the
CLI journey now prints task state, spent starts and reason if it recurs.

**WSL-QUOTA-1.** Already repaired by the turn-release wait in `36bce30c`. It passed
5/5 with the probe's injected delay and 36/36 under concurrent load.

The independent Codex `gpt-6.3-astra` High check (`tk_3840f141ca2fb101`) closed
WSL-QUOTA-1 and found that a dispatch pass queued behind shutdown could still
reserve work. `93d1c12b` repairs that, and undoing either half fails its test.
The untagged Go suite, focused race checks, spec checks and the build passed
with `CHUCK_RUNTIME_ROOT` unset. The full FTS5 suite had one failure: a fixture
rewrote a signed binary in place. `93e875f8` repaired it, and the fixture passed
10/10 in both variants. The full FTS5 suite was not rerun after that repair.

Not changed: a launch already in flight at shutdown still spends one attempt, as
an interrupted start does at restart. FS-16.R25 does not address shutdown.

<a id="usability-second-20261223"></a>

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
[production gates](ACCEPTANCE-GATES.md#antigravity-distribution-activation) were later cancelled.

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
the Installed recheck. Distribution was subsequently cancelled.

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
  The operator waived this check for v0.30.0 on 2026-12-22, for v0.31.0 on 2026-12-24 and for
  v0.32.0 on 2026-12-26. The operator renewed it for v0.33.0 on 2026-12-30.
  Each waiver covers that version only.

  **SKILL-PICK-PAINT-1 repaired.** The active-pick selector now overrides the phone's default
  textarea color. The rendered phone matrix verifies transparent native text under the blue layer
  at 360, 390 and 430px (TS-08.R180, INV §§13/17). The rendered suite went from 41/45 to 45/45.

## Blocked on human


The published `v0.11.0` release body remains empty; its notes are in
[`RELEASE-v0.11.0-notes.md`](../archive/state/RELEASE-v0.11.0-notes.md).
Editing that older release is separate publication work.

## Release record

Latest published version is [v0.32.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.32.0)
at `8782f11e`. The annotated tag `Release v0.32.0` (`f197ba5b`) and main (`0c9e7530..8782f11e`,
281 commits) were pushed atomically on 2026-12-26. The
[release notes](../archive/state/RELEASE-v0.32.0-notes.md) record publication, artifact and Mac
upgrade verification, the two waivers and the checks still owed.
