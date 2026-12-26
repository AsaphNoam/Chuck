# FS-16 — Dependent work and armed starts

**Status:** Partial
**Code:** `internal/state`, `internal/server`, `internal/messaging`, `ui/src/features/tasks` · **Journeys:** —
**Absorbed:** —

## 1. Purpose

Chuck understands dependencies between pieces of work natively. A piece of work can exist in a
durable "ready to run once these prerequisites are satisfied" state, and Chuck starts it when
those prerequisites are satisfied. No model polls another agent, waits, relays status, or sends a
conversational "I'm done" purely to advance orchestration. Dependencies attach to durable work and
its explicit reported outcome, never to an agent's lifecycle status.

## 2. Behavior

Requirements are user- and agent/API-observable. R-item numbering is continuous through §4.

### 2.1 Durable work and explicit outcomes

- **R1** — **A task is durable work with an explicit outcome.** A task is a durable,
  project-scoped record with a stable opaque id, a display name, an instruction, an optional set of
  prerequisites, a state, and — once finished — one outcome. It outlives the agent that executes it,
  survives restart, and is not deleted when its agent stops, crashes, or is archived. A task holds no
  copied transcript, no provider session, and no context payload.
- **R2** — **A task names how it will be executed.** A task targets either one existing
  chat agent or a launch specification (role, project, backend, model, effort) from which Chuck
  creates a new agent when the task starts. A task has at most one assigned agent at a time, and an agent holds
  at most one active task — one that is `starting` or `running` — at a time. That exclusivity is a
  durable claim taken atomically when the task is admitted, not a consequence of scheduling order, so
  two tasks admitted at the same moment for the same agent cannot both become active; the loser stays
  ready. Terminal-interface agents cannot execute tasks, matching FS-07's messaging boundary.
- **R3** — **Outcomes are reported, never inferred.** A finished task carries exactly one
  outcome from the closed vocabulary `success`, `failure`, `blocked`, or `cancelled`. The assigned
  agent or a person may record `success`, `failure`, or `blocked`; `cancelled` is written only by
  Chuck when the task is cancelled or its agent's work is abandoned. An agent becoming `idle`,
  `done`, or `error` (FS-01.R17–R20) never sets, implies, or clears a task outcome, and no unread
  count, status transition, sweep, or restart records one. What an agent may report is deliberately the
  same set a pipeline stage report accepts — `success`, `failure`, `blocked` (FS-14.R6, R19) — so one
  vocabulary, one set of field limits, and one validation serve both. The wider set differs by design
  and is not merged: `cancelled` is task-only and host-written, and a pipeline *run*'s registered
  terminal outcome is `success`, `failure`, or `cancelled` (R13), which is a different event from a
  stage report and happens later.
- **R4** — **Finishing releases the task's claim on its runtime, and stops only the
  runtime the task itself brought up.** A task records at start time whether it created the runtime by
  launching a new agent, woke it by resuming a stopped one, or merely borrowed a runtime that was
  already up for its own reasons. When the task finishes it always releases its claim. Chuck then
  stops the agent through the shared stop seam (FS-01.R6, R34) only in the first two cases, returning
  it to the state the task found it in. A borrowed runtime is left alone, so completing a task never
  kills a conversation a person is in the middle of. Every terminal transition — an agent-reported
  result, a person-recorded result, and a cancel — commits the terminal state together with a durable
  intent to release, and only then performs the stop. When the agent reported the result itself the
  stop is deferred until that reporting turn ends, never issued inside the tool call, so the agent
  always receives its own tool response; the claim and its budget slot are held until then. In the
  other two cases the stop follows the commit immediately. Because the intent is durable, a crash or a
  failed stop between the commit and the effect never strands a live task-owned runtime: recovery
  finishes the release that was already promised (R17). A stopped agent becomes a stopped, non-archived
  agent (FS-01.R31): its card, identity, and transcript stay visible and it resumes like any other
  stopped conversation. Nothing is ever archived or deleted by finishing a task.

### 2.2 Arming, prerequisites, and starting

- **R5** — **Prerequisites are a conjunction of typed arms.** A task carries zero or more
  arms, and every arm must be satisfied before the task becomes ready. There is no OR, quorum,
  negation, expression language, or workflow DSL. An arm is one of:
  (a) **task** — a prerequisite task id plus the non-empty set of its outcomes that satisfy the arm;
  (b) **pipeline run** — a pipeline run id plus the satisfying set over that run's registered terminal
  outcome (R13); (c) **signal** — a project-scoped signal name, satisfied when that signal is fired
  (R9). A task with zero arms is ready as soon as it is created.
- **R6** — **Ready work starts without a model in the loop.** Chuck observes its own
  durable records, and when a task's last arm is satisfied it starts that task itself. A task
  targeting a launch specification is started by launching its agent with the task's instruction as
  the intentional assignment input permitted by FS-00.R14–R15, followed by R49's reporting
  paragraph. A task targeting an existing agent crosses into that agent's existing conversation through a host-owned activation (FS-00.R15,
  TS-01.R19); a running agent is given one bounded turn and a stopped agent is resumed first on the
  same wake terms as mail (FS-01.R33). A task is `running` only once its assignment has crossed into
  a confirmed runtime; until then it is `starting` and its start is still owned by Chuck, not by
  the agent. No agent is asked to poll, wait, check whether a prerequisite finished, or announce its
  own completion to release other work.
- **R7** — **Readiness is logical; running processes are budgeted.** Every task whose
  arms are satisfied becomes ready, however many that is: a graph that fans out to fifteen tasks has
  fifteen ready tasks, and nothing about the dependency model is narrowed to fit a machine. Physical
  concurrency is separate. A configurable install-wide budget, default ten, limits how many agent
  runtimes Chuck itself brings up for tasks at one time. Ready tasks are admitted in the order
  they became ready as capacity frees, and a task whose start borrows a runtime that is already up
  (R4) consumes no budget because it creates no process. A ready task waiting for capacity is
  presented as ready and waiting, not as failed or blocked. The existing exclusive per-agent lifecycle
  transition (FS-01.R34) still serializes two operations aimed at the same agent.
- **R21** — **The budget is visible and adjustable.** The concurrency budget is a single
  install-wide setting with a default of ten, readable and writable through settings (FS-04.R43). It
  counts only runtimes this feature created or woke and still holds a claim on, so agents a person
  launched or resumed themselves are never counted and never blocked. Lowering the budget below the
  number of currently running task runtimes stops nothing; those runtimes finish and release normally
  and no new one starts until the count is back under the budget.
- **R8** — **A prerequisite that can never be satisfied parks the dependent.** When a
  prerequisite reaches a terminal outcome outside its arm's satisfying set, the dependent task moves
  to the durable `dependency_failed` state, records which arm failed and why, and is presented as
  needing attention. The same happens when a prerequisite task itself reaches `dependency_failed`, or
  when an unsatisfied arm's prerequisite is deleted (R18). A parked task never starts on its own.
  Because a recorded result is immutable, retrying a task parked this way would park it again at once:
  the repair is re-arming it with a different arm set, or cancelling it (R23). Nothing is silently
  cancelled, silently dropped, or left waiting on an outcome that can never arrive.
- **R9** — **Signals are named releases, not stored objects.** A person or an API client
  fires a project-scoped signal by name. Firing satisfies every signal arm waiting on that name at
  that moment and is recorded on the arms it satisfied. A signal is not a durable object with its own
  identity, CRUD surface, history, or retention: an arm may name a signal that has never been fired,
  and firing a name no arm is waiting on succeeds and changes nothing. Signals exist so work can be
  armed on something Chuck cannot observe, such as a CI result or an external approval.

### 2.3 Assignment context

- **R10** — **A task carries its own context attachments.** A task may attach canonical
  context reference ids (FS-15.R1) with an attachment-specific label and description (FS-15.R3). The
  attachment belongs to the task, not to the reference: attaching does not copy content, does not
  duplicate the reference, and does not create or modify a direct grant. The assigned agent may read
  an attached reference through a work-derived route for as long as it is that task's assignee.
  A terminal outcome does not by itself revoke that route; deleting the task removes only that task's
  attachments and work-derived route, leaving the canonical reference and every direct grant intact.
- **R11** — **An assigned agent receives its assignment directly.** An agent started for a
  task can read that task's instruction and its attached reference ids with presentation metadata in
  one bounded call. It never scans the global direct-share list to work out which context belongs to
  its current work, and personal hidden/visible state on that list (FS-15.R6) cannot detach or revoke
  context an active task requires.

### 2.4 Authoring, control, and presentation

- **R12** — **People and agents both create and control work.** Tasks, arms, and
  attachments are created over the local HTTP API and its UI, and by a token-bound chat agent through
  scoped MCP tools that create a task, read its own assignment, report its result, and cancel a task
  it created. Caller identity is always server-derived (TS-04.R7); no tool argument names another
  agent as the reporter or as a task's creator. Every task durably records who created it (R24).
  An agent-created task may target a launch specification, itself, or another chat agent named the
  same way a message names its recipient — a friendly selector that Chuck resolves server-side
  against durable identities, returning the same unknown and ambiguous recipient errors coordination
  already returns (FS-06). A raw agent id in a tool argument is not a target and is never authority;
  resolution, not the caller, decides which agent a task points at. This deliberately opens what
  FS-14 keeps closed for pipelines: an agent can cause new work to start without a person in the loop,
  which is the point of expressing orchestration as control state rather than prose.
- **R13** — **Pipeline results register in the shared result layer.** When a pipeline run
  reaches a terminal state, Chuck registers its outcome in the same result vocabulary as R3:
  `success` when the run completes with the final outcome `success`, `failure` when it completes with
  any other template-defined final outcome, and `cancelled` when the run was stopped. The raw
  template-defined label is retained as a display detail. That registration is what makes a pipeline
  run usable as a prerequisite (R5b). Pipeline runs keep their own template routing, revisits, and
  recovery; this requirement adds no cross-run join, parallel branch, or child pipeline to FS-14.
- **R14** — **Dependent work has its own view.** A Tasks view lists tasks for a project
  with their state, outcome, what each armed task is waiting on, and which parked task needs
  attention, and it offers create, record a result (R22), re-arm, retry, cancel, and delete (R18,
  R23). The dashboard is unchanged apart from an indicator of how many tasks need attention
  (FS-02.R44).
- **R22** — **A person can record a result when no agent will.** A person records
  `success`, `failure`, or `blocked` on a `running` or `interrupted` task over the local HTTP API and
  its Tasks view. This is the only non-cancelling way to resolve work whose agent went away, and it is
  the counterpart to the agent's report tool rather than an override of it: recording a result on a
  task that is already `finished`, or on one that is `armed`, `ready`, `starting`, or
  `dependency_failed`, is rejected and changes nothing. A person-recorded result is accepted, is
  immutable, and releases the runtime claim immediately (R4), because there is no reporting turn to
  wait for. It is marked as person-recorded so it is never mistaken for an agent's own report.
- **R23** — **Repairing arms and retrying execution are different operations.** *Re-arm*
  replaces a task's arm set atomically, revalidating the whole graph (R15), and returns the task to
  `armed`, or straight to `ready` when the new arms are already satisfied. It is accepted only on an
  `armed`, `ready`, or `dependency_failed` task and is rejected with a typed error on a `starting`,
  `running`, `interrupted`, or `finished` one, whose arms have already been passed or are moot. It is
  the only repair for a task parked because an arm can never be satisfied, since a recorded result is
  immutable and retrying the same arms parks it again immediately. *Retry* changes no arms and
  re-attempts execution: it returns an `interrupted` task, or one parked because its start attempts
  were exhausted, to `ready` with a fresh attempt allowance (R25). Retry is rejected on a task parked
  by an unsatisfiable arm, with a typed error naming re-arm as the repair, so neither operation
  silently fails to make progress.
  Retry acts on the assignee the task already has rather than inventing a second one. A task targeting
  an existing agent retries against that same target. A launch-spec task that never confirmed an
  assignee launches fresh, because nothing was ever confirmed. A launch-spec task that did confirm one
  resumes that same agent, which keeps its transcript continuous and its attached-context membership
  valid; minting a second agent would fork both and would require the reassignment this feature
  excludes. If that assignee has since been deleted or archived, retry is rejected with a typed error
  naming the reason, and the work is restarted by creating a new task.
- **R25** — **Start attempts are bounded, and only real failures spend them.** A task gets
  three start attempts. An attempt is spent only when bringing the work up genuinely fails: a launch
  that does not start, a resume that does not complete, or a target that has become ineligible. Being
  deferred spends nothing and is not a failure — losing a race for the exclusive assignment claim,
  finding the agent's lifecycle busy, or waiting for capacity all return the task to `ready` with its
  allowance intact and its place in the admission order kept, so a busy machine can never exhaust a
  task's attempts. There is no timed backoff; re-admission happens on the next dispatch, and the
  attempt count is the bound. When the three are spent the task parks as `dependency_failed` recording
  the last failure, and an explicit Retry (R23) restores the full allowance. If Chuck cannot stop
  or reap a runtime after assignment delivery or restart recovery fails, the task deliberately remains
  `starting`: that reservation is its only durable ownership record, so clearing or settling it could
  admit duplicate work. A later server restart retries the reap before the task can advance.
- **R26** — **An agent started for a task is told it has a task.** The activation that
  crosses into an existing conversation carries one short, code-owned instruction to read its
  assignment and act on it, and its own status text while that turn runs. It does not reuse mail's
  instruction or mail's status, because an agent told to check its messages will do exactly that and
  never find its task. The instruction carries no task id, arm set, context reference, or assignment
  text: the agent reads all of that through R11, which keeps the activation payload-free.
- **R27** — **A launch specification names its reasoning effort.** The
  launch specification a task targets (R2) carries an optional effort alongside role, project,
  backend, and model, so work an agent or a person schedules for later can ask for a cheap model at
  a low level or a hard problem at a high one. Both authoring surfaces offer it: the scoped
  `create_task` tool and the task HTTP API accept an optional effort field, and the Tasks view
  offers it beside its backend and model fields. The value is chosen once, when the task is created,
  and is stored on the durable task row; it is not editable afterwards, because a task's execution
  target is written once for the same reason its assignee is. When Chuck later launches that
  task's agent, the stored value is the *explicitly requested effort* at the top of FS-09.R41's
  precedence order, so it beats a bound configuration source's override and the model's
  `default_effort`; a task that names no effort resolves exactly as it does today. Effort is
  meaningless for a task targeting an existing agent, which is already running at the level frozen
  into its session, so naming both an existing target and an effort is rejected under R20 rather
  than silently dropped. This adds no way to change an agent's effort mid-task and no effort field
  on an arm or an attachment.
- **R29** — **A launch specification names its fast mode.** The
  launch specification a task targets (R2) also carries an optional fast mode, under the same rules
  R27 gives effort: both authoring surfaces accept it, it is chosen once at creation and stored on
  the durable task row, it is not editable afterwards, and it is rejected under R20 when the task
  targets an existing agent rather than silently dropped. When Chuck later launches that task's
  agent, the stored value is the *explicitly requested fast mode* at the top of FS-09.R54's
  precedence order; a task naming none launches at normal speed. Two consequences differ from
  effort, and both follow from FS-09.R50/R55. A model that declares no fast-mode capability makes
  the request invalid at creation and at admission under R28's two-point check, exactly as an
  undeclared effort level is. But a model that *does* declare capability whose live session turns
  out not to offer fast mode does **not** fail the task's launch: the agent starts at normal speed
  and the task proceeds, because a nobody-watching background launch is precisely the case where
  failing over an unavailable speed boost is least defensible. The task's agent records the fast
  mode that applied, not the one requested, so its card and archive do not claim a speed it never
  ran at.
- **R28** — **A launch specification is checked when the work is created,
  not only when it starts.** Creating a task that targets a launch specification validates its
  backend, model, and effort against the backend catalog then and there — resolving the install
  defaults for a field the caller omitted — and rejects an unknown backend, an unknown model, or an
  effort the selected model does not declare with the typed, atomic error R20 requires, naming the
  field. Today only the role is checked at creation, so a task naming a model that does not exist is
  accepted and then spends all three of its start attempts failing to launch before parking as
  `dependency_failed` (R25) — a diagnosis the creating agent never sees. Because a task may sit
  armed for a long time and the catalog is editable, the same validation still runs at start: a
  specification that was valid at creation and is invalid by the time the task is admitted fails
  that start attempt exactly as it does today (R25, FS-09.R42). Creation-time acceptance is
  therefore a promise that the request was well formed when it was made, never a guarantee that the
  launch will succeed.
- **R24** — **Every task records who created it.** A task durably records whether a person
  or an agent created it and, for an agent, that agent's stable id, captured server-side at creation
  from the caller's token. An agent may cancel only a task whose recorded creator is that same agent
  id; the recorded launch generation is provenance only, so an agent that was stopped and resumed
  keeps the right to cancel work it created earlier, and a task created by a person can never be
  cancelled by an agent. A creator id supplied in a tool argument is never authority (TS-05.R17).

- **R39 (shipped 2026-09-26) — Task dependencies are selected by name.** Create and Re-arm offer a **Wait for**
  choice over named tasks and pipeline runs in the selected project rather than requiring an opaque
  id. Labels distinguish task/run, display name and current state; duplicate names remain
  distinguishable with secondary ids. Choosing a source records its stable id, never its name.
  Satisfying outcomes default to Success and offer the complete labelled choice set for the source's
  registered outcome vocabulary: tasks support success/failure/blocked/cancelled; pipeline runs support
  success/failure/cancelled (R3/R13). The UI does not infer success from an agent's live status or
  treat a stage's blocked report as a terminal run outcome. A selected work prerequisite requires
  at least one outcome. No dependency means immediate readiness under R5, as today.

  Advanced controls retain explicit task/run-id entry, signal names and the existing context-reference
  attachment fields; no context browser or discovery API is added. Named and manual selection edit
  the same dependency, not two hidden copies. Create keeps its existing capacity of one work-result
  prerequisite plus an optional signal; a general dependency-graph editor is outside this change.
  Re-arm remains whole-set replacement under R23: it shows the current waiting conditions and the
  proposed replacement, explicitly says unlisted conditions will be removed, and never implies an
  additive edit. Empty replacement explicitly means removing all waits. R23's eligibility and
  the server's atomic graph validation remain authoritative.
- **R40 (shipped 2026-09-26) — Dependency choices remain honest when data is partial.** Task/run choices
  distinguish loading, failed, empty and partially loaded lists; a failed read never looks like no
  available work. Run history exposes Load more while retained pages remain and does not silently
  stop at the first page. Changing project clears the previous project's dependency selection;
  refreshing a list or changing between named/manual entry never silently substitutes another id.
  An unavailable selected source remains identifiable and correctable, and a refused Create/Re-arm
  keeps the user's draft and reports the server reason. Advanced disclosures retain their values
  and expose any field that needs correction. Existing task launch/runtime, retry and signal firing
  semantics remain unchanged.

### 2.5 Project-grouped work in motion

- **R41** (shipped 2026-10-03) — **Tasks opens on work in motion across projects.** The desktop Tasks
  route defaults to All projects; an explicit project filter, including existing `?project=` links,
  narrows it. Each project has a readable heading and counts of unfinished and attention tasks.
  Related work appears as compact connected rows, with task name, state and a short explanation of
  its wait or attention reason leading; creator and executing agent are separate secondary labels.
  Projects with no retained tasks do not occupy empty sections in All projects. A focused empty
  project and a globally empty page explain that agent-created tasks appear here, without making
  manual creation the primary action. Per-project loading and read failures remain distinguishable
  from an empty project and do not hide successfully loaded projects. This supersedes R14's
  single-project presentation, not its control capabilities, and specializes FS-12.R49/R55 only
  for this page's new hierarchy.
- **R42** (shipped 2026-10-03) — **Groups express recorded relationships, not guessed workflows.** Within
  a project, tasks connected by task-result prerequisites or recorded parent/delegation lineage
  belong to one related-work group; unrelated tasks remain independent even when their creator is
  the same agent. Prerequisite links say which result permits progress; delegation links describe
  parentage and never imply a start condition. Branches and joins remain explicit without repeating
  a task as separate work. Pipeline-run prerequisites and named signals appear as external waiting
  conditions; common creator, signal, or pipeline identity alone does not invent task dependency
  edges. Pipeline lineage offers a run link. A missing/deleted related record remains labelled
  unavailable; it never becomes an inferred success, a fabricated task, or a cross-project group.
  Future work means already-created successors, not predicted tasks or a promise they will run.
- **R43** (shipped 2026-10-03) — **Active relationships retain useful history.** A group remains in the
  primary view while any task is unfinished or has pending runtime cleanup. Completed predecessors
  and other finished members stay available as quiet context alongside active and waiting work;
  long completed stretches may collapse behind an explicit count, with their connections preserved.
  Entirely finished groups with settled cleanup move into collapsed Completed history within their
  project. History labels distinguish success, failure, blocked and cancelled outcomes rather than
  showing all finished work as successful. Attention counts/reasons remain visible on collapsed
  groups and history when applicable. Live updates preserve focus, open task details and mutation
  drafts; a group being inspected may remain visibly marked finished in place until that inspection
  closes, rather than disappearing mid-action. No task is archived, deleted, or completed by this
  presentation rule.
- **R44** (shipped 2026-10-03) — **State and detail explain progress and recovery.** Rows distinguish
  armed prerequisites, ready admission, starting, running, durable waiting, ready-to-resume,
  interrupted, dependency failure, and finishing/yielding cleanup using the authoritative task
  state and available transition information. Readiness alone is not proof of capacity exhaustion;
  show a specific cause only when reported. A ready task that needs to create or wake a runtime
  shows “Waiting for a runtime slot” when the server reports a full launch budget. Detail exposes
  the instruction, current prerequisites, recorded result and outputs when present, creator,
  assignee and related agent/run links. An
  unavailable agent retains its identity without a misleading live-chat link. Existing eligible
  Retry, Re-arm, Cancel, Record result and Delete controls remain available in task detail; owned
  pipeline work directs the person to the run for operations forbidden by R36. Refused mutations
  retain input and show their reason. Waiting and cleanup are not unexpected interruption and must
  not offer an execution retry as cleanup repair. Reconnect/refetch refreshes the recorded truth;
  failed refreshes mark retained data as stale rather than claiming it is live.
- **R45** (shipped 2026-10-03) — **Human authoring is an exceptional bottom action.** Create task manually
  is a labelled, keyboard-operable disclosure below project work and history, closed on entry.
  Opening it exposes the existing form and prerequisite capacity under R39–R40, with an explicit
  project selector in All projects and the focused project preselected otherwise. No task can be
  submitted without a concrete project. Closing and reopening retains the in-page draft; changing
  its project clears incompatible dependency choices as R40 requires. Validation reopens/focuses the
  affected field and submission feedback remains visible. Signal firing is a secondary bottom
  control with an explicit project and the existing project-wide release semantics; a signal wait
  can link to that control without firing it. An untouched task, schedule or signal form takes
  its project from the current filter. Once someone edits a draft, it keeps its chosen project
  across filter changes. No new authoring API, graph editor, creator-grouping
  mode, scheduling behavior, permission, retention policy or phone flow is introduced.

- **R46 (shipped 2026-10-08)** — In Tasks, every parent with retained delegated descendants has a separate
  **Collapse tasks / Expand tasks** disclosure at any delegation level. Collapsing a stage leaves
  its own row visible and hides its descendants, without collapsing task details or changing work.
  The parent shows the hidden-task count, unfinished count and attention/cleanup summary; new hidden
  attention stays visible there. Expanding restores descendants and their existing nested choices.
  All levels initially expand. Choices survive refresh and route navigation in the current browser
  session, keyed by project/task identity; they do not alter execution or server state.
- **R47 (shipped 2026-10-08)** — Collapse follows recorded parent-task lineage, never dependency edges,
  visual indentation or shared creator/run identity. A task remains reachable exactly once even
  when prerequisites cross a collapsed branch: visible boundary links identify the hidden source
  and offer revealing its ancestor path. Missing parents and invalid lineage do not silently hide
  work. A task under active inspection or mutation stays visible until that interaction finishes;
  collapsing its ancestor preserves detail drafts and returns focus to the disclosure when eligible.
- **R48 (shipped 2026-10-08)** — A Think Tank pipeline stage is represented by one room-backed stage task,
  whose execution and result source are labelled **Think Tank**. It has no synthetic assigned agent
  and no ordinary task launch slot. FS-14.R83's published judge synthesis supplies its host-recorded
  success and named output; Stop supplies cancellation. Only the pipeline creates this task kind.
  Person/agent task creation and generic result, Retry, Re-arm and delete controls cannot bypass its
  pipeline/room authority. The task links to its room and run, and retains ordinary result/lineage
  visibility. Tasks created during its room-owned turns are recorded stage descendants and follow
  existing stage cleanup/project boundaries; private work is not attributed by membership alone.
  Setup/discussion/judging show room execution; a room pause/private-work wait shows waiting,
  and explicit failure shows interrupted/needs attention. Completed synthesis awaiting acceptance
  shows FS-14.R86's output-acceptance state and recovery. No task success appears before that
  acceptance. This specializes R2–R4/R7/R16/R22 only for the room-backed stage; ordinary tasks are unchanged.
- **R49 (shipped 2026-10-17) — Every assignment says how it ends.** The first prompt a new task
  agent receives is the task's instruction exactly as authored, followed by one code-owned paragraph;
  R26's activation for an existing, woken, retried or continued assignee carries the same paragraph.
  It says the message is a Chuck task readable through R11 and that the work ends only when the
  agent calls `report_task_result` with `success`, `failure` or `blocked` — a final chat message
  records nothing. One shared helper composes both, and it adds no task id or payload. Keeping the
  instruction first preserves a deliberately authored leading command; because that command is the
  assignee provider's own, the agent-facing task guidance tells authors to invoke a project skill in
  the assignee's skill form (Codex `$name`), since a provider-native mode such as Codex `/review`
  may be unable to call Chuck tools and so can never report. R3 is unchanged: idle or final text
  still records no outcome.
  Task guidance keeps routine progress and user-requested adjustments in the final task result,
  without separate acknowledgements or completion mail. Agents act on direct user instructions
  without routinely forwarding them; earlier mail is useful when the recipient or another agent
  must act, a coordination risk needs attention, or a decision is required. Use deferred mail when
  no immediate action is needed. This is communication guidance, not a ban on material updates or
  a change to messaging authority, delivery defaults or result acceptance.
- **R50 (shipped 2026-10-18) — A launch specification names its dashboard group.** The scoped `create_task`
  tool accepts an optional group for the agent a launch-spec task starts, so an orchestrating agent
  such as Chucky places the work it delegates into a project group itself instead of telling the
  user to use the CLI. The label is the same project-scoped group FS-01's launch `--group` sets:
  naming a label no agent carries yet creates that group, and surrounding whitespace is trimmed.
  It is chosen once, stored on the durable task row, and applied when Chuck launches the task's
  agent; an empty group launches ungrouped exactly as today. The reserved ungrouped label is
  rejected at creation with R20's validation error, and naming a group together with an existing
  agent target is rejected under R20 rather than silently dropped — regrouping an existing agent
  stays an identity edit. A label longer than the shared group-name bound (TS-03.R56) is also
  rejected at creation without writing a task. HTTP task authoring and the Tasks view do not gain
  this field; task HTTP reads report the stored group beside the other launch inputs.

### 2.6 Timed and recurring starts

- **R51 (shipped 2026-10-23) — A task can wait for a clock time.** A fourth arm type, **time**, names one
  instant: a local wall-clock date and time interpreted in the Mac's current time zone when the
  arm is created and stored as that absolute instant. It is satisfied when Chuck observes that the
  instant has passed, and it combines with the other arm types by the same conjunction as R5, so
  "at 17:30 and after task X succeeds" needs nothing else. A task carries at most one time arm. A
  time already in the past at creation is rejected under R20 rather than satisfied immediately.
  Waiting for capacity or for another arm after the time arm is satisfied is never "late" (R19).
- **R52 (shipped 2026-10-23) — "Run only on time" decides what a missed time means.** Every time arm and
  every schedule (R53) carries a **Run only on time** choice, on by default. A time is *missed*
  when Chuck was not running, or the Mac was asleep, at the scheduled instant and first observes it
  more than five minutes later. With the choice on, a missed one-time arm becomes `unsatisfiable`
  with the reason "missed start time", which parks its task under R8 for a person or creator to
  re-arm or cancel; a missed schedule occurrence is recorded as missed and creates no task. With
  the choice off, a missed one-time arm is satisfied on first observation and the task is marked
  *started late*; a schedule that missed one or more occurrences creates exactly one late
  occurrence task for the most recent of them and records the older ones as missed. Chuck never
  wakes the Mac and never creates a burst of catch-up tasks.
- **R53 (shipped 2026-10-23) — A schedule creates a new task at each occurrence.** A finished task is never
  re-run (§3), so repetition is a separate durable, project-scoped **schedule**: a display name,
  a task template (instruction, existing-agent or launch-specification target with R27/R29/R50
  launch inputs, and context attachments under R10), a recurrence rule (R54), Run only on time
  (R52), its creator (R24), and an active or paused state. At each occurrence Chuck creates one
  ordinary task from the template — no other arm, creator recorded as the schedule — linked to its
  schedule and occurrence instant. That task then follows every rule in this specification: it
  is budgeted, gated, reported, and can be a prerequisite for other work. A schedule never starts
  an agent itself and never starts a pipeline run.
- **R54 (shipped 2026-10-23) — Recurrence is a small closed rule, not cron.** A rule names a start date, one
  or more times of day, a frequency — daily, weekdays (Monday–Friday), weekly on one or more
  chosen weekdays, or every N days or N weeks — and an end: never, after N occurrences, or after a
  last date. Every scheduled occurrence counts toward N whether it ran, was missed, or was paused
  through, so "every Sunday for 3 weeks" ends after the third Sunday. Times are local wall-clock
  times in the Mac's current time zone, so "9 AM daily" stays 9 AM across daylight-saving changes;
  a time skipped by a change occurs at the first valid minute after it, and a repeated time occurs
  once. No cron expression, sub-daily interval, calendar exception, or OR is accepted.
- **R55 (shipped 2026-10-23) — Overlap is allowed.** An occurrence creates its task even when an earlier
  occurrence's task is unfinished. Existing-agent targets still serialize through R2's per-agent
  claim and launch-spec occurrences through R7's budget; nothing about one occurrence cancels,
  skips, or waits for another.
- **R56 (shipped 2026-10-23) — Schedules are managed like tasks.** People manage every schedule over the
  local HTTP API and in a Schedules section of the Tasks view that shows each schedule's rule in
  words, next occurrence, last occurrence with its task state or "missed", and Run only on time,
  with Create, Edit, Pause, Resume, and Delete. A token-bound agent creates schedules through a
  scoped tool with the same target, selector, and validation rules as `create_task` (R12), and
  may pause, resume, or delete only schedules it created (R24). Editing changes only future
  occurrences; pausing records the occurrences it passes over as paused, and resuming never
  replays them. Deleting a schedule stops future occurrences and leaves every task it created as an
  ordinary task. A schedule whose rule has ended is retained as finished until deleted.
- **R57 (shipped 2026-10-23) — A schedule that cannot run pauses visibly.** When an occurrence comes due while
  the schedule's existing-agent target is archived or deleted, or its project is archived or deleted, the
  schedule pauses itself with that reason and counts toward the Tasks needs-attention indicator
  (FS-02.R44) instead of creating an occurrence task that would park at once. Resuming revalidates the target. Invalid schedules —
  empty rule, no time of day or a repeated one, N below 1, an end before the start, a
  terminal-interface target, or a group with an existing-agent target — are rejected under R20 and
  create nothing.
- **R58 (shipped 2026-10-23) — Times survive restart without guessing.** Time arms and schedules are durable
  rows; after a restart or wake Chuck re-evaluates them against the clock and applies R52 to any
  instant it did not observe. No occurrence is created twice, including across a crash between
  creating an occurrence task and recording that the occurrence was handled.

- **R59 (shipped 2026-11-04) — Task creation uses the standard Chuck form hierarchy.** The manual-create
  disclosure keeps project/name, instructions, agent setup and optional start time visible in a
  bounded, inset form. Agent setup retains new/existing targeting, persona and runtime controls;
  backend, model and effort are catalog choices rather than raw identifiers, sharing the task and
  schedule target editor. Changing backend/model resets incompatible runtime overrides. Work
  prerequisites, signals and context-reference attachments live in a closed **Advanced** disclosure.
  Its summary identifies configured options when collapsed; toggling retains the draft and a
  dependency validation error opens it for correction. Existing payloads, time semantics, project
  resets, feedback and Re-arm behavior are preserved. This refines R39/R45's creation composition.

- **R60 — Task turns include their current assignment.** For fresh task agents,
  existing or woken assignees, retries, and resumed waits, Chuck supplies the authored instruction
  directly in the turn, followed by separately labelled Chuck assignment context: task identity,
  current execution handle, attached-reference descriptors, observed child changes when applicable,
  and current pipeline context/decision contract when applicable. Fresh task launches retain the
  authored instruction verbatim at the provider-leading position. Existing-agent assignments and
  all continuations instead begin with a short attributed assignment/continuation heading, with
  the verbatim instruction supplied as assignment content: do not turn previously pulled task text
  into a provider-native command or invoke a skill anew just because a task resumes. Assignment
  context does not repeat the instruction or embed attached file/transcript contents.
  The agent need not call `get_assigned_task` to discover its work or obtain its current handle.
  That tool remains available to refresh the assignment; an inline snapshot does not make later
  state changes disappear. Existing command/provider limitations remain unchanged.
  This supersedes R26's payload-free model prompt and mandatory assignment lookup, and R49's
  appended reporting/communication paragraph, not the durable activation record or explicit-result
  contract. No generic reporting reminder, acknowledgement policy or mail procedure is appended
  to the assignment. FS-18.R22 owns standing completion guidance, including the awareness opt-out.

- **R61 — Inline delivery preserves ownership and provenance.** Chuck builds the
  assignment for the admitted execution, not when its wake is queued. Tools can act only after
  that execution's task, runtime generation and turn are bound and its current handle is valid.
  Restart, Stop, Cancel, refused admission, quota holds and late callbacks retain the existing
  recovery/ownership rules; an inline snapshot is no authority to replay or complete work.
  An agent-authored assignment remains attributed as assigned work, not human approval. Queued
  human input retains its separate attribution, attachments and delivery receipt. Lookup/build
  failure prevents an incomplete assignment from being sent and uses the existing start-failure
  or interruption path with an actionable reason. No task schema, outcome vocabulary, context grant,
  retained-history policy or permission changes are introduced.

### 2.7 Desktop Tasks reading layout

- **R62 — Scan task state and inspect the same work in place.** On the desktop
  Tasks page, each related-work group or standalone task occupies one compact surface in a
  single column under its project. Related tasks remain individual entries with a common
  reading order and a separate descendant disclosure where applicable. Each entry leads
  with its full task name and authoritative state or outcome. Show the reason for a current
  wait, interruption or cleanup, the executing agent or target when available, and enough
  recorded relationship context to follow the work. Keep the Reveal affordance on visible
  cross-branch prerequisites when their source is hidden. Give attention items stronger
  emphasis and completed context lower emphasis while keeping both readable. Opening an
  entry exposes the full relationships, creator, instructions, results, outputs and eligible
  actions in place. Schedules and completed history remain distinct and below active work
  within their project. Keep the project selector beside the page heading, with scope counts
  below it and per-project counts in All projects. Existing controls, project filtering,
  attention counts, draft and focus continuity, and the work and recovery semantics in
  R41–R48 and R56–R59 still apply.

## 3. States & transitions

- **Task:** `armed` (at least one arm unsatisfied) → `ready` (every arm satisfied; eligible, and
  waiting for capacity if the budget is full) → `starting` (capacity and an exclusive assignment claim
  granted, a start attempt under way, naming the agent and generation it targets) → `running` (the
  assignment has crossed into a confirmed runtime) → `finished` (one outcome recorded). `running`
  means the agent is genuinely up and holding the assignment; nothing that is not running is
  `running`.
  `starting` → `ready` when a start attempt is abandoned without confirmation and may be retried, and
  `starting` → `dependency_failed` when its bounded start attempts are exhausted or its target became
  ineligible. `running` → `interrupted` when the assignee goes away before recording a result (R16),
  which is also where a `running` task lands after a restart (R17). `interrupted` → `ready` on retry
  and `interrupted` → `finished` when a person records a result (R22). `armed` or `ready` →
  `dependency_failed` when an arm becomes unsatisfiable (R8), and `dependency_failed` → `armed` or
  `ready` on re-arm, or → `ready` on retry only when it was parked by exhausted start attempts (R23).
  Any state → `finished` with outcome `cancelled` on an explicit cancel. `finished` is terminal; a
  finished task is re-run only by creating a new task.
- **Arm:** `unsatisfied` → `satisfied` when its prerequisite reaches an outcome inside its satisfying
  set or its signal is fired; `unsatisfied` → `unsatisfiable` when its prerequisite reaches any other
  terminal outcome, is parked, or is deleted. An arm never returns from `satisfied` to `unsatisfied`,
  and deleting a prerequisite whose result already satisfied an arm leaves that arm satisfied (R18).
  An `unsatisfiable` arm is never repaired in place; re-arming replaces the whole set (R23).
  Cancellation leaves arm states as recorded; a `finished` task's `unsatisfied` arm is history and
  is presented as not met (never fired, for a signal), not as a live wait with a signal control.
- **Outcome:** absent in every non-terminal state — `armed`, `ready`, `starting`, `running`,
  `interrupted`, and `dependency_failed` — and exactly one value once `finished`. There is no state in
  which an outcome is partially recorded. An accepted outcome is immutable, and it records whether an
  agent or a person supplied it (R22).
- **Assignment and runtime claim — reserved first, confirmed second.** A task *reserves* its target
  agent when it is admitted to `starting`, recording the agent id, the generation it intends to act
  on, and whether that start will create, wake, or borrow the runtime (R4). The reservation is what
  the exclusive assignment claim (R2) holds and what recovery reads, and it exists before any effect
  precisely so a crash mid-start is identifiable. It is *confirmed* into durable assignee membership
  only when the assignment crosses into a live runtime and the task becomes `running`; membership is
  what authorizes reading attached context (R10). An abandoned reservation releases the claim and
  authorizes nothing. A confirmed assignee is retained as durable provenance afterwards, including
  after that agent stops or is archived, and its claim is held until the task's result is recorded
  and, for an agent-reported result, that reporting turn has ended. Reassignment does not exist in
  this feature, so the assignee is written once. That membership is separate from the per-launch MCP
  registration, which is torn down whenever the runtime exits and re-established on the next one.
- **Attachment:** absent → attached → removed with its task. Attachment state is independent of task
  state, of the canonical reference, and of every direct grant.

## 4. Edge cases & errors

- **R15** — **Cyclic and invalid graphs are rejected atomically.** Creating or re-arming a
  task whose arms would introduce a cycle, name itself, name an unknown or cross-project prerequisite,
  name an empty satisfying set, name a terminal-interface or archived target agent, or exceed the
  bounded arm and attachment counts returns a typed error and creates or changes no task, arm,
  attachment, or agent. A task graph is always acyclic.
- **R16** — **An agent that goes away without reporting leaves the task interrupted.**
  If an assigned agent exits, crashes, is stopped by a person, or has its runtime switched before
  recording an outcome, the task moves to `interrupted`, releases its runtime claim and its budget
  slot, records why its agent went away, and is presented as needing attention. It does not stay
  `running`, because nothing is running. Chuck never converts that exit into `success` or
  `failure`, and dependents keep waiting rather than advancing on a guess. A person may record an
  outcome (R22), retry the task (R23), or cancel it.
- **R17** — **A restart ends every task runtime rather than adopting it.** Chuck
  deliberately does not re-adopt an agent process that outlived a previous server (FS-01.R20), so
  after a restart no task runtime is owned and none can be trusted to still hold its assignment.
  Recovery therefore never claims one survived. Armed and ready tasks are re-evaluated from their
  durable rows and satisfied arms stay satisfied. A task that was `starting` is resolved by the
  reservation it recorded. If that start would have created or woken the runtime, the leftover agent
  is reaped through the ordinary orphan path (FS-01.R21) and the task returns to `ready` to be started
  once more within its attempt limit (R25). If it would have borrowed a runtime that was already up
  for someone else's reasons, that runtime is never touched — R4's promise does not lapse because
  Chuck restarted — and because it cannot be known whether the assignment reached that
  conversation, the task becomes `interrupted` for a person to resolve rather than being silently
  delivered twice. A task that was `running` becomes `interrupted` under R16, because its agent is now
  an unowned orphan. A task whose result was already recorded stays finished, and any stop and
  release its reporting turn never completed is finished during recovery. Budget slots are recomputed from surviving claims. Nothing is resumed on a guess
  and no unit of work gets two agents, matching FS-14.R14.
- **R18** — **Deletion has narrow effects, decided per dependent, and never abandons a
  runtime.** Deletion is rejected with a typed error while a task still owns something live: while it
  is `starting` or `running`, and while a finished or cancelled task's stop and release have not
  completed. Cancel it first and let its cleanup finish, then delete. This keeps the task row — the
  only record of the runtime claim, the budget slot, and the pending release — alive until nothing
  depends on it, so deleting can never strand a running agent or leak a slot. Deleting an otherwise
  eligible task removes its arms, its attachments, and its work-derived context route. Its recorded
  result is not removed: a result is keyed to its source and outlives the task that produced it, so a dependent
  whose arm that result already satisfied is completely unaffected, whatever state that dependent is
  in. Only an arm still waiting on the deleted task becomes unsatisfiable, which parks its `armed` or
  `ready` dependent under R8. A dependent that is already `starting`, `running`, `interrupted`, or
  `finished` has passed its arms and is never reopened or parked. Deletion does not delete the
  assigned agent, its transcript, its archive entry, the canonical context reference, any direct
  grant, or any pipeline run. Deleting or archiving an agent does not delete a task; the task retains
  the agent id as provenance and, if it was still `running`, becomes `interrupted` under R16.
- **R19** — **Existing lifecycle and archive gates still apply.** Starting a task obeys the
  same rules as any other start: an archived agent or archived project cannot be started into, a
  stopped agent is resumed only when it satisfies FS-01.R33's wake gates, pipeline history alone
  never blocks a task (FS-14.R74), and a task-started turn resets the messaging turn budget (FS-06.R11–R12)
  exactly as an activation turn does. A target that has become ineligible parks the task under R8
  rather than failing silently or retrying forever. Waiting for capacity (R7) is not a lifecycle gate:
  it delays a start, never fails one.
- **R20** — **Invalid task operations are typed and atomic.** Reporting an outcome for a
  task the caller is not assigned to, reporting twice, reporting an outcome outside the vocabulary,
  reporting an over-limit summary, cancelling a finished task, cancelling a task the caller did not
  create (R24), recording a person result on a task that is neither `running` nor `interrupted` (R22),
  retrying a task parked as `arm_unsatisfiable` (R23), re-arming a task outside `armed`, `ready`, or
  `dependency_failed` (R23), re-arming into a cycle (R15), deleting a task that still owns a runtime
  or an unfinished release (R18), firing a signal outside the caller's project, or attaching a
  reference the caller cannot read returns a stable typed error and mutates nothing.

### 4.1 Work management for a persistent orchestrator

- **R30** (shipped 2026-09-13) — An orchestrator can inspect the durable state, assignee, and reported
  results of work it created, including after it resumes. Assignment context makes relevant prior
  results available without requiring an out-of-band completion message. Discovery is bounded and
  does not require repeatedly polling for completion. A current run orchestrator additionally reads
  and manages its run's work under FS-14.R73; this is scoped run authority, not project-wide control.
- **R31** (shipped 2026-09-13) — An agent can perform the existing Retry and Re-arm repairs on work it
  created, with the same state validation and immutable-result rules as the human operations. It can
  cancel its unfinished work and create replacement or additional tasks, including tasks addressed
  to earlier implementors. Replacing work does not erase its history or rewrite an accepted result.
- **R32** (shipped 2026-09-13) — An orchestrator holding an active stage task can receive durable child-work
  outcomes and continue coordinating that same assignment without completing it merely to free its
  assignment slot. It can await relevant work without polling or creating a second active task for
  itself. A child failure is information it can act on, not an automatic failure of its stage task.
- **R33** (shipped 2026-09-13) — An assigned agent can durably wait for a bounded set of work revisions to
  change. Waiting leaves its assignment unfinished and exclusively assigned, records no outcome,
  and resumes it when any watched task changes to a result or needs attention. Already-changed work
  is returned immediately. No satisfying-outcome predicate is needed: the orchestrator decides what
  a failure, interruption, or cancellation means. Waiting on its own task or work targeting the
  same exclusively assigned agent is refused with an actionable error; waiting is not a task arm.
- **R34** (shipped 2026-09-13) — A task that waits yields after its current reporting/tool turn ends.
  Chuck stops only a runtime that task created or woke and releases its capacity slot while
  retaining assignment identity and attached-context membership. Wake resumes the same task and
  agent through normal admission; it never creates a second task or fabricates completion. A
  borrowed runtime stays up. Waiting and ready-to-resume are visible states distinct from an
  unexpected interruption. The operator confirmed this stop/resume design on 2026-09-12.
- **R35** (shipped 2026-09-13) — Work created from an assigned task inherits durable parent and run/stage
  provenance. Creating or repairing work checks its owner's closure atomically, so stopping a run
  cannot race with a delegate that adds escaping work. Reports keep source task identity, summary,
  details, and named outputs available for supervision and later assignments without copying full
  transcripts. Stage tasks use the same result operation as ordinary tasks, with the extra stage
  output and current-assignment checks required by FS-14.R64.
- **R36** (shipped 2026-09-13) — Pipeline ownership specializes generic task controls only where required:
  stages cannot be directly re-armed, manually passed, or deleted out from under retained run history;
  run controls provide their valid recovery path. Cancelling a run's borrowed task cancels its
  matching executing turn before release, while preserving the borrowed runtime and unrelated turns.
  Ordinary unowned task behavior remains unchanged except for the explicit new inspection, repair,
  and wait capabilities.
- **R37** (shipped 2026-09-13) — A dedicated stage coordinator is managed child work under FS-14.R75–R76,
  never the authoritative stage task. It reports its own result upward and manages its delegated
  descendants; only the standing owner holds run-wide authority and reports the stage outcome.
  Best-effort deferred mail under FS-14.R78 communicates material standing-owner interventions
  without requiring coordinator permission. An explicit standing-owner-created successor can continue
  the delegated scope with context supplied by its owner through assignment or ordinary mail,
  without automatic inbox/history transfer, preserving original task lineage and
  immutable results. Automatic child creation and replay create no duplicate coordinator.
- **R38** (shipped 2026-09-13) — Pending yield, stop and release cleanup retries transient failures
  automatically under FS-14.R77. Waiting/finishing/stopping remain honest about outstanding cleanup;
  ordinary contention or transient failure neither consumes a task execution attempt nor requires
  human Retry. Persistent or unsafe failures retain their claims and expose the reason and a
  cleanup-only repair action. Successful automatic repair clears derived attention.

## 5. Acceptance criteria

- **A20** (shipped 2026-09-13; R30–R32) — A fake-provider orchestrator holds one stage assignment while
  children complete or fail, receives their durable outcomes, inspects reported details, retries an
  interrupted child, repairs an unsatisfiable arm, and creates replacement work. Verify no polling
  turn or second active self-assignment is needed; restart retains outcomes, and the creator cannot
  use these operations to control unrelated work. Check that old results remain immutable.
- **A21** (shipped 2026-09-13; R33–R34) — With task capacity one, a parent creates a child, yields, receives
  the child's failure without polling, repairs the work, and finishes. Repeat with nested parents,
  a borrowed runtime, a child completed before wait registration, and completion during parent
  release. Assert exclusive assignment, no lost wake or second prompt, and preserved conversation.
- **A22** (shipped 2026-09-13; R33–R36) — Restart before/after wait registration, turn-end yield, stop, and
  wake admission; inject stale results and cleanup failures. Assert no false success, no capacity
  leak, no orphan adoption, and no stopped-run wake. Deleting a watched task wakes with retained
  result/deletion evidence; a same-assignee wait is refused instead of deadlocking.
- **A23** (shipped 2026-09-13; R37) — Task/MCP tests prove a managed stage coordinator can manage its
  delegated subtree but cannot inspect unrelated run work or report for the standing stage task.
  Send a best-effort FYI about a standing intervention while the coordinator waits; queued mail
  arrives on its next natural turn. Missing mail never blocks an otherwise valid intervention.
  Replacement transfers no inbox; the standing owner supplies context through assignment or mail.
  No implicit ownership transfer, duplicate effect or second assignment occurs. An explicit
  successor inherits only the prior coordinator's scope; immutable history stays intact.
- **A24** (shipped 2026-09-13; R38) — Inject transient and persistent yield/release/stop failures with a
  fake clock and restart. Assert persisted backoff, one effect owner, eventual automatic success,
  no premature claim release and no provider polling turns. Only persistent/non-recoverable cases
  produce human attention; manual cleanup repair never reruns task execution or rewrites a result.

Each names the verification that demonstrates it.

- **A1** (R1–R3, R5) — A task armed on another task's `success` stays `armed` until that
  prerequisite records `success`, survives a server restart in each state, and is unaffected by the
  prerequisite agent going `idle`, `done`, or `error` without a reported outcome: state and scheduler
  tests under `internal/state` and `internal/server`.
- **A2** (R6–R7) — A fan-in task armed on three prerequisites starts exactly once, only
  after the third records a satisfying outcome; a task targeting a stopped existing agent resumes it
  through the shared resume seam and a running one receives one bounded turn without consuming budget;
  a task reaches `running` only after its runtime is confirmed; and no provider prompt, mail row, or
  transcript event is produced to poll, wait, or announce completion: fake-ACP integration tests under
  `internal/server`.
- **A3** (R4, R16) — A task that launched its agent and a task that woke a stopped agent
  each stop that agent on finish, leaving it non-archived, resumable, and visible with status `done`;
  a task that borrowed a runtime already up for its own reasons releases its claim and leaves that
  agent running with its conversation intact; and an agent that exits without reporting leaves its
  task `interrupted` and needing attention, releases its claim and slot, and leaves dependents
  waiting; and the reporting agent always receives its tool response before any stop, with the claim
  and slot released at that turn's end rather than inside the call: lifecycle integration tests.
- **A4** (R8, R9, R15) — A prerequisite finishing outside its satisfying set parks the
  dependent as `dependency_failed` and propagates to its own dependents; a fired signal releases every
  arm waiting on that name and firing an unwatched name changes nothing; and a cyclic, self-naming,
  cross-project, or over-limit arm set is rejected without mutation: scheduler and state tests.
- **A5** (R10–R11) — An agent started for a task reads its instruction and attached
  reference ids with per-attachment labels in one call, reads an attached reference through its
  work-derived route, retains that route after the task finishes, loses it when the task is deleted,
  and is unaffected by hiding the same reference on the global direct-share list; the canonical
  reference and an unrelated direct grant are untouched throughout: MCP and `internal/contextref`
  integration tests.
- **A6** (R12, R20) — Tasks, arms, and attachments are created over HTTP and by a
  token-bound agent; a caller cannot report for a task it is not assigned to, report twice, or name
  another agent as reporter; every rejection is a stable typed error that mutates nothing: HTTP and
  MCP protocol tests.
- **A7** (R13) — A pipeline run completing with final outcome `success` registers
  `success`, one completing with another template-defined final outcome registers `failure`, and a
  stopped run registers `cancelled`, each releasing or parking a task armed on that run; the run's own
  routing, revisits, and recovery are unchanged: `internal/pipeline` and scheduler integration tests.
- **A8** (R14, R17–R19) — The Tasks view shows armed, ready-and-waiting, starting,
  running, interrupted, parked, and finished work with what each armed task waits on; a restart
  abandons a `starting` attempt, reaps its recorded agent, and starts the task exactly once more,
  turns a `running` task into `interrupted`, and completes a stop and release its reporting turn never
  finished; deleting a task parks only dependents whose arm was still waiting, while
  leaving its agent, transcript, canonical reference, and direct grants intact; and an archived target
  parks rather than retries. When a restart interruption write fails, a later dispatcher pass
  interrupts the original assignment and wakes its watchers. A replacement or quota-held assignment
  stays intact, and a borrowed runtime is left running. Verify with UI, restart and deletion tests,
  including SQLite interruption write and post-commit detail read failures.
- **A9** (R7, R21) — Fifteen tasks becoming ready with the budget set to four produce
  fifteen ready tasks and four running runtimes; each finish admits exactly one more in the order they
  became ready; a borrowed-runtime task starts regardless of the budget; lowering the budget below the
  running count stops nothing and admits nothing until the count falls; and the setting round-trips
  through settings with its default of ten. Lowering the limit before a reservation keeps the next
  charged task ready when the new limit is full, including across a settings read failure.
  Tasks made ready within one second retain readiness order across restart and bounded admission
  pages: scheduler, store and settings tests.
- **A10** (R16, R22–R23) — An assignee that crashes, is stopped, or is switched away leaves
  its task `interrupted` with its claim and slot released; retry returns it to `ready` and it runs to
  a real result on the same assignee it already had, asserted by agent id and by a new generation,
  while a launch-spec task that never confirmed an assignee launches a fresh one and a retry whose
  prior assignee was archived is rejected with a typed error; a person-recorded result finishes it and releases the claim at once; recording a
  result on an `armed` or `finished` task is rejected without mutation: lifecycle, scheduler, and HTTP
  tests.
- **A11** (R8, R23) — A task parked by an unsatisfiable arm is rejected for retry with an
  error naming re-arm, and re-arming it onto a different, already-satisfied prerequisite moves it to
  `ready` and it starts — so the parked state is demonstrably repairable rather than permanent:
  scheduler and HTTP tests. The Tasks view offers each park reason only the repair that can succeed:
  Retry on a task parked by exhausted start attempts, and Re-arm without Retry on one parked by an
  unsatisfiable arm: UI test.
- **A12** (R18) — Deleting a prerequisite parks a dependent whose arm was still waiting,
  and leaves untouched a dependent whose arm that prerequisite had already satisfied, in each of the
  `ready`, `starting`, `running`, `interrupted`, and `finished` dependent states: state tests covering
  every case.
- **A14** (R5, R13, R18) — A pipeline run cannot be deleted before it is terminal, and a
  run that reaches a terminal state registers its outcome in the same commit, so deleting it
  afterwards leaves every arm that waited on it already resolved — satisfied arms stay satisfied and
  non-matching ones are already parked — with no arm left waiting on a run that no longer exists:
  `internal/pipeline` and scheduler deletion tests.
- **A15** (R6, R11, R26) — A fake provider agent activated for a task receives the task
  instruction rather than the mail instruction, shows the task status text, and calls the assignment
  route to obtain its instruction and attached references; a mail activation for the same agent is
  unchanged: fake-ACP and activation tests.
- **A16** (R25) — Losing the assignment claim, finding the lifecycle busy, and waiting for
  capacity each return a task to `ready` without spending an attempt or losing its place; three real
  launch or resume failures park it as `dependency_failed` recording the last one; and an explicit
  Retry restores the full allowance: scheduler tests.
- **A17** (R4, R17–R18, R22) — Deleting a `starting`, `running`, or not-yet-released task
  is refused with a typed error and mutates nothing; a restart never stops a runtime a task borrowed
  and leaves that task `interrupted`; and a crash between committing a person-recorded result or a
  cancel and its stop leaves a durable release that recovery completes exactly once: deletion,
  restart, and lifecycle integration tests.
- **A13** (R2, R24) — Two tasks admitted concurrently for the same agent leave exactly one
  `starting` or `running` and the other `ready`, under repeated concurrent execution; and an agent can
  cancel a task it created, still can after being stopped and resumed, and cannot cancel a task
  created by another agent, by a person, or named by a spoofed argument: concurrency and MCP
  authorization tests.
- **A18** (R27, R28) — A launch-spec task created with an effort its model
  declares launches its agent at that effort, asserted on the composed launch spec, and beats a
  bound source's effort override; the same task created without one resolves to the model's
  `default_effort` as it does today; an effort the model does not declare, an unknown model, and an
  unknown backend are each rejected at creation with a typed field-named error that creates no task,
  over both `create_task` and `POST /api/tasks`; naming an existing agent target together with an
  effort is rejected the same way; and a task whose model's declared levels are edited to drop its
  effort after creation fails its start attempt rather than launching at a substituted level: MCP,
  HTTP, and task-dispatch tests, plus a Tasks-view test that the effort field round trips through
  create.

- **A19** (R29) — A launch-spec task created with fast mode on a
  declaring model launches its agent with fast mode requested, asserted on the composed launch spec;
  fast mode on a model that declares no capability is rejected at creation with a typed field-named
  error that creates no task, over both `create_task` and `POST /api/tasks`, and again at admission
  if the declaration is dropped after creation; naming an existing agent target together with a fast
  mode is rejected the same way; and a task whose model declares capability but whose live session
  does not advertise the option still launches, runs at normal speed, and records its agent's
  applied fast mode as off rather than failing the attempt. *Verify by* MCP, HTTP, and task-dispatch
  tests, a dispatch test against a `fakeacp` scenario that withholds the option, and a Tasks-view
  test that the fast-mode field round trips through create.

- **A25 (shipped 2026-09-26)** (R39) — Create a task after a named task, then after a named pipeline run; verify
  the existing typed arm payloads and source-specific outcome choices, including Cancelled and the
  absence of Blocked for runs. Exercise duplicate names, explicit-id fallback, an advanced signal and
  context reference, and creation with no waits. Re-arm a task carrying multiple existing arms and
  verify that the displayed replacement/removal matches the complete submitted set, including an
  explicitly empty set. *Verify by* Tasks component tests and FS-12.A24's rendered pass.
- **A26 (shipped 2026-09-26)** (R40) — Exercise a selected project's run beyond the first global history page,
  loading/error/empty states, project changes, disappearance of a selected source, and rejected
  mutations. No missing page is called an empty history, no refetch changes the selected id or loses
  draft values, and all existing mutation errors remain visible. *Verify by* Tasks component tests
  using paginated API fixtures and the rendered setup pass.

- **A27** (shipped 2026-10-03) (R41–R43) — In two projects, inspect a completed A → running B → armed C
  chain, a branching/joining dependency group, parent/child delegation, and unrelated tasks from
  the same creator. Identify the current work and C's release condition without opening an agent.
  Every task appears once, dependency and delegation labels differ, and project filtering retains
  the complete selected group's context. Missing predecessors and shared signal/run prerequisites
  do not invent edges. *Verify by* projection/component fixtures and a rendered desktop journey.
- **A28** (shipped 2026-10-03) (R43–R44) — Exercise running → finished while detail is open, durable wait
  → ready-to-resume, interruption, impossible prerequisites, pending cleanup and cleanup attention.
  Inspect the cause and use only eligible existing recovery; pipeline-owned work links to its run.
  Once settled and no longer inspected, a finished group enters collapsed history with its real
  outcomes; a completed predecessor of unfinished work stays in that active group. Refused actions
  preserve drafts. *Verify by* producer-shaped state fixtures, mutation tests and a rendered
  wait/recovery/completion journey.
- **A29** (shipped 2026-10-03) (R41, R44–R45) — Open Tasks with no project and through `?project=`, then
  exercise an empty project, one failed project among successful reads, stale refresh, reconnect,
  unavailable creator/assignee, and a long chain. Manual creation stays closed below the work;
  opening, closing and reopening preserves input, project changes clear only incompatible choices,
  and rejected submission stays recoverable. Signal firing names its project and remains explicit.
  *Verify by* query/component tests and rendered keyboard journeys at 1024px and a wider desktop
  viewport in Core, Sky & Grove and Studio, checking long names, non-color state labels, bounded
  indentation, focus retention and no page-level horizontal overflow. Implementation records the
  incumbent and resulting views; this design does not claim rendered acceptance.

- **A30 (shipped 2026-10-08)** (R46–R47) — Collapse a pipeline stage with coordinator → worker → reviewer
  descendants, independently collapse a nested parent, refresh and navigate away/back, then expand
  the stage. The stage remains visible, counts/attention update and nested choices/detail drafts
  survive. Collapse never changes tasks or hides a pending mutation. *Verify:* projection/component
  tests and a rendered keyboard/mouse journey in all appearances at 1024px and a wider desktop.
- **A31 (shipped 2026-10-08)** (R47) — Exercise dependency joins/cross-branch links, unavailable parents,
  invalid lineage, same-name tasks across projects and group membership changes. Each task remains
  reachable once; revealing a hidden prerequisite expands only its ancestor path. *Verify:* bounded
  projection fixtures and interaction tests, with representative cases in A30's rendered journey.
- **A32 (shipped 2026-10-08)** (R48) — A room-backed stage appears once in Tasks with its true execution
  source, room/run links and published result. No standing-agent activation or task-runtime slot is
  consumed; ordinary create/report/repair cannot impersonate that authority. *Verify:* serialized
  task HTTP/MCP refusal tests, Go-produced UI fixture and FS-14.A48's integration journey.
- **A33** (R49) — A launch-spec task's first prompt begins with its verbatim instruction and ends
  with the reporting paragraph; borrowed, woken and continued assignees receive the same paragraph
  in their activation. *Verify:* `internal/server/task_dispatch_test.go`. A credentialed Codex
  assignee given a `$review` skill instruction reads its task and records a result under the real
  provider approval policy (live receipt owed).
- **A34 (shipped 2026-10-18)** (R50) — An agent's `create_task` naming a new group launches its agent inside that group;
  the reserved label and a group on an existing-agent target are refused without creating a task.
  *Verify:* `internal/server/task_dispatch_test.go` and `internal/messaging/task_tools_test.go`.
- **A35 (shipped 2026-10-23)** (R51, R5) — With a controllable clock, a task armed on 17:30 and on another
  task's `success` stays `armed` after 17:30 until that success, then starts once; a past time is
  refused without writing a task. *Verify:* `internal/state/task_time_test.go`,
  `internal/server/task_http_test.go`.
- **A36 (shipped 2026-10-23)** (R52, R58) — With Chuck stopped across the start instant and restarted ten
  minutes later: Run only on time on parks the one-time task as "missed start time" and records
  a schedule occurrence as missed; off starts the task once marked late and, after three missed
  daily occurrences, creates exactly one late occurrence task. A restart three minutes late counts
  as on time. *Verify:* `internal/state/task_time_test.go`, `internal/state/task_schedules_test.go`,
  `internal/server/task_http_test.go`.
- **A37 (shipped 2026-10-23)** (R53–R54) — "Every Sunday at 9 AM for 3 weeks" creates ordinary tasks on
  exactly three Sundays and finishes; "daily at 9 AM" stays at 9 AM local across both
  daylight-saving transitions, and a time skipped by the change runs once at the next valid
  minute. *Verify:* `internal/recurrence/rule_test.go`, `internal/state/task_schedules_test.go`
  (fixed time zones).
- **A38 (shipped 2026-10-23)** (R55) — A daily schedule whose previous occurrence is still `running` creates
  the next task anyway; an existing-agent target leaves it ready and waiting, not failed.
  *Verify:* `internal/server/schedule_http_test.go`, `internal/state/task_schedules_test.go`.
- **A39 (shipped 2026-10-23)** (R56–R57) — Over HTTP and the scoped tool: create, edit, pause, resume, and
  delete a schedule; an agent cannot pause or delete a schedule it did not create; paused
  occurrences are not replayed on resume; deleting keeps its tasks; archiving the target agent
  or deleting the project pauses the schedule with a reason and raises the needs-attention count. *Verify:*
  `internal/server/schedule_http_test.go`, `internal/messaging/task_tools_test.go`,
  `ui/src/features/tasks/TasksPage.test.tsx`.
- **A40 (shipped 2026-10-23)** (R51–R52, R56) — In the desktop Tasks view, create a one-time 17:30 task and a
  weekly schedule, see the rule in words with its next occurrence, toggle Run only on time, and
  pause and resume it, by keyboard in all three skins. *Verify:*
  `ui/src/features/tasks/TasksPage.test.tsx` plus a rendered Chromium journey (2026-10-23, Core,
  Sky & Grove and Studio at 1440 and 1024; a self-paused row is covered by the UI test only).

- **A41** (R59) — Open manual creation: instructions, agent setup and timing are visible,
  while dependencies/signals/context start collapsed. Configure Advanced, collapse/reopen and submit;
  verify the retained dependency/context payload and visible validation recovery. Choose catalog
  runtime overrides and change backend/model to confirm stale effort/fast values are cleared.
  Render at 1024px and 1440px in every built-in appearance without clipping or escaped controls.

- **A42 (planned)** (R60–R61) — With the existing fake provider, launch a new task, assign an
  existing idle agent, wake a stopped assignee, retry an interrupted task and resume a child wait.
  Each turn carries the exact authored instruction once plus current assignment context; an
  immediate first tool action can report or wait with the supplied handle without a lookup.
  Verify attached references, changed/deleted child evidence and pipeline decision context against
  an independent task fixture and explicit lookup. Delayed dispatch must read the latest state.
  Extend `internal/server/task_dispatch_test.go`, task-wait and pipeline integration fixtures.

- **A43 (planned)** (R61) — Interleave admission/confirmation with Stop, Cancel, provider failure,
  generation replacement, quota hold and restart. No refused turn submits an assignment; a confirmed
  execution is bound before any provider tool callback. No obsolete handle can report or yield,
  terminal/cancelled work is not replayed, and queued human input retains its recovery receipt.
  Extend existing runtime turn-boundary, server dispatch, quota and state task tests.

- **A44 (planned)** (R60, FS-18.R22–R23) — Pinned Claude and Codex task smokes use their project-skill
  invocation syntax on fresh launches without generic reporting prose. Existing-agent and resumed
  task turns deliver the instruction as attributed assignment content without native-command replay.
  An aware worker reports a real result from the inline assignment without an initial lookup;
  an unaware worker receives the same assignment data without fallback completion advice. Record
  actual provider/model observations separately from deterministic delivery tests; no universal
  model-adherence claim or guarantee that an unaware agent completes its task is made.

- **A45** (R62) — From All projects, identify an interrupted task and a multi-task
  group's running, waiting and completed members without opening detail. Locate the waiting
  condition, expand a task to inspect its recorded relationships and eligible recovery, and
  keep the disclosure and draft in place through a refresh. With a long project and task
  name, deep delegation, a long prerequisite list, a paused schedule and settled history,
  the operator can still reach distinct task and descendant controls by keyboard, see
  visible focus, and read each state without relying on color or horizontal page scrolling.
  *Verify by* the rendered desktop Tasks route at 1024px and a wider desktop viewport in
  Core, Sky & Grove, Studio and Boring Night, and the applicable A27–A32 and A39–A41
  behavior checks.

## 6. Deviations & open decisions

- **Inline assignment delivery (implemented 2026-11-21):** R60–R61 replace only R26/R49/A15/A33's
  prompt/pull requirements on implementation. Explicit lookup, result acceptance, durable
  activation claims, task ownership and recovery remain authoritative. FS-18.R22–R23 owns the
  accompanying standing-context and progressively loaded guidance cleanup.

- **Quota continuation (implemented 2026-10-11):** FS-01.R40–R45 specializes interruption/recovery
  only for a provider-confirmed quota interruption. The same task/assignee remains unfinished; its
  schedule is a host continuation intent, not a second task or a result/prerequisite. It includes
  pipeline and room-owned work through their owners. The no-time-based-starts exclusion below still
  excludes general timers/cron; only this narrow quota recovery may use a verified provider reset.
  Task hold/admission is implemented in `internal/server/quota.go`,
  `internal/server/task_dispatcher.go`, and `internal/state/quota_owners.go`; regressions are in
  `internal/server/quota_dispatch_test.go` and `internal/state/quota_test.go`. Current supported
  provider paths have no verified reset timestamp, so they do not create timed schedules; FS-01.A28
  remains owed.

- **Collapse and room-backed stage tasks (shipped 2026-10-08).** R46–R48 shipped; room-owned turns
  now attribute created tasks as stage descendants. Invalid lineage — a cycle or a chain that never
  reaches a root — always renders visible.
- **Work-in-motion redesign.** R41–R45 and A27–A29 shipped 2026-10-03. Rendered acceptance used
  the real UI against the Go-marshalled task fixture in all three skins at 1024px and 1440px; a
  live multi-agent journey through the built binary was not run. Optional collapsing of long
  completed stretches inside an active group (R43) is not implemented: every member stays visible.
  Existing task lifecycle, ownership and result contracts remain authoritative.

- **Persistent pipeline orchestration.** R30–R38 and A20–A24 support FS-14.R61–R77. TS-10.R25–R37
  define the technical design and TS-05.R22 defines scoped work authority. Runtime continuity is
  confirmed in FS-14 §6. On shipping they replace the no-inspection and result-only-convergence
  exclusions below, specialize R2/R4/R6/R7/R17/R19 for retained waiting assignments, extend
  R11/R12/R20/R24 for inspection/repair/results, and specialize R18/R22 for retained stage history and
  agent-reported stage outcomes. They require no cyclic task graph or cross-project authority.

- **Planned transport supersession.** If and only if FS-17.R20 passes and the direct-action
  migration ships, FS-17.R13–R19 replace only this specification's internal-MCP transport wording.
  Task authority, prerequisite arms, activation, lifecycle, outcomes, cancellation, recovery, and
  retention remain authoritative. Until then the shipped MCP requirements and acceptance criteria
  are current.

- **No live-provider pass yet.** Every behavior here is proven against the fake ACP adapter and the
  durable rows. The pinned Claude and Codex adapters have not been driven through a task start, an
  assignment turn, or a reported result.
- **Reassignment and participant membership are deliberately excluded.** A task's assignee is written
  once when it starts, so this feature needs no participant set, no reassignment transition, and no
  explicit participant removal. The integration rule those additions must follow is already recorded
  in FS-15 §3 and TS-01.R23; they belong to the semantic orchestration API rather than here.
- **Agents cannot list or inspect the task graph.** The scoped tools deliberately expose only creating
  a task, reading the caller's own assignment, reporting a result, and cancelling a task the caller
  created. A general query surface would reintroduce exactly the polling this feature exists to
  remove; an agent that wants to act on an outcome arms a task on it instead.
- **Only clock times and closed-rule schedules start work on their own.** R51–R58 add clock-time
  arms and recurring schedules; there is still no cron, sub-daily interval, delay, webhook, waking
  of a sleeping Mac, or scheduled pipeline run. Firing a signal (R9) remains the only way an
  external system advances work, and it is a deliberate API call rather than an observed
  condition. Schedules have no phone UI.
- **Pipelines converge only at the result layer.** FS-14 keeps its own template snapshot, sequential
  routing, revisits, and recovery. Absorbing pipeline runs into tasks outright would require the task
  graph to grow revisit and back-edge semantics it does not otherwise need, which is the cyclic
  workflow engine both this specification and FS-14 decline to build. Revisit only with evidence that
  maintaining two run layers costs more than that.
- **The local trust model is unchanged.** Task tools add no authentication boundary; they reuse the
  existing per-launch token and server-derived identity (TS-05.R14, R16) on the same-machine trust
  basis described in TS-05.

## 7. Traceability

Durable task, arm, attachment, and result rows with their forward-only migration:
`internal/state/tasks.go`. Arm evaluation and the shared work-report rules: `EvaluateSource`,
`FireSignal`, and `internal/state/work_report.go`. Admission, starting, recovery, and the turn-end
release: `internal/server/task_dispatcher.go`. The HTTP surface and the agent-facing control plane:
`internal/server/task_handlers.go`. The `dependency` activation kind on the existing activation
primitive: `internal/runtime/activation_kinds.go` with `runActivationTurn`/`wakeForActivation` in
`internal/server/messaging_loops.go`. Scoped tools: `internal/messaging/task_tools.go`.
Attached-reference reads: `ContextReadAuthorized` in `internal/state/context_links.go`. The Tasks
view and the dashboard count: `ui/src/features/tasks/TasksPage.tsx` and
`ui/src/components/grid/CardGrid.tsx`.

Key regressions: `internal/state/tasks_test.go` (arms, admission, attempts, deletion, concurrency),
`internal/server/task_dispatch_test.go` (starting, budget, activation, recovery, release),
`internal/server/task_http_test.go` (authoring, control, authority),
`internal/messaging/task_tools_test.go` (tool identity, reporting, attached reads), and
`internal/state/pipelines_test.go` (run outcome registration).
