# Separate server composition from application decisions

**State:** In progress. The [handoff archive](../archive/state/HANDOFF-through-2026-12-26.md#active-change) records review
closure for the overnight R78 reads, R79 room progression, landed R80–R82 checkpoints,
R83 submission commands and R84 pipeline and workspace checkpoints. R80 terminal
evidence settlement passed independent review. R82 Revisit selection admission closed in
`0b76f7cc` after independent verification of R82-RESERVE-1 and R82-CLIP-1.

The combined R56, R80 and R82 verification passed on isolated `5a2014e0`.
`make test` passed spec checks and both full Go variants sequentially, and
`make build` passed with the matching embedded UI. See the
[archived receipt](../archive/state/HANDOFF-through-2026-12-26.md#current-position) in `9dd5950b`.

The [TS-16.R12](../specs/tech/TS-16-follow-ups.md#6-verification) rendered desktop
Follow-ups journeys passed with local fixtures on `81652887`. Provider qualification
remains tracked in the [acceptance gates](../features/ACCEPTANCE-GATES.md).

**Why:** The operator wants to change and verify feature policy independently of HTTP and provider startup.
**Relevant requirements:** [TS-01.R75–R84](../specs/tech/TS-01-architecture.md#server-composition-and-application-services),
TS-01.R19–R21/R39/R47–R50/R56–R64, TS-02.R45/R68/R73, TS-03.R74/R99, TS-04.R140–R141/R143, TS-05.R23,
TS-08.R188, TS-09.R53/R65/R69, TS-10.R1–R6/R15/R17–R20/R26–R29/R38–R47/R54–R60/R62–R65, TS-12.R11–R17,
TS-13.R4–R6/R21, TS-14.R1–R14/R19–R23/R26, TS-15.R1–R9, TS-16.R1–R11.
[INV](../features/INVARIANTS.md) §2/§4/§5/§7/§9–§11/§14–§20/§22–§24.

## Outcome

Exercise each feature's policy with temporary SQLite and controlled execution, without an
HTTP server or provider process. Preserve desktop, phone, CLI, REST, MCP and event behavior.
Keep the existing single process, data lifetimes, retry rules, independent exposure review
and transaction boundaries. No new product behavior or change to outstanding acceptance.

## Included work and evidence by slice

Use one reviewable step at a time. Characterize the old call sites first. Compare durable
rows, observable replies, ordered calls and absent effects, then retire the old path. Move
private state before package boundaries. The separate
[package extraction](../specs/tech/TS-01-architecture.md#complete-the-server-package-extraction)
owns final placement and the evidence required for exceptions to extraction.
No dependency on rewriting turn arbitration. Recheck the landed
execution, provider and UI contracts before their respective integrations.

1. **Composition and order (R75–R78).** First extend the existing bounded-pass and writer
   inventories across package moves. Guard against application imports of server. Exercise
   `New`, `recoverAndPublish`, `runTaskDispatcher`, the room loop, event sink, exit hook
   and shutdown with barriers. Fail startup and OnReady, drop a kick, block the first batch,
   cancel a request and race shutdown. Check readiness, invocation order versus asynchronous
   completion, progress past blocked rows, worker caps and no new admission after closure.
   Keep committed history ordered even when permission or question retention fails.
   Retain `TestRemoteRouteInventoryIsClassified`. Test both real mux chains against independent
   expectations, including foreign Host/Origin, revoked device, allowed chat, forbidden field,
   task, room, follow-up, checkout removal and unlisted path (FS-20.R3–R8/R13/R40).
2. **Rooms (R79).** Move capture, failure fencing and synchronous sealing first. Compare
   redaction, parallel opening isolation, private successor and withheld results. Gate progression
   on the R62 trial with reserved setup, missed slots, changed room after wake, ordinary and
   quota start refusal, pipeline StopRoom during launch and orphan recovery. Keep run phase
   reconciliation outside rooms (FS-21.A13/A25/A27/A31/A32/A35).
3. **Quota (R80).** Compare running, stopped and missing-owner paths using provider facts.
   Force lock contention, supersession after resume plus caller cancellation, policy read
   failure, check timeout, lost notice and restart. Verify R63's three cleanup outcomes,
   no replacement cancellation and no notice before progress or success (FS-01.R40–R45/R57,
   A24–A27, FS-06.R24–R35 for adjacent mail opportunity behavior).
4. **Tasks (R81).** Share each control across REST and MCP before moving dispatch and
   its failure and waiter cycle. Compare caller identity, masked absence, stage restrictions,
   distinct cleanup contexts and retry codes. Race cancellation with start and child release.
   Check the three-attempt limit, schedule overlap, binding before tools and stale reports
   (FS-16.R3–R8/R12/R23/R25/R48/R51–R58/R60–R61, FS-17.R1–R8).
5. **Follow-ups (R82).** Exercise one capture across retries, saturated workers, origin
   switch, native head change, Edit, timeout, resolution, project slug reuse and lost Revisit
   reply. Check retained evidence, cleanup and one recipient (FS-23.R1–R7, FS-24.R2–R3).
6. **Submission (R83, independently after TS-08.R188 examples and stable runtime admission).**
   The [conversation change](../specs/tech/TS-08-frontend-presentation.md#220-conversation-ownership-across-desktop-and-phone)
   supplies reviewed JSON and independent UI expectations. This change checks status, wire body,
   codes, IDs, revisions, sequence, descriptors and omissions through actual Go writers before
   migrating Send, promotion, Steer and Send now separately. Cover text/media, replay after
   edit or pruning, changed payload, ID-less request, tracked oversize, held versus assignment
   queued, claimed/writing/submitted, release, refusal, 409 delivery_uncertain versus 202
   quota_pending with unknown, stale promotion and Steer fallback. Inspect file ownership on
   every return. Keep implemented queue behavior and planned labels (FS-03.R48–R50/R81–R86,
   R117–R118/R132–R135, FS-20.R13).
7. **Pipeline and workspace (R84).** Keep the existing manager. Inject failure inside stage
   creation and after judge publication. Verify rollback and single acceptance across restart.
   Separately move workspace operations behind R60. Race checkout aliases in both orders,
   restart mid-removal and try uncertain process identity, dirty checkout and missing branch. Verify kept
   history and no unapproved deletion (FS-14.A37/A40/A44/A48/A52/A57–A60, FS-19.A3/A4/A8).
8. **Reads (R78, alongside consumers).** Compare old and new queries on empty, corrupt,
   oversized, stale and cancelled reads. Verify ordered projections, retained attachment
   references, history connection, byte limits and denied remote file access.

Run focused ordinary and race tests in each affected package, existing transport and restart
suites and [completion checks](../features/CHECKS.md). Preserve integration coverage. If
characterization contradicts a requirement, isolate that discrepancy before moving the path.

## State and ownership

Each row names the existing durable authority. Live claims expire with their execution.
These are comparison cases for the migrations above.

| State and event | Next state and owner | Observable result |
|---|---|---|
| Recovering, publication fails or shutdown wins | Existing durable work stays with its domain. Server drains owned starts. | Failed publication prevents serving. A closing task dispatcher admits no later batch. |
| Active room, matching successful submission and completion | Room transaction seals attempt and applies boundary decisions. | One attributed entry or departure before private successor. Openings stay hidden until release. |
| Room attempt fails before delivery, loses capture or restarts uncertain | Room failure recovery or startup hold retains history. | No invented entry, charge or automatic uncertain retry. Explicit retry remains available where eligible. |
| Pipeline Stop races room launch or later private turn | Closed room retains marked teardown until resolved. | Cancel exact turn, stop only matching owned generation. Startup retries pending cleanup. |
| Judge output published, notification lost | Room keeps entry. Run awaits idempotent acceptance. | Reconciliation consumes the existing output once. |
| Due quota, busy or transient read failure | Quota retains due work with cursor progress or defers the claim. | Later work progresses. Missing owner takes the existing hold. |
| Stopped Antigravity quota resume with selection proof, disable or supersession at recheck | Disabled or replacement episode wins. | Release policy before bounded discard of the new generation, even after caller cancellation. No prompt, notice or manual cancellation of replacement. |
| Claimed quota on restart | Unstarted claim returns to scheduled. Started check takes attention. Uncertain provider start goes through notice repair or attention. | Preserve exact work and check cleanup. No blind replay. |
| Manual control races pending automation | Matching quota schedule cancels on successful supersession. Refusal and replay leave it intact. | Ordinary Stop retains manual effects. Disabling automation does not stop an admitted turn. |
| Quota admitted, progress or success, then late callback | Matching episode and notice evidence govern replay. | One notice. Stale evidence cannot settle a newer episode. |
| Task ready, deferred or genuinely failed start | Task stays eligible on deferral. Failure spends an attempt under FS-16.R25. | Preserve admission order on deferral and visible exhaustion. No invented assignment. |
| Starting task on restart | Borrowed assignment becomes interrupted. Created or woken reservation remains starting until reaped, then takes ordinary failed-start accounting. | Failed reap preserves ownership and retry. No duplicate start. |
| Task waits as child changes | Wait version and yield intent retain assignment. After yield cleanup, a qualifying change makes the same task ready for continuation. | No lost wake or overlapping start. Stale handle cannot complete new work. |
| Task cancelled or result accepted | Terminal result and applicable release intent commit together. | Release after an agent report waits for turn end. Cancel initiates cleanup after commit. Unfinished release survives restart. |
| Assigned execution exits unexpectedly without result | Ordinary running assignment becomes interrupted. Quota owner holds take precedence. | No synthetic result or release of a replacement. |
| Pending or claimed formulation, restart or deadline | Pending work resumes dispatch. Interrupted claim becomes retryable on the same capture. | Saved input stays editable. Late results cannot reverse an edit or resolution. |
| Revisit reply lost after reservation | Collection receipt retains target and launch evidence. | Replay reuses that identity. Uncertainty grants no second launch. |
| Input refused, replayed or moved to assignment | Existing decision or matching receipt controls ownership. | No duplicate wake or upload retention. Retry projects the current receipt. |
| Held or writing input, Stop, restart or lost reply | Queue and receipt retain exact recovery or possible delivery under TS-02.R73. | Preserve files, quota precedence and warnings. No uncertain automatic resend. |
| Checkout removal meets live or uncertain use | Existing workspace survives. | Prompt refusal. A start cannot enter during removal. |
| Restart with run checkout marked removing | Workspace becomes removed on proven absence, otherwise ready for review. | No repeated deletion without fresh consent. |

### R80 continuation receipt ownership

| Entry point | Writer or consumer | Ownership across transitions |
|---|---|---|
| Runtime quota progress through the server event sink | `confirmProgress` and `MarkQuotaNotice` | Qualifying root progress commits the key against the admitted attempt. Repeated evidence uses the same key. |
| Runtime terminal settlement through `quotaTurnSettlement.settleTurn` | `confirmSuccess`, `ConfirmQuotaSuccess` and `CompleteQuota` | Success and key commit together. Completion requires acknowledged history and the exact current success receipt, then releases the room hold where applicable and settles only the matching input chain. |
| Refused quota activation after ordinary, task, or linked room admission | `startQuotaContinuation` hands the refusal to `recordRefusedStart` and `HoldQuota` after any room compensation | The task tick retries failed refusal holds in bounded FIFO batches before notice repair. The original episode, attempt, generation, turn and reason stay together. Settlement rechecks identity and progress and uses the current revision. A committed hold survives restart. Uncommitted evidence is process-local and restart holds for uncertain delivery. |
| Non-quota failure, manual settlement, and owner closure | `HoldQuota`, `HoldQuotaManualTurn`, `ResolveQuota`, quota controls and room closure | Phase, reason and manual authority each have their own fences. An already earned notice stays with its exact attempt regardless of phase. |
| New or renewed quota evidence | `observeQuotaTx` through ordinary/task/pipeline/room observation | Transfer the outstanding notice in the episode replacement transaction. A retired receipt authorizes transcript repair only. New claims and isolated checks carry no old receipt authority. |
| Live append or stopped repair | Shared journal through `persistQuotaNotice`, then the index transaction | Use the original key and execution tuple. Acknowledge the current receipt or consume the retired receipt with the session counter update. Agent deletion removes the remaining receipts. |
| Restart and periodic recovery | `RecoverQuotaClaims`, then `quotaContinuation.repair` at startup and on the task tick | Recover current success even when the old receipt has no key. Acknowledge progress before holding an interrupted claim. The bounded cursor visits later receipts through writer failures and wraps to retry them. |
