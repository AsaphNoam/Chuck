# FS-01 — Agent Lifecycle

**Status:** Partial
**Code:** `internal/server/{launch,resume,switch,sessions,groups}.go`, `internal/runtime/`, `internal/index/`, `internal/cli/launch.go` · **Journeys:** J3, J7, J11
**Absorbed:** exact source mapping in the [phase archive manifest](../../archive/phases/README.md)

Covers the full life of an agent: launch, prompt-turn control (stop, cancel), rename, clone, resume,
switch runtime, and crash/restart behavior — all pinned to a single stable `agent_id` (FS-00.R4).
Config-composition *mechanics* (env layering, hook registration, frozen snapshots) belong to the
TS-series; this spec states only the user/API-observable effects.

## 1. Purpose

A user launches agents two ways (modal and CLI) and must get an identical result; then supervises the
running agent (stop it, cancel its current turn, rename it, clone it), brings an inactive one back
(resume), or re-parameterizes a live one without losing its history (switch runtime). Across every one
of these, the agent's identity is stable and its composed config is predictable. When the dashboard or
an agent process crashes, the system converges to an honest state rather than leaking ghost cards or
orphaned processes.

## 2. Behavior

### Launch

- **R1** — An agent launches from either the **New Agent modal** (fields: name, role, project,
  backend, model, interface) or the **CLI** `chuck <role>@<project> [flags]`. Both go through
  `POST /api/sessions` and produce an **identical** running agent — a dashboard card plus an openable
  chat/terminal. The modal auto-suggests a name; the CLI form auto-suggests when `--name` is omitted.
- **R2** — The CLI positional splits on the **last** `@`; both `role` and `project` are required, else
  a usage error. Flags: `--backend`, `--model`, `--interface`, `--name`, `--group` (each requires a
  value), `--new` (force a fresh launch), and `--resume <id>` (see R11). A value flag given with no
  operand (e.g. `impl@proj --resume`) is a fast error, never a silent fresh launch.
- **R3** — At launch the server composes the effective config from role + project + backend/model:
  the working directory is `project.cwd`; the system prompt is `project.context_prompt` then
  `role.system_prompt` (blank parts skipped); the model and per-backend/per-model environment come
  from `backends.json`. **Config edits after launch do not affect a live agent** — it keeps its
  composed config, which is frozen into the session snapshot. Ordinary resume and switch preserve
  it; only the explicit federation refresh in R12 re-resolves that source-owned portion.
- **R4** — When no name is supplied, the server assigns the first unused name from a curated wordlist
  (Atlas, Nova, Echo, …), appending a numeric suffix once the list is exhausted. A supplied display
  name is trimmed, must contain non-whitespace text, must not contain NUL, and is limited to 256
  Unicode characters. The same display-name contract applies to rename and identity updates.
- **R5** — Optional launch parameters default: `backend` → the backend marked default (else `claude`,
  else any); `model` → that backend's `default_model`; `interface` → `chat`.
- **R30** — Launch accepts an optional **effort** alongside backend and model, from the
  New Agent modal, the `POST /api/sessions` body, and the CLI flag `--effort` (which requires a
  value like the other launch flags in R2). Its allowed values, resolution order, and rejection
  rules belong to the selected model's declared capability (FS-09.R35/R41/R42). The resolved effort
  joins backend and model as part of the agent's runtime identity: it is reported on the session
  response and agent record, shown beside backend and model on the chat and archive headers,
  restored by resume (R11), carried by clone (R9), and changeable on a running agent through switch
  runtime (R13) under the same native-resume versus primer rules a model swap follows. Switch runtime
  keeps accepting effort unchanged; FS-03.R47 adds a second, cheaper way to change it on
  a running chat agent that does not restart the process.
- **R35** — Launch accepts an optional **fast mode** alongside backend,
  model, and effort, from the New Agent modal, the `POST /api/sessions` body, and the CLI flag
  `--fast` (a boolean flag taking no operand, unlike `--effort`). Whether it is offered at all, how
  it resolves, and what happens when the live session cannot honor it belong to the selected model's
  declared capability (FS-09.R50/R54/R55). The **applied** fast mode joins backend, model, and
  effort as part of the agent's runtime identity: it is reported on the session response and agent
  record, shown on the chat and archive headers, restored by resume (R11), and carried by clone
  (R9). It is the one part of that identity **not** changed through switch runtime (R13): fast mode
  changes on a running agent through the chat-header toggle (FS-03.R45) instead, because the
  providers accept it as an ordinary session setting while switch runtime stops and restarts the
  CLI. A launch that requests fast mode for a terminal agent is rejected, because no Claude
  terminal fast-mode mechanism exists (FS-09.R52).

- **R31.** A **stopped** agent is an inactive, non-archived agent whose project is
  active: it remains visible on that project dashboard, retains its final live-status outcome, and
  can Resume under R10. Stopping never hides an agent from dashboard supervision. Individual agent
  archival removes only that agent; project archival archives every agent in the project (FS-05.R32–
  R36). R10 applies only to a non-archived inactive agent: an individually archived agent must be
  restored before Resume, and an agent whose project is archived cannot restore or resume until that
  project is reactivated.

- **R37 (shipped 2026-09-26) — Compact New Agent setup.** The modal in R1 leads with role and project;
  fixed projects are displayed except on the project dashboard (FS-02.R43). A compact
  runtime summary shows the selected backend/model, effort when set, fast mode when enabled, and
  interface. One directly reachable **Options** disclosure contains the suggested editable name
  and the backend/model/effort/fast/interface controls. Default launches require no disclosure
  interaction. Labels use configured display names, adding ids only to disambiguate equal names;
  selection and submission still use the original ids. Existing defaults, name suggestions,
  capability gates, model/effort reset rules, source warnings, and launch payload semantics remain
  unchanged. Opening or closing Options changes no value, and a rejected launch retains entered
  values; errors associated with a hidden control reveal it. Source-health and runtime-compatibility
  warnings remain visible outside the disclosure. This refines R1's presentation, not the launch,
  native-configuration inheritance, or CLI contract.

- **R46 — Launch without a specialized persona.** An operator can select **Default**
  in ordinary desktop and phone New Agent setup and onboarding to launch an agent with an empty
  persona prompt. The agent still receives project context, the shared Chuck operating context
  and operating-knowledge delivery under FS-18.R15, and native provider guidance under FS-18.R17;
  empty persona text does not imply an empty effective prompt. Specialized and custom roles stay
  selectable. Default selection follows FS-04.R54–R55; an
  explicit role selection takes precedence. The resulting agent is an ordinary agent under the
  existing identity, permissions, history, stop, resume, clone and switch contracts. This feature
  does not change the roles of existing agents or explicit task, pipeline or Think Tank assignments.
  It supersedes R37's default-role behavior only as specified by FS-04.R54.

- **R47 — No persona is the ordinary creation experience.** Superseding R37/R46 only
  for persona presentation, desktop global/project launch, phone launch and onboarding show
  **No persona** for the underlying empty default choice; they never offer a visible **Default**
  persona. Persona selection belongs to a directly reachable **Advanced** disclosure alongside
  the existing optional name/runtime controls. Default launch needs no disclosure interaction.
  The compact launch summary shows No persona or the selected persona name so a saved custom
  default remains visible while Advanced is closed. Choosing No persona contributes no persona
  prompt and never conceals custom persona text. Opening/closing Advanced preserves all choices;
  launch errors retain the draft and reveal any affected hidden control. This changes creation
  composition, not runtime defaults or explicit saved automation assignments.
  No persona stays Chuck aware. Creation contains no Chuck-awareness checkbox or per-agent
  override; a named persona uses its saved awareness choice under FS-04.R56/FS-18.R20.

- **R65 — Runtime and persona are chosen in the open on desktop.** Superseding R37/R47
  only for where the desktop New Agent modal places these choices, the modal shows them without
  opening Advanced and has no separate runtime summary. **Runs with** is one panel: the configured
  backends as a toggle, then one row per model of the chosen backend in catalog order. The chosen
  model's row carries its own effort toggle, in the model's declared order, and a **Fast mode**
  switch when FS-09.R61 offers them; no other row does. A model that declares no efforts says
  **No effort setting**. One that declares efforts without a default offers **Model default** first.
  Turning on Fast mode states its higher provider usage. **Persona** is a toggle of every available
  persona, labelled as in R47. Any choice takes one activation, and arrow keys move within each
  group. In the backend, effort and persona toggles the highlight glides to the new choice; reduced
  motion places it directly. Labels are the configured display names under R37. Long names and lists
  wrap inside the modal, and a choice that wraps onto its own row is not stretched across it. A selected backend, model, effort or persona that is no longer offered stays visible and
  selected as **unavailable** until the person picks another, even when the model no longer
  declares any effort; a Fast mode turned on earlier behaves the same until it is turned off. An
  unavailable choice blocks launching or applying and says why. Reopening a saved draft for
  editing shows its unavailable choices the same way. While the modal is open, a catalog
  update, including a changed default, never changes a selection. While backends load the panel
  says so; a failed load or refresh says so and offers Retry, keeping any loaded choices.
  Project dashboard launches follow FS-02.R43 for name, group, project and interface.
  Elsewhere Advanced keeps name, group and interface, and names **Terminal** on its closed heading when that
  is the chosen interface. Defaults, reset rules, connected configuration (FS-08.R39), warnings
  and submitted values are unchanged. Every use of the shared modal gets this layout, including
  room participants and judges, annotation and follow-up launches. Onboarding keeps R47's
  composition and the phone form keeps FS-20.R61.

### Stop, cancel, rename, clone

- **R6** — **Stop** (`POST /api/sessions/{id}/stop`) terminates the agent's process group, deletes the
  running row, and sets its status to `done` (the status row is kept so the archive/UI can show a
  final state). Stop is **idempotent**: stopping an already-stopped agent whose identity still exists
  returns success, not an error.
  The desktop chat header (FS-03.R62) confirms a specific execution. Its open menu follows live
  agent state and explains when Stop is unavailable. A confirmation whose execution has ended
  cannot be submitted. The server also checks the confirmed generation under the lifecycle
  claim, rejecting a stale request or one made during a lifecycle transition before any Stop
  effect, including interruption of an Edit.
- **R7** — **Cancel turn** (`POST /api/sessions/{id}/cancel`) interrupts the agent's in-flight turn.
  The already-streamed events stay persisted. Cancelling an idle agent is a no-op that reports
  `cancelled:false` rather than an error. If the peer ignores cooperative cancellation and the
  fallback interrupt ends its process, the resulting dead/error state identifies Cancel as the
  cause rather than presenting a generic process exit (FS-03.R9).
- **R8** — **Rename** (`POST /api/sessions/{id}/rename`) changes the display name
  only; the `agent_id` and all other identity fields are unchanged. Invalid names are rejected under
  R4. The UI drives rename through the core application dialog described by R32.
- **R9** — **Clone** launches a **new** agent (new `agent_id`) carrying the source agent's role,
  project, backend, model, interface, and group. Clone launches **immediately, with no confirmation
  dialog**; the source agent is untouched. Superseded by R36: Clone is now a conversation fork, and
  the settings-only meaning no longer ships.
- **R36** — **Clone** is a conversation fork, not a settings duplicate. It creates a
  new Chuck agent with a new `agent_id`, the source agent's role, project, backend, model,
  interface, effort, fast mode and group, and a provider-native conversation fork at the source's
  latest completed turn. The new agent receives the provider context and a durable copy of the
  source's visible transcript through that boundary plus a fork marker linking back to the source;
  later source events never enter the clone. The source is untouched and the clone launches
  immediately without a confirmation dialog. Clone is available only for a chat runtime that
  advertises native session fork and has a native session to fork; Chuck never silently falls
  back to the superseded settings-only meaning. A runtime that never reported fork support (for
  example, one that stopped before its first handshake completed) is unknown, not refused: Clone,
  Fork from here and Edit stay unavailable with a reason saying support was never reported and
  that resuming the agent lets Chuck check, distinct from the reason for a runtime that reported it
  cannot fork. While the source has an active turn or unresolved
  permission, Clone is unavailable with an explanation that cloning requires a completed
  conversation point. A stopped, non-archived source remains cloneable from its last native
  session. Background commands remain owned by the source and do not continue in the clone; any
  copied running task row is closed at the fork boundary as not carried. A failed fork creates no
  new agent, transcript, running process, or messaging identity.
- **R39 (shipped 2026-10-09)** — A clone is named after its source: the source's display name
  followed by ` Copy` (a clone of "Atlas" is "Atlas Copy"; cloning that gives "Atlas Copy Copy").
  The source name is shortened when needed so the result stays within R4's 256-character limit.
  A source with no display name falls back to R4's curated suggestion.
- **R38 (shipped 2026-09-26)** — A successful Clone action in the dashboard opens the newly created agent's
  conversation immediately, so the person lands on the copied transcript and fork marker instead
  of remaining on the source card. The client routes only after the fork response returns the new
  `agent_id`; a refused or failed clone leaves the person on the source surface and exposes the
  existing actionable error.
- **R58 (implemented 2026-11-12; packaged live receipts owed)** — **Edit a sent message or fork from a reply.** In a desktop chat
  conversation, each message the person sent offers **Edit**, and the last reply of each completed
  turn offers **Fork from here**. Both create a new agent exactly as R36's Clone does (same
  configured identity, R39's name, a fork marker linking back, R38's navigation, source agent and
  transcript untouched) and differ only in where the copied conversation ends. **Fork from here**
  ends after the chosen turn and opens with an empty composer. **Edit** ends after the turn before
  the chosen message and opens with that message's text in the composer, unsent; its attachments
  are not carried. The provider context and the copied visible transcript end at the same turn.
  Each action first shows one short confirmation stating that a new agent is created and that
  files changed since that point are not restored. The action is unavailable, with its reason,
  when R36 would refuse Clone (active turn, unresolved permission, terminal or non-forking runtime,
  no native session), for **Edit** on the conversation's first message, for **Edit** on a message
  sent while the agent was working (it joined that turn; only the message that began a turn is
  editable), and for a message whose provider fork point Chuck does not hold: one sent before this
  shipped, one belonging to an earlier provider session replaced by switch runtime, or a turn
  copied into this agent by Clone, Edit or Fork from here (fork from the source agent instead). A fork the provider rejects creates no
  agent, transcript, process or messaging identity and reports the rejection. Nothing rewrites or
  truncates the source conversation, no file is rewound, and phone and terminal surfaces do not
  offer these actions. *R60–R61 replaced message-action placement and Edit behavior; see §6.*

- **R60 (implemented 2026-11-20) — Message actions at the top right on hover.** On the agent page and in
  the dashboard chat pane, hovering a user or assistant text message reveals a compact action
  row at its top right. Every message offers **Copy** (R62) and **Fork from here**.
  The last sent message additionally offers **Edit**. The message's time leads the row (FS-03.R147).
  The controls use small, muted, borderless icons with transparent resting backgrounds.
  Accessible names and tooltips identify each action; hover and keyboard focus provide quiet,
  legible feedback. The message text keeps visual priority.
  Keyboard focus reveals the same controls, which stay visible while focus or the pointer is
  within the message or its actions. The controls occupy a stable position without covering
  message content or shifting the transcript. Edit follows R61. Fork creates R58's new agent
  after the completed turn containing the selected message, with provider context and visible
  history ending at that same turn. Until the turn is complete, Fork explains its unavailable state.
  When unavailable, the action shows its reason through pointer and keyboard interaction
  without opening confirmation. Right-click still offers the same actions and availability.
  Fork opens R58's existing confirmation. Dismissing an action returns focus to its opener when
  that opener is still present.

- **R61 (implemented 2026-11-20; packaged live receipts owed) — Edit the last sent message in the current conversation.**
  Replaces R58's Edit behavior when implemented. Edit is offered only on the last sent message;
  Fork remains available on that message through R60. Edit opens that last message for
  editing within the current conversation, retaining its agent identity and current chat route.
  "Last sent message" means the most recent root message sent by the person, including after
  the agent has replied. The message must have begun the latest conversation turn. While that
  turn is active, an input or permission is pending, background work remains active, a quota
  continuation is pending, or a task or room still owns the agent's execution, Edit explains
  what must settle first. Messages injected into a running turn explain why that turn's
  starting message is required. A stopped chat can prepare an edit from its retained session.
  Unsupported or unprovable provider context, unavailable attachment bytes, and a stale message
  selection refuse visibly before changing the conversation. The first sent message is editable
  using the conversation's original starting context.

  Edit uses an inline text editor with **Save and regenerate** and **Cancel**, preserving the
  ordinary composer's existing draft. Opening Edit reveals the field, explanation and actions
  together when they fit in the transcript viewport. Existing attachments remain attached and visible in the
  editor. An inline explanation states that saving replaces the last sent message and its
  reply, and that tool actions and file changes already made remain in effect. Saving retains
  the preceding conversation, replaces the selected message and its turn in the active
  conversation, and generates a new reply. The superseded version remains in Chuck's retained
  local transcript for recovery for the conversation's existing lifetime. Normal chat,
  search and subsequent provider context use the active version. Cancellation before submission
  preserves the conversation. New input arriving before submission makes the selection stale.

  Acceptance is shown promptly as editing in progress. Before the replacement commits, failure
  restores the original active conversation and keeps the edited text recoverable, including
  after a reload: the conversation offers the edit back with **Edit again** (when the message
  is still editable) and **Discard** until the person saves it again or discards it. After the
  replacement commits, Stop retains the revised conversation and stops its response. A quota
  hold follows the normal recovery rules for the revised turn. A delivery whose outcome is
  unknown explains that uncertainty and requires explicit recovery before another submission.
  Repeating a submission or reconnecting cannot create a second replacement or a duplicate turn.

- **R62 (implemented 2026-11-20) — Copy a message from its hover actions.** Copy writes the selected message's
  full text to the clipboard, including Markdown source when present. On success the icon
  briefly shows a copied state, also announced accessibly. Clipboard failure reports an
  actionable error. Copy remains available independently of Edit or Fork availability.

- **R63 (implemented 2026-12-09; packaged live receipts owed) — Edit rewinds the current provider conversation in place.** Changes how
  R61 replaces a later message; R61's affordance, editor, wording, preconditions and recovery
  offers are unchanged. Instead of preparing a replacement copy of the conversation, Edit asks
  the provider to rewind the agent's existing conversation to just before the selected message,
  then sends the revised message as the next turn of that same conversation. The provider
  conversation keeps its identity, so the revised turn reuses the provider's cached context
  rather than reprocessing the whole conversation.
  Edit on a later message is available only when the runtime reports in-place rewind support
  and Chuck holds the provider's rewind point for the selected message. Otherwise Edit explains
  the reason: the runtime cannot rewind (update the adapter), the provider marked no rewind
  point for this message (for example, one sent before Chuck recorded rewind points), or the
  provider cannot rewind past a context compaction or a cleared context. In each case **Fork
  from here** on the preceding reply remains available under R60 when its own conditions hold.
  The first sent message keeps R61's original-starting-context path.
  The edit commits when the provider confirms the rewind. A rewind the provider refuses or
  rejects changes nothing and keeps the edited text recoverable with R61's **Edit again** and
  **Discard**. If Chuck loses the provider's answer, for example because the runtime exits,
  the conversation shows that editing is in progress. Chuck then reads the conversation back
  from the provider when the agent next runs, before accepting input or Clone, Fork, Edit or
  switch runtime. A rewind that took effect continues as a committed edit under R61's recovery
  rules. Otherwise the original conversation is intact and Chuck offers **Edit again**. If the
  provider cannot load the conversation or its history matches neither outcome, the
  conversation explains this. Resume retries the read-back, and Archive and Delete remain
  available. Tool actions and file changes are not rewound, as R61 already states.

- **R64 (implemented 2026-12-09; packaged live receipts owed) — Fork from here works with any runtime that reports conversation points.**
  Changes when R60's **Fork from here** is available, not what it creates. Fork from here on
  any completed turn is available when the runtime reports native fork support and Chuck holds
  the provider's conversation point for the turn that followed it. Fork from here on the latest
  completed turn needs only R36's Clone conditions. This no longer depends on Chuck having
  verified that adapter's version, but the turn's final reply must carry a provider message
  identity so Chuck can prove where the fork ends. A turn recorded before conversation points shipped keeps its
  existing fork route where Chuck holds one. Otherwise Fork explains that the point was not
  recorded and that cloning the latest turn remains possible. The new agent, its copied history,
  the confirmation and the navigation are unchanged.

### Resume

- **R10** — **Resume from archive** (`POST /api/sessions/{id}/resume`) restores an inactive agent's
  full history and config and re-attaches a runtime, reusing the same `agent_id`. Resume rebuilds the
  launch from the **frozen session snapshot** (cwd, system prompt, last session id, and the frozen
  `skip_permissions`/`add_dirs`), so a config edit made after the original launch cannot change a
  resumed agent's permission policy or accessible directories. The live identity row supplies
  backend/model/interface (kept current by switch-runtime), so a previously switched agent resumes
  under its current runtime, not a stale one.
  Native-load rejection fails Resume/wake visibly without replacing the conversation with a fresh
  session. A successful load without an echoed ID keeps the requested ID. Backend/model overrides
  that differ from the current identity are rejected before starting; Resume then Switch is the
  supported identity-change path. A genuinely fresh native context starts with unknown usage.
- **R11** — **Resume from the CLI**: `chuck <role>@<project> --resume <id>` resumes that
  `agent_id` directly. The bare form (`chuck <role>@<project>`) resumes when exactly one inactive
  session matches that `role@project`; multiple matches list the candidates and require `--resume` or
  `--new`; no match falls through to a fresh launch. Automatic selection requires a complete
  archive lookup using bounded pagination (at most ten pages of 200 sessions, within ten seconds).
  Lookup failure or exhaustion of the lookup bound
  stops without launching or resuming and asks for explicit `--resume <id>` or `--new`.
- **R12** — Resume optionally re-resolves a bound configuration source with the latest native setup
  (`config_refresh:true`); absent/false reproduces the frozen federation object (see FS-08).
- **R33** — **Wake on message.** Sending a prompt to a stopped chat agent that passes
  the **wake gates** transparently performs the same restore as R10 — same frozen snapshot, same
  live identity row, no `config_refresh` — and then delivers the prompt in the woken session,
  instead of returning the non-running error. The wake gates are exactly R10's shipped resume gates
  — the agent is not archived, its project is not archived (a missing project definition does not
  block, matching FS-05.R34), a persisted session snapshot exists, and the interface is chat. An
  agent's pipeline history is not a wake gate (FS-14.R74).
  Explicit Stop (R6) therefore acts as a lightweight sleep for a chat conversation: any later
  message revives it, and Stop remains the way a person reclaims an idle agent's process memory. A
  failed wake surfaces the applicable typed resume error (R25), leaves the agent stopped, and tears
  down only the wake's own registration artifacts exactly as a failed explicit resume does. Agents
  the wake gates exclude keep their existing rejection behavior unchanged. A gate that cannot be
  **evaluated** — the candidacy lookup fails, or the project definition is unreadable — is not a
  decision that the agent is unwakeable: it surfaces the same typed failure an explicit resume
  returns, rather than the ordinary not-running rejection, and it fails the messaging directory read
  rather than silently omitting the agent.

### Switch runtime

- **R13** — **Switch runtime** (`POST /api/sessions/{id}/switch-runtime`) changes any subset of
  `interface` (chat ↔ terminal), `backend`, and `model` on a **running** agent, preserving
  conversation history. At least one field must differ from the current identity. The server cancels
  any in-flight chat turn (bounded wait), stops the current runtime, persists the new identity under the
  **unchanged** `agent_id`, and resumes. The UI drives switch through the core application dialog
  described by R32.
  A terminal source goes straight to the ownership-checked Stop. When Switch refuses before
  signaling the source, its existing hook and PTY remain usable and Switch can be retried
  once ownership proof is available.
- **R14** — History is preserved one of two ways, reported in the response `history_handoff`:
  - **`native_resume`** — a **same-backend** switch (e.g. interface-only, or a model swap the backend
    supports on resume) keeps the CLI's own native session; only the changed argument differs.
  - **`primer`** — a **cross-backend** switch (e.g. Claude ↔ Codex), or a model swap on a
    backend that cannot switch model on resume, starts a fresh native session and injects a bounded
    history primer synthesized from Chuck's transcript, appended to each process-start composition
    for that native conversation (not persisted to the role or frozen persona). The bounded bridge is stored
    separately and reapplied on Stop/wake, restart, later native model/interface switches, and after
    target turns or compaction. A new primer handoff replaces the bridge rather than stacking it.
    A `backend_switch` marker records the transition;
    the logical session (same `agent_id`, same transcript) continues unbroken.
    Primer text uses canonical transcript projection, preserves human roles and turn boundaries,
    folds adjacent assistant deltas, and includes tool arguments/results and diff evidence. It
    reserves space for the newest six turns first, clipping from the older end when necessary;
    remaining space carries the most recent older excerpts. Deterministic excerpts and omissions
    are labelled honestly, never called a semantic summary or verbatim when clipped. The
    8,000-token default and ceiling uses a four-bytes-per-token heuristic, not a provider tokenizer guarantee.
    Input streams through the transcript reader with bounded retained text and UTF-8-safe clipping.
- **R15** — **Switch matrix.** The terminal interface is supported **only** on `claude-acp`; a switch
  (or launch, or resume) that would land the terminal interface on `codex-acp` or any additional
  backend is rejected with `422 terminal_unavailable` rather than producing a statusless agent.
  Chat is supported on every backend. A switch requiring primer delivery to OpenCode is
  rejected before teardown until that delivery is verified; their same-backend model changes are
  likewise refused. Identity-preserving native resume remains available. Switch merges partial
  requests only while owning the exclusive lifecycle claim, using the then-current identity.
- **R32** — The UI drives **Rename** (R8) and **Switch runtime** (R13) through core
  application dialogs rather than browser prompts (FS-12.R26). Rename opens a single-field form
  validated by R4. Switch runtime opens one form whose `interface`, `backend`, and `model` selects
  are populated from the backend catalog (terminal gated by capability per R15), requires at least
  one field to differ from the current identity before it can submit, and performs no switch when
  cancelled. Both submit the same requests as today.

### Identity

- **R16** — An existing agent's `agent_id` is stable across stop/resume, rename, and every switch
  dimension. Clone creates a distinct agent with a new `agent_id`; the source keeps its id. Only the
  ephemeral CLI `session_id` changes when an existing agent starts/resumes.

### Quota interruption and automatic continuation

- **R40 (implemented 2026-10-11)** — **Quota interruption is system state.** Every chat agent whose executing
  turn is interrupted by a provider usage quota shows **Quota reached** on its dashboard card and
  conversation, independently of the process being live or stopped. This includes ordinary chats,
  task assignees, pipeline agents and all Think Tank participant/private/closing/judge turns.
  Detection requires provider-owned terminal quota evidence; arbitrary assistant/user/tool text,
  an advisory warning, an adapter's active automatic retry, a transient rate limit, context/output
  limits and Chuck's own concurrency limits do not establish quota interruption. A known reset is
  shown as a local date/time without a timezone label; missing or ambiguous evidence reads **Reset time
  unknown**, never an invented countdown. Each affected chat is tracked independently, including
  several agents using the same provider quota.
  When automatic continuation is off for an interruption — Auto continue was off when it was
  observed, or its continuation was cancelled by disabling Auto continue or by the person
  (R43) — **Dismiss** hides that
  banner for the current interruption on the mounted dashboard card, desktop chat, or phone chat.
  A new interruption appears normally. Dismissal is local to that view and has no effect on
  recorded quota state or continuation.
- **R41 (implemented 2026-10-11)** — **Auto continue schedules the interrupted conversation.** With the global
  setting in FS-04.R53 on, a known future quota reset creates one durable scheduled continuation
  for that agent's interrupted work, visible in its conversation as **Will continue at …**.
  A repeated observation of the same interruption creates no duplicate. The schedule lives locally
  with Chuck's machine state and survives server/browser restarts. It does not create another
  conversation, duplicate a durable task, or claim that unfinished work has completed. A person can
  cancel that pending continuation in the conversation without disabling the global feature.
  Unknown reset times keep the quota indicator and explain that automatic continuation cannot yet
  be scheduled. Later trustworthy reset evidence for that same interruption can schedule it. The
  current supported Claude/Codex paths have no verified applicable reset timestamp, so observed
  provider interruptions remain `unknown_reset`; provider-driven timed scheduling is not claimed
  until the live-provider gate in A28 is met.
- **R42 (implemented 2026-10-11)** — **Continuation preserves the work and its owner.** At or after the reset,
  Chuck continues the same conversation through its ordinary prompt/resume path, with its current
  runtime identity and frozen permission/configuration rules. It asks the agent to continue the
  interrupted work from its existing history, rather than replaying the original request or tools.
  Logical agent/provider-session history is preserved; an ordinary process resume may replace
  the runtime generation, and continuation always has its own executing turn identity.
  A durable assignment keeps its task and assignee; pipeline work keeps its current run/stage
  assignment; Think Tank work keeps its room, participant and unfinished opportunity. Each owner
  authorizes its continuation under its existing exclusivity, capacity and closure rules. Quota
  interruption writes no result, consumes no completed room allowance and does not advance a stage
  or room. Already accepted task/stage results and published/withheld room submissions are not
  repeated. A staged but unpublished failed room submission remains historical; continuation must
  read current room state and make a valid submission under its new turn authority, never publish
  a failed turn's staged text as though that turn succeeded. Waiting for a busy agent, lifecycle
  action or available capacity delays the schedule
  visibly, without starting overlapping turns or turning that delay into a failure.
  While Chuck can automatically continue, keep the interrupted input pending without offering
  recovery (FS-03.R100). This includes scheduled checks, waits, renewed quota with another
  attempt pending and the resumed turn. Offer still-uncertain input only if automatic recovery
  fails or is unavailable, including cancellation or disabling before admission. Once Chuck's
  continuation of that interruption succeeds from history, that exact input counts as delivered
  and is no longer offered for resend on any view. A person's own later turn does not settle it,
  and other uncertain, dismissed or reclaimed input keeps its own recovery state.
- **R43 (implemented 2026-10-11)** — **Manual control supersedes pending automation.** Disabling Auto continue
  cancels every pending quota continuation, including one waiting for admission; it stops no turn
  already admitted. A successful manual Send/Steer, Cancel/Stop, Resume/Retry/Continue, runtime
  change, conversation archive/deletion, or relevant task/run/room control that supersedes or closes
  the interrupted work cancels its schedule. Refused operations do not erase it. Neither does
  repeating a request Chuck already accepted, such as a retry after a lost response, even when
  that input was delivered. Re-enabling the
  setting applies to later quota interruptions and does not resurrect cancelled schedules.
  Each cancellation and dispatch is serialized so only one can win; no stale timer revives work
  after the person's intervention. Normal resume/project/archive eligibility still applies.
- **R44 (implemented 2026-10-11)** — **Reset recovery is bounded and honest.** Chuck must be running to dispatch
  a continuation. After restart it admits overdue schedules only after checking that the original
  work is still unfinished and eligible; it does not replay an uncertain pre-crash delivery.
  A newly observed quota interruption can schedule its newly reported future reset, with at most
  one pending continuation per agent. An unchanged/past reset never creates a retry loop. A
  non-quota failure or uncertain delivery leaves an actionable needs-attention reason and no
  automatic retry; an unavailable/archived target cannot silently create replacement work.
  Passing the reset time alone does not claim the quota has cleared. Successful continuation
  settles the interruption. Hide the banner as soon as R50's continuation notice is confirmed,
  even during a long turn. A fresh quota failure updates it and its next known reset.
- **R45 (implemented 2026-10-11)** — **The chat attributes automatic continuation to Chuck.** Once continuation
  actually begins, the conversation gains exactly one durable system message:
  **Chuck continued this conversation when the quota reset**. It is attributed to Chuck, never
  to the person or agent, and replays in live, archived and phone transcripts in order. Merely
  scheduling, passing the reset time, losing admission or failing to start does not emit it.
  Reconnect/restart cannot duplicate it. Existing transcript retention and search treatment of
  system notices remain unchanged.

- **R48 (implemented 2026-10-17; scope confirmed 2026-10-16; live provider gate A28/A33 owed)** — **Recover from verified provider reset evidence.**
  After R40 independently establishes terminal quota exhaustion, Chuck prefers an applicable,
  verified structured reset, then may use a reset stated in that same provider failure's text.
  A supported provider format must establish a future instant, its date and its timezone;
  unsupported, conflicting, stale or ambiguous evidence remains unknown. User, assistant and tool
  prose cannot authorize a schedule. Time-only provider errors use the verified provider's date
  convention and effective process timezone, never the viewing browser's timezone or a generic
  next-day rollover. Ambiguous daylight-saving times remain unknown. The displayed reset and scheduled
  continuation remain distinct: continuation waits at least one minute after the reset to avoid
  retrying within a rounded reset minute. Multiple known blocking windows retain R40–R44's
  applicability and ownership rules. This extends R41's available reset evidence when shipped;
  it does not claim live provider coverage before A28/A33.
- **R49 (implemented 2026-10-17; confirmed 2026-10-16; live gate A34 owed)** —
  **Check outside the interrupted conversation when the reset stays unknown.**
  With Auto continue enabled, a newly observed quota interruption with no reliable reset may
  check access one hour later, up to six bounded checks. Each check uses an isolated provider
  session under the same provider/account/model and relevant quota scope; it does not wake,
  prompt, steer, load, fork or append to the interrupted provider conversation or Chuck transcript.
  Failed checks update the existing quota indicator rather than adding messages, previews,
  notifications or room/task activity. Only a successful target-model request can authorize the
  existing same-work continuation; login success, a healthy process or usage percentages alone
  cannot. A small successful check does not guarantee that the original larger request fits the
  available quota. Checks can consume normal provider usage and are not free passive reads.
  Explicit provider errors requiring credits, a plan change or spend-cap intervention stay manual.
- **R59 (implemented 2026-11-12)** — **A provider quota snapshot sharpens recovery and
  never replaces it.** After R40 establishes quota exhaustion, Chuck may read FS-09.R83's snapshot
  for the interrupted work's own provider, account and model, without waking, prompting or
  appending to the interrupted conversation. It is used in exactly three ways. **Known reset:**
  when R48 finds no reset in the failure itself, the reset of a window the snapshot reports as
  exhausted is a known reset and schedules R48's continuation with no R49 check; the failure's own
  structured or text evidence always wins over the snapshot. **Right window:** when several
  applicable windows are exhausted, the latest of their resets applies; a model-specific weekly
  window counts only for the interrupted model's family, even though FS-09.R83 does not display
  it. **Pre-check:** immediately before a scheduled continuation or an R49 check starts, a fresh
  snapshot that still reports an applicable window exhausted with a future reset moves the wait
  to that reset, spending no model turn and none of R49's six checks; an unchanged or past reset
  never defers again. A snapshot showing available quota authorizes nothing by itself: R49's
  target-model check and R44/R49's holds still apply. **Fallback:** whenever the snapshot is
  unsupported, unavailable, failed, slow, incomplete, unidentifiable or contradicted by the
  failure's own evidence, recovery behaves exactly as R48–R51 do without it. A snapshot problem
  never cancels, delays or downgrades a recovery the existing evidence would have scheduled, and
  adds no needs-attention reason, message or notification. The quota indicator and API name the
  snapshot as the reset's source; R43's manual control, R45/R50's notice and R51 are unchanged.
  The conversation continues to say **Reset time unknown**, shows **Will check again at …** and
  the remaining check allowance, and offers the existing cancellation control. Repeated quota
  failures retain the allowance across changed failure identities and server restarts; partial
  output alone does not replenish it. Busy/capacity deferrals consume no check. Each still-quota
  result schedules at most one next check an hour after completion; newly trustworthy future reset
  evidence takes priority without replenishing the allowance. Exhaustion leaves a readable
  needs-attention state and manual recovery. Restart admits at most one overdue check per chat,
  never a burst of missed checks. Non-quota failures and uncertain actual continuation delivery
  retain R44's hold. If isolated verification is unsupported or cannot use the same quota scope,
  leave an actionable unknown/unsupported state; do not fall back to testing in the original chat.
  This replaces R41's unknown-reset scheduling exclusion only when shipped.
- **R50 (implemented 2026-10-17; scope confirmed 2026-10-16)** — **Fallback recovery preserves control and honest
  history.** R42–R44's source Chuck conversation/work identity, owner, exclusivity, cancellation,
  eligibility and restart rules apply equally to reset schedules and unknown-reset checks. The
  separate check never reuses the original provider session; actual continuation alone returns
  to that session under R42. Desktop, phone and existing
  API/stream clients distinguish a provider reset from the next check; no check time is presented
  as a quota reset. On corroborated automatic continuation, the durable Chuck notice reads
  **Chuck automatically continued this conversation after a quota interruption**, replacing
  R45's reset-specific sentence for new notices when shipped. Historical notices remain intact;
  a quota-only refusal or mere admission emits no continuation notice. Scheduling and allowance live in the
  existing local recovery state with its existing conversation lifetime; raw provider error
  payloads are not added to that retained state. Existing unscheduled interruptions are not
  automatically armed by upgrade, and cancelled/disabled records are never resurrected. There is
  no extra setting, new Chuck conversation, prompt in the interrupted conversation, provider login client, adapter patch,
  subscription dashboard or change to frozen permissions.
- **R51 (implemented 2026-10-17; Codex archive retention confirmed 2026-10-16; live gate A34 owed)** — **Probe sessions have a separate,
  bounded lifetime.** A check carries only a fixed minimal request, with no interrupted transcript,
  attachments, persona, task payload or coordination authority. It creates no Chuck agent or
  task, is never shown as a conversation, and cannot mark owned work completed or clear its quota
  block. It does not silently switch model, authentication mode or account to obtain a successful
  answer. The check ends and its provider session is disposed on success, quota refusal, failure,
  cancellation or timeout; only a bounded attempt/result summary belongs in the existing recovery
  record. Native provider history is separate: use Claude's supported non-persistent session option.
  Pinned Codex's ordinary ACP check session is persisted, and its delete operation archives it.
  The operator accepts those explicitly named native Codex archive records. Cleanup failures
  remain visible as a bounded recovery reason; Chuck never claims permanent Codex deletion or
  scans/deletes unrelated provider history. No new provider client or adapter patch
  is assumed to remove that difference. A successful probe is not a continuation notice; only the
  actual interrupted-work continuation qualifies under R50. If that continuation immediately
  reports quota again without a new reliable reset, hold for attention rather than repeating
  successful probes and failed wake-ups in the original conversation.

**R53 — Native operation intent is preserved.** Fresh launch, ordinary/wake resume,
same-provider switch/rollback, native fork and quota check use TS-01.R40's explicit purpose and
frozen execution contract. Ordinary continuation preserves the effective provider model choice
(including native inheritance), selected supported setup and permissions rather than rebuilding
them from the display/catalogue key. Fork inherits its source's native instructions without a new
persona/history primer where the provider keeps them in the conversation, and otherwise receives
exactly the source's own resume instructions; a check carries no work instructions or coordination authority. Unsupported
or ambiguous source/legacy selection fails before registration, native work or source-runtime
teardown; explicit refresh remains the existing opt-in way to select a new contract.

**R54 — Lifecycle control proves execution ownership.** Extending R20–R21, a live PID
alone never authorizes Stop, Switch, Archive, pruning or orphan destruction. A new execution has
a generation-bound corroborated process/group and driver identity and an observed exit path before
launch reports success. Unknown/mismatched legacy identity causes a bounded actionable refusal and
retains the record; it never kills another process or silently starts a replacement. Confirmed-dead
rows retain R20's `done` / `process exited` outcome. The current native conversation ID is retained
before deleting its running row; Resume never silently creates a fresh native conversation when
that required identity is unavailable. A failed start/old exit cannot claim or tear down a newer
generation. See TS-01.R41 and TS-02.R54.
Running rows record the leader's kernel birth; orphan Stop/Switch/Archive/pipeline reaps, peer
Stop, startup reconciliation and the periodic sweep share one proof check and R20's outcome
(R20–R21). The check requires the exact recorded birth; a group that outlived its leader, or a
live terminal whose group cannot be proved, is refused with the record and ownership retained. An exit before registry commit fails that launch/resume (TS-01.R41). A terminal's native
conversation ID is durable from SessionStart; Resume without it refuses (FS-07.R25). Terminal
launches are accepted only with a driver-proved group (FS-07.R25).

- **R55 (implemented 2026-10-30; live receipt owed under A37)** — **Provider terminal quota errors enter recovery even without structured
  failure metadata.** A supported provider-owned terminal quota refusal surfaced as a prompt
  error must produce R40's quota indicator and durable recovery state even when structured
  quota metadata is absent. This extends R40's supported evidence carriers, not its exclusions:
  matching user, assistant or tool prose, advisory warnings and transient rate limits do not
  authorize recovery. Unrecognized terminal errors retain their ordinary failure treatment.
- **R56 — retired 2026-10-30:** unshipped separate session-reset check policy replaced by R57.
- **R57 (implemented 2026-10-30; scope confirmed 2026-10-30; live receipt owed under A39)** — **Extract the recovery time and continue one
  minute later.** After quota exhaustion is independently recognized, Chuck extracts an
  unambiguous future reset/retry date and time from the provider's terminal failure, tolerating
  surrounding wording and punctuation changes for both Claude and Codex. Common 12-hour and
  24-hour clocks, explicit dates and supported time-only provider conventions are accepted
  without requiring an exact sentence or reset-clause prefix. With Auto continue enabled,
  schedule the same unfinished conversation for that instant plus one minute through R41–R44.
  This also applies when the error mentions a monthly spend limit beside a session reset:
  attempt continuation directly, without a preliminary isolated check. The UI and API use the
  existing reset and **Will continue at …** state; the time is a retry target, not proof that
  every provider limit has cleared. Successful work clears the interruption. Another quota
  refusal retains R44/R49–R51's existing bounded recovery, manual-intervention and anti-loop
  rules; an unchanged or past time cannot cause repeated immediate retries. Missing, ambiguous,
  conflicting or timezone-uncertain times retain existing unknown-reset behavior. No new field,
  setting, retained payload or recovery lifetime is introduced. Existing historical failures
  are not automatically rearmed. This extends R48's format support and permits a reported
  session reset to authorize an attempt despite R49's manual spend-cap rule; it does not claim
  that a monthly cap expires at the session time.

## 3. States & transitions

Live status is one of `busy | idle | waiting_input | done | error` (FS-00.R4). Lifecycle-relevant
transitions:

- **R17** — A **chat** agent whose process crashes mid-session (transport closed outside a Stop)
  transitions to `error` with the process's stderr tail as detail, its running row is deleted, and
  the registry drops ownership so the same `agent_id` can be relaunched/resumed.
- **R18** — A **terminal** agent whose process disappears outside a Stop transitions to `done` (not
  `error`) — a deliberate asymmetry with the chat crash path (R17), because a terminal exit is
  indistinguishable from a normal shell exit.
- **R19** — A solicited **Stop** transitions the agent to `done` (R6). A completed turn returns the
  agent to `idle`/its last state; these are FS-03 concerns.
- **R20** — On **server restart**, stale running rows whose recorded process is no longer alive
  (its PID is gone or now names a process with a different kernel birth) are reconciled:
  the running row is deleted and the status set to `done` (`"process exited"`),
  so no ghost card survives. Startup and the periodic liveness sweep share this one outcome. A running row whose **PID is still alive** (the agent CLI outlived a
  dashboard crash) is **preserved** as an orphan — the new server does not adopt it into the registry.
- **R21** — A lifecycle action (Stop, Switch, project group Stop/Archive) on such an orphan **reaps** it: because
  the registry has no handle, the server re-proves the running row's recorded leader PID and kernel
  birth immediately before each signal, sends SIGTERM then (after grace) SIGKILL to that dedicated
  process group, sweeps descendants left in the group once the leader is gone, and deletes the row —
  so Stop/Release report success only after the process is actually gone, and Switch cannot spawn a
  second process under the same `agent_id`. A live PID whose birth differs from the record was
  reused and is never signaled; that row is reconciled as exited. A live PID without recorded birth
  (a legacy row) or with an unreadable birth refuses the action with a 409 naming the PID, retains
  the row and starts nothing (R54).
- **R52** — **Busy belongs to an owned turn.** Tool calls and results a chat provider streams after
  Chuck's turn has settled (for example a native background-task continuation after `end_turn`) are
  still transcribed, but they do not move status to `busy`: with no turn there is no turn end to
  restore `idle` and nothing for Cancel to interrupt (R19). Chuck does not invent a user turn or a
  task outcome for that activity.

## 4. Edge cases & errors

- **R22** — Launch validation returns `400`/`422` naming the offending field for: missing role or
  project, an invalid supplied name, unknown role/project/backend/model, or an invalid interface. A
  project whose resolved `cwd` does not exist is rejected up front with a message naming the
  directory and project — not a deep fork/exec error that blames the adapter binary.
- **R23** — A terminal launch/resume/switch onto an unsupported backend returns `422
  terminal_unavailable` with a reason (R15). This gate lives in one helper shared by the launch,
  resume, and switch composers so the three paths cannot drift.
- **R24** — An explicitly requested terminal **driver** (`xterm`/`tmux`/`iterm2`) that is unavailable
  on the host returns `422 terminal_unavailable` with a reason; the always-available xterm default
  passes. Chat launches ignore the driver field.
- **R25** — Resume errors: resuming an already-running agent returns `409` (running row present);
  resuming an agent with no persisted session snapshot returns `422`; unknown `agent_id` returns
  `404`. A failed resume tears down all registration artifacts (hook token, MCP session, hook
  settings file) so nothing is left behind.
- **R26** — Switch errors: a request equal to current state returns `409 no_change`; a switch on a
  non-running agent returns `409 agent_not_running`; a concurrent switch on the same agent returns
  `409 switch_in_progress`. If the target Resume fails, the server **rolls back** to the previous
  identity (re-registers and re-resumes it) and returns `switch_failed_rolled_back`; if rollback
  itself fails, status is set to `error` and the agent remains recoverable via archive resume.
- **R27** — Stop on an unknown `agent_id` (no identity row) returns `404`. Cancel on an unknown agent
  returns `404`.
- **R28** — Launch/resume/switch never leak a spoofable messaging identity: if identity write or
  runtime Start fails, the server rolls back the identity row and every registration artifact.
  A fresh launch refused after its process started also removes the archive session and
  transcript it created, once that process is confirmed stopped, so a retry leaves one agent.
  A Switch that rolls back restores the previous runtime selection together with the previous
  native session, so a failed rollback start still resumes the conversation it had before.
- **R29** — Launch and resume remain available when an FTS5-created home is opened by a build whose
  SQLite driver cannot load FTS5. The authoritative session row and lifecycle state still commit,
  derived search-document writes are skipped until an FTS5-capable build returns, and no raw SQLite
  module error reaches the launch/resume response.
- **R34** — **Stop and resume are one exclusive transition per agent.** Stop (R6), project group
  Stop/Archive (FS-02.R75–R76), explicit Resume (R10), and every wake (R33) take the same exclusive per-agent
  lifecycle claim, so an agent is never being started and stopped at once. Stop and group Stop
  run one shared stop-and-teardown seam rather than two spellings of it, so the claim cannot be
  bypassed through whichever verb omits it. A stop that arrives while a resume or wake holds the
  claim returns `409 conflict` instead of reporting success, and may be retried once the transition
  settles (the client is not obliged to retry automatically; TS-03.R25). Group actions reserve every
  member's claim before stopping any of them, so one busy member rejects the whole action with `409`
  and leaves every member running. Either way the in-flight resume completes normally with its
  registration intact. Without this, a stop could not
  tell a resume in progress from a stopped agent, so it took its idempotent already-stopped path and
  removed the running resume's hook token, MCP session, and hook-settings file while that resume went
  on to report success. Stop remains idempotent (R6) and still returns `404` for an unknown agent
  (R27) whenever it holds the claim.

## 5. Acceptance criteria

- **A1** — Modal and CLI launch produce an identical running agent, and every lifecycle entry point
  applies the bounded display-name contract. *Verify:* CLI parse `TestParseLaunch`,
  `TestParseLaunchNewAndResumeFlags`, `TestParseLaunchErrors`; server
  `TestNormalizeAgentName`, `TestComposeLaunchRejectsInvalidName`; journey **J3**.
- **A2** — Config composition is observable and correct (system prompt order, env layering, skip
  resolution) and frozen against later edits. *Verify:* `TestJoinSystemPrompt`,
  `TestComposeEnvLayering`, `TestResolveSkip`, `TestResumeAndSwitchUseFrozenSkipAndAddDirs`; journey
  **J7**.
- **A3** — A launch against a missing project directory fails up front naming the directory. *Verify:*
  `TestComposeLaunchRejectsMissingCwd`.
- **A4** — Stop is idempotent and reaps a live orphan after a restart. *Verify:*
  `TestStopReapsOrphanRuntimeAfterRestart`, `TestChatStopKillsOrphanedLiveProcess`.
- **A5** — Cancel interrupts an in-flight turn and is a no-op when idle. *Verify:* `TestRealCLICancel`,
  `TestCancelDuringPendingPermission`, `TestCancelEscalatesToSIGINT`.
- **A6** — Rename changes the name and nothing else while sharing launch's validation. *Verify:*
  `TestRenameSession`, `TestNormalizeAgentName`.
- **A7** — Resume restores identity, model, system prompt, and add_dirs, observed from UI and process.
  *Verify:* `TestResumeAndSwitchCarryRoleAndProjectFields`, `TestResumeTerminalAgent`,
  `TestResumeFailureRemovesHookSettings`; journey **J7**.
  Continuity regressions cover native-load failure without replacement, explicit model inheritance,
  stopped identity override refusal, and durable bridge cold resume: `TestResumeNativeHistoryContinuityInvestigation`,
  `TestExplicitSwitchModelSurvivesResume`, `TestResumeRejectsIdentityOverridesAndNativeLoadLoss`,
  `TestSwitchPrimerSurvivesResumeBeforeTargetTurnInvestigation`.
- **A8** — Same-backend switch uses native resume; cross-backend uses a primer and keeps one
  continuous session; codex/other-backend terminal is rejected. *Verify:*
  `TestSwitchRuntimeModelSwapSameBackend`, `TestSwitchRuntimeChatToTerminal`,
  `TestSwitchRuntimeBackendSwapUsesPrimer`, `TestSwitchRejectsUnverifiedHistoryPrimer`,
  `TestCodexTerminalRejected`, `TestNewBackendTerminalRejected`; journey **J7**.
  Primer continuity and bounds: `TestHistoryPrimerConversationContinuityInvestigation`,
  `TestHistoryPrimerRespectsBudget`, `TestHistoryPrimerUTF8AndStreaming`.
- **A9** — Switch rejects a no-op and rolls back a failed resume without leaking registration.
  *Verify:* `TestSwitchRuntimeNoChange`, `TestSwitchRuntimeRollbackOnResumeFailure`,
  `TestSwitchRuntimeKeepsTargetRegistration`.
  `TestSwitchClaimsBeforeReadingPartialTarget` proves claim-before-read ordering for partial requests.
- **A10** — A crashing agent tears down registration and is reflected in the card. *Verify:*
  `TestCrashMidTurn`, `TestCrashTearsDownAgentRegistration`, `TestRegistryForgetsAgentAfterCrash`;
  journey **J11**.
- **A11** — On restart, stale (dead) running rows become `done` and ghost-free. *Verify:*
  `TestReconcileStale`.
- **A12** — A terminal agent's process disappearing marks it `done`, not `error`. *Verify:* manual
  gate (terminal `startWatcher` path) / journey **J6**.
- **A13** — Simulated missing-FTS5 write capability preserves session metadata and turn rollups
  while skipping derived documents without error: `internal/index/indexer_test.go::TestIndexerDegradesWhenFTS5WritesAreUnavailable`.

- **A14** (R30) — A modal launch, an API launch, and a CLI `--effort` launch of the same
  role/project/backend/model produce an identical agent carrying the same resolved effort; `--effort`
  with no operand is a usage error; the resolved effort appears on the session response, the chat
  header, and the archive header; resume and clone carry it; and switch runtime changes it on a
  running agent with history preserved. *Verify by* launch/CLI parity tests, switch-runtime tests,
  `NewAgentModal.test.tsx`, and the chat/archive header UI tests.

- **A15.** Stopping an agent leaves it visible and resumable on its project dashboard;
  its final status and stable identity survive restart. — lifecycle/dashboard regressions; J5, J7,
  J12.
- **A16** (R32) — The rename and switch-runtime dialogs open from the card menu, validate input,
  reject a no-op switch, submit the same requests as before, and leave the agent unchanged on Cancel.
  *Verify:* `CardContextMenu` component tests and the FS-12.A8 source guard.
- **A17** (R33) — A launched-then-stopped fake-ACP chat agent receives a prompt: the
  agent resumes (running row restored, same `agent_id`, frozen snapshot values reapplied) and the
  prompt's turn streams normally, including for a stopped agent with a pipeline attempt
  association. An individually archived agent and an agent with no snapshot keep their existing
  rejections; a wake whose
  resume stage fails returns the typed resume error with teardown of that wake's artifacts; and
  simultaneous prompt, mail, and explicit-resume wakes on one agent produce exactly one process,
  conflict errors for the losers, and an intact winner registration (working hook token, MCP
  registration, and hook-settings file). *Verify:* server integration tests on the prompt route
  against fake ACP, including the failure and concurrency branches.
- **A18** (R33–R34) — A Stop issued while a wake is inside its resume returns `409`, the wake
  completes with its hook token, MCP registration, and hook-settings file intact, and the retried
  Stop then succeeds — one coherent final state, never a running process whose registration was
  torn down. A Release group covering that agent returns `409` without stopping any group member;
  the wake keeps its registration and the retried release stops the whole group. A stopped agent whose
  project definition is unreadable answers a prompt with the typed internal failure rather than the
  not-running `404`. *Verify:*
  `internal/server/wake_test.go::TestStopDuringWakeConflictsAndKeepsRegistration`,
  `TestReleaseGroupDuringWakeKeepsRegistration`, and `TestWakeGateFailureSurfacesTypedError`.

- **A19** (R35) — A modal launch, an API launch, and a CLI `--fast` launch
  of the same role/project/backend/model produce an identical agent carrying the same applied fast
  mode; `--fast` takes no operand; the applied fast mode appears on the session response, the chat
  header, and the archive header; resume and clone carry it; a terminal launch requesting it is
  rejected; and switch runtime leaves it unchanged. *Verify by* launch/CLI parity tests,
  resume/clone tests, switch-runtime tests, `NewAgentModal.test.tsx`, and the chat/archive header UI
  tests.

- **A20** `(planned)` (R36) — Clone against a fork-capable fake ACP session at idle creates one
  running agent with a distinct `agent_id`, identical configured identity, a distinct native
  session, copied visible history through the last completed turn, and a source-link marker; a
  later source turn appears only on the source. The same action succeeds from a stopped source by
  reopening its native session for the fork. A busy or waiting source, a terminal or non-advertising
  runtime, and a source without a native session expose no weaker clone path, while a rejected fork
  leaves no partial Chuck state. *Verify by* lifecycle/runtime/API tests and card-menu tests for
  capability, state, success and rollback, plus journey J7.

- **A21 (shipped 2026-09-26)** (R37) — Launch from both global and fixed-project entry points without opening
  Options, then customize name and runtime and launch again. Assert the request values match the
  existing default/custom contracts; toggling Options changes none. Duplicate display names remain
  distinguishable; unsupported effort/fast/terminal controls stay gated; source warnings remain
  visible and a refused launch preserves values and exposes the relevant control. *Verify by*
  `NewAgentModal.test.tsx` and the rendered setup pass in FS-12.A24.

- **A22 (shipped 2026-09-26)** (R38) — Activating Clone from an eligible dashboard card calls only the fork
  route and, after success, opens `/agent/<new-agent-id>`; a failed fork stays on the source surface
  and keeps the existing error feedback. *Verify:* `CardContextMenu.test.tsx`.

- **A23 (implemented 2026-10-11; fake-provider/API/UI coverage)** (R40–R41) — Drive terminal provider quota evidence in ordinary chats and
  concurrently in several agents sharing a backend. Each card/chat shows its own quota reason,
  unknown reset honestly remains unscheduled, and a state fixture with a known future reset produces
  one schedule. Try arbitrary prose, advisory warnings, retrying-provider errors, transient 429s and
  unknown/ambiguous reset times; none falsely schedules. Provider-produced evidence remains A28.
  *Verify:* `internal/runtime/session_failure_test.go`, `internal/runtime/quota_test.go`,
  `internal/server/quota_http_test.go`, `internal/server/quota_dispatch_test.go`,
  `internal/server/quota_concurrent_test.go`, and
  `ui/src/components/agent/QuotaBanner.test.tsx`.
- **A24 (implemented 2026-10-11; known-reset evidence is a state fixture)** (R41–R42, R45) — Reach a known reset in a partially completed ordinary chat,
  once with the runtime live and once stopped. Continue the same identity/history without replaying
  the original request; append the exact Chuck message once only after work begins. Reload live,
  Archive and phone transcripts; ordering, attribution and retained history agree. The embedded
  desktop/authenticated-phone journey verifies exact-once notice rendering, distinct Chuck
  attribution, reload and desktop Archive parity. It uses known-reset state evidence, not a verified
  provider reset timestamp. *Verify:*
  `internal/state/quota_test.go`, `internal/server/quota_dispatch_test.go`,
  `internal/server/quota_notice_test.go`, `internal/server/quota_http_test.go`, and
  `ui/scripts/quota-notice-journey.mjs`; A28 remains the
  provider-produced reset and delivery gate.
- **A25 (implemented 2026-10-11; fake-provider owner-path coverage)** (R42) — Quota-interrupt an ordinary task, standing/coordinator pipeline work,
  delegated work and each Think Tank phase (opening, discussion, private, closing and judge),
  including a room-backed pipeline stage. Reset resumes only the unfinished owned opportunity in
  the same conversation; task/assignee/room/run provenance is retained, no outcome/allowance/stage
  advances on quota, and accepted/published/withheld work is never duplicated. *Verify:*
  `internal/server/quota_dispatch_test.go`, `internal/state/quota_room_test.go`, and
  `internal/state/quota_controls_test.go` (including pipeline-owner snapshots).
- **A26 (implemented 2026-10-11; state/HTTP race coverage)** (R41, R43) — Race reset admission against cancelling one schedule, global
  disable, successful/refused manual input/control, runtime switch, archive/deletion and owner
  closure. Only the winning eligible action takes effect, failed manual actions retain recovery,
  and re-enable does not revive a cancelled schedule. *Verify:* state/lifecycle/API race tests and
  `internal/state/quota_test.go`, `internal/server/quota_http_test.go`,
  `internal/server/quota_controls_test.go`, and `internal/server/quota_dispatch_test.go`.
- **A27 (implemented 2026-10-11; restart/receipt recovery coverage)** (R42, R44–R45) — Restart before reset, after reset and around admission/provider
  delivery/notice append. Eligible overdue work continues; uncertain delivery holds for attention;
  busy/capacity deferral does not spend failures; no duplicate turn or system message occurs.
  New quota evidence with a future reset replaces the wait; stale times and non-quota errors stop
  automatic retry with a readable reason. *Verify:* `internal/state/quota_test.go`,
  `internal/state/quota_notices_test.go`, `internal/server/quota_notice_test.go`, and
  `internal/server/quota_dispatch_test.go`.
- **A28 (planned)** (R40–R45) — Exercise packaged and supported installed Claude/Codex quota
  signals through ordinary and owner-activation prompt paths. Verify terminal classification,
  reset provenance/timezone and actual continuation using captured provider wire shapes, plus a
  bounded credentialed provider check when available. Record unknown reset support honestly;
  fake output is not proof of provider delivery. *Verify:* pinned-adapter contract fixtures and a
  recorded live-provider gate before claiming provider coverage.

- **A29** (R46, FS-04.R54) — Launch Default from desktop global/project setup, phone
  project setup and onboarding, then launch an explicitly selected specialized/custom role. Check
  the selected role in the request and resulting agent, an empty Default persona contribution,
  retained project/shared/native guidance, and the existing permission policy. Stop/resume, clone
  and switch a Default agent under their normal availability rules; confirm its saved persona
  choice is retained. *Verify:* focused launch/onboarding/phone component tests, server composition
  and lifecycle tests, provider instruction-delivery contracts, and one rendered launch journey.

- **A30** (R47, R65) — From desktop global/project launch, phone launch and onboarding,
  launch with Advanced closed and observe No persona in the summary (desktop: the Persona toggle) and no persona text in the
  composed base prompt. Open Advanced, select a named persona, collapse/reopen and launch; the
  summary, retained draft and actual submitted choice agree. A custom saved default is honestly
  named while collapsed; an invalid hidden selection reveals its repair. No UI labels present
  the internal Default role as a selectable persona. *Verify:* focused form/component tests and
  a rendered keyboard journey at the desktop floor and phone widths in all three appearances.

- **A47** (R65) — With Advanced closed, switch backend, model, effort, Fast mode and persona and
  launch; the request carries exactly the selected values, and a backend or model change applies
  that model's default effort and turns Fast mode off. Only the chosen model's row has effort and
  Fast mode controls. Cover a model without efforts, one with efforts and no default, connected
  Antigravity configuration, a persona and a model (including the default) removed while selected,
  a changed catalog default, every effort level and Fast mode removed while selected in launch and
  edit flows, a failed backend load and a failed refresh after a successful load, and Terminal named on the closed Advanced heading.
  With eight personas on two rows, the last keeps its own width and the highlight glides to it.
  *Verify:* `NewAgentModal.test.tsx`, `useGlide.test.tsx` and a
  rendered pass at the desktop floor in every appearance, with keyboard selection and long names.

- **A31 (implemented 2026-10-17; pinned-formatter parser and runtime/server contract coverage; live receipt owed)** (R48) — Replay supported pinned Claude/Codex terminal failures with structured
  resets, provider-text resets, missing/conflicting times and non-quota controls through ordinary
  prompts and owned activations. Cover provider/browser timezone differences, effective provider
  timezone overrides, explicit dates, Claude's next-24-hours versus Codex's same-day time-only
  convention across midnight, daylight-saving
  gaps/folds, minute precision and stale times. Only independently classified quota with an
  unambiguous applicable reset schedules after the buffer. Quoted reset text, transient rate
  limits, warnings, child/history events and unrelated windows cannot schedule. *Verify:* pinned
  native-source/adapter receipts independent of parser fixtures, runtime/server contract tests,
  and the provider coverage gate in A28/A33. Implemented coverage:
  `internal/runtime/quota_reset_test.go`, `internal/runtime/quota_test.go` and
  `internal/server/quota_http_test.go`; the live receipt remains owed.
- **A32 (implemented 2026-10-17; deterministic state/dispatcher coverage)** (R49–R51) — Interrupt an ordinary chat and each existing task/pipeline/room
  recovery path with unknown-reset quota. Observe one hourly isolated check, renewed quota with
  a different failure identity, no more than six check requests, and needs-attention
  on exhaustion. Exercise success, later known reset, non-quota failure, manual cancellation,
  global disable, owner closure, busy/capacity deferral and crashes before/after provider delivery.
  Capture both Chuck and native-session traffic: failed checks leave the interrupted transcript,
  native session, preview, notifications and owner history untouched. A successful check alone
  does not clear quota or settle owned work; only the correctly admitted continuation can do so.
  No duplicate work, allowance reset, catch-up burst or uncertain-delivery replay occurs. Explicit
  credit/spend-cap errors and pre-upgrade unknown records remain manual. *Verify:* deterministic
  clock/state/dispatcher and owner-path tests plus restart/cancellation race coverage.
  Implemented coverage: `internal/state/quota_checks_test.go`,
  `internal/runtime/quota_check_test.go` and `internal/server/quota_check_test.go` (ordinary
  owner; task/pipeline/room checks reuse the same claim and continuation admission).
- **A33 (implemented 2026-10-17 for rendered fixtures and projections; live provider receipts owed)** (R48–R51) — On desktop and phone, distinguish known reset, unknown-reset next
  check, remaining allowance, cancelled and exhausted states; reload, cancel and disable while
  waiting. API/stream state agrees. Corroborated continuation appends one honest Chuck notice;
  quota-only refusals append none. Confirmed progress hides the banner live and on reconnect
  without inviting a resend. Verify failure, cancellation and success with
  `quota_recovery_offer_test.go`, `attachment_receipts_test.go` and `QuotaBanner.test.tsx`.
  *Verify:* focused rendered recovery journeys, projection and
  notice tests, plus bounded packaged/supported-installed Claude/Codex terminal-wire and actual
  continuation receipts. Source inspection and synthetic helpers do not substitute for a live
  receipt; unsupported producer versions/formats remain explicitly unknown.
- **A34 (planned)** (R51) — Execute isolated checks against each supported pinned provider profile:
  prove the effective account/provider/model remains the original target, no original session is
  loaded or prompted, no work context is copied and no auto-title turn or coordination action is
  generated. Verify Claude non-persistence and the chosen Codex native-history policy, cleanup
  after every exit, cancellation while checking, and a successful small probe followed by a quota
  refusal on the real continuation. The last case becomes needs-attention without another wake.
  *Verify:* adapter contract captures, disposable-home history/cleanup tests and bounded live
  provider receipts. Source flags alone do not establish live same-account admission or retention.

**A35** (R53) — Fixture and pinned-native contract tests compare actual child/model/
instruction choices with the frozen snapshot through launch, Stop/wake/resume, explicit model
switch, rollback, both handoff directions, Claude/Codex fork and isolated quota check. Empty/inherit
and nested native project layers are covered; unsupported custom roots/profiles and ambiguous old
snapshots refuse without side effects. Credentialed adoption remains a separately recorded gate.

**A36** (R54) — Isolated subprocess/driver tests cover exit before registry commit,
late prior-generation exit, reused PID, unknown legacy proof, dedicated-group descendants,
terminal SessionStart → Stop/crash/restart → Resume and false-prune prevention. Confirmed-dead
restart writes R20's outcome. Real driver/provider receipts are required by FS-07.A11–A12.

- **A37 (implemented 2026-10-30 for captured/source-backed fixtures; live provider receipt owed)** (R55) — Replay the provider-owned terminal RPC failure captured for
  `a_a7e830` event 199 without structured quota metadata. It produces a visible quota
  interruption and a recovery state rather than only a generic protocol error. Replay the
  same words in user, assistant and tool content, plus transient rate-limit and unrelated
  protocol errors: none creates a quota interruption. *Verify:* captured-provider-shape
  runtime and server regression tests; bounded live provider verification when available.
  Implemented coverage: `TestTerminalRPCQuotaRefusalEntersRecovery`,
  `TestTerminalRPCQuotaRefusalSharedByActivationNotProse` and
  `TestQuotaCheckRecognizesTerminalRPCQuota` (`internal/runtime`), plus
  `TestTerminalRPCSpendSessionRefusalSchedulesContinuation` (`internal/server`). The incident's
  `errorKind` value was not recorded; fixtures exercise it omitted and unrecognized. Assistant/tool
  prose cannot reach the classifier, which reads only the terminal RPC error.
- **A38 — retired 2026-10-30:** unshipped session-reset probe journey replaced by A39.
- **A39 (implemented 2026-10-30 for deterministic fixtures; live provider receipt owed)** (R55, R57) — Replay the incident's terminal monthly-spend/session-reset
  error and Claude/Codex quota failures with changed surrounding words/punctuation, `10pm`,
  `10:00 PM`, `22:00`, explicit dates and supported time-only forms. The same intended instant
  schedules exactly one original-work continuation at reset plus 60 seconds; desktop, phone
  and API show the existing scheduled continuation, with no preliminary probe or new fields.
  Exercise success, renewed quota with a fresh future time, repeated unchanged/past times,
  no time, ambiguous dates/zones, DST gaps/folds and conflicting times. Cancellation, manual
  continuation, restart, disabled automation and owner closure preserve R43–R44/R50–R51.
  *Verify:* source-backed provider-carrier regressions, table-driven wording/date/time cases,
  runtime/server recovery tests, serialized projections and a focused desktop/phone journey.
  Demonstrate the incident regression fails before the fix; record live provider receipts when
  available separately from deterministic fixture evidence.
  Implemented coverage: `TestTextResetExtractsWithoutFixedSentence` (wording, clocks, dates,
  zones, DST, conflicts; failed before the fix), A37's runtime/server tests (scheduled
  continuation at reset plus 60s, no check) and the existing R43–R44/R48–R51 lifecycle, notice
  and rendered desktop/phone **Will continue at …** coverage under A31–A33, which this repair
  reaches through unchanged `reset_at`/`due_at` state.
- **A40 (implemented 2026-11-12; fake-provider API and component coverage; journey J7 and both
  live receipts owed)** (R58) — Against a fork-capable fake session with three completed turns,
  **Edit** on the second message creates one agent whose copied history and fork request both end
  at turn one, with the fork marker, the message text in the composer and nothing sent; **Fork
  from here** on turn two ends both at turn two with an empty composer. The source keeps all three
  turns, and its later turns never reach either fork. Each unavailable case in R58 shows its reason
  and sends no fork request; the confirmation names the file caveat; a rejected fork leaves no
  partial state. On packaged Claude and Codex, one bounded credentialed fork each proves the new
  conversation's provider context ends at the chosen turn. *Verify by* lifecycle/runtime/API
  tests, chat message-action component tests, journey J7 and the two live receipts.
- **A41 (implemented 2026-11-12; fake-snapshot window-rule, scheduling, pre-check and
  unadvertised-fallback coverage; the full A31–A34 no-evidence matrix and the banner journey
  owed)** (R59) — With a fake provider snapshot: an interruption whose failure carries
  no reset but whose snapshot shows an exhausted Weekly window is scheduled at that reset plus
  R48's buffer and charges no check; two exhausted windows use the later reset; a foreign model
  family's weekly window is ignored; a reset stated by the failure wins over a different snapshot.
  A pre-check that still sees exhaustion with a later reset moves the wait once, charges nothing
  and wakes nothing, and an unchanged or past reset does not defer. A snapshot showing allowance
  on an unknown-reset interruption still runs R49's check. Then repeat A31–A34's scenarios with
  the snapshot unsupported, failing, timing out, incomplete and contradictory at interruption and
  at pre-check: schedules, check counts, indicator states, notices and transcripts equal the
  recorded no-snapshot results. *Verify by* runtime/server recovery tests sharing A31–A34's
  fixtures, serialized projections, restart/cancel races and the existing quota banner journey.

- **A42 (implemented 2026-11-20; Copy/Fork rendered by ui/scripts/message-actions-render.mjs)** (R60) — On the rendered agent page and dashboard chat pane, hover a sent
  message and an assistant reply to reveal their action icons at the top right. Verify only
  the last sent message offers Copy, Edit and Fork, and every other message offers Copy and Fork.
  Inspect muted, borderless icons and their tooltips in each supported appearance.
  Reach and reveal the controls with the keyboard, move focus into them, dismiss
  the editor or confirmation, and return to the opener. Inspect unavailable reasons by pointer
  and keyboard. Verify Fork from either a user message or an assistant reply copies through
  that message's completed turn as in A40. Verify
  long text, narrow panes, and moving into the controls preserve content, scroll position,
  visibility, and message association. *Verify by* transcript component tests and rendered
  desktop checks with deterministic data.

- **A43 (fake-provider evidence 2026-11-20; packaged Claude/Codex receipts owed)** (R61) — In a three-turn chat, edit the latest sent message after its reply
  and verify the same agent identity, name, settings and route, retained first two turns,
  revised third message and newly generated reply. Ask the provider to identify the revised
  message and an earlier fact to prove both the cut and kept context. Check first-message edit,
  retained attachments, stopped-chat edit, repeat edits and the unchanged ordinary composer
  draft. Cancel before submission. Race submission with Send, Steer and an autonomous turn.
  Exercise each unavailable case and verify its explanation and absence of mutation.
  Fail or restart before and after preparation, commit and prompt dispatch; retain the
  superseded raw version, show one active revision after reconnect, and never send twice.
  When the open conversation receives the replacement prompt while its revision read still
  contains a hidden-delivery placeholder, show the replacement prompt and reply once without reload.
  Stop and quota-hold the revised response. Verify search, context reads, existing source
  references and all chat readers agree on active versus retained history. *Verify by*
  migration, runtime/API and receipt fault-injection checks, rendered desktop journeys, and
  bounded packaged Claude/Codex receipts proving both retained context and excluded old reply.

- **A44 (implemented 2026-11-20)** (R62) — Copy a user message and a Markdown assistant message by pointer
  and keyboard. Independently read the clipboard and compare the complete source text,
  including line breaks. Observe copied feedback. Deny clipboard access and verify a visible
  error, then copy from a message whose Edit or Fork action is unavailable. *Verify by*
  focused component checks and the rendered message-action journey.

- **A45 (fake-provider evidence 2026-12-09; rendered journey and packaged Claude/Codex receipts owed)** (R63) — Against a rewind-capable fake session and both packaged adapters,
  edit the latest message of a three-turn chat. Verify the provider conversation identity is
  unchanged, the provider recalls an earlier fact and the revised message and not the replaced
  one, and A43's identity, retention and duplicate-send checks still hold. Refuse the rewind for
  each provider reason and verify nothing changed and Edit again is offered. Lose the rewind
  answer by exiting the runtime before and after the provider applies it. Verify recovery shows
  the correct conversation, sends at most once, and blocks Clone, Fork, Edit and switch runtime
  until read-back finishes. Fail the read-back load and verify the explanation, Resume retry,
  Archive and Delete. Edit after Stop and after a dashboard restart. With a runtime lacking
  rewind support, and with a Claude message starting with `/`, verify the explanation and
  whether Fork from here is available. Record the revised turn's cached-input share in each packaged receipt.
  *Verify by* runtime fault-injection checks, a rendered desktop journey, and bounded packaged
  Claude/Codex receipts.

- **A46 (fake-provider evidence 2026-12-09; packaged Claude/Codex receipts owed)** (R36, R64) — With an unverified-version fake runtime that reports fork and
  conversation points, Fork from here on the middle of three turns creates R58's agent whose
  provider context and copied history end at that turn. Fork the latest turn, a turn whose
  following point is missing, and a turn recorded under the earlier fork route, and verify each
  outcome or explanation. Against both packaged adapters, record the first-turn cached-input
  share of a Clone and of a Fork from here started within the provider cache lifetime. A Claude
  share below 90% is a finding. *Verify by* runtime and API checks
  and bounded packaged Claude/Codex receipts.

## 6. Deviations & open decisions

- **Message actions (R60–R62 implemented 2026-11-20).** Current-conversation Edit (R61) replaced
  R58's clone-based Edit in the desktop UI. Fork and Copy are offered on every root text
  message; the latest sent message additionally offers Edit. R58's clone-based Edit remains only
  as the retained clone API's `compose_from_seq` option, which the desktop no longer calls.
  Phone and terminal retain their current action scope.

- **Provider quota recognition repair (implemented 2026-10-30):** R55/R57/A37/A39 extend
  terminal-RPC recognition and reset extraction for direct continuation at reset plus one minute.
  The operator replaced R56/A38's unshipped preliminary-check policy with a direct attempt,
  including a session reset reported beside a monthly spend cap. Existing unknown-reset checks
  and manual-intervention rules remain otherwise unchanged. No historical failure is rearmed.
  Settled 2026-11-07: a replayed native usage-limit refusal arrives as `errorKind:rate_limit`
  with the usage-limit sentence, so TS-04.R105 now lets that grammar decide for `rate_limit`,
  matching the pinned adapter's own `providerFailureCategory` ranking.
  Known gap: a refusal in a task-notification cycle of a turn held open for background
  subagents is dropped by both Claude ACP 0.59.0 and 0.85.1, which settle the turn as plain
  `end_turn` without failure metadata. The operator approved a managed-adapter patch on
  2026-11-07; TS-04.R86 defines the held-turn, same-cycle root failure carrier. PATH adapters
  remain unaffected; credentialed provider acceptance remains owed.

- **Quota reset fallback (design 2026-10-16):** R48–R51/A31–A34 extend the confirmed reset extraction
  and bounded recovery direction with the operator's preference for checks outside the interrupted
  conversation. The operator approved native archived Codex probe sessions under R51. Technical
  and acceptance scope was in the finished `quiet-quota-recovery` change (Git history).
  Investigation: [quota reset evidence](../../features/QUOTA-RESET-FALLBACK-2026-10-16.md).

- **Persona-free launch (implemented 2026-10-10):** R46–R47/A29–A30 are implemented by
  the finished `agents-without-a-persona-by-default` change (Git history).
  FS-04.R54–R55 own default selection, customization and upgrade preservation. CLI/API select
  `default` through their existing explicit-role contracts (`chuck default@<project>` or
  `POST /api/sessions` with `role:"default"`); omitted API roles and new CLI syntax are excluded.
  The 2026-10-10 follow-up adds R47/A30 and FS-04.R56–R57/FS-18.R20: invisible default,
  persona selection under Advanced and optional Chuck-awareness guidance. The ready change is
  revised for persona-configuration-only awareness: the user explicitly rejected a per-agent
  creation override. No persona remains aware, and existing agents retain their launch choice.

- **Group API replacement (shipped 2026-10-10):** FS-02.R75–R76 and TS-03.R57–R58 replace the
  dashboard's global Release group with project-scoped Stop group and Archive group. R21/R34's
  orphan cleanup, shared stop seam and all-member conflict guarantees continue under those routes;
  the old HTTP release route is removed. No new lifecycle path bypasses these claims.

- **Pipeline replacement:** FS-14.R74 (shipped 2026-09-13) replaced R33's historical
  pipeline-association wake veto with current ownership; R33 and A17 were reconciled on
  2026-09-28. TS-10.R28–R30 route waits and resumes
  through existing lifecycle seams; TS-10.R32 adds a generation/turn-guarded cancellation call for
  borrowed task turns. Normal identity, snapshot, archive, project and orphan checks remain.

- **Terminal support boundary.** Claude terminal launches
  receive model/directory/system-prompt flags, but that live CLI mapping is not credential-tested;
  Codex (and additional-backend) terminal launches are rejected (R15); and terminal agents cannot
  receive agent-to-agent messages. This avoids statusless or endlessly-nudged agents at the cost of
  advertised combinations. Reverse by verifying each CLI's hook/flag/MCP surfaces.
  Live Claude terminal flag mapping is a credential-gated acceptance (FS-07.A8).
- **Runtime-switch fallbacks.** Cross-backend context uses
  local transcript truncation rather than a live target-model summary; cancellation polls status for a
  hardcoded ~5 seconds before stopping; the live identity updates before the archived snapshot; and a
  switch on a stopped identity returns `409 agent_not_running`. These are user/API-visible
  interoperability choices.
- **Immediate/dialog-based UI.** Clone launches immediately with no confirmation under current R9;
  planned R36 preserves that interaction once its stable fork boundary is available. Rename and
  switch runtime use the application dialogs specified by
  R32/FS-12.R26; a disappeared
  terminal process becomes `done` not `error` (R18); and an invalid seeded project is explained after
  launch fails (R22, mitigated by the up-front cwd check).
- **Agent env inheritance by design.** Child agents inherit
  the full server environment minus each backend's stripped keys, so unrelated host credentials are
  visible to agents. Reverse by defining a per-backend env allowlist. (See TS-05.)
- **Real Codex chat resume is credential-gated (credential-gated acceptance).** Codex chat launch,
  turn, stop, and resume, and reconciling model/resume/hook behavior with real credentials, are
  acceptance gates (FS-09.A7) before a release claims that live-CLI compatibility.

## 7. Traceability

- **Quota interruption and continuation (R40–R45/A23–A27, implemented 2026-10-11):** provider
  failure normalization and exact turn settlement are in `internal/runtime/session_failure.go`,
  `internal/runtime/acpmap.go` and `internal/runtime/quota.go`; the bounded per-agent record and
  compare-and-swap operations are in `internal/state/quota.go`, `quota_admission.go`,
  `quota_controls.go`, `quota_owners.go`, `quota_projection.go`, `quota_notices.go`,
  `quota_success.go`, and `internal/state/schema.go`; owner settlement, dispatch, control and
  idempotent notice recovery are in `internal/server/quota_turn_settlement.go`, `quota_controls.go`,
  `quota_dispatch.go`, `quota_notice.go`, and `internal/server/config_handlers.go`; projections and controls are in
  `ui/src/components/agent/QuotaBanner.tsx`, `ui/src/components/chat/ChatPanel.tsx`,
  `ui/src/remote/AgentScreen.tsx`, and `ui/src/features/settings/QuotaContinuationEditor.tsx`.
  A28 remains the credentialed provider acceptance gate; supported providers currently expose no
  verified reset timestamp for scheduling.

- Launch compose + rollback: `internal/server/launch.go` (`composeLaunch`, `handleLaunch`),
  `lifecycle_start.go` (`startRuntimeClaimed`), `messaging_registration.go`
  (`teardownAgentRegistration`), `lifecycle_stop.go` (`reapOrphanRuntime`).
- Resume: `internal/server/resume.go` (`handleResume`, `resumeSession`, `claimResume`,
  `composeResumeSpec`).
- Wake on message: `internal/server/resume.go` (`wakeAgent`, `wakeCandidate`),
  `internal/server/sessions.go` (`handlePrompt`); `internal/server/wake_test.go`.
- Archive transition coordination: `internal/server/archive_gate.go`; `TestAgentArchiveClaimBlocksConcurrentResume`.
- Switch + rollback + matrix: `internal/server/switch.go` (`handleSwitchRuntime`,
  `validateSwitchTarget`), `lifecycle_switch.go` (`replaceClaimed`, `rollbackReplacement`), `internal/server/terminal.go` (`terminalSupported`).
- Stop/cancel/rename/clone + orphan reap: `internal/server/sessions.go`, `internal/server/groups.go`,
  `ui/src/components/grid/CardContextMenu.tsx`.
- CLI launch/resume forms: `internal/cli/launch.go` (`parseLaunch`, `runLaunch`).
- Crash/reconcile/done-vs-error: `internal/runtime/chat.go` (`onTransportClosed`),
  `internal/runtime/terminal/terminal.go` (`startWatcher`, `setDone`), `internal/runtime/reconcile.go`
  (`ReconcileStale`).
- Rewind Edit and cursor Fork from here (R63/R64, A45/A46): cursor capture and the rewind call in
  `internal/runtime/cursor.go`; the cursor fork in `internal/runtime/fork.go`; records in
  `internal/state/turn_cursors.go` and `internal/state/edits.go`; the transition, read-back and
  gates in `internal/server/edit_rewind.go`, `edit.go`, `clone.go` and `fork_point.go`; client
  eligibility in `ui/src/components/chat/forkActions.ts`. Fake-provider evidence:
  `internal/server/edit_rewind_test.go`, `edit_test.go`, `edit_interrupt_test.go`,
  `internal/runtime/cursor_test.go`, `internal/state/turn_cursors_test.go`.
- Desktop launch choices (R65, A47): `ui/src/features/launch/NewAgentModal.tsx` and
  `LaunchRuntimePicker.tsx`; `NewAgentModal.test.tsx`.
- Missing-FTS5 write degradation: `internal/index/indexer.go` (`ftsWritesAvailable`, metadata and
  turn-document write boundaries).
- Bug classes guarded: INV §2 (identity across resume/switch), §4 (orphan reaping / liveness), §6
  (LaunchSpec contract + capability honesty).
