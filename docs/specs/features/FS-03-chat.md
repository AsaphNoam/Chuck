# FS-03 — Live chat & permission flow

**Status:** Partial
**Code:** `internal/runtime/` (`chat.go`, `permission.go`, `event.go`), `internal/server/sessions.go`, `internal/transcript/`, `ui/src/components/chat/`, `ui/src/store/transcriptStore.ts`, `ui/src/api/sse.ts` · **Journeys:** J3, J4, J7
**Absorbed:** exact source mapping in the [phase archive manifest](../../archive/phases/README.md)

## 1. Purpose

Chuck gives each chat-interface agent a live conversation surface over the Agent Client
Protocol (ACP). A user can send a prompt, watch assistant text and tool activity stream, decide
permission requests, cancel work, and reopen the durable transcript after a reload, restart, stop,
or resume. This spec governs the user-visible chat panel, normalized transcript events, prompt and
cancel controls, and permission decisions. Agent lifecycle and runtime switching are governed by
FS-01; archive/search and inactive-session viewing by FS-05; terminal input by FS-07.

## 2. Behavior

Requirements are user- and API-observable. R-item numbering is continuous through §4.

### 2.1 Opening and reading a chat

- **R1.** Opening a chat-interface agent shows its name, its runtime identity (backend, model, and
  resolved effort — FS-01.R30), context usage, and a Transcript tab. For a running agent the runtime
  identity is an inline picker that can switch it (R23). The same surface also exposes the session's
  Files and Commands tabs (FS-05).
- **R2.** The Transcript renders normalized events in sequence: user prompts; assistant text as sanitized
  GitHub-flavored Markdown with syntax highlighting for language-tagged code and wrapping
  for all code blocks as in R145; tool calls as R108's one-line
  summaries with their results folded in, where input or a title the adapter supplies after the
  call first appears updates that call's line (TS-04.R98);
  unified file diffs; permission prompts; turn errors; turn boundaries; and backend-switch dividers.
  An unknown event remains inspectable as formatted JSON rather than disappearing.
- **R3.** The transcript follows new events while the reader remains at the bottom. Scrolling away
  suspends auto-follow and exposes **Jump to latest**, so streaming output does not take control of
  the reader's scroll position. Only scrolling toward older content leaves the bottom: a row whose
  height settles after render (a diagram, an image) keeps a reader at the bottom there, so an
  opened or reloaded transcript shows its latest content.
- **R4.** Consecutive `assistant_text` deltas are folded into one rendered response both while they
  arrive live and when a durable transcript is replayed. A `permission_resolved` event is folded
  into its matching `permission_request`, which then renders an **Approved**, **Denied**,
  **Cancelled**, or **Timed out** chip instead of active decision buttons. Explicit approval and
  auto-approval map to Approved; the other three runtime decisions retain their distinct outcome.
- **R5.** One malformed or unrenderable event is isolated by an event-level error boundary; the
  remainder of the transcript stays usable and the failed item displays a fallback.
- **R28.** Transcript text is selectable and copyable, and an active selection is visibly
  highlighted — including inside the user's own prompt bubble, whose highlight colour must differ
  from the bubble background so the selection remains visible there. This lets a reader copy any
  message content out of the panel. Every skin uses Chuck Core's highlight colour for selection.
- **R87 (implemented 2026-10-13) — File changes stay out of the conversation stream.** **Supersedes
  R2's diff clause.** Desktop chat, expanded dashboard chat and the phone conversation do not
  render `diff` events inline; archived transcripts and Think Tank rooms, which have no Files list,
  keep them (FS-05, FS-21). File
  changes remain in the Files list (FS-05.R20, R54): its **Diff** action reveals exactly that diff in the
  desktop transcript with its file heading and line-selection annotation (FS-05.R37, FS-13.R4), and
  the phone's **Open diff** card is unchanged (FS-20.R32). Capture, storage, tracking and
  annotation of diff events are unchanged.

### 2.2 Prompting and turn state

- **R6.** On an idle chat agent, submitting non-whitespace text through the composer calls
  `POST /api/sessions/{id}/prompt` with `{text}`. Enter submits and Shift+Enter inserts a newline.
  The accepted response is `202` with `{accepted:true, agent_id}`.
- **R7.** The composer clears its input on submission. For a sent prompt, the desktop shows a
  local bubble when the request is acknowledged if the sequenced `user_text` event has yet to
  arrive. The sequenced event joins the durable transcript and replaces any local bubble. If
  delivery fails, the composer shows an actionable error and restores the draft for retry.
- **R36.** Each chat composer keeps its exact non-empty unsent text as a separate draft for
  that `agent_id` in the current browser profile. Returning to the chat after navigating elsewhere,
  refreshing, or closing and reopening Chuck restores that draft. The draft is removed only
  when the prompt request is accepted, the person empties the composer, or the browser's Chuck
  site data is cleared; deleting the agent also removes its draft through the existing browser-side
  deletion event, while archiving does not. A rejected send keeps or restores the same draft for
  retry. Drafts do not expire, enter the transcript, reach an agent or server API, or sync to another
  browser profile or device. The browser retains at most the 20 most recently edited non-empty chat
  drafts; creating or editing another discards the least recently edited retained draft. Draft
  removal and restoration are scoped to the exact text a send submitted: a newer draft typed for the
  same agent while that send is still in flight is left untouched — it is not discarded when the
  earlier send is accepted, nor overwritten when the earlier send is rejected.
- **R8.** A prompt moves the agent synchronously to `busy`. ACP output is emitted as ordered
  transcript events and a final `turn_end`; successful completion returns the agent to `idle`,
  clears `busy_since`, and updates context usage (which also updates during the turn as the runtime
  receives it — FS-02.R26). A runtime/protocol failure emits an error and
  turn end, marks fatal crashes `error`, and removes the dead running process.
- **R9.** While the agent is `busy` or `waiting_input`, the Send control becomes Cancel.
  `POST /api/sessions/{id}/cancel` returns `202 {cancelled:true}` when it claims an active turn or
  pending permission, and `202 {cancelled:false}` when the agent is already idle. Cancellation
  resolves a pending permission without executing its tool and terminates the turn with reason
  `cancelled`; if the cooperative ACP cancel does not finish, the runtime escalates to process
  interrupt. If that escalation ends the process, the runtime removes its running row, marks the
  agent `error`, and emits a fatal process error that explicitly says the agent exited after ignoring
  cancellation; it does not report the outcome as an unrelated generic process exit. Resolving a
  pending permission records a `permission_resolved` (decision `cancelled`) on the live stream and
  in the durable transcript, so the prompt renders a resolved chip on both the live view and after
  reload instead of staying actionable.
- **R29.** While a chat agent is `busy`, the transcript shows a waiting indicator at its end so it is
  visible that a response is in progress and the turn is not stuck. The indicator clears when the
  agent leaves `busy` — on `turn_end`, on error, or when a permission request pauses it to
  `waiting_input` (where the pending prompt and Cancel control already convey the wait).

- **R48.** **Queue one follow-up while the agent is working.** A person may
  submit a chat message to a `busy` or `waiting_input` chat agent instead of being refused. Chuck
  holds it and sends it as an ordinary prompt when the current turn ends, so it becomes the next
  turn. At most one message is held per agent: submitting another **replaces** it, and the composer
  offers withdrawing it. The held message is visible at the end of the transcript as clearly pending
  — not yet sent, not yet seen by the agent — and it enters the durable transcript only when it is
  actually sent, so replay and search never contain a message the agent never received.

  Queueing promises delivery **after** the current turn, not inside it: it does not redirect work in
  progress. Redirecting is the separate, explicit action in R50. A person who wants to stop what is
  happening entirely still uses Cancel.

  Holding is Chuck's, not the provider's, so it behaves identically on every backend rather than
  only where an adapter happens to queue. **Only a person's chat message queues.** An agent-initiated
  prompt — a mail wake, a task assignment, a pipeline stage instruction — still fails closed when a
  turn is in flight, because those callers use that refusal to arbitrate (FS-06, FS-14, FS-16); a
  queue there would let a run continue past the gate that paused it.

  A message to an agent whose assigned work is **waiting** (for child work, or to resume) is
  accepted rather than refused (FS-14.R100): it is retained across restart and the composer clears
  immediately. The notice reads “Queued — it will be delivered when the agent's assignment continues.”
  R50 gives fast desktop delivery a brief chance to settle before showing it. That acknowledgment
  belongs to its own send and leaves once that message is delivered or leaves the queue, whichever
  is observed first; another message's delivery does not settle it. Leaving the queue is judged by
  any queue read started after the acceptance, so a message released or transferred before the
  first such read still settles; a read started before the acceptance, or one whose queued list
  was cut short, never does. Until it is delivered
  it shows at the end of the transcript, like a held message, labelled “Queued for the
  assignment’s next turn”; it is never shown under the composer. The assignment's own
  continuation delivers it, and only then does it enter the transcript. If that work ends first, the
  message is offered back through the ordinary not-delivered recovery rather than sent elsewhere.
- **R49.** The held message resolves on exactly three events. On **turn
  end** it is sent, and the ordinary busy progression follows. On **cancel** it is sent as the next
  turn, because cancelling is a deliberate "stop that, do this instead" and discarding the person's
  already-submitted correction is the opposite of what they asked for. On **stop, crash, or archive**
  there is no next turn: the message is released back into the composer as a draft when the composer
  is empty, and discarded when it is not — never overwriting text the person has since typed, the
  same rule R36 already applies to drafts racing an in-flight send. A text-only held message does not survive a
  dashboard restart; it is live state, not durable work. A browser reload rehydrates the hold from
  the still-running dashboard process, including its delivery sequence boundary, so the pending
  message and Withdraw remain available and a later stop can still release it to the composer.
  R84's implemented attachment-bearing exception retains an explicitly recoverable released copy;
  it never turns restart into automatic delivery or replaces a newer composer draft.
- **R90 (implemented 2026-10-16) — Withdraw returns the message for editing.** Withdrawing a
  text-only held message — from the desktop composer, the transcript's pending tail, or the phone —
  writes its text back into that agent's composer draft. An empty composer receives it unchanged;
  text typed since is kept after the withdrawn text and a blank line, so neither is lost. An
  attachment-bearing hold keeps R84's recovery offer instead, shown as soon as the withdrawal
  succeeds. A failed withdrawal changes no draft. The text kept is what the composer shows, even
  when browser storage could not save it. Overlapping withdrawals of one hold restore it once. If
  the recovery offer cannot be read after a successful withdrawal, the transcript says so and
  offers to load it again without repeating the withdrawal; a retry that fails again says so. A
  failed read that does not follow a confirmed withdrawal never claims one.

- **R50.** **Steer the turn that is running.** Beside Send, a chat agent
  whose runtime advertises steering offers **Steer**, which delivers the message into the in-flight
  turn immediately rather than holding it. The agent can act on it while it works — the point is
  redirecting an agent heading the wrong way, without discarding the turn as Cancel would. A steered
  message is not held: it reaches the agent at once and enters the transcript as an ordinary user
  message inside the running turn. Chuck records Steer before calling the provider and shows
  its delivery as unconfirmed until a response is recorded. Acceptance confirms the row,
  explicit refusal retracts it, and interruption before settlement leaves delivery uncertain.
  If the provider requests a separate prompt without consuming the Steer, the ordinary prompt
  path records the fallback turn.

  Send and Steer are two deliberate choices with two meanings, not one control with a fallback. Send
  is the safe default and is always present; Steer is offered only where the runtime advertises the
  capability, and never appears as a disabled or failing control elsewhere (FS-09.R26's
  explicit-capability rule). With the composer empty and a message already held, Steer delivers that
  held message immediately instead, so a person who queued and then changed their mind about waiting
  is not made to retype it.

  If assignment-queued input is the only pending input, the empty composer hides Steer. A new
  draft or a steerable runtime hold can still be steered under the rules above.

  While the event stream is reconnecting or down, Send and Steer are disabled and the composer
  says it is reconnecting and that sending resumes when the connection returns; when it returns,
  a send error left by the outage is cleared, and any unconfirmed send keeps its retry line.

  Steering is best-effort by nature and says so: a turn can end between the click and the delivery.
  When that happens the message is delivered as its own next turn rather than lost, and the person is
  told which of the two happened rather than left to infer it from the transcript. A message the
  runtime refuses — content the current model cannot accept — leaves the composer intact with the
  reason, and never silently downgrades to a queue. A refused Steer delivered nothing, so it adds no
  user message to the transcript, and a refused Steer of the held message leaves that message held
  exactly as it was, under the same identity, so the person can retry, withdraw, or let it send
  at turn end without reloading.

  On desktop, the outcome of an accepted Send or Steer — delivered into the running turn, sent as a
  new turn because that turn had ended, or queued for the assignment — is a toast that lasts three
  seconds and fades out, not a standing composer line that outlives what it describes. Errors and
  recovery prompts stay in the composer. For assignment queues only, wait 300 ms after acceptance
  before showing the desktop toast. Skip it if R48's matching delivery or complete queue read
  confirms the message has left by then, and remove it if that happens while it shows. Three seconds
  is its longest life, and a settled notice does not return. An incomplete read or another message's
  delivery cannot suppress or remove it. The notice belongs to the chat and request that were sent:
  leaving the chat or page does not cancel it. It names that chat and opens it. Verify with the
  waiting-assignment cases in `Composer.test.tsx`, the closed-chat delivery case in `sse.test.ts`
  and the resent withdrawn-text cases in `sharedDraft.test.ts`.
  The phone has no toast surface and keeps its immediate inline notice.

### 2.3 Streaming and recovery

- **R10.** Live transcript events arrive on the multiplexed `/api/events` Server-Sent Events (SSE)
  stream as `new_message` envelopes keyed by `agent_id`. Each runtime event carries a per-agent
  monotonic `seq`, event `type`, timestamp, and type-specific `data`; the UI normalizes that nested
  wire shape before rendering.
- **R11.** `GET /api/sessions/{id}/transcript` returns `{agent_id, events}` from the durable
  transcript. `since_seq` returns only later events; `include_meta=true` includes session metadata.
  Without it, each resume `session_meta` remains as a boundary carrying only `resumed_at`, so a
  reload fences the previous runtime's running background tasks as live delivery does.
  `events` is always an array. Unknown agents return `404`; a non-integer `since_seq` returns
  `422 validation`.
- **R12.** The chat panel fetches the transcript when opened and whenever its SSE connection
  reopens. If it detects a sequence gap for the currently-open agent, it refetches the authoritative
  transcript rather than appending a possibly incomplete delta stream. Permission decisions fold
  identically on live append and full replay.
- **R13.** Every accepted user prompt and runtime event delivered before a crash is appended to the
  per-agent transcript before it is published to the browser. A mid-turn crash therefore preserves
  both sides of the conversation plus already-delivered assistant/tool output for reload, archive,
  and later resume.

### 2.4 Permission decisions

- **R14.** When an ACP tool call requires approval and skip-permissions is false, Chuck emits a
  `permission_request`, sets the agent to `waiting_input`, and withholds the tool until the user
  chooses Approve or Deny, cancellation claims the turn, or the permission timeout expires.
- **R15.** Approve and Deny call `POST /api/sessions/{id}/permission` with `tool_call_id` and
  `decision`. Approve permits the selected ACP option and the tool may execute; Deny selects the
  rejection option and the tool does not execute. A successful response records
  `permission_resolved` in the transcript and returns the prompt to its resolved state.
- **R16.** Permission resolution is single-winner. Concurrent approve, deny, cancel, or timeout
  attempts cannot execute both outcomes. Re-deciding an already-resolved request returns `409`;
  an unknown/no-longer-pending tool call returns a typed failure rather than fabricating success.
- **R17.** An unanswered permission request auto-denies after the configured timeout, emits the
  error `permission timed out`, renders **Timed out**, and finishes the turn without executing the
  tool.
- **R18.** When the frozen launch policy enables skip-permissions, a permission request is recorded
  as auto-approved, the agent never enters `waiting_input`, and the tool proceeds without a user
  click. Resume and switch retain that frozen policy under FS-01.

- **R40** — Chuck's own actions never require a human approval. When a
  tool call names one of the actions Chuck itself exposes to its agents — `list_agents`,
  `send_message`, `check_messages`, `report_pipeline_stage_result`, `propose_pipeline_template`,
  `propose_pipeline_run`, `get_assigned_task`, `create_task`, `cancel_task`, `report_task_result`,
  `share_context`, `list_context_links`, `read_context_link`, `set_context_link_visibility`,
  `revoke_context_grant`, `read_agent_transcript`, `stop_agent`, `list_follow_ups`,
  `read_follow_up`, `create_follow_up`, `update_follow_up`, `read_think_tank`, or
  `submit_think_tank_turn` — the call proceeds immediately; `stop_agent`'s effect then waits on
  R91's separate host decision. The agent does not enter `waiting_input`
  for it, no approval is asked for, and no approval deadline can apply to it. This holds for every
  chat agent, whatever role or global `skip_permissions` policy was frozen at its launch, and it is
  the only category of tool that gains the treatment. Every other tool keeps R14's gate exactly as
  it is today — file reads and edits, shell commands, network fetches, and every provider- or
  user-configured MCP server — so the permission policy a person chose for their workspace is
  unchanged. The reason these actions are different is that they are Chuck's own control plane
  and carry no decision a person could make differently: each is reachable only across the loopback
  boundary with a per-agent credential Chuck minted for that agent's current generation, each is
  already authorized server-side against that agent's own identity, and none of them reads or writes
  a file, runs a command, or reaches the network. `create_task` is included even though it can cause
  a new agent to be launched: that agent appears on the dashboard, stays inside the existing
  delegation bound, and every tool it runs is gated normally.

- **R41** — An auto-allowed action is recorded, never hidden. It appears on the
  live stream and in the durable transcript with the same auto-approved shape a skip-permissions
  launch already produces (R18), so a reader can always tell which tool calls ran without a human
  decision and a run's history stays complete across reload, archive, and resume. Nothing reaches
  the agent differently: the same tool names, arguments, results, and refusal/retry classification
  apply (FS-17), and no agent-facing surface is added, removed, or renamed.

- **R42** — Identification fails closed. A tool call Chuck cannot
  positively identify as one of its own actions is gated under R14, exactly as today. An
  unrecognized name, a backend whose approval request does not name the tool, an identically named
  tool belonging to a different MCP server, and a malformed request all prompt rather than proceed.
  Chuck never infers the exemption from the fact that an agent belongs to a pipeline or a task,
  from the tool's declared category, or from the absence of arguments.

- **R44** — A permission outcome that did not execute its tool is written to
  the server log with the agent id, the tool name, and the decision. Denial, timeout where a
  deadline is configured, and cancellation each produce one entry. Today the only trace that a tool
  never ran is a generic error event inside that one agent's transcript, so a run stalled by a
  withheld tool cannot be diagnosed from the server log at all — the log records every HTTP request
  and every pipeline refusal, but not the decision that stopped the work.

- **R43** — A permission request that does need a human decision is held until
  one is made. By default it no longer auto-denies on a deadline: the agent stays `waiting_input`
  with the request pending and the tool unexecuted, and leaves that state only when a person
  approves or denies it, cancellation claims the turn, or the agent is stopped. Waiting executes
  nothing, so a person who steps away returns to a decision to make rather than to work that failed
  while they were gone. This supersedes R17's always-on deadline. An explicit approval deadline
  remains available for a deployment that wants the previous behavior, and when one is configured
  R17's timed-out resolution, `permission timed out` error, **Timed out** rendering, and turn
  completion are unchanged. A pending request survives a browser reload — reopening the chat shows
  it still pending with Approve and Deny live — and ends on server restart or agent stop exactly as
  it does today; holding it longer does not make it durable across a process end.

- **R91 — Peer Stop has a host-owned human gate.** FS-06.R41–R42's peer Stop
  request uses the familiar permission presentation and single-decision behavior, but Chuck owns
  the actual approval independently of any ACP request. R18's skip policy and R40's automatic
  Chuck-action approval never authorize the stop effect. The pending prompt identifies both agents
  and offers Approve once or Deny; no provider approval or agent assertion can resolve it. Its
  request, decision and actual operation result remain distinguishable on live and replayed
  transcripts. Verification is FS-06.A29–A31. This is the one exception to R40's blanket
  wording; existing actions retain their current policy.

### 2.5 Switching runtime from the chat header

- **R23.** For a running chat-interface agent, the header presents backend, model, and
  effort as inline selects populated from the backend catalog (FS-09), rather than static text. This
  is an additional entry point to the switch-runtime operation (FS-01.R13), complementing the
  dashboard Switch dialog (FS-01.R32); it does not change the interface (chat↔terminal), which stays
  in that dialog (FS-01.R15/R32). Choosing a backend resets model to that backend's default model and
  effort to that model's default effort; the effort select appears only for a model that declares
  efforts (FS-09.R37). A selection that differs from the agent's current runtime reveals an explicit
  **Switch** control; nothing is applied until it is activated. Activating it calls switch runtime
  with the chosen `{backend, model, effort}`, which preserves the conversation through native resume
  or a primer (FS-01.R13). A `no_change` (equal to current), rejected, or rolled-back switch
  (FS-01.R26) surfaces an actionable error and returns the picker to the agent's current runtime
  rather than presenting the unselected change as applied. **Effort's participation in this control
  is superseded by R47:** effort leaves the staged picker and applies on selection. The
  backend and model behavior above is unchanged.
- **R24.** When the agent is not running — a stopped or archived session viewed under
  FS-05 — the header shows the runtime identity as static text with no editable picker or Switch
  control, matching switch runtime's running-only rule (FS-01.R13/R26). If the agent's current
  backend or model is absent from the live catalog, the picker still shows the current identity and
  does not break; the **Switch** control stays gated on choosing a listed backend and model.
- **R27.** The chat header **Back** link targets the agent's project dashboard
  (`/project/<project>`) when that project is a current, non-archived catalog member, and otherwise
  the projects home (`/`). An agent naming a project the catalog no longer has (deleted or archived)
  never sends Back to an unavailable/archived route; it returns to the projects home instead.

- **R45.** For a running chat agent whose model declares fast-mode
  capability (FS-09.R50), the header presents a fast-mode toggle showing the agent's current fast
  mode. The toggle is **not** part of the staged runtime picker in R23: it is presented separately,
  it never contributes to the difference that reveals **Switch**, and it is never sent in a switch
  request (FS-09.R56). Activating it applies immediately through its own request rather than
  waiting for a further control, takes effect from the agent's next turn, and restarts no process
  and rebuilds no conversation. The toggle reports its own outcome: it shows that a change is being
  applied, confirms the new state on success, and on failure returns to the agent's actual fast mode
  with an actionable error rather than presenting the unapplied change as active. The applied value
  becomes the agent's stored fast mode, so resume, clone, and switch runtime carry it and the
  archive records it. Because fast mode trades increased provider usage for speed, the control names
  that trade in Chuck's own words rather than repeating a provider description — the pinned
  adapters disagree, one naming the usage cost and the other not. It does not interrupt with a
  confirmation: the change is one activation, immediately reversible, and affects only the turns
  taken while it is on.
- **R46.** The header states fast mode honestly in each case a person can
  reach. A model that declares no fast-mode capability shows no toggle at all. An agent that asked
  for fast mode at launch but whose live session did not offer it (FS-09.R55) shows fast mode off
  with the reason that this model does not offer it, so a request that was accepted at launch is
  never silently reported as active. A chat agent that is not running shows its fast mode as static
  text beside backend, model, and effort, matching R24. **Known limitation:** the toggle reports the
  fast mode Chuck applied and the person chose. The pinned Claude adapter can suspend fast mode
  on its own during a provider rate-limit cooldown and re-enable it when the cooldown clears, and
  Chuck does not yet consume the session update that reports this, so a suspended Claude agent
  still shows fast mode on. The pinned Codex adapter reports no fast-mode state back at all.

- **R47.** **Supersedes R23's effort clause.** For a running chat agent the
  header's effort select applies on selection rather than staging a change behind **Switch**. It
  reports its own outcome exactly as the fast-mode toggle does in R45 — in-flight while applying,
  the server's returned value as truth, and on failure a return to the agent's actual effort with an
  actionable error instead of a selection presented as applied — and the applied value becomes the
  agent's stored effort, so resume, clone, switch, and the archive carry it. The select still appears
  only for a model that declares efforts (FS-09.R37) and still resets when the backend or model
  changes, because both of those are staged changes that have not been applied yet.
  While one is staged, the select shows the staged model's default effort and is disabled; Switch
  sends only backend and model, so the new model starts at that default. Returning to the running
  model, by selection or **Discard**, shows the agent's actual effort again.

  The header therefore reads as two groups with two honest meanings: backend and model stage a
  change and reveal **Switch**, because changing them requires stopping and restarting the provider
  process; effort and fast mode apply immediately, because the providers accept both as ordinary
  session settings on a live session. A person who has learned "changes here need Switch" is not
  misled into pressing it for a setting that has already taken effect, and no one pays a process
  restart for a setting that does not need one.

  Switch runtime keeps accepting effort unchanged (FS-01.R30, FS-09.R56), so no API client changes
  and effort remains part of a direct API client's combined backend/model/effort switch. Using it to change *only*
  effort still restarts the process — more work than needed, retained deliberately rather than
  removed, because narrowing a shipped request field would be a compatibility break for no gain.

- **R62 (shipped 2026-09-26) — The agent header stays compact and exposes stable identity.** Agent name and
  the existing runtime/session controls share the left reading band instead of stacking into a
  separate tall block; Back remains first, context remains a quiet right-hand summary, and long
  names, staged changes, errors, and unavailable settings may wrap without hiding or reordering a
  control. Right-clicking the header opens the existing pointer-menu treatment with **Copy thread
  identity**, which copies the exact stable Chuck `agent_id`. A clipboard failure leaves the
  workspace usable and surfaces an actionable error.
  The same menu offers **Stop agent**, disabled when the agent is not running. It opens
  the existing stop confirmation and calls the normal stop endpoint (FS-01.R6), preserving
  the conversation and current page. Pending confirmation prevents duplicate requests;
  a failed stop keeps the dialog open with an error and permits retry.

- **R63 (shipped 2026-09-26) — Selected transcript text has an explicit Copy action.** When a person
  right-clicks a non-empty selection inside an annotatable transcript event, the existing context
  menu offers both **Copy selection** and **Annotate selection**. Copy writes the exact selected
  text without creating an annotation or changing the transcript; **Annotate selection** still
  stores the selection with surrounding whitespace trimmed. With no selection, the existing
  whole-event annotation action is unchanged; where annotations are disabled, the browser-native
  context menu remains available. A clipboard failure surfaces an actionable error.
- **R88 (implemented 2026-10-13) — Permission modes switch from the chat header.** For a running
  chat agent whose live session advertises permission modes (Claude: Manual, Accept Edits, Plan
  Mode, Don't Ask, Bypass Permissions where offered), the runtime band shows a **Permissions**
  choice listing exactly the advertised modes with the current one selected; each mode's provider
  description is its tooltip. Choosing a mode applies it to the live session immediately, without
  restart, and the selection follows what the provider reports. A turn that moves the mode itself
  (leaving plan mode) is reflected after the next agent state change. A delayed read started before
  a successful change cannot replace the confirmation. A refused or ignored change
  restores the reported mode and shows its reason inline. While a change is pending the control
  ignores further input and keeps keyboard focus, which also stays put after success or refusal.
  The control is absent for a session
  that advertises no modes, a stopped agent, terminal agents, and the phone. The mode is not
  persisted: a resume, runtime switch or relaunch starts in the provider's default. A mode that
  skips provider prompts means Chuck receives no permission request to show (R15); Chuck's own
  `skip_permissions` gate is unchanged (TS-03.R70, TS-04.R92).
- **R89 (implemented 2026-10-15) — A stopped agent's header offers Resume and names an error
  stop.** Whenever the agent is not running, the chat header offers **Resume**, which calls the
  same `POST /api/sessions/{id}/resume` as the card menu (FS-02.R28) and surfaces a rejection as
  a toast. An agent stopped with status `error` (R8: crash, kill, failed switch) shows an **Error**
  badge instead of **Stopped**, and below the header "Stopped on error: <status.detail>." followed
  by "Send a message or Resume to restart it." ("Resume to restart it." for a terminal agent). A
  fatal exit with no stderr records the detail `process exited`, so the error text is never blank.

### 2.6 Composer file and ACP command autocomplete

- **R30.** Typing `@` in the composer at a word boundary — the start of the input or
  immediately after whitespace — opens a file picker anchored to the composer. The text typed after
  `@` up to the next whitespace is the query; the picker lists matching files from the agent's
  session working directory, ranked, and capped at a bounded result count. An empty query lists a
  bounded initial list from that directory. `@` typed inside a word (`user@example.com`) does not open
  the picker. Files are listed; directories are not offered as entries.
- **R31.** While the picker is open, ↑/↓ move the highlighted entry, Enter or Tab accepts
  it, and Escape dismisses it. Accepting replaces the typed `@query` with `@` followed by the file's
  path relative to the session working directory, then a trailing space. The result is ordinary
  composer text: it is submitted exactly as displayed, is recorded verbatim in the durable
  `user_text` event, and requires no change to the prompt request contract (R6) — Chuck sends no
  structured attachment and embeds no file contents. Enter accepts the highlighted entry only while
  the picker is open; with the picker closed Enter submits per R6, and Shift+Enter always inserts a
  newline.
- **R32.** Autocomplete never blocks, delays, or fails a prompt. If the working directory
  is absent or unreadable, file search fails, no ACP command list has arrived, or nothing matches,
  the applicable picker shows an empty or unavailable state and dismisses on Escape or continued
  typing, while the composer keeps accepting and submitting text exactly as it does without this
  feature. An inserted file mention is plain text, so a file later moved or deleted neither
  invalidates the draft nor blocks the send.
- **R33.** Typing `#` or `/` at a word boundary opens a command picker anchored to the composer.
  Typing `@` also offers commands/skills after the existing file and participant results, under a
  **Commands** heading; unavailable file results do not hide available commands or vice versa.
  These triggers work in agent and Think Tank composers. The text after the trigger up to the
  next whitespace filters the complete command/skill list most recently
  advertised by the running chat agent over ACP `available_commands_update`; entries show the
  advertised name and description and, when present, the input hint. Each later ACP update replaces
  the prior live-session list. Accepting replaces the trigger and query with `/` followed by the advertised name
  and a trailing space: a Codex skill advertised as `$review` therefore inserts `/$review `. The
  inserted command is ordinary composer text and is submitted and recorded exactly as displayed.
  Chuck neither invents commands nor attempts to classify a provider's entries as skills.
  Sending an advertised command runs it, wherever the message is delivered: peer mail is never
  attached to it, and a command queued while the agent's assignment waits runs first, followed by
  that assignment's continuation unless the person cancels or the command fails (TS-04.R24).

### 2.7 Diagram rendering

- **R37**. A fenced code block tagged `mermaid` inside an assistant message renders as a
  diagram in place of the code block, themed from the core presentation values so it reads correctly
  under Core and every built-in skin (TS-08.R40), including when appearance changes while the
  transcript stays open. Because a partially streamed block is not valid
  diagram source, the block renders as the ordinary syntax-highlighted code block (R2) until its
  fence closes, and only then becomes a diagram; the reader therefore never sees a diagram flicker
  or error mid-stream. Once rendered, unrelated transcript state changes such as scrolling do not
  remount or regenerate it. The diagram uses the available transcript width with a bounded height,
  so compact source does not collapse to a tiny intrinsic canvas and wide source remains contained
  by the chat surface. Each rendered diagram offers a control that shows its original source and
  returns to the diagram. Diagram rendering is presentation only: it changes no durable event, no
  sequence, no fold boundary (R4), and no archived or searched content, so the same message replays
  identically after a reload and renders identically in an archived transcript (FS-05.R14).
  Rendering applies only to assistant text. Tool calls, tool results, diffs, user prompts, and
  annotations are unchanged, and Chuck neither authors, edits, exports, nor downloads diagrams.

### 2.8 Chat panes on the dashboard

- **R39**. A chat-interface agent's dashboard card can hold a chat pane
  expanded in place (FS-02.R46). Inside that pane the reading, prompting, cancellation, permission,
  autocomplete, draft, and diagram behavior is exactly this spec's: R2–R5, R7–R9, R12, R14–R18,
  R28–R33, R35–R38 all apply to a pane as written for the agent screen, with the pane's own
  transcript scroll region satisfying R3. The pane deliberately carries less than the screen: it
  presents the agent's name and live state, its transcript, and its composer, and it does not
  present the Files, Commands, or Terminal tabs, the context meter, or the inline runtime picker
  (R23). The agent's name in the pane header links to `/agent/:id`, whose behavior — including its
  opening tab (`initialTab`) and its **Back** target (R27) — is unchanged. Live delivery is no
  longer scoped to one agent: R10's stream feeds every open pane and the agent screen together, and
  R12's open-time fetch, reconnect refetch, and sequence-gap refetch apply per open surface, so a
  pane that missed events recovers its own authoritative transcript without disturbing the others.
  Recovery is ordered, not merely issued: a transcript response never removes an event already
  delivered and displayed, and never returns a resolved permission chip to an undecided prompt,
  however long that response took to arrive relative to the live stream. This closes, for panes and
  for the agent screen alike, the overlapping-refetch ordering gap this spec records in §6 — a gap
  that today can only regress one surface but that four concurrent panes would make four times as
  reachable (TS-03.R31).


### 2.9 Opening a file from the conversation

- **R51** — **A file link an agent wrote opens the file.** In assistant
  Markdown, a link whose target is a local filesystem path — relative
  (`internal/state/messages.go`), absolute, or `file://`, optionally suffixed `:line`,
  `:line:col`, or a `:start-end` range cited by its start line — opens that file in Chuck's file
  viewer (R52) instead of navigating the browser. A Markdown link destination is a URL reference,
  so its percent-escapes are decoded once: `notes%20file.txt` opens `notes file.txt`. An invalid
  escape stays as written, and a path from a file list or tab is never decoded.
  Today such a link is an ordinary relative anchor, so activating it leaves the agent screen, fails
  to resolve as an application route, and lands on the dashboard after a full reload, losing the
  reader's place in the conversation; that is the defect this closes. `http`, `https`, and `mailto`
  links are untouched. Chuck adds no path detection over plain transcript text: a path an agent
  mentions without marking it as a link stays text, so the product never invents a link that
  resolves to nothing. Link handling is presentation of an existing event — it changes no durable
  event, no sequence, no fold boundary (R4), and no annotation target (FS-13.R4), so a message
  replays identically after a reload and in an archived transcript (FS-05.R14).
- **R52** — **The viewer is read-only and holds one file.** Its header
  names the file by its path relative to the session working directory and offers **Reload** and
  **Close**. Its body shows the file's text with line numbers and the same syntax highlighting the
  transcript applies to fenced code (R2). A link carrying a line anchor scrolls that line into view
  and marks it, so a cited line is found rather than hunted for. A Markdown file additionally offers
  **Rendered** and **Source**; the rendered form uses the same sanitized Markdown and diagram
  rendering an assistant message uses (R20, R37, R38) and gains no capability beyond it; a relative
  link inside a rendered file is relative to that file's own directory, as in ordinary Markdown, and
  a link that climbs above the working directory still reaches R55's refusal. Opening
  another file replaces the open one: there is one panel, with no tabs and no history. Content is
  read when the file is opened and when **Reload** is chosen — Chuck does not watch or poll the
  file — so the panel states when its content was read, and a file the agent rewrites afterwards
  keeps showing the earlier read until it is reloaded. The viewer never writes, creates, renames,
  deletes, downloads, or runs anything, and offers no directory browsing.
  Valid, complete JSON additionally opens in a two-space **Formatted** view, with **Source**
  preserving exact text and source line citations; malformed or truncated JSON stays Source.
  Code backgrounds fit short listings and scroll locally for wide listings. PNG, JPEG, WebP
  and GIF files display an aspect-preserving image preview instead of source text, with Reload
  and a readable failure state. Image validation and limits are the existing attachment rules.
  Local file links offer **Copy path** on right-click alongside applicable selection and
  annotation actions. It copies the path without a line suffix, resolved relative to the open
  document for rendered-file links; clipboard failures use the existing Copy failed feedback.
- **R53** — **The viewer sits beside the transcript, never inside it.**
  While a file is open on the agent screen or the archived-agent screen, the viewer is a full-height
  column along the **left** edge of the transcript region and the transcript reflows into the
  remaining width instead of being overlapped; no file content is ever inserted into the
  conversation. When the surrounding region has room, the screen's bounded content width relaxes
  while the viewer is open, so the column occupies width that is empty today and the transcript
  keeps its reading measure; when it does not, the column takes width from the transcript. The left
  edge is deliberate: FS-13.R20's annotation tray docks on the right, so a docked tray and an open
  file can be present at once without contending for the same track. Width follows the transcript
  region itself rather than the browser window, exactly as FS-13.R20 does. In an expanded dashboard
  chat pane (R39, FS-02.R55) no viewer opens — the pane is one grid column wide and deliberately
  carries less than the screen — and a file link there opens the agent screen with that file already
  showing, which is the pane's existing route to the full surface.
- **R54** — **The open file is part of the screen's address.** Opening a
  file sets `?file=` (the path relative to the session working directory) and, when a line was
  cited, `?fileLine=`, on the agent or archived-agent route beside the existing `?tab=` (R27).
  Closing the viewer clears them. The consequences are intended: reloading reopens the same file,
  browser Back closes it, and the address can be handed to another browser on the same machine.
  These parameters only request an open and confer nothing — every read is authorized server-side
  against that agent's own recorded working directory (R55), so a hand-edited parameter cannot widen
  what is readable. A parameter that cannot be resolved opens the viewer in its stated-refusal form
  rather than failing silently, and never blocks the transcript.
- **R55** — **Reads are confined, and every refusal is stated.** A file is
  readable only inside the working directory recorded for that agent's session — the same
  containment R34 already applies to composer file search — so no link, however written, reads a
  path outside it, and a symlink leading out of that directory is refused. A path that resolves
  outside the directory is refused on its form before any file is opened, so the viewer cannot be
  used to test whether a file exists elsewhere on the machine. `.git` is excluded. Files Git ignores
  **are** readable: an agent that wrote a generated file or a log and linked to it produces a link
  that works, with the same reach the agent itself already had and with the person doing the
  clicking. The viewer names the reason for each refusal in its own surface, leaving the transcript
  readable: a path outside the working directory, a file that no longer exists, a recorded working
  directory that is gone (as a long-archived session's may be), a directory rather than a file,
  content that is neither text nor an R52-supported image, and a file whose beginning is shown because it exceeds the read limit —
  labelled as a partial read rather than presented as the whole file. A stopped or archived agent
  reads from its recorded working directory exactly as a running one does, because reading back
  through what an agent did is when these links matter most. Nothing here is durable: no database
  row, transcript event, archive content, search document, or browser-stored value is added, and no
  agent-facing surface changes — an agent cannot open the viewer, be shown it, or learn it exists.

- **R64 (shipped 2026-09-30) — Conversation file reads are unrestricted by project roots.** This supersedes
  R55's working-directory and `.git` containment when it ships. A local filesystem link may name
  any regular UTF-8 file or R52-supported image the Chuck process can read, including a file outside every configured
  project or `add_dirs`, a path reached through a symlink, and a file inside `.git`. Relative paths
  still resolve from the session's recorded working directory; absolute and local `file://` paths need no
  session-root authorization. The viewer shows the normalized path spelling used for the read —
  absolute for an absolute or local `file://` link and workspace-relative for a relative link — and keeps it in
  `?file=` so reload and browser history still work, and reads only on open or explicit **Reload**.
  A hand-edited local request has the same reach as a clicked agent-authored link: no confirmation
  or transcript-origin check is added. The read stays bounded and read-only; missing or
  unreadable files, directories, sockets, FIFOs, other non-regular files, and unsupported binary content keep
  their stated refusals, while an oversized text file keeps its labelled partial result. Composer
  file search remains working-directory-confined under R34, no directory browsing or path
  discovery is added, no remote-control route gains file-reading authority, and no file content or
  access history becomes durable Chuck state.

- **R65 (shipped 2026-09-30) — Loaded file text joins the existing annotation interaction.** In a live or
  archived chat session, selecting text in the file viewer and right-clicking offers **Copy
  selection** and **Annotate selection** through the same context-menu behavior as a transcript
  selection (FS-13.R19/R25). Annotating adds a draft to that session's existing pending tray; it
  does not create a file-specific tray or delivery flow. In source mode the draft names the file
  and the contiguous 1-based line range containing the exact selected excerpt. In rendered
  Markdown the draft names the file and excerpt without claiming a source-line range. There is no
  whole-file annotation action: without a non-whitespace selection, the viewer keeps the browser's
  native context menu. The file viewer remains the left column and the shared pending tray remains
  the right column, so both can stay open around the transcript without overlaying each other when
  the region has room.

- **R56 — A steer that loses the active turn remains host-owned.** If the
  adapter handles a Steer request after no provider turn is still active, it returns a
  no-consumption `promptRequired` outcome instead of launching a detached turn. Chuck then sends
  the unchanged message through the ordinary prompt path exactly once, so the normal busy,
  waiting, cancellation, and terminal lifecycle applies and the public outcome remains `new_turn`.
  Chuck never retries `startedNewTurn`: that outcome means the adapter may already have consumed
  the message. Steer remains available wherever the runtime advertises it; an advertised adapter
  must provide this host-owned fallback before the planned behavior ships.

### 2.10 Runtime-native activity

- **R57** — A runtime-advertised reasoning stream appears live in chronological order
  beside the assistant turn under one compact **Thinking** disclosure, collapsed by default. Opening
  it reveals the text received so far and continues streaming without moving or duplicating the
  surrounding transcript. Reasoning is ephemeral: Chuck does not append it to the transcript,
  database, archive, search index, annotations, context references or clone history, and it is gone
  after reload or reopening. The same rule applies to reasoning emitted by a native child session.
- **R58** — When both sides negotiate native subagent sessions, each provider child is
  shown as a nested, expandable activity stream within its immediate parent conversation. It names
  the child when the runtime supplies a name and shows its lifecycle, assistant output, tool calls,
  tool results, diffs, permissions and terminal outcome using the ordinary normalized renderers.
  Durable child events are retained in the parent transcript and replay with the same nesting; they
  do not create Chuck agents, dashboard cards, durable tasks, pipeline stages, independent
  archive rows or separate search identities. Child permissions remain actionable from the parent
  conversation and identify the child that requested them. Root Cancel and Stop keep their existing
  whole-turn/session authority; Chuck offers no targeted child stop or close that the negotiated
  capability does not provide. A loaded child whose provider history cannot prove an outcome is
  shown as `disconnected`, not failed; it remains inspectable but has no live control.
- **R59** — When a runtime advertises background-task control, a command that continues
  after its initiating tool call appears in a compact **Background tasks** activity list associated
  with that conversation and, for a native child command, that child. Each row names the command
  when available, identifies its related tool call, and shows `running`, `completed`, `failed` or
  `stopped`; command output remains in the related tool call and is not duplicated. A running row
  offers targeted **Stop**. Accepted stop waits for the runtime's terminal lifecycle update before
  claiming the task stopped; a refusal or transport failure preserves the last state and gives a
  retryable error. Lifecycle events are durable and replay in live and archived transcripts. A
  provider restart may terminally stop or fail old tasks, exactly as reported by the runtime.
  Background tasks never become Chuck durable tasks, pipeline work or terminal-interface tabs.
  R107 replaces this list's presentation with a running indicator.
- **R60** — Tool calls prefer the runtime's canonical tool name and retain the existing
  bounded title/kind fallback when no name is supplied. The canonical name flows through permission
  identity, transcript rendering, command/file tracking and diagnostic logs without changing the
  provider's arguments or result. A runtime that improves load/fork pagination, MCP elicitation
  completion or ordinary diff emission requires no provider-specific UI path: Chuck consumes
  the same normalized history, permission and diff contracts and must not duplicate replayed events
  or leave a completed elicitation pending.
- **R61** — Plan updates remain deliberately ignored. Supporting them
  requires a distinct normalized state, retention and presentation contract; their availability in
  ACP is recorded as a future product option rather than treated as a protocol limitation.

- **R66** — The live agent screen's context meter uses FS-02.R62's shared exact-token
  reading when both current tokens and context-window size are known, placing the unabridged
  **used / total tokens** figure beside its existing percentage. When raw counts are unavailable it
  retains the percentage-only label. This changes neither the runtime controls nor transcript and
  archive retention.
- **R67** — **A steer during a running tool can background that tool.** When the
  runtime reports that a Steer moved the in-flight foreground tool call (for example a command or
  subagent) to the background instead of aborting it, the tool call stays in the transcript, is
  marked as continuing in the background, and appears as an R59 background task with the same
  status, output and targeted Stop. The steered message joins the turn as R50 describes. Chuck does
  not cancel, retry or re-run the tool itself, and a runtime that aborts the tool instead keeps
  today's behavior. This adds no new control.
- **R68** — **Agent notices appear as compact transcript rows.** A runtime advisory
  notice — for example a warning about configuration, quota or a degraded feature — renders in the
  transcript as one compact row with its severity (`info` or `warning`; anything else reads as
  `info`), a short title and optional description, visually distinct from agent messages. Notices
  are durable transcript entries: they replay in live, archived and phone transcripts in their
  original order. They do not change the agent's state, raise notifications or toasts, count as
  agent replies, or enter search snippets as agent text. A runtime that sends advisories as ordinary
  message text keeps rendering them as text; Chuck does not reinterpret message text as notices.


- **R69** — While a normal agent's active turn belongs to a Think Tank, its individual
  conversation view identifies that room/turn so ordinary Send and Steer remain understandable.
  Normal Steer retains R50's capability, delivery, fallback and refusal behavior under FS-21.R33.
  Its instruction remains in the agent's private conversation, while the resulting room contribution
  is attributed and accounted for in the room. Private Send remains distinct from Steer and does
  not automatically pause the room under FS-21.R28. This does not merge the room with the provider
  conversation or add a shared provider identity.

- **R70** — `read_think_tank` and `submit_think_tank_turn` join R40–R41's own-action
  approval exemption and recorded activity through the authoritative registry. Their membership,
  floor and disposition permissions are enforced server-side under FS-21.R38. The other tool
  families and their chosen permission policy remain unchanged; R40's listed inventory grows by
  these two actions rather than introducing a separate approval bypass.

- **R71** — Individual participant/judge conversations use FS-21.R45's compact room
  cue and Think Tank tab beside Files/Commands, retaining the normal agent header, transcript,
  private composer and Send/Steer behavior. Full goal/membership navigation belongs in that tab,
  not a large banner before the first message. Associated room titles and states remain discoverable
  between turns and after completion; deleted sources retain attribution without dead chat links.
- **R72** — FS-21.R50's successfully committed synthesis is a readable, attributed
  source-linked result in the judge's ordinary live/replayed/archived chat. It preserves exact
  submitted text and ordinary history retention independently of subsequent room deletion; it
  is not an inferred assistant turn or an import into participant conversations.

- **R73 — Live thoughts start open.** Supersedes only R57's collapsed-by-default
  behavior and A39's default-state assertion. Provider-exposed root/child thoughts start expanded
  while their turn is running. Each Thinking disclosure opens and closes on its own: a person's
  manual collapse holds for later chunks of that span until they reopen it, and other spans keep
  their own state (operator request 2026-11-30, superseding the shared turn-and-scope collapse).
  A new turn starts open again. A native child's terminal outcome closes that child's thought detail; root completion
  closes all remaining detail. Permission waiting is part of the running turn, not completion.
  R57's ephemeral retention and exclusions remain unchanged; missing thoughts create no placeholder.
- **R74 — Completed turns leave the answer prominent.** At success, cancellation or
  failure, one compact **Show activity** disclosure per root turn starts closed and contains
  thoughts still available in memory, tool calls/results and their diffs, completed native-child
  activity, and intermediate root assistant passages. User input, including in-turn Steer,
  and the last root assistant passage remain visible in chronological order, as does the terminal
  outcome. Since the current provider transcript supplies no final/intermediate message marker,
  the last contiguous assistant passage is the visible response; do not infer finality from its
  wording or split already-merged text by guesswork. Cancellation/failure labels that response
  partial rather than successful/final. The outcome names how the turn ended — Cancelled, Failed,
  Quota reached, Stopped at the token limit, Stopped at the request limit, Refused or Agent
  exited — identically on desktop and phone, live and after reload (R117); an ending Chuck
  cannot identify claims no outcome. A turn with no assistant response keeps its outcome and
  inspectable activity. This supersedes R26's uninterrupted-run-only grouping at the completed
  turn level; original event order and individual tool inspection survive inside activity.
- **R75 — Activity stays under the person's control.** Completed activity can be
  opened and closed by pointer or keyboard, with its available thoughts, messages, tools and diffs
  inspectable using their ordinary controls. At that turn's terminal transition, thought/tool
  disclosures reset closed even if manually opened during execution. Completing a newer turn
  does not close older activity the person reopened. Choices survive rerenders and updates within
  the mounted transcript; reopening/reloading the surface starts completed turns closed. No new
  saved preference, global collapse control or configurable default is introduced. Collapse
  preserves a usable reading position; focus inside automatically hidden content moves to its
  disclosure rather than disappearing, and bottom-follow remains useful for the visible response.
- **R76 — Attention remains visible.** Pending root/child approvals remain visible
  and actionable outside collapsed activity. Turn errors and cancellation/interruption outcomes
  stay visible; detailed failed-tool output remains inspectable inside activity. Background work
  still running after a turn ends retains R59's visible status and authorized Stop control; turn
  completion does not claim it completed or stop it. An incomplete historical turn without a
  proven terminal boundary is not labelled successfully completed or silently assigned a final
  answer. Later input cannot retroactively hide its pending approval or invent its outcome.
- **R77 — The same compact history works across chat surfaces.** Full agent chat,
  dashboard chat panes, read-only archive and phone chat use the same turn/disclosure semantics
  for the content each surface supports, including existing completed history after reload.
  Think Tank activity for a live or unfinished attempt may reuse the projection within its attempt boundary;
  canonical room contributions and judge synthesis remain visible room messages under FS-21.
  Opening activity preserves original attribution, copy/file and annotation actions where allowed.
  This is presentation only: durable transcript/API content, search, provider context, clone data,
  permission authority and reasoning retention remain unchanged. Thoughts never reappear from
  durable history or leave empty controls when unavailable.

### 2.11 Web links, tables and chat tabs

- **R78 — Web links keep the conversation open.** In rendered chat Markdown,
  activating an HTTP(S) link, including a protocol-relative web link, opens its destination in
  a new browser tab. Right-click offers **Open in new tab** and **Copy link**; Copy link copies
  the destination rather than its label. Annotation handling cannot replace these link actions;
  existing selection-copy and annotation actions remain available. Keyboard activation and
  normal browser modifier/middle-click behavior remain usable. Clipboard failure shows the
  existing Copy failed feedback. Local-file links retain R51–R55's viewer behavior; fragments
  and mail links retain existing behavior. No action sends agent input or changes the transcript.
- **R79 — Markdown tables are readable.** Rendered GFM tables have faint horizontal
  separators between rows, a clear header boundary and increased horizontal cell padding.
  Preserve column alignment and selectable content. Wide tables scroll inside their reading
  surface without page overflow, clipping or unreadable column compression. Apply this in full
  chat, expanded panes, archived chat and the shared rendered-Markdown file viewer across all
  three desktop appearances. The phone uses Core only, as specified by FS-20.R16 and TS-08.R73.
  Source Markdown stays unchanged; no table editing, sorting or
  new Markdown dialect is introduced.
- **R80 — Commands leaves the agent conversation tabs.** Full chat and expanded panes
  no longer offer Commands; Transcript, Files and conditional Think Tank and Terminal remain.
  The phone follows FS-20.R42. An existing `?tab=commands` chat link opens Transcript instead
  of an empty view. This supersedes only R1's Commands-tab promise. Command activity
  remains inspectable in transcript activity; FS-05.R40 preserves capture, tracking endpoints,
  archive counts and stored history. No replacement command-history screen is added.

- **R92 — Files have a contained, readable document surface.** Rendered Markdown in
  the shared file viewer has clear paragraph, heading, list and blockquote spacing, with body
  text at the ordinary chat reading size. Prose, links and inline code wrap within the available
  document width. Untagged code blocks use the block's text and background colors and wrap
  by default, including long paths, preserving whitespace and the original text when copied.
  R145 extends wrapping to language-tagged fences and adds block controls.
  Wide tables, code and diagrams stay within their own bounded surfaces;
  horizontal scrolling is local to content that needs it, never the whole document or page.
  Focused prose uses a comfortable reading measure while technical blocks may use the reader's
  available width. The file path remains discoverable in full and actions remain reachable at
  narrow widths. These treatments apply in the shared viewer, including its existing room use.
- **R93 — Adjacent file, conversation and annotations share adjustable space.** On
  desktop live and archived agent pages, the reader remains left of the conversation and pending
  annotations remain right. Opening a file initially gives it roughly half of the space left
  after a docked annotation tray. A visible divider resizes file versus conversation; a second
  divider resizes an expanded docked tray versus conversation. Both support pointer dragging
  and keyboard adjustment, enforce useful minimum widths, and offer reset to the initial split.
  Collapsing or removing annotations gives space back to file and conversation without losing
  the chosen split between them. Resizing the window clamps the displayed widths to available
  space without changing the requested proportions. When all three useful minimums cannot fit,
  the tray uses its bounded overlay over the conversation, leaving the file unobscured, rather
  than squeezing three unusable columns. Opening a file never automatically opens a modal.
  This supersedes R53/R65 and FS-12.R61 only for width allocation, and refines FS-13.R20's docking
  threshold to require room for the visible reading surfaces. Dashboard links still open the
  full agent page rather than adding a viewer to its embedded pane.
- **R94 — Focus file temporarily gives the document the workspace.** The adjacent
  reader offers **Focus file**, opening a viewport-fitted modal with the current file, path,
  Rendered/Source choice, read timestamp, partial-read notice and Reload. The conversation remains
  mounted and continues receiving events underneath; its controls are inert while the modal is
  open. The same session's pending annotations are accessible in the modal, alongside the file
  when there is room and through a collapsed count control otherwise. Creating, editing and
  sending annotations works there through the existing shared tray, including archived-session
  target restrictions; no second draft collection is created. **Return to chat**, Escape, or a
  backdrop click restores the adjacent reader; **Close file** closes the reader entirely. An
  inner menu consumes Escape before the modal. Focus stays inside the modal and returns to its
  invoking control (or the conversation if the file was closed).
- **R95 — Resizing and focus preserve the reading task.** Entering/leaving focus,
  resizing or collapsing annotations retains the same loaded file snapshot, selected display
  mode, approximate reading location, transcript scroll/follow state, composer draft and pending
  annotation instructions. Those actions do not read the file again, send a prompt or create an
  event. Each Rendered/Source mode retains its own reading position for the current file; initial
  source navigation still honors a cited line. Switching display modes does not promise mapped
  source-to-rendered scroll synchronization. A different file replaces the current file in the
  chosen presentation, resets its positions, and keeps point-in-time annotation drafts. Reload
  remains explicit and loading/refusal/partial states remain readable in either presentation.
- **R96 — Reader layout changes stay local and bounded.** Divider choices last for
  the open workspace and carry across file replacements there; a reload or leaving that workspace
  restores default sizing and the adjacent form. Existing file/line URL parameters retain R54's
  open-file behavior, and focus adds no history entry. No new browser-stored preference, durable
  file contents, access history, agent/API surface, file-reading authority or annotation retention
  is added. R64's actual local read authority and explicit read semantics remain authoritative.
  Editing, file tabs/history, directory browsing, outline, in-file search, a new phone reader,
  and changes to the Think Tank room layout are excluded.
- **R97 — Reader controls use intentional English copy.** New reader labels,
  accessible names, tooltips and authored status/error messages follow the application's English
  vocabulary. Do not introduce stray Chinese characters or use arbitrary text glyphs as action
  icons; reuse the existing icon construction with English accessible names. This governs
  Chuck-authored interface text, not file contents, paths, agent names or captured excerpts,
  whose original Unicode text remains intact.

### 2.12 Moving between a project's agents

- **R98 — The agent page switches directly to the project's running agents.** On a
  live `/agent/:id` page, the breadcrumb row lists the agent's project siblings as one-click
  entries: every non-archived agent with the same project id whose `running` value is true,
  plus the current agent, which is always present and marked current even when it has stopped.
  Each entry shows the agent's name and its FS-02.R3 live state; `waiting_input` and `error`
  entries carry the same attention emphasis as their dashboard cards. Entries follow the project
  dashboard's card order (FS-02.R45) and never re-sort while the page is open except when
  membership changes; a state change alone moves nothing. Membership and state update from the
  existing hydrated projection without a refresh: an agent that starts joins, and one that stops
  or is archived leaves. Selecting an entry opens that agent's page exactly as opening its
  dashboard card does; the current entry is not a link. At most five entries are directly
  visible; the current agent is always among them, replacing the fifth when it would fall
  outside, and the rest sit under a `+n` control that names the hidden count and opens
  keyboard-accessible navigation to each hidden agent. When no other running agent shares the
  project, the breadcrumb is unchanged. Back (R27), archived pages, Think
  Tank rooms, the dashboard, the phone companion and every API are unchanged; stopped siblings
  are reached through the project dashboard as before (operator decision 2026-10-18).

**R99 — Conversation history has one commit boundary.** TS-01.R39 orders live,
annotation, notice and lifecycle-marker events through one conversation owner. Only complete
canonical records with their required sync are presented as retained history; derived indexing
failure is reported separately and cannot make a committed native delivery look unaccepted.
An append/sync failure produces a bounded non-transcript health error, preserves submitted/draft
ownership, and prevents automatic held/activation successors until storage recovery. It does not
automatically repeat or undo already consumed native work. The current native turn and independently
durable task/room cleanup can settle under their own authority; room publication cannot claim a
missing canonical source record. Recovery validates the canonical log and records a durable gap
notice before admitting new work if output was lost; it never fabricates that output or claims
complete history after a later successful append. The latch does not silently discard a deliberate
manual Send: storage refusal preserves recoverable input and explains it. Stop and permission
controls remain reachable.

**R100 — Ambiguous delivery and withdrawal preserve the actual input.** Extending
R36/R48–R50/R90, request timeout/lost response is not definite provider refusal. Possibly consumed
Steer is retained for explicit recovery and is never restored to an automatically sent hold.
Recovery uses the existing composer/recoverable-input treatment and requires a deliberate new Send;
no new automatic retry policy is introduced. Held messages have authoritative identity; withdrawal
returns the exact message atomically removed or no message, never the caller's stale copy.
A successful reply clears only the submitted draft revision. TS-03.R74 defines the additive wire
contract; attachment descriptors and receipt ownership follow the same message as its text.
Text with a receipt now follows the same explicit recovery lifetime as media: a released or
uncertain receipt survives reload/restart, superseding R49's restart-loss rule for that input.
After successful text withdrawal, desktop and phone acknowledge only that returned receipt once
the restored draft is saved durably; failed response or draft persistence retains recovery.
Attachment recovery and unrelated receipts remain available. Successful Steer reconciles recovery
with its authoritative receipt; an older in-flight snapshot cannot revive its recovery offer.
Unknown consumption remains labelled uncertain; restoring it creates a new deliberate Send,
never another Steer or an automatically runnable hold. Provider output in the prompt's own turn
(a reply, thought, tool call or plan, or a permission request or question awaiting the person)
establishes consumption. If the provider exits or the agent stops or restarts before that turn's
prompt call returns, its input stays delivered and no recovery offer invites a repeat. A provider
error response, including a quota refusal (FS-01.R42), keeps the input uncertain. For quota,
withhold that input's recovery controls while automatic continuation is pending or running.
Refresh offers when automation becomes unavailable even without a change in agent activity.
Legacy requests receive recovery identity
when accepted by HTTP but an id-less repeat is still a new command.
Send recovered message and Dismiss act on the exact offer shown. A newer offer can hide an
older one without settling it. Confirmed settlement releases the matching browser retry and
its submitted draft without changing newer drafts. A released Send reply keeps the input
available for recovery and never creates a sent bubble. Send now acts on the exact hold shown.

### 2.13 File-viewer tabs

- **R101 — Following files preserves the reading trail in tabs.** Desktop live
  and archived conversations, desktop Think Tank rooms and the phone's file reader use internal
  file tabs. Opening a file or following an eligible local-file link opens and selects a new tab
  without replacing the previous one. Opening the same file in the same read context selects its
  existing tab by normalized path spelling; a cited line takes precedence over its saved reading
  position. Alternate symlink/absolute path spellings need not merge. Room tabs retain
  their participant/project source, so equal relative paths from different sources stay distinct.
  Each conversation or room owns a separate tab set; desktop live/archive views of the same
  conversation share its set in that browser. Web links retain their existing behavior.
  This supersedes R52/R95/R96's single-file replacement and no-tabs clauses only.
- **R102 — Tabs support fast return, close and reorder.** Selecting a tab restores
  its loaded snapshot, display mode and separate per-mode reading positions without another read.
  Reload reads only that tab. Tabs show filenames, a non-color active indication, discoverable
  full paths and room-source attribution where needed to distinguish them. Each tab has a named
  close control. Closing the active tab selects its right neighbor, or its left neighbor when no
  right neighbor remains; closing a background tab leaves the active file unchanged. Closing the
  final tab closes the reader. Pointer dragging reorders tabs without accidentally activating or
  closing them; keyboard-accessible controls also select, close and move tabs. Overflow keeps every
  tab and action reachable at supported desktop and phone widths without widening the page.
  Focus file uses the same tabs as the adjacent reader. Closing one tab there leaves focus open
  if another remains; closing the last returns to the conversation. Existing annotation drafts
  remain point-in-time captures and are not deleted by closing their file's tab.
- **R103 — Tabs survive navigation and reload.** Returning to a conversation or
  room restores its open tab membership, order and active file. Reload also restores those choices,
  display modes and approximate reading positions. File contents are read again after reload
  or returning to an unmounted workspace; restoring tabs loads only the selected file, with other
  restored tabs read when selected. Tabs do not become retained copies of files. Missing or
  refused files show their normal error
  inside their tab without blocking other files or the conversation. Existing explicit file URLs
  still open/select their target and take precedence over the restored active file. Tab details
  live only in this browser/device's site data until closed, that site data is cleared or their
  owning conversation/room is explicitly deleted, with no automatic expiry or cross-device
  synchronization. Persist paths, source identity, order, active
  tab, display modes and reading positions, never file bytes or read timestamps. A missing file
  does not silently remove its tab. Explicit deletion of the owning conversation/room removes its
  saved set; stopping, archiving or completing it does not. Storage failure leaves the reader
  usable in memory and visibly explains that changes cannot survive closing/reloading the page.
  This supersedes R54/R55/R96's no-browser-storage and sole-URL-identity clauses only; there is
  no new server record, transcript event, agent/API action, file authority or annotation retention.
- **R104 — Phone tabs stay within existing file access.** The phone adds tabs to its existing
  Files view for that agent's tracked files only. One tabbed reader opens full-screen over the
  originating view (FS-20.R56) rather than moving a single preview between rows; Open file selects
  or opens a tab, and each tab's close control closes it. Eligible local-file links inside the
  preview may open tabs only through the same tracked-file read authority; refused targets stay
  visibly refused and never fall back to an unrestricted route. The phone gains no room screen,
  archive reader, arbitrary-file authority or file browser. Its existing annotation and
  offline/recovery rules remain in force. Restoring tabs does not navigate away from Chat by
  itself: entering Files shows the saved active file directly, and Back returns to the list.
  Desktop dashboard links still navigate to the full conversation and select the linked file in
  that conversation's set.
- **R105 — Saved tabs are bounded without silent eviction.** Allow up to 50 tabs
  per conversation/room and 500 saved tabs across the browser origin. Opening another at either
  limit leaves the existing set and active file intact and explains that a tab must be closed
  first. Existing tabs remain selectable, movable and closable at the limit. No automatic expiry
  or least-recently-used eviction removes saved tabs. Malformed saved data is not file authority;
  it is rejected with readable recovery feedback, never allowed to block the conversation.
- **R106 — Browser history hides the reader without closing saved tabs.** The
  first explicit open from a closed desktop conversation/room reader adds an addressable history
  entry; tab selection, subsequent opens, normalization, closing and reordering do not add history
  entries. Back to that owner's prior file-free address hides the reader while preserving its
  tab set. Navigating away and returning restores it. A normal visit without a file parameter
  restores saved tabs; an explicit file URL wins. Forward/file URLs may reopen their file even
  after its tab was closed. On phone, router Back keeps its current screen-navigation behavior;
  tab actions add no history and saved tabs return in Files. This refines R54's single-file Back
  behavior without turning browser history into tab history. Focus and divider choices remain
  temporary under R96 and are not persisted with tabs.
- **R107 — A running indicator replaces the Background tasks list.** The
  desktop chat surfaces (full agent screen and expanded dashboard card) no longer show R59's
  **Background tasks** list at the transcript tail. Instead, while at least one of the
  conversation's R59 background tasks is `running`, a compact **N running** indicator appears
  beside the composer; with none running it is absent, so archived and stopped conversations never
  show it. Activating it opens a popover listing only running tasks, oldest first. Each row
  shows the command name shortened to one line (full text on hover/focus), elapsed time since the
  runtime announced it, and the owning native child when there is one. Selecting a row scrolls the
  transcript to the task's related tool call as a command locator; no output is shown or copied
  (TS-04.R64). Names use the shared tool-line label (R108). A row whose task can be
  stopped keeps R59's targeted **Stop** with R59's stopping, terminal-update and retryable-error
  behavior; there is no stop-all. A task that ends leaves the popover on its terminal update and
  the popover closes when none remain. Finished tasks have no list: the related tool call keeps
  its in-background/finished label (R67). The paired phone shows the indicator for
  Antigravity under FS-09.R96. Native child activity
  stays nested in the transcript (R58) and is not listed. Lifecycle events, retention, replay,
  resume/clone fencing and Stop authority are unchanged; only R59's list presentation is
  replaced.
- **R108 — Tool activity reads as one-line summaries.** In live, archived and
  phone transcripts, including nested child activity, each tool call is one line, and that line is
  the deepest detail Chuck shows for it. The line has no "Tool call:" prefix, no expandable
  arguments and no output body. Its label is chosen in this order:
  1. a short description the runtime supplies with the call (e.g. Claude's `Run spec checks`);
  2. for a shell command, **Ran** and the program name only (`Ran git`, `Ran npm`), with leading
     directory changes, environment assignments and wrappers such as `sudo`/`env` skipped and a
     path reduced to its last segment; an unparseable command reads **Ran a command**;
  3. the runtime's title with any file path reduced to its last segment (`Read file SKILL.md`);
  4. the tool name; and finally **Used a tool**.

  Every label is one line and clipped with an ellipsis, so a missed case still reads short. A
  running call reads **running**, a backgrounded one keeps R67's label, and a completed call adds
  no suffix. A call left without a result by a finished turn or child adds no suffix either, so
  it never reads as still running. A failed call reads **failed** plus, when its result has text, one trimmed reason:
  code fences, error-wrapper tags, blank lines and bare `Exit code N` lines are skipped. The
  first remaining line is clipped. When none remains, the call reads **failed** alone (typical
  for Codex). Tool results render no row of their own. The working indicator reads **Working ·
  <label>** for the latest in-progress call of the running turn. R107's popover rows use the
  same label. Permission prompts keep showing the full request (R26). Durable events, archive
  content, search, agent-facing transcript reads and unknown-event JSON are unchanged.
  Exception: FS-06.R45 lets the person expand Chuck mail calls to see their messages.

- **R109 — Self-contained HTML opens as a page in the existing file tab.**
  Complete `.html` and `.htm` files offer **Rendered** and **Source**, defaulting to Rendered;
  an explicit source-line citation and a truncated read stay in Source. Rendered uses a sandboxed
  browser frame: embedded CSS, inline JavaScript and embedded media work without access to Chuck's
  page, storage or API responses. The initial preview blocks separate local/network subresources
  and fetch requests; native navigation within the frame remains sandboxed. The file's own styles
  determine its appearance. Reload rebuilds the preview from the new snapshot. Source preserves
  the exact file text and existing annotation behavior; preview selections are not annotated or
  saved as reading positions. Desktop HTML file links, saved tabs and the viewer's path/content
  context menus offer **Open in browser**, retaining **Copy path** and applicable annotation actions.
  This explicit action opens the original file in the default browser on the host running Chuck,
  and reports launch failures. It never opens automatically and is unavailable to phone clients.
  The room uses the selected retained source's working directory. This extends R52's read-only
  viewer with isolated execution and this one explicit host action; Markdown remains sanitized.
  Escape pressed while the file's own preview document holds focus reaches the enclosing reader as
  if pressed in Chuck's page, so a modal reader dismisses; the frame reports only the key, never
  its content. After a link navigates the frame to another document, Escape can dismiss the modal
  once focus returns to Chuck. Tab out of the preview and press Escape, or use Close or the
  backdrop to dismiss. In-frame link navigation remains sandboxed.

- **R110 — File previews follow settled changes without hiding the current read.**
  Mounted desktop conversation, archive and Think Tank readers and permitted phone previews
  detect external changes to the selected file. After approximately two seconds of observed file
  inactivity, a new snapshot replaces the old one, preserving display mode and approximate reading
  position; a shortened file clamps the position. This is a quiet-period heuristic, not a claim
  that an agent has finished its task. Repeated writes coalesce. During detection and refresh,
  retain the previous content, controls and read time, adding only a small unobtrusive spinner in
  the existing status area. It must not cover, dim, disable or move the readable content or create
  layout shifts; its accessible name conveys changing/updating, with a static reduced-motion
  equivalent and no repeated announcements. No per-write toast, modal or content-loading screen.
  An active selection, editing or conflict comparison defers replacement and exposes **Update
  available** once settled. Ending a selection resumes automatic replacement; editing requires
  Save or Cancel. Reload remains an explicit action. Background tabs are checked on selection;
  hidden/unmounted readers do not keep refreshing. Reconnect and return to the foreground recheck
  freshness. Failure or deletion retains the last readable snapshot, marks it stale and offers
  retry; an initial read failure keeps the existing error treatment. Existing annotations remain
  point-in-time captures. This supersedes R52's manual-only freshness and R102's unconditional
  cached-snapshot return, leaving tab identity, citations and per-mode positions intact.
- **R111 — Desktop file tabs offer deliberate text editing.** Complete UTF-8 text
  files offer **Edit**, then **Save** and **Cancel**, in desktop live/archive/Think Tank readers
  and Focus file. Editing uses exact source text, including Markdown, JSON and HTML, without
  formatting or executing the draft. Images, binary, truncated and unwritable files remain
  read-only with an explanation. Save updates the original existing file on the Chuck host;
  it sends no agent message, starts no turn, and creates no transcript event. Agents and external
  tools observe an ordinary disk change. Successful save returns to the prior view mode using
  the saved snapshot unless newer unsaved edits remain; those stay in the editor against the
  acknowledged saved version. Cancel discards the edit and reads the current file. A changed dirty draft
  requires explicit discard confirmation on Cancel. No autosave, create, rename, delete, directory
  browser, binary editing or phone write authority is introduced. Read access alone is not write
  authorization. Existing owned, writable regular files may be edited outside the workspace too;
  symlink targets, hard-linked files and files whose access metadata cannot safely survive
  replacement are refused. This supersedes R52's no-writing clause only for these deliberate saves.
- **R112 — Unsaved edits survive navigation and conflicts visibly.** Drafts are
  browser-local, scoped to the conversation/room and retained source plus file, separate from
  saved tab descriptors. Keep exact text and its edit-base identity across tab switching, closing
  the reader/tab, navigation and reload until successful save or explicit discard; reopen the
  associated tab to recover a closed draft. Show unsaved/recovery state on return. Never evict an
  existing draft silently to admit another; storage failure or capacity refusal preserves the
  in-memory edit, states that reload recovery is unavailable, and warns before leaving it.
  Recovery never automatically writes to disk. Before Save, check whether the file still matches
  the edit base. A detected external change, replacement, deletion, permission failure or ambiguous
  save result retains the draft and never reports success without evidence. A conflict offers the
  current disk text beside the draft; the operator can revise the draft against that version and
  deliberately save again, or discard. There is no automatic merge, unconditional overwrite or
  automatic retry of a possibly applied save. Conflict detection is optimistic: an arbitrary external
  writer can still race between the final version check and replacement. Chuck does not claim
  exclusive ownership or locking of other tools. Refresh cannot replace an edit or comparison.
  Draft storage is bounded; refusal to admit another draft is visible and never evicts existing work.
  Explicit deletion of the owning conversation/room discards its drafts with a warning if any are
  unsaved, consistent with deletion of its saved tabs; merely archiving or stopping does not.
  This is an explicit draft-content exception to R103's descriptor-only persistence.

### 2.14 Composer editing

- **R113 — Grouped undo and redo.** In desktop agent chat and its expanded dashboard
  pane, consecutive, rapid Backspace or Delete edits of adjacent text in the same direction form
  one undo step, including a held key. A pause, caret or selection move, change of direction, or
  different edit ends the group. Deleting a selection is one step. The platform undo shortcut
  restores the text and selection from before the step, and redo reapplies it. Automatic list
  formatting and indentation are each reversible as one step. Undo history belongs to the current
  editing session and draft. A fresh composer or an external draft replacement starts a new history.
  When submission clears the sent text, its edit history ends. Deleting the draft down to empty
  remains undoable in the current composer. The current unsent text still follows R36.
- **R114 — Numbered list continuation.** In the same composer, Shift+Enter at the end
  of a nonempty item with a decimal number, period and space starts the next item at that level
  with the next number. A newline on a marker-only item removes it and leaves the caret on a plain
  line. Undo immediately after an automatically inserted marker leaves a plain newline. Ordinary
  newlines, selected text replacement, and newlines within fenced code keep their usual behavior.
  Enter continues to send when the picker does not consume it. Pasted text and other existing
  list lines are not automatically renumbered. The draft, submitted text, and transcript use
  literal list markers and indentation under the existing text contract.
- **R115 — Numbered sublists.** With the caret in a numbered item below an eligible
  preceding item, Tab indents it one level and assigns the next number at the child level, starting
  at `1.` for the first child. Shift+Tab on a nested item promotes it one level and assigns its
  number at the destination level. This works on a new item and while editing within an existing
  list. The autocomplete picker keeps priority for accepting a result. Outside an eligible list
  edit, Tab and Shift+Tab move focus as usual. With the picker closed, Escape lets the next Tab or
  Shift+Tab leave the composer. The paired phone and Think Tank room composers are outside this
  change.
- **R116 — Undo an autocomplete selection.** Accepting a file or command result by
  keyboard or pointer is one undoable replacement. One undo restores the exact draft, including
  the original trigger and partial query, and its previous caret or selection. Redo reapplies
  the same insertion and restores its resulting caret. Neither action submits a prompt.

### 2.15 Agent questions

- **R124 (implemented 2026-12-02) — Answer an agent's question in the chat.** When a chat agent's runtime asks
  the person a structured question through the standard ACP form request, Chuck shows it as a
  question card and holds the agent in `waiting_input` until the question resolves. This covers
  Claude's multiple-choice questions, Codex's user-input questions, form requests from a
  configured tool server and Claude's offer to retry a refused request on a fallback model. A
  question tied to a tool call appears at that tool call; any other question appears at the end
  of the conversation. The card shows the runtime's message and, for each field, its title,
  description and options with their descriptions. Pending questions stay visible outside
  collapsed activity, as R76 keeps approvals. Tool approvals are unchanged and keep R14's
  Approve/Deny prompt. Accepting Claude's retry offer moves the agent to the offered model, and
  the chat header, quota and resume use that model. Codex asks only when its own configuration
  offers its question tool, in Plan mode or with its default-mode question feature enabled. Chuck
  changes neither setting.
- **R125 (implemented 2026-12-02) — Question fields.** A card renders single-choice, multiple-choice,
  free-text, number and yes/no fields. Required fields are marked and supplied defaults are applied
  to non-secret fields. Secret fields start blank and supplied secret defaults are discarded.
  Text length, number range and selection-count limits are enforced before Submit.
  Submit is available once every required field is valid. Optional fields may be left blank.
  A text field the runtime marks secret is masked (R129). Codex's choice questions require one of
  their options, with an optional note beside it. A
  question Chuck cannot render completely is never shown in part. Chuck declines it on the
  person's behalf, records a notice that the agent asked for input Chuck cannot display, and the
  runtime continues with its own default. Requests to sign in through an external web page are
  not offered and keep today's behavior.
- **R126 (implemented 2026-12-02) — Resolving a question.** **Submit** sends the answers and the agent
  continues with them. **Skip** tells the agent the person chose not to answer, and the agent
  continues. Cancel (R9) or Stop withdraws the question as cancelled, and the runtime abandons the
  call that asked it. Resolution is single-winner as in R16: a second answer, or an answer to a
  question that is no longer pending, returns `409` and changes nothing. The resolved card stays in
  the conversation as **Answered**, **Skipped**, **Cancelled** or **Withdrawn**, and an answered
  card shows the submitted values read-only.
- **R127 (implemented 2026-12-02) — A question waits five minutes.** A question stays open for five minutes
  from when the runtime asked it. The card shows the time remaining. When the time runs out with no
  answer, Chuck skips the question as **Skip** does. The card resolves as **Skipped — no answer in 5
  minutes**, and anything typed but not submitted is discarded. Reloading the page or moving to
  another device does not restart the five minutes. The approval deadline in R17/R43 does not
  govern questions. A question survives a browser reload with its fields live and ends as
  **Cancelled** on server restart or agent stop, as a pending permission does. When the runtime
  itself withdraws a question first, for example because Codex's own wait expires, the card
  resolves as **Withdrawn**. In every case the agent leaves `waiting_input` unless another request
  is pending. A skip-permissions launch (R18) and the exemption for Chuck's own actions (R40)
  never answer a question. Every agent gets the same five minutes whatever permission policy it
  has.
- **R128 (implemented 2026-12-02) — A pending question draws attention.** A pending question is treated like a
  pending permission everywhere Chuck asks for a person. This covers the dashboard card state,
  automatic pane opening (FS-02.R61), the desktop notification (FS-02.R22–R24), phone **Needs
  you** (FS-20.R11), Web Push (FS-20.R18–R21), keep-awake (FS-20), a pipeline run's attention
  (FS-14.R54) and the Think Tank room's activity (FS-21). Its wording says the
  agent has a question rather than requesting permission. Muting permission notifications also
  mutes questions. Notification text never contains the question or any answer.
- **R129 (implemented 2026-12-02) — Questions are recorded.** The question and its resolution, including
  submitted answers, are transcript events. Reload, archive and resume show them as resolved cards
  in order. A field the runtime marks secret uses a masked input. Chuck never records, displays
  or logs its value. The resolved card and transcript show **Hidden** in its place. Server logs
  record the agent, the outcome and the field names, never the values.
- **R130 (implemented 2026-12-02; credentialed provider check owed) — Which agents can ask.** Chuck offers questions to every ACP chat runtime.
  Claude agents gain questions they cannot ask today, including unattended task, pipeline and
  Think Tank agents. Each question pauses that agent for at most five minutes (R127). A runtime
  that never asks behaves exactly as today. Terminal agents (R22) and
  the isolated quota check (FS-01) neither offer nor receive questions. Switching an agent's
  collaboration mode (Codex Plan mode, for example) is outside this change.

- **R142 (implemented 2026-12-26) — Answer while Codex keeps working.** For ordinary interactive Codex
  chats, an asynchronous question uses the R125 form and R129 transcript rules. Unlike
  R124/R130 it leaves the turn running, the composer usable and the dashboard status
  accurate. Show **Agent keeps working** while active. Chuck sets no deadline or
  countdown for async questions. R127's five minutes still applies to blocking forms.
  Desktop chat, phone Needs you, operator CLI and API expose the question ID, delivery mode and
  whether answering would start work. Separate cards resolve independently. On a
  multi-question card, select an option or enter a nonblank answer to at least one
  question. A note alone can answer a choice question. Show that sending closes the
  entire card and omits unanswered items. Never submit an empty form.
  **Send answer** directs the original running turn. If that turn finishes normally,
  keep the question open in that live session. Show **Answer and start
  follow-up** while idle and require explicit consent to start that turn on every client.
  If the turn ends during submission, preserve the draft and ask again before starting
  work. Never redirect an answer to a different turn or bypass normal admission checks.
  A new turn supersedes outstanding questions from the old turn. Withdrawal, Cancel,
  Stop, failed turn, session replacement and restart close affected questions. **Skip**
  closes only that question without sending feedback or starting work. Dismissing a
  notification has no effect on it. Reload restores pending cards. Keep a **Questions**
  link with the open count in chat, including when the card is above the loaded history.
  Only the first valid response wins. Show stale clients the outcome.
  Preserve correctable input on rejection. If an answer is still in flight when the
  turn ends, defer new work on that session while Chuck checks the delivery. If Chuck
  cannot safely drain the submission, stop the session and explain any recovery needed
  before reuse. Report uncertain delivery honestly and never retry it automatically. Blocking questions keep
  their existing behavior. Managed runs and child agents retain existing async refusal.

- **R143 (implemented 2026-12-26) — Open a question from its notification.** Amend R128 and FS-02.R22–R24
  for both blocking and asynchronous questions. Show one in-app toast per new question
  with the actionable text **{agentName} has a question** using the displayed agent name.
  Keep it for three times the normal notification duration (currently 18 seconds).
  Click, tap or keyboard activation opens the right chat and focuses the exact card,
  preserving unrelated drafts. A separate accessible dismiss action, stack eviction
  and toast expiry leave the question open and discoverable in chat and Needs you.
  Clear the toast on resolution, never on continued work alone. A stale link shows the
  resolved state. Suppress duplicate waiting alerts and replayed toasts. Async questions
  do not automatically open a pane or take focus. Keep existing mute, hidden-tab,
  phone push, privacy and stack rules. OS notification lifetime remains platform controlled.

### 2.16 Chat follow-up queue

- **R132 (planned) — Queue up to five chat follow-ups.** In a live chat, Send appends a follow-up
  to that agent's queue when R48 would hold it. Up to five messages may wait, apart from the
  current turn. Chuck sends the oldest waiting message as the next ordinary turn when the agent
  can accept it. Cancel ends the current turn and keeps that same order. Each message carries its
  own text and attachments. A sixth Send reports **Queue full (5 of 5)** and leaves the composer
  and the five accepted messages intact. Retrying the same accepted Send never creates another
  entry. This supersedes the single-held-message rule in R48. When a quota stop leaves messages
  waiting with no continuation running, an accepted Send joins the end of the queue and starts
  the oldest waiting message as the person's manual retry (FS-01.R43). While no turn is running,
  **Send now** on the oldest message does the same without adding a message. It works on desktop
  and phone, when the queue is full, and for agents that cannot steer. A continuation that has
  already reached the agent keeps priority. The oldest message starts after it finishes, even if
  it ends without a reply. A scheduled or waiting continuation that has not yet reached the agent
  is cancelled by the manual retry.
- **R133 (planned) — Show and manage the pending chat queue.** Desktop and phone show waiting
  messages oldest first at the end of the transcript. With one message, show it directly. With
  two to five, show an initially expanded **Queued messages (N)** disclosure. Collapsing it hides
  the entries and keeps the live count visible. New sends and deliveries respect the disclosure
  choice while the list remains collapsible. With zero messages the section disappears. **Withdraw**
  removes the selected message from automatic delivery and frees a slot. Plain text returns to the
  composer before any existing draft text, separated by a blank line (R90). Until that browser
  has saved the text in its draft, other devices cannot recover or resend it. If it does not
  finish within two minutes, or Chuck restarts first, the text appears in recovery instead and
  the late browser leaves its draft unchanged. A withdrawn message with attachments appears in
  recovery with its text and files together. If the message already
  left the queue, Chuck reports that it is no longer pending and leaves other entries intact.
  When Send accepts a draft with withdrawn text, later saves from another tab keep newer
  withdrawals and unsent edits without restoring the accepted text. Replaying the withdrawal
  cannot add it again. If acceptance is still being checked, the affected withdrawn text is
  kept with that Send for resolution and cannot be sent again from a stale draft. The composer
  explains the pending check and keeps unrelated text editable. A definite refusal restores the
  affected text. A draft that exceeds a known encoding limit stays editable with its files and
  withdrawn text, so the person can correct it and Send again. A lost reply can be checked or
  retried with the same request.
  When available, explicit Steer with an empty composer targets the oldest queued message. Steer with a new
  message keeps its current meaning under R50. Queued messages appear in history and search
  only after their own delivery (R118).
- **R134 (planned) — Keep unsent follow-ups recoverable when chat stops.** Chuck retains accepted
  entries and their attachments locally. Browser reload and another authorized device show the
  same queue. On Stop, archive, runtime exit, or dashboard restart, each remaining entry is
  available for individual recovery when the conversation is accessible. Recovery lists
  present earlier messages first, including across page boundaries. This replaces automatic
  draft restoration on Stop for queued entries. Recovery leaves the current composer intact and
  requires an explicit resend. A definite refusal before writing starts leaves the message
  unsent and absent from history and search. A message becomes eligible to appear there at the
  point Chuck can begin writing it, after its history marker is saved. A message that may have reached the agent stays in history
  and keeps R100's warning on recovery, including after a quota or failure result with no reply.
  Recovery items have no place in the active queue until sent again. The separate assignment
  queue and agent-initiated prompt admission retain their existing behavior.
- **R135 (planned) — Edit a queued message in place.** On desktop and phone, **Edit** opens the
  selected row with its current text and attachments. The editor supports changing text and adding
  or removing attachments under the usual Send rules. **Save changes** applies the revision to
  that same entry in its existing position. **Cancel edit** discards the edit. The main
  composer is independent. Opening the editor leaves delivery running, and the editor explains
  that the saved version can still send until the edit is saved. Unsaved text and attachments
  remain available after navigation or reload in the same browser, within R36's draft retention.
  If delivery or withdrawal takes
  the entry first, or another client saved a newer edit, Chuck explains why Save could not apply
  and keeps the person's unsaved text and selected files available to recover. It never silently
  sends those edits as a new prompt or applies them to a different entry. This action applies to
  queued messages only. Editing an already sent message follows its existing rules.

### 2.17 Consecutive chat activity

- **R136 — Consolidate consecutive thoughts and tools.** Desktop, dashboard and phone chat
  show each uninterrupted sequence of thoughts, tool calls/results and their joined resolved
  permission or outgoing mail records under one disclosure. Thoughts alone read **Thinking**;
  mixed activity reads **Thinking · Ran _n_ tools**; tools alone retain R26's **Ran _n_ tools**.
  Opening it shows thoughts and call lines in their original order without nested Thinking
  controls. Assistant/user messages, native-child boundaries, and unanswered permissions remain
  outside the sequence. A sequence containing thoughts starts open while its scope is running;
  a manual collapse holds as more thoughts or tools join that sequence. Completed activity starts
  closed under R74–R75. This supersedes R26's rule that a thought ends a tool run and R73's
  separate choice per span only for adjacent spans in one sequence. Reasoning retention,
  annotation targets and durable event ordering remain unchanged.

- **R137 — Keep delegated activity concise.** Desktop, dashboard, archive and phone chat
  hide native subagents' thinking, tool calls and tool results, including details that arrive
  before the child's announcement. Child identity, task, lifecycle, assistant responses and
  nested child attribution remain available in the existing activity disclosure. Permissions
  and questions retain their existing approval and answer flows; file changes retain the
  existing Files/Diff reveal flow. This supersedes R58's child tool rendering and R73's child
  thinking presentation only. Root thinking/tool grouping and durable event retention stay unchanged.

- **R139 (implemented 2026-12-23) — The desktop reader toolbar is a compact icon row.** The
  desktop file reader's display choice is a two-button icon toggle the height of the other
  header buttons: the rendered, formatted or table form, then Source, each with an accessible
  name and tooltip naming the mode. Edit, Focus file and Return to chat are named icon buttons.
  A reader with tabs has no header Close: each tab's close control (R102) closes it, and Focus
  file's Close file is that tab control too. The desktop header has no Reload button, since
  freshness refreshes the file without one (R110). The read line offers **Reload** beside a
  deferred **Update available** notice, or whenever freshness cannot follow the snapshot
  (no observed revision or no probe). An initial read failure and an image that fails to
  display offer **Retry** with the reason; a stale snapshot keeps its existing Retry.
  A reader without tabs keeps its existing close or back control. The phone reader is
  unchanged. This supersedes R52's and R94's header Reload and Close, and R94's text Focus file
  and Return to chat controls, for the desktop header only.
- **R140 (implemented 2026-12-27) — Runtime settings slide open from their current choice.** In the
  desktop chat header, Backend, Model, Effort and Permissions each rest as a label and one pill
  naming the current choice, in the application's text font and one size. Activating the label or
  the pill slides every choice open sideways, in place. Choosing one glides the highlight to it and
  leaves the slider open. Only its own label, Escape, or opening another slider folds it, and one is
  open at a time. Opening another folds the first whichever side it is on. All start folded each
  time a chat opens. A folded slider is one keyboard stop, its label; Enter or Space opens it, arrow
  keys choose as in R88, and Escape folds it with focus on the label. Effort names are capitalized as
  in New Agent (FS-01.R65). Where the row is tight, the other sliders keep their values and drop
  their labels while one is open or a switch is pending. Choices and controls that still do not fit
  wrap, and a very long list scrolls within a bounded height. Opening it reveals the selected
  choice within the list without moving the page or changing focus. **Switch** and
  **Discard** stay reachable with a slider open. The fast-mode toggle reads "Fast" and names its
  higher provider usage (R45) in its tooltip and accessible name; where the row is tight an open
  slider leaves only the switch. Reduced motion removes the slides. This changes no apply rule in
  R45–R47 or R88 (operator choice 2026-12-27, replacing the design deferred 2026-12-24).

- **R144 — File view and edit limits.** Supersedes the size limits of R52 and R111.
  Read HTML (.html/.htm) through 25 MiB, plain text and logs (.txt/.log) through 10 MiB,
  and other text including code, Markdown, JSON and CSV through 5 MiB, case-insensitively.
  Larger text keeps the labelled partial read. Above 512 KiB show Source without syntax
  highlighting, preserving selection, annotations and cited lines. Show exceptionally dense
  sources in navigable line ranges to bound layout. A citation opens the range containing its
  line. Source selections within a range retain the original text. Keep HTML preview for
  complete pages and existing image, table and JSON formatting safeguards. Only complete
  text through 2 MiB qualifies for editing. Explain larger read-only snapshots.

- **R145 — Wrapped code blocks with local controls.** Markdown code blocks, with or without
  a language tag, wrap by default, including long unbroken tokens. Each block contains an
  always-visible keyboard-accessible Wrap lines toggle and Copy button above its content.
  Turning wrapping off preserves lines with horizontal scrolling inside that block; it does
  not widen the page or change another block. The choice lasts while the block is mounted,
  including streamed updates. Copy writes the original code text, preserving whitespace and
  Unicode, without fence markers, toolbar labels or visual wrap breaks. Success shows Copied;
  failure shows Copy failed inside the block and uses the existing copy error channel.
  Shared rendered Markdown on desktop and phone, including file previews and Mermaid
  source/fallback code, uses these controls. Rendered diagrams, inline code and raw source-file
  views retain their existing behavior. This supersedes R92's language-tagged scrolling default.
- **R146 (implemented 2026-12-29) — Desktop file tabs are folder tabs, with Files and Follow-ups
  at the right.** The selected tab is a folder shape joined to the page below it, on a tinted
  strip. Open files start at the left edge and scroll within the strip, fading at an edge that
  hides more. Files and Follow-ups, each with an icon, keep the right end behind a divider,
  cannot be moved or closed, and never scroll away. Follow-ups shows its open count, including
  zero. In a narrow reader both fold to their icons and count, keeping their accessible names
  and tooltips. Changing the selection slides the folder shape to the new tab, including between
  a file and a pinned tab. First display and reduced motion place it directly.
  A file's close control shows on the selected tab and on hover or focus. A dot marks unsaved
  edits until then, and the accessible name says unsaved. Tabs reorder by dragging, by
  **Move left** and **Move right** in the tab's context menu, reachable with Shift+F10, and by
  Alt or Option with Shift and an arrow key on the focused tab. Rooms use the same strip without
  the pinned tabs. This supersedes the strip's visible Move buttons (R102) on desktop. The phone
  keeps its Move buttons and always-visible close controls.
- **R147 (implemented 2026-12-30) — Message times on hover, with how long the reply took.** In the
  desktop chat's message action row (FS-01.R60), a clock time leads the icons and appears with
  them on hover or keyboard focus. A person's message shows when it reached the agent. The last
  reply of a finished turn shows when the turn ended and **Took** with the time since the message,
  mail or task that began it, including any wait for approval. Steer and later notices leave the
  start time and day intact. Other replies show when they began and no duration.
  A turn whose beginning is unknown claims no duration, and a message without a
  recorded time shows none. Pointing at the time gives the full date. Times use the browser's
  locale and add no height.
  A quiet line names the day above the first turn of each new day: **Today**, **Yesterday**, or the
  date. It replaces the line ending the turn above. A chat that began today has no line above its
  first turn, and labels follow midnight while the chat is open. Read-only transcripts show the
  day lines without message times. Selecting conversation text includes neither. The phone is
  unchanged (operator choice 2026-12-30).

## 3. States & transitions

- **Open/reload:** panel fetches durable events → normalizes/folds them → subscribes to live SSE
  deltas. SSE reconnect or a detected seq gap repeats the authoritative fetch.
- **idle → busy:** a prompt or coordination nudge starts a turn and resets that turn's coordination
  budget (FS-06).
- **busy → waiting_input → busy:** a permission request pauses the ACP tool call; approve/deny
  atomically resolves it and lets the turn continue. Timeout or Cancel ends the turn instead.
  A planned agent question (R124–R127) pauses the same way until it is answered, skipped or
  withdrawn. Cancel withdraws it, and after five minutes it is skipped automatically.
- **busy → idle:** normal `turn_end`; context percentage and status detail are updated.
- **busy/waiting_input → error:** fatal transport/process failure emits the delivered error/turn-end
  events, removes the running row, and preserves the transcript.
- **stopped/resumed:** the durable transcript stays under the same `agent_id`; FS-01 and FS-05
  govern restoring the runtime and upstream ACP session.

## 4. Edge cases & errors

- **R19.** Empty or whitespace-only prompts are not sent. Invalid JSON or empty prompt bodies at
  the API boundary return `422 validation`; an agent FS-01.R33 cannot wake — an unknown id, a
  terminal agent, an archived agent, or an agent without a resumable snapshot — returns the
  applicable `404`/typed runtime error.
- **R35** — The composer of a stopped chat agent remains an enabled **wake surface**:
  submitting sends the prompt, which wakes the agent per FS-01.R33, and the transcript shows the
  user message plus the ordinary busy progression while the runtime re-attaches (wake adds the
  resume latency before the turn starts). A failed wake surfaces the server's typed error through
  the existing chat error surface and preserves the composer draft.
- **R20.** The UI sanitizes assistant Markdown before inserting it into the DOM; transcript content
  cannot inject arbitrary HTML or script through Markdown rendering.
- **R38**. Diagram rendering (R37) upholds R20 rather than excepting it. Diagram source
  is treated as untrusted, because assistant text can carry content the agent read from a repository
  or the network. The rendered diagram is produced with the renderer's own interactivity disabled —
  no click handlers, no scripts, no HTML in labels — and the resulting markup is sanitized again
  before it reaches the DOM, so neither a renderer bug nor a crafted diagram can inject active
  content. Markup produced this way enters the DOM at exactly one reviewed place in the UI, and no
  other transcript renderer gains a raw-markup path. Rendering makes no network request. Source that
  uses Mermaid's external-image node syntax is rejected before the renderer is called, and URL or
  active-content attributes are removed from returned markup before insertion. Source that fails to
  parse or exceeds 50,000 UTF-16 code units leaves the ordinary code block visible with a short note
  that it cannot be rendered; it neither empties the message, nor throws to the event-level error
  boundary (R5), nor blocks the rest of the transcript. The size bound limits ordinary accidental
  cost; the UI does not claim that main-thread Mermaid execution has an interruptible elapsed-time
  deadline.
- **R21.** A permission decision must be exactly `approve` or `deny`; invalid JSON or any other
  decision returns `422 validation`. A failed UI decision leaves the buttons available and shows an
  error instead of optimistically resolving the prompt.
- **R22.** A terminal-interface agent does not use this composer or ACP permission relay. Its panel
  opens on Terminal and directs input/permission handling to the live terminal (FS-07).
- **R25.** A terminal tool result with no displayable `content`, `error`, or `result` never
  renders a blank transcript panel. Under R108 every result folds into its call's line: a
  completed one adds no suffix and a failed one reads **failed** with any trimmed reason, in
  both live and archived transcripts.
- **R26.** The transcript locally groups each uninterrupted run of normalized
  `tool_call` and `tool_result` events into a collapsed **Ran _n_ tools** row, where _n_ is the
  number of calls. Activating that row reveals each call's R108 line, with its result folded in,
  and any joined permission chips. Any non-tool event ends the run, except that an answered
  permission request whose `tool_call_id` matches a call already in the run joins that run
  (revealed with it, showing its outcome chip). An unanswered request still ends the run and
  renders as the actionable prompt. Results never render a row of their own (R108). Grouping changes
  neither durable events, sequence order, live/replay behavior, nor the individual event's
  right-click annotation target.

- **R34.** File search is confined to the agent's session working directory. No query,
  however written, returns or reveals a path outside it; `.git` is always skipped; and, when the
  directory is in a Git worktree, files excluded by Git's effective ignore rules are not listed.
  Traversal and result count are bounded so a very large directory cannot hang the picker, and an
  unknown or non-chat agent returns the applicable `404`/typed error rather than a directory listing.

### 4.1 Chat images and file attachments

- **R81 (implemented 2026-10-13) — Compose attachments.** Desktop full chat, expanded dashboard chat, and
  paired-phone agent chat accept files through an **Attach files** picker (a paperclip icon
  button; operator request 2026-11-30) and file drag/drop where the
  browser supports it; pasting clipboard image data adds an image attachment without submitting.
  Ordinary text paste keeps its current behavior. Multiple selections append in order; each item
  can be removed before Send. Existing `@` path mentions remain ordinary text under R31.
  Attachment-only messages are allowed, superseding R6/R19's text-required rule for this case.
- **R82 (implemented 2026-10-13) — Preview and inspect images.** Image attachments show compact, aspect-preserving
  thumbnails both in the composer and with their sent transcript message. Activating a thumbnail
  opens a modal with the larger image and filename; Close, Escape, or backdrop dismissal returns
  focus to its trigger. The modal fits desktop and phone viewports without page overflow, contains
  keyboard focus, and leaves chat position and draft unchanged. Other files show filename and size.
  Loading and unreadable images have labelled states and a retry action instead of a blank box.
  Activating a sent non-image attachment opens its retained uploaded copy in the read-only file
  viewer modal on desktop and phone. It reads through the conversation-scoped attachment route,
  never the original file path. Text previews are bounded to 1 MiB; binary or invalid UTF-8 files
  show an explicit preview error. Close, Escape and backdrop dismissal return focus to the file
  trigger without changing the chat or draft, also while the file's rendered HTML document holds focus.
  If the HTML frame has navigated to another document, the keyboard dismissal follows R109.
  This uploaded-file modal has no Reload button; its close control is an × icon labelled
  **Close** for assistive technology, with the shared 44px touch target. The filename is a
  display label, not a workspace path: the modal offers no **Open in Finder**, **Copy path** or
  **Open in browser** for it, and a relative link inside the copy names no file and offers no
  file action. A web link keeps its own actions, and every menu opens inside the modal. Closing
  and reopening retries a missing or unreadable file.
- **R83 (implemented 2026-10-13) — Deliver the selected contents.** Send delivers text and the selected file/image
  contents as one message to the selected agent; attachment-only Send has the same meaning.
  Images reach image-capable runtimes as image input, not merely a filename. Other files are
  immutable uploaded copies identified by exact local path for the agent to read with its normal
  tools; the UI labels this **Agent reads uploaded file**, and existing tool/sandbox permissions
  apply. Acceptance means the message was accepted, not that the model has read every file.
  Unsupported content
  or runtime capabilities produce an actionable error before consumption, preserving the draft;
  such a definite refusal (a 4xx other than a timeout) offers no unconfirmed-send Retry on
  desktop or phone, now or after reload, because nothing was consumed. Chuck never silently drops an attachment or reports a path-only message as delivered contents.
  Busy Send, stopped-agent wake, failed-send recovery and withdrawal retain the same message and
  attachment order. Attachment-bearing Steer retains R50's current-turn meaning when the runtime
  supports the input; unavailable Steer explains its capability limit and leaves Send usable.
- **R84 (implemented 2026-10-13) — Retain sent attachments.** Sent attachment bytes live locally in Chuck-owned
  conversation storage, outside the project repository, until that conversation is deleted.
  Reload, restart, archival and another paired device retain the same viewable bytes; Stop and
  archive do not delete them. They are sent to the selected provider only through message delivery.
  Attaching a file neither overwrites nor edits its original. Unsent image/file bytes remain in
  this browser's draft across navigation, reload and reopening until sent, removed, site data is
  cleared or the shared 20-draft limit evicts the draft. An attachment-only draft counts as non-empty;
  drafts do not synchronize across devices. Preparation starts on Send/Steer, not selection.
  Storage failure explains that retention is unavailable while preserving the live draft.
  Native Clone retains independent copies of images/files in its copied history so deleting the
  source cannot break the clone. Runtime switch preserves visible attachments under the existing
  native-resume/primer contract, without automatically resending historical image contents.
  For attachment-bearing holds only, this supersedes R49's discard/restart-loss rule: withdrawal,
  Stop, crash, archive and host restart retain an explicitly recoverable released copy. Restore
  into an empty composer or offer recovery alongside a newer draft, never overwriting it. Recovery
  is not a live queued message and cannot send automatically; explicit Send starts a new delivery.
- **R85 (implemented 2026-10-13) — Display assistant and local images.** Assistant-produced image content and
  local image links in assistant Markdown can show the same thumbnail/modal treatment in live and
  archived chat. Explicit activation of a local link resolves it under the existing host-file read
  boundary R64; local URI-only images show a filename/alt placeholder until activated. Provider-
  supplied image bytes display immediately after validation. Remote web images must
  not be fetched automatically by the browser or server without a separate privacy decision.
  Image payloads cannot execute HTML or scripts. Missing files, unsupported formats and corrupt
  bytes leave surrounding conversation content usable with a clear unavailable state.
- **R86 (implemented 2026-10-13) — Bound and preserve attachment work.** Type/count/size admission limits are
  visible before Send and enforced by the host; rejected items name the reason without discarding
  other attachments or typed text. Preparation and delivery have distinct visible states. A newer
  same-agent draft created during an earlier send is never cleared or overwritten by its outcome.
  This also applies when another tab in the same browser saves the draft. After acceptance, a
  fresh tab restores the saved files that were outside the accepted submission.
  Selecting, removing, previewing or retrying an attachment never sends a prompt. This feature adds
  no image editor, OCR/transcription service, server-side ZIP extraction or external hosting.
  Dropped folders become ordinary ZIP attachments named after the folder, preserving nested
  relative paths, hidden files and empty directories. The visible `.zip` name identifies the
  uploaded archive; the agent reads or extracts it with its normal tools and permissions.
  Each folder is prepared atomically, bounded to 1,000 entries, 32 nested directory levels and
  10 MiB archive bytes, and counts as one file under the existing message limits. Unsupported
  entries, unsafe paths, unreadable contents or exceeded limits refuse that folder with a reason;
  sibling files and typed text stay. Browsers without directory-entry support retain ordinary
  file attachment support. No folder is partially uploaded.
  Send and Steer wait while dropped items are being read. Items from overlapping drops are
  processed in drop order, and only accepted items use message slots. Items beyond the
  preparation queue limit are visibly refused. Refusal reasons remain visible across a batch
  of overlapping drops, with a summary when the list reaches its display limit.
  Attachment intake waits for saved attachments to restore. An attempted attachment during
  restoration shows when to try again, preserving the saved draft.
  An empty file is admitted as known-empty contents rather than reopened at Send.
  A file that becomes unreadable after selection fails Send with a message to remove and attach
  it again, keeping the unconfirmed-send Retry.
  Initial limits are 10 files, 10 MiB per file, 25 MiB aggregate per message, and 40 megapixels per
  preview image. PNG/JPEG/WebP/GIF have native previews; other formats remain ordinary uploaded
  files without native preview. Provider/model limits may be stricter and are reported honestly.
- **R117 — A turn ends one way everywhere.** However a turn ends — completed, cancelled,
  failed, refused for quota, or cut off by the process ending — the agent's status, the
  transcript's turn end, quota continuation, inline-mail read state and notifications all reflect
  that same ending. No surface reports a failed or cancelled turn as completed. The `turn_end`
  event and stored transcripts keep their existing `stop_reason` values.
- **R118 — A sent prompt appears exactly once.** The bubble R7 shows for a sent prompt
  and the sequenced `user_text` event for that prompt are the same message whenever both carry the
  prompt's `request_id`, whichever arrives first. Sending identical text twice in one turn shows
  two messages. A queued follow-up leaves the R48 tail only when the event carrying its own
  `request_id` arrives. Matching by text applies only to a sequenced event that has no
  `request_id`.

- **R119 — Reveal chat files in Finder.** On the local macOS desktop, the file context
  menu on chat file links, tracked-file rows and viewer tabs or paths offers **Open in Finder**.
  Invoking it reveals and selects the existing file on the Mac running Chuck. The menu keeps
  **Copy path**, the existing HTML action and applicable annotation actions. The reveal respects
  the originating file's read boundary and reports missing, refused or failed reveals without
  navigating away. Paired phone clients and unsupported hosts cannot invoke the action. The
  project browser uses the same action with its project scope (FS-11.R15–R16).
- **R138 — Copy an image from the file viewer.** Right-clicking a displayed image in the file
  viewer opens the viewer's file menu with **Copy image** first, followed by R119's actions
  for the loaded file's literal path. Copy image places the displayed image on the clipboard as
  PNG, converting JPEG, WebP or GIF (its first frame). A browser without image clipboard access,
  or a failed conversion or write, reports **Copy failed** and changes nothing. The viewer's
  file-menu failures show inside the viewer, in desktop chat, Focus file, Project Files, Think
  Tank and the phone reader alike. Saved file-tab menu failures show with the tabs' shared
  notice, which stays visible in Focus file and the phone reader across a tab switch. A failure
  that lands after its surface has closed shows as a toast. On the phone the menu opens inside the reader, and Escape
  closes it before the reader. An image that failed to display offers no Copy image.
- **R120 — Render CSV as a table in the existing viewer.** Complete readable `.csv`
  files offer **Table** and **Source**, defaulting to Table for an uncited file that can be parsed.
  Display cells as literal text, preserving quoted commas, embedded newlines, escaped quotes,
  and empty fields. The table starts in file order, with the first row visible as data. Selecting
  **First row contains column names** uses those cells as fixed column headers and sorts only
  subsequent rows. Turning it off returns that row to the sortable data. Activating
  a column header sorts whole rows ascending by that column. Activating
  the same header again reverses the order. Selecting a different column starts ascending and
  the active header shows the direction. Sort numeric columns numerically and other columns as
  text. Empty cells stay last and ties keep file order in both directions. Sorting changes only
  the displayed table. Wide tables scroll within the viewer. Source preserves exact text, existing
  line targets, and source-based annotation where available. Explicit line citations, malformed files, and truncated or
  over-limit previews open in Source with the appropriate explanation. Table mode does not
  evaluate formulas or add editing or export actions. Existing reader access rules apply.

- **R121 — Picked skills show their names in the composer.** After a person
  accepts a Codex or Claude command result in desktop agent chat, the expanded dashboard
  composer, or the phone agent composer (FS-20.R58), the draft shows its name in blue inline text
  without the trigger or invocation prefix. For example, selecting the Codex skill `$review`
  shows `review`. The person can edit surrounding text and remove the pick before sending.
  Editing within the blue name turns the edited name into ordinary draft text. Desktop undo and
  redo include the selection under R116. While the pick remains intact, the actual message uses the
  invocation from R33, including its separating space, for delivery and the transcript. Copying
  or cutting a selection that fully includes a pick puts its original invocation on the clipboard.
  After the composer is reopened, the saved draft shows its invocation as ordinary text. This
  supersedes R33's as-displayed wording for intact picks in the open draft. Manually entered
  text and desktop file picks retain their existing presentation.
- **R122 — Suggest skills where the provider marks them.** In those same three
  composers, the Codex command section offers only advertised skills, including when the query
  is empty, and has no command results when no skills are advertised. Claude's section offers
  its combined list of advertised skills and commands. Accepting any of those Claude results uses
  R121's blue name. Other integrations and Think Tank room pickers keep their existing behavior.
  Codex's advertised skill prefix supersedes R33's complete-list and no-classification rules for
  these pickers. The person can still type and send commands directly. In these three composers
  every command row shows a readable name instead of the advertised identifier: no `/` or `$`
  prefix, hyphens and underscores shown as spaces, and the first letter capitalized, so `$code-review`
  appears as **Code review**. A namespace such as `plugin:skill` keeps its colon. This supersedes
  R33's advertised-name rows for these composers; Think Tank room pickers keep R33's rows.
- **R123 (implemented 2026-12-01) — Offer the project's shared files on `@`.** In desktop agent chat composers
  and Think Tank room composers whose file results come from an agent, `@` also lists files from
  that agent's project shared folder (FS-11.R1) under a **Shared files** heading, after the
  working-directory files and before **Commands**. Rows show the path relative to the shared
  folder and match R30's case-insensitive name and path rules. An empty query lists the most
  recently modified files first; with a query, stronger matches lead and equal matches are newest
  first. Results are bounded, include hidden files and never list folders, symbolic links or
  special entries (FS-11.R15). In desktop agent chat and the expanded dashboard composer, accepting
  a row shows only the file's name in blue, as an R121 pick whose invocation is `@`, the file's
  absolute path (double-quoted when it contains whitespace) and a trailing space. Editing,
  removal, undo and redo, copying, saved drafts and
  delivery follow R121 for that pick. Think Tank room composers keep R33's plain-text insertion of
  the same invocation, as they do for commands. A missing, unreadable or busy shared folder leaves
  only this group empty under R32. When the shared folder lies inside the working directory, a file
  appears once, under the working-directory results. This adds a second confined root to R34 and an
  on-demand, name-only listing to FS-11.R2/R10. Chuck never reads file contents or keeps an index
  for it. Git-ignored files in the working directory stay excluded, and paired-phone composers are
  unchanged.
- **R131 (implemented 2026-12-01) — Shared-file mentions open in the viewer.** In desktop agent transcripts, live
  and archived, a sent message shows each `@` mention of an absolute path inside that agent's
  project shared folder as its file name in blue. Its tooltip gives the path within the shared
  folder. Activating it by pointer or keyboard opens the file in the chat file viewer under R52 and
  R55, including its missing-file and unsupported-file states. The recorded `user_text` and the
  text the agent receives stay unchanged, and copying the message copies the full mention. Typed
  mentions of the same path render the same way. Other text, working-directory `@` mentions, and
  paired-phone transcripts are unchanged.

## 5. Acceptance criteria

- **A1** (R6, R8, R10) — Prompting streams ordered assistant deltas, finishes with `turn_end`, and
  transitions busy→idle with context usage: `internal/runtime/chat_test.go::TestChatStreamText`.
- **A2** (R2, R8) — Tool call, correlated result, and file diff survive ACP normalization:
  `internal/runtime/chat_test.go::TestChatToolFlow`.
- **A3** (R14–R16) — End-to-end HTTP prompt → permission request → approval → tool execution →
  durable transcript: `internal/server/integration_test.go::TestLaunchPromptPermissionFlow`.
- **A4** (R14–R18, R21) — Approve, deny, timeout, auto-approve, unknown call, and single-winner
  resolution: `internal/runtime/permission_test.go::TestPermissionApprove`,
  `TestPermissionDeny`, `TestPermissionTimeout`, `TestPermissionSkip`,
  `TestPermissionUnknownToolCall`, `TestTakePendingSingleWinner`, and
  `TestTakePendingReportsAlreadyResolved`; HTTP/SSE denial completion in
  `internal/server/integration_test.go::TestPermissionDenyReturnsIdleAfterTurnEnd`; server mapping in
  `internal/server/server_test.go::TestPermissionErrorAlreadyResolved`.
- **A5** (R9) — Cancel claims a pending permission, prevents tool execution, records a
  `permission_resolved` (decision `cancelled`) and a cancelled turn, becomes a no-op once idle, and
  identifies a peer killed by escalation as a cancellation-caused process exit:
  `internal/runtime/permission_test.go::TestCancelDuringPendingPermission` and
  `TestCancelEscalatesToSIGINT`. `TestCancelBeforePermissionPublicationResolvesAfterRequest`
  holds request publication and verifies the permission response precedes the cooperative
  cancel notification, with request then resolution recorded before turn end.
- **A6** (R4, R10–R12) — Nested wire events normalize, assistant deltas fold on live append and
  replay, and all four permission labels fold on live/replay paths and render distinctly:
  `ui/src/store/transcriptStore.test.ts` and
  `ui/src/components/chat/renderers/PermissionPrompt.test.tsx`.
- **A7** (R7, R13) — Accepted user prompts and delivered partial output remain in both the transcript
  endpoint and NDJSON after a mid-turn process crash:
  `internal/server/integration_test.go::TestCrashMidTurnPersistsDeliveredTranscript`.
- **A8** (R1–R18) — A user launches a fake-ACP chat agent, sends a prompt, observes streaming and
  status transitions, and completes approve/deny/timeout without a stuck prompt: journeys **J3**
  and **J4** in `docs/features/USABILITY-REVIEW.md`.
- **A9.** (R23, R24) — For a running chat agent the header renders backend/model/effort
  selects; choosing a backend resets the model and effort to that backend/model's defaults; the
  effort select appears only for an effort-capable model; a differing selection reveals **Switch**
  and calls `POST /api/sessions/{id}/switch-runtime` with the chosen runtime; and a stopped agent
  renders the static identity with no picker. *Verify by* a new chat-header component test under
  `ui/src/components/chat/ChatPanel.test.tsx`; the browser acceptance pass changes a live fake
  agent's model and verifies that stopping it restores static identity.

- **A10** (R25) — Superseded by R26/A11.

- **A11** (R26) — Two uninterrupted calls and their results initially render one
  **Ran 2 tools** control. Opening it reveals the calls and non-empty/failed results but no
  successful no-payload outcome; intervening assistant text starts a new run. A call whose
  answered permission request sits between it and its result renders as one collapsed run on
  desktop and phone, revealing the call, the outcome chip and the result; an unanswered or
  unrelated request stays outside. *Verify:* `ui/src/components/chat/TranscriptView.test.tsx`,
  `ui/src/components/chat/toolRun.test.ts`, `ui/src/remote/AgentScreen.test.tsx`.

- **A12** (R27) — The chat header **Back** link points at `/project/<project>` for an agent
  whose project is a current, non-archived catalog member, and at `/` for an agent whose project is
  absent from or archived in the catalog. *Verify:* `ui/src/components/chat/ChatPanel.test.tsx`.

- **A13** (R29) — The transcript renders the waiting indicator when the open agent is `busy` and
  omits it otherwise: `ui/src/components/chat/TranscriptView.test.tsx`.

- **A14** (R28) — Transcript text is selectable and the user bubble's `::selection` colour differs
  from its background. *Verify by* the presentation styles (`.transcript-view` selectable text and
  the distinct `.user-message::selection` rule in `ui/src/styles/features/agent.css`) and a browser
  check that highlighting a sent message shows a visible selection.

- **A15** (R30, R31) — `@` at a word boundary opens the picker and `@` inside a word does
  not; typing filters it; ↑/↓ move and Escape dismisses; accepting inserts `@<relative path>` plus a
  trailing space; Enter accepts while the picker is open and submits the unchanged prompt text once
  it is closed. *Verify by* a new `ui/src/components/chat/Composer.test.tsx`.

- **A16** (R32, R34) — The search endpoint lists a working directory's files, omits
  `.git` and Git-ignored files when the directory is in a worktree, refuses to return any path
  outside the working directory, bounds its result count, and returns `404` for an unknown agent;
  an unreadable working directory leaves the composer able to send. *Verify by* a new server test beside
  `internal/server/files_commands_test.go` and an unavailable-source case in
  `ui/src/components/chat/Composer.test.tsx`.

- **A17** (R32, R33) — A fake ACP session publishes a command list, `#`, `/`, and `@` open one picker
  containing every advertised entry, later complete updates replace the list, and accepting an entry
  inserts `/<advertised-name>` plus a trailing space (including `/$<skill>`). No update, an empty
  replacement, and a stopped/non-chat session leave prompt entry and submission usable. *Verify by*
  runtime mapping/snapshot tests, a server endpoint test, and `ui/src/components/chat/Composer.test.tsx`.
- **A18** (R35) — With a stopped chat agent open, the composer accepts and submits a
  prompt; the UI issues the ordinary prompt request and renders the user message and busy
  progression from the resulting events, and a rejected wake shows the server error while keeping
  the draft. *Verify:* `Composer`/chat component tests against a mocked prompt route for both
  branches; the end-to-end wake itself is FS-01.A17's server test.
- **A19** (R7, R36) — Distinct text entered in two chat composers survives navigation,
  remount, and page reload and restores only in its matching chat. An accepted prompt and manually
  empty composer remove their drafts; a rejected prompt restores and retains its exact text. A newer
  same-agent draft typed while an earlier send is in flight survives both that send's acceptance and
  its rejection. Agent
  deletion removes its draft, and retaining a twenty-first draft evicts the least recently edited
  entry, including its in-memory text, so a later restore cannot resurrect it. No draft is included in a transcript or prompt request before Send. *Verify:*
  browser-storage-backed `Composer` and deletion-event component/unit cases plus a manual
  reload/navigation check.

- **A20** (R37) — A closed ```mermaid fence in an assistant message renders a diagram;
  the same block renders as a code block while its fence is still open, and becomes the diagram once
  the closing fence arrives; neither a parent-only rerender after it settles nor a later streamed
  delta that appends prose after the closed fence replaces it with source or invokes Mermaid again;
  the source toggle returns the original text; a ```mermaid fence in a
  tool result, a diff, or a user prompt renders exactly as it does today. Replaying the identical
  durable events produces the identical rendered output. *Verify by* a new
  `ui/src/components/chat/renderers/AssistantText.test.tsx` covering the streaming, closed-fence,
  toggle, and non-assistant cases, plus a `transcriptStore` replay case.
- **A21** (R38, R20) — Diagram source carrying a script element, an HTML label, an
  event-handler attribute, and a click/interaction directive produces rendered output containing
  none of them and executes nothing; Mermaid external-image node syntax is rejected without invoking
  `parse` or `render` and makes no request; a returned style element or style attribute whose
  URL-bearing token is spelled with CSS identifier escapes is dropped and makes no request;
  a 50,001-code-unit or unparseable source leaves a visible code block with its note and the
  following events still render; and the reviewed injection seam is
  the only place in `ui/src` that inserts renderer-produced markup. *Verify by* injection,
  renderer-spy, request-spy, size-bound, and failure cases in the same renderer test, plus a
  repository check that asserts the single seam.
- **A22** (R37) — A real browser renders a diagram in a live streamed reply and in the
  archived transcript of the same session, correct under Core and Sky & Grove; switching between
  the two while the transcript remains mounted regenerates the diagram with the new palette. A
  compact graph uses the available transcript canvas at a readable scale, a wide graph stays within
  it, and scrolling away from and back to the bottom never exposes source or regenerates either:
  journey **J3** in `docs/features/USABILITY-REVIEW.md`.

- **A23** (R39) — With two chat panes expanded on the dashboard and the
  agent screen closed, an assistant delta for each agent appends to that agent's own pane and to no
  other; a permission request raised in one pane is decidable there and folds to a resolved chip
  (R4); a sequence gap for one pane refetches only that pane's transcript and leaves the other
  pane's rendered events unchanged; and a pane exposes no Files, Commands, Terminal, or runtime
  picker control while the agent screen still exposes all of them. A transcript request that is held
  open while newer deltas arrive, and a stale response that resolves after a newer one, both leave
  the displayed transcript carrying every delivered event and every resolved permission chip. — new
  `sse.test.ts` multi-open and delayed-response cases, a `transcriptStore.test.ts` case applying an
  out-of-order transcript, and a pane render test beside `ChatPanel.test.tsx`.

- **A24** (R40–R42) — Each of R40's original fifteen Chuck actions raised as an
  approval request executes with no `waiting_input` transition and no pending request, under a
  launch policy with `skip_permissions` false. A same-named tool advertised by a different MCP
  server, an unnamed approval request, and an ordinary file-edit, shell, and fetch request each
  still enter `waiting_input` and wait for a decision. The auto-allowed call is present in the live
  stream and the durable transcript with the auto-approved shape and an `auto_approve` resolution,
  and it is present again after the transcript is re-read. — `internal/runtime/permission_test.go`
  and `internal/server/integration_test.go`.

- **A25** (R43) — With no approval deadline configured, an undecided
  permission request is still pending, still `waiting_input`, and its tool still unexecuted well
  past the previous 180-second deadline; a decision made after that point resolves it normally and
  the turn continues. Cancelling the turn and stopping the agent each resolve it without executing
  the tool. With a deadline explicitly configured, the previous timed-out resolution, error, and
  rendering are unchanged. — `internal/runtime/permission_test.go` and
  `internal/server/integration_test.go`.

- **A27** (R44) — A denied permission, a cancelled one, and a timed-out one
  under a configured deadline each write one server-log entry carrying the agent id, tool name, and
  decision; an approved one does not claim the tool was withheld. —
  `internal/runtime/permission_test.go`.

- **A26** (R40, R43) — In a browser, a pipeline run whose stage agent reports
  its result advances with no approval prompt shown to the person, while a file edit the same stage
  agent attempts still raises a prompt that waits for them; leaving that prompt undecided for longer
  than three minutes and then approving it lets the stage continue rather than failing it.
  *Verify:* journey **J14** in `docs/features/USABILITY-REVIEW.md`.

- **A28** (R45) — For a running chat agent on a fast-declaring model the
  header renders a fast-mode toggle; activating it applies without any further control, leaves the
  agent running with the same conversation and the same process, and confirms the new state; the
  agent's stored fast mode is the applied value afterwards; a rejected apply returns the toggle to
  the agent's actual fast mode with a visible error rather than showing the change as active; and
  the toggle never reveals **Switch** nor appears in a switch-runtime request body. *Verify by*
  `ChatPanel.test.tsx` and a server test asserting the applied value is persisted and that no
  process restart occurs.
- **A31** (R48) — Sending to a `busy` chat agent is accepted rather
  than refused, holds exactly one message, and delivers it as the next turn once the current turn
  ends, in the agent's transcript exactly once; a second send replaces the held one rather than
  queueing two; the held message is absent from the durable transcript and the search index until it
  is sent; and a task assignment, pipeline stage instruction, and mail wake each still fail closed
  against a busy agent. *Verify by* chat-runtime tests over a `fakeacp` turn that assert the held
  message reaches neither the provider nor the runtime transcript before release and runs exactly
  once after it, the prompt-route tests in `internal/server/queue_steer_test.go`, and the existing
  dispatcher/pipeline tests asserting the refusal is unchanged.
- **A33** (R50) — Against a runtime advertising steering, **Steer**
  delivers into the running turn without ending it, and the message appears once in that turn's
  transcript; against a runtime that does not advertise it, no Steer control is rendered at all while
  Send still queues; Steer with an empty composer and a message held delivers the held one and clears
  the hold; a turn that ends between click and delivery results in the message running as its own
  next turn with that outcome reported rather than silently dropped; and a refused message leaves the
  composer's text in place with the reason. *Verify by* chat-runtime tests over `fakeacp` scenarios
  that advertise and withhold steering plus one that reports the adapter's new-turn outcome,
  `ChatPanel.test.tsx` for control presence, and `Composer.test.tsx` for the two outcome messages,
  the empty-composer promotion, and the refusal.
- **A32** (R49) — Cancelling a turn with a text-only message held sends it as the
  next turn; stopping the agent with an empty composer returns the text to that agent's composer
  draft; stopping it with text already in the composer discards the held message and leaves the typed
  text untouched; and a dashboard restart clears the held message. *Verify by* `Composer.test.tsx`
  for the two stop branches against the existing draft store, and a runtime test for
  cancel-then-send. A browser remount rehydrates the still-live hold and its sequence boundary from
  the dashboard; a dashboard restart clears it because the runtime field is intentionally in-memory.
- **A30** (R47) — Choosing an effort in the chat header applies it
  without revealing or requiring **Switch**, leaves the agent running with the same process and
  conversation, and persists as the agent's effort; a rejected apply returns the select to the
  agent's actual effort with a visible error; changing backend or model still stages and still
  reveals **Switch**, shows the staged model's default effort disabled, and sends no effort in
  that switch request; reselecting the running model restores its actual effort. A reply
  that arrives after a newer agent update leaves the newer values on screen. *Verify by* `ChatPanel.test.tsx`
  covering both groups, and a server test asserting the applied effort is persisted with no process
  restart.
- **A29** (R46) — A model declaring no fast-mode capability renders no
  toggle; an agent launched asking for fast mode whose session did not offer it renders fast mode
  off with the model-does-not-offer-it reason rather than on; and a stopped or archived chat agent
  renders its fast mode as static text with no toggle. *Verify by* `ChatPanel.test.tsx` and
  `ArchiveAgentPage` header tests.

- **A34** (R51) — In an assistant message, a link whose target is a
  relative path, an absolute path, and a `file://` path each open the viewer with no browser
  navigation and no route change, a `:line` suffix is carried through to the viewer, a bare file
  name with a line suffix (`README.md:12`) is a file link rather than a URL scheme, a `:start-end`
  range cites its start line, an `https:` link keeps its ordinary behavior, and a bare path written
  in prose renders as text with no link. *Verify by*
  `ui/src/components/chat/renderers/AssistantText.test.tsx` and
  `ui/src/components/chat/renderers/filePath.test.ts`.
- **A35** (R52) — Opening a file renders its text with line numbers,
  scrolls to and marks a cited line, replaces the open file when a second is opened, re-reads on
  **Reload**, and offers **Rendered**/**Source** only for a Markdown file with the rendered form
  going through the sanitized renderer, whose relative links resolve against the viewed file's
  directory. *Verify by* `ui/src/components/chat/FileViewer.test.tsx`.
- **A36** (R53, R54) — With a file open, a wide transcript region renders
  the viewer as a docked left column beside a reflowed transcript and a narrow one takes the width
  from the transcript, with the conversation's own content unchanged in both; a file link inside an
  expanded dashboard chat pane navigates to the agent screen with that file open instead of opening
  a panel in the pane; and `?file=`/`?fileLine=` survive a reload and are cleared by **Close**.
  *Verify by* `ui/src/components/chat/FileViewer.test.tsx`,
  `ui/src/components/grid/DashboardChatPane.test.tsx`, and
  `ui/src/components/chat/ChatPanel.test.tsx`, with the rendered docked/reflowed forms exercised in
  journey J3.
- **A37** (R55) — A path outside the session working directory, a symlink
  escaping it, a target replaced with an escaping symlink after its kind is checked, a `.git` path, a
  missing file, a directory, a socket, a FIFO, non-text content, and an absent working directory
  each return their typed refusal without opening anything outside the directory and without
  blocking on the FIFO; a file inside the directory that cannot be opened is refused as unreadable
  rather than as outside the directory; an
  oversized file returns its labelled partial read; a Git-ignored file inside the directory reads
  successfully; and each outcome renders as its stated reason in the viewer while the transcript
  stays usable. *Verify by* `internal/server/fileread_test.go`,
  `internal/server/fileread_unix_test.go`, and
  `ui/src/components/chat/FileViewer.test.tsx`.
- **A38** (R56) — A fake adapter whose active turn settles before it
  handles a Steer request returns `promptRequired` without emitting a detached turn; Chuck
  submits the unchanged text once through the ordinary prompt path, reports `new_turn`, keeps the
  agent busy until that prompt's terminal event, and lets Send and Cancel arbitrate against that
  host-owned turn. The transcript contains one user message and one terminal outcome. A provider
  that returns `startedNewTurn` is covered as an incompatible legacy contract, not as a passing
  fallback. *Verify by* focused runtime and route tests over a fake ACP scenario plus the Composer
  outcome test.
  When Cancel claims the reserved fallback before its prompt is written, the peer receives no
  fallback prompt, the exact correction is offered for unsent recovery, and the reserved turn
  ends cancelled. A separate queued Send keeps its own turn. *Verify by*
  `internal/runtime/queue_steer_test.go` using peer receipt logs and SQLite recovery.

- **A39** (R57) — Root and child reasoning chunks stream into one collapsed disclosure
  per reasoning span, remain readable while opened, and never enter transcript reads, archive,
  search, annotation, context-pull or clone data; reload removes them. *Verify by* runtime mapping,
  transcript-store and rendered chat tests over interleaved root/child reasoning.
- **A40** (R58) — A negotiated fake ACP child announces before its output, renders and
  durably replays nested text/tools/diffs/permission/outcome under its parent, and associates a
  child permission with the ordinary parent approval flow. Without bilateral negotiation the
  provider's legacy tool-call form remains ordinary tool activity. A loaded orphan renders
  `disconnected` without being reported failed. No child produces an agent row, task, pipeline stage
  or archive result. *Verify by* runtime persistence/API tests and transcript rendering tests
  covering live, reload, archive and orphan reconstruction.
- **A41** `(planned)` (R59) — A root task and child task each render exactly one lifecycle row tied
  to their tool call; targeted Stop addresses only the chosen task, success waits for its terminal
  update, failure stays retryable, and reload/resume reconstructs active and terminal rows without
  duplicated output. A non-advertising runtime exposes no Stop control. *Verify by* capability,
  normalization, stop-routing, replay and component tests plus a focused real-browser task journey.
- **A42** `(planned)` (R60–R61) — A canonical tool name wins over a misleading title while an old
  unnamed event keeps the fallback; paginated load/fork history has no missing or duplicate durable
  event; completed MCP elicitation leaves no pending permission; and existing diff events preserve
  their path/content correlation. Plan updates produce no product event. *Verify by* fake-ACP wire
  tests and a credentialed Codex 1.12.0 compatibility receipt.

- **A43 (shipped 2026-09-26)** (R62) — The live chat header renders its existing controls in the compact
  left-hand identity band, and a header context-menu activation copies the exact `agent_id`; an
  injected clipboard refusal produces visible error feedback. *Verify:* `ChatPanel.test.tsx`,
  presentation styles, and a real-browser check at 1024px and a wider desktop viewport.

- **A44 (shipped 2026-09-26)** (R63) — Right-clicking selected event text exposes Copy and Annotate; Copy
  writes the exact selection and does not create a draft, while Annotate keeps the clipped selected
  excerpt. With no selection only whole-event annotation appears, and annotations-disabled events
  retain the native context menu. *Verify:* `TranscriptView.test.tsx`.

- **A45 (shipped 2026-09-30) (R64)** — From a live or archived conversation, absolute, `file://`, symlinked,
  and rendered-Markdown links each open a regular UTF-8 file outside the session working directory;
  a `.git` file opens too. A hand-edited `?file=` address reopens the same outside file, and an
  absolute file remains readable when the archived session's working directory is gone. The viewer
  displays the effective path and preserves line selection, explicit reload, read timestamp,
  truncation labelling, Markdown source/rendered modes, and replacement by the next file. Relative
  links still use the session working directory and fail with `workspace_unavailable` when that
  base is gone. Directory, socket, FIFO, non-UTF-8, missing, and unreadable targets retain their
  typed refusals; composer search and the remote-control listener cannot discover or read an outside
  path. *Verify by* focused server route tests, file-link and viewer component tests, the remote
  allowlist test, and journey J3 with one outside-workspace link.

- **A46 (shipped 2026-09-30) (R65, FS-13.R25)** — In source mode, right-clicking a selection spanning part
  of one line or several lines offers Copy and Annotate, copies the exact text without a draft, and
  adds an annotation draft with the displayed file path, containing 1-based line range, clipped
  excerpt, and empty instruction. In rendered Markdown the same action records the displayed path
  and excerpt without line numbers. Empty, whitespace-only, cross-surface, loading, and refusal
  selections create no draft and keep the native menu. A file draft and transcript draft appear in
  one pending tray; replacing or reloading the file leaves both point-in-time drafts unchanged.
  The live and archived viewer forms behave alike, with the existing archived-target restrictions.
  *Verify by* file-viewer, transcript-composition, tray, and annotation-store component tests plus
  journey J13 extended with a loaded-file selection.

- **A47** (R66, FS-02.R62) — The full agent screen and its expanded project-dashboard
  card show the same exact used/total token reading and rounded percentage from one live state
  update; a percentage-only state keeps the existing label on both surfaces. *Verify:*
  `ChatPanel`, `AgentCard`, and shared `ContextBar` component tests.
- **A48** (R67, R59, R50) — Against a fake runtime that backgrounds a running command
  on Steer, the steered message appears in the turn, the command's tool call shows as continuing in
  the background, its background task row reaches `completed` with its output, and targeted Stop
  works on a second backgrounded command; Chuck sends no cancel. A runtime that aborts the tool on
  Steer renders exactly as today. *Verify by* fake ACP runtime tests
  (`TestSteerThatBackgroundsTheRunningTool`), transcript and phone component tests, and the
  credentialed Claude steer in the TS-06.R31 smoke (owed).
- **A49** (R68) — A fake runtime's `info`, `warning` and unknown-severity notices
  render as compact rows (unknown as `info`) between the surrounding messages, survive reload,
  archive and phone replay in order, and change no agent state, unread or notification count; a
  runtime without notice support still shows its advisory as message text. *Verify by* fake ACP
  runtime tests, transcript replay tests, `ChatPanel` and phone-render component tests.


- **A50** (R48–R50, R69) — Open the individual conversation for a participant currently
  taking a room turn, observe its Think Tank identification, then exercise normal Send and
  supported Steer separately. Send stays queued behind the current turn; Steer retains its existing
  immediate/fallback behavior and private transcript record. The shared room records only the room
  contribution and does not import the private instruction as shared user input. *Verified by:*
  agent composer/room fake-provider integration tests and FS-21.A23's rendered steering journey.

- **A51** (R40–R41, R70) — With ordinary approval policy, invoke both room tools and an
  ordinary gated tool in the same room turn. Room actions proceed without human approval and are
  recorded; the ordinary tool still waits for its usual approval. A nonmember or stale contribution
  is refused server-side without bypassing authority. *Verified by:* runtime permission/MCP room
  integration tests, with catalog membership derived from actual tool registrations.

- **A52** (R71) — FS-21.A33's rendered navigation journey checks compact participant/
  judge chat cues, the Think Tank tab, multiple/ended memberships and ordinary private Send/Steer;
  long goals do not push the first message below a large room banner. *Verify:* ChatPanel tests
  plus that real-binary rendered journey in every appearance at desktop floor/wide widths.
- **A53** (R72) — FS-21.A37 checks exact, single judge synthesis results live, replayed
  and archived, including room deletion and failed/stale completion. *Verify:* state/HTTP/projection/
  UI tests and A37's rendered journey.

- **A54** (R73, R75) — Stream root and child reasoning interleaved with messages/tools.
  Thoughts start open; collapse one span and stream more chunks without reopening it, while
  other and later spans stay open and toggle independently. Reopen, pause for permission, resume and complete: permission waiting preserves live choices;
  completion closes all thought/tool detail, and the next turn starts thoughts open again.
  *Verify:* reasoning/transcript component tests and a real-binary fake-ACP rendered journey.
- **A55** (R74–R75) — Complete a long multi-tool turn with several assistant passages
  and a final passage. Only user input, response, outcome and one compact activity control remain
  in the root exchange. Opening/reclosing reveals the earlier messages/tools/diffs in order with
  attribution and ordinary inspection. Include in-turn Steer, text merged across chunks, child
  activity, no text after the final tool, and a tool-only turn; no prose-based guessing or invented
  final response occurs. Reopen an older turn while a newer turn finishes: it stays open.
  *Verify:* shared projection/component tests plus the long-chat rendered journey.
- **A56** (R76) — Exercise approval pause/resume, cancellation, fatal failure and
  truncated historical activity, with and without partial text; retain visible actionable
  approvals and truthful outcomes while detail collapses only at a proven terminal boundary.
  A background task outlives its root turn: its status/Stop remain usable and its eventual outcome
  follows the runtime. *Verify:* lifecycle/projection/UI tests and fake-ACP rendered scenarios.
- **A57** (R75, R77) — Reload existing completed history and open it from Archive:
  activity starts closed, original durable content and annotation targets are unchanged, and
  absent thoughts produce no controls. Reopening available memory-only thoughts before reload
  works; reconnect/reload removes them under R57. Compare full chat, dashboard pane and phone;
  attempt activity cannot swallow a canonical room contribution/synthesis.
  *Verify:* projection/replay/component tests, transcript API regression and rendered navigation.
- **A58** (R75, R77) — Read a long multi-turn chat at the supported desktop floor,
  a wider width, a narrow dashboard pane and 390px phone width in Core, Sky & Grove and Studio.
  Activity stays visually subordinate; final responses remain readable without stacked intermediate
  bubbles. Open/close by keyboard and pointer, complete while focus is inside activity and while
  scrolled above the tail, and follow completion at the bottom; controls/focus remain reachable
  without clipping or unnecessary layout animation. *Verify:* real-binary rendered journey with
  reduced-motion check; source inspection alone cannot satisfy this acceptance item.

- **A59** (R78) — In live chat, an expanded pane and archived chat, activate a web link
  by pointer and keyboard, then exercise both right-click actions, including inside a table and
  with selected text. The conversation stays open, Copy link yields its destination, and selection
  copy/annotation still work. Check modifier/middle click, clipboard refusal, local-file viewer,
  fragment/mail behavior and dangerous URLs remaining inert. On the phone, tap a web link.
  *Verify:* focused renderer/menu tests and a real-browser interaction check. Exercise desktop
  links in all three appearances; on the Core-only phone, tap the link and prove a separate page
  opens while the conversation remains unchanged.
- **A60** (R79) — Read a multi-row table with headers, left/center/right alignment,
  long links and inline code at 1024px/wider desktop, in a narrow pane, archived chat and rendered
  file viewer in Core, Sky & Grove and Studio. At 390px, check the Core-only phone experience
  under FS-20.R16 and TS-08.R73. Dividers and increased padding are perceptible; cells remain
  selectable, alignment is preserved and wide content scrolls locally without page overflow.
  *Verify:* real-browser rendered checks and focused
  GFM structure/alignment and presentation checks.
- **A61** (R80) — Full chat, expanded pane and phone offer no Commands tab;
  remaining views work, `?tab=commands` opens Transcript, and command activity survives reload.
  *Verify:* chat/phone component tests and rendered navigation; FS-05.A23 covers tracking.

- **A62 (implemented 2026-10-13)** (R81–R83) — Pick a file, drop multiple files, paste an image and ordinary text,
  remove one attachment, then send text-plus-files and image-only messages. Verify exact order and
  contents at a fake ACP peer and exactly one user message. Repeat full chat, expanded pane and
  paired-phone picker/paste where supported. *Verify:* component tests, HTTP/runtime integration
  tests and a real-browser journey; pinned Claude/Codex live image receipts are required separately.
- **A63 (implemented 2026-10-13)** (R82, R85) — Open wide/tall images from draft, user transcript, assistant output
  and local Markdown link. Close with button, Escape and backdrop; verify focus restoration,
  keyboard containment and unchanged draft/scroll. Corrupt/missing images show a repairable state.
  *Verify:* real-browser checks in Core, Sky & Grove and Studio on desktop and Core on phone,
  plus renderer/modal tests; remote-image fixtures assert no external image request.
- **A64 (implemented 2026-10-13)** (R83–R84) — Send, queue, withdraw, wake a stopped agent, fail delivery, retry,
  reload, restart and archive with attachments. Verify exact bytes remain viewable and drafts are
  recoverable, with no duplicate agent consumption. Clone completed history, delete its source,
  and verify the clone's independent image/file copies remain readable. Delete the conversation and verify its owned
  attachments are removed without touching original files. *Verify:* server/runtime persistence
  and failure-injection tests plus paired-device and archive browser journeys.
  Specifically restart with an attachment-bearing hold: it is released for explicit recovery,
  not automatically sent; a newer draft survives and old bytes remain available. A32 retains the
  legacy text-only restart behavior.
  A stopped agent with a snapshot predating image negotiation can submit an image from the
  desktop wake composer without manual Resume; the fresh provider accepts or visibly refuses it
  before consumption. Desktop and phone composers treat an unknown image capability as eligible
  for server validation; a saved explicit image refusal still blocks Send and preserves the draft.
- **A65 (implemented 2026-10-13)** (R86) — Test the chosen limits at and beyond each boundary, malformed metadata,
  misleading MIME/name, incomplete upload, unavailable capability, and storage failure. Typed text
  and accepted attachments survive rejection; concurrent sends preserve newer drafts. *Verify:*
  negative API tests, component tests and bounded-allocation checks.
  Delay acceptance in one tab while another saves a newer file selection. Open a fresh tab and
  verify the unsent files and their bytes restore. Also check that accepting the last file clears
  the draft's attachment indicator once its send receipt is settled. *Verify:* `chat-attachments-browser.mjs`.
  For dropped folders, also check the generated name against the host's rules, the exact archive
  byte, entry and directory depth limits, and ordered admission while a read is stalled.
  *Verify:* `attachmentDrop.test.tsx`, `folderArchive.test.ts`.
- **A66 (implemented 2026-10-13)** (R87) — A transcript containing a tool call, a diff and assistant
  text renders the tool call and text but no diff row on desktop and phone; a Files-tab Diff reveal
  renders only the requested diff. *Verify:* `TranscriptView.test.tsx`, `AgentScreen.test.tsx`.
- **A67 (implemented 2026-10-13)** (R88) — A running chat agent whose fake adapter advertises
  three modes shows them with the current one selected; choosing another applies it through the
  advertised option and the selection follows the reported mode; a refusal restores it with the
  reason; an unoffered mode never reaches the provider; no advertisement shows no control.
  An empty legacy set reply preserves both unchanged and changed provider reports and surfaces
  an ignored selection; without a notification it accepts the requested mode. Config-option
  replies continue to follow the effective reported value.
  *Verify:* `session_mode_test.go` (runtime and server), `PermissionModeToggle.test.tsx`.
- **A68 (implemented 2026-10-15)** (R3) — A transcript at the bottom whose content grows after
  render, including growth the browser compensates with its own scroll, stays at the bottom with no
  **Jump to latest**; a reader who scrolled up stays in place until choosing **Jump to latest**.
  *Verify:* `TranscriptView.test.tsx` ("TranscriptView bottom follow"); J3 reload of a
  diagram-bearing agent.
- **A69 (implemented 2026-10-15)** (R89) — A non-running chat agent with status `error` and detail
  `process exited` shows an **Error** badge, the stopped-on-error notice with its restart hint, and
  **Resume**; a silent mid-turn crash records detail `process exited`.
  *Verify:* `ChatPanel.test.tsx` ("distinguishes a chat agent stopped on error…", "surfaces a
  rejected Resume"), `permission_test.go` `TestCrashMidTurn`; J11.
- **A70 (implemented 2026-10-16)** (R90) — Withdrawing a held text message from the desktop
  composer, the pending tail, or the phone leaves its text in the composer; with text already
  typed, both remain, withdrawn text first. A rejected withdrawal leaves the composer unchanged.
  An attachment-bearing withdrawal shows the recovery offer instead. Unsaved typed text survives a
  storage failure on desktop and phone; overlapping withdrawals restore one copy; a failed recovery
  read offers a load retry that does not withdraw again, and a retry that fails again shows a new
  outcome. A failed ordinary read, such as opening a stopped chat, shows no withdrawal notice.
  With a released text receipt, successful durable draft restoration dismisses only that receipt;
  a subsequent recovery read does not offer a duplicate. If saving the draft fails, recovery remains.
  *Verify:* `Composer.test.tsx` ("withdraws the held message…", "puts the withdrawn text ahead…",
  "turns a withdrawn attachment hold…", "leaves the composer unchanged…", "keeps newer typed
  text…", "reports a recovery read…", "restores the held text once…"), `AgentScreen.test.tsx`
  ("withdraw returns the held text…", "withdraw keeps text typed…"), `TranscriptView.test.tsx`
  ("offers to load a withdrawn attachment message…", "does not claim withdrawal…", "shows a new
  outcome…").

- **A71** (R92) — Read representative Markdown with long paths/URLs/inline code,
  nested lists, blockquotes, wide tables, long fenced lines, diagrams and a long filename.
  Verify untagged prompts wrap legibly while wide highlighted code scrolls locally.
  At 1024px and wider desktop widths in Core, Sky & Grove and Studio, prose remains contained
  and legible, document/page horizontal overflow is absent, needed technical scrolling stays
  local, and header actions remain reachable. Check both adjacent and focus forms plus the
  existing room file viewer. *Verify:* real-browser geometry and visual inspection, shared
  Markdown/viewer component cases and presentation checks.
- **A72** (R93, R96) — From a file link in live and archived chat, resize both
  boundaries by pointer and keyboard, reset, open/collapse/remove annotations, and narrow/widen
  the window. Check initial file priority, minimum widths, proportional recovery, overlay fallback
  leaving the file unobscured, and no page overflow. Replace the file and retain sizing; reload
  and restore default sizing with the same URL-addressed file. A dashboard link still opens the
  agent page. *Verify:* layout state/component tests and a real-browser journey at 1024px,
  1440px and a wider viewport in every desktop appearance.
- **A73** (R94–R95) — Scroll a loaded file and transcript away from their starts,
  type a composer draft, and create both file and transcript annotation drafts. Focus the file,
  edit an annotation, open a different relative file link, Reload, then return by button,
  Escape and backdrop in separate passes. The same tray works inside focus, no layout action
  refetches the file or loses a draft, and returning preserves context. Check keyboard trapping,
  inner-menu Escape, focus restoration and Close file. Repeat with an archived source, a refusal
  and a partial file; let transcript events arrive underneath the modal. *Verify:* viewer/tray
  integration tests and a real-browser task journey in all desktop appearances.
- **A74** (R95–R96) — Switch Rendered/Source after scrolling each, enter/leave focus,
  replace the file, and open a cited source line. Check independent display positions, retained
  read timestamp across layout changes, explicit Reload, stale-read suppression, default docked
  reopening from a copied/reloaded address, and unchanged point-in-time annotations. Assert that
  layout changes add no file read, durable event, prompt or browser-storage write. *Verify:*
  focused viewer/workspace tests and the A73 browser journey.

- **A75** (R97) — Inspect the new reader controls, resize announcements, tooltips,
  loading/refusal/partial states and accessible names in both presentations. All Chuck-authored
  copy is intentional English, with no accidental Chinese characters; source contents, paths
  and captured excerpts remain unchanged. *Verify:* component assertions against the specified
  English labels, a review of added UI literals and A71–A73's rendered journeys. Do not implement
  character stripping or reject legitimate non-English file content to satisfy this check.

- **A76** (R98) — With a project holding three running agents (one `busy`, one
  `waiting_input`, one `idle`), a stopped agent and an archived agent, plus a running agent in
  another project: the busy agent's page lists exactly the three running siblings in dashboard
  order, the current one marked and not a link, the waiting one emphasized. One click opens the
  waiting agent's page with its own transcript and draft. Switching from a terminal agent, or
  with the Files list open, opens a chat sibling on Transcript, and a staged unswitched runtime choice
  does not carry to a sibling with the same runtime. Starting the stopped agent adds it and
  stopping one removes it without a refresh; a state change reorders nothing. Viewing the stopped
  agent shows it as current among the running siblings. Seven running agents show five entries
  (including the current one) and a keyboard-operable `+2`. A project's only running agent shows
  the unchanged breadcrumb; archived pages are unchanged. *Verify:* focused breadcrumb/ChatPanel
  component tests and one rendered pass with `fakeacp` agents at 1024px.

- **A77** (R52) — Open compact JSON and switch Formatted/Source; Source preserves the exact
  text and a cited source line still scrolls and marks correctly. Invalid and truncated JSON
  remain source. Short code has a content-sized background and long code scrolls locally. Open
  a supported raster image, Reload it, and replace/close it; verify fitted aspect ratio, decode
  failure feedback and Blob URL cleanup. Corrupt/oversized images are refused. Right-click a
  file link with and without a selection: Copy path copies its target without a line suffix,
  rendered-file-relative targets resolve against that file, and annotation and Copy failed
  feedback remain usable. *Verify:* `FileViewer.test.tsx`, `webLinks.test.tsx`,
  `internal/server/fileread_test.go`, and `file-reader-journey.mjs` across desktop appearances.

A76 is covered by `ui/src/lib/agentSiblings.test.ts`, the `ChatPanel sibling agents` tests and
`ui/scripts/breadcrumb-live-check.mjs` against the stress fixture's seven `fakeacp` agents.

A71–A75 are covered by `readerLayout.test.ts`, `ReaderWorkspace.test.tsx` and the existing
`FileViewer`/`AnnotationTray` tests, plus `ui/scripts/file-reader-journey.mjs` (live and archived
pages, Core/Sky & Grove/Studio at 1024, 1440 and 2137px, nested New task launch) and
`ui/scripts/room-render.mjs <out> file` for the room viewer.

**A78** (R99) — Barrier-driven tests interleave provider output, active/inactive
annotation, notices, switch markers and resume, asserting unique increasing durable and observed
sequences for history publication. Control observations assert per-domain ordered settlement,
reentrant notice safety and no successor before terminal acknowledgement. Inject append,
required-sync and index failures separately; verify truthful health/gap recovery, no ambiguous
input replay and correctly authorized task/room/quota cleanup, including failed room-state writes.

**A79** (R100) — Delayed/lost Steer replies, turn completion and two-device hold
replacement preserve newer drafts and actual withdrawn text/attachments. A promoted Steer applied
before timeout is not followed by an automatic duplicate prompt. Definite pre-consumption refusal
can restore its original hold; unknown consumption requires explicit recovery. Test desktop,
phone and CLI callers with actual provider-submission counts in controlled fixtures.
After successful promoted Steer, a loaded uncertainty card disappears; a pre-success GET completing
later cannot restore it, and unrelated older uncertain input remains recoverable.

- **A80** (R101–R102) — Follow A → B → C in a mounted conversation, return to A and
  verify its in-memory snapshot/read timestamp, display mode and scroll. Reopen A at a cited line
  without creating a duplicate. Reorder by pointer and keyboard; close background, middle-active and final tabs.
  Repeat in Focus file, archived chat, a room with equal relative paths from two sources, and
  the phone's permitted file reader. Annotation drafts survive. *Verify:* shared tab-controller
  and surface integration tests plus desktop/room/phone browser journeys, including long names,
  overflow, focus restoration and all supported appearances.
- **A81** (R103) — Open and reorder several files, leave for another conversation
  or room, return, then reload. Verify isolated tab sets, restored active tab/modes/positions and
  fresh file reads. Open a direct file/line URL against a saved set and verify target precedence.
  Remove one file and refuse another; each error stays in its own closable tab. *Verify:* saved
  state/URL integration tests and navigation/reload browser journeys in desktop conversations,
  rooms and phone Files. Test unavailable/corrupt browser storage without losing the current
  reading task, and confirm saved data contains no file contents or read timestamps.
- **A82** (R104–R106) — Open 50 files in one owner and fill 500 saved tabs across
  owners: one more is refused without eviction or an unwanted read, while opening an existing
  tab works. Close a tab and admit another; close the final one and reload to verify it stays
  closed. Back hides an open desktop reader without deleting tabs; revisit restores them, and
  direct/Forward file URLs select their requested file. At phone widths, use Files tabs,
  follow permitted and refused links, then navigate and reload. Assert reads stay on the
  tracked-file route, source/path data never grants authority, and no room screen appears.
  *Verify:* independently specified cap/history/storage tests, surface integration tests,
  unchanged remote route/filter tests and real desktop/phone browser journeys; retain a paired
  phone gate for touch reordering and reconnect on an actual device.
- **A83** (R107, R59, R67) — Against a fake runtime, start two background
  commands, one owned by a native child: the composer shows **2 running** and no transcript-tail
  list exists. The popover lists both oldest first with shortened names, elapsed time and the
  child owner; selecting one scrolls to its tool call. Stop one: it reads Stopping… until the
  runtime's terminal update, then leaves the popover and the indicator reads **1 running**; a
  refused stop keeps the row with a retryable error. When the last task completes the indicator
  disappears and both tool calls keep their finished labels. Stopping the agent while a task
  still reads running removes the indicator. Reload, archive and phone views show no indicator or
  list. *Verify:* indicator/popover component tests, `ChatPanel` tests for
  absence and count, phone render test, and a fake-ACP rendered scenario.
- **A84** (R108, R2, R26, R67) — Label oracle over fixtures drawn from retained real
  transcripts. A Claude call with a description shows that description. Codex commands show:
  `git status --short && …` as `Ran git`, `cd ui && npm test` as `Ran npm`,
  `FOO=1 /usr/bin/env python3 x.py` as `Ran python3`, and an empty or unparseable command as
  `Ran a command`. `Read file '/a/b/SKILL.md'` shows `Read file SKILL.md`. An untitled, unnamed
  call shows `Used a tool`, and a 2,000-character multi-line title renders as one clipped line.
  A failed Claude result fenced with `Exit code 1` reads `failed` plus its first meaningful
  line. A `content: null` Codex failure reads `failed`. No argument expansion or output body
  exists live, in archive, on the phone or inside a child. A pending permission still shows the
  full command. The working indicator names the in-progress call. *Verify:* label/reason
  unit tests (`toolLine.test.ts`), `TranscriptView`/`ChildActivity`/phone `AgentScreen`
  component tests and `ui/scripts/turns-journey.mjs` over fakeacp's `activity_showcase`
  (nested child and background command lines). `PermissionPrompt` is unchanged, so
  `PermissionPrompt.test.tsx` still covers the request it shows.

- **A85** (R109) — Open self-contained HTML in a conversation, archived conversation and room:
  embedded styling and an inline button script work inside the existing file tab, with Source,
  cited-line precedence and Reload intact. Verify no parent/storage/API-response access or initial
  subresource/fetch loading, no preview annotation control, and containment at docked/focused sizes.
  Right-click a link, saved tab, viewer path and the preview itself; **Open in browser** dispatches
  only on explicit selection, uses the right session/source path and reports failure. Phone may
  preview tracked HTML but cannot request a host browser launch. Verify component/menu tests,
  actual HTTP route dispatch tests and a focused Chromium journey. For a modal, verify Escape
  and focus return from the file's own frame. Follow a link in the frame and verify that Tab out
  then Escape, Close and backdrop still dismiss. Native default-browser launch
  remains a separate OS receipt when not exercised.

- **A86 (R110) —** Repeatedly rewrite a selected text file during an active agent turn:
  the old content remains readable with one small status spinner, no blocking layer, no layout
  shift and no per-write announcements; one settled update preserves mode and reading position.
  Repeat with image/HTML previews, a text selection, a hidden page, tab switches, reconnect,
  deletion and a delayed stale response. Background tabs do not fan out reads; selection rechecks
  them. *Verify:* deterministic timer/request-order component tests, HTTP freshness tests and a
  rendered desktop/phone journey, including reduced motion and all supported desktop appearances.
- **A87 (R111–R112) —** Edit source in live/archive/room and Focus file; save and
  independently inspect exact disk bytes, unchanged transcript/agent-turn state and correct room
  source. Cancel explicitly discards a changed draft. Image/truncated/unwritable files explain
  read-only state, and phone cannot write through UI or direct HTTP. *Verify:* handler/filesystem
  and shared-reader tests plus a rendered edit/save/cancel journey.
- **A88 (R112) —** Start an edit, change the file externally and attempt Save: compare
  current disk text and draft without losing either; revise against the displayed version and
  retry deliberately. Exercise delete/recreate, permission denial, lost save response and newer
  edits arriving during Save: their text survives, their base advances only for the same edit
  lineage, and a second Save does not conflict with Chuck's own first write. Close/reopen tabs,
  navigate and reload to recover unsaved drafts;
  simulate browser-storage refusal/full capacity without silent eviction or a false recovery
  promise. Exercise two concurrent Chuck saves and verify only one accepts the shared base;
  document the remaining noncooperating external-writer race. *Verify:* adversarial
  filesystem/handler tests, draft-store/request-order tests and a rendered conflict/recovery journey.

- **A89** (R113) — In a real desktop browser, hold Backspace across a line break and
  undo once to restore the full burst and caret. Redo restores the deletion. Repeat with fast
  discrete Delete presses, then with two bursts separated by a pause or caret move. Delete a
  selection, including the entire draft, and restore it as one step. Switch agents and complete
  a send to verify that undo cannot resurrect another draft or submitted text. Reload to verify
  the current draft still restores. *Verify:* focused edit tests and a rendered keyboard journey.
- **A90** (R114–R115) — Type `1. First`, continue with Shift+Enter, then nest the new
  item with Tab, continue its child numbering, and return to the parent level with Shift+Tab.
  Indent an existing item in the middle of a list and undo the move. End an empty item, undo a
  generated marker to leave a plain newline, and check prose, code fences, and pasted lists.
  Accept an autocomplete result with Tab and exit a list via Escape then Tab. Send with Enter
  and check the exact visible text reaches the prompt and transcript. *Verify:* focused editing
  tests and a rendered journey through agent chat and the expanded dashboard pane.
- **A91** (R116) — In the middle of a draft, accept a file using the keyboard and
  a command using the pointer. Undo each acceptance once and check the full draft and caret
  match their pre-acceptance state. Redo and check the same result and trailing space return.
  Verify only the visible draft persists across reload and no edit sends a prompt. *Verify:*
  composer integration tests and the rendered keyboard and pointer journey.
- **A92** (R117) — End a turn each way: normal completion, Cancel racing completion, a provider
  failure carried inside a successful result, a quota refusal, a failed prompt call and a process
  exit mid-turn. For each, the status, the `turn_end`, quota settlement and inline-mail read state
  agree. *Verify:* runtime and server integration tests driven from one emitted event per case.
- **A93** (R118) — Send a prompt with the sequenced event arriving before the response and after
  it; send the same text twice in one turn; queue a follow-up whose text equals an earlier prompt.
  Each prompt renders once and the queued tail clears only for its own delivery. *Verify:*
  transcript store and composer tests using the real client serializer for both arrival orders.
- **A94 (implemented 2026-11-20, R119; native Finder check owed)** — In desktop chat, reveal a file from its transcript link and tracked
  row. Verify the exact file is selected in Finder, existing context actions remain available, and
  a missing or out-of-scope file yields an explanation. A paired phone cannot trigger a reveal.
  *Verify:* menu and server boundary tests plus a local Mac Finder check.
- **A95 (implemented 2026-11-20, R120)** — Open a CSV with quoted commas, line breaks, escaped quotes, empty cells
  and formula-like text. Check literal table values and scrolling. Sort numeric values such as
  2 and 10 ascending and descending, verify ties and empty cells, then keyboard-activate a text
  column and verify it starts ascending. Enable **First row contains column names** on a file
  with headers and verify its labels stay fixed while its numeric data sorts numerically.
  Switch to Source and inspect exact text in file order.
  Repeat with a line citation, malformed input, and a partial read. *Verify:* viewer tests and a
  rendered preview journey from chat and project Files.

- **A96** (R121–R122) — Seed Codex with `$review` and `help`, and Claude with
  `review` and `help`. Check Codex suggests only `review` even with an empty query, offers no
  commands when the skill list is empty, and leaves desktop file results available on `@`.
  Check Claude offers both commands and that rows show readable names without `/`, `$` or
  hyphens. Accept picks in desktop chat, the expanded dashboard
  composer, and phone chat. Verify the names are blue, typing around and editing or removing a
  pick work, and sending an intact pick delivers and records the exact invocation with the
  surrounding text. Copy a whole pick, and undo and redo on desktop. Reopen a saved draft and
  verify the original invocation survives. Verify in rendered desktop and phone-width browsers, including touch
  acceptance with the phone keyboard open on a paired device.
- **A97 (implemented 2026-12-01, R123, R131; live fake-provider check owed)** — With a running chat agent, write `notes/plan.md` and an older
  `Plan-old.md` into its project shared folder. Typing `@` lists both under **Shared files**,
  newest first, below checkout files. `@plan` offers both. Accepting `notes/plan.md` shows a blue
  `plan.md` in the draft; editing inside it, undo and copy follow R121. Sending records the
  absolute-path mention verbatim, and the agent can open that path. In the transcript the blue
  `plan.md` opens the viewer by click and by keyboard, and still does after archiving. Deleting
  the file shows the viewer's missing-file state. A Think Tank room offers the source agent's
  shared files as plain text. A symbolic link to another project, a folder, and a file only in
  another project's shared folder never appear. Removing the shared folder, or holding the shared
  listing busy, still shows checkout files and commands and lets the message send. A paired phone
  sees no shared files. *Verify:* server tests beside `internal/server/files_commands_test.go`,
  `Composer.test.tsx`, a transcript component test, and a rendered desktop check.
- **A98 (implemented 2026-12-02)** (R124–R126, R129) — With a fake ACP runtime, send a single-choice question
  tied to a tool call, a multi-question form covering every R125 field type, and a standalone
  question. Each card appears in place with its message, titles, descriptions and defaults. Submit
  stays unavailable until required fields are valid. Submitting returns the exact typed answers
  to the runtime. Skip returns a decline. A second Submit from another tab returns `409`. Reloading
  shows the resolved cards with their outcomes and answered values. A secret field is masked
  while being typed. Its value never appears in the transcript, the resolved card, the API
  projection or the server log.
- **A99 (implemented 2026-12-02)** (R126–R128) — With a question pending, the agent is `waiting_input`. The
  dashboard card, pane, desktop notification, phone Needs you and push all announce a question
  without its text. Reload keeps the fields live and the remaining time unchanged. Cancel resolves
  it as **Cancelled**, and Stop or a server restart does the same. A runtime withdrawal resolves it
  as **Withdrawn**. With a shortened test limit, an unanswered question, including one from a
  skip-permissions agent, resolves as **Skipped — no answer in 5 minutes**. The runtime receives a
  decline, and a late Submit returns `409`. In each case the agent leaves `waiting_input`.
- **A100 (implemented 2026-12-02)** (R125) — A question with a field type outside R125 is declined
  automatically with a recorded notice, and the turn continues. A sign-in-page request is never
  shown as a question.
- **A111 (planned)** (R142) — Ask for job preferences while searching. Verify search
  continues and an answer reaches the same turn once. Race desktop and phone responses,
  finish before submission, require explicit follow-up consent and verify exactly one
  new turn. Hold a click or touch across the mode change and verify release sends
  nothing. Withdraw an idle answer at the provider write boundary and verify the
  sibling stays open. Check one visible note on the resolved card live and after
  reload, and compare an older page's outcome with the exact question read.
  Advance past five minutes and reload while busy and idle. Only blocking
  forms time out. Find an older open question through the count after paging it out.
  Try two choices with distinct notes, a partial answer and a blank idle submission.
  Confirm notes stay paired and a blank submission starts nothing.
  Exercise CLI/API, rejection, unknown delivery, Skip, withdrawal, Stop,
  replacement and restart. Disconnect a slow ordinary Steer and then disconnect an
  answer queued behind it in the real bundled adapter. Finish the original turn and
  make a successor eligible. Verify the successor waits for safe settlement, receives
  no answer from the original turn, and runs after the fence clears. Repeat with Stop
  and an unresponsive adapter. Verify bounded recovery, retained queued input,
  refusal of unsafe session reuse and no answer replay. *Verify:* integration
  tests and a live Codex chat across desktop and paired phone.
- **A112 (planned)** (R143) — From another chat with a draft, receive two questions
  from the same agent. Verify exact CTA, 18 versus 6 seconds, independent dismissal,
  keyboard and touch targeting, retained draft, resolution cleanup, stale links, mute,
  privacy and no duplicate alerts on reconnect. Repeat with a blocking question.
  *Verify:* controlled timer tests and desktop and phone walkthroughs.
- **A101 (planned)** (R124, R130) — With the pinned Claude and Codex adapters and real
  credentials, Claude's multiple-choice question and a Codex user-input question each reach the
  card. The Codex session is in Plan mode, or Codex's own configuration enables its default-mode
  question feature. Claude's chosen option and an **Other**-only text answer, and Codex's chosen
  option with an added note, reach the model, which acts on them. Skip is reported to the model as unanswered. Claude tool approvals still use the
  Approve/Deny prompt. *Verify:* runtime and server tests with fake ACP, `TranscriptView` and
  question-card UI tests, a rendered desktop and phone check, and a credentialed provider gate in
  ACCEPTANCE-GATES.md.

- **A102 (planned)** (R132–R134) — While a chat turn is busy, accept five distinct follow-ups
  including an attachment-only message. Reject a sixth without changing the queue or the sixth
  draft. Replay an accepted request and verify it has one entry. Check that the oldest entry
  starts exactly one next turn after completion or Cancel and that each remaining message keeps
  its order. On desktop and phone, verify the section at zero, one, two and five messages,
  including collapse while the count changes, expansion by keyboard or touch, and withdrawal
  of a middle entry. Race withdrawal with delivery and verify that no different entry is affected.
  Stop or restart with multiple entries pending and verify each is independently recoverable
  with its attachments, the existing draft is intact, and no entry sends on its own. Kill Chuck
  after an entry is recorded for delivery but before it is written to the agent, and verify it is
  recovered as unsent and absent from history and search. Kill Chuck after the agent receives it
  but before any reply, and verify history keeps it and recovery warns that it may have been sent.
  With two messages queued and Auto continue off, end a turn on quota, make the provider
  available, then Send a third message. Verify the oldest starts, the others keep their order and
  the runtime is unchanged. Repeat with **Send now** on a full queue on desktop and phone for an
  agent without steering. Race the manual retry against a continuation that is deferred or needs
  attention before reaching the agent, and verify the oldest message still starts once. While the
  write is held before it begins, verify history and search do not show the message. End a turn
  with a quota refusal and no reply, and verify recovery warns that it may have been sent
  when Auto continue is off. With automatic continuation pending, verify neither the original
  response nor a replay invites recovery, and replay leaves the schedule intact.
  Repeat that refusal for a message started by Send now, and verify a retried Send now or
  original Send reports possible delivery, not sent. Kill Chuck after the possible-write
  point and before the agent acknowledges the message. Verify that after restart it shows in
  history and search with the may-have-been-sent warning. Let a continuation reach the agent
  and then stop without a turn while a manual retry is waiting, and verify the oldest message
  starts once and later continuations are not held back. Pause delivery before it reaches the
  agent for both Send and Send now. Verify the reply reports the message as accepted for
  delivery, while history and search do not show it yet. Fail the history write so the message
  is never sent, and verify history, search, recovery and a retried request all report it as
  unsent, including after restart. Use Send now just as a continuation is being started, and
  verify it waits instead of reporting the agent busy. Let that continuation hit the quota limit
  again, and verify the oldest message still starts once. Reload after the history marker
  is appended but before it is synced, then fail the sync. Verify the message remains hidden
  and is recovered as unsent. Close the connection after the marker is saved but before writing
  starts, and verify ordinary unsent recovery. Interrupt a write partway through and verify
  possible-delivery recovery. Run each case for Send and Send now and check live history,
  transcript reload, search, exact replay and recovery. Let a frame complete and verify one
  visible and searchable message. Fail just its search index write and verify restart restores
  search visibility.
- **A103 (planned)** (R133, R135) — With three messages queued and a separate draft, edit
  the middle row's text and attachments. Save and verify its position, the other messages,
  and the separate draft. Cancel an editor with changes and verify the queued content is intact.
  Race Save against delivery, withdrawal and a second device's Save. Verify the revised contents
  reach the provider once if Save wins, and that a stale Save explains the outcome and preserves
  the attempted edit. Withdraw plain text into the nonempty composer and verify the two texts
  are preserved. Withdraw an attachment-bearing message and recover the text and files together.
  Hold a text withdrawal before the browser saves it and verify a second device cannot recover
  or resend it. Lose the browser's confirmation, then retry it and verify one copy remains. Close
  the browser instead and verify the text reaches recovery after two minutes or a restart, and
  that a browser returning late does not add it to its draft. Keep a peer attached and
  read a different chat between the lease deadline and timer tick. Verify the attached
  peer receives the recovery change and sees one offer. Delay the browser's confirmation
  of one withdrawal, withdraw a different message in a second tab, and reload. Verify each
  withdrawn text appears in the draft once. Make draft saving fail, type more text, restore
  saving, and complete a withdrawal. Verify the withdrawn text and the newer typed text are both
  kept, each once. With two tabs open on the same draft and updates between them delayed,
  complete one withdrawal in each tab while the first tab has unsaved text. Type in the second tab,
  then in the first, and reload. Verify both withdrawn texts appear once and the first tab's
  text, saved last, is kept. Typed text from different tabs still follows the last save.
  With two tabs on an empty draft and updates delayed, withdraw a message in the second tab and
  start sending it. Delay acceptance, then withdraw another message before accepting the Send.
  Type in the first tab and reload. Verify that the sent text stays out of the draft and that the
  unsent withdrawal appears once ahead of the first tab's text. Repeat with the first tab already
  showing the sent transfer before it falls stale. Replay the first withdrawal's reply and verify
  nothing is added. Repeat the Send after editing away part of the first transfer. Check that
  cleanup consumes only the transfer text in the accepted request. Fail the accepting tab's
  cleanup and let the stale tab save before cleanup is retried. Reload and verify only the
  later withdrawal and unsent edits remain in the draft. Repeat with the stale tab open until
  the accepted transfer's merge evidence is pruned, then save before receiving any updates.
  A definite refusal restores the reserved text once. With the acceptance reply lost and the
  receipt check unavailable, verify the unresolved text stays recoverable but cannot be sent
  from the stale draft. Restore the check or explicitly retry the same request and verify no
  second delivery. Replay the old withdrawal after its token record has been pruned and verify
  it adds nothing.
  On desktop and paired phone, withdraw plain text, paste 65 KiB of log text and attach a small
  valid PNG in an image-capable chat. Send, reload, shorten the text and Send once. Verify the
  first attempt explains the limit and makes no request, the reload keeps the text and image
  editable, and the corrected Send accepts the withdrawal exactly once. Separately drop the
  reply to a permanent refusal before the body is decoded. Verify reload can restore the
  withdrawn text once after checking refusal. With an ambiguous interruption instead, verify
  the original request stays reserved for status or exact retry.

- **A104** (R136) — Interleave two thought spans and two tool calls without a message between
  them. Desktop and phone show one disclosure and retain the chronological detail and tool
  outcomes when opened. Collapse it, append another span/call, and verify it stays collapsed
  with its count updated. Assistant text and an unanswered permission split the sequence;
  child activity stays attributed and completed turns still start closed. Verify with shared
  projection/component tests and a rendered desktop/phone journey.

- **A105** (R137) — While the root turn runs, stream child thinking before its announcement,
  then announce the child and send tool calls/results, a response and a nested child response.
  No child Thinking/tool disclosure or tool output appears, before or after completion and
  reopening activity. Child status, responses, pending approvals and questions still appear;
  root thought/tool consolidation keeps its existing behavior. Verify with shared transcript
  and phone integration tests plus rendered desktop/phone fixtures. Durable replay retains the
  child records while presenting the same concise activity.
- **A106** (R138) — Right-click a PNG and a JPEG in the desktop file viewer and choose Copy
  image; each pastes as the displayed image. Without image clipboard support, or when the
  image cannot be converted, Copy failed shows in the open reader and the clipboard keeps its
  contents, including in Project Files and the phone reader. Copy path on `design#final.png`
  copies that name. Verify with `FileViewer.test.tsx`, `AgentScreen.test.tsx` and
  `ui/scripts/copy-image-render.mjs`.

- **A107** (R139) — In desktop chat, Focus file, a room and Project Files at 1024 and 1440px,
  previewable Markdown, JSON, CSV and HTML files show the icon toggle at button height with
  accessible mode names and tooltips. For a cited JSON, CSV or HTML file, Source is selected
  and the disabled mode's tooltip retains its name and explains how to open that mode.
  Docked chat offers a named **Focus file** icon and focused chat offers a named **Return to
  chat** icon. Both chat layouts and the room reader offer a named **Edit** icon in an editing
  context (R111), with admission determined by the file. The room reader has no focus action.
  Project Files previews are read-only, with neither Edit nor a focus action. The modal
  preview retains **Back to files** (FS-11.R13). With tabs, no header Close or Reload appears.
  Closing the tab closes the file. A selection during an agent write shows Update available
  with Reload, which reads that tab once, and a failed first read offers Retry. Verify with
  `FileViewer.test.tsx`, `FileViewer.csv.test.tsx`, `ReaderWorkspace.test.tsx` and desktop browser checks.
- **A108** (R140) — A running chat agent shows Backend, Model, Effort and Permissions folded on one
  row. Open each from every other, in both directions, with a real mouse press: the first folds and
  the second opens. Choose a model: the highlight glides, the slider stays open and Switch is
  reachable. A click elsewhere leaves it open; its label or Escape folds it. At 1024×500 with 32
  models and the last already selected, opening the slider reveals it without moving focus or the
  page, and the composer stays on screen. The last row is selectable. Reduced motion
  animates nothing.
  *Verify:* `ChatPanel.test.tsx`, `PermissionModeToggle.test.tsx` and a rendered browser pass.
- **A109** (R88) — Tab into Permissions and press an arrow key twice, waiting for each change:
  each applies one mode and focus stays in the group. Use a real pointer to press another choice
  during a pending change. The press leaves focus in place through confirmation or refusal.
  Focus the person moves elsewhere while a change is pending is not pulled back.
  *Verify:* `PermissionModeToggle.test.tsx` and a rendered browser pass.

- **A113** (R65/R144) — Server and UI tests cover exact and excess reads, escaped saves,
  large source citations, draft overflow and complete HTML preview. In Chromium, open a citation
  in a multi-million-line log and verify that it is visible and selectable and that the tail is
  reachable without a citation. In grouped source, select through a terminating newline and then
  into the following line. Copy retains the selected newline in both cases and the annotation adds
  the following line only when it is included.

- **A114** (R145) — Render tagged and untagged blocks with indentation, blank lines, Unicode
  and long tokens. Verify independent toggles, retained choice after a streamed update, exact
  clipboard contents, success and refused-copy feedback. Inspect desktop and phone layouts in
  Chromium: wrapped content fits, unwrapped content scrolls locally, and both buttons remain
  inside the block and reachable. Include the shared file preview and Mermaid source fallback.
  *Verify:* shared renderer tests and a rendered browser pass.

- **A115** (R146) — With three and nine files open at normal and narrow reader widths, select each
  kind of tab. The folder shape lands exactly on it and slides from the previous one, including
  from a file to Follow-ups. Files and Follow-ups stay visible at the right while files scroll,
  and the selected file is fully in view after narrowing the reader. Scroll the list away
  from the selected file and confirm it stays scrolled. Reorder a background tab across a
  clipped edge from the pointer menu, Shift+F10 and the shortcut without changing the
  selection or address. The moved tab stays fully visible and receives focus. Close
  from hover and Delete. Mark an unsaved edit. Repeat in Focus file and a room, in all four
  appearances, with reduced motion, and confirm the phone keeps its Move buttons.
  *Verify:* `FileTabs.test.tsx`, `ChatPanel.test.tsx` and a rendered browser pass.

- **A116** (R147) — In a chat spanning two days, point at and focus a message, an earlier reply and
  a last reply. Each shows its time beside the icons, the last reply adds its duration, and the
  transcript does not move. Finish a live turn and confirm its reply gains the duration. Day lines
  sit above the right turns and change at midnight. Copy across several messages and confirm no
  times or day names are included. Check across midnight after resume with an accepted Steer
  before the first reply, then with waking mail followed by a provider warning. The duration
  and day come from the opener in both cases, including after reload. Repeat at 1024 and 1440 px,
  in the dashboard pane and in all four appearances. *Verify:* `messageTimes.test.tsx` and
  `ui/scripts/message-actions-render.mjs`.

## 6. Deviations & open decisions

  Hold a state-change read until a mode change succeeds. Releasing it leaves the confirmed
  mode selected, and a subsequent state change can still report a new provider mode.
  Deliver a successful mode response from the previous session after a resume. The
  replacement session keeps its own advertisement and selection.
- **File freshness/editing, 2026-11-06:** R110–R112/A86–A88 are implemented scope,
  with optimistic external-writer conflict detection and local owned-file write admission.
  TS-03.R80–R81, TS-05.R29 and TS-08.R153–R155 define the technical contract. Registered-route,
  adversarial filesystem, request-order and draft tests plus real Chromium live/archive/room/Focus
  journeys verify saves, conflicts, recovery and quiet refresh. Phone remains read-only;
  physical-device and non-Chromium gates remain open.

- **File tabs shipped, 2026-10-25:** R101–R106/A80–A82 (with FS-20.R56/A28 and
  FS-21.R59/A42) are covered by `ui/src/features/fileTabs` model/store/route/surface tests,
  room and phone integration tests, and `ui/scripts/file-tabs-journey.mjs` (desktop live,
  archive, Focus file and rooms at 1024/1440px; phone Files at 360/390/430px; all appearances).
  Not yet claimed: physical-phone touch reordering and reconnect, non-Chromium engines, and
  rendered proof of the 500-total/2 MiB limits and storage-unavailable notice (unit-tested only).

- **History commit boundary shipped 2026-10-20 (ASW-1, R99/A78):** A78 is covered by runtime journal tests (concurrent
  commit order, append/sync/index failure, degrade → repair with gap notice, open-marker recovery,
  generation replacement, ordered reentrant control) and server tests (both switch directions then
  a prompt, concurrent inactive annotations, uncommitted room source, latch refusal, projection).
  The person sees the latch through the refused Send's message; the chat has no dedicated
  degraded-history banner yet. Native/device receipts are not claimed from fixtures.

- **File reader shipped, 2026-10-17:** the operator approved the resizable split reader, optional
  Focus file modal, shared annotations and page-lifetime sizing, and required avoiding
  accidental Chinese characters in authored UI. TS-08.R127–R132 is the technical contract.
  Where three useful columns do not fit, the tray uses the transcript region's existing overlay,
  so it covers neither the file nor the composer; in a short transcript region that overlay may
  leave little height for drafts, and Focus file is the roomier path.

- R81–R86/A62–A65 were approved 2026-10-12 and implemented 2026-10-13. Verification: all 805 UI
  tests in 88 files pass; rendered desktop checks cover Core, Sky & Grove and Studio, and Core
  phone checks cover 360/390/430px. Embedded desktop plus authenticated TLS test-phone journeys
  pass. Live native-image,
  copied-file and attachment-Steer receipts pass on Claude ACP 0.85.1 with Claude CLI 2.1.286, and
  Codex ACP 2.1.1 with Codex CLI 0.159.3.
  Physical-phone and real-tailnet operation remain unclaimed.
  The operator approved native image delivery, other files through uploaded copies and normal
  file tools, desktop/phone, attachment-only messages, browser-local unsent retention,
  assistant/local images, explicit local reads, attachment-bearing Steer when supported,
  local sent retention until deletion and the admission limits. The operator delegated additive
  API design judgment; extending the existing Send/Steer actions preserves their semantics.
  Remote image loading remains excluded pending a separate privacy decision; no product code ships
  from `/design-feature`.

- **Quota recovery (implemented 2026-10-11):** FS-01.R40–R45 adds system quota state and the
  attributed continuation message. R68 remains advisory-only for ordinary runtime notices;
  confirmed quota interruption is established at the provider completion boundary, never guessed
  from conversation prose. The continuation message reuses R68's compact system-notice presentation
  and metadata-only search treatment across live, archived and phone transcripts. Implementation:
  `ui/src/components/chat/ChatPanel.tsx`, `ui/src/remote/AgentScreen.tsx`,
  `ui/src/components/agent/QuotaBanner.tsx`, and `ui/src/components/chat/renderers/NoticeRow.tsx`;
  provider-produced timed scheduling remains gated by FS-01.A28 because current adapters have no
  verified applicable reset timestamp.

- R73–R77/A54–A58 (quiet completed turns, live-open thoughts) shipped 2026-10-06. They supersede
  only R57/A39's collapsed default and R26/A11's uninterrupted-run grouping at the completed-turn
  level, preserving retention and durable content. Rendered evidence:
  `ui/scripts/turns-journey.mjs` against `scripts/stress-fixture -scenario activity_showcase`; the
  phone view is rendered from that run's real transcript, not a paired tailnet device.

- R69–R70/A50–A51 shipped 2026-10-06 (`features/thinktank/RoomTurnNotice.tsx`, registry-derived
  approvals for the two room tools); ordinary Send/Steer behavior
  remains unchanged, with room-turn identification and registry-backed room actions added.

- **Transcript-load failure is silent in the panel.** The initial `getTranscript` rejection is
  swallowed, leaving an empty transcript until a later SSE event/refetch. Prompt, cancel, and
  permission mutation failures are surfaced as required above; initial history-load diagnostics are
  an open UX gap.

- **Confirmed Chuck-action approval boundary.** R40–R44 exempt Chuck's original fifteen actions
  from the approval gate and stop the default auto-deny. They add no per-tool, per-role, per-stage,
  or per-template autonomy setting, do not change what `skip_permissions` means for any other tool,
  do not pre-authorize anything at the provider CLI, and add no agent-facing tool, argument, result,
  or knowledge change. An approval request Chuck cannot identify keeps prompting. R43's
  indefinite hold is safe only because FS-14.R54 makes a run waiting on an undecided request say so;
  the two ship together.

## 7. Traceability

- **Markdown blocks (R2, R92, A71)** use `SanitizedMarkdown`, `styles/features/agent.css`
  and `ui/scripts/file-reader-journey.mjs` for browser verification.

- **Runtime/events:** `internal/runtime/chat.go` (`Start`, `Resume`, `SendPrompt`, `Cancel`, `emit`,
  ACP update normalization), `internal/runtime/event.go`, `internal/runtime/permission.go`.
- **HTTP/persistence:** `internal/server/sessions.go` (`handlePrompt`, `handleTranscript`,
  `handleCancel`, `handlePermission`), `internal/transcript/writer.go`, `reader.go`.
- **Composer autocomplete (R30–R34):** `ui/src/components/chat/Composer.tsx` owns one
  reusable picker for `@` files and `#` ACP commands. Bounded working-directory search and the live
  command-snapshot read are session-scoped server handlers beside `internal/server/files_commands.go`;
  `internal/runtime/acpmap.go` decodes command updates into replace-only live runtime state. Inserted
  files and commands are plain composer text, so `SendPrompt` and the prompt route are unchanged.
- **UI:** `ui/src/components/chat/ChatPanel.tsx`, `Composer.tsx`, `TranscriptView.tsx`,
  `renderers/`, `ui/src/store/transcriptStore.ts`, `ui/src/api/sse.ts`. The header runtime picker
  (R23/R24) reuses `switchRuntime` (`ui/src/api/client.ts`) and the same backend/model/effort reset
  logic as the dashboard Switch dialog (`ui/src/components/grid/CardContextMenu.tsx`).
- **Diagram rendering (R37–R38):** one branch in
  `ui/src/components/chat/renderers/AssistantText.tsx`'s existing `code` component override, which
  already receives the fence's language tag and its source span. `renderers/MermaidDiagram.tsx` owns
  the only sanitized-markup insertion seam and `renderers/mermaid.ts` owns the size bound, the
  refused external-image grammar, strict initialization, and the DOMPurify pass; the shared
  `renderers/CodeBlock.tsx` draws both the ordinary fence and the source/fallback view. The renderer
  library is loaded on demand so it stays out of the initial bundle, and its theme is supplied by the
  presentation adapter seam in `ui/src/presentation/integrations.ts` beside `syntaxTheme` and
  `xtermTheme` (TS-08.R13/R40). Durable events, `transcriptStore` folding, the transcript endpoint,
  and the archive are unchanged. Regressions:
  `ui/src/components/chat/renderers/AssistantText.test.tsx`, the diagram fold case in
  `ui/src/store/transcriptStore.test.ts`, and the `diagram_stream`/`diagram_injection` scenarios in
  `internal/runtime/testdata/fakeacp` that drive J3.
- **Browser-local drafts (R36):** `ui/src/components/chat/drafts.ts` owns the bounded browser
  record; `Composer.tsx` restores and writes it, and `ui/src/api/sse.ts` removes it only with the
  existing deleted-agent event. `drafts.test.ts`, `Composer.test.tsx`, and `sse.test.ts` cover
  restore, pruning, send outcomes, malformed/unavailable storage, and deletion cleanup.
- **File links and the file viewer (R51–R55):** the `a` component override
  `ui/src/components/chat/renderers/AssistantText.tsx` does not have today, beside its existing
  `code` override, decides link handling; `renderers/filePath.ts` owns the one place a link target
  is classified as a local path and its `:line` suffix parsed. `ui/src/components/chat/FileViewer.tsx`
  is the panel and renders through the shipped `renderers/CodeBlock.tsx` and the shared Markdown
  component extracted from `AssistantText.tsx`, so sanitization and diagram rules stay
  single-sourced. `TranscriptView.tsx` places the panel in `.transcript-wrap`'s grid opposite
  `AnnotationTray.tsx` and carries the pane's navigate-instead behavior as one more per-surface prop
  beside `annotationsEnabled`. The read is `internal/server/fileread.go` sharing
  `internal/server/filesearch.go`'s `withinRoot` containment, with `getFileContent` beside
  `getTrackedFiles` in `ui/src/api/client.ts`. No durable event, store, or persisted browser key is
  added; `?file=`/`?fileLine=` on the route is the open-file state.
- **Key regression tests:** `TestChatStreamText`, `TestChatToolFlow`,
  `TestLaunchPromptPermissionFlow`, `TestPermissionApprove`, `TestPermissionTimeout`,
  `TestCancelDuringPendingPermission`, `TestCrashMidTurnPersistsDeliveredTranscript`,
  `ui/src/store/transcriptStore.test.ts`, and
  `ui/src/components/chat/ChatPanel.test.tsx` (R23/R24/R27),
  `ui/src/components/chat/toolLine.test.ts` (R25), and
  `ui/src/components/chat/TranscriptView.test.tsx` (R29 waiting indicator).
- **Steering lifecycle (R50/R56, A33/A38):** `internal/runtime/chat.go` owns the
  active-turn gate and steer handoff; `internal/runtime/queue_steer_test.go` and the fake ACP
  scenarios cover active injection, the no-consumption idle fallback, Send arbitration, Cancel, and
  exactly-once terminal delivery. `internal/runtime/antigravity_chat_test.go` waits for provider
  receipt of the original prompt before checking one fallback prompt or no replay after a lost
  acknowledgement. `internal/server/queue_steer_test.go` and
  `ui/src/components/chat/Composer.test.tsx` cover the public outcome and message presentation.
- **Composer autocomplete regression tests:** `ui/src/components/chat/Composer.test.tsx`
  (R30–R33 picker/insert/unavailable-source), `internal/runtime/acpmap_test.go`
  (`TestDecodeAvailableCommands`, `TestAvailableCommandsSnapshotReplaceOnly`, R24 snapshot),
  `internal/server/files_commands_test.go` (`TestFileSearchGitWorktree`, `TestFileSearchCap`,
  `TestFileSearchUnreadableDir`, `TestFileSearchNonChatAgent`, R34 containment/ignores), and
  `internal/server/integration_test.go` (`TestAvailableCommandsSnapshotEndpoint`, A17).
