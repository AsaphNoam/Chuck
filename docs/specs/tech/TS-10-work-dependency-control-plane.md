# TS-10 — Work dependency control plane

**Status:** Partial
**Code:** `internal/state`, `internal/server`, `internal/messaging`, `ui/src/features/tasks`
**Absorbed:** —

## 1. Scope

The durable task, arm, attachment, and shared-result records behind FS-16, the evaluation that decides
when armed work becomes ready, and the start path that turns a ready task into a running agent. It
covers the `dependency` activation kind's contract on the existing activation primitive, the
dispatcher that admits ready work against the concurrency budget, the shared turn-end fan-out that
releases a reported result, the result layer that
pipelines and tasks both write, restart recovery, and the HTTP/MCP/SSE surfaces.

Out of scope: pipeline template authoring, routing, revisits, and recovery (TS-09); context reference
identity, canonicalization, and bounded reads (TS-05.R16 and the context service); agent launch,
resume, stop, and archive mechanics (TS-01). This specification consumes those seams and adds no
parallel copy of them.

## 2. Design & constraints

- **R1** — **One in-process authority, no second scheduler.** Arm evaluation and start
  scheduling run inside the existing server process alongside the activation executor and the pipeline
  reconciler. There is no second daemon, embedded scheduler database, message broker, external queue,
  or self-HTTP call, matching TS-01.R5 and TS-09.R1. `internal/state` remains the sole writer of
  `state.db` (TS-02.R2).
- **R2** — **Durable rows are authoritative; the bus is a fast path.** Arm satisfaction,
  task state, and start confirmation are decided only from committed rows. The in-process bus and the
  activation channel are latency hints that may be dropped without changing any outcome, exactly as
  FS-06.R9 treats the mail fast path. A dropped notification costs latency, never correctness.
- **R3** — **Evaluation is event-driven with a bounded startup sweep.** A committed result
  registration (R7) or signal fire re-evaluates only the arms that name that source. Startup performs
  one bounded sweep over unfinished tasks. There is no unbounded polling loop and no periodic full
  graph walk.
- **R4** — **Starting is a claim, an effect, and then a confirmation — three steps, not
  two.** `armed → ready` and `ready → starting` are single-statement conditional updates that decide
  availability and take the claim together, following the `ClaimMailActivation` pattern. The
  `ready → starting` statement also takes the exclusive assignment claim for the target agent, so
  admission, capacity, and exclusivity are decided together and a second task for the same agent
  cannot interleave between them (R18). The `starting` row durably records the start attempt: its
  attempt id, the `agent_id` and generation it reserves, whether that start will create, wake, or
  borrow the runtime, and its attempt count. Those are reservation fields: they identify the attempt
  for recovery and hold the exclusive claim, and they authorize nothing on their own. Confirmation
  promotes the reservation into durable assignee membership, which is what authorizes attached-context
  reads (R12, FS-16 §3); an abandoned reservation is cleared and never becomes membership. That
  row commits before any launch, resume, or prompt is issued (INV §5, INV §15). Only when the runtime
  is confirmed — the agent is registered live under the recorded generation and holds the assignment —
  does the task move `starting → running`. `running` therefore always means a confirmed live runtime,
  and a crash between commit and effect leaves a `starting` row naming exactly what to reap and
  retry rather than a `running` row that is not running. Confirmation is only meaningful inside the
  process that owns the runtime; it is never re-derived after a restart (R15). A failed stop or reap
  never clears the `starting` row: preserving the durable runtime claim takes precedence over settling
  the task, and startup recovery retries the reap before admitting the work again (INV §4, INV §15).
- **R17** — **Capacity is granted by a dispatcher, not by the arm evaluator.** Arm
  evaluation decides readiness only. A separate bounded admission step grants capacity to ready tasks
  in the order they became ready, up to the configurable install-wide budget (FS-16.R7, R21), and only
  starts that will create or wake a runtime consume a slot. A slot is held by the task's runtime claim
  and released when the task finishes, is cancelled, loses its agent (FS-16.R16), or abandons its
  start attempt. A deferral — no capacity, a lost assignment claim, a busy lifecycle — returns the
  task to `ready` with its admission order and attempt allowance intact and is never counted as a
  failed attempt (FS-16.R25), so contention cannot exhaust work. Slot accounting is derived from
  committed runtime claims and recomputed at startup, never held only in memory (INV §9), so it cannot
  drift into a permanent deadlock after a crash.
  Each charged reservation is ordered with publication of the install-wide setting and uses the
  limit current at reservation time. If settings cannot be read, ordinary dispatch defers charged
  starts until a successful read. Borrowed starts remain outside this budget.
  A dispatch pass and every start it admits run for the server's lifetime, whichever caller
  requested the pass. An HTTP request that commits ready work may trigger dispatch, but its end or
  disconnect never cancels a start or spends an attempt. Beginning shutdown cancels in-flight starts
  and admits no more. A cancelled fresh launch returns its reservation without spending an attempt.
  The server retains ownership of the state store until admitted start workers finish settling, even
  if graceful agent or HTTP shutdown exhausts its deadline. Dashboard Stop retains its process
  escalation deadline.
- **R5** — **The `dependency` activation kind declares its own contract.** The existing
  activation record (TS-01.R19, TS-02.R23) gains a nullable stable source work id, which the
  `dependency` kind sets to its owning task id and `mail` leaves empty. Its uniqueness key is one
  pending row per `(agent_id, source_id)`, not mail's one-pending-row-per-agent. Its retry policy is
  the one TS-01.R21 already reserves: a dependency activation remains actionable until its owning task
  confirms its start under R4, so a lost claim, a busy lifecycle, or a failed resume returns the
  activation to pending and the task to `ready` rather than retiring either. Repeated start failure is bounded and parks the task (FS-16.R8) instead
  of retrying forever. The record still carries no instruction, prompt, arm set, context reference, or
  retry counter as payload. Making a second kind real is a wider change than the record: the shipped
  state layer writes the mail kind as a literal in every activation statement, and the runtime's
  activation start accepts only `mail` and emits mail's prompt and mail's status detail
  (`internal/state/activations.go`, `internal/runtime/chat.go`). Those statements become
  kind-parameterized, and the per-kind instruction and status detail come from one code-owned table
  rather than a literal at the call site, so a third kind adds a row instead of a branch (INV §2) and
  no kind can inherit another's instruction by accident (FS-16.R26).
- **R6** — **Starting reuses the existing launch, resume, and stop seams.** A launch-spec
  task composes its launch through the existing launch composition helpers, and an existing-agent task
  resumes through the single resume seam that explicit resume and mail wake already use. Finishing a
  task always releases its runtime claim and its slot, and stops the agent through the shared stop
  seam (FS-01.R6, R34) only when the recorded claim says this task created or woke that runtime
  (FS-16.R4); a borrowed runtime is released untouched. For an agent-reported result that release and
  stop are deferred to the reporting turn's end (R19), never issued from inside the tool call. This plane takes the exclusive
  per-agent lifecycle claim (TS-01.R16) rather than inventing a second one, and reimplements no
  identity, permission, credential, environment, MCP registration, transcript, or cleanup logic
  (INV §2, TS-09.R6).
- **R7** — **The shared result code is the vocabulary and validation, not one transaction.**
  The agent-reportable vocabulary (`success`, `failure`, `blocked`), its bounded summary, details, and
  checks limits, and the staleness check that a caller still owns the work it is reporting on are
  defined once and used by both the task report tool and `report_pipeline_stage_result` (TS-09.R8–R9);
  duplicating those is a defect under INV §2. The accepting transaction is not shared, because the two
  are genuinely different writes: pipeline acceptance also upserts declared stage outputs into
  run-scoped values and sets that run's `await_quiescence` pending action, neither of which a task has
  (`internal/state/pipelines.go`). Each domain keeps its own transaction and calls the shared helper
  inside it. Registering a normalized outcome in the shared result layer happens in whichever
  transaction commits that domain's terminal state — for a task its result, for a pipeline its run
  reaching a terminal state, which is a later and separate event from a stage report.
- **R8** — **The shared result layer is a small keyed registration, not a second history.**
  A registration records the source kind (`task` or `pipeline_run`), the source id, the normalized
  outcome (FS-16.R3, R13), the raw template-defined label where one exists, and a bounded summary. It
  is unique per source and immutable once written. Arm evaluation reads only this layer, so the
  scheduler never reaches into pipeline internals and pipelines gain no dependency on the scheduler.
- **R9** — **Acyclicity is enforced inside the write transaction.** The reachability check
  that rejects a cycle runs in the same transaction that inserts or replaces a task's arms, so two
  concurrent writers cannot interleave into a cycle. A rejected write mutates nothing (FS-16.R15).
- **R10** — **Task state advances monotonically under compare-and-set.** Every task row
  carries a revision that only increases. Mutations are compare-and-set against the observed revision,
  an accepted outcome is immutable, and recovery may resume a pending transition but never rewrites
  history or reopens a finished task, following TS-09.R20.
- **R11** — **Publication follows the commit.** A `task_update` SSE event is published only
  after its authoritative commit (TS-03.R8, TS-01.R8). Its bounded payload carries the task id, the
  monotonic revision, the state, the outcome, and the attention reason; clients ignore stale revisions
  and refetch detail over REST. A committed deletion publishes `{task_id, deleted: true}` for the
  removed task, so every open view (including the dashboard's attention count) refetches. Reconnect hydrates the Tasks view through REST rather than replaying
  an event log, following TS-03.R17.
  The Tasks read projection reports a capacity wait only for ready work that would create or wake
  a runtime, using R17's committed claim count. Runtime liveness changes and the
  `task_capacity_update` signal after a saved budget change invalidate that projection.
- **R12** — **Attachment authorization delegates to the context service.** A task
  attachment stores only the task id, the canonical reference id, and its bounded label and
  description. Task ids, assignees, arm state, and task state never enter reference identity, never
  synthesize a direct grant, and never appear in the global direct-share list (TS-01.R23, FS-15.R1).
  Reading an attached reference asks the context service to validate and read that reference for the
  task's assignee; this plane owns the membership answer, and the context service owns the read.
  Membership is a durable row on the task and is the only thing that authorizes the read. The
  per-launch MCP registration through which a live agent calls is generation-scoped and is torn down
  on every runtime exit, which is a different object with a different lifetime: a stop and resume
  destroys and rebuilds the registration while leaving membership untouched, so a resumed assignee
  reads exactly what it could read before, and a finished task keeps its route until the task is
  deleted. Teardown must never be written against membership.
- **R13** — **Tools extend the one MCP authority.** The task tools register on the existing
  `/mcp` server with the existing per-launch scoped token and generation-scoped teardown (TS-04.R6–R7,
  TS-04.R17). Caller identity, target task ownership, and assignment are all server-derived; no tool
  argument names another agent's task, a filesystem path, or a raw SQLite key (TS-05.R14, R16). A
  task's target is the one selector a caller may name, and it is a friendly recipient selector
  resolved server-side against durable identities through the same resolution coordination already
  uses (FS-06, FS-16.R12) — never a raw agent id, and never a selector naming a transcript, a
  generation, a path, or a key. Tools return bounded structured JSON with stable outcome codes, and cursor and
  size bounds come from one shared limits module, following TS-04.R28. There is no second MCP server.
- **R14** — **HTTP follows the shared envelope and route discipline.** New routes return
  the shared `{"error":{"code","message","details"}}` envelope (TS-03.R3), serialize empty collections
  as `[]` (TS-03.R6), and are added to the TS-03 route inventory in the same completed change
  (TS-03.R5).
- **R15** — **Startup recovery ends runtimes rather than adopting them, and failing it is
  fatal to startup.** The runtime registry is in-process and starts empty, and stale reconciliation
  deliberately leaves a still-live agent process as an unadopted orphan rather than re-adopting it
  (FS-01.R20–R21, `internal/runtime/registry.go`, `internal/runtime/reconcile.go`). There is also no
  durable generation for an ordinary running agent. Recovery therefore must not ask whether a
  pre-crash runtime is still live and holding an assignment; that question is unanswerable by
  construction, and any design that depends on the answer is wrong. Instead one bounded sweep:
  re-evaluates unfinished tasks; resolves every `starting` attempt by the runtime claim it reserved —
  a `created` or `woke` reservation has its leftover agent reaped through the ordinary stop seam and
  returns the task to `ready` within its attempt limit, while a `borrowed` reservation is never
  reaped, because that runtime belongs to someone else (FS-16.R4), and its task becomes `interrupted`
  since whether the assignment reached that conversation cannot be known; moves `running` tasks
  without a quota hold or pending cleanup to `interrupted` (FS-16.R16–R17); completes any
  release and stop a reporting turn never finished (R19); recomputes slot accounting from surviving
  claims; and releases claims that no live work owns. A `created` or `woke` reservation records the
  generation its launch or resume runs under before any process starts, so its reap ends only that
  generation, checked under the lifecycle claim. A retry never ends an execution a person started
  since. A live leftover process recorded under another generation may belong to a wake from a
  version that did not bind the two, or to a person's later start. Chuck does not end it, and the
  task keeps its reservation in `starting` (FS-16.R25) until that process exits or a person stops
  or resumes the agent. A failed interruption write is isolated.
  The dispatcher retries it in bounded batches, checking the original assignment, current state
  and quota hold before releasing the claim. A successful interruption wakes task watchers from
  the durable change even if reading the task detail fails (R29, R49). Other per-task recovery
  failures stay isolated from the sweep (INV §7). Recovery failing as a whole is fatal to startup for
  the same reason it is for mail activations (TS-01.R20).
- **R16** — **Storage is forward-only and does not cascade across domains.** Task, arm,
  attachment, and result rows arrive in one forward-only migration recorded in `schema_migrations`
  (TS-02.R6). Arms and attachments cascade from their task. Agent ids, pipeline run ids, and context
  reference ids are logical references without cascades, so deleting an agent, a pipeline run, or a
  reference never deletes task history and deleting a task never reaches into agent identity,
  transcripts, the archive, a pipeline run, or a canonical reference (TS-02.R23, TS-09.R14, FS-16.R18).
  Deletion of a task is refused in the same statement that checks it whenever the task still holds a
  runtime claim or a `pending_release`, so the cascade can never remove the only record of a live
  runtime or an unfinished release (INV §4, INV §15).
- **R21** — **A deleted pipeline run needs no dependency fan-out, because its result
  already outlived it.** The shipped delete path refuses any run that is not `completed` or `stopped`
  (`ErrPipelineActive`, `internal/state/pipelines.go`), and a run reaching either state registers its
  normalized outcome in the same transaction that commits it (TS-09.R27, FS-14.R34). Every deletable
  run has therefore already resolved every arm waiting on it — satisfying those whose set it matched
  and making the rest unsatisfiable — before deletion is even possible. The registration is keyed to
  the source and holds no foreign key into `pipeline_runs`, so the row's removal does not take it
  away. No hook into the pipeline delete path is added, and none is needed: an arm cannot be left
  waiting on a run that no longer exists. Acceptance proves this rather than assuming it (FS-16.A14).

- **R18** — **Exclusive assignment is a durable index, not a scheduling accident.** A
  partial unique index over `assigned_agent_id` for tasks in `starting` or `running` makes
  FS-16.R2's one-active-task-per-agent promise a database guarantee. The exclusive per-agent lifecycle
  claim (TS-01.R16) serializes start effects but is released after each transition, so it cannot
  provide this on its own, and the `dependency` activation key `(agent_id, source_id)` deliberately
  permits one row per task. Losing the assignment claim leaves the task `ready`, not failed.
- **R19** — **Every terminal path commits a durable release intent before its stop.**
  An agent-reported result, a person-recorded result, and a cancel each commit the terminal task state
  and `pending_release` in one transaction while still holding the runtime claim and slot. The stop is
  the effect that follows, never part of the same transaction, because stopping a process cannot be
  transactional. Only the timing differs: an agent-reported result waits for that agent's turn to end,
  checked generation-scoped against the recorded assignee using the observed turn_end's own
  generation and turn, never the agent's current ones: its stop applies only to that generation
  while idle or still settling that turn, so a delayed observation cannot stop a later turn or a
  newer generation, mirroring the `await_quiescence` boundary
  pipelines already hold between `report_pipeline_stage_result` and stopping the reporter
  (TS-09.R9–R11) — without it an immediate stop would cut off the MCP response the reporting agent is
  still waiting on. A person-recorded result and a cancel have no turn to wait for and stop
  immediately after their commit. In all three cases the claim is released only once the stop has
  happened or the runtime has been reaped, and a `pending_release` whose effect never completed is
  finished by recovery (R15), so no terminal state can discard ownership of a live runtime (INV §15).
  Cancelling a `starting` task is decided by the same claim: the cancel commits with its release
  intent, and the in-flight attempt either had not yet produced an effect, or produces one that the
  standing intent immediately releases. The shipped turn-end dispatch invokes exactly one hard-coded
  consumer (`internal/server`), so this change converts that call site into a generation-scoped
  subscriber fan-out shared by pipelines and tasks rather than adding a second dispatch path (INV §2).
- **R20** — **Creator provenance is server-derived and durable.** Each task records the
  creator kind, and for an agent creator the stable `agent_id` resolved from the caller's token at
  creation, plus the launch generation as provenance only. Cancel authority for an agent compares the
  stable id, so a stopped-and-resumed agent retains it and a new generation is not a new principal;
  no tool argument may supply or override it (TS-05.R17, FS-16.R24).

- **R22** — **Retry eligibility is projected, never restated.** The store decides
  whether Retry can succeed on a task (FS-16.R23/R25) in exactly one place, and read and list
  project that same decision onto the task JSON as `retry_eligible`. It is derived, not stored: no
  column holds it, and it is recomputed from the task's state and its arms on every read. Any
  surface that offers or withholds Retry reads the field rather than re-deriving the condition,
  because a second copy of the switch across the language boundary had already drifted once —
  narrowing Retry to `interrupted` and silently stranding work parked by exhausted start
  attempts (INV §2).

- **R23** — **A task's launch specification is validated by the launch
  composer's own seam, in both places, and is never re-implemented.** The stored effort reaches the
  provider by setting the existing `launchRequest.Effort` on the call the dispatcher already makes,
  so `resolveEffort` and `config.ValidateModelEffort` stay the only precedence and validation code
  and this plane adds no second copy of either (INV §2). Creation-time validation (FS-16.R28,
  FS-09.R49) calls the same `config.ValidateModelEffort` against the backend and model the launch
  composer would select — including the install defaults for an omitted field — rather than
  reimplementing selection: selecting the concrete backend/model target and resolving the effort
  over it are two shared seams, and every path runs both, in that order. Launch composition calls
  the selection seam, resolves the backend's bound configuration source, then calls the effort seam
  with that source's override, because a bound source has to be resolved between choosing the model
  and applying effort precedence. The two authoring paths, which have no source to consult, call the
  one composed helper that runs the same two seams back to back. Neither seam exists twice, and the
  precedence and capability checks live only inside them. The composed helper
  reads the catalog and takes no transaction, so a task-creating request stays a single write. The
  check is advisory by construction: it runs against the catalog as it is at creation, and the
  authoritative check remains the one inside launch composition, which cannot be bypassed.

- **R24** — **A task's fast mode rides the same composer seam, and its
  two-point check is capability-only.** The stored fast mode reaches the provider by setting the
  existing launch request's `Fast` on the call the dispatcher already makes, so `resolveFast` and the
  `internal/config` fast-capability validator stay the only precedence and validation code and this
  plane adds no second copy of either (R23's rule, INV §2). Creation-time validation (FS-16.R29)
  calls that same validator against the backend and model the launch composer would select, through
  the identical composed helper R23 already defines — one more check inside the existing seam, not a
  new path. What the two-point check can and cannot cover differs from effort, and the difference is
  the point: it validates *catalog capability*, which is knowable at creation, and it does not and
  cannot validate *session availability*, which only exists once a session is created. A task whose
  model declares fast-mode capability but whose eventual session does not advertise the option runs
  at normal speed and its attempt succeeds (FS-09.R55, TS-04.R45); the dispatcher records the
  applied value on the created agent and never treats it as a start failure or a reason to consume a
  start attempt.

### 2.1 Persistent assignment, dynamic work and durable waiting

- **R25** (shipped 2026-09-13) — **Task lineage is durable and server-derived.** Add immutable parent task,
  run, stage and creation-attempt provenance when a token-bound assignee creates work. Derive it from
  the caller's current assignment/managed execution, never caller-supplied ownership fields. Run
  members remain in one project and cannot detach from a live run. A reporting turn whose assignment
  has closed cannot fall back to creating unowned work. Store lineage separately from erasable task
  detail so a deleted intermediate task cannot hide descendants from cancellation or authorization.
  Lineage is provenance, not a dependency edge, and introduces no cycles into arms.
- **R26** (shipped 2026-09-13) — **Inspection and repair share one authority.** Bounded list/read operations
  expose state/revision, assignee selector, result, outputs, parent/run/stage and valid repair
  actions for owned work. Retry/Re-arm reuse existing state helpers. Creator authority survives
  resume; an assigned task can inspect/manage its descendants; the current run orchestrator can
  inspect/manage that run under TS-05.R22. No API supplies a creator, reporter, project override,
  or arbitrary context source. Unknown and unauthorized work share the same refusal. Results and
  lineage survive task-detail deletion, but deleted work cannot be re-armed/retried.
- **R27** (shipped 2026-09-13) — **Waiting is an unfinished assignment, not another task.** Add `waiting`
  plus a continuation-pending marker on ready/starting tasks, and a distinct `pending_yield` intent.
  `wait_for_tasks` accepts at most 64 `{task_id,after_revision}` observations of readable work; it
  atomically checks current assignment/execution, reads results/attention/deletion changes, and
  either returns those changes or persists the wait set and yield intent. The trigger is any watched
  task reaching a result or actionable interruption/park/deletion, not a conjunction of success
  predicates. An immutable terminal result is returned immediately rather than waited on forever.
  A self wait or wait on work targeted to the same reserved assignee returns `wait_conflict` with
  a repair message. Watch creation and result registration serialize in one state transaction, so
  completion between read and subscribe cannot be lost. Ordinary dependency arms remain unchanged.
- **R28** (shipped 2026-09-13) — **Yield releases runtime capacity, not assignment authority.** At matching
  turn-end, apply `pending_yield` through the existing release/stop seam. A created/woke runtime is
  stopped before clearing its capacity claim; a borrowed runtime is left intact. Preserve assignee
  membership, task identity and watch version. Represent runtime ownership/release separately from
  the exclusive assignment claim, which also covers waiting and continuation-ready work; ordinary
  ready tasks do not acquire that claim early. Outcome `pending_release` and unfinished
  `pending_yield` are distinct, mutually exclusive intents. Return the wait tool response before
  any stop, fence further task mutations from the yielded execution, and never set a task outcome.
  The existing task budget continues to count created/woke runtimes, with no pipeline exemption.
- **R29** (shipped 2026-09-13) — **Wake is ordinary admission of the same assignment.** A watched change
  commits a resume-needed marker keyed by task/wait version, checking the current execution handle,
  assignment generation and run/stage closure in the same CAS. Only after yield cleanup completes
  may one CAS return the waiting task to ready with continuation pending. Multiple changes coalesce;
  none may launch another task or resume while the old runtime still owns a capacity claim. Admission
  re-plans created/woke/borrowed ownership and generation and uses the shared resume plus dependency
  activation seam. Confirmation replaces the prior released runtime ownership; subsequent yield,
  cancellation and terminal release use this newly confirmed ownership, never the old claim.
  `get_assigned_task` exposes the saved assignment and watched changes; successful
  confirmation settles that continuation version. Prompt interruption before the agent acts leaves
  the assignment interrupted with results still readable. Wake/read do not delete the source results.
  Manual input or mail for a waiting assignee routes through this same assignment continuation before
  ordinary turn delivery; it must not create an untracked wake or bypass capacity/closure checks.
  Manual input (shipped 2026-10-30, TS-09.R69) to an assignee whose assignment is waiting, has a
  prepared continuation, is being admitted or is yielding is accepted, not refused: one statement
  writes its receipt bound to that open assignment (`attachment_receipts.assignment_task_id`) before
  the waiting assignment is readied, and the response reports `delivery: "queued"`. The admitted
  dependency activation claims the oldest queued input after its attempt boundary and after any
  in-flight Cancel write, once the turn can still reach the provider, records it as the person's
  transcript message and carries it in that same provider turn (`submitted`). A Stop that lands
  before the claim leaves it queued; one between the claim and its record releases it for
  recovery; neither writes a transcript message. Further input
  readies the next continuation once the assignment waits again. Input whose assignment is already
  executing with no turn is delivered as an ordinary follow-up; input for an assignment that ended is
  released to explicit recovery, never redirected to other work. Restart keeps queued input; a replay
  of the same request returns the same receipt. The dispatcher tick, turn end and acceptance all run
  this convergence pass.
- **R30** (shipped 2026-09-13) — **Wait recovery never adopts processes.** Startup finishes pending yields
  through the existing generation/PID-checked reaper, retains settled waits, re-evaluates watched
  facts, and recomputes capacity from outstanding runtime claims. A settled stopped wait can become
  ready automatically. A pre-crash running/ambiguous borrowed assignment becomes interrupted under
  the existing recovery rules. Unexpected exit while running remains interruption; an exit matching
  committed yield is not interruption. Failed yield cleanup retains intent/claim and blocks wake
  until repaired by automatic reconciliation under R35. Cancellation wins over pending yield/wake
  and prevents any later continuation.
- **R31** (shipped 2026-09-13) — **Stages use the task result authority.** Add bounded named text outputs
  and shared checks to the task result store/read shape; preserve them in immutable result storage
  after task detail deletion. `report_task_result` uses one shared accepting transaction; a
  current standing-owner stage task additionally applies TS-09.R40's output/closure writes there.
  Descendant or coordinator lineage is not that association and never closes/advances a stage. No second
  stage report is registered. A non-secret execution handle combines task id and start/continuation
  attempt id and is rechecked with token identity/generation. It is required for stage reports and
  waits, and validated when supplied for ordinary task reports; existing standalone report clients
  remain valid without it. This closes same-agent/same-runtime stale-report races without treating
  an opaque id as authorization. Ordinary reports through a qualified Antigravity registration
  require the originating handle and turn under TS-04.R134.
- **R32** (shipped 2026-09-13) — **Cancellation is scoped and replayable.** Task create/admit/repair/wake
  joins run/stage closure in its transaction. Run cleanup pages lineage, not agent creator history,
  and commits cancellations and release intents through the shared helper before effects. For a
  borrowed runtime, cancel only the task's generation/turn-scoped executing turn, wait for its
  settlement, then release the assignment without killing subsequent unrelated turns. Created/woke
  runtimes use the ordinary stop path. A task in terminal cleanup or yield cannot be deleted.
  Cancel and yield share one effect claim so they cannot stop a later resumed generation.
  Extend the existing agent-scoped cancellation seam with an expected generation/turn guard checked
  under its turn lock before both the initial cancel and escalation; an unguarded check followed by
  `Cancel(agentID)` is insufficient. Reuse the existing cancel→SIGINT grace policy, then bound the
  release attempt to ten seconds. Failure retains ownership/intent and enters automatic durable
  reconciliation under R35; it never hard-kills a later unrelated turn or immediately demands a click.
- **R33** (shipped 2026-09-13) — **Waiting and observation are bounded durable data.** Work list pages have
  a maximum of 100 items (default 25), waits 64 sources, result summaries/details/checks use existing
  shared limits, and named outputs reuse TS-09's text limits with a 256 KiB aggregate result limit.
  Scan/cancel/recovery batches are at most 100 rows with a shared in-flight cap of eight effects;
  cursors are stable keysets. Store one active wait set per assignment, replacing it by version;
  discard watches after completed continuation, terminal cancellation or task deletion. Source results
  and lineage retain existing history semantics. No periodic provider prompt, unbounded graph walk,
  in-memory event history or extra broker is introduced. A dropped bus hint changes only latency;
  startup and bounded state sweeps discover unsettled work.
- **R34** (shipped 2026-09-13) — **Expose changes through the existing surfaces.** On the current MCP
  authority add `list_tasks`, `get_task`, `retry_task`, `rearm_task`, `wait_for_tasks`; extend
  `get_assigned_task` and `report_task_result` as above. Control reads return explicit action
  eligibility and reasons; task HTTP/UI states include waiting and ready-to-resume, and stage
  controls link to the governing run action instead of presenting a guaranteed refusal. All tools
  share FS-17 structured results/classification and TS-04 registration/redaction. The paused direct
  transport migration is not a prerequisite. Mutation effects precede neither committed intent nor
  the tool's safe reply boundary. No new provider capability or ACP extension is required.
- **R35** (shipped 2026-09-13) — **Cleanup retries are durable reconciliation, not task retries.** The shared
  task release/yield/cancel path stores cleanup phase, effect key, consecutive failure count,
  first-failure time, next retry time, and bounded classified last error with its existing intent.
  One generation/intent-version CAS owns an effect at a time. Retry transient timeout, stop/reap
  or release-write failures automatically after 2 seconds, doubling to at most 60 seconds; restart
  preserves due times/counts and continues due work through the existing bounded dispatcher sweep.
  Actual completed cleanup progress resets that phase's failure streak; a process restart, a lost
  claim or a busy lifecycle does not. Contention consumes no failure attempt. Each effect retains
  R32's time bound and R33's shared in-flight cap. No provider polling turn or extra timer service.
  Escalate immediately when the classified condition cannot be repaired safely (for example,
  uncorroborated process ownership or denied stop permission), or after ten consecutive failures
  without progress, exposing the cause and required repair. Transient retries do not emit
  needs-attention notifications. After persistent-failure attention, safe reconciliation may keep
  checking at the capped interval and clear attention when repaired; no manual click is needed to
  recognize recovery. An unsafe effect waits for a relevant state change or explicit repair before
  another guarded attempt. Recheck unsafe status and the retry deadline under task-start
  serialization before applying a previously selected effect. Retry cleanup revalidates safety
  and retries only the retained effect. Task execution attempts, outcomes, stage position and
  immutable reports are untouched. Never discard claims, advance a stage or declare Stop complete
  while a required effect remains unresolved.
- **R36 — superseded 2026-09-12 by FS-14.R78 and FS-06.R30–R36:** Separate coordinator-update
  records, continuation requests and delivery watermarks are withdrawn. Intervention awareness uses
  ordinary deferred mail under TS-01.R31–R33, TS-02.R34 and TS-04.R53.
- **R37** (shipped 2026-09-13) — **Coordinator replacement is explicit managed work.** Extend `create_task`
  with optional `replaces_coordinator_task_id`, accepted only from the current standing owner for
  its bound coordinator and only after the predecessor is terminal and its release is settled.
  Create a child beneath the standing assignment and CAS its coordinator binding in one transaction;
  a unique successor key makes request replay return the same child. Normal Retry retains the
  same coordinator task and identity. A successor may target the original agent for follow-up or a
  new launch spec; its standing owner supplies context through the assignment or ordinary mail,
  without automatic inbox or intervention-history transfer. It inherits only
  that coordinator's delegated scope under TS-05.R22. Neither operation changes the standing stage
  assignee, accepted reports, or immutable parent lineage. A cancelled/closed stage refuses it.

- **R38 (shipped 2026-10-08)** — FS-16.R48 adds a pipeline-managed `think_tank` task target, created only
  by the stage transaction and bound to exactly one room. Public task-create validation rejects
  that target; it has no assigned provider identity, execution handle or ordinary task-budget claim.
  Project setup/active discussion/closing/judge as `running`; paused or private-work waiting as
  `waiting`; setup/participant/judge failure as `interrupted` with bounded `attention_reason`.
  Published synthesis pending acceptance is `waiting` with acceptance status, or `interrupted`
  after persistent acceptance failure. No unfinished state has an outcome. Resume/retry restores
  the applicable phase without task admission; accepted output makes it `finished/success` with
  `outcome_source=think_tank`, and Stop makes it `finished/cancelled` after owned closure intent.
  Room/task/run phase projection shares one helper and post-commit invalidation; room-phase changes
  cannot overwrite an accepted terminal result. Ordinary
  agent dispatch, task report, Retry/Re-arm/person-result paths refuse or skip this managed target.
  TS-09.R53's trusted room result branch alone writes success using the common transaction; shared
  pipeline Stop records cancellation and waits for room release under TS-09.R54, without fabricating
  a task runtime release. Shared result arms, output retention and lineage retain their normal
  semantics. An ordinary task created during a bound room-owned turn inherits that stage task as
  parent and its run/stage/attempt lineage, derived from the authoritative room attempt and captured
  caller generation/turn in the same creation transaction. Enforce existing same-project and closure
  rules; a private turn or mere retained membership grants no inherited run ownership. Such tasks
  join existing descendant cleanup, not a second room task graph. Add this closed target/source
  variant to task wire shapes, UI parsing/status/actions,
  fixtures, migrations and validation together; source room/entry is provenance, never caller authority.

- **R48 (implemented 2026-10-22) — Cleanup authority comes from the committed intent, and capacity follows
  the claim.** A retained release or yield takes its stop mode from durable facts, never from the
  caller that happens to run it. An agent-reported result (`outcome_source = agent`) and every
  `pending_yield` are *deferred*: a matching turn_end, the dispatcher's retry pass and any other
  retry all stop the owned generation only through the guarded idle-stop gate, which admits the stop
  while that generation is idle or settling exactly the observed ending turn. Revalidate the
  observation's assignee and generation under the task-start lock before granting that exception.
  Deferred borrowed claims stay held until the same turn boundary, verified quiescence or
  verified exit. An unregistered generation with a retained running record still owes settlement.
  Borrowed cleanup releases only the task's claim.
  A busy generation or lifecycle claim moves the effect's next due time without counting a cleanup
  failure. Any active turn can receive its response before deferred cleanup. A person-recorded result
  or a cancel is *immediate* and stops its own generation right after the commit when the lifecycle
  claim is available. With no live registry owner (restart, exit), owned runtime cleanup is
  reaped through the ordinary stop seam. A newer generation is never stopped. Capacity counts
  every created/woke runtime claim whatever the task state, including finished or yielding rows whose
  effect is still pending, through one predicate shared by ordinary admission and quota's
  borrowed-to-woke conversion; only completed release or yield, abandonment, or interruption frees
  the slot. Abandoning, failing or parking a start clears only that attempt's reservation: an assignee
  an earlier start confirmed (`started_at` set) remains the task's assignee, so Retry and wait
  continuation resume that agent rather than launching another (FS-16.R23).

- **R49 (implemented 2026-10-22) — Watched facts remain discoverable after a lost notification.**
  Result, interruption, park and deletion producers notify current-version watches after committing.
  Startup and each dispatcher tick also reconcile a bounded batch of actionable saved watches,
  excluding closed runs and already-coalesced wakes before the limit. Recovery preserves the
  assignee and wait version and uses R29's ordinary continuation admission; cancellation and
  pending yield retain their existing fences. Notification and recovery both check the current
  watch version and the source's actionable state in the wake write. Park propagation likewise
  re-evaluates the durable prerequisite inside the arm transaction. If Retry or Re-arm has
  superseded the park, a delayed notification cannot park new dependents or wake a watcher of
  the now-active task.

- **R50 (implemented 2026-10-22) — Blocked prefixes cannot hide eligible work.** Task and mail
  recovery scans retain a process-local cursor across bounded passes. Tasks use the durable
  readiness ordinal. Mail uses ordering time and row ID. The cursors keep their position,
  so deletion or admission of earlier rows cannot skip later work, and wrap after the backlog
  ends. Provisional admission of a busy borrowed target does not reset the scan.
  Admission checks earlier ready work for the same agent across page boundaries,
  preserving the exclusive claim of an existing continuation. Migration 106 indexes
  ready targets and the runtime claims counted by slot checks.
  The scans preserve pending rows and their retry policy, keep at most eight effects in flight,
  and revisit older work after progress rather than permanently selecting the same blocked prefix.
  A task sweep that found the runtime budget full can still reach borrowed work. When capacity
  becomes available it revisits the head before granting a runtime slot to a later task.
  Restart may reset the scan position; durable work remains discoverable without a fast-path hint.
- **R51 (implemented 2026-10-22) — Startup reap contention is retried in this process.** Retain the
  exact task/attempt identities whose startup reap could not finish. This finite startup cohort
  admits no newly created reservations, drains at most eight identities per dispatcher pass, rotates
  unresolved entries and retires settled or superseded attempts. Read/write errors retain the retry.
  Per-task serialization and the existing generation/PID-checked stop seam still apply; recovery
  never reaps a newly admitted in-process start or abandons an unproved live process.
- **R53 (implemented 2026-10-23) — The wait set is the resumed execution's continuation context.**
  Confirmation settles a wake without deleting the current wait set; this narrows R33's discard
  after completed continuation. The set remains until the assignment's next yielding wait replaces it,
  a terminal result, or task deletion. Only a waiting assignment, or a running one with
  `pending_yield`, is woken by it. `get_assigned_task` projects it as `observed_changes` from the
  caller's own assignment before and after confirmation and across restart. Each of at most 64
  entries gives source id, `after_revision`, current revision/state/outcome/summary/attention, and
  `changed`; a deleted source reports `deleted` with its retained registered outcome and summary.
  Details and outputs stay behind `get_task`. No snapshot copy, replay log or scheduler is added.

### 2.2 Quota continuation within the existing server (implemented 2026-10-11; provider reset input remains unknown)

- **R52 (implemented 2026-10-22) — Superseding quota recovery releases only that episode's hold.**
  Owner controls may supersede pending checks, disabled recovery and needs-attention episodes
  before provider continuation starts. A successful cancellation clears the runtime block only when its source
  generation and executing turn match the cancelled episode. A later block remains protected.
  Cancelled episodes neither block ordinary activation nor recreate a quota room hold on restart;
  later room work uses ordinary admission. A settled failed turn with status `error` and no active
  turn is eligible for later automatic mail/task/room activation under the usual journal, quota
  and runtime turn gates; failure does not silently disable every future automatic turn.

- **R39 (implemented 2026-10-11)** — FS-01.R40–R45 extends this server-owned control plane to timed recovery
  for every chat agent, including one without a durable task. A quota continuation is a domain
  intent for the interrupted work, not another task/assignment/prerequisite or a generic timer
  service. Use TS-04.R86–R88's normalized terminal evidence. Schedule eligibility, source owner,
  original generation/turn and quota episode are durable before post-commit signals; SSE remains
  presentation only. No second daemon, state writer, model-based scheduler or self-HTTP call.
- **R40 (implemented 2026-10-11)** — Extend the existing two-second server dispatch tick with an indexed due
  quota-intent query, ordered by due time and stable identity. Read/admit at most eight due intents
  per pass and share an eight-start in-flight cap across passes; never allocate a sleeping
  goroutine/timer per chat or scan every transcript. Claim an intent by its revision and attempt
  token before any provider/resume effect, then take the existing lifecycle and runtime turn gates.
  Revalidate global enablement, same-work ownership, archive/project eligibility and owner closure
  inside the admission transaction/lease held through the provider frame. Busy/claim/capacity
  deferrals preserve the due intent without spending task start attempts. Report policy-read and
  claim-write errors. A failed read of the winning claim returns that exact unstarted claim to the
  due sweep with `store_failure`. A confirmed unavailable owner uses the `owner_unavailable` hold.
  Ordinary task runtime budget and room opening admission remain authoritative.
  Before resuming a stopped borrowed task, atomically reserve its existing assignment as a woke
  runtime under that same budget. Created/woke assignments retain their already reserved slot;
  capacity deferral changes neither ownership nor the task's start-attempt allowance.
- **R41 (implemented 2026-10-11)** — For an unowned conversation, use the existing activation registry with a
  `quota_continue` kind and a code-owned instruction to continue the quota-interrupted work from
  existing history without replaying already executed operations. It carries no transcript or
  copied task payload and is not user-authored text. For owned work, its domain authorizes and
  starts the continuation through the current task/pipeline/room activation and lifecycle seams;
  a generic quota activation cannot bypass that owner. The durable intent stores only the
  exact source identity needed to authorize this handoff, not a replacement work graph.
- **R42 (implemented 2026-10-11)** — Task quota settlement retains the exclusive assignment, assignee and
  work-context membership, separates quota waiting from generic unexpected interruption and
  records no result. Establish a durable quota-specific owner pause/eligibility mutation before
  generic error settlement; task/run/room recovery must recognize that marker rather than clearing
  assignment or failing/replacing the opportunity as a generic crash. Wake uses existing
  continuation admission; a resume keeps the frozen session
  and current runtime identity. Pipeline recovery preserves the current run/stage/coordinator
  assignment and closure revision; it supplies no blocked-result answer and cannot use fresh-agent
  Retry. Think Tank recovery remains owner-controlled: retain the room/member/phase/opportunity,
  preserve the old attempt/token/staged disposition as immutable history, and authorize a linked
  continuation attempt with its own token, generation and executing turn through the existing
  guarded room admission. The new turn re-reads current room state and uses its own read/submission
  authority; it cannot silently adopt or publish the old failed attempt's staged disposition.
  This narrow quota authorization keeps failed-opening/judge recovery on the same agent rather
  than using any fresh-agent retry. Do not charge allowance or publish on quota.
  Already published, withheld or completed opportunities are never re-executed;
  only any genuinely unfinished continuation/settlement is eligible. All phases, concurrent
  openings, private room-owned work and room-backed pipeline stages join the same quota contract.
- **R43 (implemented 2026-10-11)** — Cancellation and admission share a revision/attempt compare-and-swap.
  Wire FS-01.R43 invalidation through the existing successful human-input/lifecycle/owner-control
  seams; an old callback cannot cancel or renew a later episode. A Stop that ended the process
  invalidates the captured schedule even when its journal release is still pending or the
  requesting client has gone; a refused Stop keeps it. Manual actions reserve only the
  affected agents and owner, including an automatic continuation's pipeline parent; unrelated
  Stop/group controls remain available during provider startup. Global disable and automatic
  admission retain one policy ordering through the provider boundary. Startup establishes the durable
  quota-ownership exception before normal task/run/room recovery, then checks bounded pending/
  claimed intents after ordinary runtime orphan reconciliation. Generic recovery cannot clear
  a preserved assignment or mark its quota-held opportunity as an unrelated failed turn.
  Resumption adopts a new execution tuple under the same quota episode; subsequent callbacks
  must match that tuple, never the superseded runtime generation/turn. A claim with no
  provider effect can be readmitted; a claim whose provider delivery cannot be corroborated is held
  for attention, never replayed. A new quota failure with a new future reset updates the next
  intent; non-quota/start failures hold, and repeated old/past times cannot create immediate loops.
- **R44 (implemented 2026-10-11)** — Append FS-01.R45's exact sentence through the common per-agent transcript
  writer as a Chuck-owned `notice` only after actual continuation is corroborated by provider
  progress or successful completion, not merely `StartActivation` returning or a scheduled tick.
  Progress is a valid root assistant delta or tool execution from the newly admitted continuation's
  exact generation/turn/episode; notices, session metadata, retry warnings and stale/child events
  do not qualify. A successful empty provider completion may qualify under that same ownership.
  Commit the source receipt before publishing the notice, with one stable continuation-attempt
  key checked against durable transcript history on recovery so a crash between append and
  acknowledgement cannot duplicate it. After transcript fsync, update ordinary session metadata
  counters and acknowledge that key in one SQLite transaction, for live and stopped writers alike;
  stopped repair reconciles session counters from the durable transcript before acknowledging an
  already-appended notice, including one indexed by an older live writer before a crash. Failed/uncertain
  append remains recoverable without re-running the provider turn. Commit terminal success and
  its notice key together. Repair can supply the key for older exact success receipts, including
  those held as uncertain on restart. An outstanding progress notice survives a hold, cancellation,
  or episode replacement. Only the current exact successful continuation settles interrupted input.
  Startup and the task tick visit bounded pages and advance the cursor even when an append fails.
  Ordinary notice projection keeps
  it out of assistant previews and search text, and replay in desktop/Archive/phone uses the shared
  event reducer.

Implementation: bounded dispatch, owner transitions, startup recovery and controls live in
`internal/server/quota.go`, `quota_controls.go`, `quota_dispatch.go`, `quota_notice.go`,
`quota_continuation_settlement.go`, `quota_turn_settlement.go`,
`internal/server/server.go`, `internal/server/sessions.go`, `internal/server/config_handlers.go`,
and `internal/state/quota.go`, `quota_admission.go`, `quota_controls.go`, `quota_owners.go`,
`quota_projection.go`, `quota_notices.go`, and `quota_success.go`; ordinary and Think Tank
activation kinds are registered in `internal/state/activations.go` and
`internal/runtime/activation_kinds.go`. Regression coverage is in `internal/server/quota_dispatch_test.go`,
`quota_notice_test.go`, `quota_http_test.go`, `quota_controls_test.go`,
`internal/state/quota_test.go`, `quota_room_test.go`, `quota_controls_test.go`,
`quota_notices_test.go`, and `internal/runtime/quota_test.go`. Current providers do not
supply a verified reset time, so due-time dispatch has no provider-driven schedule until FS-01.A28.

- **R45 (implemented 2026-10-17) — Reset waits and quiet checks share the quota intent and dispatcher.** For
  FS-01.R48–R51, extend R39–R44's existing due query, eight-slot cap and claim path with an internal
  `next_action:continue|check`. A verified reset schedules `continue` at reset plus 60 seconds;
  an unknown reset schedules `check` at observation/completion plus one hour with `reset_at` null.
  Never fabricate a reset to pass scheduled-state validation. Apply Auto continue, same-work owner,
  archive/project and lifecycle eligibility before either effect. A busy or unavailable-capacity
  deferral creates no provider check and spends no allowance.
  Check admission shares continuation's side-effect-free owner, busy and capacity predicates;
  it holds the existing lifecycle/archive guards through admission, then revalidates owner and
  task capacity in the allowance transaction. Checking never converts a borrowed task claim or
  reserves an original-work runtime. Release these guards before the isolated request.
  Explicit non-renewing credit/plan/spend-cap errors hold for manual action, whether first observed
  on the interrupted turn or on a
  later check (`unknown_reset`, `continue`, no due time); promotional upgrade alternatives alongside a valid
  reset do not become false intervention requirements. Do not activate pre-upgrade unknown rows,
  reuse cancelled records, create replacement tasks/agents, coalesce accounts heuristically or add
  a separate scheduler. Preserve held follow-ups and owner quota markers throughout checking.
- **R46 (implemented 2026-10-17) — A check grants one current continuation, never owner completion.** Persist a
  check attempt token and increment `checks_started` once, before spawning its isolated provider
  process; allow at most six per recovery chain. Startup/model/configuration failure, timeout or
  unsupported isolation holds with a declared reason; terminal quota without a reset schedules one
  later check, while applicable future reset evidence can switch to `continue`. Same-profile probe
  evidence is explicitly authorized evidence for this recovery chain under TS-04.R97, not an
  observation from an arbitrary different agent. A renewed terminal quota failure from the exact
  admitted continuation retains the chain and remaining allowance even if its failure ID, episode
  ID or runtime generation changes. Accepted human supersession or successful actual continuation
  ends the chain; partial progress, fresh failure IDs and restart do not replenish it.

  Do not hold global config/owner/lifecycle locks during the isolated model check. Cancellation,
  disable and owner controls must remain responsive and invalidate its token/context. After a
  successful check and cleanup, reacquire the existing admission guards and revalidate policy,
  exact chain/episode/revision/token, original work and source selection before calling R41–R42's
  ordinary continuation path. No other pending work may consume this authorization, and no
  continuation is admitted from a stale or failed check. Check success alone neither clears the
  quota block nor writes notices, results or room/task allowance. Keep it distinguishable from
  `provider_started`, which continues to mean the original-work provider boundary. If the claim
  cannot be read during admission, defer the exact unstarted claim without charging allowance.
  Read the started check receipt within the allowance transaction so a failed read rolls back
  the charge. If the checked continuation immediately returns quota with no new reliable reset, hold
  `check_ready_but_quota` rather than run repeated probes and failed wakes. Actual continuation progress
  still uses R44's receipt/notice path with FS-01.R50's honest wording for new notices.
  A failed settlement read or write leaves the completed outcome with a bounded in-process
  owner. The cleanup sweep retries settlement against the exact started attempt and current
  revision without rerunning the check or spending another allowance. Cancellation or replacement
  revokes that outcome. A restart uses R47's interrupted-check recovery.
- **R47 (implemented 2026-10-17) — Recover checks without confusing them with work delivery.** Keep a check's
  process/session/cwd cleanup under one owner, bounded by TS-04.R97. Persist its session reference
  before prompting, and retain at most one pending cleanup reference per conversation. Prompt
  refusal after session creation still retains the known ID for disposal. A late cleanup receipt
  preserves cancellation and any successor's started operation or existing receipt. If a disposal
  succeeded but its receipt could not be cleared, the in-process sweep retries the receipt write.
  A failed cleanup holds further checks/continuation and exposes `check_cleanup_failed`; cleanup only
  closes/deletes that recorded probe, never loads it or scans unrelated native histories. On
  restart, an unstarted claim is readmittable under R43; a started check consumes its recorded
  allowance, cannot supply a recovered positive authorization, and becomes `check_interrupted`
  after bounded exact-session cleanup. A lost session-create response has no guessed cleanup id
  and remains needs-attention. Existing uncertain original-work delivery remains `uncertain_delivery`
  with no automatic replay. Child-process stdin closure and normal adapter disposal plus the
  active check's cancellation/timeout teardown close process resources; never equate bare PID
  existence with ownership. Cleanup references remain after cancellation until resolved, without
  reviving the cancelled intent. Clearing an old probe reference from an unstarted claim returns
  that check or continuation to the due sweep in the same write. If the check or provider turn
  has already started, cleanup preserves its claim for settlement. Independent records continue
  dispatching when one cleanup fails.
  Each bounded cleanup sweep advances a stable agent-key cursor past every selected row,
  including in-flight, cooldown and failed references, and wraps after reaching the end.
  Per-reference backoff remains in force; later references cannot starve behind a failed batch.

- **R61 — retired 2026-10-30:** unshipped session-reset preliminary check replaced by R62.
- **R62 (implemented 2026-10-30) — Recovered error times feed ordinary continuation scheduling.** For
  FS-01.R55/R57, normalize TS-04.R105/R107 evidence through R39–R47's existing owner settlement
  and recovery intent. With Auto continue enabled, use `reset_at` for the accepted provider
  target, `due_at = reset_at + 60s` and `next_action:continue`, including a session reset beside
  a monthly spend limit. No preliminary isolated request, new field, migration, reason code,
  task, agent or scheduler is needed. Reuse existing API/banner projection and cancellation.
  At admission revalidate current policy, same unfinished owner, generation/episode/revision,
  archive/project and runtime capacity under R40–R43. A target that becomes due during ordinary
  settlement may be admitted once after the buffer; never reinterpret it as tomorrow because
  processing was delayed. Duplicate or cancelled observations must not rearm the episode.
  Another terminal quota refusal follows the existing fresh-target/unknown-reset policy and
  recovery-chain allowance; stale or unchanged target evidence cannot generate an immediate
  retry loop. Explicit spend intervention without a usable future target remains manual.
  Existing unknown-reset isolated checks, cleanup, owner protection, restart and uncertain
  delivery rules remain unchanged. No historical error scan or automatic rearming on upgrade.

### 2.3 Timed arms and recurring schedules (implemented 2026-10-23)

- **R54 (shipped 2026-10-23) — Time is due-work on the existing tick, not a timer service.** FS-16.R51–R58
  extend R1/R3: the existing two-second dispatcher tick (`runTaskDispatcher`) gains two indexed due
  queries, time arms and active schedules, each ordered by due instant and stable id and bounded to
  `taskDispatchBatch` per pass. No goroutine, `time.Timer`, or sleeping wait per arm or schedule,
  no second scheduler, and no full-graph sweep. A due row is resolved by its own compare-and-set
  transaction; a lost tick or bus notification only delays it (R2). The clock is read through
  the store's existing `timeNow` seam so tests drive due work, lateness, and daylight-saving
  transitions deterministically.
- **R55 (shipped 2026-10-23) — A time arm is an ordinary arm with a due instant.** `task_arms.kind` gains
  `time` with `due_at` (UTC instant) and `on_time_only`. Due resolution reuses `resolveArms`, so
  satisfying the last arm advances `armed → ready` in the same transaction (INV §5). Observation
  `now − due_at ≤ 5 min` satisfies the arm. Later observation with `on_time_only` marks it
  `unsatisfiable` with the attention reason "missed start time" and parks the task through the
  existing R8 path, in the same transaction; without it the arm is satisfied and the task's `late_start` is set. Re-arm (FS-16.R23)
  may replace a missed time arm with a future one. Creation rejects a second time arm, a `due_at`
  not after the creation instant, or an unparseable time with `validation`.
- **R56 (shipped 2026-10-23) — Wall-clock input is resolved once, in the server's zone.** HTTP and MCP accept
  a one-time `start_at` as RFC 3339 with an offset, or as offset-free `YYYY-MM-DDTHH:MM` interpreted
  in the server process's `time.Local`; the stored instant is UTC. Schedule rules store wall-clock
  `HH:MM` times and calendar dates, never instants, and each occurrence is computed in `time.Local`
  when it is due. The pending occurrence is also stored by name (`next_due_wall`, its date and rule
  time), so the first due pass in a process rebases it to that zone: after a restart in another
  zone it occurs at its wall time there, and no handled occurrence is replayed or recounted. Go's `time.Date` does not define which result it returns for a skipped or repeated
  wall time (`go doc time.Date`), so occurrence computation must not rely on it: a skipped time
  resolves to the first valid minute after the gap, and a repeated time to its earlier instant.
- **R57 (shipped 2026-10-23) — A schedule is one durable row that advances by compare-and-set.**
  `task_schedules` stores the FS-16.R53 template, the R54 rule, `on_time_only`, creator
  provenance (R20), `state` (`active` | `paused` | `finished`), `pause_reason`, `next_due_at`
  (indexed for `state='active'`), `occurrences_elapsed`, the last occurrence summary, and a
  monotonic `revision`. One transaction handles a due schedule. It enumerates every elapsed
  occurrence up to `now`, bounded by the rule end and a fixed per-pass cap. The latest occurrence
  that is on time, or late with `on_time_only` off, creates one task. Every other occurrence is
  recorded as missed. The transaction adds every enumerated occurrence to `occurrences_elapsed`,
  sets `finished` when the end is reached, and advances `next_due_at` under the observed revision.
  Task creation and schedule advancement commit together, so a crash produces neither or both
  and no occurrence is created twice (FS-16.R58, INV §15).
- **R58 (shipped 2026-10-23) — Occurrence tasks are ordinary tasks with schedule provenance.** `tasks` gains
  `schedule_id` (empty when none) and nullable `scheduled_for` (logical references without
  cascade, R16) and `late_start`. The template was validated by the same checks as a task create
  (R23–R24, FS-16.R50) when the schedule was created or edited; the due transaction writes the
  occurrence through the shared task-row writer with zero arms and the template attachments, so it
  becomes `ready` at once and waits for capacity or the per-agent claim like any other
  (FS-16.R55). Its creator authority is the
  schedule's creator: that person or agent may cancel it exactly as they could a task they created
  (FS-16.R24). Deleting a schedule deletes its row and template attachments only.
- **R59 (shipped 2026-10-23) — An unavailable target pauses the schedule in the due transaction.** Before it
  creates an occurrence task, the due transaction checks the same target and project eligibility
  that task creation checks. An archived or deleted existing-agent target, or an archived or deleted project,
  sets `paused` with `pause_reason` in place of creating the task. That occurrence is counted as
  paused, and the dashboard attention count includes the paused schedule. The pause lands when the
  next occurrence comes due, not when the archive happens, so archiving needs no new fan-out.
  Resume revalidates the target, counts the occurrences passed while paused, and sets `next_due_at`
  to the first occurrence after now without replaying any. Edit replaces the template and rule
  under the revision, keeps `occurrences_elapsed`, and recomputes `next_due_at` from now.
- **R60 (shipped 2026-10-23) — Schedules use the existing authority and surfaces.** HTTP adds schedule create,
  list, read, edit, pause, resume, and delete under R14. The existing `/mcp` server adds
  `create_schedule`, `pause_schedule`, `resume_schedule`, and `delete_schedule` under R13. Their
  target selector, launch inputs, attachments, and refusal codes match `create_task`; pause, resume,
  and delete refuse `not_creator` for a schedule the caller did not create and for an unknown one,
  so the two are indistinguishable. `create_task` and HTTP task create/re-arm gain
  optional `start_at` and `run_only_on_time` (default true). A `schedule_update` SSE event follows
  each committed schedule change with `{schedule_id, project, revision, state, pause_reason}` (R11). Rules
  have no product count limits. The only checks are well-formedness: at least one time, distinct
  `HH:MM` values (at most 1440 per day as a result), N ≥ 1, and an end not before the start. R54's
  per-pass batch and R57's per-pass enumeration cap only pace processing, and a schedule left
  behind by a cap catches up on later passes.

- **R63 — Inline and explicit assignment reads share one projection.** For FS-16.R60–R61,
  factor the current `handleGetAssignedTask` projection into a shared service over `internal/state`;
  do not duplicate instruction, attachment, wait-change or pipeline builders in the runtime.
  The tool resolves its caller as today. Turn preparation resolves the claimed task/attempt,
  actual live generation and turn server-side, then builds the same assignment facts for that
  execution. Preserve the existing lookup/result schemas and tool authorization. One renderer
  preserves the fresh-launch leading-command route but starts existing-agent assignments and all
  continuations with a short code-owned attribution/continuation heading before their verbatim
  instruction, so provider-native dispatch does not newly consume that instruction. A separate,
  escaped Chuck assignment-context block supplies remaining fields without generic procedure or
  another copy of the instruction. Attribution distinguishes assignment authors from human input;
  text and supplied handles never grant authority. Keep attachment bodies and detailed child
  transcripts/results behind their existing bounded reads. `get_assigned_task` remains a refresh
  path, not a mandatory step before acting on a delivered assignment.

- **R64 — Confirm the admitted execution before provider tools can run.** Extend the
  existing claimed-turn preparation/pre-submission seam, not a parallel dispatcher or handshake.
  After lifecycle, Edit, quota and turn admission and successful assignment preparation, bind the
  exact task, existing start-attempt id, actual runtime generation and claimed turn id through
  the state-owned confirmation transaction. Set `execution_handle` from that attempt and record
  `execution_turn`; establish applicable pipeline-owner binding, run activation and coordinator
  release in that same transaction before exposing the prompt to the provider. A failed or stale
  binding rolls back task confirmation, submits nothing and follows existing failure/deferral
  cleanup. Remove the post-provider-goroutine confirmation race; do not confirm merely because
  a task was queued or a runtime process launched. Confirmation means an assignment staged in an
  admitted live turn, not provider acknowledgement or completed work. A later transport failure,
  Stop or Cancel uses the existing interrupted/cancelled/cleanup rules. No new task state, handle
  species or schema is introduced. Restart and retry retain the same assignee and existing claim-
  specific uncertainty policy; a newly admitted execution uses its new attempt's handle.

- **R65 — Preparation is current, bounded and generation-fenced.** Reuse TS-01.R45's
  turn gate and preparation path across launch, existing/wake, retry, yielded wait and task-owned
  quota continuation. Rebuild the current assignment/observed changes/pipeline facts for each
  admitted execution; a continuing turn of the same execution retains its valid handle. Never
  copy a queued or previous-execution envelope. Preserve pending human input's separate receipt,
  event, attachments and late claim in `appendQueuedAssignmentInput`; preserve inline mail's own
  attribution and delivery settlement. The payload-free activation row remains only a signal.
  Bound assignment construction by existing admitted field/count maxima, including JSON/UTF-8
  worst-case expansion: ordinary instruction 16,000 runes, 32 attachment descriptors, 64 watched
  changes and the existing bounded pipeline assignment/step projection. Encode an explicit finite
  derived byte ceiling and guard its derivation with maximum legal Unicode/escaping fixtures;
  do not reuse mail's smaller byte allowance, silently clip required fields or reduce existing
  legal authoring limits. Code-owned values with no authoring limit (ids, states, attention
  reasons) receive a stated allowance of 1,000 escaped runes each; a rendered turn over the
  ceiling is refused through the start-failure path. The prepared envelope lives only for its turn and its existing transcript
  representation; no additional retained snapshot/store or delivery log is added. Read/validation
  failure sends nothing and logs bounded task/attempt/generation/operation/reason identifiers,
  never payloads. Extend dispatch, turn, wait, pipeline and quota tests for immediate callbacks,
  stale executions, failure injection and maximum legal payloads (FS-16.A42–A44).

## 3. Interfaces & data shapes

**Timed-start additions (R54–R60, implemented 2026-10-23):**

```text
task_arms: + kind 'time', due_at?, on_time_only INTEGER; partial index (due_at, arm_id)
           WHERE kind='time' AND state='unsatisfied'
tasks: + schedule_id (''), scheduled_for?, late_start INTEGER NOT NULL DEFAULT 0
task_schedules: schedule_id PK, project, display_name, instruction, target_kind, target_agent_id,
           role, backend, model, effort, fast, group_name, rule_json, on_time_only, state
           (active|paused|finished), pause_reason, created_by_kind, created_by_agent_id,
           created_by_generation, next_due_at?, occurrences_elapsed, last_occurrence_at?,
           last_disposition (created|missed|paused), last_task_id, revision, created_at,
           updated_at; index (state, next_due_at, schedule_id)
rule_json: {start_date YYYY-MM-DD, times [sorted HH:MM], frequency (daily|weekdays|weekly|
           every_n_days|every_n_weeks), weekdays [mon..sun], interval, end_kind
           (never|count|until), end_count, end_date} — internal/recurrence.Rule
task_schedule_attachments: (schedule_id, context_ref_id) PK, label, description; cascade
HTTP: GET/POST /api/schedules?project=, GET/PUT/DELETE /api/schedules/{id},
           POST /api/schedules/{id}/pause|resume; PUT replaces the template under `revision`
schedule JSON: the row above with `rule`, `rule_text` (the rule in words), `run_only_on_time`
           and `attachments`
create_schedule: display_name, instruction, to | role/backend/model/effort/fast/group, rule,
           run_only_on_time?, attachments[]
pause_schedule | resume_schedule | delete_schedule: schedule_id
create_task / HTTP create, rearm: + start_at?, run_only_on_time?
SSE schedule_update: {schedule_id, project, revision, state, pause_reason}
           | {schedule_id, project, deleted: true}
```

One forward-only migration adds these columns and tables with non-null defaults for existing rows;
existing task shapes, tools, and routes keep their fields.

**Planned additions (R25–R37; stop/resume confirmed 2026-09-12):**

```text
task_lineage: task_id PK, parent_task_id?, run_id?, stage_index?, stage_attempt?, project
task result: task_id, immutable outcome/summary/details/checks/outputs{}, lineage tombstone
task execution: existing assignment + execution_handle, continuation_pending, pending_yield,
                wait_version, resume_needed, runtime-release ownership separate from assignment
task_waits: (waiting_task_id,wait_version,source_task_id) UNIQUE, after_revision
task cleanup intent: effect_key, phase, failure_count, first_failure_at?, next_retry_at?, last_error?
create_task: existing fields + replaces_coordinator_task_id?
list_tasks: optional parent_task_id, cursor, limit; server-derived permitted scope
get_task: task_id; bounded result and provenance, including deleted-result tombstone
retry_task: task_id, expected_revision
rearm_task: task_id, expected_revision, arms[]
wait_for_tasks: execution_handle, observations[{task_id,after_revision}]
report_task_result: outcome, summary, details?, checks?, outputs?, execution_handle?, execution_turn?
get_assigned_task: existing fields + execution_handle, execution_turn?, stage?, inputs{}, output_declarations[],
                   prior_results[], observed_changes[], continuation_reason?
observed_changes[] (R53): task_id, after_revision, revision, state?, outcome?, summary?,
                   attention_reason?, deleted?, changed
```

Reads page oversized collections; task ids/handles select records but never grant access. The
runtime-only activation instruction remains a fixed request to read the current assignment. No
general event stream, arbitrary condition expression, automatic task graph or child workflow DSL.
New refusal codes include `wait_conflict`, `assignment_stale`, `scope_closed`, and
`pipeline_control_required`; they are classified once under FS-17. Existing task creation and
ordinary HTTP routes keep their shapes; added fields are optional where compatibility requires it.
Result registration for a pipeline run remains distinct from its stage task's own result.

**Durable rows** (`internal/state`, one forward-only migration):

- `tasks` — `task_id` TEXT PK, `project`, `display_name`, `instruction`, `target_kind`
  (`agent` | `launch`), `target_agent_id` nullable, launch fields (`role`, `backend`, `model`,
  `effort` declared exactly `TEXT NOT NULL DEFAULT ''`, one forward-only migration adding it with the same
  non-null empty default the other effort columns use; empty means the launch composer resolves the
  level as it does for an unrequested one, FS-16.R27. The column is never nullable, because task
  reads scan it into a non-null string and a `NULL` would fail that task's read, so a later
  migration or repair keeps the `NOT NULL DEFAULT` shape a schema assertion pins),
  `state` (`armed` | `ready` | `starting` | `running` | `interrupted` | `finished` |
  `dependency_failed`), `outcome` nullable (`success` | `failure` | `blocked` | `cancelled`),
  `outcome_source` nullable (`agent` | `person`), `outcome_summary`, `outcome_details`,
  `attention_reason`, `created_by_kind` (`person` | `agent`), `created_by_agent_id` nullable,
  `created_by_generation` nullable, `assigned_agent_id` nullable, `assigned_generation` nullable,
  `runtime_claim` nullable (`created` | `woke` | `borrowed`), `pending_release` INTEGER,
  `start_attempt_id` nullable, `start_attempt_count` INTEGER, `ready_at` nullable, `ready_order` INTEGER,
  `start_claimed_at` nullable, `revision` INTEGER, `created_at`, `updated_at`, `started_at` nullable,
  `finished_at` nullable.
  `ready_at` records the display timestamp. A durable ordinal is allocated in the same transaction
  that inserts or freshly readies a task. The dispatcher pages by that ordinal across restarts, and
  a deferred start keeps its ordinal. Migration preserves legacy ordering by `ready_at` and task ID
  where timestamps tie. `runtime_claim` decides both slot accounting
  and whether finishing stops the agent; `pending_release` marks a recorded result whose stop and
  release its reporting turn has not yet completed (R19). A partial unique index over
  `assigned_agent_id WHERE state IN ('starting','running')` enforces exclusive assignment (R18).
- `task_arms` — `arm_id` TEXT PK, `task_id` FK cascade, `kind` (`work_result` | `signal`),
  `source_kind` nullable (`task` | `pipeline_run`), `source_id` nullable, `satisfying_outcomes`
  (bounded closed-vocabulary set), `signal_name` nullable, `state` (`unsatisfied` | `satisfied` |
  `unsatisfiable`), `satisfied_at` nullable.
- `task_attachments` — `(task_id, context_ref_id)` PK, `task_id` FK cascade, `context_ref_id` logical
  reference, `label`, `description`, `created_at`.
- `work_results` — `(source_kind, source_id)` unique, `outcome`, `raw_label`, `summary`,
  `recorded_at`. Immutable once written.
- `activations` — gains nullable `source_id`, plus a partial unique index on
  `(agent_id, source_id) WHERE state='pending' AND kind='dependency'`.

**MCP tools** on the existing `/mcp` server, all with server-derived caller identity:
`create_task`, `get_assigned_task`, `report_task_result`, `cancel_task`. `create_task` gains an
optional `effort` argument beside `role`, `backend`, and `model`; supplying it together
with `to` returns `validation`, as does a backend, model, or effort the catalog rejects at creation
(FS-16.R27, R28). Stable outcome codes include
`task_not_found`, `not_assigned`, `not_creator`, `already_reported`, `invalid_outcome`,
`invalid_state`, `retry_requires_rearm`, `dependency_cycle`, `target_ineligible`, and `validation`; an
unauthorized task and an unknown task are indistinguishable.

**HTTP** (added to the TS-03 route inventory): create, list, and read tasks; record a person result
(FS-16.R22); cancel, retry, re-arm, and delete a task; and fire a project-scoped signal. Every task
object carries the derived boolean `retry_eligible` (R22) beside its stored fields. A refused arm
graph or task state carries a typed `error.details.code` — `dependency_cycle`, `unusable_source`,
`invalid_state`, or `retry_requires_rearm` — that clients translate rather than showing the message.

**SSE**: `task_update` with `{task_id, revision, state, outcome, attention_reason}`, or
`{task_id, deleted: true}` after a deletion (R11).

## 4. Invariants

- **INV §1** — a stop, resume, switch, archive, or restart boundary must reset or republish this
  plane's derived state; a task's view of its agent is re-derived after the boundary, never assumed.
- **INV §2** — one canonical result-acceptance path (R7), one launch/resume/stop seam (R6), one
  activation executor (R5). Any second implementation of these is a defect.
- **INV §4** — the per-launch MCP registration and the exclusive lifecycle claim are torn down on
  every exit path through one generation-scoped teardown. Durable task membership and the runtime
  claim are deliberately *not* in that set: they outlive a runtime by design (R12), and writing
  teardown against them would revoke authorization that a stop and resume must preserve.
- **INV §5** — `armed → ready` and `ready → starting` are atomic claims, never check-then-act, and
  admitting a task against the budget takes its slot in the same statement that grants it (R4, R17).
- **INV §7** — the startup sweep and evaluation isolate per-task failures rather than aborting or
  amplifying (R15).
- **INV §8** — task state, outcome, and attention reason reaching the UI are bounded and
  in-vocabulary; a failure to start always surfaces rather than leaving work silently armed.
- **INV §9** — any in-memory index of armed work or slot accounting reseeds lazily from the durable
  rows on first use and is never treated as authoritative. Liveness is weaker than it looks here in a
  specific way: after a restart there is no live-registry or pid answer to "did this runtime survive
  and is it still holding the assignment", so recovery must not ask it and must resolve a `starting`
  row from the durable record alone (R15).
- **INV §15** — the durable transition commits before the launch, resume, prompt, or stop it
  authorizes, and no retryable error is returned after an irreversible effect (R4). A recorded result
  commits with its pending release before the reporter is stopped, so the claim is never released
  ahead of the effect it authorizes and recovery can always finish an interrupted release (R19).

## 5. Deviations & open decisions

- **Inline task delivery (planned):** R63–R65 specialize R4/R5/R53's model-read/confirmation
  timing only. Durable activation rows, admission, lifecycle claims, wait records, result acceptance
  and recovery policies remain authoritative. TS-01.R52 explicitly permits assignment data in
  the prepared prompt without putting it in the activation record. No transport receipt is assumed.

- **Task-backed pipeline replacement.** R25–R37 extend this plane under FS-14.R61–R77 and
  FS-16.R30–R38. They replace R7's separate pipeline acceptance transaction, R8's prohibition on
  pipeline/task coordination, R13's no-query surface, and R18's starting/running-only assignment
  index. They specialize R4/R6/R15/R17/R19 for unfinished waits while preserving normal task result
  and release semantics, and extend R16 for retained result/lineage tombstones. Acyclic task arms
  remain unchanged; the old result-only-convergence and no-query exclusions below end when the
  replacement ships. Runtime continuity is confirmed in FS-14 §6. R35 replaces the initial
  manual-first cleanup policy; R37 provides explicit succession. R36's separate coordinator
  awareness protocol is withdrawn for FS-06.R30–R36's mail extension. Deferred mail must not request
  a task continuation or satisfy a task wait by its mere arrival; R29's mail wake applies to waking
  sends only. Mail scope is confirmed in FS-06 §6; TS-01.R31–R33, TS-02.R34 and TS-04.R53
  complete its technical delivery design.

- **The dispatcher's notification path is the ticker.** Arm evaluation runs on the committing event,
  but the admission pass itself is woken only by its two-second sweep rather than by a channel, so a
  newly ready task starts within one tick. Durable rows are the authority either way (R2), and a
  channel is a latency change, not a correctness one.
- **Pipelines converge only at the result layer.** Absorbing pipeline runs into tasks would require
  this plane to grow revisit and back-edge semantics, because a pipeline run is a cyclic walk over a
  frozen template with one active agent, while a task graph is acyclic with real fan-out. R7 and R8
  remove the duplicated result concept without forcing that. Revisit only with evidence that two run
  layers cost more than the cyclic model would.
- **No general condition or query engine.** Arms are a conjunction over registered results and fired
  signals. There is no expression language, no derived predicate, and no agent-facing graph query, so
  this plane cannot become a workflow DSL by accident.
- **The concurrency budget is a resource policy, never a dependency semantic.** Readiness is decided
  entirely by arms; the budget only decides when a ready task is admitted. Nothing about the budget
  may narrow, reorder, or fail a dependency, so a graph's meaning is identical at any budget value and
  the setting can be changed at any time without changing what the graph says.
- **Time-zone changes apply on restart (R56).** Go resolves `time.Local` once per process,
  so moving the Mac to another zone moves future schedule occurrences only after Chuck restarts.
  Stored one-time instants are absolute and do not move. Re-reading the zone on every tick is
  deliberately avoided until a person needs it.
- **No occurrence ledger (R57).** A schedule keeps its elapsed count and last occurrence
  summary. Its created tasks carry `schedule_id`/`scheduled_for`. Missed and paused occurrences are
  counted rather than stored as rows, so a schedule adds no unbounded history or new retention
  policy.
- **The in-process bus stays non-durable.** This plane deliberately does not add an event log or
  replayable stream; durable rows plus a bounded startup sweep are the recovery mechanism (R2, R15).

## 6. Traceability

Anchors: `internal/state/tasks.go` (rows, migration 18, admission, settlement, evaluation),
`internal/state/work_report.go` (the shared vocabulary, limits, and staleness check),
`internal/server/task_dispatcher.go` (admission, starting, turn-end release, recovery),
`internal/server/task_handlers.go` (HTTP and the agent-facing control plane),
`internal/state/pipelines.go` (`registerPipelineRunOutcomeTx`), the `dependency` activation kind on the shared activation primitive; the shared
result-acceptance path with `internal/pipeline`; scoped tools on the existing MCP server in
`internal/messaging`; attached-reference reads through `internal/contextref`; the Tasks view in
`ui/src/features/tasks`.

Projected retry eligibility (R22): `retryEligible` in `internal/state/tasks.go`, pinned against the
verb it describes by `TestRetryEligibleProjectionAgreesWithRetryTask`, and read by the Tasks view in
`ui/src/features/tasks/TasksPage.test.tsx`.
