# FS-21 — Think tanks

**Status:** Partial
**Code:** `internal/state/think_tank*.go`, `internal/server/think_tank*.go`,
`internal/messaging/think_tank_tools.go`, `ui/src/features/thinktank/` · **Journeys:** —
**Absorbed:** —

## 1. Purpose

Several independent agents deliberate toward one outcome, especially architecture, system design,
research, and iterative critique. A durable shared discussion is the canonical room history;
each participant keeps its own ordinary provider session. TS-14 owns the architecture.

## 2. Behavior

- **R1** — A Think Tank has a shared goal and an append-only, durably ordered discussion.
  Every published contribution identifies its participant. The room artifact, rather than any
  individual agent conversation, is the canonical group discussion.
- **R2** — Each participant remains an independent normal Chuck/provider session with
  its own conversation and history. Other participants' contributions are explicitly read as
  attributed shared content; they are never fabricated assistant turns under the reader's identity.
  Reading shared content can enter that participant's normal provider context without making its
  transcript the canonical room history.
- **R3** — On a discussion turn, the participant can retrieve newer published entries
  in order from the point covered by its previous committed contribution, in bounded pages, and
  revisit earlier entries when needed. A read without a committed contribution must not silently
  make entries unavailable on retry. Incremental retrieval reduces repeated input; it does not
  promise to erase earlier material from provider context or replace provider context management.
- **R4** — Chuck activates the selected participant for its turn. Only one participant
  holds the discussion floor at a time, and its contribution is appended under its own identity
  before the discussion advances to another participant.
- **R5** — The room has a configured finite discussion budget and a visible completion
  state. R14 defines the budget as per-participant turn ceilings; R17 defines accounting for
  openings, exits, and optional judge synthesis; R21 defines failed-attempt accounting.
- **R6** — Independent openings are optional. When enabled, every participant forms
  its opening without access to the others' opening contributions; those contributions are
  published into the shared discussion before ordinary turn-taking begins. When disabled,
  collaboration begins immediately. This promises isolation from this room's openings, not
  erasure of a participant's pre-existing history or other knowledge.
- **R7** — Completion reports why the discussion stopped and preserves material
  disagreement. Agreement itself is not the objective, and a budget ending or participants leaving
  must not be presented as proof that the goal was achieved.
- **R8** — retired 2026-10-05: superseded by R12 and R20, which preserve configurable departure
  and add the sole remaining participant's closing-message opportunity before final completion.
- **R9** — A person inspecting the room can see its goal, participants, ordered
  attributed discussion, current phase and speaker when applicable, and completion reason.
- **R11** — Participant selection supports both creating a new normal agent and adding
  an existing normal agent. A single room can mix new and existing agents; existing participants
  retain their own session history under R2. R22 governs project eligibility; session scheduling
  eligibility is defined by R34/R37.
- **R12** — Permission to leave is configurable per participant. An allowed participant
  may choose to publish a final attributed message with its departure, or leave without a final
  message. The departure is recorded either way, and an optional final message is part of the
  canonical discussion before the remaining-participant completion rule in R20 is evaluated.
- **R13** — Final synthesis is optional. When requested, a judge agent is called only
  after the participant discussion has ended, reads the completed shared discussion, and produces
  the synthesis as the last step. Its synthesis is attributed to the judge and retained with the
  room under R1 and preserves unresolved material objections under R7. The judge does not take
  discussion turns or receive activations to monitor progress or decide whether discussion stops.
- **R14** — Discussion is bounded by a configured finite maximum turn count for each
  participant, rather than a room-wide round count or total-turn allowance. A participant cannot
  receive further discussion turns once its limit is exhausted. A limit is a ceiling, not a target
  number of contributions or evidence that convergence is required. R16 defines participant budget
  awareness, R17/R21 define contribution accounting, and R20 governs ending as participants
  leave or exhaust their limits.
- **R15** — The operator can pause discussion progression, resume it, and add user
  messages between participant turns. No new participant turn starts while the room is paused.
  User messages are durably ordered and attributed to the user in the canonical room discussion,
  available through the same incremental reading behavior as participant contributions. Handling
  an already-running turn is defined by R18; R35 defines messages submitted during a turn.
- **R16** — Participants are told their remaining turn ceiling. The instruction explicitly
  frames it as a maximum rather than a quota: use turns only for useful contributions, there is no
  obligation to use every available turn, unresolved material disagreement is acceptable, and early
  departure is available only when that participant is permitted to leave. Every participant is
  told it may pass a discussion turn under R52 instead of replying. This helps participants
  plan within the limit without requiring agreement or promising a quality improvement.
- **R17** — An independent opening consumes one participant turn. An optional final
  departure message is included within that departure turn, not an additional discussion turn.
  Optional end-only judge synthesis has its own final-step budget, separate from participant
  discussion limits. It does not reopen the participant discussion or extend their allowances.
- **R18** — Pause requested during an active participant turn lets that turn finish;
  it does not cancel the turn. Chuck acknowledges the pending pause, preserves the active speaker,
  and starts no next participant turn. Once the turn finishes, the room is paused until the
  operator resumes. R19 still applies if the active turn needs approval or fails.
  A quota stop settles the pending pause at that same boundary.
- **R19** — If a speaker needs approval or its turn fails, the room waits for intervention
  and shows the reason. It does not automatically skip the speaker, advance discussion, or retry
  the failed turn. Waiting for approval/failure intervention does not constitute a departure or
  exhaust another participant's allowance. Ordinary agent approval controls remain in effect.
- **R20** — Ordinary discussion ends when departures or turn-limit exhaustion leave
  fewer than two eligible participants. A sole remaining participant is offered one closing-message
  opportunity using one of its remaining turns before room completion and the optional judge step.
  It may decline; no extra turn beyond its ceiling is granted. If nobody retains allowance, there
  is no further participant turn. Departure removes a participant from future discussion turns
  without stopping or deleting its normal session; exhaustion is recorded distinctly from voluntary
  departure. Approval/failure waits under R19 do not remove a participant for this test. No live
  judge is needed to decide when discussion stops. R53 adds a quiet-round ending.
- **R21** — Participant turn limits count completed contributions. A failed attempt
  consumes no contribution allowance; an explicitly retried turn consumes one only when its
  contribution completes. R19 prevents automatic failed-turn retries. This bounds completed room
  contributions, not total provider activations, elapsed time, or token cost across manual retries.
- **R22** — A room can include agents from different projects, provided those projects
  are not archived. Selection and subsequent room activation must respect this project boundary;
  participation does not implicitly unarchive a project. An archived project's earlier contributions
  remain in retained room history. R37 defines recovery when eligibility is lost.
- **R23** — Room history is stored in local Chuck-managed data without automatic expiry,
  retained until the room itself is explicitly deleted. Completing the room, stopping or deleting
  an agent, and archiving or deleting a project do not erase the room's committed history or
  attributed reasoning. Retained attribution remains intelligible after its agent/project is
  removed. File inspection still reflects the referenced file's actual availability; retention of
  room history does not imply retaining every file's contents.
- **R24** — The room is one chronological group-chat workspace with familiar conversation
  capabilities available inside it: Markdown, code and diagrams, selection/copy, tool/result and
  diff inspection, permission actions, annotations, file viewing, Files/Commands inspection, and
  user-message composition. Contributions identify their speaker and originating project. These
  capabilities preserve their normal behavior and source-specific availability; there is no
  synthetic shared provider identity, runtime, or working directory. R29 defines activity scope;
  R30 defines annotation targets; R35 defines participant-qualified autocomplete.
- **R25** — Each participant remains an individual normal agent with its ordinary card
  in its own project. The room presents participant identity, project, live state and access to
  that normal card/session under R27. A person can follow up privately or continue work with that
  agent through the normal conversation. Leaving or finishing
  the room does not automatically stop, archive or delete participant sessions. Existing lifecycle
  availability still governs direct follow-up; a removed agent retains room attribution without
  an unusable active-chat action. R28 governs private-send scheduling.
- **R26** — Room annotations capture the selected room contribution, diff or file with
  its actual source attribution and point-in-time excerpt, using the familiar selection and tray
  interaction. A file or diff retains its originating participant/project so equal relative paths
  in different workspaces are not conflated. File viewing resolves from the appropriate participant
  context under the existing conversation reader behavior. Room-source annotations are governed
  by FS-13.R26–R27 and R30.
- **R27** — Think Tank is a distinct room workspace, started from a non-archived project
  using a dedicated button beside **New agent**. It opens as its own full conversation page inside
  Chuck, like the existing agent-conversation page, not as
  a fabricated provider agent or a group of agent cards expanded into one provider conversation.
  Starting from one project does not move participating agents from their own projects. Clicking a
  participant in the room takes the person to that agent's normal card/conversation in its project.
  This uses the application's normal conversation-page navigation rather than requiring a separate
  browser or OS window.
- **R28** — Sending a private follow-up does not automatically pause the room. Other
  scheduled room turns continue. When the room reaches an agent busy with private work, it holds
  that speaker's opportunity, shows the wait, and starts the room turn when the agent is available.
  No simultaneous provider turns are required for one agent, and the room does not silently skip
  its selected speaker. Private turns do not consume room contribution allowance or masquerade as
  room contributions. Queueing a normal private Send remains distinct from steering a running
  turn; R33 governs normal Steer during a room-owned turn.
- **R29** — The group view and canonical room activity contain only room activity.
  Participant private exchanges, earlier session history, and unrelated tool/file/command activity
  are not automatically imported into the room. Full individual histories remain available through
  the participants' normal cards/conversations. Room tools, approvals, files and commands retain
  originating participant attribution under R24/R26. This scopes recorded activity; an independent
  agent still retains its normal private context under R2, which can inform a later room contribution.
- **R30** — Room annotations offer three explicit destinations: **Room**, a selected
  agent, or **New task**. Room delivery becomes attributed shared user input between participant
  turns, available through the shared artifact; it does not privately prompt every participant or
  interrupt the current speaker. Selected-agent delivery uses ordinary annotation delivery and
  independent follow-up behavior. **New task** means creating a new normal agent through the existing
  New Agent flow and delivering the annotations as that agent's initial work, preserving the
  ordinary launch configuration and cancellation/failure behavior. After discussion ends, the
  selected-agent and New task destinations remain available; Room delivery is unavailable and
  does not reopen completed discussion. FS-13.R27 governs these room-source destinations.
  The tray can collapse to its pending count so the room controls are reachable with the
  file reader open. Expanding it restores the same draft and destination.
- **R31** — When optional synthesis is enabled, its judge is a fresh normal agent,
  configured through ordinary agent launch settings and launched only after participant discussion
  ends. It begins with its own fresh conversation, reads the completed room artifact, and produces
  the attributed synthesis under R13. An existing participant/provider history is not adopted as
  the judge's conversation. R36 defines final-step accounting and recovery.
- **R32** — The operator can **End discussion** before the automatic ending conditions.
  If a room turn is active, it finishes normally before discussion ends; no further participant
  turn starts, including a not-yet-started closing turn. With no active room turn, discussion ends
  without waiting for a selected participant's private work. History and objections are preserved,
  completion identifies the operator's action, and the configured optional judge runs afterward.
  This does not stop, archive or delete participant sessions or cancel their private work.
  A quota stop settles a pending End and cancels that participant's room continuation.
- **R33** — Normal Steer remains available under FS-03.R50 while a participant is taking
  a room turn. The individual agent view clearly identifies the active Think Tank turn, so the
  person can understand that steering affects the room contribution being formed. The steering
  instruction stays in the agent's ordinary private conversation rather than being silently copied
  into the room; the resulting room contribution retains its normal room attribution and accounting.
  Existing capability, immediate-delivery/fallback and refusal behavior remains unchanged. Steer
  does not turn a private instruction into a new shared user message or independently pause the room.
- **R34** — Setup requires at least two distinct, non-archived chat agents from
  non-archived projects. Busy agents can join without preempting their private or assigned work;
  room activation waits for ordinary execution eligibility. Turn-taking cycles through the fixed
  configured order. Each participant has an individually set positive contribution limit and
  departure permission, enabled by default. Independent openings and synthesis default off. Goal
  and membership remain fixed after start; annotation-created follow-up agents do not automatically
  join the room.
- **R35** — Room messages and Room-target annotations submitted during a participant
  turn are durably held for publication at its boundary. During independent openings they wait until
  opening publication, preserving the opening inputs. Shared user input consumes no participant
  allowance. File/skill autocomplete explicitly selects participant context so paths and available
  provider commands remain attributed to the correct workspace/session.
- **R36** — Judge setup uses ordinary launch settings, including a chosen non-archived
  project. The separate final-step budget is one completed synthesis contribution. A judge failure
  leaves participant discussion ended, shows the final-step failure separately, and supports
  explicit launch-setting repair/retry without reopening discussion or consuming participant limits.
  A held judge shows the hold on the room and its card and can be resumed without reopening discussion.
- **R37** — Restart retains committed history and holds unfinished rooms for explicit
  resume/recovery; uncertain provider turns are not replayed automatically. Opening failure retains
  completed withheld answers and waits for explicit retry. End during openings publishes completed
  answers as a clearly partial set and records missing answers without invention. Pending user input
  is retained at End and identified as not discussed by a completed participant turn when applicable.
  An archived/removed participant or project holds the room with a reason: restore/unarchive the
  same identity and retry where normal lifecycle allows, or End discussion. Deleted identities are
  never silently substituted; retained history remains available for new independent follow-up.
  A failed setup slot remains held until explicitly retried, including after Resume.
- **R38** — Ordinary agent-facing room actions are membership-scoped. Recorded
  participants, including leavers, can retrieve retained room history; the fresh judge gains room
  access when launched. Contribution/departure actions require the caller's current turn authority
  and departure permission where applicable. Room creation, configuration, membership, manual
  ending and deletion are user-controlled. Room actions do not authorize private-transcript or
  unrelated project-data retrieval. The existing local API/same-machine trust boundary remains
  unchanged under TS-05.R3.
- **R39** — Rooms are listed on their originating project and in Archive, including
  after the originating project is removed. Retained room history includes committed messages and
  source attribution rather than depending on a surviving participant transcript. The room page
  shows no tools-and-changes disclosure between published messages; tool/diff activity appears
  only for a live or unfinished turn that has no published message yet, and Files/Commands remain
  the way to inspect what participants touched. File inspection does not snapshot entire files;
  annotation excerpts remain point-in-time captures, and file links retain origin context for
  ordinary inspection when the files remain available. FS-05.R39 governs Archive discovery.
- **R40** — Explicit room deletion is available only when paused or ended with no active
  attempt, including closing-message and judge work, through the normal confirmation flow. It deletes
  room history and abandons pending room work, including a judge not yet started, without deleting
  participant agents or their normal histories. Confirmation identifies pending synthesis when
  applicable. Live goal/membership editing, autonomous agent room creation,
  configurable full-file snapshots, export, and new phone room UI are outside this change.

- **R41 (shipped 2026-10-08)** — A pipeline-owned room under FS-14.R81–R84 uses the same attributed
  discussion, fresh end-only judge and explicit failure recovery as a standalone room. Its origin
  identifies the run/stage and all new agents use that run's project. The room page links to its
  run and exposes its phase and recovery controls. Stage context is durable shared room data,
  available to every participant and judge; it is not copied private provider history.
- **R42 (shipped 2026-10-08)** — Pipeline Stop overrides R25/R32's normal non-stopping behavior only for
  the room's owned execution. It suppresses future setup/participant/judge work, preserves already
  committed contributions, and never cancels unrelated private turns. A pipeline-pinned room cannot
  be deleted while retained run history needs it. Run deletion removes only the pin. Standalone
  room creation, manual End, private follow-up, retention and eligible deletion are unchanged.
  Stopping a room already ended preserves its original end reason and time.

- **R43** — A room has a short title distinct from its full goal. The creation UI asks
  for a title; existing rooms and API callers omitting it receive a readable goal-derived fallback.
  Titles are fixed after creation in this change. Project cards, Archive, room navigation and
  individual-chat room cues use the title. The room's compact header leads with title and phase;
  the full goal remains available in a subordinate disclosure rather than occupying the first
  conversation viewport. Title fallback neither rewrites history nor changes the goal.
- **R44** — Originating-project room discovery follows FS-02.R71: one distinct wide
  room card per row after the agent grid. Show every participant, phase/control, current speaker
  or all active openings, per-member remaining allowance, the sum of non-departed participants'
  remaining allowances, judge state and attention/completion reason. Allowance is a maximum, not
  expected rounds or progress toward agreement. Judge budget is separate. Missing/deleted sources
  keep retained identity without active-chat actions. A card opens the full room; participant chat
  links remain independent keyboard-accessible actions. Failed reads expose unavailable state
  rather than guessed zero allowances or an empty roster.
- **R45** — Participant and judge chats retain the ordinary compact agent header,
  transcript and private composer. A restrained Think Tank header accent and short title/active-turn
  cue identify room work; full goals and explanations move into a Think Tank tab beside Files and
  Commands under FS-03.R71. The tab exposes associated rooms, room status, participants/judge,
  allowances and links to the whole room and every surviving member's ordinary chat. Membership
  stays discoverable between turns and after completion, with separate entries for multiple rooms.
  Private Send/Steer semantics under R28/R33 remain explicit and unchanged.
- **R46** — The room composer is anchored at the bottom of the conversation region,
  below its scrollable discussion, and looks like the standard Chuck chat input: the same textarea,
  sizing, surface, spacing, focus treatment and Send action. Enter sends, Shift+Enter inserts a
  newline, and an open suggestion picker consumes its normal selection keys first. Queued-input
  and failure feedback stay adjacent; failed drafts remain available. Ended discussion is read-only.
  `@` offers participant-name mentions alongside distinctly labelled participant-qualified file
  suggestions; `#` preserves command/skill suggestions. Duplicate names are disambiguated by
  project/identity. A selected mention records a shared addressee visible to everyone and explicitly
  identified to that participant on its next scheduled room turn. It neither privately sends nor
  interrupts/reorders turns, grants allowance or wakes the judge early. Exhausted targets expose
  their lack of allowance; departed/deleted targets cannot be newly addressed. Plain unselected
  text is not silently resolved to an agent. R35's boundary/independent-opening hold still applies.
- **R47** — Each participant's room contributions use a consistent subtle bubble
  background tint with a matching roster cue for that room, including reload and retained history.
  Every participant and judge is distinguishable; user input is distinct. Speaker names, project
  attribution, synthesis labels and textual states remain readable independently of color. Code,
  diffs, permissions and annotations retain their technical contrast in all three appearances.
- **R48** — Eligible independent openings run concurrently: a participant's completion
  or private-work wait does not serialize other eligible openings. R6's isolation still holds;
  opening bodies/activity are withheld until all openings settle, then published in configured
  order. Show each opening's active/waiting/completed/failed state without disclosing hidden content.
  Ordinary discussion, closing and judge work retain their single-speaker rule. Pause/End prevent
  new opening starts and let already-running openings finish. Failure retains completed hidden peers
  for explicit retry; End publishes the completed partial set and records missing answers. Restart
  fences every uncertain opening for explicit recovery, never replaying completed peers.
- **R49** — The operator can raise an individual participant's positive finite turn
  ceiling during open openings/discussion, whether running, paused or held. Show completed, maximum
  and remaining counts with the proposed higher value before Save; acknowledge the saved ceiling
  and update all room views. Increasing an exhausted member's ceiling restores its eligibility
  only while discussion is still open. It does not undo departure, failure or private-work waits,
  resume a pause, interrupt/steer a running turn, or charge a contribution. Subsequent activations
  receive the new ceiling; an already-running turn keeps its delivered instruction. Closing,
  end-requested, ended and judging rooms reject increases without reopening. Concurrent updates
  cannot silently lose an increase, and validation/conflict errors preserve the operator's draft.
  Decreases and unlimited budgets are excluded; existing finite bounds still apply.
- **R50** — A successfully finalized judge synthesis is readable once as an attributed
  result in its own ordinary chat as well as canonical room history, with a link back to the room.
  The body is the exact submitted synthesis, not inferred provider prose or only collapsed tool
  arguments. Live/reloaded and archived chat show the same result; failed/staged judge output is
  not a completed synthesis. No synthetic assistant messages are inserted into other participants'
  chats. Explicit room deletion retains the judge's own result with its ordinary agent history.
- **R51** — Newly deployed room participants and the fresh judge receive an ordinary
  agent group matching the room title in their own projects, reusing an existing same-named group.
  Existing participants keep their groups. Group assignment accompanies successful ordinary launch
  and retry does not reset later manual regrouping. Completing/deleting the room preserves groups
  and agents; no retrospective regrouping or new membership/group lifecycle is introduced. This
  narrowly extends FS-02.R65's previous unchanged-grouping statement for new room deployments.
- **R52 (shipped 2026-10-14)** — Any participant, whether or not it may leave, can pass an
  ordinary discussion turn when it has nothing useful to add. A pass carries no message, uses that
  turn under R14, advances its read checkpoint and keeps it eligible for later turns. The room shows
  an attributed “passed” marker in place of a contribution. Passing is not available on an opening,
  closing or judge turn; R20's closing decline remains the closing equivalent.
- **R53 (shipped 2026-10-14)** — Ordinary discussion also ends when every eligible
  participant has passed since the last published entry of any other kind (a contribution, user
  message or annotation). The room records its own reason — participants had nothing further to
  add — distinct from departure and exhaustion; unspent allowance stays unspent, no closing message
  is offered, and the optional judge step runs as after any other ending.
- **R54 (shipped 2026-10-15)** — Setup accepts optional file attachments for the goal, within the
  ordinary chat attachment limits (FS-03 composer: up to 10 files, 10 MiB each, 25 MiB total).
  They are fixed with the goal, owned by the room, and offered to every participant and the judge
  with the goal as readable copies; the room's goal disclosure lists them by name. Room deletion
  removes them. Ordinary file permissions of each agent's provider still apply.
- **R55 (shipped 2026-10-15)** — When final synthesis is enabled, setup accepts optional synthesis
  instructions (at most 8,000 characters), fixed at start. Only the judge receives them, with the
  goal, as the operator's direction for how to act and respond in its synthesis; the room's goal
  disclosure shows the retained instructions to the operator; they do not relax R7/R13's
  preservation of unresolved material objections.
- **R56 (shipped 2026-10-15)** — Setup shows each chosen participant's and the judge's model and
  effort, and existing-agent choices carry the same. The **Add new agent** action is a distinct
  button placed above the existing-agent picker; the picker lists only non-archived agents (R34).
- **R57 — Agent-chat membership is compact navigation.** The Think Tank tab shows
  one compact group per associated room: a link labelled with the room title and button-styled
  links to the other surviving members' ordinary chats, including the judge when one exists.
  Omit the agent whose chat is open. Use retained roster order and stable identities for routes;
  disambiguate duplicate names with project/identity only when needed. Retained deleted members
  remain plainly labelled unavailable text without a dead link. A member currently taking a room
  turn has slightly heavier text and subtle raised depth; active means a running room attempt,
  not merely eligible membership or the chat currently open. Concurrent opening speakers can all
  be active; idle/ended rooms do not invent an active speaker. Preserve keyboard link behavior
  and expose the active-turn meaning to assistive technology without relying on depth alone.
  Goals, allowances, phase/hold summaries, explanatory prose and room management controls are
  absent from this tab; the room remains their destination. Preserve loading/error/empty and
  clipped-list feedback. Membership remains available between turns, after completion and across
  multiple rooms. This supersedes R45/FS-03.R71's expanded tab contents, retaining their ordinary
  header/cue, transcript, private composer and Send/Steer behavior. No room data, scheduling,
  agent authority, retention or API behavior changes.

- **R58 — Project-first participant choices.** Existing-agent selection in setup
  defaults to the originating project. An unchecked **Include other projects** control reveals
  other eligible agents with project attribution; reset it on opening/project change and clear
  any unadded outside selection when hidden. Already-added participants remain visible.
  This narrows R27/R34's initial list only; mixed-project rooms remain supported.

- **R59 — Room file inspection keeps source-qualified tabs.** Apply
  FS-03.R101–R106 to the existing desktop room reader. Tabs belong to the room and retain their
  immutable source context under R26, including retained history. Opening a link from another
  participant preserves prior tabs; equal relative paths from distinct sources remain distinct
  and identify their source. Saved descriptors restore after leaving/reloading, with current file
  reads through the retained source. Removed/unreadable sources show normal failures without
  substituting another participant or deleting a tab. Annotations retain their actual originating
  source independently of the active tab. Room deletion removes its saved tab set in that browser;
  ending a room does not. On desktop the reader docks beside the room in a usable,
  viewport-height pane; opening or switching files keeps the room and contribution scroll
  positions, breadcrumb and discussion available. Closing the last file returns that space
  to the room. No phone room screen is introduced.

- **R60 — Save a Think Tank setup as a named template.** **Save setup** is available in
  the desktop creation modal and in an active or ended room. A save captures participant order,
  portable launch settings for each participant (persona, backend, model, effort, fast mode and
  optional launch name), configured turn limits, leave permissions, room-specific participant
  instructions, independent openings, and optional judge launch settings and synthesis instructions.
  An existing chat contributes its current launch choices. A room contributes the configured
  ceilings, including increases. Agent and project identities, workspaces, session state, consumed
  turns, departures, room history, title, goal and goal attachments stay outside the snapshot.
  A valid setup can be saved before entering a title or goal. A successful save creates a named
  template independently of the room and keeps the modal or room open. A failed save preserves the
  setup and name for retry and identifies any participant whose launch choices cannot be recovered.
- **R61 — Load a template into editable room setup.** The desktop new-room modal has a
  **Template** dropdown with a blank setup choice and named templates. Applying one fills the
  roster and discussion settings and preserves the current title, goal and goal attachments.
  Changing templates or returning to blank setup asks before replacing unsaved setup edits.
  A template is a local Chuck snapshot available from any active project. All loaded rows,
  including the judge, are fresh launch drafts initially set to the project from which the modal
  opened. The operator can change their project using the ordinary launch editor. An unavailable
  persona or runtime choice is identified on the affected row with a way to edit or remove it
  before starting. Loading and editing affect the draft only. **Start Think Tank** launches the
  configured participants through ordinary setup, and the judge launches at synthesis under R13.
  The saved template and previously created rooms retain their own settings.
- **R62 — Edit participant setup before start.** Every participant row exposes **Edit**.
  A new-agent row reopens the ordinary launch settings with its current values and applies changes
  in place. An existing-agent row allows replacement of the chat and editing of room-specific
  settings while preserving the selected chat's own configuration. Row order and settings are
  retained when editing a launch or replacing an agent. Cancel restores focus to the row and
  preserves the draft. Goal and membership remain fixed after start under R34.
- **R63 — Give each participant optional instructions for this room.** The operator can
  enter up to 8,000 characters for each fresh or existing participant and review those instructions
  in the room's participant details after start. The assigned participant receives its instructions
  alongside the shared goal when activated for a room turn, including openings and closing, with
  the same instructions on retry. The instructions apply within this room and are visible to the
  operator and assigned participant through their respective surfaces. The room's shared history,
  other participants' room inputs, the judge's synthesis input and ordinary private activations
  receive no automatic copy. R55 continues to govern the judge's own instructions.

- **R64 — Make the audience explicit.** Use FS-12.R76's room layout. Match
  dashboard agent chat bubble shapes and spacing. Left-align participant messages, retaining
  R47's distinct speaker tints across bubbles, initials and separate sidebar card accents.
  Right-align the operator's shared messages in a distinct tint. Keep attributed names, projects,
  entry kinds, times, exact content and technical formatting. Show who is still writing and
  that openings appear together, without revealing withheld contributions. Combine current
  turn, queued count and release timing in one notice, including the opening publication
  boundary. The input says “Message everyone…” with **Send to room**. Keep R46 keyboard,
  failure and shared mention behavior. Remove the always-visible agent selector. Offer the
  labelled workspace choice inside file and command suggestions only, with source-qualified
  results. An inserted file or command names its workspace in the message text itself, so the
  operator and every recipient can tell which one was meant. Use the agent's name alone when it
  is unique in the room, add the project when names match, and add the agent ID when both match.
  The workspace choice, mention suggestions and participant card show the same label. Switching
  workspace refreshes those results without changing the draft, mentions, already inserted
  references or audience. If the source disappears, clear stale choices and allow another
  source or ordinary room text. No source is needed to mention a person.

- **R65 — Simplify New Think Tank.** Start blank with **Use template** available.
  Keep title, goal, attachments, independent openings and optional judge together. Search
  eligible existing chats by name or project within R58's scope and select to add once.
  Keep New agent separate. Show speaking order, editable numeric turn limit with step controls
  and May leave per row. A visible pencil labelled “Edit [name]” opens that participant's
  settings directly. Keep instructions, replacement or launch editing, move and remove
  accessible there, with removal an explicit separate action. Preserve R62's cancel, focus
  and row identity guarantees. Keep template save distinct from Start. Explain fresh launches
  on reuse and what stays in the room on save. End confirmation states whether a turn finishes
  first, whether synthesis follows and that private work continues.

- **R66 — Scan rooms from a participant or judge chat.** In the Think Tank tab,
  show a compact row per room with linked title, phase or actionable status, other members
  and total remaining participant turns as a ceiling. Use a dash after completion. Allow rows
  to wrap in narrow chat panes. This supersedes R57's exclusion of state and allowances.
  Retain R57's link, active speaker, attribution and feedback rules. Keep goals, management
  actions and full explanations in the room. Private chat, project cards and Archive stay
  unchanged. R64–R66 use existing data and add no persisted preferences, protocol, scheduling,
  delivery or retention changes.

### Agent-created Think Tanks

- **R67 (planned) — Start a standalone room.** Agents with Chuck coordination
  tools can perform the same Think Tank operations as the operator, regardless of who
  created the room or template. R67–R73 supersede the corresponding exclusions in
  R38, R40, A28 and FS-18.R19. No operator CLI, separate sharing grant or extra launch
  approval is required. Discover eligible projects, chats, personas, providers, models,
  effort and fast choices. Accept a title, goal and R54 attachments, ordered new and
  existing participants across projects, individual limits and leave choices, row
  instructions, independent openings and an optional fresh judge with settings and
  instructions. Keep ordinary eligibility, permissions, bounds and scheduling, including
  when a participant is already busy. A room turn may commission another room. Each
  room has its own budget and lifecycle. Creating one never blocks the current turn
  waiting for it or claims pipeline ownership.

- **R68 (planned) — Reuse a setup.** Agents can page through every saved Think Tank
  template and inspect the portable choices and instructions in R60 by stable ID.
  Supply a new title, goal and optional attachments. Allow the same per-run setup edits
  as R61–R62 without mutating the template. Preserve unchanged choices. Refuse ambiguous
  selection or unavailable choices with the affected row and a valid next step. Never
  silently substitute a model, effort or persona.

- **R69 (planned) — One template library.** Humans and agents can save a draft or
  capture any retained room's setup, including current configured ceilings. Saving starts
  no work. All templates, including existing ones, are immediately visible and reusable
  both ways across projects. Apply R60's exclusions and retention. A template survives
  room and creator deletion. Saving a variant creates a separate entry. No new sharing
  controls or template management operations are introduced.

- **R70 (planned) — Inspect any room.** Agents can discover and inspect active and
  retained rooms across projects. Include setup and instructions, membership, confirmed
  launch settings where known, phase, blocked slot or reason, recovery choices, remaining
  limits, published discussion, retained activity, files and commands, judge status and
  the exact published synthesis. Return source-qualified file references for use with
  ordinary permitted file tools. Keep existing room retention. Page long results.
  No supervision read reveals unpublished openings or
  staged replies or advances another agent's contribution checkpoint. Keep the existing
  turn read and submission operations bound to membership, role and turn. Inspection
  alone never issues a turn credential.

- **R71 (planned) — Recover without duplicate work.** Reject invalid setups before
  launch. Give room creation and template saving separate stable request identities.
  Identical retries by the same creator recover the original outcome across a lost response
  or restart. Changed requests under the same identity conflict. Deletion never causes a
  retry to recreate a room. Return the room ID, requested roster, ceilings and actual setup
  state. Acceptance does not imply launch success. Setup follows R19 and R37 even if
  the creator stops. Preserve successful slots on partial failure and identify the existing
  room and failed slot for retry. Publish operations, limits, attribution and recovery
  guidance in tool help and the bundled operating skill. Use FS-17.R1–R8 for tool outcomes.

- **R72 (planned) — Participate in supervision.** Agents can send shared messages
  with mentions, annotate, pause, resume, retry setup, turns and synthesis, repair judge
  settings, increase a participant's turn limit, end discussion and delete eligible rooms.
  Apply the operator's ordering, pending-input feedback, stale-state checks, retry and
  pipeline restrictions. Deletion requires explicit acknowledgement of the exact room
  and consequences, including pending synthesis, under R40. It removes room data only.
  No additional human approval applies to these room actions. Controls in the room that
  belong to other capabilities, including provider permission decisions and pipeline
  approvals, keep their own authorization rules.

- **R73 (planned) — Preserve authorship and turn limits.** Identify the acting agent
  on agent-created rooms, templates, interventions and control actions. Preserve attribution
  in retained records. Attribute directions accurately, including reused instructions.
  Agent input cannot impersonate the operator, confer human consent or replace a judge's
  synthesis. R55 and R63 still deliver instructions only to their intended recipient
  automatically. Explicit inspection under R68 and R70 can reveal those instructions.
  In a room where the caller is a participant or judge, require its own discussion input
  to use the turn mechanism. Every annotation destination adds to room history, so
  this applies to all of them until discussion and any synthesis are finished. Ordinary
  post-completion annotations to agents then remain available. No agent can increase
  its own allowance. These restrictions do not follow it into unrelated rooms.

## 3. States & transitions

The workspace/control upgrade in R43–R51 extends the existing room lifecycle;
R48 changes only independent-opening concurrency and R49 permits live ceiling increases.

The core phase distinction from R4–R6, R13 and R20 is optional independent openings → shared
discussion → closing-message opportunity when one participant retains allowance → discussion ended
→ optional judge synthesis. The discussion completion reason remains distinct from the state of
the optional final step. R15/R18 add pause requested during a turn → paused after the turn finishes
→ explicit resume. R19 holds progression for approval/failure intervention. R28 waits for a selected
speaker's private work without automatically pausing the room. R32 adds end requested during a
room turn → finish that turn → discussion ended → optional fresh judge under R31. R34/R37 hold
assigned-work conflicts and restart/lifecycle loss; R36 separates synthesis failure from discussion
completion; R37 defines partial opening publication and pending input on End.

## 4. Edge cases & errors

- **R10** — A missing contribution or provider/process failure is not evidence of goal
  achievement and is not an explicit participant departure. The room exposes the unresolved
  condition honestly through the recovery behavior in R19/R36–R37.

## 5. Acceptance criteria

- **A1** (R1–R2, R4) — Run a three-participant discussion with distinguishable fake
  provider sessions. Compare the room history with each session's actual prompt/tool exchange:
  published contributions have stable room order and correct attribution, exactly one participant
  holds the floor, and no other participant's contribution is injected as the reader's assistant
  turn. *Verified by:* room/runtime integration tests and a rendered room journey after implementation.
- **A2** (R3) — A participant publishes after reading a bounded page sequence; on its
  next turn it retrieves only subsequent entries, can explicitly revisit older entries, and can
  traverse multiple pages without gaps. Interrupt a read before publication and prove those
  entries remain available to a retry. *Verified by:* room retrieval/commit integration tests.
- **A3** (R6) — With independent openings enabled, use recognizably different opening
  answers and observe all participant exchanges before publication: none can retrieve another's
  answer, and normal discussion begins only after all openings are published. Disable the option
  and prove the next speaker can read the first contribution immediately. *Verified by:* fake-provider
  integration tests; failure/recovery checks are covered by A27.
- **A4** (R5, R7, R9, R12, R20) — End a discussion at its configured budget with a material objection
  still present. Separately let permitted participants leave until only one remains, and attempt
  departure from a participant without permission. Check that the room shows the actual stop reason,
  preserves objections, refuses unauthorized departure, and leaves normal agent identities intact.
  *Verified by:* room state/action tests and a rendered completion journey after implementation.
- **A5** (R1, R10) — Restart Chuck after committed contributions and prove the same
  ordered, attributed discussion survives. A provider failure must not produce a false contribution,
  departure, or success state. *Verified by:* persistence/recovery integration tests; scheduling and
  retry assertions are additionally covered by A13/A27.
- **A6** (R2, R11–R12, R20) — Create a room with one new agent and two existing agents,
  each with distinguishable normal histories. Check that all participate under their own identities
  and existing agents retain their history. Configure departure for one participant and deny it for
  another. Exercise permitted departures with and without a final message in separate runs and
  verify the recorded departure, optional message ordering, and refusal for the participant without
  permission. *Verified by:* room selection/action integration tests and a rendered setup journey.
- **A7** (R7, R13) — Run rooms with synthesis enabled and disabled, ending by budget and
  by departures. Observe judge provider activations: none occur during participant discussion; an
  enabled final step reads the completed discussion and appends an attributed synthesis, while a
  disabled final step starts no judge turn. Preserve a known unresolved objection in the synthesis.
  *Verified by:* fake-provider integration tests and a manual synthesis-quality check; judge
  failure/retry assertions are additionally covered by A26.
- **A8** (R5, R14, R21) — Configure finite participant turn ceilings and run a fake-provider
  discussion. Observe completed contributions against their recorded counts and verify that
  none receives a discussion turn after its allowance is exhausted. Preserve an unresolved objection at budget
  completion instead of declaring convergence. *Verified by:* room/runtime integration tests;
  failed-attempt counts and unequal-exhaustion completion are additionally covered by A12–A13.
- **A9** (R1, R3, R15, R18) — Pause between participant turns, add a user message, and prove
  that no participant is activated while paused. Resume and verify the next participant can read
  the correctly ordered and attributed user message, while prior contributions remain intact.
  Separately request pause during an active fake-provider turn: the UI acknowledges the pending
  pause, that turn can commit its contribution without cancellation, and no next speaker starts
  before explicit resume. *Verified by:* fake-provider integration tests and a rendered
  pause/message/resume journey; message-submission races are additionally covered by A25.
- **A10** (R6, R12–R14, R16–R17) — Observe the actual activation/context delivered to fake
  participants and verify that it states their current remaining ceiling and the maximum-not-quota
  instruction. Exercise independent openings, a departure with a final message, and end-only judge
  synthesis: the opening uses one participant turn, the departure message grants no extra turn,
  and the judge operates under its separate final-step budget without extending participant limits.
  *Verified by:* room/runtime accounting and prompt-delivery integration tests. Real-run checks of
  quota-filling or premature convergence are qualitative; no quality outcome is promised by R16.
- **A11** (R10, R18–R19) — Hold the current speaker at an ordinary provider approval,
  then separately fail a turn. Check that the room names the reason, starts no next speaker or
  automatic retry, and records no voluntary departure. Resolve approval through normal agent
  controls; request pause while approval is outstanding and prove that the next speaker remains
  held after the active turn finishes. *Verified by:* fake-provider/room integration tests and a
  rendered intervention journey. Restart recovery is additionally covered by A27.
- **A12** (R7, R12–R14, R20) — Use departures and, separately, exhausted turn allowances
  to leave one eligible participant. Check that ordinary discussion stops, that participant is
  offered a closing-message opportunity within its remaining allowance, its published message
  precedes any judge synthesis, and the room preserves the actual stop reason and objections.
  Exercise declining the closing message and ending when no participant retains allowance; neither
  grants an extra turn. A temporarily approval-blocked speaker does not trigger this ending.
  *Verified by:* room/runtime integration tests and a rendered closing-message journey.
- **A13** (R14, R19, R21) — Fail a participant turn before a completed contribution and
  verify unchanged remaining allowance and no automatic retry. Explicitly retry, complete one
  contribution, and verify exactly one consumed turn and one canonical contribution. Reach the
  ceiling and refuse further participant turns, including a closing turn beyond that ceiling.
  *Verified by:* fake-provider/room accounting integration tests.
- **A14** (R11, R22–R23) — Create a room with participants from two non-archived projects,
  refuse an archived project, and retain committed contributions after an agent and a project are
  removed. Reload and restart to verify the same ordered history and readable attribution, without
  fabricated live-agent links. Explicitly delete the room under R40.
  *Verified by:* room/project lifecycle integration tests and a rendered retained-history journey;
  active-room archival and deletion behavior is additionally covered by A27/A30.
- **A15** (R24, R26) — In one room, two participants refer to the same relative file path
  in different workspaces. Open each file inside the room, inspect source/rendered content, select
  a file excerpt and diff lines, and annotate a room message. Verify correct participant/project
  attribution, path/line identity, captured excerpt, normal bounded tray behavior and preservation
  after a failed send. *Verified by:* room/file/annotation integration tests and a rendered room
  annotation/file-view journey; destination routing is additionally covered by A20.
- **A16** (R2, R24–R25) — Read a room containing Markdown, code, a diagram, tools, a diff,
  an approval, and user messages. Exercise the corresponding familiar controls inside the room,
  then open a participant card and continue in that agent's normal conversation, preserving its
  identity/history. Finish the room and prove the remaining normal sessions are still available
  for follow-up. *Verified by:* room component/fake-provider integration tests and a real-browser
  journey in Core, Sky & Grove and Studio at the supported desktop floor and a wider viewport;
  private-send scheduling and activity visibility are additionally covered by A18–A19.
- **A17** (R11, R22, R25, R27) — From a non-archived project, activate the Think Tank
  button beside New agent and open the separate room workspace. Mix new participants and existing
  participants from other non-archived projects. Verify that actual participant cards remain in
  their own projects, the room is not a provider-agent card, and clicking each room participant
  reaches its own normal card/conversation with preserved identity and history. *Verified by:*
  project/room navigation component tests and a rendered creation/follow-up journey, using the
  normal application's full conversation-page navigation.
- **A18** (R4, R14, R21, R28–R29) — Send a private follow-up to an off-floor participant
  while another agent holds the room turn. Let the room advance to that still-busy participant:
  verify visible waiting with the same scheduled speaker, no automatic pause or skipped speaker,
  and no overlapping provider turn for that agent. Complete its private work and then its room
  contribution. Only the room contribution consumes allowance or appears as a room reply.
  *Verified by:* fake-provider/room scheduling integration tests and a rendered room/private-chat
  journey; steering an active room turn is additionally covered by A23.
- **A19** (R24, R26, R29) — Seed participants with earlier and private messages, files,
  commands and tool events, then give each distinguishable room-turn activity. Inspect the room's
  conversation, Files/Commands and participant affordances: published messages carry no
  tools-and-changes disclosure, an unfinished turn's activity is attributed and inspectable,
  private/earlier activity is not imported, and the normal individual conversation
  still exposes its own history. Equal relative paths from two room participants open in the
  correct workspace. *Verified by:* room projection/file integration tests and a rendered group
  view versus individual-history journey.
- **A20** (R15, R26, R30) — From a room annotation tray, exercise Room, selected-agent
  and New task delivery. Verify shared Room input appears between participant contributions and
  is read on subsequent turns; selected-agent delivery reaches that normal session; New task opens
  the normal New Agent flow and starts a new agent whose initial work is the delivered annotations.
  Cancel creation or refuse delivery and preserve drafts. After room completion, Room delivery is
  unavailable while selected-agent/New task follow-up still works and records its source annotation.
  At the desktop floor with the reader open, collapse the tray, reach the room controls,
  then expand it and verify that draft text and destination are still present.
  *Verified by:* room/annotation/launch integration tests and a rendered three-destination journey.
- **A21** (R2, R13, R31) — Configure optional judge synthesis and complete participant
  discussion. Observe no judge launch during discussion; afterward a distinct fresh normal agent
  starts with the room context and its own fresh conversation, then appends the attributed synthesis.
  A room with synthesis disabled launches no judge. *Verified by:* fake-provider/room launch and
  context-delivery integration tests, plus A7's synthesis-quality check.
- **A22** (R7, R25, R31–R32) — End discussion during an active room turn and verify that
  turn can finish, no later participant/closing turn starts, the actual stop reason and objections
  survive, and the fresh judge runs only if configured. Separately end while waiting for another
  agent's private work; completion does not cancel that work or delete participant sessions.
  *Verified by:* room/fake-provider state integration tests and a rendered early-ending journey.
- **A23** (R14, R29, R33) — While a participant holds a room turn, open its normal
  conversation and observe the Think Tank turn identification. Use supported normal Steer and
  verify that the instruction enters that agent's private transcript, can affect its room
  contribution, and is not copied as a shared user entry. The contribution consumes its normal
  allowance; no additional turn or pause is fabricated. Preserve ordinary capability/refusal and
  turn-finished fallback checks. *Verified by:* room/agent composer fake-provider integration tests
  and a rendered room-turn steering journey.
- **A24** (R11, R14, R22, R34) — Create a mixed new/existing room with unequal positive
  limits; reject duplicate, archived, terminal and insufficient participants. Observe the fixed
  rotation skipping only departed/exhausted members and waiting for busy/assigned work. Check the
  documented toggle defaults and that an annotation-created agent remains outside membership.
  *Verified by:* setup validation and fake-provider scheduling tests.
- **A25** (R3, R6, R15, R35) — Send user input during an active turn and during independent
  openings; restart before publication. Verify durable preservation, publication only at the proper
  boundary, correct order/attribution, no changed later opening input, and unchanged participant
  allowance. Exercise autocomplete against two participants with distinct cwd/command catalogs.
  *Verified by:* room input/context integration tests and a rendered queued-input journey.
- **A26** (R13, R31, R36) — Fail a configured fresh judge, inspect the separately failed
  final step alongside ended participant discussion, repair its launch settings and explicitly retry.
  Verify one completed synthesis, no participant restart, and unchanged participant budgets.
  *Verified by:* fake-provider judge lifecycle/accounting tests and a rendered final-step recovery.
- **A27** (R6, R19, R23, R32, R37) — Restart during a provider attempt, end incomplete
  independent openings, and archive/remove a participant or project in separate cases. Verify no
  automatic uncertain replay, preservation of completed openings, partial/missing markers and retained
  undiscussed user input. Restore eligibility where possible or End; no substitute agent is invented.
  *Verified by:* restart/lifecycle integration tests and a rendered interruption-recovery journey.
- **A28** (R2, R12, R33, R38) — Use token-bound participant, leaver, fresh judge and
  nonmember identities. Check retained reads for members, rejection for nonmembers through room
  actions, and refusal of stale/foreign turn contributions and unauthorized departures. Room tools
  cannot create/end/delete rooms or fetch another agent's private transcript. *Verified by:*
  MCP/room authorization and stale-attempt tests; local API trust remains TS-05.R3.
- **A29** (R23, R26, R39) — Find active and ended rooms on the originating project and
  in Archive; remove the project/participant rows, reload, and inspect retained messages, tools,
  diffs and annotations. Existing files still open from retained origin context; missing files return
  normal unavailable feedback without losing excerpts. *Verified by:* room/Archive/file integration
  tests and a rendered retained-room discovery journey.
- **A30** (R23, R25, R40) — Refuse deletion while a participant, closing-message or judge
  attempt is active, including a judge running after discussion ended. Pause/end, confirm
  deletion with no active attempt, and verify room data disappears while participant identities,
  provider histories and normal agent conversations remain intact. Separately delete before a
  pending judge starts and verify no delayed judge activation. Cancel confirmation and change
  nothing. *Verified by:* room delete/lifecycle integration tests and a rendered deletion journey.

- **A31 (shipped 2026-10-08)** (R41) — A pipeline-created room shows attributed stage inputs, same-project
  fresh participants and required fresh judge, with links in both directions. A failed judge is
  retried without participant discussion reopening; published synthesis supplies FS-14.A48's
  output. *Verify:* server/state integration tests and FS-14.A50's rendered journey.
- **A32 (planned)** (R42) — Pipeline Stop during a room turn cancels that turn and fences later
  launches, while a participant's unrelated private turn is untouched. Retained run history pins
  the room; deleting the terminal run preserves history and releases the pin. Standalone End still
  finishes the active turn normally and does not stop agents. *Verify:* lifecycle/race tests under
  FS-14.A49 and the existing standalone End regression coverage. The fake-provider
  tests in `internal/server/pipeline_rooms_test.go` check that a judge launch crossing
  Stop settles teardown and that stale dispatch cannot resume the judge.

- **A33** (R43–R45, R47, R51) — Create a titled room with a long goal, dense roster and
  mixed existing/new cross-project agents. At 1024px and a wider desktop in Core, Sky & Grove and
  Studio, inspect its card after the agent grid, all member identities/budgets, concurrent-opening
  and attention/ended states, compact room/participant headers and stable speech tints. Navigate
  project → room → participant → Think Tank tab → another chat/room; multiple memberships and
  deleted sources stay intelligible. New agents/judge use the title group, existing agents retain
  theirs, reused labels/manual regrouping survive retries and completion. Existing/title-less
  creation and pre-migration rows get a fallback without goal/history changes; duplicate create
  commands reuse reserved identities and the original title. *Verify:* server/UI contracts plus an
  isolated real-binary fake-provider rendered journey, including Archive.
- **A34** (R46) — The room input matches a normal Chuck chat input side by side in all
  appearances at desktop floor/wide widths. Scroll a long discussion; the input remains anchored.
  Exercise Enter/Shift+Enter, keyboard picker selection/Escape, distinguish agent/file/command
  suggestions and duplicate names, send to multiple shared addressees, preserve failed drafts and
  queued input through turn/opening boundaries. Targets see explicit addressees on their next room
  turn; private Send/Steer, speaker order and allowance remain independent. Exhausted/departed/
  deleted targets, stale membership and ended-room sends report truthful refusal/feedback.
  Sending with Enter from the bottom of a long discussion preserves composer focus and brings
  the accepted contribution into view when it is published.
  *Verify:* state/MCP/wire/UI tests and the rendered A33 journey; include FS-02.A48–A49's planned
  shared textarea/icon behavior when integrated.
- **A35** (R48) — Hold two or more fake-provider opening turns simultaneously and
  observe overlapping provider frames before any finishes. Read room history/activity through
  REST/SSE and another participant: no peer opening leaks. Finish out of order; publication uses
  configured order once after the barrier. Busy peers, failed opening/retry, Pause/End during
  concurrent admission/completion, Stop/restart and stale callbacks preserve committed openings
  and exact accounting without duplicate effects. Ordinary discussion still has one floor.
  *Verify:* state/server/runtime race integration tests plus A33's concurrent-opening UI journey.
- **A36** (R49) — Increase a ceiling during an active opening/turn and while paused or
  held; verify persistence/reload, unchanged completed counts, updated cards, future activation
  context and exhausted-member re-eligibility. Test duplicate commands, simultaneous increases,
  completion/End/closing races, bounds, departed/judge targets and planned pipeline closure guards.
  A refused update preserves input and changes no counts/phase; a saved increase does not resume,
  steer or clear unrelated holds. *Verify:* state/HTTP/MCP tests and A33's live-budget journey.
- **A37** (R50) — Complete synthesis with a body different from the judge's incidental
  provider reply; inspect its ordinary chat live, on reload and in Archive. Exactly one attributed
  result equals the committed synthesis and links to the room; failed attempts and duplicated
  completion callbacks produce no false/duplicate result. Room deletion preserves that result in
  the judge history; participant chats receive no fabricated assistant messages. *Verify:* durable
  transcript/projection and UI tests plus the rendered judge/Archive journey in A33.
- **A38** (R16, R52–R53) — In a room of participants not permitted to leave, a discussion
  turn's guidance names pass; one passes and the room shows its marker, charges one turn and keeps
  it eligible. A reply or user message between passes keeps discussion going; once every eligible
  participant has passed since then, discussion ends with the nothing-further reason and unspent
  allowance. Pass with a message or on a non-discussion turn is refused. *Verify:* state and MCP
  tool tests plus the room page test.
- **A39 (shipped 2026-10-15)** (R54–R56) — Create a room with two attached files, synthesis instructions
  and a judge: participants' and the judge's first read lists both files with readable paths; only
  the judge's read carries the instructions and the room goal disclosure shows them; an exact replay
  keeps the original files; an over-limit upload is refused before any room exists; deletion removes
  the files. Setup shows each row's model and effort, places Add new agent above the picker, and
  omits archived agents. *Verify:* server handler and MCP tool tests, the setup dialog test, and
  the room page test for the operator disclosure.

- **A40** (R57) — Open a participant's Think Tank tab and follow each other member
  and room link to its correct destination. Verify the current agent is omitted; active-turn
  emphasis follows running attempts through speaker changes and concurrent openings, and clears
  when settled. Cover multiple and ended rooms, a judge, duplicate/long names, removed members,
  failed/empty reads and a clipped list. Verify the expanded report and management controls are
  absent. *Verify:* focused ChatPanel/ThinkTankTab tests plus keyboard and rendered comparison
  with adjacent Chuck controls at 1024px/wide desktop and a narrow expanded chat pane in Core,
  Sky & Grove and Studio; no clipping, layout jump or motion is required for active emphasis.

- **A41** (R58) — From project A, setup initially lists only A's eligible agents.
  Reveal B's agents explicitly, add one, then hide outside choices: the added row remains and
  an unadded outside selection clears. Reopen and verify project-only defaults. *Verify:*
  setup component tests and the existing room-creation browser journey. —
  `ThinkTankSetupDialog.test.tsx` "lists the origin project's agents…"; setup step in
  `ui/scripts/project-scope-journey.mjs` (in place of `room-journey.mjs`).

- **A42** (R59) — Complete FS-03.A80–A82 in a room whose participants link to
  the same relative filename in different workspaces. Verify distinct source labels and reads,
  nested relative links, correct annotation source, independent mode/position, close/reorder and
  navigation/reload restoration. A late read or normalization from a closed tab or prior room
  cannot change another tab; unavailable retained sources show their own refusal. Ending retains
  saved tabs; deleting the room clears its set on that browser. *Verify:* room integration tests
  with actual source-qualified loader arguments and a rendered room journey in all appearances.
  At the desktop floor and a wide desktop, open a contribution file and switch its source tabs:
  verify a usable docked reader, visible room context and unchanged contribution position;
  close the final tab and verify the room regains the width.

- **A43** (R60–R62) — Save an unstarted setup without a goal. Reopen the modal from
  another project and load it into a draft with a title, goal, and attachment. Edit a fresh launch
  in place, cancel another edit by keyboard, and decline a switch that would discard setup changes.
  Start and verify fresh participants in the new project, including one with the launch choices of
  an existing chat used in the original draft and none of its history. Verify the judge also defaults
  to the new project. Reopen the saved template and verify its original settings and optional
  participant instructions. *Verify:* rendered desktop journey at narrow and wide supported widths
  with long names, plus room-creation integration coverage.
- **A44** (R60–R61) — Increase a room participant's ceiling, finish the discussion,
  and save its setup. Reload and open the template. Verify the configured ceiling and launch
  choices are preserved, with fresh counters and a blank title, goal and file list. Remove a
  saved persona from the current catalog and confirm the affected row identifies it, preserves the
  remaining draft, and can be repaired in place before starting. Remove an original agent and
  delete the source room, then verify the template is still selectable. *Verify:* persistence and
  validation integration tests and a rendered recovery journey.
- **A45** (R63) — Give two participants distinct instructions and the judge its own
  synthesis direction. Verify opening, discussion, closing and retried turns deliver the correct
  participant's text with the goal. Verify the other participant, the judge, ordinary private
  turns and shared history receive no automatic copy. Reload and inspect both participant
  instructions as the operator. *Verify:* fake-provider activation and room-read integration tests.

- **A46** (R64) — During parallel openings and a live turn, type plain text,
  mention one of two identically named agents and choose files and commands from different
  workspaces. Pick the same path and the same command from two agents with one name, first in
  different projects and then in one project. Each inserted reference carries its own workspace
  label, matching the choice and card. Both labels stay exact in the draft after a switch and a
  refused send, and in the published entry and an agent's room read. Repeat after one of the
  pair departs. Change or lose the selected source. Verify attribution, preserved draft on
  refusal and shared publication at the correct boundary without private delivery or turn
  changes. Verify no hidden answer leaks and that Private chat opens only a surviving agent.
  Match each speaker's bubbles to their sidebar card before and after reload and departure.
  *Verify:* composer tests and a rendered fake-provider journey.

- **A47** (R65) — Repeat A41 with search, add a new agent and an existing chat,
  edit each by keyboard via its pencil, cancel and reopen, replace, reorder and remove.
  Release a delayed template response during a row edit and verify Apply, Cancel and focus
  return, including when the row editor closes before the setup exit animation would finish.
  Press Enter in the search with no matches and verify it does not start a room.
  Verify instructions and limits follow the correct row. Save and reuse a template, then
  start once with the intended roster. *Verify:* setup tests and rendered creation journey.

- **A48** (R66) — Repeat A40 with status and remaining turns visible. Check
  the exact live total and the ended dash with unused allowance. Check simultaneous
  speakers, failed, paused and ended rooms, judge membership, unavailable
  names, narrow wrapping and keyboard links. Verify private Send/Steer is unchanged.
  *Verify:* agent tab tests and rendered chat journey in each appearance.

- **A49 (planned)** (R67, R70, R73) — From chat, discover choices and start five
  participants using two providers, mixed efforts, two personas, distinct briefs, eight
  turns each, independent openings and a judge. Verify receipt, actual launches, desktop
  attribution, opening isolation, judge timing and exact synthesis after reload. Repeat
  with mixed projects, a busy existing chat, attachments and no judge. Commission another
  room during a turn without waiting for it. *Verify:* registered tool tests, fake-provider
  integration and a desktop walkthrough initiated through chat.

- **A50 (planned)** (R68–R70) — Load a pre-existing desktop template through agent
  tools. Save a draft without launching, capture a human-created ended room after a limit
  increase, delete its source and reuse the setup on desktop in another project. Change
  one row for that run and check the original, row order, briefs and judge remain intact.
  Check duplicate names, pagination and unavailable models. *Verify:* tool, persistence
  and desktop tests.

- **A51 (planned)** (R67–R71) — Reject stale callers and ineligible rosters. Race
  duplicate creates and saves, lose the response, stop the creator, restart, replay changed
  input and replay after room deletion. Force one launch to fail and recover it from a
  different agent. Verify one room, one launch per successful slot and one template per
  save. *Verify:* recovery, tool contract and installed guidance tests.

- **A52 (planned)** (R70–R73) — Compare agent and desktop actions on a human-created
  room. Inspect published material as a nonmember, including files and commands, without
  obtaining a turn or hidden openings. Send a mention and annotation during openings and
  verify delayed publication and agent attribution after reload. Exercise pause, resume,
  retry, judge repair, stale and valid increases, End and deletion with and without
  acknowledgement. Check pipeline pins and surviving chats. Reject member attempts to
  bypass their turns or raise their own limits. *Verify:* authorization, concurrency,
  retained history and rendered room tests.

## 6. Deviations & open decisions

- **Agent operations confirmed 2026-12-28.** R67–R73 extend supervision to agents.
  Until shipped, R38, R40 and A28 describe the available room tools.

- **Think Tank templates (implemented 2026-11-11):** R60–R63/A43–A45 cover desktop room setup and
  the room view. Project-independent templates store launch choices for fresh chats and optional
  participant instructions. Pipeline definitions and agent-facing template management are outside
  the change. Saved templates cannot yet be renamed or deleted; no management surface is in scope.

- **Quota recovery (implemented 2026-10-11):** FS-01.R40–R45 authorizes recovery for every
  quota-interrupted participant/private/closing/judge chat, including concurrent openings and
  pipeline-owned rooms. This narrowly replaces explicit-intervention-only error recovery for
  confirmed quota interruptions while preserving the same unfinished room opportunity and
  published/withheld work. Pause/End, stage/run closure, existing read/submission authority and
  completed allowance remain authoritative; it does not authorize retry of other failures.
  Guarded continuation is in `internal/server/quota_dispatch.go`,
  `internal/server/quota_notice.go`, `internal/state/quota.go`,
  `internal/state/quota_owners.go`, and `internal/state/think_tank_turns.go`; phase, restart and concurrent-opening regressions are in
  `internal/state/quota_room_test.go`. Current providers have no verified reset timestamp, so
  provider-driven timed recovery remains gated by FS-01.A28.

**Pipeline-owned rooms, 2026-10-08.** R41–R42 and A31 shipped. A32 stays planned until a
fake-provider race test cancels a live room turn on Stop while an unrelated private turn survives;
the fence and room closure are covered by state/manager tests.

R43–R51/A33–A37 are the 2026-10-06 confirmed Think Tank workspace/live-control upgrade, including
the explicit requirement to match the standard Chuck chat input. Implementation and automated/
fake-provider verification shipped 2026-10-07; bounded credentialed checks remain owed under
TS-06.R33. FS-02.R66–R67 and TS-08.R88–R89 own the shipped shared auto-grow fields and icon actions;
this upgrade uses their shared seams rather than a separate room input design. Pipeline-owned
rooms under R41–R42 use these general room controls subject to their run/stage closure guards.

Shipped 2026-10-06. R35's autocomplete uses the agent composer's shared `@`/`#` picker against one
participant chosen in the room composer, and appends that participant's name to each inserted
token. R8 is superseded by R12/R20. A new participant's turn limit defaults to 3 in setup.
Rendered evidence now includes both retained/tombstone room fixtures at 1024px/1440px and a
real-binary fake-ACP journey at 1024px/1600px in every appearance. Its MCP client stages explicit
contributions, verifies the opening barrier, shared input, live ceiling, scrolling, End and exact
judge results live/reloaded/in Archive. Credentialed Claude/Codex smoke (TS-06.R33) remains owed.

## 7. Traceability

- Desktop delivery, setup and membership (R64–R66/A46–A48):
  `ui/src/features/thinktank/{RoomComposer,ThinkTankSetupDialog,RoomTurnNotice}.tsx`
  and the corresponding page, setup and tab component tests.

- Origin: resumed **Think tanks** entry in `docs/ideas.md`; human scope revision 2026-10-05.
- Adjacent capabilities: FS-01 independent agent lifecycle; FS-03 ordinary provider chat and
  permission controls; FS-06 point-to-point mail; FS-11 opaque project resources; FS-13 annotations;
  FS-15 bounded context retrieval; FS-16 durable work coordination. Their existing contracts remain
  distinct.
- Adjacent coverage: FS-02.R65/A47, FS-03.R69–R70/A50–A51, FS-13.R26–R27/A17–A18,
  FS-05.R39/A22, FS-17.R21/A12 and FS-18.R19/A15. TS-14 owns the selected architecture.
- Tests: `internal/state/think_tanks_test.go`, `internal/server/think_tank{s,_handlers,_capture}_test.go`,
  `internal/messaging/think_tank_tools_test.go`, `ui/src/features/thinktank/ThinkTankPage.test.tsx`,
  `ui/src/features/thinktank/ThinkTankSetupDialog.test.tsx`;
  rendered review `ui/scripts/room-render.mjs`.
