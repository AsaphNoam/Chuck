# Handoff archive through 2026-12-26

The Current position and Active change sections as they stood when v0.32.0 was tagged, moved
from the [handoff](../../features/HANDOFF.md#current-position) with links adjusted. Not a live
queue. Owed checks remain in [ACCEPTANCE-GATES.md](../../features/ACCEPTANCE-GATES.md).

## Current position

- **v0.32.0 is prepared and approved for publication (2026-12-26).** Local checks and architecture
  coverage passed. The operator resolved the physical Android and Ubuntu desktop, SSH and
  signed-in provider blockers by waiver for this version only. Neither was tested.
  [Release notes](RELEASE-v0.32.0-notes.md) hold evidence and scope.
- **v0.31.0 is published (2026-12-25).** [Release](https://github.com/AsaphNoam/Chuck/releases/tag/v0.31.0)
  from `ceefb78f`. The architecture receipt, [release run](https://github.com/AsaphNoam/Chuck/actions/runs/51675041580)
  and [main CI](https://github.com/AsaphNoam/Chuck/actions/runs/51675041462) passed on that commit.
  The public Mac release installed over v0.30.0, rolled back and updated forward in isolated roots.
  [Release notes](RELEASE-v0.31.0-notes.md) hold checksums, evidence and limits.
- **Still owed.** None of these has been run. The first two are resolved by waiver for v0.32.0 only:
  - SKILL-PICK-IME-1 on a physical Android phone. Earlier waivers have expired. The finding stays open for later releases.
  - Ubuntu desktop, SSH and signed-in provider [rows](../../features/ACCEPTANCE-GATES.md#ubuntu-lts-releases) on
    x64 and ARM64. The v0.31.0 waiver has expired.
  - The [Windows 11 with WSL 2 matrix](../../features/ACCEPTANCE-GATES.md#wsl-2). Ubuntu archives now exist for it.
  - Physical Finder folder drag and live-provider ZIP extraction for folder attachments.
  - The remaining signed-in provider, paired-device and Antigravity
    [gates](../../features/ACCEPTANCE-GATES.md), with their existing owners.
- **Open findings.** SKILL-PICK-IME-1 is waived for v0.32.0 and blocks later releases.
  See [Review findings](../../features/HANDOFF.md#review-findings). Older reports under
  **Investigations awaiting evidence** need incident evidence.
- **Website** stays excluded. Its tracked files are unchanged since v0.30.0. The untracked
  `website.zip` and `dist/` predate this release and were left alone.
- **Ideas for discussion.** [Parallel supervision](../../ideas.md#supervising-parallel-work): Catch me up
  is the first candidate; nothing is queued. Gemini CLI onboarding is deferred on the
  [ACP wait-list](../../ideas.md#acp-wait-list).
- **Checks.** Unset CHUCK_RUNTIME_ROOT; use GOFLAGS=-p=1 and a writable isolated GOCACHE.
  Full Go suites need loopback-capable execution.
- **Combined R56, R80 and R82 verification.** Isolated `5a2014e0` passed spec
  checks, both full Go variants sequentially, and `make build` with the default
  macOS temporary path and the matching embedded UI. The pin covers
  `e24c7c50..5a2014e0`, through the R56 Edit migration, and includes R80 terminal
  evidence settlement and the R82 Revisit admission repairs. The receipt and logs
  are in project resources under `combined-r56-r80-r82/5a2014e0/`.

## Active change

- Combined architectural review of `99d93c93` completed on 2026-12-26.
  [Assessment](../reviews/architecture/v0.31.0-next-evidence.md) covers all five
  refactors. Application services remain in progress. ARCH-POST031 is closed.

- [Asynchronous Codex questions](../../ready-changes/asynchronous-codex-questions.md) —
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
  [release acceptance gates](../../features/ACCEPTANCE-GATES.md#other-gates).

- [Application services and server composition](../../ready-changes/application-services-and-server-composition.md)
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
  `646e36d0`. The [review findings](../../features/HANDOFF.md#review-findings) record combined coverage on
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
  The [review findings](../../features/HANDOFF.md#review-findings) record the combined coverage.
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

- **Provider decisions and prompt interpretation** ([change](../../ready-changes/provider-architecture-and-outcome-interpretation.md)).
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
  Signed-in acceptance remains in [ACCEPTANCE-GATES.md](../../features/ACCEPTANCE-GATES.md).
  The provider continuation used the reviewed TS-01.R57–R58 opener at `123e609d`.
  Independent review of `8c3396f0` closed PROVIDER-LOAD-1, PROVIDER-REWIND-1
  and PROVIDER-FORK-1 for `e3864208`. Seven focused sqlite_fts5 checks passed.
  Overlays caught the old Load and rewind decisions and an incorrect frozen
  persona on both fork routes. Antigravity history remains fixture-only.
  PROVIDER-PROMPT-INVENTORY-1 is closed in this unit. The stale Codex naming
  location reproduced in the focused inventory. The corrected inventory passed
  in both Go variants and still checks the exact set and counts of prompt calls.
  Shared Go coverage stays with `tk_efa6d2003d1db2af`.

- [Agent execution and lifecycle](../../ready-changes/agent-execution-and-lifecycle.md) — slice 1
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
  Signed-in provider and driver [gates](../../features/ACCEPTANCE-GATES.md) remain.

- [Conversation and frontend architecture](../../ready-changes/conversation-frontend-architecture.md)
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
[Ready changes](../../ready-changes/README.md) has their status.

| Change | Waits on |
|---|---|
| [Ubuntu LTS](../../ready-changes/ubuntu-support.md) | Release owner: [desktop, SSH, signed-in providers](../../features/ACCEPTANCE-GATES.md#ubuntu-lts-releases) |
| [Ubuntu on WSL 2](../../ready-changes/wsl-support.md) | Release owner: [Windows 11 walkthroughs](../../features/ACCEPTANCE-GATES.md#wsl-2) |
| [Bundled Antigravity runtime](../../ready-changes/antigravity-distribution.md) | Redistribution grant (**Blocked on human**); [updater, write protection, sign-in](../../features/ACCEPTANCE-GATES.md#antigravity-distribution-activation) |
| [Antigravity setup](../../ready-changes/antigravity-setup.md), [quota](../../ready-changes/antigravity-quota.md), [history](../../ready-changes/antigravity-history.md), [Follow-ups](../../ready-changes/antigravity-follow-ups.md), [chat coordination](../../ready-changes/antigravity-chat-coordination.md), [terminal](../../ready-changes/antigravity-terminal.md), [configuration](../../ready-changes/antigravity-federation.md) | Provider qualification operator: signed-in [receipts](../../features/ACCEPTANCE-GATES.md); live routes stay unavailable until then |
| [Native rewind](../../ready-changes/native-rewind-edit-and-cursor-fork.md) | Packaged Claude/Codex receipts and the desktop Edit journey, then slice 4 |
| [ACP adapter refresh](../../ready-changes/refresh-acp-adapters-and-upstream-delivery.md) | Credentialed FS-09.A57–A59 |
| [Agent questions](../../ready-changes/answer-agent-questions.md) | Credentialed provider and paired-device checks |
| [Five-message queue](../../ready-changes/five-message-chat-queue.md) | Native paired-device check |
| [Follow-ups and sidecars](../../ready-changes/follow-ups-and-contextual-sidecars.md) | Remaining provider and device checks |

The [chat runtime restyle](../../ready-changes/chat-runtime-band.md) is paused until the operator
chooses a look.
