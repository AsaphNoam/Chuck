# FS-14 — Configurable pipeline runs

**Status:** Partial
**Code:** `internal/pipeline`, `internal/config`, `internal/state`, `internal/server`, `internal/messaging`, `internal/cli`, `ui/src/features/pipelines` · **Journeys:** J14
**Absorbed:** —

## 1. Purpose

Chuck already launches independently configured agents, groups them visually, and lets chat
agents coordinate through messages. It does not know that one agent's work is input to another
agent's review, whether a stage succeeded, or which stage may run next. Configurable pipeline runs
add that missing product-level coordination: a person defines reusable stages and their agent
configuration, starts a run with a concrete goal, and can leave Chuck to advance the run through
explicit, durable stage results while retaining supervision and recovery controls.

This feature owns pipeline templates, run and stage behavior, agent-visible stage assignments and
results, and the pipeline supervision surface. FS-01 continues to own each launched agent's
lifecycle, FS-02 owns ordinary cards and groups, FS-04 owns roles/backends/projects, and FS-06 owns
free-form agent messaging.

## 2. Behavior

Requirements without a planned marker reflect shipped behavior. R61–R77 describe the task-backed
replacement; §6 identifies its supersessions and any remaining design decision.
R97–R103 shipped 2026-10-30 (goal-led runs); §6 records the confirmation, deviation and owed evidence (A61, A64, A67, A68).

### 2.1 Templates and starting a run

- **R1.** A user can create, read, edit, and delete a reusable **pipeline template** with
  an immutable id, display title, ordered stage definitions, and outcome transitions. Each stage has
  a unique id, display title, role, task instruction, named input bindings, and named outputs, but no
  backend or model. Templates are separate from task groups: a group remains a visual label and
  never becomes the pipeline's authority.
- **R2.** Starting a run assigns a configured backend and model to every stage, so the
  same unchanged template may use Codex for implementation and Claude for review on one run and the
  reverse on another. Pipeline stages use the chat interface; terminal stages are rejected because
  terminal agents cannot use the structured coordination tools required to report a stage result.
- **R31.** Run setup also assigns an optional effort to each stage, alongside that
  stage's backend and model and under the same rules (FS-09.R35/R41/R42): the control appears only
  for a stage whose assigned model declares effort levels, and a level that model does not declare
  prevents the run from starting rather than substituting another. Effort stays out of the template
  for the same reason backend and model do — it is a run-time assignment, not stage semantics — and
  each stage's resolved effort is frozen into the run snapshot and shown in run supervision beside
  its effective backend and model.
- **R59.** Run setup also assigns an optional fast mode to each stage,
  alongside that stage's backend, model, and effort and under the same rules
  (FS-09.R50/R54/R55): the control appears only for a stage whose assigned model declares fast-mode
  capability, and requesting fast mode for a stage whose model declares none prevents the run from
  starting rather than launching it at normal speed silently. Fast mode stays out of the template
  for the same reason backend, model, and effort do — it is a run-time assignment, not stage
  semantics. What is frozen into the run snapshot and shown in run supervision is each stage
  attempt's **applied** fast mode, not its assigned one, because a stage whose live session does not
  offer fast mode runs at normal speed without failing the attempt (FS-09.R55), and a run record
  that claimed the assignment would misreport what the stage actually cost.
- **R32.** Archiving a project stops every active pipeline run for that project before
  its agents are archived. The stopped run remains durable but cannot Continue, Retry, or launch a
  replacement stage agent while the project is archived; restoring the project does not restart a
  run automatically.
- **R3.** Before starting a template, the user may set a run display name and must set a
  project, run goal, every required named run input, and the per-stage backend/model assignments.
  Those run values and runtime assignments are the complete run-specific editing surface: stage
  names/order, roles, instructions, input/output definitions and bindings, outcome transitions,
  approval gates, and loop limits remain exactly as defined by the selected template. The resulting
  run snapshots the template, display name, goal, project, inputs, roles, and runtime assignments;
  later template edits affect future runs only.
- **R4.** A run can be started from the dashboard and through a local CLI/API surface.
  Chucky may start the same native run by invoking that CLI/API after the user asks it to; the
  pipeline engine, not Chucky's conversational context, then owns progression.

### 2.2 Assignment and explicit completion

- **R5.** Chuck launches only the current stage's agent. Its initial assignment names
  the run goal, stage responsibility, declared named inputs, relevant prior-stage results, scope
  boundaries, and the explicit result and named outputs it must report. Future-stage agents are not
  launched early.
- **R6.** A running stage agent can report exactly one authoritative result for its
  current attempt with outcome `success`, `failure`, or `blocked`; a bounded summary; bounded result
  details and checks; and optional named text outputs. `failure` means the agent completed the
  stage's evaluation but its success condition was not met; `blocked` means it cannot complete
  without new input or an external change. Launch errors, crashes, and other infrastructure problems
  are system-owned attempt failures, not agent-reported outcomes. The caller identity and assigned
  run/stage are server-derived, so an agent cannot report for another agent or stage.
- **R7.** Runtime status alone never completes a stage: `idle`, `done`, or process exit
  does not mean the work passed. Chuck may advance only after accepting the explicit result and
  observing the reporting turn reach an idle/quiescent boundary. Duplicate or stale reports do not
  trigger a second transition.
- **R8.** An accepted result is durable and visible before the next stage starts. The
  next assignment receives its declared named text inputs and structured prior results rather than
  a copied transcript; all stage-agent transcripts remain available through the ordinary Chuck
  archive. After a `success` or `failure` result reaches the idle boundary, Chuck stops the stage
  agent before
  advancing or waiting at an approval gate.

### 2.3 Routing, repair, and supervision

- **R9.** A template maps each `success` or `failure` outcome to another stage or a final
  run result and marks that transition automatic or approval-required. The first version supports
  one active stage at a time, forward routing, conditional skipping, and bounded backward repair
  loops; it does not execute parallel branches or joins. A template must bound every possible loop
  so an agent chain cannot continue indefinitely. A `blocked` result always pauses for human input
  rather than silently following an automatic route.
- **R10.** A typical quality template can express **Work → Review → Validate → Complete**,
  route confirmed validation failures to **Fix**, and route a completed fix back through Review and
  Validate. Fix is never launched when validation passes.
- **R11.** The Pipelines surface shows each run's goal, project, current stage and agent,
  effective backend/model, attempt/cycle, completed stage outcomes, and final state. It provides
  **Open agent**, **Continue**, **Retry stage**, and **Stop run** actions only when each action is
  valid; run-action failures remain visible and retryable. Ordinary agent cards show their run/stage
  association and link back to the run without making a group label authoritative.
- **R12.** A launch failure, current-agent crash before a result, or `blocked` result
  pauses the run without launching the next stage. A `failure` result follows the template's
  configured failure transition, pausing when that transition requires approval. The run explains
  every pause or failure and offers only valid recovery actions. Retrying creates a distinct attempt
  and cannot duplicate an already accepted transition. Continuing after `blocked` resumes the same
  stage agent with the user's new input under a new attempt; a crash, launch failure, explicit Retry,
  or later loop visit launches a fresh agent so independent work is not silently attributed to the
  earlier attempt.
- **R13.** Stopping a run cancels/stops its current agent through the ordinary lifecycle
  path and prevents future stages from launching. Agents and transcripts from completed attempts
  remain ordinary archived Chuck sessions. Completed and stopped run summaries and stage
  results have no automatic expiry and remain until the user explicitly deletes the run record;
  deleting a run or template never silently deletes its agents or transcripts.
- **R14.** Dashboard restart restores every non-finished run to its last durable stage,
  result, and recovery state. Recovery never guesses that an interrupted stage passed and never
  launches two agents for one attempt.

### 2.4 Permissions and existing product boundaries

- **R15.** A pipeline stage uses the selected role's ordinary permission policy and the
  selected backend's ordinary credential/capability checks. A pipeline never silently enables
  permission skipping, changes credentials, substitutes a model, or treats a permission prompt as a
  failed/completed stage.
- **R52** — R15's guarantee is scoped, not withdrawn. A pipeline still never
  enables permission skipping for the work a stage agent does in a person's workspace: file reads and
  edits, shell commands, network fetches, and every provider- or user-configured MCP server keep the
  selected role's ordinary permission policy, and a pipeline still never changes credentials,
  substitutes a model, or treats a permission prompt as a failed or completed stage. What R15 no
  longer implies is that a stage agent must ask a person for permission to use Chuck's own
  actions — reporting its stage result, reading its assignment, messaging, delegating, or sharing
  context. Those are exempt for every agent under FS-03.R40–R42, pipeline or not, so a stage that
  reports its result advances without a human click and can no longer be failed by an unanswered
  approval. This adds no pipeline-specific permission setting: a template, a run, and a stage carry
  no autonomy field, and nothing about a run changes which tools a person is asked about. *Verified
  through* FS-03.A24 and FS-03.A26.

- **R16.** Agents from a run remain normal Chuck agents: they have stable agent ids,
  cards, transcripts, archive entries, notifications, and messaging. The run adds an immutable run
  and stage association but does not replace those existing surfaces or use display names/group
  labels as identity.

- **R58** — **A run's stage agents arrive already grouped.** Every agent a
  run launches is created carrying its stage's group label — the stage title and the run's display
  name, the same pair the stage agent is already named for — as its ordinary task group. A stage's
  agents therefore land in one collapsible dashboard section with the member count, per-state
  summary, persisted collapse, and project-scoped **Stop group**/**Archive group** (FS-02.R75–R76) instead of
  scattering through Ungrouped, and a retried or loop-revisited stage collects its later agents in
  the same section. Nothing about the group is special: it is the same visual label a person sets by
  hand, and the run neither owns it nor defends it. A person may rename it, clear it, or move a
  member out with **Move to group**, and nothing in the run notices. R16 is unchanged rather than
  withdrawn: the immutable run/stage association a card shows and an API client reads stays the only
  authority for what belongs to a run, and the group label is never identity — clearing it removes
  an agent from a dashboard section, never from its stage. Releasing such a group stops its members
  through the ordinary lifecycle path, which is not **Stop run** (R13): the run observes its current
  stage agent stop without a result and pauses with its ordinary recovery actions (R12), and a later
  stage may still be launched from that pause.

- **R34** — A pipeline run that reaches a terminal state registers its outcome in the
  shared result layer so other work can depend on it: `success` when it completes with the final
  outcome `success`, `failure` for any other template-defined final outcome, and `cancelled` when it
  was stopped, retaining the raw label for display (FS-16.R13). Template authoring, routing, revisits,
  recovery, and the run's own vocabulary are unchanged, and this adds no cross-run join, parallel
  branch, or child pipeline. Verified by FS-16.A7.

## 3. States & transitions

- **Template:** absent → saved → edited or deleted. Editing/deleting affects no existing run because
  each run owns a start-time snapshot.
- **Run:** `queued → running → completed`; any active run may become `paused`, and a queued/running/
  paused run may become `stopped`. A paused run returns to running only through a valid Continue or
  Retry action.
- **Stage attempt:** `queued → launching → running → reported → completed`; an agent may report
  `blocked`, while launch/crash/infrastructure problems interrupt or fail the attempt independently
  of its result vocabulary. Continuing a blocked stage creates a new attempt on the same resumable
  agent; a retry or later route back to the stage creates a new attempt with a fresh agent. No path
  rewrites the old result.
- **Advance:** explicit accepted result → durable transition decision → reporting agent reaches idle
  boundary → current agent is stopped/archived as needed → next attempt launches. Restart resumes
  from the last durable point in that sequence.

## 4. Edge cases & errors

- **R17.** Template validation rejects missing/duplicate stage ids, unknown roles,
  empty instructions, invalid or unresolved input/output bindings, missing outcome routes, unbounded
  cycles, and routes to absent stages. Collection fields return arrays, not `null`.
- **R90** — Saving a template Validate would reject — including a malformed template id or stage
  id — is refused with the same diagnostics Validate reports (the TS-03 validation envelope with
  `details.diagnostics`), never an internal error, and writes nothing. The editor lists those
  diagnostics just as Validate does.
- **R18.** Starting a run revalidates its effective stage selections. A template whose
  referenced role was removed remains editable but cannot start until the template is repaired; an
  unknown project/backend/model or missing required run input likewise prevents every agent launch.
- **R19.** A stage report with an unknown/stopped caller, caller not assigned to the
  current attempt, invalid outcome, oversized field, or already accepted result fails without
  changing run state or launching another agent.
- **R20.** Continue never converts a missing result into success. It resumes only a
  paused approval transition that already has enough durable information to proceed, or accepts new
  user input for a blocked stage and opens a new attempt on that stage's resumable agent. Retry
  reruns the current stage with a fresh agent, and Stop is the escape hatch when neither is
  appropriate.
- **R21.** Concurrent runs retain Chuck's existing shared-project-directory
  behavior and are allowed. A run serializes its own stages but does not claim filesystem isolation
  from direct agents or other runs; the start surface visibly warns when another active run or agent
  shares the project, without presenting that warning as an isolation guarantee.

### 4.1 Named arguments and artifacts

- **R22.** A template declares named required or optional run inputs, and each stage
  declares which named values it consumes and which named values it may produce. Input and output
  declarations include bounded human-readable descriptions so the run form and stage assignment can
  explain what each value represents. Every value is bounded opaque text: it may contain a
  specification, a repository-relative filename, or another reference meaningful to the agent, but
  Chuck has no separate path type and does not inspect, copy, or verify referenced file contents.
- **R23.** The Start Run form and API collect all required run inputs before launch.
  Stage output values join the run's durable named-value set and may satisfy later stage inputs; the
  run detail shows each value's name, producing run input or stage attempt, and current text value.
- **R24.** Before accepting a stage result whose selected transition starts another
  stage, Chuck verifies that every required input binding of that destination resolves to a
  non-empty named text value. Missing values are returned to the reporting agent/user by name and
  do not complete the attempt or launch the destination. `failure` and `blocked` results may still
  carry useful partial outputs.

### 4.2 Pipelines page and Chucky-assisted creation

- **R25 — superseded 2026-08-27 by R35–R45:** A single dedicated **Pipelines** page carried the
  template list, template editor, Start Run form, and run detail/history together on one scrolling
  screen. Combining authoring with supervision made both jobs hard to read and left a live run's
  position visible only as a stage id. R35–R45 split the surface and replace it; the no-graph-canvas
  boundary is carried forward by R35 and hand-editable versioned template JSON by R41.
- **R26.** Create with Chucky first lets the user choose one configured active project,
  backend, and model for the template-building Chucky session. The project picker lists every
  configured active project and defaults to the configured default project only when that project
  still exists and is active; the builder cannot be launched until a listed project is selected, so
  a stale, removed, or archived default is visible before launch rather than only as a rejected
  launch. The picker shows configured readiness honestly; effort remains a per-run stage assignment
  rather than a template or builder setting. This creator choice is not written into the
  resulting model-neutral template.
- **R27.** The Chucky builder accepts a natural-language pipeline description, asks
  clarifying questions in chat, and submits a structured draft containing stages, roles,
  instructions, named inputs/outputs, outcome routes, approval gates, and loop bounds. Chuck
  validates and previews the draft in the ordinary editor. Chucky may request **Save** for the
  exact validated draft or **Start** for an exact saved-template run configuration, but neither
  action occurs until the person approves its one-time confirmation in the Pipelines UI. Editing the
  proposed payload invalidates that approval, Save and Start require separate approvals, and chat
  wording alone is not treated as approval. Launching the builder keeps the person on the Pipelines
  approval surface rather than navigating into the builder chat, because the Save/Start controls live
  there. The builder session panel reflects the session's live state: while agent state is still
  hydrating it shows a loading line; while the builder runs it says so (without its session id) and shows an **Open
  Chucky chat** link; and once the builder has stopped it withholds that link and states that the
  session stopped while its pending proposals remain available for approval below.
- **R28.** Runs can be started and controlled from the Pipelines page and local CLI/API.
  Chucky may invoke that local surface after a user's request, but v1 exposes no agent-facing
  start-run MCP tool and pipelines cannot start child pipelines.
- **R29.** Pipeline-level notifications use the existing toast/desktop/mute pipeline for
  exactly two categories: **needs attention** (blocked, approval gate, launch failure, or crash) and
  **completed** (terminal success or terminal failure). Ordinary successful stage transitions do not
  notify.
- **R30.** The Chucky Save/Start confirmation is an interaction guard, not a new
  security boundary. The builder integration exposes no unapproved write/start operation and never
  auto-approves its own request, while Chuck retains TS-05's existing same-user local-API trust
  model: a shell-capable agent is not cryptographically prevented from invoking the ordinary local
  CLI/API outside this guided flow.

- **R33.** A pending proposal disappears from the Pipelines approval surface once
  the exact Save or Start it asked for has succeeded, including after a reload, so the same approval
  cannot be performed twice or replay an older run. A failed or refused approval leaves the proposal
  pending. There is no Dismiss control: a proposal the person never approves simply ages out, because
  Chuck retains only the newest proposals and prunes older ones — that clause alone is
  superseded by R49, which adds an explicit decline; every other obligation in R33 is
  unchanged. Approving an edited payload creates no consumption, since the edit already invalidated
  that approval (R27).

### 4.3 Split pipelines surface

- **R35** — Pipelines is one shell destination with two addressable
  sub-destinations, **Runs** and **Templates**, and Runs is where the destination opens. Supervising
  a run and authoring a template never share a screen. Every run and every template has its own
  addressable page that can be linked to, bookmarked, and reloaded directly. The surface still does
  not present a graph canvas (carried forward from R25).
- **R36** — The Runs sub-destination lists pipeline runs with each run's
  display name, project, state, final outcome when it has one, and the current stage's human title
  from that run's frozen template snapshot rather than only its stage id. Rows are newest first and
  load in bounded pages through an explicit **More runs** action until the retained history is
  exhausted; already loaded rows stay visible while another page or a live refresh is loading, and
  the end of the history is explicit rather than a silent first-page cutoff. It offers a
  **Start run** action that collects the whole run-start surface R3 and R31 already define —
  template, display name, project, goal, required named inputs, per-stage backend/model/effort, and
  the shared-workspace warning of R21 — in a dialog rather than a permanently mounted form. A
  successful start opens that run's own page; a rejected start keeps the entered values visible with
  its named field errors.
- **R37** — A run's page shows its goal, project, state and final outcome, the
  attention reason when one is set, its frozen setup including each stage's effective
  backend/model/effort, and its named values with the run input or stage attempt that produced each.
  It carries the **Open agent**, **Continue**, **Retry stage**, **Stop run**, and **Delete run
  record** actions under exactly the validity gating R11, R12, R13, and R20 already define, and a
  refused action stays visible and retryable. Recovery actions lead and navigation to the agent is
  secondary; **Stop run** and **Delete run record** each ask for one confirmation stating the
  consequence before acting.
- **R38** — A run's page presents its attempts as an **execution timeline** in
  the order they actually ran, so a bounded repair loop appears as repeated entries for the same
  stage rather than being collapsed into one. Each entry names its stage, visit number, effective
  runtime, reported outcome or attempt state, result summary, and its result details and checks. An
  attempt that produced no result says so rather than appearing complete. Result details use
  regular body text with preserved line breaks. An output is a manifest only when its slug name is
  `manifest` or ends in `-manifest`, `-manifest-path` or `-manifest-file` (so `output-manifest`
  qualifies and `manifest-summary` does not); its whole single-line, unpadded value is the file's literal name,
  with `#`, `?`, brackets and `:` kept as filename characters. A manifest opens that file in a
  read-only reader modal scoped to the attempt's standing owner; a long path wraps within the
  attempt rather than widening the timeline; missing or
  inaccessible files show the reader's error without leaving the run. Other output values
  remain readable as text. An attempt without an owner identity keeps the path as plain text.
- **R39** — Each timeline entry also shows compact agent cards: the stage agent
  for that attempt, plus one card for every agent assigned to a task that this stage agent created
  directly during that attempt. Delegation is followed exactly one hop; an agent a delegated agent
  creates in turn is ordinary dependent work visible on the Tasks surface and does not appear here.
  A card shows the
  agent's name, current state, and a bounded short preview. An available card opens that agent's live
  conversation when it is running or its archived transcript when it is not. A retained task whose
  agent identity or current status is unavailable still produces one honest, non-linking fallback
  card named from its task and agent id rather than disappearing or failing the run page. Cards
  perform no lifecycle action: stopping, renaming, cloning, and every other agent mutation stay on
  the surfaces FS-01 and FS-02 own.
  Stage work task cards make the recorded task state scannable. A running task has a
  green border and pulsing status dot. A finished task has a muted green border and subdued
  content and surface. Tasks that are armed, ready, or waiting use the same subdued treatment
  with a neutral border. State and outcome labels remain visible, and reduced motion keeps the
  running dot still.
- **R40** — When a run has advanced past, or finished after, a stage whose
  delegated agents are still running, the run's page states how many remain running. This is
  disclosure only: it does not delay a transition, change R7's advance rule, add an attention
  reason, or stop any agent.
- **R41** — The Templates sub-destination lists saved templates with each
  template's title, id, stage count, and validation state, and offers **Create manually** and
  **Create with Chucky** under the rules R26, R27, R30, and R33 already define. A template
  opens in its own full-width editor page carrying the stage-list editing surface R1 and R17
  define. Templates remain hand-editable as versioned Chuck JSON through the same validation
  contract (carried forward from R25).
- **R42** — A pending Chucky proposal appears on the sub-destination that
  can act on it: a `save_template` proposal on Templates and a `start_run` proposal on Runs. The
  other sub-destination shows a count of the proposals waiting on it so neither is hidden. Proposal
  approval, one-time consumption, and edit invalidation are unchanged from R27 and R33.
- **R43** — A previously shared link to the combined page's selected run opens
  that run's page instead of failing. A link naming a run or template that no longer exists explains
  that it is gone and returns the person to the corresponding list rather than showing an empty page.
- **R44** — The split is a purpose-built supervision and authoring experience,
  not the existing panels rearranged. The Pipelines heading and Runs/Templates switcher remain
  spatially stable across its routes. Runs is a compact operational ledger rather than a card grid.
  A run page gives its live state, current stage, attention, and valid actions the primary position;
  the execution timeline owns the main reading column, while frozen setup and named values are
  secondary disclosures. Timeline entries expose their stage/outcome/runtime summary at a glance,
  keep the current or attention-bearing entry open, and let completed result details, checks, and
  agent rows expand without making every historical attempt full height.

  Template editing uses the full page as a focused workspace: a compact numbered stage navigator
  remains visible beside one selected stage form, run inputs have their own disclosure, switching
  stages preserves the unsaved draft, and validation identifies the affected stage/field. Starting
  a run uses one three-step dialog — **Setup**, **Runtimes**, and **Review** — with a stable footer;
  Back/Next preserve every value, the runtime step uses compact per-stage rows, and a rejected start
  returns to and focuses the owning step/field without losing the rest of the setup. (R80 supersedes
  the three-step start dialog: Setup → Review with a **Customize runtimes** disclosure.) These layouts
  use the available width without horizontal page overflow at the existing desktop floor and stack
  their secondary rail before reducing the primary timeline/editor to an unreadable measure.
- **R45** — Pipelines motion communicates continuity and state, never decorates
  waiting. Sub-destination/page changes, dialog open/close, disclosures, and a newly appended
  timeline entry use brief, restrained transitions consistent with the existing core controls; the
  persistent shell, Pipelines heading, and already rendered content do not jump or remount. First
  load reserves the destination's final geometry, while background REST refetches retain the last
  successful content with a quiet updating treatment instead of replacing the page with a loading
  blank. Status/SSE refetches do not replay entrance motion. Under `prefers-reduced-motion: reduce`,
  non-essential transform/entrance motion is removed and every state change remains immediate and
  equally legible.
- **R46** — The run-start path never presents an unexplained dead end. When no
  saved template is valid to run, **Start run** is refused with a visible reason that points to
  Templates instead of opening a dialog that cannot proceed. While a start-dialog step control is
  disabled, the dialog names the value it is still waiting for beside that control and marks the
  empty required named input, so the client-side gate explains itself exactly as the server-side
  rejection of R36 does.

- **R47** — A stage agent is told where its participation ends. The assignment
  states that the one `report_pipeline_stage_result` call ends the agent's part in that assignment —
  that clause alone is superseded by R53, which restates the boundary in terms of the
  result Chuck accepted rather than the call the agent made, leaving every other obligation in
  R47 unchanged — that a `blocked` result pauses the run for a person, that anything said in the
  agent's chat during that pause is out of band and cannot be recorded against the run, and that the
  person's answer
  arrives as a new assignment in the same shape. The accepted result repeats the boundary at the
  moment it starts to apply, with the pause wording for a `blocked` outcome, and a refusal of a
  further report from the same attempt says that its participation has ended and that work done
  since cannot be recorded. This states R20's existing recovery boundary rather than moving it:
  Continue remains the route by which a person's answer reaches the stage. It is stated because a
  `blocked` pause leaves the stage agent live and idle beside the run's **Open agent** action, so an
  operator who answers there instead of in Continue otherwise gets work the run can never accept,
  with nothing in the agent's own instructions having warned either of them.

- **R48** — A pause that no chat can resolve does not offer a chat. A restart that
  pauses a run awaiting a result or quiescence stops its stage agent; a failed stage launch and a
  failed stage resume likewise leave no running stage agent. In all three, Continue rejects that
  state and an ordinary chat resume of that agent mints an unrelated launch generation whose report
  is refused for the life of the run — so **Retry**, with a fresh agent, is the only action that
  moves it. The run page therefore withholds **Open agent** on such a pause and says that the stage
  agent can no longer report against the run and that Retry runs the stage again, naming whether the
  agent was stopped by the restart or left unstarted by the failure. Every other pause, including a
  `blocked` pause whose stage agent stays live, keeps **Open agent** unchanged.
  *Clarified 2026-11-21 for the goal-led engine (R101):* any pause whose current stage assignment
  is interrupted — restart, agent exit, or repeated turns without a report — is such a pause, since
  the interrupted assignment refuses that agent's chat reports. Where Continue is offered for it
  (resuming the interrupted owner), the page names Continue alongside Retry. Pause reasons read as
  product sentences, never as recorded codes.

### 4.4 Reviewing and declining pending proposals

- **R49** — Every pending proposal on the sub-destination that can act on it
  (R42) carries an explicit **Reject** action beside its review action. Rejecting removes the offer
  from the pending list and moves it, unchanged, into a **Declined** list on that same
  sub-destination, which appears only when it holds an entry and states when each offer was
  declined. A declined entry carries **Delete**, which removes that record permanently; a pending
  entry offers no Delete, because rejecting first is what makes the removal deliberate. Neither
  action opens a confirmation, because a proposal is only an offer: declining or deleting one
  writes no template, starts no run, changes no existing run, and stops no agent. Both actions are
  silent to the agent — they send no message, change no already-returned tool result, and add no
  agent-facing surface; the person redirects the builder in its chat as they do today. Rejecting a
  proposal that a concurrent approval already consumed does not produce a declined entry: the
  refusal is explained and the entry disappears as consumed, and deleting a record another tab
  already deleted reports it as gone rather than failing silently. R57 governs both orderings of
  that race. A refused Reject or Delete leaves
  the entry visible and its action retryable, as R37 already requires of run actions. The pending
  count each sub-destination shows for the other (R42) counts pending offers only; a declined entry
  never contributes to it.

- **R50** — A later re-proposal outranks an earlier decline. Because a
  proposal id is derived from its content, an agent proposing content byte-identical to a declined
  or deleted record returns exactly one pending offer to the approval surface, timed by that newest
  proposal, in the same way R33's re-arm already returns one after an approved Save. Declining
  refuses one offer; it is not a standing block on that content, and Chuck therefore holds no
  per-content refusal list. Suppressing the re-proposal instead would let an agent receive tool
  success with nothing on any human surface, which is the discoverability defect the durable
  proposal record exists to remove.

- **R51** — Every pending and declined proposal is collapsed by default.
  Collapsed, it states whether it asks to save a template or start a run, the template's title and
  stage count for a save proposal or the template title, run display name, and run goal for a start
  proposal, and how long it has been pending — or, for a declined record, when it was declined.
  A start proposal's durable payload names its template by id alone, so its summary resolves the
  title from that template as it stands now: a renamed template summarizes under its current name,
  and a proposal whose template has since been deleted says the template is gone rather than
  dropping the line or hiding the offer (FS-02.R69). The payload a person reviews
  is unchanged either way. Those values are bounded so that no single draft can
  push the template library or run ledger off the surface. The card itself never renders the
  payload. Its primary actions are **Review proposal**, which opens the approval surface showing the
  exact canonical payload unchanged, and **Reject**; the summary is a way to find the right offer,
  never a substitute for the exact payload an approval acts on. Exact details remain readable when
  a missing template blocks Start. A proposal whose payload cannot be summarized still lists
  with its kind and a fallback message, with **Review proposal** disabled.

- **R57** — An approval that commits always beats a Reject; Reject
  withdraws the offer, never the mutation. Declining is a claim on the offer, not on its content
  (R50), so a save or a start a person deliberately confirms takes effect even when another tab
  rejected the same offer moments earlier. That record then leaves both the pending and the declined
  list as consumed rather than staying declined, because the thing it offered exists now, and the
  Pipelines surface says so instead of showing a decline the product did not honour. The reverse
  ordering is R49's already-stated case, and both are the same rule read from either side: the
  durable mutation decides, and the proposal record only ever reports what became of the offer.
  This is deliberate rather than incidental. An approval's effect is external — a template file
  written, or a run started with agents launched — and no later status update can withdraw it
  safely, so a design in which Reject blocked a committed approval could only ever pretend to. It
  also keeps one meaning for a person's explicit save.
  Each of Reject, Delete, and approval claims the record with one conditional durable write on the
  state it expects (INV §5), so two tabs racing on the same offer produce exactly one effect and the
  loser is told what actually happened — consumed, already declined, or already gone — rather than
  failing silently or reporting a second success. Approval's claim is the only transition permitted
  to overwrite a decline. Because consumption follows its mutation and can never undo it (TS-09.R26),
  a crash between a committed mutation and its consumption mark leaves one offer still listed for
  content that already exists; that is the accepted failure mode, since the next identical proposal
  re-arms the same record (R50) and a person can reject the leftover offer. Nothing repairs it by
  guessing, and no recovery pass invents a decline or a consumption that no action wrote.
  A stale action — one sent from a view older than the record's current state — is refused with what
  happened rather than applied, and the surface refreshes to the durable state instead of retrying
  blind.

### 4.5 Running a stage without a person in the loop

- **R53** — The boundary is the result Chuck accepted, not the call the
  agent made. The assignment states that the agent's part in an assignment ends when Chuck
  **accepts** a result; that a refused call records nothing, leaves the attempt still owing a
  result, and leaves that agent as the only one who can supply it; and that a refusal Chuck
  classes as retryable is an instruction to correct the call and send it again rather than a signal
  to stop. Every refusal of `report_pipeline_stage_result` states which of the two it is: either the
  attempt still owes a result and this agent must send one, naming what to change, or its
  participation has already ended and work done since cannot be recorded — R47's existing terminal
  case, whose wording is unchanged. R47's `blocked` pause wording is likewise unchanged. This
  matters because a refusal FS-17.R1–R3 already class as retryable, `validation_failed` most
  reachably, otherwise meets an instruction that tells the agent its part is over: the agent stops,
  the attempt still owes a result, and only a person noticing can restart it.

- **R54** — A run waiting on an undecided permission request says so. When the
  current attempt's stage agent is holding an unanswered approval (FS-03.R43), the run carries an
  attention reason naming that wait, and it joins R29's needs-attention notification category
  alongside blocked, approval gate, launch failure, and crash. The reason clears when the request is
  approved, denied, or otherwise resolved, and the run returns to its ordinary presentation. This
  covers only the state Chuck can prove, because it is holding the request itself; it is not a
  general detector of a stage agent that has gone quiet for some other reason, which remains an
  unresolved product decision recorded in the handoff. Without this, removing the approval deadline
  would trade a stage that fails in three minutes for a run that waits in silence indefinitely.

- **R55** — A pause states what each action does before a person picks one.
  While **Continue** is disabled it names the continuation input it is waiting for, beside that
  control, exactly as R46 already requires of the start dialog. Wherever **Continue** and **Retry
  stage** are both offered, each states its consequence: Continue delivers the person's answer to
  the same stage agent as a new assignment, and Retry starts a fresh agent that carries only the
  bounded prior-attempt summaries R12 and R20 define. That statement appears at every pause offering
  the choice, not only at the recovered pause R48 added, because the ordinary `blocked` pause is the
  one a person meets most.

- **R56** — A stage's declared outputs reach a surface. Each execution-timeline
  attempt (R38) renders the outputs that attempt declared, beside its summary, details, and checks,
  so an output is read where the work that produced it is read. A finished run presents its named
  values expanded rather than collapsed. Output text is bounded on the surface exactly as the other
  reported fields are, and a long output remains inspectable rather than being silently truncated
  away. This adds no new field to the run payload: `report_outputs` already ships and is currently
  drawn nowhere, so a person whose run declares a final report has no place to read it.

### 4.6 Persistent orchestration and bounded stage assignments

- **R60 — superseded 2026-09-12 by R75:** The initial planned dedicated-stage exception could
  replace the standing orchestrator as stage assignee; dedicated orchestration is now child work.
- **R61** (shipped 2026-09-13) — The pipeline guarantees the required major phases and their intended order,
  permits at most one active stage, and durably records activation, accepted completion, and workflow
  position. Agents cannot activate a later stage by creating ordinary tasks or changing task arms.
  The template does not prescribe a child task graph, review topology, or deterministic repair plan.
- **R62** (shipped 2026-09-13) — Each stage assignment supplies the run goal, a bounded stage objective,
  relevant context and instructions, expected output, and useful durable outputs from earlier
  stages. Assignment delivery does not require copying the entire pipeline definition or earlier
  transcripts into the conversation. Conversation continuity is useful context, never the authority
  for workflow position or a substitute for persisted stage outputs.
- **R63** (shipped 2026-09-13) — Within the active stage, the standing owner and any delegated coordinator
  decide decomposition, delegation,
  repository-specific work, reviewer selection, repair routing, and whether re-review is necessary.
  It can create additional durable tasks as facts emerge and manage, retry, or replace its work.
  A failed, blocked, cancelled, or replaced child task does not itself block or advance the pipeline.
  Repair loops normally stay within the stage. Ordinary task dependency arms remain available when
  the orchestrator chooses them, without becoming mandatory pipeline completion gates.
- **R64** (shipped 2026-09-13) — Only an explicit outcome accepted from the standing orchestrator assigned
  the active stage task can complete that stage. Idle, process exit, and the aggregate states of child work
  cannot substitute for its judgment. The report includes a durable summary and the declared outputs
  needed by subsequent stages. A rejected report leaves the assignment actionable; duplicate or
  stale reports cannot complete a later assignment on the same orchestrator. Application checks
  enforce assignment authority and the declared output contract, not an inferred child-work plan.
- **R65** (shipped 2026-09-13) — The run view shows the standing orchestrator, the current stage and its
  standing owner and optional stage sub-orchestrator, completed stage outcomes and outputs, and work
  associated with each stage. A cancelled run identifies when no standing owner started and retains
  the identity of an owner who did. Sub-orchestrator reports are labelled as reports to the standing owner,
  not accepted pipeline stage outcomes. The default stage coordination contact is visible alongside
  the standing owner's intervention controls. Reusing one
  agent across stages does not attribute all of its tasks to every stage. The person can open the
  orchestrator's conversation and inspect durable work without reconstructing progress from chat.
- **R66** (shipped 2026-09-13) — Restart or interruption retains the stage position, accepted reports,
  outputs, and associated work. Recovery never assumes success or activates the next stage twice.
  The person sees whether work is executing, waiting for work or input, or interrupted, with a valid
  recovery action and its consequence. The same standing orchestrator is the normal stage continuation target;
  any necessary replacement is explicit and receives the durable handoff. Persistence of identity
  does not promise that a provider process survives restart.
  A rejected native load fails Resume/wake visibly without a fresh session (FS-01.R10); the stage
  stays recoverable. When an explicit replacement starts a fresh native session, the agent receives
  its durable assignment and work results again and is never presented as a restored conversation.
- **R67** (shipped 2026-09-13) — Stage outputs live in Chuck's durable run/task records and remain
  inspectable after completion with no automatic expiry. Deleting a new-model run requires terminal
  state and completed cleanup; it removes the run's template snapshot and named-value projection,
  not tasks, their results, agents, or transcripts. Stage task deletion is refused while retained
  run history needs it; ordinary child task deletion retains its result and lineage tombstone.
  The one-time legacy reset in R69 is the explicit exception to retaining old pipeline records.
- **R68** (shipped 2026-09-13) — The implementation stage can delegate across multiple repositories and pass
  the resulting repository, implementor, decision, and concern context to review. Review can assign
  the appropriate reviewers, return fixes to original implementors, add replacement or additional
  work, and decide completion. All such repositories must be accessible under the run's existing
  Chuck project configuration. Task targets, dependency arms, and context reads keep existing
  project boundaries; the pipeline grants no cross-project access or additional filesystem roots.
- **R69** (shipped 2026-09-13) — This is a clean replacement: old pipeline templates, runs, attempts, values,
  and pipeline proposals are discarded when the replacement is installed, without conversion or
  a legacy execution engine. Old pipeline runtimes are safely stopped before ownership records are
  removed. Unrelated tasks, projects, agents, transcripts, configuration, and credentials are not
  deleted. A task waiting on a removed unfinished run receives a cancelled prerequisite outcome,
  rather than waiting forever. The operator explicitly authorized this reset on 2026-09-11.
- **R70** (shipped 2026-09-13) — Stop run closes the run to further work and cancels every unfinished stage
  task and descendant, including queued, waiting, retrying, and nested delegated work. Associated
  executing turns are stopped through normal lifecycle controls. Cleanup is durable and retryable;
  the run shows stopping until it is complete. No delegated work continues independently after Stop.
  Completed results remain immutable and unrelated work on a borrowed agent is not terminated.
- **R71** (shipped 2026-09-13) — Templates define an ordered list of required stages, without conditional
  skips, backward routes, loop counters, or a child-task graph. Success advances to the next stage;
  failure or blocked pauses the current stage for recovery. A stage may retain an explicit human
  approval gate before advancement. Ordinary repair and re-review happen before the orchestrator
  reports the stage outcome. At accepted completion the stage closes to new work and its unfinished
  descendants are cancelled, rather than becoming independent work or a success-condition gate.
  Cleanup must finish before the next stage starts; cleanup errors are distinct from failed work.
  R77 governs automatic cleanup recovery; ordinary recoverable failures require no user click.
- **R72** (shipped 2026-09-13) — A template chooses the standing orchestrator's role. Run setup supplies one
  backend/model/optional effort/fast-mode selection for it; dedicated stages explicitly select their
  child coordinator's role and runtime. All stages supply task instructions without changing the standing
  orchestrator's role/runtime. Configuration and effective runtime settings are frozen and validated
  through the existing launch rules, and supervision reports what actually ran. Templates remain
  model-neutral. Run and stage membership is durable task provenance, never a dashboard group label.
- **R73** (shipped 2026-09-13) — Continue supplies new input after failure/blocked and creates another stage
  assignment on the same standing orchestrator; Retry of an interrupted assignment retries that task on its
  existing assignee. Neither operation rewrites an accepted result. An explicit Replace orchestrator
  action cancels any unfinished old stage assignment, retains existing child work and its history,
  and creates a replacement assignment with durable stage context; subsequent stages use
  the replacement. The standing orchestrator can inspect and manage work belonging to its run,
  including work created by a predecessor, but not unrelated project work. Child agents retain
  their own assignment/descendant scope. People may stop, provide input, retry, or replace; they
  cannot mark a stage passed without its orchestrator's report.
- **R74** (shipped 2026-09-13) — Active run ownership does not permanently make an agent unaddressable.
  During a run, waking its standing orchestrator for stage work goes through its current durable assignment;
  unrelated task assignments cannot take over that agent. When run ownership ends, normal messaging,
  resume, archive, and task-target rules apply again. Run-created agents use one ordinary run-name
  group initially; a user's group edits have no control-plane effect.
- **R75** (shipped 2026-09-13) — Every stage is a bounded durable assignment to the standing run
  orchestrator, which retains run-wide responsibility and alone reports the stage outcome. For a
  stage configured with dedicated coordination, Chuck creates one managed child task beneath
  that assignment and launches its stage sub-orchestrator through ordinary task admission. The
  standing owner receives that child's identity and objective, delegates the stage work through it,
  and remains responsible for evaluating its report. The sub-orchestrator coordinates its own
  workers/reviewers and reports upward; its result cannot advance or close the stage. Neither a
  first-stage dedicated configuration nor child crash/retry changes standing ownership. The run uses
  persistent agent identity and ordinary stop/resume with durable assignment re-delivery; continuous
  process liveness is not required, including while either orchestrator waits for children.
- **R76** (shipped 2026-09-13) — The stage sub-orchestrator is the normal coordination contact and
  authoritative source for understanding and reporting its delegated stage work. Findings,
  corrections and completion normally flow through it; routine progress and user-requested
  adjustments belong in task results under FS-16.R49 rather than separate progress mail. Earlier
  messages serve action, coordination risks or decisions, with deferred delivery when no immediate
  action is needed. The standing owner retains the final stage decision. The standing owner may
  inspect descendants, communicate directly or intervene when
  useful. Direct interaction grants no implicit ownership transfer. Material intervention — changes
  to assignments, task control, instructions, findings or completion decisions — should be sent
  promptly as best-effort deferred mail under R78. Successfully queued mail survives wait, resume
  or restart; atomic change capture is not required. Read-only inspection needs no notification. A fresh follow-up assignment may
  return corrections to a completed sub-orchestrator without rewriting its earlier result. This is
  a coordination default, not a communication barrier or an automatic child-result acceptance gate.
- **R77** (shipped 2026-09-13) — Cleanup normally reconciles itself. Transient stop, release and bookkeeping
  failures retain their durable intent and ownership and are retried automatically with bounded
  backoff across restarts. Stage advancement remains fenced until cleanup is complete. The run
  shows that cleanup is retrying, without asking a person to operate normal control-plane recovery.
  Only a non-recoverable failure or repeated failure after the bounded recovery policy needs human
  attention, with the cause, affected work and a useful repair action. Retry cleanup is available
  then, retries only cleanup, and never reruns accepted stage work. Task launch-attempt limits do
  not turn transient cleanup failures into failed work or consume a stage retry.
- **R78** (shipped 2026-09-13) — Material coordinator updates use the waking/deferred mailbox in
  FS-06.R30–R36. FYIs are saved immediately as deferred mail and arrive on the coordinator's next
  natural turn with bounded content already supplied; they do not trigger a synchronization turn.
  Requests needing a response may explicitly use waking mail. Sending intervention FYIs is best
  effort under FS-06.R36; changes and mail need not commit together, and missing FYIs do not block
  work. R76's awareness requirement is this coordination practice, not guaranteed change capture.
  No separate notice stream, coordinator delivery watermark, acknowledgment or polling protocol is
  required. On explicit replacement, the standing owner supplies context through the new assignment
  or ordinary mail; no inbox or intervention-history transfer is automatic. Stop/resume preserves
  the same identity and inbox. Successfully queued FYIs arrive on a natural turn without implicitly
  restarting a completed task.

### 4.7 Run detail hierarchy

- **R79** (shipped 2026-09-23) — The run page keeps live state, actions, and the execution timeline as its
  primary reading path. It has no persistent side rail beside stage entries. The live summary names
  the current or final stage's position in the frozen stage sequence and, while active, the next
  stage's human title when one exists. The run's project and template are compact context in that summary; revision and
  opaque source ids do not occupy the normal reading path. Each attempt uses its stage's human title
  and keeps its outcome, useful result, runtime, and produced outputs with that attempt. Required
  run inputs appear in the start flow; recovery identifies the specific input it needs. The frozen
  setup and global current-value projection remain in the durable run/API record but do not appear
  as separate run-page panels. Expanding an attempt never places another panel over its content.
  This presentation supersedes R23 and R37's requirement to display the complete
  named-value projection and setup on the run page, R44's secondary-rail placement, and R56's
  finished-run default expansion. Stage-local outputs remain available under R56.
  A run needing attention groups its reason, relevant recovery rationale, question/input when
  needed, and eligible actions in one decision panel. The main eligible recovery action has
  visual priority; room/agent navigation and Stop remain secondary. A paused Think Tank's
  duplicate owner-strip warning is omitted while its room detail remains in the stage entry.

- **R80 (shipped 2026-09-26) — Run setup accepts configured runtime defaults without a runtime-editing step.**
  The start dialog uses Setup → Review. Setup collects its existing project/template/name/goal/input
  fields and shows a compact summary of the standing owner's and dedicated coordinators' configured
  runtime assignments. One **Customize runtimes** disclosure contains the existing per-assignment
  backend/model/effort/fast controls. Equal assignments may share a summary with a coordinator count;
  differing assignments and enabled fast mode remain apparent while collapsed. A normal run can reach
  Review without opening the disclosure. This refines R36/R72's input presentation only: accepting
  defaults still supplies explicit validated, frozen assignments for every required owner/coordinator;
  templates remain model-neutral and default resolution does not change. Review shows every actual
  assignment, including fast mode. Missing/invalid settings expose the relevant controls and named
  diagnostic rather than hiding a start blocker. Disclosure toggles preserve values and do not
  invalidate an exact proposal; an actual edit retains the existing proposal-invalidation behavior.
  In proposal mode the compact summary derives from the hydrated proposal assignments and identifies
  them as the proposal's selected runtimes, never as inherited defaults. Only non-proposal drafts use
  the configured-default resolver; proposal assignments are never overwritten by it.
  Inline start forms use the same summary/disclosure; shared-workspace confirmation, exact-proposal
  confirmation, start idempotency and run-detail presentation remain unchanged.

### 4.8 Think Tank stages and readable start consent

- **R81 (shipped 2026-10-08)** — A template may select a **Think Tank** stage instead of standing/dedicated
  agent coordination. It defines at least two participant entries (roles may repeat), each participant's finite
  contribution ceiling and departure permission, optional independent openings, a required judge
  role, and exactly one declared text output, which must contain the judge's synthesis. Templates remain
  model-neutral; Setup → Review supplies explicit participant/judge backend, model, effort and
  fast-mode assignments through the existing runtime summary/customization flow. Start validation
  and the frozen run snapshot include every assignment. Existing templates keep their current
  behavior; switching a draft's stage kind preserves unrelated stages and names invalid fields.
- **R82 (shipped 2026-10-08)** — On reaching a Think Tank stage, Chuck creates one durable room and fresh
  participant agents in the run's project, then a fresh judge only after discussion ends. The room
  receives the run goal, stage objective and declared bound inputs as attributed stage context.
  Ordinary room ceilings, departures, independent openings, user input, permissions and end-only
  judging apply. A person can inspect/open the room from the stage row and run page. No standing
  orchestrator evaluation turn is required for this stage; existing/cross-project participants are
  supported only in standalone rooms. No additional project access or permission skipping is granted.
- **R83 (shipped 2026-10-08)** — Only the successfully published final judge synthesis completes a Think Tank
  stage. Its complete text becomes the configured named output; the durable stage result identifies
  the room and judge contribution as its source. Completion means synthesis was produced, not that
  participants agreed or that the recommendation passed a quality check. Participant reports,
  discussion ending, agent idle/exit, and staged but unpublished judge replies never advance the
  pipeline. Existing cleanup and human approval gates still precede the next stage. This specializes
  R63/R71/R75 and the ordinary stage-report authority only for Think Tank stages; the standing
  orchestrator remains the run's owner and receives durable stage output on its next ordinary stage.
- **R84 (shipped 2026-10-08)** — Setup, participant, judge and output-acceptance failures hold the current
  stage with a visible reason and applicable recovery action (R86 for output acceptance). Judge retry never reopens
  discussion. Restart retains the same room and committed history and holds uncertain room work for
  explicit recovery, without duplicate setup, synthesis acceptance or progression. Stop run fences
  further room work and cancels only work owned by that room/stage, including an in-flight room
  turn; unrelated private work is preserved. Linked room history and judge output have no automatic
  expiry. A retained run pins its stage room against deletion; terminal run deletion releases that
  pin without deleting the room, agents, transcripts, tasks or accepted output history. Standalone
  room lifecycle remains unchanged. Generic stage Continue/Retry/Replace cannot bypass room recovery
  or replace its configured participants.
- **R85 (shipped 2026-10-08)** — The shared-workspace warning, conflicting agent/run labels and confirmation
  control are readable in Core, Sky & Grove and Studio, including hover, focus and disabled states.
  Fixing their contrast preserves the existing warning text, explicit acknowledgement, conflict
  detection, retained start draft and idempotent run start. It does not introduce workspace isolation.

- **R86 (shipped 2026-10-08)** — A published synthesis awaiting stage acceptance is shown as **Accepting
  judge output**, not running discussion or failed judging. Transient acceptance failures retry
  automatically with bounded cleanup-style recovery. Exhausted/non-recoverable acceptance shows
  its reason and **Retry output acceptance**, which reuses that exact published entry without
  rerunning the judge. Refused oversized required context or synthesis names the field, preserves
  supplied data and accepts no partial stage result; correcting a judge submission does not spend
  another completed synthesis contribution. The run detail projection states the refusal reason
  and numeric limit, evaluated from the current published synthesis, so legacy paused runs show
  the same reason; no surface reconstructs it from attention text.

### 4.9 Shared orchestrator instructions

- **R87 (shipped 2026-10-09)** — A pipeline template has an optional **Shared orchestrator instructions**
  text field beside its standing orchestrator role in the template editor. Operators can define
  naming, grouping, delegation and other run-wide conventions once, independently of stage
  objectives. Template reads/writes, hand-editable JSON and Chucky drafts/proposals preserve the
  field. It accepts at most 16,000 Unicode code points; oversized text produces a field-named
  validation error, retains the editor draft and saves/starts nothing. Missing or whitespace-only
  text means no additional instructions. Starting a run freezes this text with the template;
  later edits affect future runs only. It is template semantics, not another run-start override.
- **R88 (shipped 2026-10-09)** — Chuck adds the frozen shared instructions to the standing instructions
  of each run-created standing orchestrator and dedicated stage coordinator. Claude receives them
  through Chuck's addition to its native system prompt; Codex receives them through Chuck's
  developer instructions. They are not sent as an initial ordinary message or repeated in stage
  assignments. Normal resume, wait/wake, native-session recovery, runtime switching and a fresh
  replacement standing orchestrator preserve the same guidance without accumulating copies.
  Stage objectives, inputs, outputs and reporting instructions continue to arrive through the
  existing durable assignment contract.
- **R89 (shipped 2026-10-09)** — The instructions are shared defaults; the standing block explicitly permits
  an exception stated in a stage assignment to override those defaults. They supplement the
  selected role and project context without changing saved roles/projects, permissions, project
  access or Chuck's stage/result authority. Naming and grouping remain agent guidance, not
  server-enforced rules. Ordinary delegated workers and Think Tank participants/judges do not
  automatically receive this standing block; an orchestrator can pass relevant guidance through
  ordinary delegation. Frozen agent instructions retain the ordinary session lifecycle, including
  after the run ends or is deleted; existing sessions and runs started before this feature gain
  no instructions retroactively.

### 4.10 Pipeline worktrees and descendant placement

- **R91 (shipped 2026-10-29) — Optional isolated checkout at run start.** Run setup offers creating one new
  worktree for the whole run, with editable branch and base, or using the selected project's current
  checkout. Creating a worktree is optional. Setup and Review identify the choice before Start;
  the run detail identifies the resulting workspace and branch. All stages share that checkout;
  this is isolation between runs, not between stages. Existing FS-19 base-selection and setup-warning
  behavior applies. The run stays within the original project: no project is created and its
  configured checkout is not changed. A creation failure starts no agents, retains the entered
  setup values and exposes the failure on the start surface or retained run for recovery.
- **R92 (shipped 2026-10-29) — Recursive workspace inheritance.** Every Chuck agent newly created for the
  run uses its selected workspace: the standing owner, replacements, dedicated coordinators,
  room-backed stage participants and judges, and workers/reviewers recursively created through
  delegated tasks. Pipeline lineage determines this placement without relying on agent-authored
  instructions. Retry, stage advance, wait/wake, resume and runtime switch retain the selected
  checkout. Agent/API metadata identifies the effective workspace. Additional directories retain
  their existing meaning; this adds no multi-repository isolation or automatic merge/PR behavior.
- **R93 (shipped 2026-10-29) — Recursive initial group placement.** Every newly created agent covered by
  R92 initially receives the run's designated ordinary group (the run display name), even when a
  descendant omits or requests a different group. This specializes R89's guidance-only grouping
  boundary. Later manual moves remain valid: stage transitions, resume and group changes to another
  member do not move an existing agent back. Group labels grant no control-plane authority.
- **R94 (shipped 2026-10-29) — Offer checkout removal when a run ends.** After completion, terminal failure or Stop
  has ended a run and its owned work has stopped, offer keeping or removing its newly created
  checkout. Keeping is the default; dismissing or ignoring the offer deletes nothing. The offer
  states that branch, commits and conversations survive, discloses uncommitted changes or an
  undetermined dirty state, and requires an explicit removal choice. No automatic removal occurs
  on stage completion, pause, crash, restart or run-record deletion. Existing/external checkouts
  are never offered for removal by this action. The offer remains reachable from terminal run
  details when the person was absent at termination.
- **R95 (shipped 2026-10-29) — Existing targets must share the selected checkout.** A pipeline task targeting
  an existing agent is refused when that agent's frozen workspace differs from the run's selected
  checkout, even within the same project. The error names the mismatch and directs the caller to
  launch a new agent for this run or select an agent in its checkout. Refusal changes no assignment,
  conversation or group. This is checked again at admission so a stale request cannot bypass it.
- **R96 (shipped 2026-10-29) — Retained workspace and explicit removal remain visible.** Removing a run-owned
  checkout keeps its branch, commits, agents, tasks, transcripts and project. Later resume of a
  conversation pointing there fails actionably rather than moving it to the project checkout or
  silently recreating a checkout the person removed. An out-of-band missing owned checkout is
  recreated from its recorded branch with the existing setup-warning behavior; a missing branch or
  replacement directory fails actionably. Retained checkouts remain inspectable and removable from
  a workspace list after run-record deletion. Deleting a run or project never implicitly deletes
  these checkouts. Old runs and sessions keep their existing workspace; no automatic migration.
  The workspace list identifies project checkouts separately from per-run worktrees and offers
  removal only for eligible run-owned checkouts.
  Workspace selection/status is visible on desktop and phone pipeline start/detail surfaces;
  retained-workspace management and checkout removal are desktop actions, with phone guidance
  directing the person there. Agents gain no new removal tool or filesystem permissions.

### 4.11 Goal-led unattended execution

- **R97 (shipped 2026-10-30) — The saved process is a plan for completing the goal.** Starting a reusable
  pipeline with its goal and required inputs authorizes its ordinary steps and their necessary
  repair/review work without further advancement clicks. The listed order is the usual path; the
  run owner may repeat or revisit work, choose a relevant branch, or omit an unnecessary step,
  recording the reason. A template can explicitly require a check or human checkpoint; the owner
  cannot omit that obligation or declare success while it is unsatisfied. A configured human
  checkpoint makes its associated stage required; ordinary chat is not checkpoint approval.
  This replaces R61/R71's unconditional requirement to execute every listed stage in fixed order.
  It does not authorize
  changing the user's goal, exceeding existing project/workspace access, or bypassing permissions.
- **R98 (shipped 2026-10-30) — Findings and recoverable failures remain the run's responsibility.** A review
  that finds defects produces useful findings and leads to repair and any necessary re-review;
  a clean review need not invoke Fix. A worker's failure, blocked report or interrupted execution
  does not by itself require human continuation input. The run owner evaluates available evidence
  and chooses further authorized work, mechanical recovery, or a recoverable pause explaining why
  it cannot finish. Required checks remain enforceable, and neither idle nor exit
  proves completion. Reports, findings and accepted completion remain durable and attributable.
- **R99 (shipped 2026-10-30) — Human attention names a decision the run cannot make.** A run asks for input
  when a required fact or decision cannot be obtained through its authorized work, an action needs
  permission it does not have, a configured human checkpoint is reached, or bounded recovery is
  exhausted. It states the concrete question or exhausted operation, relevant findings, and what
  an answer or repair will permit. Exhaustion pauses rather than terminally failing the run: the
  person retains its position, agents, workspace and results and can repair the problem and Resume,
  or provide instructions through the conversation. Resume after an external repair requires no
  invented nonempty text. A generic failure/blocked label alone is insufficient. An answer through
  the run or responsible agent conversation continues the same goal without requiring a separate
  Continue action or invented nonempty continuation text. Explicit Stop and explicit human holds
  take precedence over automatic continuation.
- **R100 (shipped 2026-10-30) — Input is accepted while the run waits or recovers.** Messages to its responsible
  coordinator use normal conversation input, including while its assignment is waiting, preparing
  to resume, or awaiting human input. An accepted message is durably retained with its attachments
  and delivered through the tracked assignment, with acceptance distinct from delivery. A retry
  of the same submission does not duplicate it. Waiting-assignment admission must not reject and
  discard otherwise valid input or wake an empty turn in its place. Input that answers a pending
  question resumes its authorized work; other input is delivered as a correction or instruction,
  without implicitly approving a permission request or bypassing a human checkpoint.
- **R101 (shipped 2026-10-30) — Leaving the page does not transfer recovery to the person.** Chuck retains
  responsibility for every active run across waits, interrupted agents and server restart. Known
  recoverable delivery, scheduling, cleanup and execution problems are retried or continued within
  a finite policy; known future quota wakes use the existing quota policy. It distinguishes useful
  ongoing work and legitimate waits from an actionable assignment that has stopped progressing.
  Recovery does not manufacture success, duplicate an uncertain external effect, restart explicitly
  stopped work, or evade existing permission/native-session boundaries. Exhaustion produces a
  recoverable pause and a notification; a run cannot remain nominally active indefinitely after its
  allowance is exhausted. The default is three automatic repair/revisit rounds; reporting findings
  does not itself spend a round. Necessary repair and re-review belong to a round rather than
  requiring separate human approvals. Explicitly resuming an exhausted run grants another allowance;
  ordinary status updates, rejected reports and restarts do not reset it. If the standing owner's
  native conversation cannot resume, Chuck may automatically create a visibly fresh replacement
  with the same frozen runtime, workspace and permission settings and durable run handoff, including
  pending accepted human input. The old identity/history and useful child work remain preserved.
  This is a new conversation, never a claim of restored native history; uncertain actions are
  investigated before repetition. Exhaustion or inability to finish remains paused so the user can
  still resolve it; successful completion and explicit Stop are terminal.
- **R102 (shipped 2026-10-30) — Judgment uses agents; routine control does not require extra inference.** The
  run owner remains accountable for interpreting findings, choosing repairs and resolving ambiguous
  branches. Ordinary advancement after an accepted decision, retained-message delivery, known
  retryable control failures and scheduled wakes do not require separate LLM approval turns.
  Progress supervision does not repeatedly prompt an LLM merely to poll status. Additional work
  and genuine judgment may consume model usage; the feature makes no promise of inference-free
  autonomous judgment. Coordination roles serve useful work rather than mandatory acknowledgments.
  The existing orchestrator supplies useful judgment alongside programmatic advancement and error
  handling; this redesign adds no second execution mode solely to eliminate owner usage.
- **R103 (shipped 2026-10-30) — Supervision is optional until there is something only the person can do.** The
  run view and API expose the current work or wait, automatic recovery, questions, chosen deviations
  and final result, with required checks and their evidence inspectable. Completion and genuine
  needs-input/exhaustion use existing notification preferences so the person need not poll the page.
  Existing durable history, transcript and workspace retention/deletion rules continue to apply;
  this redesign introduces no automatic deletion or broader permissions. It adds no general graph
  editor or condition language. Every new run, including one from an existing valid version-2
  template, uses the new behavior without template regeneration or an adoption toggle. Omitted
  required-check markers mean the listed steps are the usual plan, not newly inferred hard gates;
  explicit human approval gates and instructions remain binding. Existing records and history are
  retained; no legacy executor is kept solely to preserve the old intervention behavior.

### 4.12 Simpler pipeline setup and verifiable runs

- **R104 — retired 2026-11-14:** R110–R111 cover authoring with the existing stage contracts.
- **R105 — retired 2026-11-14:** R110–R112 cover configuration and launch using existing defaults.
- **R106 — retired 2026-11-14:** Stage execution and staged instruction delivery retain R62–R64
  and R97–R103, including the current recovery allowance.
- **R107 — retired 2026-11-14:** Revision-bound evidence and independence enforcement are separate
  product decisions.
- **R108 — retired 2026-11-14:** A versioned run brief is a separate product decision.
- **R109 — retired 2026-11-14:** Run supervision and run API changes are outside this design.

- **R110 (shipped 2026-11-15) — Author the usual workflow as named stages.** The basic editor shows the
  template title and ordered stage list. Name each stage and write its instructions. File paths
  or references can be included in those instructions under the existing workspace access rules.
  Template, stage, binding and Think Tank participant identities are generated or retained by
  Chuck and hidden in normal authoring, launch and supervision, including field-level diagnostics.
  Templates and stages can be renamed without changing identity. This refines R51's missing-resource
  labels: ordinary summaries identify unavailable resources in words. Existing CLI/API identifiers
  and exact proposal payloads remain available through technical details. The standing orchestrator
  and standing coordination use existing defaults when valid. Role selection, shared instructions,
  named run inputs, dedicated coordination and Think Tanks remain available. Save validates the
  draft, identifies the affected field by name and preserves edits. Chucky proposal review retains
  its existing consent.
- **R111 (shipped 2026-11-15) — Configure requirements and explicit handoffs only when needed.** Ordinary
  stages need no gate setting or input/output bindings. The owner receives its existing stage
  assignment, prior result context and normal workspace access. The stage editor allows **Required
  for completion** and **Require human approval**, and shows configured requirements in the stage
  list. Required for completion means Chuck needs an accepted successful result for that stage
  from this run before it can finish. Human approval implies that requirement and pauses the run
  after a successful visit until the operator approves it. Use explicit handoffs when Chuck must
  require a declared result value or verify its presence before entering a consumer stage. The
  author can name an output on its producing stage and select it by source on the receiving stage.
  Existing contracts that need named bindings, including the Think Tank synthesis, retain them.
  Opening and saving existing templates preserves identities, flags, descriptions and bindings.
  The template format and the engine's delivery, reporting and gate behavior stay the same.
- **R112 — retired 2026-11-14:** R113 keeps the current setup and review flow and reduces
  optional or repeated information within it.
- **R113 (shipped 2026-11-15) — Keep launch focused on the decisions it already needs.** Retain desktop
  Setup and Review and the phone's single launch form. Use the template name unless the operator
  chooses a custom run name. Expose a custom name if the draft already has one. Desktop Setup
  groups identical runtime choices. Review shows the effective checkout and actual runtime
  selections before Start. Goal, workspace choices, named inputs required by the template, runtime
  overrides, and missing or invalid choices remain visible at the point of use. Exact proposal and
  shared checkout confirmation, launch validation and the persisted snapshot keep their existing
  contracts.

- **R114 — Confirm leaving a template with unsaved edits.** Leaving a new or existing
  template editor asks before discarding changes. Cancel keeps the editor and its values.

## 5. Acceptance criteria

- **A53 (shipped 2026-10-09)** (R87) — Enter naming/grouping guidance once, save/reopen the template, then
  start a run containing standing and dedicated stages without copying that guidance into their
  objectives. CRUD, serialized API/CLI round trips and Chucky proposal preview/approval retain
  the exact text. Editing an approved proposal invalidates its existing confirmation. Missing,
  empty and whitespace-only fields preserve existing behavior; 16,000 code points pass and
  16,001 fail by field before save/start, with the editor draft intact. *Verify:* canonical
  validator and producer-derived HTTP/proposal/CLI fixtures, editor interaction tests and a
  rendered template-edit → save → reopen → start journey in all three desktop appearances.
- **A54 (shipped 2026-10-09)** (R88–R89) — Inspect actual launch/provider parameters for a standing owner and
  dedicated coordinator: the shared block occurs once in Claude's native-preset system addition
  and Codex's developer instructions, beside the existing role/project/Chuck guidance. Initial
  and later stage messages and durable assignments contain no copy of the block. An explicit
  stage exception is allowed by the standing block. Ordinary workers and room participants/judges
  receive no automatic block; saved role/project files and permissions remain unchanged.
  *Verify:* server launch/task-dispatch integration and adapter-schema/serialized runtime tests;
  a bounded packaged Claude/Codex probe checks standing-guidance adoption separately from fake
  delivery proof, without claiming naming/grouping compliance from prompt emission alone.
- **A55 (shipped 2026-10-09)** (R87–R89) — Start with guidance A, change the saved template to B, and exercise
  next-stage dispatch, Continue/Retry, wait/wake, server restart/native resume, failed-load
  refusal, runtime switch and explicit standing replacement. The original run's
  orchestrators retain A once; a new run receives B. End/delete the original run and resume its
  retained agent: its frozen prompt remains available. Sessions/runs without the field stay
  unchanged, and no recovery silently omits guidance after a stored-context read failure.
  *Verify:* frozen-session and pipeline integration/fault tests with provider-boundary capture;
  native-context-loss supervision remains covered by the existing recovery contract.

- **A52 (shipped 2026-10-08)** (R86) — Lose the post-publication kick and fail stage acceptance before commit.
  Reconciliation accepts the same synthesis once without another judge turn; persistent failure
  exposes Retry output acceptance and replay mutates no earlier output. Oversized stage context
  and synthesis refuse before side effects/staging with a field-named error and preserve data.
  *Verify:* boundary/fault-injection state/server tests and the failure state in A50's rendered pass.

- **A48 (shipped 2026-10-08)** (R81–R83) — Save a mixed ordinary → Think Tank → ordinary template, start it
  through Setup → Review with participant/judge runtime defaults and one override, and verify the
  snapshot and launched identities agree. A fake-provider room preserves disagreement, publishes
  its judge synthesis once, and the next stage receives the exact named text. No standing-owner
  evaluation turn occurs. Idle, participant success, discussion end, and an unfinalized judge reply
  cannot advance; a human gate waits after accepted synthesis. *Verify:* validator, serialized
  HTTP/proposal/CLI, state and fake-provider integration tests plus a rendered desktop journey.
- **A49 (planned)** (R84) — Fail setup after one launch, fail a participant and then the judge,
  restart at each boundary, and explicitly recover without duplicating agents or discussion.
  Race Stop against setup, judge publication and next-stage creation. No stopped run advances or
  admits further owned work, no unrelated private turn is cancelled, and transient cleanup retries
  remain durable. A retained room refuses deletion; deleting its terminal run preserves readable
  room history and outputs and permits ordinary eligible room deletion. *Verify:* state/server
  race and fault-injection tests and a rendered recovery journey.
- **A50 (shipped 2026-10-08)** (R82–R84) — Inspect the active room, a held failure, judge synthesis and retained
  completed stage at 1024px and a wider desktop in all three appearances. Identify the room phase,
  required action, source and completion meaning without reconstructing an agent transcript.
  *Verify:* focused real-browser start → room → judge → next-stage → retained-history journey;
  bounded packaged Claude/Codex room/judge probe remains an implementation acceptance gate.
- **A51 (shipped 2026-10-08)** (R85) — Trigger the real shared-workspace warning from both modal and inline
  start flows in all three appearances; read the warning, conflicts and button and exercise keyboard
  focus, pending/disabled state, refusal and confirmed retry. Exactly one run starts only after the
  acknowledgement. *Verify:* start-form interaction tests and a real-browser contrast check.

- **A35** (shipped 2026-09-13; R61–R64, R75) — Run spec → implementation → correctness review → additional
  review → final validation against a fake provider. Assert one normal orchestrator identity,
  distinct durable stage assignments, ordered activation, stage-local inputs, and persisted outputs.
  Idle alone and a replayed earlier report do not advance. A dedicated review-stage configuration
  creates a child coordinator while the standing agent remains the stage assignee and sole reporter.
- **A36** (shipped 2026-09-13; R63–R64, R68) — In a multi-repository fixture, implementation creates several
  tasks and adds one for a discovered dependency. Review uses the implementation outputs to choose
  reviewers, sends fixes to original implementors, replaces failed work, and re-reviews. Assert that
  no template child graph is needed and no obsolete child outcome prevents the orchestrator from
  reporting the completed objective. Repositories share one configured project; cross-project task
  targets, arms, and unauthorized context reads fail without mutation.
- **A37** (shipped 2026-09-13; R62, R64, R66) — Fault-injection tests restart before and after assignment,
  report acceptance, and stage advancement. Assert one durable current stage, no guessed success or
  duplicate progression, retained child work and outputs, and a recoverable interrupted assignment.
  Resume with durable context even when conversation context is unavailable.
- **A38** (shipped 2026-09-13; R65–R67) — A rendered supervision journey opens an active run, its standing
  orchestrator, stage-specific delegated work, a completed stage's outputs, and an interrupted run's
  recovery action. Verify that completed work remains inspectable and the page distinguishes waiting
  from interruption without requiring the person to infer either from a transcript.
- **A39** (shipped 2026-09-13; R69) — Upgrade a fixture containing old templates, active and completed runs,
  pending proposals, and unrelated tasks/transcripts. Verify the authorized pipeline reset is
  replay-safe, old owned runtimes are stopped, waiting arms resolve, and unrelated data survives.
- **A40** (shipped 2026-09-13; R70–R71) — Race Stop and stage completion with nested child creation, admission,
  Retry/Re-arm, result reporting, and an in-flight launch. Restart during cleanup. Assert that no
  work escapes the committed closure boundary, no next stage starts early, old results remain
  unchanged, and a borrowed agent's unrelated subsequent turn is not stopped.
- **A41** (shipped 2026-09-13; R72–R74) — UI/API tests start with one normal runtime selection and a dedicated
  review override; recover a blocked, interrupted, and replaced orchestrator; verify replacement
  sees prior run results and can repair run work but cannot control unrelated tasks. After run end,
  message and task-target its former orchestrator successfully under ordinary lifecycle gates.
- **A42** (shipped 2026-09-13; R67, R73) — Refuse a person-authored stage success and deletion of a stage
  task referenced by a retained run. Delete a terminal fully-cleaned run and verify task results,
  lineage, agents, and transcripts survive; deletion of a child preserves readable result evidence.
- **A43** (shipped 2026-09-13; R64–R66, R75–R76) — Configure the first stage with a dedicated coordinator,
  then run a fake-provider standing → stage coordinator → worker/reviewer hierarchy at capacity one.
  Assert standing stage ownership from the start, exactly one managed coordinator despite replay,
  upward result delivery and no advancement on child success/failure alone. The coordinator normally
  directs its descendants and lacks run-wide or ancestor-report authority. Exercise direct standing
  intervention: successfully sent correction mail remains visible after wait/resume/restart,
  ownership is unchanged, and a later standing stage result alone closes the stage. Render both
  roles and distinguish the child report from the accepted stage result in run supervision.
- **A44** (shipped 2026-09-13; R70–R71, R77) — Inject transient stop and release failures, restart during
  backoff, and run two reconcilers concurrently. Cleanup eventually succeeds and progresses exactly
  once without a user action; no child escapes and no slot releases early. Persistent failure and
  a classified non-recoverable failure alone produce actionable attention. Repair and Retry cleanup
  complete only cleanup, without repeating the accepted work or resetting backoff on every restart.
- **A45** (shipped 2026-09-13; R76, R78) — Make direct standing-owner interventions while the stage coordinator
  is stopped or waiting and send best-effort FYIs. Assert durable deferred mail and no extra model turn. Resume for child
  results or a user assignment and verify inline intervention messages, normal scoped coordination
  and unchanged stage-report authority. An explicit action request uses waking mail; exercise the
  overflow/restart/successor cases in FS-06.A22–A25.
- **A46 (planned)** (R79) — On an active and a finished run with long stage names, multiple visits,
  run inputs, overwritten stage outputs, and long values, start from the run page and identify its
  state, current position, next stage, and required action without reading setup metadata or the
  value projection. Open an attempt at the supported desktop floor and a wider viewport; its result,
  runtime, and full output text remain readable and unobscured. Confirm the relevant input is
  identified at a recovery point and that neither run presents a duplicate setup or value panel.
  *Verify:* J14 in a real browser and focused run-page interaction tests.

- **A1** — A person creates and edits one model-neutral four-stage template, starts it
  once with Codex Work and Claude Review and again with those runtime assignments reversed, and
  observes that neither run choice nor later template edits change the other run or template.
  *Verify:* template/run API and Pipelines UI tests.
- **A2** — A fake four-stage run launches exactly one chat agent at a time with the
  configured role/backend/model and assignment, skips Fix on validation success, and routes a
  validation failure through Fix then back to Review and Validate. *Verify:* server integration test
  with fake runtimes.
- **A3** — Idle/done without a result never advances; an authenticated current-stage
  result advances once after the turn becomes idle; duplicate, stale, and spoofed reports do not.
  *Verify:* MCP identity and pipeline transition race tests.
- **A4** — A stage-reported failure follows its configured transition; launch failure,
  crash, and blocked result pause with an honest cause; blocked Continue resumes the same agent under
  a new attempt while Retry and loop revisit use a fresh agent; Stop prevents future launch.
  *Verify:* failure-injection server tests.
- **A5** — Restart at each transition boundary restores one current attempt and never
  loses a result or launches a duplicate agent. *Verify:* persistence/restart integration matrix.
- **A6** — Pipeline launch uses normal permission and backend validation, and a missing
  referenced role or unknown run-time project/backend/model prevents any process start. *Verify:*
  composition and validation tests.
- **A7** — In a browser journey, a person starts Codex Work with Claude Review/
  Validation, follows live stage status, resolves a pause, observes a repair loop, and opens every
  stage transcript from the completed run. *Verify:* usability journey J14.
- **A8** — Concurrent same-project runs are allowed only after the start surface makes
  the shared-workspace boundary visible; deleting one completed run removes its pipeline record but
  leaves every stage agent and transcript in the ordinary archive. *Verify:* run lifecycle API/UI
  tests and J14.
- **A9** — Run-start text inputs and one stage's named outputs resolve into a later
  stage's declared inputs; an unresolved required input prevents accepting the transition; text that
  names a nonexistent path remains opaque rather than receiving a false existence guarantee.
  *Verify:* template validation and run-transition tests.
- **A10** — Create with Chucky offers configured project/backend/model choices for
  the creator, launches the session into the selected project rather than an assumed default, holds
  the launch closed while no listed project is selected, supports a clarifying conversation, and
  places a valid model-neutral draft into the editor. Launching keeps the person on the Pipelines
  approval surface, and the builder session panel shows the loading, running (with an **Open
  Chucky chat** link), and stopped (link withheld, pending proposals still listed) states. Its
  Save and Start requests show the exact payload for separate one-time approval; denial
  has no effect, payload edits invalidate approval, and an approved request executes once. *Verify:*
  fake-runtime server test, `ui/src/features/pipelines/ChuckyBuilder.test.tsx`, and J14.

- **A11** (R31) — Run setup offers effort only for a stage whose assigned model declares
  levels, a run started with per-stage efforts launches each stage agent at its assigned level, an
  undeclared level prevents the whole run from starting with a named field error and no process, and
  run supervision plus the frozen run snapshot report each stage's effective effort. *Verify by*
  pipeline run-start validation tests, a manager test starting a run with per-stage efforts, and the
  Pipelines run-setup/supervision UI tests.

- **A12.** Archiving a project with an active pipeline stops the run before archiving its
  stage agent; no later pipeline recovery or control starts an agent while the project is archived. —
  pipeline/project-archive integration regressions; J14.

- **A13** (R33) — An approved Save and an approved Start each stop appearing under
  pending proposals after the mutation commits and after a reload, two proposals differing only in a
  caller request id resolve to one record whose exact payload is what the approval surface holds in
  either order, and one unreadable proposal record does not hide the others. *Verify:*
  `internal/pipeline/proposals_test.go`, `internal/state/pipeline_proposals_test.go`, and
  `ui/src/features/pipelines/ChuckyBuilder.test.tsx`.

- **A14** (R35/R36/R41) — Opening Pipelines lands on Runs; switching to Templates shows
  the template library with no run history and no start form on screen, and switching back shows no
  template editor. A run page and a template page each reload correctly from their own URL. *Verify:*
  `ui/src/features/pipelines` routing tests and J14.
- **A15** (R36/R37) — Start run collects template, name, project, goal, required inputs,
  and per-stage runtime in a dialog; a valid start opens the new run's page, and a start rejected
  for an undeclared effort level or a missing required input keeps the dialog open with the named
  field error and starts no process. *Verify:* Pipelines run-setup UI tests and J14.
- **A16** (R38) — A completed run whose validation failure routed through Fix and back
  through Review and Validate shows each of those visits as its own timeline entry in execution
  order, each naming its stage, visit number, runtime, outcome, and result; an interrupted attempt
  with no report is shown as unreported. *Verify:* run-detail UI test over a fake looping run and J14.
- **A17** (R39/R40) — For a stage agent that created two tasks, the attempt shows three
  cards — the stage agent and both assigned agents — a running card opens `/agent/{id}` while a
  finished one opens its archive transcript, an agent created by a delegated agent does not appear,
  and no card exposes a lifecycle action. When blocked continuation reuses one stage agent across
  two attempts, a task appears only under the attempt during which it was created. A run that
  finished while a delegated agent is still running states the distinct remaining-agent count even
  when the visible delegated cards are capped. A running attempt with mixed task states makes
  running work stand out from subdued finished and waiting work. Finished work retains a green
  border, waiting work has a neutral border, and reduced motion keeps the running indicator
  still. *Verify:* run-detail UI tests over a fixture with delegated tasks, J14, and a browser
  run-detail fixture with mixed task states.
- **A18** (R42) — A pending `save_template` proposal is actionable on Templates and
  counted on Runs, a pending `start_run` proposal is actionable on Runs and counted on Templates,
  and approving either still consumes it exactly once. *Verify:*
  `ui/src/features/pipelines/ChuckyBuilder.test.tsx` and J14.
- **A19** (R43) — A link to the combined page carrying a selected run opens that run's
  page, and a link naming a deleted run or template explains the absence and returns to the matching
  list. Returning with browser Back after deleting a finished or cancelled run does not display
  its cached timeline or actions. *Verify:* Pipelines routing tests.
- **A20** (R44) — Deterministic browser fixtures cover an empty and populated Runs ledger,
  a long looping run, and a maximum-shape 32-stage/64-declaration template. At the existing desktop
  floor, the run keeps live state/actions ahead of secondary setup and values, completed attempts
  remain compact until opened, the template editor mounts one selected stage form rather than all
  32 full forms. Opening a template from the bottom of the library shows the heading and return
  link, and selecting a stage whose form is above the viewport brings its editor into view.
  The three-step start dialog retains values and keeps its navigation/actions
  available without horizontal page overflow. *Verify:* Pipelines visual-matrix fixtures and J14.
- **A21** (R45) — In a real browser, switching Runs/Templates, opening the start dialog,
  expanding an attempt, and receiving one new attempt each use one brief continuity transition;
  a background refetch leaves the rendered list/detail in place and does not replay those entrances.
  With reduced motion emulated, the same route, dialog, disclosure, and live-update sequence is
  fully usable with transform/entrance motion absent. *Verify:* component state-preservation tests,
  presentation-contract/static CSS checks, and J14 in normal and reduced-motion modes.
- **A22** (R36) — A fixture with 121 retained runs initially shows the first bounded page,
  states the total, loads the rest through **More runs** without duplicates, and reaches an explicit
  complete-history state. A run whose template was later edited or deleted still shows its frozen
  current-stage title in the ledger. *Verify:* run-list API/UI pagination tests and J14.
- **A23** (R39) — Reloading a run detail before the global live snapshot hydrates still
  renders the stage and delegated cards with bounded previews from the detail response; a delegated
  task whose agent state is missing renders one honest non-linking fallback card, while a later
  `state_update` refreshes an available card in place and updates its explicit live/archive route.
  *Verify:* run detail projection/API/UI tests and J14.
- **A24** (R46) — On a home with no valid template, Runs disables **Start run** and
  offers a link to Templates. With a template that declares a required named input, filling only the
  display name and goal leaves **Next** disabled beside a message naming that input, with the empty
  input marked; filling it enables **Next** and clears both. *Verify:*
  `ui/src/features/pipelines/PipelinesPage.test.tsx` and
  `ui/src/features/pipelines/RunStartForm.test.tsx`.

- **A25** (R47) — A rendered stage assignment states that the one result call ends
  the agent's part, that chat input during a blocked pause is out of band and cannot be recorded,
  and that the person's answer arrives as a new assignment; an accepted `blocked` result repeats the
  pause wording while an accepted `success`/`failure` result does not; and a second report from the
  same attempt is refused with a message saying its participation has ended and that work done since
  cannot be recorded. *Verify:* `internal/pipeline/blocked_chat_answer_test.go` and
  `internal/messaging/pipeline_tools_test.go`.

- **A26** (R48) — A run paused by restart recovery, by a failed stage launch, or by a
  failed stage resume shows no **Open agent** action, keeps **Retry stage**, and states that the
  stage agent can no longer report against the run; a run paused as `blocked` still links to its
  live stage agent. A run paused over an interrupted assignment for repeated non-reporting likewise
  shows no **Open agent**, names Resume and Retry when both are eligible, and states its reason in
  a sentence rather than a code. *Verify:* `ui/src/features/pipelines/RunBrowser.test.tsx`.

- **A27** (R49/R50/R57) — Rejecting a pending proposal removes it from the pending
  list, lists it as declined with its decline time, and survives a reload; the pending count the
  other sub-destination shows drops by one. Deleting that declined entry removes the record, and it
  is still absent after a reload. Re-proposing byte-identical content after a reject, and again
  after a delete, each leaves exactly one pending offer rather than zero or two.
  Both orderings of the Reject-versus-approval race run for both proposal kinds, against the durable
  store rather than a mocked one: an approval that commits first leaves a later Reject with no
  declined entry, the refusal explained and the entry gone as consumed; a Reject that lands first
  does not prevent the approval, and the record ends listed as consumed in neither the pending nor
  the declined list while the saved template or started run exists exactly once. Concurrent Rejects,
  concurrent Deletes, and a Reject racing a Delete each produce one effect, with every loser told
  what happened — consumed, already declined, or already gone — and never a second success or a
  silent no-op. A mutation that commits while its consumption mark fails leaves exactly one listed
  offer for content that already exists, and the next identical proposal re-arms that same record
  rather than adding a second. A Reject or Delete the server refuses leaves the
  entry visible with its action retryable, and a stale action from an out-of-date view is refused
  with the durable state rather than applied. — `internal/state/pipeline_proposals_test.go`,
  `internal/pipeline/proposals_test.go` (both orderings for both kinds, and the leftover-offer
  failure mode), `internal/server/pipeline_handlers_test.go`, and
  `ui/src/features/pipelines/ChuckyBuilder.test.tsx`.

- **A28** (R51) — A pending 32-stage `save_template` proposal renders collapsed:
  its kind, template title, stage count, and pending age are present and its payload is not
  rendered on the card, so the template library remains the surface's first content. **Review
  proposal** and **Reject** are its primary actions, and Review opens the editor with the canonical
  payload unchanged. The whole pending/declined × save/start matrix collapses the same way:
  a declined `save_template` record and a pending and a declined `start_run` record each summarize
  with their own fields, a declined record showing its decline time where a pending one shows its
  age, and a record at the largest size the limits module admits still leaves the template library
  and run ledger as the surface's first content. A `start_run` summary names its template's current
  title and follows a rename. Once that template is deleted, the summary says the template is gone
  and **Review proposal** still makes the exact details readable. A proposal whose payload cannot
  be summarized still lists with its kind and a fallback message.
  — `ui/src/features/pipelines/ChuckyBuilder.test.tsx`, `RunStartForm.test.tsx`; J14.

- **A29** (R53) — A rendered assignment states that the boundary is the
  accepted result, that a refused call records nothing and leaves the attempt still owing one, and
  that a retryable refusal means correct and call again. A `validation_failed` refusal of
  `report_pipeline_stage_result` says the attempt still owes a result and names what to change,
  leaves the run at `await_result` with the attempt untouched, and a corrected second call from the
  same agent is accepted. A report from an attempt whose participation has ended is still refused
  with R47's terminal wording. — `internal/pipeline/refused_report_retry_test.go` (the committed
  skipped reproduction, unskipped by the implementation) and
  `internal/messaging/pipeline_tools_test.go`.

- **A30** (R54) — A run whose stage agent holds an unanswered approval carries
  an attention reason naming that wait and emits the needs-attention notification; resolving the
  request clears the reason and the notification is not repeated; a run whose stage agent is busy
  with no pending request carries neither. — `internal/pipeline` manager tests,
  `internal/server/pipeline_handlers_test.go`, and
  `ui/src/features/pipelines/RunBrowser.test.tsx`.

- **A31** (R55) — At an ordinary `blocked` pause, the disabled **Continue**
  control names the continuation input it is waiting for, and both **Continue** and **Retry stage**
  state their consequence including that Retry uses a fresh agent; the recovered pause R48 defines
  still withholds Continue. — `ui/src/features/pipelines/RunBrowser.test.tsx`.

- **A32** (R56) — A completed run's timeline renders each attempt's declared
  outputs within that attempt's entry, and the run's named values are expanded without a click. An
  attempt that declared no output renders unchanged. — `ui/src/features/pipelines/RunBrowser.test.tsx`.

- **A33** (R74) — A fake run whose second stage is retried creates each run agent
  with the frozen run-name group stored on it; that section carries the member count, per-state summary,
  persisted collapse, and **Stop group**/**Archive group**; a member moved out with **Move to group** keeps both
  its run/stage card badge and its place on the run's page; and stopping a stage's group stops its
  members and leaves the run paused with recovery actions rather than finished. —
  `internal/pipeline/manager_test.go` for the label a retried stage composes,
  `internal/server/pipeline_handlers_test.go` for that label reaching the agent's group and for the
  ordinary stop that group Stop uses leaving the run paused and retryable, and
  `ui/src/components/grid/CardGrid.test.tsx` for the sections it produces.

- **A34** (R59) — Run setup offers a fast-mode control only for a stage
  whose assigned model declares fast-mode capability; a run started with per-stage fast modes
  launches each stage agent requesting its assignment; a fast mode assigned to a stage whose model
  declares none keeps the dialog open with the named field and starts no run; and run supervision
  plus the frozen run snapshot report each stage attempt's applied fast mode, showing normal speed
  for a stage whose session did not offer it rather than repeating the assignment. *Verify by*
  pipeline run-start validation tests, a manager test starting a run with per-stage fast modes, a
  manager test against a `fakeacp` scenario that withholds the option, and `RunStartForm` /
  `RunBrowser` tests.

- **A47 (shipped 2026-09-26)** (R80) — Start a run with a standing owner and at least two dedicated coordinators
  through Setup → Review using defaults without opening Customize runtimes. Change one assignment
  and fast mode, collapse/reopen, and verify the summary, review and submitted assignments agree.
  Exact-proposal values survive toggling and catalog refresh; editing invalidates confirmation as
  before. Invalid/missing runtime fields open and focus the appropriate controls while retaining
  the rest of the form. Shared-workspace refusal/confirmation and start retry remain intact.
  *Verify by* run-start component tests and FS-12.A24's rendered pass.

- **A56** (R90) — Validate then Save a new template with id `BAD ID`, and one with stage id `BAD`:
  each Save returns the validation envelope carrying exactly Validate's diagnostics, no template is
  stored, and the editor lists them. *Verify by* the `internal/server` pipeline template handler
  test and `TemplateEditor.test.tsx`'s refused-save diagnostics case.

- **A57** (R91, R92) — Start two runs with distinct new branches, and another using the
  current checkout. Inspect the effective launch cwd for each standing owner, dedicated
  coordinator, room participant/judge and at least two generations of delegated workers. Each
  run shares its selected checkout and isolated runs differ. Retry/replacement/resume/switch
  retain it. A branch collision creates no agents and preserves setup input. *Verify:* pipeline
  integration tests capturing provider launch parameters, plus a run-start/detail browser journey.
- **A58** (R93) — Omit and override group in descendant task requests and check initial
  placement in the run group through two generations, room agents and orchestrator replacement.
  Manually move an agent, then resume and advance the run; the move survives and newly created
  descendants still receive the run group. *Verify:* pipeline/task integration and UI grouping tests.
- **A59** (R94) — End a run with a dirty owned checkout, dismiss the removal offer, reload,
  reopen it and explicitly remove. Check default retention, truthful dirty/unknown state, preserved
  branch/commits/history and no removal of a shared/external checkout. Pausing or crashing a run
  offers no terminal cleanup. *Verify:* worktree/pipeline lifecycle integration tests and a browser
  journey covering completion while absent and explicit dirty-checkout removal.
- **A60** (R95, R96) — For an isolated run, refuse assignment to an agent in a sibling
  checkout or the project checkout, including a target changed between task creation and admission.
  In project mode a target in the selected project checkout is eligible, and matching isolated
  targets are eligible under ordinary authority rules. Remove an owned checkout explicitly and verify
  resume fails; delete it out of band and verify recorded-branch recreation; replace its directory
  and verify no repair/removal occurs. Delete a terminal run and find its retained checkout in the
  workspace list. *Verify:* task/lifecycle integration tests, real-Git fixtures and a browser journey.

- **A61 (planned)** (R97, R98, R103) — Start a saved Work → Review → Fix process and leave the
  run page. Have Review find a real repairable defect, complete Fix and the required subsequent
  check, and observe an attributed completion notification without Continue/Retry clicks. A second
  clean-review run omits unnecessary Fix work and records why. *Verify:* deterministic fake-provider
  pipeline integration plus a run-start-to-notification browser journey; real agent quality is not
  inferred from the fixture.
- **A62** (R97, R98) — Exercise a justified revisit/branch and an attempted omission of
  an explicit required review. The first records its reason and retains prior results; the second
  cannot produce successful completion without the required evidence. Idle, exit, duplicate and
  stale reports cannot complete outstanding work. *Verify:* pipeline authority/routing integration.
- **A63** (R98, R99) — A failed worker is repaired or replaced within authorized policy
  without human input; a genuinely missing user decision produces one concrete question. Answer
  through the coordinator conversation and complete the run without opening a separate Continue
  form. An informational correction does not approve an outstanding tool permission or checkpoint.
  *Verify:* fake-provider/task/pipeline integration and the question-answer browser branch.
- **A64 (planned)** (R99, R100) — Submit text and an attachment while the coordinator waits, restart
  before delivery, retry the same submission, and observe the retained input delivered once through
  its assignment. Repeat while resumption is pending and while the run asks a question. Show accepted
  versus delivered truthfully and preserve a later draft. *Verify:* server receipt/continuation
  integration, the WAIT-PROMPT reproduction, and desktop/phone composer checks.
- **A65** (R101, R103) — Interrupt recoverable execution, an admission and a cleanup,
  including restart during recovery; observe automatic bounded recovery without duplicate work or
  human retry. Leave an actionable assignment idle without a result and exercise recovery/exhaustion;
  a legitimate child wait or long-running tool is not mistaken for success or blindly relaunched.
  Stop during recovery prevents future work. *Verify:* controlled-clock/runtime pipeline integration.
- **A66** (R99, R101, R103) — Make repair repeatedly fail without progress and exhaust
  the three-round allowance. The run pauses, preserves its position and useful work, and reports
  the cause and a practical next action through the existing notification surface. Fix the external
  problem and Resume without invented text; separately provide instructions through the conversation.
  Both continue the same run with renewed allowance and retained results. Restart or duplicate input
  does not renew allowance twice. Explicit human holds/provider approvals are never auto-approved.
  *Verify:* bounded failure/restart integration and a paused-repair-resume browser journey.
- **A67 (planned)** (R102) — Capture model invocation reasons for an ordinary successful sequence,
  known mechanical retries and a branch requiring judgment. Mechanical events add no polling or
  acknowledgment-only model turns; the branch invokes its accountable agent with the relevant
  evidence. The owner includes its decision with its existing result rather than making an extra
  acknowledgment-only call. *Verify:*
  fake-provider invocation capture, with no inference about real-provider cost or judgment quality.
- **A68** (R101, R103) — Start from an unchanged valid version-2 template with omitted
  required-check markers, then one with an explicit approval gate. Both use the new run behavior;
  only explicit obligations are enforced, and the approval gate cannot be skipped. Reject native
  resume and observe a fresh same-runtime owner with the run's workspace, durable evidence and
  pending accepted input; retain the original identity/history and useful child work. Migrate an
  existing run's visits without changing task/result identities or blindly repeating current work.
  *Verify:* old-JSON/start serialization, migration and fake-provider lifecycle tests; one bounded
  packaged Claude/Codex replacement probe verifies real handoff delivery when credentials permit.

- **A69 — retired 2026-11-14:** A72–A73 cover the revised authoring and launch design.
- **A70 — retired 2026-11-14:** Existing stage, evidence, recovery and Stop behavior stays
  covered by A61–A68 and the applicable stage and task regression checks.
- **A71 — retired 2026-11-14:** A versioned run brief is outside the setup design.

- **A72 (shipped 2026-11-15)** (R110–R111) — Create a delivery template with Design, Implement, Review,
  Fix and Verify using stage names and instructions, including a workspace-relative design file
  referenced by Design and Implement. Mark Review and Verify as required for completion.
  Complete authoring and launch without seeing internal IDs or configuring bindings. On the
  first run, check that the current stage receives its instructions and prior result context.
  Separately, when Implement must have a machine-checked input, select a declared Design output
  as its required source and refuse a route to Implement if the value is absent. Rename a stage
  and verify that its identity and bindings survive. Reopen and save an existing template with
  custom aliases, dedicated coordination or a Think Tank and preserve its configuration. A Chucky
  proposal still presents its exact configuration for confirmation. On desktop and phone, inspect
  a missing resource or a refused action and see a named or human-readable fallback. *Verify:*
  browser journeys, serialized configuration, and existing assignment, admission and gate tests.

- **A73 — retired 2026-11-14:** A74 covers the retained Setup → Review journey.
- **A74 (shipped 2026-11-15)** (R113) — Start the saved template with a goal and valid defaults through
  Setup → Review → Start. See the effective run name without editing it and confirm a custom name
  is retained when set. With matching runtimes, Setup summarizes them together and Review shows
  the effective checkout and selections. Preserve setup after a refused launch or a shared-checkout
  conflict. Confirm an exact Chucky run proposal with the existing explicit action. Start from
  the phone's project page using its existing single form. *Verify:* browser launch journeys and
  equivalent start requests and snapshots for the same choices.

- **A75 (R114)** — Change a new template name and stage instructions, then open Tasks.
  Cancel the leave prompt and check both values. Repeat on an existing template via
  **All templates** and browser Back. Saving clears the leave prompt.

## 6. Deviations & open decisions

- **Pipeline execution scope:** Stage-to-stage hard gates beyond existing required input
  bindings would need a concrete case those bindings cannot cover. Mechanically checking evidence
  freshness or reviewer independence would address a separate assurance requirement. Versioning a
  live run's goal, changing the recovery allowance, running host-owned checks or expanding checkout
  scope would each change execution behavior and need their own justification and design.

- **Goal-led runs shipped (2026-10-30):** R97–R103 are implemented as TS-09 §5 records. Evidence:
  `internal/pipeline/goal_led_test.go` (A61 fixture half, A62, A63 question/recovery, A66,
  A68 approval gate and automatic replacement), `internal/state/pipeline_decisions_test.go` (A62
  evidence refusals), visit migration tests (A68), `TestPromptToWaitingAssigneeIsDeliveredByContinuation`
  and `TestWakingMailUsesWaitingAssignmentContinuation` (A64 text/retry/restart/cancel),
  `TestStalledOwnerIsContinuedThenPaused`, `TestRestartInterruptedStageRecoversAutomatically` (A65),
  RunBrowser/RunScreen/Composer tests. A Think Tank stage's synthesis goes to a decision-only owner
  visit (`TestFinalRoomSynthesisWaitsForTheOwnersDecision`); only the selected destination's
  inputs/room context are validated (`TestDecisionValidatesOnlyTheSelectedDestination`). **Owed:** A61's run-start-to-notification browser journey, A64's
  attachment variant and live desktop/phone composer check, A67's invocation-reason capture, and
  A68's packaged Claude/Codex replacement probe.
- **Goal-led pipeline redesign confirmed (2026-10-30):** R97–R103/A61–A68 are planned.
  The operator confirmed the usual-plan direction with explicit must-run checks and explicitly
  accepted useful orchestrator LLM judgment alongside ordinary advancement, error handling and
  anything Chuck can assert programmatically. Polling and redundant coordination are excluded,
  rather than useful judgment calls. TS-09.R66–R72 propose reuse of task results, ordinary admission
  and a chronological visit cursor. Shipped R61–R78 and their technical contracts still govern
  until replacement ships.
  Confirmed: automatic visibly fresh same-runtime owner replacement; recovery exhaustion pauses
  so the user can repair/resume; new runs of existing templates receive the new behavior without
  a compatibility engine or adoption flow; next-step judgment travels with the existing result.
  The default three-round allowance and programmatic accounting are in TS-09.R70. Required-check
  evidence is accepted task/room history whose semantic applicability the owner judges.
  This expands the blocked-stage conversation idea. WAIT-PROMPT-1/2 are included in the planned
  work but remain open until repaired; its untraced phone-refresh finding WAIT-PROMPT-3 stays out
  of scope. No permission-policy redesign, automatic workspace deletion or general graph editor.

- **Pipeline workspaces shipped (2026-10-29):** R91–R96 shipped. A new worktree is prepared at
  the first agent launch rather than inside the Start request, so a Git failure after Start
  appears on the retained run's workspace and stage attention (R91's retained-run path). Retained
  workspace list/removal is available in the desktop UI and HTTP only; no operator CLI command
  exists for it yet. A57–A60 are verified by the integration tests in TS-12 §6 and
  `ui/scripts/pipeline-workspace-journey.mjs` (desktop 1024/1440, phone 390); the packaged
  Claude/Codex cwd probe remains an owed credentialed gate.
- **Pipeline workspace design (2026-10-29):** R91–R96/A57–A60 were planned. Confirmed: optional
  per-run checkout under the original project, initial run-group placement with manual moves,
  refusal of existing targets outside the checkout, and an end-of-run removal offer. The proposed
  lifecycle/API contract in TS-09.R61–R65 and TS-12.R12–R17 was approved on 2026-10-29,
  including retained workspace management after run deletion and explicit-removal resume behavior.
  These requirements specialize the shipped shared-workspace and guidance-only group boundaries
  below; existing runs are not migrated by this draft.

- **Group action replacement (shipped 2026-10-10):** FS-02.R75–R76 and TS-03.R57–R58 replace R58's
  Release group action with current-project Stop/Archive. Stage groups remain ordinary editable
  labels; these actions retain existing per-agent owner/lifecycle behavior and do not acquire a
  new run-wide Stop meaning merely because members share a label.

- **Quota recovery (implemented 2026-10-11):** FS-01.R40–R45 covers every quota-interrupted
  pipeline chat, including its standing owner, stage coordinator, delegate and room-backed stage
  participants. It authorizes only same-work continuation when a verified future reset is available,
  not generic blocked-result Continue, Retry with a fresh agent, manufactured output or bypass of an
  explicit Pause/Stop. Other recovery and outcome rules remain authoritative. Owner preservation
  and admission are in `internal/server/quota.go`, `internal/server/task_dispatcher.go`,
  `internal/state/quota_owners.go`, and `internal/state/quota_admission.go`; tests include
  `internal/server/quota_dispatch_test.go` and `internal/state/quota_controls_test.go`. Current
  provider reset timestamps remain unknown; FS-01.A28 is still owed.

**Think Tank stage recovery, 2026-10-08.** R81–R86 now retain Stop cleanup through claimed setup
and room-turn settlement, attribute room-turn tasks as stage descendants, reject downstream room
context overflow before producer acceptance, and persist the synthesis source and automatic
acceptance budget across restart. A49's broader restart/race matrix remains planned beyond the
focused state/manager/server tests. No desktop inline start form exists
(starts use the modal), so A51 exercised the modal start and the run-page attention warning. The
bounded packaged Claude/Codex room/judge probe for A50 is owed.

**Shared standing instructions, shipped 2026-10-09.** R87–R89/A53–A55 shipped. The operator
explicitly chose Claude system/Codex developer instructions over ordinary conversation messages
or repetition in stage assignments. TS-09 and TS-11 define delivery and freezing. No new run-page
setup panel, live instruction editing, prompt templating/interpolation, automatic worker/room
inheritance or naming/grouping enforcement is included. A54/A55 evidence is fake-provider
delivery (session/new and session/load capture, frozen session prompt) plus the existing
provider-adapter tests; the bounded packaged Claude/Codex adoption probe is owed, and runtime
switch, failed-load refusal and run-deletion cases rely on the shared frozen-prompt path rather
than dedicated tests for this block.

**Confirmed run-page direction, 2026-09-23.** R79 removed the setup and latest-value panels
from the human run page on 2026-09-23. The frozen template, assignments, input values, and
current named-value projection remain durable and available through the existing API; run and agent
behavior, retention, and lifecycle are unchanged. A46 stays planned until its real-browser J14 pass
in Core and Sky & Grove.

**Persistent-orchestrator replacement, 2026-09-11.** The operator approved the feature direction,
discarding old pipelines without migration, cancelling all delegated work on Stop, and existing
project boundaries. R61–R77 and A35–A44 define the replacement; TS-09 and TS-10 define its technical
design. Unmarked requirements still describe shipped behavior until implementation.

On shipping, new requirements supersede conflicting portions of R1–R3/R31/R59 (setup), R5–R10
(assignment, result, routing), R12–R14/R20/R47–R48/R53/R55 (recovery and completion), R16/R38–R40/R58
(association and presentation), R17/R24/R27 (validation and builder schema), and corresponding old
acceptance items. Existing role permissions, normal context authority, opaque bounded text outputs,
proposal confirmations, browser/CLI access, notifications, and project isolation rules remain.
TS-09.R46 records the required removal of obsolete code and knowledge rather than a parallel mode.

**Confirmed 2026-09-12:** persistent identity/conversation with ordinary stop/resume and durable
assignment re-delivery; dedicated stage coordination is subordinate to the standing stage owner;
transient cleanup failures reconcile automatically. R75–R77 supersede the initial draft's dedicated
stage-assignee interpretation and manual-first cleanup. No product or runtime-lifetime decision
remains open for this change. Requirements remain planned until implementation and verification.

The shipped first version deliberately keeps these product boundaries:

- Stages are generic named/instructed units configured with Chuck roles; Work,
  Review, Validate, and Fix are template examples rather than hard-coded stage types. Templates are
  model-neutral; every run supplies and snapshots its per-stage backend/model assignments.
- A run may change values and runtime assignments, not pipeline structure or stage semantics. Before
  launch, the user may edit the run name, project, goal, declared input values, and each stage's
  backend/model; changing stage roles, instructions, bindings, transitions, gates, or loop limits
  requires editing the reusable template.
- V1 runs one stage at a time with outcome-based skips/routes and bounded backward loops; it has no
  parallel fan-out/join or arbitrary condition language.
- Agents report only `success`, `failure`, or `blocked`. Templates make success/failure transitions
  automatic or approval-required; blocked always pauses for human input.
- Continuing after blocked reuses the stage agent under a new attempt; crash recovery, explicit
  Retry, and later loop visits use a fresh agent and preserve the earlier attempt.
- Run summaries/results remain until explicit deletion, while deletion leaves the underlying stage
  agents and transcripts intact.
- Concurrent runs in one project are allowed with a visible shared-workspace warning; pipelines do
  not claim filesystem isolation.
- Arguments and stage artifacts are named opaque text only. Templates declare input/output bindings;
  there is no typed path, file copying, or content verification.
- The Pipelines destination supports manual editing and a provider/model-selected Chucky
  builder. Chucky submits a validated model-neutral draft and may request Save or Start, but
  each exact action requires a separate one-time human confirmation. This is a guided-flow guard,
  not a change to Chuck's same-user local-API trust boundary.
- The §4.3 split reorganizes the pipeline surface only. It changes no template, routing,
  approval, loop-bound, recovery, or run-state behavior, adds no agent-facing tool or payload, and
  adds no attention reason. Delegated agents are followed one hop from a stage agent and are shown
  for supervision, not treated as pipeline participants: they cannot report a stage result, do not
  gate a transition, and are not stopped when the run advances or ends. A stage still runs exactly
  one agent of its own at a time (R5, R9); genuine parallel stage execution remains out of scope.
- The split adds no per-surface item to FS-12, which carries no Pipelines entry today. FS-12's
  shared page-frame, route-heading, dialog, and repeated-surface rules govern the new pages as they
  govern the existing ones; R44–R45 define the Pipelines-specific hierarchy, disclosure, continuity,
  and reduced-motion behavior those shared rules do not.
- Runs start through the Pipelines page or local CLI/API, including Chucky invoking that surface
  after a user request; there is no start-run MCP tool or child pipeline in v1.
- Only needs-attention and completed pipeline notifications join the existing notification/mute
  surface.
- **Confirmed unattended-run boundary.** R53–R56 remove the four ways a run made a person do the
  control plane's work: an agent told to stop after a retryable refusal, a run that waits in
  silence, a pause that does not say what its two actions do, and a declared output that reaches no
  screen. They add no work-unit, checkpoint, or resumable-task concept, no partial-success carry
  across a Retry, no workspace isolation for a stage or its delegates, and no change to how a run's
  outcome is decided — those remain as §6 already records them. R54 covers only a wait Chuck is
  itself holding; detecting a stage agent that has gone quiet for any other reason stays an open
  product decision. How long a stopped stage agent stays unaddressable was settled by R74: its
  pipeline history never excludes it.

- **Confirmed stage-permission boundary.** R52 states the FS-03.R40 carve-out in pipeline terms and
  adds nothing else: no per-template, per-run, or per-stage autonomy setting, no change to what a
  stage agent's role policy means for workspace tools, and no agent-facing tool or payload change.

- **Confirmed run-grouping boundary.** R58 writes one ordinary group label at stage-agent
  creation and adds nothing else: no pipeline-owned group concept, no group kind or badge on the
  section, no automatic regrouping when a run advances or ends, no cleanup of the label when a run
  is deleted, and no dashboard section derived from the run/stage join. Grouping is per stage rather
  than per run, so a run of four stages shows four sections; a single section per run, and a section
  that reads a run's live state, remain open product decisions. Two runs that share both a display
  name and a stage title deliberately share one section, exactly as two hand-labelled groups of the
  same name do.

- **Confirmed proposal-decline boundary.** R49–R51 add a two-step decline (Reject, then Delete on
  the declined entry), a collapsed-by-default proposal summary, and nothing else. A decline is a
  human surface action only: it never reaches the proposing agent, never blocks content from being
  proposed again, and adds no per-content refusal list, no decline reason, no confirmation dialog,
  no separate retention bound for declined records, and no agent-facing tool or payload change.

**Mail extension requested later on 2026-09-12:** R78/A45 and FS-06.R30–R36/A20–A25 replace
the separate coordinator-notice design with deferred mailbox delivery. The previously confirmed
pipeline direction remains. Mail scope and retention are confirmed in FS-06 §6, including best-effort
FYIs and owner-supplied replacement context. TS-01.R31–R33, TS-02.R34 and TS-04.R53 complete
the technical delivery contract; the expanded change is ready to implement.

## 7. Traceability

- Goal-led unattended execution: R97–R103 and TS-09.R66–R72 shipped 2026-10-30; evidence and the
  owed A61/A64/A67/A68 gates are in §6.

- Shared orchestrator instructions: TS-09.R57–R60 and TS-11.R20; existing provider delivery is
  TS-04.R69 and the Codex developer-instruction merge. Evidence:
  `internal/server/pipeline_orchestrator_instructions_test.go`, pipeline template/proposal tests,
  the template editor test and `ui/scripts/orchestrator-instructions-render.mjs`.
- Existing agent identity, launch, stop, crash, and backend/model rules: FS-01.
- Existing card/group and notification presentation: FS-02.
- Role/project/backend configuration timing: FS-04 and FS-09.
- Existing agent-to-agent messaging and token-bound identity: FS-06.
- Shared project-directory boundary: FS-00 and FS-11.
- Native pipeline state machine, persistence, tools, API, and restart contracts: TS-09.
- Split surface: TS-02 (targeted task-read index), TS-09 (attempt-window delegated-agent
  projection), TS-03 (run-list pagination and run-detail response), and TS-08.R7/R8 (presentation
  hooks for the new pipeline surfaces); R44–R45 are exercised through J14 and deterministic visual
  fixtures.
- Proposal review, decline, and delete (R49–R51, R57; A27–A28): TS-02.R29 owns the
  record's states, its conditional claims, and retention; TS-03.R36 owns the two routes, the
  two-collection list, and the typed refusals; TS-09.R32 owns the control-plane boundary and what
  the approval paths keep.
- Primary regression anchors: `internal/pipeline/{templates,manager}_test.go`,
  `internal/state/pipelines_test.go`, `internal/messaging/pipeline_tools_test.go`,
  `internal/server/pipeline_handlers_test.go`, and `ui/src/api/{pipelines,sse}.test.ts`.
- Archive containment: `internal/pipeline/manager_test.go`
  `TestStartRejectsProjectArchiveClaimBeforeDurableMutation`; `internal/server/archive_gate_test.go`.
