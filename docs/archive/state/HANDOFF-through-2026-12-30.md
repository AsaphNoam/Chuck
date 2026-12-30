# Chuck handoff through v0.33.0 preparation

Historical snapshot. See the [live handoff](../../features/HANDOFF.md) for publication and outstanding checks.

## Current position

- **v0.33.0 candidate preparation (2026-12-30).** The isolated checkout starts at
  `9a63406d`. See the [candidate notes](./RELEASE-v0.33.0-notes.md)
  for installer and database compatibility. Combined review of `a777b3e7` is complete.
  All eight [ARCH-POST032 findings](../../features/HANDOFF.md#review-findings) closed in `bd69a877`. Next owner is
  the coordinator, who reruns the gate. The no-tag and no-push
  restriction applied only to preparation. The coordinator reports separate operator
  authorization for the final release agent to publish once all release gates pass.
- **v0.32.0 is published (2026-12-26).** [Release](https://github.com/AsaphNoam/Chuck/releases/tag/v0.32.0)
  from `8782f11e`. The architecture receipt, [release run](https://github.com/AsaphNoam/Chuck/actions/runs/51963389412)
  and [main CI](https://github.com/AsaphNoam/Chuck/actions/runs/51963414449) passed on that commit.
  The public Mac release installed over v0.31.0, rolled back and updated forward in isolated roots.
  [Release notes](./RELEASE-v0.32.0-notes.md) hold checksums, evidence and limits.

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

- [Antigravity model import](../../ready-changes/antigravity-model-import.md) —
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

- [Use installed provider CLIs only](../../ready-changes/installed-provider-clis-only.md)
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

- [Complete the server package extraction](../../ready-changes/complete-server-package-extraction.md)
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

- [Agent Think Tank operations](../../ready-changes/agent-think-tank-operations.md) —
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

## Release record

Latest published version is [v0.32.0](https://github.com/AsaphNoam/Chuck/releases/tag/v0.32.0)
at `8782f11e`. The annotated tag `Release v0.32.0` (`f197ba5b`) and main (`0c9e7530..8782f11e`,
281 commits) were pushed atomically on 2026-12-26. The
[release notes](./RELEASE-v0.32.0-notes.md) record publication, artifact and Mac
upgrade verification, the two waivers and the checks still owed.

## v0.33.0 publication attempt

- **v0.33.0 tagged, publication blocked (2026-12-30).** Main and the annotated tag
  point to the published Git commit `c3870f84` on GitHub. Ubuntu assembly failed in
  [release CI](https://github.com/AsaphNoam/Chuck/actions/runs/52744112903).
  Local main closes RELEASE-033-PATCH-1 in `926b2b88` and `6846b5ad`. GNU patch
  reproduced the old hunk failure and passed the repaired zero-fuzz sequence. The
  macOS ARM64 assembly passed with the pinned adapter SHA-256. The release owner
  still owns publication recovery and both Ubuntu release reruns. See
  [attempt notes](./RELEASE-v0.33.0-notes.md)
  and the preparation record above.
  v0.32.0 remains the latest installer release.

## v0.34.0 preparation and publication

The v0.33.0 tag stayed at `c3870f84`. Preparation `41cb5030` followed the adapter
repair, Side Chat, message times and Antigravity changes. Independent review found
lost parent evidence. Repair `f300767f` and [closure](../reviews/architecture/v0.33.0-next.json)
at `041843c3` completed the formal gate. The operator approved main and v0.34.0 after
closure. [Publication evidence](./RELEASE-v0.34.0-notes.md) supersedes the earlier
installer status. CI-034-CODEX-1 remains in the live handoff.
