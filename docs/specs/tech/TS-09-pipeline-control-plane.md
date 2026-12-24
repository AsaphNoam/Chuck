# TS-09 — Pipeline control plane

**Status:** Partial
**Code:** `internal/pipeline`, `internal/config`, `internal/state`, `internal/server`, `internal/messaging`, `internal/cli`, `ui/src/features/pipelines`
**Absorbed:** —

## 1. Scope

This spec owns the native pipeline engine: template representation, durable run/attempt/value state,
exactly-once transition claims, stage assignment/result tools, restart reconciliation, and the
Chucky proposal seam. FS-14 owns visible behavior. TS-01 owns the process and launch boundaries,
TS-02 owns the persistence classes and migration rules, TS-03 owns HTTP/SSE conventions, TS-04 owns
the shared MCP transport, and TS-05 owns the existing same-user local trust model.

The first version is deliberately an in-process sequential state machine. It is not a distributed
workflow service, background job system, arbitrary expression engine, or parallel graph executor.

## 2. Design & constraints

R35–R50 are the shipped replacement for the old stage-agent engine, including the confirmed
2026-09-12 hierarchy and stop/resume decisions. Unmarked requirements describe the shipped engine.

**R1 — One in-process authority.** `internal/pipeline` owns template validation and one
server-resident manager/reconciler. The server process is the only pipeline-state writer and invokes
the manager directly; there is no second daemon, embedded scheduler database, message broker, or
self-HTTP call. Reconciliation is event-driven with a bounded startup sweep as recovery, not an
unbounded polling loop.

**R2 — Templates are versioned configuration.** Pipeline templates are filename-addressed
version-1 JSON under `$CHUCK_HOME/pipelines/{id}.json`, written through the config store's
owner-only atomic-write path. The filename supplies the immutable validated slug id. Reads reject an
unknown version and return per-template diagnostics without making other valid templates disappear.
Create refuses an existing id; update never changes the id; delete removes only the template file.

**R3 — One canonical validator.** Config reads, template CRUD/validation, run start, and
Chucky proposals call the same pure validator. It checks structural limits; unique stage/run-input
and stage-local declaration names; existing roles on template save and run start; input/output
bindings; complete success/failure routes; reachable destinations; final outcomes; and a positive
`max_visits` bound for every stage participating in a cycle. Read/list returns an invalid
hand-edited template with bounded field diagnostics so it remains repairable, while save/start
rejects it before side effects. Multiple stages may intentionally produce the same run-wide value
key so a repair stage can supersede an earlier value. Validation itself performs no process or
database side effect.

**R4 — Runs are immutable snapshots plus mutable state.** Starting a run stores one
canonical template snapshot, run display name, project, goal, declared input values, per-stage
backend/model assignments, and initial transition state in `state.db` before any agent process is
started. Later template/config edits cannot rewrite that snapshot. Run, attempt, report, current-value,
and idempotency records are authoritative machine state; JSON templates and transcripts are not
scanned to reconstruct them.

**R5 — The durable state machine names every side-effect boundary.** A run transaction
records its current stage/attempt, monotonic revision, state, and one pending action such as
`launch_stage`, `await_result`, `await_quiescence`, `stop_agent`, `await_approval`, `resume_blocked`,
or `finish_run`. A compare-and-swap on run id plus revision claims each action once. The claim and
resulting state are committed before process, notification, or next-stage effects; retrying a claimed
operation is idempotent or generation-checked (INV §5, §15).

**R6 — Pipeline launch reuses the lifecycle composition seam.** The ordinary HTTP launch
handler and the pipeline manager call one server-owned launch service that wraps `composeLaunch`,
identity/session persistence, registry launch, rollback, and registration teardown. A pipeline launch
adds an immutable run/stage/attempt association and its assignment prompt; it does not reimplement
role/project/backend/model, permission, credential, environment, MCP, transcript, or cleanup logic.
The association is durable before the process can act and is exposed by session reads through a
pipeline-state join rather than a group/name convention (INV §2, §4, §6).

**R7 — Assignments are deterministic bounded text.** One renderer builds the first prompt
from the frozen goal, stage title/instruction, locally named resolved input values and descriptions,
relevant prior structured results, scope, required result vocabulary, and declared outputs. It clips
each field and the total prompt to documented limits, records a hash/version with the attempt, and
never inserts unrelated transcripts or guesses at file contents.

**R8 — Stage results use the existing scoped MCP identity.** The shared in-process MCP
server adds `report_pipeline_stage_result`. Its arguments contain only outcome, bounded summary,
bounded details/checks, and declared output text. Caller identity comes from the per-launch token;
the store joins that identity to the current run/stage/attempt. A caller with no current assignment,
an old generation, a stopped run, an undeclared output, or an accepted result receives a stable
tool error and causes no mutation.

**R9 — Result acceptance is one transaction.** Accepting a report validates the exact
outcome/output set and the frozen route's destination inputs, then writes the immutable attempt
report, current named values with source provenance, and `await_quiescence` in one SQLite
transaction. The result is visible before the tool returns. A missing destination value rejects the
report without partially installing outputs. The selected route and destination visit bound are
recomputed from the immutable snapshot and claimed with the next-attempt transaction only after
quiescence; blocked has no destination and becomes paused at that boundary.

**R10 — Quiescence is a normalized runtime event, not inferred status.** The server fans
the persisted normalized `turn_end` event to the pipeline manager in addition to the ordinary bus.
Only a matching current attempt that already has an accepted report may cross the quiescent boundary.
`idle`, `done`, hooks, free-form mail, process exit, and transcript text cannot synthesize a report.
The fan-out is direct and lossless to the manager; SSE remains a lossy presentation channel.

**R11 — Advancing is restart-safe and sequential.** After a success/failure report reaches
quiescence, reconciliation claims the transition, stops the reporting agent through the ordinary
idempotent lifecycle path, commits that boundary, then either records an approval pause/final result
or creates and launches one next attempt. A blocked report instead pauses with that same idle agent
available for continuation. At most one attempt per run may own an active agent. A backward route
increments the destination's visit count and pauses with `loop_limit_reached` instead of exceeding
`max_visits`.

**R12 — Recovery actions preserve identity rules.** Blocked Continue stores the new user
text and creates a new attempt record linked to the earlier attempt but associated with the same agent
id. It sends the bounded continuation assignment to that agent when still live and idle, or uses the
shared resume service after restart/inactivity before prompting it. Explicit Retry, launch/crash
recovery, and later loop visits create a fresh agent id. Approval Continue only releases an
already-durable transition. Stop atomically prevents future claims before invoking ordinary
cancel/stop. Concurrent controls use the run revision so one wins and the others return conflict
without duplicate effects.

**R13 — Exit and restart reconcile from durable ownership.** The registry's server-owned
exit callback fans out to both ordinary teardown and the pipeline manager with agent generation and
exit cause. Startup loads every unfinished run and resumes restart-safe launch/stop actions. A run
that was awaiting a result or reporting-turn quiescence is durably paused with a stable recovery
reason and its persisted process is checked/stopped through the ordinary lifecycle/reaper boundary;
malformed run detail is isolated the same way. Startup never treats an empty in-memory registry as
proof that a process is dead and never changes a missing report into success.

**R14 — Deletion separates pipeline records from agents.** Deleting a non-active run
removes its run/attempt/value/idempotency rows transactionally but does not delete agent identities,
session snapshots, transcripts, or archive/index records. Attempt-to-agent references therefore do
not cascade into the existing agent tables. Template CRUD is serialized per store, and existing run
snapshots remain readable after template deletion.

**R15 — Chucky proposals are validated, soft-gated data.** The shared MCP server adds
proposal tools for a model-neutral template draft and a saved-template run configuration. They are
available to a token-bound Chucky-role chat session, call the canonical validator, and return a
canonical payload plus digest and proposal id without saving or starting anything. Before reporting
MCP success, the server commits one content-addressed canonical proposal record to SQLite; a retry of
the same proposal retains one record. The Pipelines UI reads those records as its approval authority,
renders the exact payload, and performs the normal Save or Start request only after a one-time explicit
confirmation. Save and Start are separate; an edited/different digest cannot reuse confirmation.

**R16 — Approval is interaction control, not authentication.** Proposal tools never call
mutating pipeline methods and cannot approve themselves. Template PUT is naturally idempotent; run
start also carries a client/proposal request id with a unique database constraint so confirmation
retries return the original run instead of creating another. A run proposal's request id is its own
derived proposal id: a caller-supplied idempotency key is dropped before the digest, the returned
payload, and the persisted record, so two otherwise-identical proposals cannot return one payload to
MCP while the approval surface holds another and approval cannot replay an older run. This guided path does not claim to stop
a same-user shell process from calling the ordinary loopback API, consistent with TS-05.R3.

**R17 — One publication path follows commits.** Every committed run mutation publishes a
bounded `pipeline_update` containing run id, revision, state, current stage/agent, and attention
reason. The UI refetches detail for full history. Needs-attention and completion notifications use the
existing notification builder and mute pipeline; transition updates do not create notifications.
Restart hydration and reconnect list active runs from SQLite, so missing SSE events do not lose state.

**R18 — Shared-workspace detection stays advisory.** Start-time validation queries active
ordinary agents and runs by project and returns the conflicting ids/names for the UI warning. It does
not lock a project directory, create worktrees, rewrite project configuration, or serialize separate
runs.

**R19 — Bounds are centralized.** Template count/size, stages, declarations, instruction,
goal, value, summary/details/checks, proposal, and list-page limits live in one pipeline limits module
used by JSON config, HTTP, MCP, assignment rendering, and tests. Collection fields are initialized as
arrays/maps at every JSON boundary. Opaque text is stored and rendered as data; it is not treated as a
secret field, filesystem authority, markup, command, or condition expression.

**R21 — Builder sessions remain ordinary Chucky agents.** Create with Chucky
launches the configured `chucky` role through the shared chat launch service with the user's
chosen backend/model and the configured default project. The agent remains visible, transcript-backed,
archivable, and stoppable through ordinary surfaces; its backend/model never enters the template. A
missing role, unusable default project, non-chat-capable backend, or failed readiness check prevents
the builder launch with the ordinary bounded error. The seeded Chucky prompt gains the pipeline
proposal and CLI behavior only when those capabilities ship.

**R22 — The CLI is a thin API client.** `chuck pipeline` subcommands cover template
list/validate and run start/show/continue/retry/stop using the same local REST requests and structured
errors as the Pipelines UI. They do not open SQLite or template files directly while the server is
running, do not contain a second transition engine, and require the dashboard server like other live
control commands.

**R23 — The Pipelines page has no second state authority.** The React surface uses the
shared API client/schema and React Query for template/run/proposal server state. It invalidates
proposal reads after the server publishes a committed proposal update, rather than reconstructing
proposals from ACP transcript tool-result content or a browser-local builder-session pointer. Unsaved
editor form state is local to the page; only template CRUD or an approved proposal writes a template,
and only the run-start endpoint creates a run. CSS selectors, mocks, errors, confirmation pending
state, and navigation ship with the page (INV §8, §10, §11, §13).

**R24 — Per-stage effort is frozen execution data validated at start.** A run's frozen
assignment record gains an optional effort per stage beside its backend and model. Each created
attempt copies that level beside its own backend/model through the same forward-only migration style
and non-null decoding as the rest of the run state (TS-02.R17).
Templates are untouched: effort is a run-time assignment, so the version-1 template schema, its
canonical validator, and every stored template stay byte-identical. Start-time validation calls the
same `internal/config` effort-capability check the manual launch path uses (TS-01.R12) inside the
existing all-or-nothing start validation, so one undeclared level prevents the entire run from
starting and no stage process begins — the rule already applied to an unknown backend or model. Stage
launches, continuation, and recovery read effort from the frozen attempt through the shared lifecycle
services, so a catalog or future assignment edit cannot change an in-flight attempt's level, and a
retried or looped attempt reuses the snapshot's value rather than re-resolving it.

**R34 — Per-stage fast mode is frozen assignment data; what ran is read
from the stage agent.** A run's frozen assignment record gains an optional fast mode per stage
beside its backend, model, and effort, and each created attempt copies that request beside its own
identity through the same forward-only migration style and non-null decoding as the rest of the run
state (TS-02.R17, TS-02.R30). Templates are untouched for R24's reason: fast mode is a run-time
assignment, so the version-1 template schema, its canonical validator, and every stored template
stay byte-identical. Start-time validation calls the same `internal/config` fast-capability check the
manual launch path uses (TS-01.R28) inside the existing all-or-nothing start validation, so one
stage assigned fast mode on a model that declares none prevents the entire run from starting and no
stage process begins — R24's rule, unchanged.

Reporting diverges from effort, and deliberately. The attempt row stores the **request**, which is
what stage launches, continuation, and recovery re-execute so a catalog or assignment edit cannot
change an in-flight attempt. What run supervision and the run snapshot **display** (FS-14.R59) is
the applied fast mode read from that attempt's stage agent (TS-02.R30), because a stage whose live
session did not advertise the option ran at normal speed without failing (FS-09.R55) and a record
repeating the assignment would misreport what the run cost. The applied value is read from the
agent rather than copied onto the attempt so it has exactly one writer (INV §2).

**R25.** After acquiring TS-01.R13's exclusive project-archiving claim, project archive
calls the pipeline manager before changing durable archive state. The manager atomically blocks future
transition claims and stops every active run in that project through its ordinary stop path, then
returns control to the archive service to stop/archive the stage agent. Run start, Continue, Retry,
recovery, and builder launch acquire the shared project start lease before claiming a transition and
hold it through process registration, so none can enter the stop-to-commit window; they reject an
archived project or an archive operation already in progress before a process starts. Restoring a
project does not alter stopped-run state or create a new claim; the person must explicitly start a
new run.

**R26 — A proposal is consumed by its own approved mutation and otherwise
expires by retention.** The durable proposal record is an offer, not a standing action. It is marked
consumed only after the exact mutation it describes commits — the saved template write or the
created run — and a consumed record stops appearing on the pending approval surface while remaining
durable. Consumption is keyed by the same content-addressed id creation used (a run proposal's
request id, a saved draft's recomputed digest), so no proposal id travels through the template or
start API and an approval that fails changes nothing. Consumption follows the durable mutation and
can never undo it; the call that actually consumes a record publishes one proposal update so the
Pipelines page refetches. Proposing the same content again **re-arms** that one record rather than
adding a second or leaving it silently consumed: the id is content-derived, so a transport retry and
a genuine re-proposal are indistinguishable, and both must leave exactly one pending offer. Without
re-arming, an agent re-proposing something already approved would receive success with nothing on
any human surface — the discoverability defect the durable record exists to remove. Unapproved
proposals are bounded by the same centralized limits module
(R19), which retains the newest records and prunes older ones at each write; R32 adds the explicit
decline and delete actions on top of that bound, and this requirement's consumption rule is
unchanged by them.

- **R27** — **The result layer converges with the task domain; the run layer does not.**
  The agent-reportable outcome vocabulary, its bounded summary/details/checks limits, and the
  staleness check are defined once and used by both `report_pipeline_stage_result` (R8–R9) and the
  task report tool; duplicating them is a defect under INV §2. The accepting transaction stays
  domain-owned, because stage acceptance also writes declared outputs into run-scoped values and sets
  `await_quiescence`, which no task has; the shared helper is called inside each domain's own
  transaction (TS-10.R7). A run reaching a
  terminal state registers its normalized outcome in the shared result layer in the same transaction
  that commits that terminal state (FS-14.R34), which is what lets other work depend on a run without
  the scheduler reading pipeline internals. The run layer stays separate on purpose: a run is a cyclic
  walk over a frozen template with at most one active agent (R11, R20), while a task graph is acyclic
  with real fan-out, so absorbing runs into tasks would force the task domain to grow revisit and
  back-edge semantics it does not need. The `await_quiescence` boundary between an accepted report
  and stopping the reporter (R9–R11) is the pattern the task domain follows, and the single
  hard-coded turn-end consumer becomes a shared generation-scoped fan-out serving both domains rather
  than a second dispatch path (TS-10.R19). See TS-10.

- **R28** — **The delegated-agent view is a derived read, not control-plane
  state.** A stage agent may create dependent work (FS-16), and the run page shows those agents
  under the attempt that spawned them (FS-14.R39). The projection is computed per request by
  joining each attempt's non-empty `agent_id`/`agent_generation` and creation-time window against
  assigned tasks in the run's project on `created_by_agent_id`/`created_by_generation`. A task is
  attributed to the latest matching attempt whose creation time is not after the task and before
  the next attempt that reuses that same agent generation, so blocked continuation cannot duplicate
  one agent's tasks under both attempts. The projection is followed exactly one hop and stores no
  projection or pipeline-owned task state. The pipeline manager stays free of task-store knowledge
  — the composition happens at the HTTP boundary, where `Detail` output is joined with targeted
  state reads, so neither `internal/pipeline` nor the pipeline tables gain a task dependency.

  The targeted state read is not `ListTasks`: it returns only the task summary fields TS-03.R29
  names, never loads arms/attachments, and uses a windowed query over the attempt creator windows
  to compute each attempt's newest 20 rows, true total, and distinct running-agent count in one
  result. The partial `(project, created_by_agent_id, created_by_generation, created_at DESC,
  task_id)` index of TS-02.R26 bounds the scan to assigned agent-created tasks for those creators
  instead of all retained tasks in the project. The cap lives beside the existing centralized
  pipeline list/presentation bounds. Query or row iteration failure fails the detail read visibly
  under INV §7; an individual missing agent state
  produces TS-03.R29's honest fallback summary rather than dropping the task or failing the page.

  Stage-agent presentation data comes from one bulk state read, while the targeted delegate query
  joins the same durable identity/running/status sources. When `status.detail` is empty, the composer
  falls back to the attempt result summary for a stage agent or the task outcome summary for a
  delegate, then to a short explicit no-activity label; the selected text is clipped to the existing
  preview bound. This derived block may be stale relative to a later state event, but the frontend's
  normal `state_update` path refreshes an available card in place and `task_update` refetches task
  membership as TS-03.R29 specifies.

  A delegated agent is informational only. It never reports a stage result, never satisfies or
  gates a transition, is not stopped when the run advances or terminates, and cannot change a run
  revision. R20's run monotonicity and the advance rule of FS-14.R7 are untouched, so a stale or
  missing projection can never corrupt run state — at worst a card carries the explicit unavailable
  fallback until a later read or state event can enrich it.

- **R29** — **The awaiting-approval attention state is a derived read on the
  existing fan-out, not a new durable field.** A run whose current stage agent holds an unanswered
  approval (FS-14.R54) is recognized through the same direct server→manager fan-out that already
  carries `turn_end` (R10): the persisted normalized permission-request and permission-resolution
  events for an agent that owns a current attempt are fanned to the manager alongside it, so one
  seam carries every runtime fact the control plane acts on rather than a second parallel channel
  (INV §2). The resulting attention value is **derived**, in the same sense R28's delegated-agent
  view is derived: the run's durable `attention_reason` continues to hold pause reasons only, no
  migration or new column is added, and no run revision, pending action, transition, or agent
  lifecycle is affected by a request being raised or resolved. Run monotonicity (R20) and the
  advance rule are untouched, so a lost or stale permission signal can never corrupt run state — at
  worst the run renders without the wait until the next read re-derives it. The derived value is
  recomputed on detail read and on reconnect hydration, so a joining or reloading tab sees the
  current state rather than a missed edge (INV §1).

- **R30** — **The needs-attention notification for that state is edge-triggered
  and idempotent per request.** Entering the waiting state publishes one bounded `pipeline_update`
  through R17's single publication path and builds one needs-attention notification through the
  existing notification builder and mute pipeline; resolution publishes the clearing update and
  builds none. A repeated or replayed signal for a request already known to be pending produces no
  second notification, so a reconnect cannot restage a toast (INV §5). Because a pending request
  does not survive a process end, restart hydration finds no waiting state to restore and re-derives
  from live runtime ownership rather than resurrecting a stale one (INV §9).

- **R31** — **Report refusals draw their wording from one vocabulary beside the
  retry classification.** The statement a refusal makes about what the attempt still owes
  (FS-14.R53) is produced in the same module that owns the refusal code and its FS-17 retry class,
  so a code cannot exist with a class but no statement, or gain a statement that contradicts its
  class (INV §2, INV §8). The assignment renderer (R7) states the same boundary in the same terms
  from that one source, so the instruction an agent re-reads every turn and the refusal it receives
  cannot disagree — the disagreement between them is the defect this closes. Acceptance remains one
  transaction (R9) and a refusal remains a non-mutation: it changes no attempt, no run revision, and
  no pending action, exactly as today.

- **R32** — **Declining and deleting are proposal-record actions;
  the approval paths are untouched.** Reject and Delete (FS-14.R49) reach the same
  `pipeline_proposals` authority the approval surface already reads, through the conditional claims
  of TS-02.R29 and the routes of TS-03.R36. They are pure record operations: neither writes a
  template, creates or changes a run, launches or stops an agent, touches `pipeline_attempts` or run
  values, nor produces any agent-facing effect — no message, no tool result, and no change to a
  result an agent already received. Because FS-14.R57 makes the durable mutation the winner of every
  race, the template-save and run-start paths keep the shape R26 gives them: they still consume by
  content-addressed id, still carry no proposal id through their API, still commit their mutation
  before marking the record, and gain no pre-check against a decline — the consumption claim simply
  may now overwrite a declined row as well as a pending one. Nothing in this design lets a proposal
  record block, delay, or reverse a mutation a person confirmed, so the ordering needs no
  cross-store transaction and no distributed claim, and the one accepted failure mode is a leftover
  listed offer for content that already exists, which R26's re-arm already resolves on the next
  identical proposal. Retention (R19) is unchanged and stays blind to which state a record is in.
  The surface follows R23: it holds no second authority for declined records, re-reads both
  collections after the server publishes the committed `pipeline_proposal_update`, and derives no
  proposal state from transcript tool results or browser-local pointers.

- **R33** — **Pipeline task launch uses the ordinary run-name group.** The
  controller stores the frozen run display name in each ordinary stage task's
  existing `group` field. The shared task dispatcher passes it to the normal
  launch request, so every run-created standing agent initially appears in the
  same ordinary dashboard group. Task provenance remains the sole authority for
  run/stage association; no read infers membership from a group label.

### 2.1 Task-backed ordered progression

- **R35** (shipped 2026-09-13) — **The pipeline is a cursor over stage tasks, not an execution engine.**
  `internal/pipeline` owns template validation, frozen run inputs, ordered stage selection, approval,
  and final run outcome. `internal/state` owns transactional run/task writes; the existing task
  dispatcher owns every stage/child start, resume, wait, result release, and stop. The pipeline
  controller never prompts or launches an agent itself and never evaluates a child dependency graph.
  It creates the current standing-owner stage task and, under R49, its optional managed coordinator
  child, then observes the standing task's committed result and completed release.
- **R36** (shipped 2026-09-13) — **Version 2 is ordered and model-neutral.** A template contains a standing
  orchestrator role, declared run inputs, and at most 32 ordered stages. Each stage has id/title,
  objective/instruction, input bindings, declared text outputs, optional approval after success, and
  `coordination: standing` by default or `coordination: dedicated` with a child coordinator role.
  This replaces the unshipped `executor: dedicated` spelling: the stage executor is always the
  standing owner. There are no outcome routes, `max_visits`, child DAG definitions, or runtime model
  fields. One validator serves file reads, CRUD,
  builder proposals, and start. Input bindings name run inputs or earlier stage outputs; duplicate
  stage ids, future bindings, missing roles, or runtime overrides for ordinary stages are refused.
  Output value keys have one producer, removing mutable last-writer semantics and repair-loop values.
- **R37** (shipped 2026-09-13) — **One durable stage task per attempt.** Start commits the immutable template,
  project, inputs, standing runtime selection and dedicated overrides, run revision, stage cursor,
  and first task together before any external effect. `(run_id, stage_index, attempt_number)` uniquely
  names a stage task. Only the current stage is admitted; future stage tasks are not pre-created.
  The first stage always launches from the frozen standing spec; admission reserves and records
  its agent id in the run before launch. Once the standing identity is confirmed, later
  stages and its retries target that id; a dedicated agent is never promoted to standing identity.
  An unconfirmed failed launch can release its reservation; a confirmed identity is never silently
  replaced. Dedicated coordination is a managed child task under R49, never another stage assignee
  or another pipeline run. Explicit standing replacement preserves an existing coordinator binding
  and its work instead of creating a duplicate child; original task lineage remains immutable.
- **R38** (shipped 2026-09-13) — **Persistence is task identity plus normal conversation resume.** Successive
  stage tasks use the same confirmed standing agent id and normal session-load/resume seam. They
  retain no process across a task-owned release, require no run-owned runtime lease, and consume the
  same capacity as ordinary tasks when creating/waking a runtime. Waiting follows TS-10.R27–R29.
  Pipeline participation is a durable run/stage/task association, not an immutable agent-to-stage
  row. Active-run orchestrator reservation prevents unrelated task admission; authorized stage
  dispatch and wait continuation use the ordinary lifecycle seam through that reservation. Once the
  run is terminal and cleaned, the reservation ends; historical membership cannot prevent wake.
  The shared resume seam fails a rejected native session load visibly rather than replacing the
  conversation with `session/new` (FS-01.R10, `internal/runtime/chat.go`, Resume). The run keeps its
  stage position and the agent its native identity for an explicit retry or standing replacement;
  a deliberately fresh provider session receives the persisted assignment/results again and is
  never described as successful conversation restoration. No new provider
  capability is assumed and no resume/registration logic is duplicated inside the pipeline.
- **R39** (shipped 2026-09-13) — **Assignments are persisted, bounded handoffs.** Stage task creation freezes
  its objective, named input values, relevant prior report summaries, output declarations, and
  attachment references. Store the renderer version and digest; deliver through `get_assigned_task`
  and the ordinary dependency activation, never a role/system-prompt mutation. The current assignment
  response names the run/stage, task and execution handle, expected outputs, and authoritative prior
  output sources. Large inputs remain bounded pull data: the activation carries only the code-owned
  instruction to read the assignment. Full provider transcripts and the entire template are not
  stage inputs. Standing replacements receive the same durable handoff contract. A dedicated child
  receives the bounded delegated objective, relevant inputs and references, upward report contract,
  standing-owner identity and coordination scope; it is never told to report the pipeline stage.
- **R40** (shipped 2026-09-13) — **One report write, one result.** Extend task result acceptance with an
  authoritative stage-task association inside the same state transaction. Run/stage lineage alone
  never enables the stage branch: only the current `pipeline_stage_tasks.task_id`, assigned to the
  standing identity, qualifies. A coordinator or descendant reports only its own ordinary task.
  Validate current agent,
  generation, execution handle, run revision/current task, outcome and output declarations; on
  success require this stage's declared required outputs. Commit the immutable task result, named
  outputs, `pending_release`, stage closure intent and run projection revision together. The task is
  the sole report authority: no separate pipeline report or success row is written. Failure/blocked
  may retain partial outputs and pauses after cleanup. An invalid report commits nothing. The
  controller advances only after reporting turn-end and all closure releases finish; it never
  treats a child outcome or a lifecycle event as a stage result.
- **R41** (shipped 2026-09-13) — **Progression and controls are compare-and-set transactions.** After accepted
  success and release, either record the configured approval pause or create the next stage task and
  move the cursor in one transaction with a unique task key. Last-stage success commits final run
  success and its shared `pipeline_run` result atomically. Continue releases approval or creates a
  new attempt after failure/blocked, retaining old results and bounded recovery input. Retry an
  interrupted task uses ordinary task retry on its current assignee. Replace first closes the old
  assignment to reports/creation, cancels/releases it, then creates one new task with the frozen
  context and prior work index; it does not reassign a finished task or change task creator history.
  Replacement keeps current-stage descendants owned by the run and manageable by the new
  orchestrator. Run controls use expected revision and request ids; replay cannot create two tasks.
  Generic task controls reject pipeline stage mutations that bypass these transactions.
- **R42** (shipped 2026-09-13) — **Closure fences creation before cleanup.** Stop commits `stopping` and a
  closure revision before stopping any process. Stage completion similarly closes that stage to new
  work. Task creation, admission, wait wake, Retry and Re-arm all check the inherited run/stage
  closure in their write transaction. Cleanup keyset-pages unfinished members, records host-cancelled
  outcomes and release intents through the shared task cancellation helper, and executes existing
  stop/turn-cancel seams. In-flight starts either lose their claim or are immediately released; no
  list-then-stop race can admit escaping children. Cleanup failure retains stopping/finishing with a
  recorded retry schedule governed by TS-10.R35; transient failure resumes automatically. A failed
  post-result cursor transition retains `release_stage_task` with its own bounded controller retry
  record; the shared dispatcher retries only that durable action on TS-10.R35's backoff and exposes controller-recovery
  attention after ten failures. Only persistent/non-recoverable conditions expose human
  attention and a cleanup-only repair control.
  Only completed cleanup permits next-stage creation or terminal `stopped` and
  its shared cancelled result. Immutable completed child results remain untouched. This is lifecycle
  cleanup, not a requirement that every child succeed. Replacement in R41 closes only the old
  assignment, not the stage; generic descendant cancellation does not erase remaining useful work.
- **R43** (shipped 2026-09-13) — **Recovery composes task recovery with the cursor.** Startup first resolves
  task reservations, yield/release intents and stale runtimes under TS-10, then reconciles runs from
  current stage tasks. Missing reports leave interrupted stages paused for explicit Retry; recorded
  reports finish release/closure and can advance once. A settled waiting task remains waiting and
  can resume on its persisted watch; it is not a failed stage. A controller crash after next-task
  insertion discovers that same unique task. Never adopt an orphan, infer success, replay an
  ambiguous in-progress assignment automatically, or restart an already stopped run.
- **R44** (shipped 2026-09-13) — **Run supervision reads task provenance.** Keep Runs/Templates routes and
  existing API/CLI start/show/continue/retry/stop seams, adapting their payloads to version 2. Add the
  explicit replacement control. A run read joins current task state and persisted lineage for stage
  and descendant pages; it does not follow `created_by_agent` across a reused agent's whole history.
  Show the standing stage owner and subordinate coordination contact separately, effective runtime
  settings, their respective assignments, upward child reports versus standing stage outcomes,
  waiting versus interruption,
  accepted outputs, finishing/stopping cleanup and valid recovery actions. UI and API receive the
  same derived eligibility/reason fields. Existing post-commit `pipeline_update`/`task_update` events
  are invalidation hints; REST hydration reconstructs all state after reconnect.
- **R45** (shipped 2026-09-13) — **New history and authorized legacy reset have different rules.** New run
  deletion is terminal-and-cleanup-only and cannot cascade into tasks, work results, lineage,
  context references, or agents/transcripts. Retained runs pin their stage tasks; child deletion
  leaves bounded result/provenance tombstones. For the authorized one-time reset, block legacy
  execution, durably mark unfinished old runs cancelled, resolve their result arms, and stop/reap
  recorded legacy runtimes before removing legacy run/attempt/value/request/proposal records.
  Remove only version-1 template files under the canonical pipeline config directory, using the
  config store's validated paths. A durable reset checkpoint makes filesystem cleanup replayable;
  reset failure cannot enable either old execution or partial new execution. Preserve unrelated
  task history, result registrations, agent sessions and transcripts. This is schema installation
  and targeted reset, not data conversion, whole-home deletion, or a compatibility engine.
- **R46** (shipped 2026-09-13) — **Ship replacement wiring and remove the old engine.** Remove the old
  per-stage launch/reconcile/report paths, route/loop validators and UI, stage-only tool, historical
  pipeline wake veto, and creator-based one-hop projection after a call-site audit. Register new task
  operations on the existing MCP authority; do not depend on the separately blocked direct-action
  transport project. Update builder proposals/preview, UI start/editor/run views, CLI schema/help,
  operator knowledge and seed instructions, mocked API shapes, spec supersessions, and generated UI
  through their existing seams. No legacy mode, parallel task scheduler, cyclic task graph, or
  independent provider-session implementation remains.
- **R47** (shipped 2026-09-13) — **Verify boundaries, not only happy-path orchestration.** FS-14.A35–A44 and
  FS-16.A20–A24 require real serialized tool/HTTP tests, task/run state race and fault-injection
  tests, fake-provider conversation continuity, and rendered start/supervision/recovery journeys.
  Include budget-one nested waiting, Stop versus creation/wake/report, stale report on the same
  agent, replacement context/authority, and reset/deletion isolation. Run TS-06's applicable Go,
  tagged build, UI and spec closure checks once after final implementation. A bounded packaged
  Claude and Codex task→wait→resume→stage-result probe is a required live-provider acceptance gate;
  code inspection/fake providers cannot be labelled proof that real conversation resume works.
- **R48** (shipped 2026-09-13) — **Context report sharing keeps one source.** Preserve the existing friendly
  current-pipeline-report selector and `pipeline_attempt_report` canonical source kind. For new runs
  its immutable locator names the stage task; the context service resolves and renders that task's
  accepted result through the task result store. The share window remains accepted report through
  matching reporting turn-end, and creation still derives source identity from the caller. Existing
  legacy references resolve to honest deleted-source tombstones after reset; no reference is rebound
  to a new report. Keep direct grants, task attachments, bounded reads, and canonical identity rules
  unchanged. This adapts the store seam used by FS-15.R2/R4/R5, not a second artifact service.
- **R49** (shipped 2026-09-13) — **A configured stage coordinator is a managed child, not the owner.**
  In the stage creation transaction, record one optional coordinator child task and its binding to
  the standing stage task, with a unique initial-child key. Only admit that child after its standing
  assignment has been confirmed; no parent-success arm is added. The standing assignment includes
  the child's id and objective and instructs normal delegation/correction through it. The child
  instruction directs final reporting through `report_task_result`, not routine progress mail;
  FS-16.R49's shared task guidance preserves earlier messages for action, coordination risks or
  decisions and deferred delivery when no immediate action is needed.
  The child uses ordinary task dispatch, descendant management, results and waits. At capacity one
  the standing owner yields to let it run; the child may similarly yield to its own workers. Its
  result is delivered upward through durable task observation, not accepted as a stage report.
  Restart/Retry reuses the same child; an explicit replacement or follow-up made by the standing
  owner records its successor binding before dispatch without rewriting old task provenance/results.
  Current coordinator scope follows that explicit binding, never agent names or `executor` metadata.
  Such successor work remains managed beneath the same standing stage ownership; the standing owner
  supplies its context through assignment or ordinary mail, without automatic inbox/history transfer.
  This single optional child is a delegation choice, not a
  template-authored execution graph; all of its internal work remains dynamically agent-authored.
- **R50 — superseded 2026-09-12 by FS-14.R78:** The coordinator-specific update/continuation
  mechanism is withdrawn in favor of durable deferred mail. Normal coordinator responsibility,
  standing intervention authority and explicit ownership changes remain TS-09.R49/TS-05.R22.
  TS-01.R31–R33, TS-02.R34 and TS-04.R53 define mail delivery; no coordinator-only protocol is retained.

### 2.12 Room-backed pipeline stages

- **R51 (shipped 2026-10-08)** — Extend version-2 stage `coordination` with `think_tank` and an optional
  `think_tank` config containing ordered participants `{id,role,limit,may_leave}`, `openings`, and
  `judge_role`. Each participant id is unique within its stage; repeated roles are valid. This kind
  requires exactly one output (implicitly mandatory, no new `required` field), excludes
  `dedicated_role`, and preserves
  `approval_after_success`. Run start adds `think_tank_assignments` keyed by stage id, each with
  `participants` keyed by participant id and `judge`, using the existing runtime assignment shape.
  The canonical validator covers file CRUD, read diagnostics, API/CLI start and builder proposals;
  it rejects missing/extra slots, unknown roles, non-chat settings and unsupported effort/fast values
  before side effects. Defaults normalize absent coordination exactly as before. Frozen version-2
  ordinary templates/runs need no reset or rewrite; older clients receive an unsupported-kind
  diagnostic rather than this stage being treated as ordinary. New collections serialize non-null.
- **R52 (shipped 2026-10-08)** — Keep one stage task/result authority. Extend `pipeline_stage_tasks` with
  execution kind and room binding (unique task→room and room→stage execution), and reserve room setup
  intent/identities plus the binding in the stage-creation transaction before any agent launch.
  Factor `CreateThinkTank`'s existing transaction helper for that caller; both standalone and pipeline
  creation use it. The pipeline-owned task uses TS-10.R38's managed room target and bypasses ordinary
  agent admission. It neither activates nor claims the standing orchestrator and has no coordinator
  child. Reuse server room dispatch/launch/resume; do not create a second room executor or provider
  interface. First-stage rooms require no standing-agent launch; the standing agent is launched on
  the first ordinary stage and reused across subsequent ordinary stages as before.
- **R53 (shipped 2026-10-08)** — Adapt committed judge completion to the common task-result transaction.
  Separate authority validation (ordinary caller/handle versus trusted bound room/synthesis) from
  shared immutable task-result, output, value-projection and closure writes. The room branch checks
  current stage/task/room binding, finalized judge attempt and synthesis entry, open run/stage and
  expected revision in that transaction; no HTTP/MCP caller can supply trusted host authority.
  Write `success`, a bounded host summary, exact synthesis as the single named output and durable
  source room/entry provenance once. Then use existing finishing/cleanup/approval/advance paths.
  Post-commit room completion kicks pipeline reconciliation directly; a bounded durable sweep
  recovers a missed kick. SQLite uniqueness/CAS, rather than callback delivery or SSE, prevents
  duplicate results/advancement. A stopped run cannot accept even a previously published synthesis.
  Until acceptance commits, keep durable `accept_room_output` pending action and the source entry
  binding. Automatic bounded retries follow cleanup-style recovery; persistent/non-recoverable
  failure pauses with **Retry output acceptance**. The existing revision-guarded run `/retry`
  endpoint recognizes this pending action and retries acceptance of that entry only, never room
  judging or ordinary stage execution. No partial result/value or successful outcome is installed.
- **R54 (shipped 2026-10-08)** — Extend the shared closure helper with room obligations. In the Stop
  transaction fence future room claims and commit room-owned cancel intent before external effects;
  cancel matching active room generation/turn only, using the guarded runtime cancellation seam.
  Setup already claimed before Stop is allowed to settle registration, then its newly created idle
  runtime is stopped through normal teardown; unclaimed slots/judge launches are abandoned.
  A newer private turn is never killed. Pending room release/setup effects keep the run stopping
  until settled, with existing bounded cleanup retry. Completed-room stage release never stops
  unrelated private work. Stage/run pin guards room deletion; terminal-and-clean run deletion
  removes only pipeline association/pin and leaves room context, task results and source provenance.
- **R55 (shipped 2026-10-08)** — Project room phase, room id, current actor, failure/recovery eligibility and
  source synthesis in run/task detail through the existing REST/read and invalidation seams.
  Before result acceptance, the run is `running` during setup/discussion/judge or a private-work
  wait, and `paused` for explicit room pause/failure. Output acceptance keeps `running` until
  exhausted/non-recoverable failure pauses it; accepted output follows ordinary `finishing` and
  approval/final progression. State changes are revision-guarded and use the shared room projection.
  Ordinary stage Continue/Retry and Replace actions reject room-backed current stages with a typed
  explanation directing the user to room recovery; approval Continue still releases a committed
  human gate, and R53's pending-output retry is the sole run-Retry exception. Room retry/config
  repair/resume rechecks run openness and never mutates frozen template
  roles/membership/project. Judge runtime repair uses the existing room setting override, recorded
  separately from the original frozen assignment and displayed as actually applied. Partial setup
  reuses reserved identities. Startup holds uncertain room attempts under TS-14.R14 and reconciles
  already finalized synthesis idempotently. An archived project cannot resume/start owned work.
- **R56 (shipped 2026-10-08)** — Add forward-only SQLite schema support without deleting existing data.
  Reuse TS-14's 2–32 participants, ceilings 1–1,000, request/output and per-room concurrency bounds;
  pipeline metadata obeys existing template/title/value limits. Stage context is bounded to 256 KiB
  encoded UTF-8, admitted before capture; known input/goal/objective overflow rejects Start, and
  produced values needed by a later room are checked before accepting the producing stage's result
  (since R67, only for the room the result routes to).
  Never silently truncate required stage context or synthesis. Judge submission must satisfy both
  the room 64 KiB reply and pipeline 64,000-rune named-value limit before staging; a typed refusal
  names the field and permits correction. Room completion adds no automatic model retry.
  Ship template/start editor, builder proposals, run/task/room UI, API/CLI schema/help, producer-derived
  fixtures and embedded operator knowledge together. Desktop room inspection remains desktop-only;
  phone start of these templates shows runtime assignments and directs room recovery to desktop,
  without adding room routes to the remote allowlist. Closure follows TS-06 plus FS-14.A48–A51,
  FS-14.A52, FS-21.A31–A32 and FS-16.A32, including independent serialized and fault/race tests.

### 2.13 Frozen orchestrator standing instructions

- **R57 (shipped 2026-10-09)** — Extend the version-2 template with optional string
  `orchestrator_instructions`, defaulting to empty when absent. Reuse `MaxInstructionRunes`
  (16,000 Unicode code points) and the existing template/proposal byte limits; canonical validation
  rejects oversized values by this field name, without clipping. Whitespace-only values render
  no block; other text is preserved without interpolation. Config JSON, Go/UI schemas, editor,
  HTTP/CLI, Chucky drafts/proposals and canonical proposal digests carry the same field. The run's
  existing immutable `TemplateSnapshot` freezes it; no new run-start override, SQLite column,
  template version/reset or duplicate instruction store is required. Pre-feature templates and
  run snapshots decode to empty instructions.
- **R58 (shipped 2026-10-09)** — Resolve shared guidance before a fresh orchestrator process launch through
  the ordinary task dispatcher and server lifecycle composition seam. One bounded server-owned
  resolver identifies a standing stage task or an explicitly bound dedicated coordinator from
  durable task/stage provenance, then reads that run's frozen template. Pipeline lineage alone
  cannot qualify an ordinary descendant. Do not infer eligibility from names, groups, role names
  or agent-authored assignment text; exclude room-managed tasks. A private launch option carries
  the resolved text into base prompt composition; callers cannot supply an arbitrary replacement
  system prompt through task/start APIs. A known participant's missing/corrupt binding or snapshot,
  or a storage read failure, fails its launch through existing actionable task-start errors before
  starting a process, rather than silently launching without instructions. No live template read,
  transcript scan, unbounded descendant walk or new pipeline-owned launcher is permitted.
- **R59 (shipped 2026-10-09)** — Compose one labelled **Pipeline orchestration instructions** block after
  the existing frozen project/role/resource prompt, before product-managed runtime overlays. The
  block states that these are shared defaults and explicit stage-assignment exceptions may override
  them while Chuck's authority, access and permission contracts still apply. Persist this constant
  per-agent addition in `LaunchSpec.SystemPrompt` through ordinary session metadata; do not put it
  only in `RuntimeSystemPromptSuffix`, where it would be lost, or change saved role/project files.
  Fresh standing replacements and freshly launched bound coordinators resolve the same run
  snapshot. Normal resume/wake/switch reuse the frozen session
  prompt, without another append or dependency on a retained run record. Assignment rendering,
  `get_assigned_task`, activation text and ordinary prompt sends do not copy the shared block.
  Existing-agent task targets retain their own frozen prompt and receive only normal assignments;
  borrowing an agent never rewrites its standing configuration.
- **R60 (shipped 2026-10-09)** — Ship FS-14.A53–A55 with producer-serialized template/proposal round trips,
  bounded validator tests and actual task-dispatch-to-provider parameter captures. Verify Claude
  native-preset append and Codex developer-instruction merge for new/load, preserving native and
  pre-existing instructions; verify no duplication across lifecycle cycles, no block in stage
  messages and no automatic worker/room inheritance. Corrupt/read-failure tests must distinguish
  absent optional text from unavailable stored context. Refresh progressively linked pipeline
  authoring knowledge to describe the optional field and standing-versus-stage distinction, not
  duplicate provider protocol. Run focused checks while implementing and the applicable TS-06
  closure matrix once after the last relevant edit; keep live provider adoption evidence separate
  from fake/serialized delivery proof.

### 2.14 Run workspace and recursive placement

- **R61 (shipped 2026-10-29) — Freeze a run workspace without changing project identity.** Extend Start
  with optional `workspace: {mode: "project"}` or `{mode: "new_worktree", branch, base}`. Omission
  retains the existing project-checkout behavior; new-worktree mode requires a repo-backed active
  project, a valid new branch and resolvable base. No request accepts a checkout path or ownership
  flag. Persist the selected mode, resolved repository/base, branch, setup command and canonical
  checkout identity under TS-12.R12–R14 with the run's original project id and frozen display-name
  group. Do not write project config or create a project. Read-only validation never creates Git
  artifacts. Desktop Review previews the same plan through the desktop-only
  `POST /api/pipeline-workspaces/preview` (`{project, workspace}`), which runs Start's workspace
  checks and planner and returns `{mode, cwd, branch, base}` — the project checkout path, or the
  new worktree's branch and resolved base — or Start's workspace diagnostics. R18's advisory conflict check compares effective canonical checkout identities rather
  than treating every agent in the same project as a checkout conflict; additional directories
  remain shared under their existing rules. This specializes R18/R37: initial commit may reserve
  a queued run, first stage task and workspace preparation intent together, but no agent starts
  before the workspace is ready. Preparation failure is a visible launch/attention failure with
  entered values retained, never an agent silently launched in the source checkout.
- **R62 (shipped 2026-10-29) — Resolve execution workspace from authoritative provenance.** One bounded
  resolver reads the task's persisted run lineage or a room's committed pipeline origin and obtains
  the run workspace and frozen run group. Creation and admission validate the same binding;
  descendant lineage and its placement are committed in the existing task write transaction.
  Cover ordinary stage tasks, dedicated children, replacements, retries, all descendant launch
  tasks and pipeline room participant/judge launches. Standalone tasks/rooms retain their behavior.
  The dispatcher and room launcher pass a private workspace binding into shared launch composition;
  no agent-facing tool can supply a cwd, ownership or arbitrary run id. Fail closed on a known
  binding's missing/corrupt record or read failure. Stage result authority, project access, capacity,
  task closure and cleanup remain on their existing owners; group labels never select a workspace.
- **R63 (shipped 2026-10-29) — Preserve workspace across every lifecycle.** Freeze the workspace identity
  beside session cwd at first launch. Shared launch/resume/switch, wait/wake, clone and configuration
  refresh resolve and validate that identity through TS-12's one readiness seam; configuration
  provenance/preflight and provider launch use the same effective cwd. A clone preserves its
  source workspace but gains no pipeline assignment authority. Later project edits or run-record
  deletion cannot change a retained conversation's checkout. Existing-agent targets must match the
  effective frozen cwd and owned workspace identity where present; check both at creation and under
  admission/lifecycle claims before delivery. A mismatch returns `target_ineligible` with a bounded
  explanation and a same-workspace/new-launch recovery choice. No existing session is rebound.
- **R64 (shipped 2026-10-29) — Initial group is server-derived for every new run agent.** For new pipeline
  launch targets, store the run's frozen display-name group after deriving lineage, overriding an
  omitted or different task-request group. Use the same resolver for new pipeline room agents
  rather than their room-title group. Initial launch only sets the label; resume, reassignment,
  stage advance and switch preserve later manual group edits. Existing target agents retain their
  labels. Run rename, agent rename and a moved parent's group do not redefine the designated group.
  R33's ordinary-group model remains; R59's instruction delivery does not become the enforcement
  mechanism and ordinary descendants gain no standing orchestrator instructions.
- **R65 (shipped 2026-10-29) — Ship one bounded contract across start and workspace management.** HTTP/CLI,
  UI schemas and run proposals carry R61's optional workspace selection consistently, including
  proposal digest/approval and start request deduplication. A repeated request id returns the same
  run/workspace preparation or error, never another checkout; different payloads cannot reuse the
  id. Run detail and effective agent metadata expose `{mode, workspace_id, cwd, branch, state}`
  with ownership/recovery/setup warnings from TS-12; absent optional values are omitted, not
  fabricated. Preparation/removal changes publish through the existing post-commit pipeline and
  agent update paths where records remain; workspace reads are authoritative after reconnect.
  Run setup/review/detail and terminal cleanup use the existing form/dialog primitives. Expose a
  retained workspace list in Pipelines, filterable by project, with original project/run names even
  after record deletion. Phone start/detail shows workspace choice and status; destructive workspace
  management stays desktop-only and adds no remote-control route. No new MCP action is added.
  Closure includes FS-14.A57–A60, FS-19.A8, schema/CLI/proposal agreement and fault/race tests plus
  TS-06's applicable matrix. Fake-provider cwd capture proves composition; real-Git fixtures prove
  checkout identity, while one packaged Claude/Codex launch/resume probe must verify actual cwd.

### 2.15 Goal-led execution using the existing owner

R66–R72 define FS-14.R97–R103's technical design, shipped 2026-10-30 (progress and deviation in §5). Extend the existing
task-backed controller; do not add a second executor for simple sequences.

- **R66 (shipped 2026-10-30) — Record judgment with the existing report.** Extend the stage branch of
  `report_task_result` with optional bounded `pipeline_decision`: `next` naming an existing stage,
  `complete`, or `needs_input` carrying a concrete question; include a reason and required-check
  result references for successful completion. Ordinary task reports are unchanged. Success with
  no decision follows the usual next stage when one exists; the plan's end requires explicit
  `complete` and its evidence rather than implicit success. `complete` requires `success`;
  failure/blocked cannot terminally fail the run and remove the person's recovery control.
  Failure/blocked without a decision supplies evidence for an owner recovery assignment,
  not automatic human attention; that assignment gets
  the result and remaining allowance. Decisions accompany useful work in the existing owner turn.
  Room acceptance records durable owner-decision intent; after room-stage cleanup, create/admit
  one idempotent owner decision assignment once applicable approval is satisfied, retaining
  synthesis evidence without rerunning judging
  or re-reporting the unassigned room task. Mark that stage-task association as decision-only,
  referencing its source result; its output contract is empty and it cannot itself satisfy a
  required work/review/room check. It uses ordinary owner admission and the same result transaction.
  Failure-recovery assignments use the same post-cleanup
  ordering, so the old closure cannot cancel its own successor. No separate pipeline
  report tool, polling agent or acknowledgment-only pass follows every worker result.
- **R67 (shipped 2026-10-30) — Separate visit order from template order.** Add a monotonic per-run visit
  sequence and explicit current-task reference; preserve stage id and attempt provenance. Revisit
  creates a new task/visit without changing accepted results. Cursor authority, latest-owner reads,
  timeline, cleanup, Stop and room capture all use visit order, not maximum `stage_index`. Keep one
  active assignment. Retain `(run_id, stage_index, attempt_number)` uniqueness by allocating the
  next attempt for that stage, alongside unique `(run_id, visit_sequence)`. A forward-only migration
  backfills old visits in the existing stage-index/attempt order and records their current task;
  preserve task/result/room identities and report malformed records without deleting them.
  Each activation freezes selected inputs and their source task/room references;
  latest named values alone are not evidence of current checks. Validate the selected destination's
  required values/context, without blocking an accepted result on an unselected future room.
  Keep known-producer/output validation without introducing a condition language.
  *Partially shipped 2026-10-30:* migration 66 adds `pipeline_stage_tasks.visit_sequence`
  (unique per run, allocated in the inserting transaction) and `pipeline_runs.current_task_id`,
  backfilled in stage/attempt order; the cursor, assignee/accepted-report reads, room-teardown
  capture and the run timeline use visit order, the run detail projects `visit_sequence`, and
  `NextPipelineStageAttempt` allocates a revisit's attempt. Routing that creates revisits shipped
  with R66/R68; per-activation frozen input references and selected-destination validation
  shipped with the GOAL-LED fixes (§5).
- **R68 (shipped 2026-10-30) — Retain transactional authority and closure.** Validate caller, generation,
  execution handle, current task/run revision, decision shape, destination and required evidence in
  report acceptance. Commit result, outputs, decision and closure intent before success or external
  effects. Rejection leaves the assignment actionable with a concrete correction and spends no
  repair-round allowance; stalled decision recovery is separately bounded. A refused stage result
  distinguishes missing and undeclared outputs, missing and stale execution handles, a pending or
  active wait, closed runs, stale assignments, and revision conflicts. The report operation logs the
  refusal code with the run, task, caller and generation, without logging result content.
  After reporting turn-end
  and existing cleanup, compare-and-set activation
  executes only that recorded decision. Stop/replay/restart cannot create duplicate visits.
  Successful completion replaces the last-index test with owner intent and accepted successful
  task/room evidence from this run and its matching required check/stage. Evidence may include the
  current successful report being committed in that transaction, avoiding an extra completion turn.
  An explicit approval gate
  also requires its stage and durable approval; skipping a stage cannot erase its checkpoint.
  A valid report can be accepted before its after-success approval: persist its pending decision
  and pause before further activation or final completion until the approval commits. Do not require
  that approval before accepting the report that makes it actionable.
  Question answers are not checkpoint approval. The owner attests that referenced evidence
  still applies after subsequent changes; Chuck validates authority/presence, not semantic quality.
  An unmet goal/exhausted allowance retains a paused, recoverable run instead of publishing terminal
  failure. Dependent work still sees an unfinished run; only successful completion or explicit Stop
  publishes the corresponding terminal shared result. Existing terminal history is unchanged.
- **R69 (shipped 2026-10-30) — Retain human input before waking its assignment.** Reuse attachment receipts
  and task continuation. Persist payload, attachment ownership, request identity and destination
  before acceptance or wake preparation. Waiting/ready/starting/yield and restart retain that input;
  ordinary admission delivers it as or with the continuation, rather than an empty wake and a 409.
  Replays return the same receipt. Run-page and conversation answers use one recorded-input helper;
  record original run/visit/question provenance. General instructions may follow that run's next
  assignment; question answers must still match the open question. Neither revives stopped work nor
  becomes input to unrelated work. Held input stays visible; uncertain provider delivery is retained
  and investigated rather than blindly resent with an exactly-once claim. Pending accepted input
  must be included in any approved replacement handoff. This specializes TS-10.R29 and repairs
  WAIT-PROMPT's receipt ordering without bypassing lifecycle admission or treating an ordinary
  answer as tool approval. The fake ACP regression exercises terminal AIR failure during both
  carried assignment input and a leading provider command. Both use the claimed prompt
  journal and transport write boundary (TS-01.R54). Startup releases unwritten claims
  as unsent and offers uncertain writes only when quota recovery does not own them.
  The first correlated output or successful lead settles consumption before continuation. The tests also verify that provider output or a completed lead preserves
  submitted delivery after a failure or cancellation. After a paused attempt's immutable result,
  an answer creates a new visit through the common continuation transaction; it does not
  reopen/rewrite that finished task.
  The visit or resumed dispatch and its prepared receipt commit together. The assignment
  describes the pause and question; the full answer or instructions travel as user input.
  A controller-only Resume or explicit checkpoint approval refuses extra instructions before
  changing the run.
  Startup preserves the controller's pending action and existing retry limit. When immutable
  produced values exceed a room's stage context limit, Resume opens a corrective visit of the
  producing step and retains the previous accepted result.
- **R70 (shipped 2026-10-30) — Recover actionable stalls through ordinary dispatch.** Persist recovery
  reason/count/next-attempt time. Watch changes, accepted results, retained input, confirmed exits
  and turn-end without report/wait drive coalesced assignment continuation or recovery. Bounded
  sweeps recheck open visits, retry the confirmed owner's standing bind, and recover interrupted
  visits using the recorded cause. An explicit owner stop pauses for the person. A stop and a
  stall check take the same per-agent lifecycle claim; the first to interrupt the owner's task
  keeps its pause reason, and a stop that meets a held claim is refused with a conflict. A nudge requires
  a settled turn of the assigned generation, whether it ended normally or in a provider failure
  with the process still live, and retries of the same turn count once. Silence
  during a live turn/tool, permission wait, child watch or known quota sleep does not authorize replay.
  Resolve ownership/uncertain effects first; use an owner recovery assignment when judgment is
  required. Existing TS-10.R35 mechanical backoff stays separate from three automatic repair/revisit
  rounds per allowance. Charge one round atomically on committing a same-stage/backward route or
  a recovery assignment after failed/interrupted execution; its forward work and child repair/review
  use that round until the next such transition. Initial forward progression and merely reporting
  findings spend no round. Persist the pending effect key so replay cannot charge twice; successful
  replacement within that same recovery operation does not charge it again. Successful step reports
  and model claims do not reset the cumulative counter. This also bounds cycles across
  the finite step list. Three consecutive owner continuation turns that end without a valid
  report/wait also pause; corrective calls within one turn do not independently consume a repair
  round. Explicit Resume or instructions that continue an exhausted pause grant a new three-round
  allowance exactly once under the input/control request identity, without requiring nonempty input
  when no question is unanswered. A routine message to an executing run does not renew its budget.
  Exhaustion records a specific recoverable pause and attention notification, never final failure.
  Stop/human hold/permission fences still win at admission. When native resume is unusable, the
  controller may use the existing replacement transaction automatically, with the same frozen
  runtime/permissions/workspace, bounded evidence handoff and pending accepted input. Preserve the
  old agent and useful descendants; settle old execution ownership before admitting replacement.
  This creates a new visible identity, not a hidden session/new fallback under FS-01.R10. Replacement
  is subject to the remaining recovery allowance; unresolved unsafe effects pause for repair.
- **R71 (shipped 2026-10-30) — Extend existing surfaces consistently.** A required-for-completion stage
  marker `required_for_completion?: bool` expresses explicit checks without a route graph. Omission
  is false; `approval_after_success` independently makes its stage/checkpoint required. Keep template
  version 2 and read existing valid files through the current decoder/normalizer/validator; no
  template rewrite, adoption toggle, behavior-version flag or legacy executor is needed. Every new
  run uses the new semantics with its current immutable template snapshot. Existing task instructions
  remain historical evidence; do not blindly redeliver old work. New activations get new guidance,
  and the current code-owned pipeline contract is returned separately from historical instruction
  text by `get_assigned_task` so a live assignment can finish under the common report path.
  Template editing/builder validation, HTTP/CLI, run detail/timeline and phone supervision agree on
  checks, visits, questions, held input,
  recovery and final outcome. Ordinary input/Stop are primary; Retry/Replace remain optional tools.
  Retain workspace identity, runtime selections, history and notification preferences. Assignment
  context includes a bounded next-step menu, explicit requirements and relevant evidence/reasons,
  not full history in system instructions. Keep collections non-null and existing context/report
  bounds: at most 32 step-menu entries and required-check references; required control fields cannot
  be clipped away with optional prose. Update operating guidance, builder examples and both tool
  schemas together; no agent learns the new contract solely from a validation error.
- **R72 (shipped 2026-10-30) — Verify the serialized boundaries.** FS-14.A61–A68 require accepted/rejected
  decision transactions, revisit/Stop races, selected-input validation, room-to-owner handoff,
  receipt/admission/restart and exhaustion checks. Capture invocation reasons to distinguish useful
  judgment from mechanical recovery; fake providers do not prove judgment quality, real cost or
  native restoration. Reuse task dispatch, lifecycle composers, stage cleanup and receipts under
  INV §2/§5/§8/§9/§11/§15/§16/§17; apply TS-06's closure matrix during implementation.

- **R73 (shipped 2026-11-15) — Pipeline Think Tank participant labels are independent of slot keys.** For
  FS-14.R110, use the stage title and participant position to construct each new room member's
  display name through the existing room setup path. Apply existing name bounds and pass the
  same name to launch configuration and the member record. Continue using the frozen participant
  key to resolve its runtime assignment. Existing room records retain their names. Membership,
  execution, synthesis and result contracts stay the same. *Verify:* the pipeline room creation
  fixture supplies distinct opaque keys, preserves their assigned runtimes, and creates members
  named by stage and position.

## 3. Interfaces & data shapes

**Goal-led additions (R66–R71, planned):**

```text
stage: required_for_completion?: bool = false
get_assigned_task.pipeline?: run_id, visit_sequence, current_stage_id,
  steps[{id,title,objective_summary,required_for_completion,approval_after_success}],
  required_checks{stage_id: source_task_id}, recovery{used,limit,pause_reason?}
report_task_result.pipeline_decision?: {
  action: next | complete | needs_input,
  stage_id?: existing step id (next only), reason,
  question?: concrete human question (needs_input only),
  required_checks?: {stage_id: source_task_id} (complete only)
}
```

These fields are scoped to the caller's current pipeline assignment; run identity/authority is
server-derived. `complete` requires success and all required evidence; an empty evidence object is
valid only when there are no declared required checks. An unknown/conflicting action or evidence
reference is a correctable refusal. A current-stage report may supply the prospective accepted
evidence while its explicit approval is still pending; that approval gates decision execution/final
completion rather than report acceptance. Ordinary task responses/reports omit the pipeline additions.
The decision and its evidence live with the immutable result/closure intent, not in another result
system. Existing UI/HTTP/CLI run projections expose that same record and chronological visits.

**Planned version-2 shapes (R35–R50):**

```text
template: version=2, title, orchestrator_role, inputs[], stages[]
stage: id, title, instruction, inputs[], outputs[{name,value,description,required}],
       coordination=standing|dedicated, dedicated_role?, approval_after_success=false
run start: request_id, template_id, name, project, goal, inputs{},
           orchestrator{backend,model,effort?,fast?}, dedicated_assignments{stage_id: runtime}
pipeline_runs: id, immutable snapshot, revision, state, stage_index,
               current_task_id, orchestrator_agent_id?, closure_revision?, pending_control?
pipeline_stage_tasks: (run_id,stage_index,attempt_number) UNIQUE, task_id UNIQUE,
                      assignment digest/version, closure state, coordinator_task_id?, coordinator_revision
pipeline_values: run/stage/name -> source task's immutable output (projection, not another result)
```

R57's additive template field is `orchestrator_instructions?: string`; omission means
empty. It is part of the frozen template, not runtime assignments or task instructions. R59 freezes
the composed block into ordinary session `system_prompt` metadata; no additional persistence shape
is needed. Think Tank stage/runtime shapes continue to follow R51–R56 independently.

Run states remain queued/running/paused/completed/stopped, with durable finishing/stopping phases
for outstanding closure. Active-stage execution state is projected from its task; it is not stored
as another launching/running/reported state machine. `pipeline_stage_tasks` is ordering/provenance,
not an attempts table with duplicate outcomes. Start/control request deduplication and pipeline
proposals remain bounded existing concepts. Task and continuation shapes are in TS-10 §3.

The version-1 shapes below document only the shipped schema pending replacement.

**Template JSON (logical version-1 shape):**

```json
{
  "version": 1,
  "title": "Implement and verify",
  "inputs": [
    {"name": "spec", "description": "Specification to implement", "required": true}
  ],
  "stages": [
    {
      "id": "work",
      "title": "Work",
      "role": "implementer",
      "instruction": "Implement the requested change.",
      "inputs": [{"name": "specification", "value": "spec", "required": true}],
      "outputs": [{"name": "implementation", "value": "implementation", "description": "What changed"}],
      "max_visits": 2,
      "transitions": {
        "success": {"stage": "review", "approval": "automatic"},
        "failure": {"final": "failure", "approval": "required"}
      }
    }
  ]
}
```

Local input/output `name` is what the stage agent sees; `value` is the run-wide named-value key.
A transition contains exactly one destination: `stage` or terminal `final` (`success` or `failure`).
`blocked` has no template route because it always pauses.

**SQLite logical ownership:**

```text
pipeline_runs       run identity, frozen template/run config, state, revision, pending action
pipeline_attempts   immutable visit/attempt lineage, agent link, assignment hash, report/quiescence
pipeline_values     current run-wide text values plus source provenance
pipeline_requests   unique start request ids and their resulting run ids
pipeline_proposals  canonical Chucky proposals, their digest, and consumption state
```

Exact columns and indexes live in a forward-only TS-02 migration (TS-02.R17, TS-02.R22). Foreign
keys cascade only within the four run-scoped pipeline tables; `agent_id` remains a non-cascading
logical reference to existing agent state so pipeline deletion cannot remove an agent, and
`pipeline_proposals` has no foreign key in either direction so approval history is independent of
run and template deletion.

**Manager inputs:** validated start/control commands, accepted stage-result calls, persisted
`turn_end`, generation-scoped runtime exits, and startup reconciliation. Each command returns the
new durable run revision or a structured validation/conflict result.

## 4. Invariants

- **INV §3:** R59's constant per-agent pipeline guidance freezes in base session metadata;
  transient activation inputs, switch primers and product knowledge overlays remain separate.
- **INV §16/§17:** R57–R60 bound instructions/provenance reads and verify delivery at independent
  serialization/provider boundaries instead of equating prompt construction with agent compliance.
- **INV §2:** manual and pipeline launch/resume/stop use shared lifecycle services; config, prompt,
  registration, and cleanup are not recomposed inside the pipeline package.
- **INV §4:** stage-agent registrations are torn down by the ordinary generation-scoped helper on
  every requested and crash exit.
- **INV §5:** run revision and pending-action claims choose exactly one transition/control winner.
- **INV §6:** pipeline agents are ordinary chat agents and join every existing persistence,
  messaging, transcript, status, and teardown contract.
- **INV §7:** template/run/proposal list reads and startup reconciliation isolate malformed
  rows/files and surface iteration errors without deleting unrelated state; one unreadable timestamp
  or payload never empties an approval or supervision list.
- **INV §1:** the derived awaiting-approval attention value is recomputed on detail read and
  reconnect hydration rather than carried across a boundary as stale state.
- **INV §8:** errors and attention reasons use bounded stable vocabulary; every mutation failure is
  visible in the Pipelines UI.
- **INV §9:** restart recovery corroborates process ownership and all sweeps/shutdown paths are
  bounded.
- **INV §11:** every collection is non-null in server responses, UI schemas, and test doubles.
- **INV §14:** all pipeline HTTP/MCP routes stay behind the existing `localOnly` wrapper.
- **INV §15:** report, route, value, and action intent commit before tool success, process launch,
  notification, or another externally visible stage effect.
- **R20 — Run monotonicity.** A run revision and attempt lineage only advance; accepted
  reports and completed attempts are immutable. Recovery may continue from a pending action but may
  not rewrite history or decrement visit/attempt counters.

## 5. Deviations & open decisions

- **Goal-led implementation progress (2026-10-30):** shipped so far: R69's queued input (TS-10.R29);
  R67's visits; R66/R68's decision contract — `pipeline_decision` validated in
  `AcceptPipelineStageTaskResult` (`state/pipeline_decisions.go`) and stored in
  `pipeline_stage_tasks.decision_json` (migration 67), an implicit usual-next decision for a
  decision-less success, explicit `complete` at the plan's end, correctable `invalid_decision`
  refusals; execution after cleanup in `pipeline/decisions.go` (`executeStageDecision`,
  `createVisit`, `completeRun`, `pauseRun`); approval recorded per visit (`approved_at`) before a
  held decision runs; R70's round accounting charged atomically in `CreatePipelineStageTask`
  (same-stage/backward routes and owner recovery visits), recoverable `recovery_exhausted` pause,
  Continue/Resume renewing once under the run revision, `needs_input` question pause answered by
  Continue; R71's `required_for_completion` marker, builder checkbox, `get_assigned_task.pipeline`
  and `pipeline_contract`, guidance. R70 recovery: an owner interrupted by exit or restart
  (not a person's Stop) is retried automatically (`RecoverStageTask`,
  `RecoverInterruptedPipelineStageTask`); an owner whose start/wake parks is replaced by a fresh
  owner on the frozen standing runtime with pending queued input in its handoff (`replaceOwner`,
  `server/queued_input.go recoverParkedStageTask`); each spends a round, except that replacing an
  owner whose charged retry never started executing reuses that retry's round
  (`pipeline_runs.recovery_effect_key` names the pending visit until `ConfirmTaskStart`). A turn ending with the
  visit open and no report or wait gets an ordinary continuation prompt
  (`server/pipeline_stall.go`), unless quota-held, busy, running background work or in a
  lifecycle transition; the third consecutive one interrupts the visit and pauses
  `owner_not_reporting`; a valid wait resets the count; Continue resumes an interrupted visit with
  a fresh allowance. R71/R103 surfaces: run detail projects each visit's `decision`, the run's
  `recovery_rounds_used`/`recovery_limit`/`pause_question`, and a Continue control naming
  approval, answer or resume; desktop and phone run pages and `chuck pipeline run continue` help
  match; a question pause's notification names the question.
  GOAL-LED fixes (2026-10-30): an accepted room synthesis, after cleanup and any approval, creates
  one decision-only owner visit (`pipeline_stage_tasks.decision_source_task_id`, migration 68)
  with an empty output contract; it cannot be required-check evidence, and its recovery, answer,
  resume and replacement stay decision-only. Acceptance validates only the selected `next`
  destination (`validateDestinationTx`): its required inputs must have produced values and a room
  destination's context must fit; completion and unselected rooms are not checked, and the judge
  turn no longer checks later rooms. Every activation records `input_refs_json` (value key, source
  kind, producing task/room), copied by replacement and projected as `input_refs`.
  Recovery: restart start-attempt exhaustion uses the same parked-owner replacement as live failure;
  a turn-end stall check deferred by running background work is rechecked when that work ends and
  by the dispatcher's bounded sweep, which also recovers owners left parked; after
  `MaxPipelineControllerFailures` (10) failures a retained controller action stops automatic
  retry, a finishing release pauses `controller_recovery_failed` with its intent kept (a Stop keeps
  its fence), and Continue retries it once with a fresh failure count.
  Input: a queued receipt stays bound to its assignment until that assignment finishes (admission
  retries included); replacement rebinds prepared receipts to the successor in its transaction, and
  delivery to a different agent moves the receipt and clones its attachments
  (`CloneQueuedAttachments`), so nothing is declared submitted from a clipped text handoff.
  Run-page Continue and a message to a paused run's owner share `continueRun`: a question answer or
  resume instructions create the new visit with the words in its continuation (attachments bound to
  that visit), while instructions to an interrupted visit are bound to it before it resumes. Approval
  checkpoints are never continued from conversation. `GET /api/sessions/{id}/prompt` returns the
  conversation's retained `queued` input, which desktop and phone chat list apart from the
  transcript (`QueuedInput`) until a turn delivers it. Desktop and phone run timelines show each
  visit's non-implicit decision with its required-check evidence as links/labels to the cited visit
  numbers, and label decision-only visits (`ui/src/lib/ownerDecision.ts`).

- **Goal-led redesign confirmed (2026-10-30):** R66–R72 are planned. Useful existing-orchestrator
  judgment plus programmatic control, the decision-in-existing-report contract, automatic visibly
  fresh same-runtime replacement, recoverable exhaustion pauses and new semantics for new runs
  of existing templates are confirmed. No adoption toggle or compatibility engine is wanted.
  Reuse is grounded in `ReportAgentTaskResult` (`internal/server/task_handlers.go`),
  `AcceptPipelineStageTaskResult` / `latestStageOrder` (`internal/state/pipeline_tasks.go`),
  `reconcileTaskStageRelease` (`internal/pipeline/reconcile.go`), `PrepareTaskContinuation`
  (`internal/state/task_waits.go`) and attachment receipts (`internal/server/attachments.go`).
  Current latest-stage and completion logic assumes monotonic template order; revisits require a
  real chronological cursor. Room results have no standing handle and keep their trusted seam.
  Existing version-2 template decoding and start-time snapshots already support an omitted additive
  marker (`TemplateStore.readLocked`, `NormalizeTemplate`, `Manager.Start`); no template conversion
  is needed. The visit backfill is ordinary additive state migration, retaining accepted records.
  Older active instructions get the current pipeline contract at the assignment boundary; never
  redeliver uncertain work just to update guidance. This specializes R35–R43's ordered routing,
  manual-first failure recovery and last-stage completion, and R53's post-room progression; their
  authority, release and closure fences remain. FS-01.R10 still forbids hidden native-load fallback;
  approved replacement creates a distinct agent. No destructive reset is authorized or necessary.

- **Quota specialization (implemented 2026-10-11):** TS-10.R39–R44 extends recovery only for
  FS-01.R40–R45's quota-confirmed interruption, retaining same-agent current work through the run
  owner's claim. R12/R13's fresh-agent generic crash/Retry rules and ordinary blocked-answer
  requirements remain current for other failures. A quota failure cannot synthesize stage output
  or progression. Implementation is in `internal/server/quota.go`,
  `internal/server/task_dispatcher.go`, and `internal/state/quota_owners.go`, with focused coverage in
  `internal/server/quota_dispatch_test.go` and `internal/state/quota_controls_test.go`. No supported
  provider reset timestamp is verified yet; FS-01.A28 remains owed.

- **Think Tank stages (shipped 2026-10-08).** R51–R56 include durable Stop cleanup, room-turn
  lineage, pre-acceptance context bounds and restart-safe output-acceptance recovery. Room slots
  are frozen in the one assignments map under
  `think_tank:<stage>:participant:<id>` / `think_tank:<stage>:judge` keys.
- **Shared standing instructions (planned).** R57–R60 extend R36/R6 and distinguish constant
  run-wide guidance from R39's per-stage assignment prohibition on system-prompt mutation. Stage
  objectives and activation data remain assignment-only; shared guidance is frozen once per newly
  launched orchestrator. The user approved provider standing-instruction delivery on 2026-10-08.

- **Replacement contract.** R35–R50 supersede old R1–R14/R20/R24/R27–R28/R33–R34 wherever they
  require stage-specific processes, duplicate reports, routes/revisits, old state tables, per-stage
  runtime setup, creator-derived projections, or stage grouping. R15–R19/R21–R23/R25–R26/R29–R32
  retain their shared boundary/interaction behavior with version-2 payloads. FS-14 §6 records the
  confirmed stop/resume and subordinate-coordination decisions. R49 overrides the initial
  draft's dedicated-assignee interpretation; TS-10.R35 replaces manual-first cleanup. The later
  mail extension withdraws R50 and TS-10.R36: FS-14.R78 uses deferred mail for intervention FYIs,
  with no separate notice queue or wake. FS-06 §6 records confirmed retention and best-effort FYIs;
  TS-01.R31–R33, TS-02.R34 and TS-04.R53 complete delivery design. Old-engine exclusions below
  describe shipped behavior only.

- The builder confirmation is deliberately a soft interaction guard under the existing unauthenticated
  same-user loopback API. Hard per-agent API capabilities remain outside this feature.
- Effort, terminal-stage agents, parallel branches/joins, child pipelines, typed/file artifacts,
  arbitrary condition expressions, and filesystem isolation are excluded from the first version.

## 6. Traceability

- Goal-led execution: FS-14.R97–R103/A61–A68; R66–R72 (shipped 2026-10-30) extend task results,
  chronological visit persistence, assignment input receipts and ordinary dispatcher recovery.
  Evidence and owed gates are listed in FS-14 §6.

- Shared standing guidance: FS-14.R87–R89/A53–A55, TS-11.R20, TS-04.R69; canonical template
  model/limits/validation in `internal/pipeline/{types,limits,validate}.go`, shared fresh task launch
  in `internal/server/task_dispatcher.go`, durable stage/task bindings in
  `internal/state/pipeline_tasks.go`, prompt composition in `internal/server/launch.go`, frozen
  resume/switch in `internal/server/{resume,switch}.go`, and provider delivery/session metadata in
  `internal/runtime/{runtime,chat}.go`. Implementation and acceptance evidence are pending.
- Product behavior and acceptance: FS-14.R1–R32 and FS-14.A1–A12.
- Existing lifecycle/composition: TS-01.R4–R9; FS-01.
- Persistence and migrations: TS-02.R1–R8, R12, R17.
- HTTP/SSE and UI/API lockstep: TS-03.R1–R11, R16–R17.
- MCP identity and process protocol: TS-04.R5–R9, R12, R17.
- Trust boundary and redaction: TS-05.R1–R11, R13–R14.
- Regression anchors: `internal/pipeline`, `internal/state/pipelines_test.go`,
  `internal/messaging/pipeline_tools_test.go`, `internal/server/pipeline_handlers_test.go`, and
  `ui/src/{api,features/pipelines,schemas/pipeline.ts}`.
- Archive containment: `Manager.Start`, `Continue`, `Retry`, and `Reconcile`;
  `TestStartRejectsProjectArchiveClaimBeforeDurableMutation`.
