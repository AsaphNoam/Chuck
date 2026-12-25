# FS-20 — Mobile remote control

**Status:** Partial
**Code:** `internal/remote/`, `internal/server/remote*.go`, `ui/src/features/settings/RemoteEditor.tsx`, `ui/src/remote/` (see TS-13) · **Journeys:** —
**Absorbed:** —

## 1. Purpose

A person can keep supervising and directing Chuck from a phone while the Mac keeps doing the
work. The phone is a companion control surface, not a second Chuck: repositories, worktrees,
terminals, credentials, backends, configuration, and agent execution stay on the Mac, and the Mac
remains authoritative for every state and decision. The phone is designed for being away, not built
from shrunken desktop screens: it opens on what needs the person, gives each decision its context,
and lets them continue conversations and start work against projects already configured on the
desktop. This spec says "the Mac" for the computer running Chuck. When that is an Ubuntu computer,
the desktop and phone say "computer" instead (FS-10.R32).

The phone reaches the Mac only over the person's own Tailscale network (tailnet), and only after
being paired from the desktop. Nothing is exposed to the public internet and Chuck operates no
cloud service or account. This is the one planned exception to FS-00.R1/R2 (FS-00.R18).

## 2. Behavior

### 2.1 Turning remote control on

- **R1 — Remote control is off until the person turns it on.** Desktop Settings gains a
  **Remote** section. Turning remote control on makes Chuck join the person's tailnet as its
  own device named `chuck` (FS-00.R19; the renamed device gives paired phones a new address, so
  they re-pair); no Tailscale application is required on the Mac. The first time, the section shows a Tailscale sign-in link that the person
  opens to approve the device; afterward Chuck rejoins on its own at every start while remote
  control stays on.
- **R2 — The section states the remote connection plainly.** It shows exactly one of:
  **Off**; **Needs Tailscale sign-in** (with the link); **Connecting**; **On** with the phone
  address `https://chuck.<tailnet>.ts.net`; or **Unavailable** with the reason and a repair —
  including **Turn on MagicDNS** and **Turn on HTTPS certificates** in the Tailscale admin console,
  which remote control requires.
- **R29 — The public name disclosure is stated before turning it on.** The Remote section
  says that turning on HTTPS certificates publishes the device name `chuck.<tailnet>.ts.net` in
  public certificate-transparency logs, while the device itself stays reachable only from the
  tailnet.
- **R3 — Only tailnet devices can reach it, over HTTPS.** The phone address is reachable
  only from devices on the same tailnet, with a valid certificate. Remote control never publishes
  Chuck to the public internet. The desktop browser interface on the Mac is unchanged, including
  its same-machine trust (FS-00.R2).
- **R4 — Turning it off cuts remote access at once.** Every open phone connection closes
  and the phone address stops answering. Paired phones stay paired, so turning it back on restores
  them without pairing again.
- **R5 — The phone needs Tailscale too.** The phone must run the Tailscale app signed in
  to the same tailnet. Chuck does not install or configure the phone's Tailscale and says so
  where pairing starts.

### 2.2 Pairing and revoking phones

- **R6 — Pairing starts only on the desktop.** **Pair a phone** shows a QR code and an
  8-character pairing code, valid once and for five minutes; a new code replaces an older one.
  Scanning opens the phone app with the code filled in; typing the code into the app works too.
  On iPhone, where a home-screen app does not share Safari's storage, the app asks the person to add
  it to the Home Screen first and to enter the code there. The phone app proposes a name for the phone
  (editable). The desktop then asks **Allow this phone?** with that name; the phone gains access only
  after the person allows it. A declined, expired, or already-used code pairs nothing and tells the
  phone to start again from the desktop.
- **R7 — Only a paired phone sees or does anything.** A tailnet device that is not
  paired, or whose pairing was revoked, receives only a page saying it must be paired from the
  desktop — never agent, task, project, or transcript data, and never an action.
- **R8 — The person manages paired phones on the desktop.** The Remote section lists each
  paired phone with its name, when it was paired, when it was last seen, and whether notifications
  are on. **Rename** and **Revoke** are available. Revoking takes effect immediately: the phone's open
  connection closes and it shows **This phone was unpaired**. A phone can also **Unpair this phone**
  itself. Pairings persist across Chuck restarts until revoked or unpaired.
- **R9 — A pairing lives with the installed app.** Clearing the phone browser's site data
  or deleting the installed app loses its pairing; that phone must pair again, and the desktop's
  stale entry remains until revoked.

### 2.3 The phone app

- **R10 — It is an installable web app served by the Mac.** Opening the phone address in
  the phone browser runs the app; adding it to the home screen installs it. It works on Android
  (Chrome) and iPhone (Safari, iOS 16.4 or later). It always runs the version the Mac serves; there
  is nothing to publish or update separately.
- **R11 — Home opens on what needs the person.** Home has three parts, across every
  project:
  - **Needs you** — agents with a pending permission request or in `waiting_input` or `error`
    (FS-02.R3); tasks in `interrupted` or `dependency_failed` (FS-16.R8/R16, FS-02.R44); pipeline
    runs in `paused` or otherwise needing attention (FS-14.R12/R29/R54). Oldest first, each saying
    what is needed in one line.
  - **Moving** — busy agents, running tasks, and active pipeline runs, grouped by project; a run
    shows its stage position (for example "Stage 2 of 4").
  - **Since you last looked** — agents that became `done`, tasks that finished, and runs that reached
    a terminal state since this phone last opened Home, with their outcome. An agent whose task or
    run is under **Needs you** is not listed again here; that entry opens its conversation.
- **R12 — A decision carries its context.** A permission request opens as a card showing
  the agent (its name, or its role when unnamed), the tool and its command or a diff summary, and the agent's latest
  message, with **Approve** and **Deny** exactly as on the desktop (FS-03.R15/R21). A `waiting_input`
  question shows the agent's latest message and a reply box. Each card also opens the full
  conversation.
- **R13 — Conversations can be continued.** Opening an agent shows its transcript for reading on a
  phone (messages in full; tool calls collapsed to one line that expands; diffs viewable) and a
  composer offering Send, the held follow-up while the agent is busy, and Steer where the runtime
  supports it (FS-03.R6/R48–R50). Cancel, Stop, and Resume follow FS-01.R6/R7/R10.
  Terminal-interface agents show status only; the terminal itself is desktop-only. The phone loads
  the latest bounded window of the conversation; while older history exists, a **View more** control
  above the conversation shows one older window per selection, up to the start of the conversation.
  No number of windows or total size ends it early. A streamed message counts as one event and is
  never split between windows, so every window starts at the beginning of a message. The latest
  window holds at most 500 events and each older one at most 1,500, both within about 2 MiB; a
  single message over 2 MiB is the only one delivered in parts, which join when both are loaded.
  Windows the person has shown stay loaded until the conversation is left or revised. The phone
  reads the next older window in the background and keeps it unshown, so View more shows it at once
  and starts reading the one after; a selection before that read finishes shows a loading status and
  then the window. A background read that fails is retried on the next selection. One older or
  gap-recovery read runs at a time. Showing a window preserves the visible message position; an
  exhausted history stops fetching and removes the control. A failed selection states the error and
  retries on the next selection. Live refreshes preserve contiguous loaded history and recover
  intervening pages without duplicates; recovery is limited to three reads, after which the phone
  visibly states that it returned to the latest window instead of showing a gap, and View more
  continues from there. Changing agents clears retained history and pending recovery. A pending
  permission request or the latest reply that falls before the window still appears (TS-13.R18).
- **R14 — Tasks and runs can be redirected.** A task offers Retry, Re-arm (reusing its
  existing prerequisites or removing them), Record result, and Cancel under their FS-16.R22–R25 rules.
  A pipeline run offers Continue (with optional input for a blocked stage), Retry stage, Replace
  orchestrator, Retry cleanup, and Stop under their FS-14.R12/R13/R20/R73/R77 rules. Each opens its
  agent's conversation where one exists.
- **R15 — New work starts against configured projects.** **New work** asks for an
  existing active project, then offers:
  - **Ask Chucky** — opens that project's running `chucky` agent, or launches one with the
    runtime the desktop New Agent form would preselect, and sends the typed instruction;
  - **New task** — a display name, an instruction, and a role, launched with the preselected runtime
    and no prerequisites (FS-16.R1/R2);
  - **Start pipeline** — an existing template, run goal, and its required inputs, using the
    configured stage runtimes (FS-14.R3/R80).
  Creating or editing projects, roles, templates, and runtime choices beyond these defaults is
  desktop-only.
- **R16 — Desktop-only surfaces stay on the desktop.** The phone offers no terminal,
  Settings, roles/projects/backends editing, federation, annotate-and-assign, worktree creation or
  cleanup, clone, switch runtime, rename, archive search, dashboard layout, skins, or onboarding.
  R30–R32 and R35–R37 supersede this restriction only for task-prerequisite editing, pipeline
  replacement runtime choices, diff annotation-and-assignment, new-agent runtime choice, rename,
  clone, chat backend/model/effort switching, single-agent archive, and tracked-file reads (R40
  later removes the task-prerequisite editing exception); the other listed surfaces stay
  desktop-only.
- **R17 — The app is live while open.** Every view updates without refreshing while the
  phone is connected, and catches up to current state after reconnecting.
- **R30 — Re-arm can edit prerequisites on the phone.** On an `armed`, `ready`, or
  `dependency_failed` task, the Re-arm flow starts from the task's current arms and lets the person
  add, remove, or change work-result and named-signal prerequisites before submitting the complete
  replacement set. The Mac applies the same project, source, outcome, cycle, cardinality, and state
  validation as the desktop under FS-16.R5/R15/R23; the phone receives the same typed refusal and
  preserves the draft when validation fails. This supersedes R14's former reuse-or-remove-only
  mobile restriction.
- **R31 — Replacing an orchestrator can choose its runtime.** The phone's Replace
  orchestrator flow shows the Mac's configured backend/model choices and each model's allowed
  effort and fast-mode values, preselected to the run's standing assignment. The person may change
  those values for the replacement; the Mac validates the submitted assignment against its current
  configuration before launching it. Backend/model environment, credentials, configuration, and
  editing remain desktop-only. This is the one runtime-choice exception to R15/R16; new agents,
  tasks, and pipeline starts still use their configured defaults.
- **R32 — A phone can annotate and assign a diff.** In a chat-interface agent's phone
  conversation, selecting a contiguous diff-line range opens a phone-sized form for the required
  instruction and the FS-13 targets: the current agent, another running chat agent, or a new task.
  The phone's new task launches the source agent's role in its project with the runtime defaults
  of R15, then delivers to it; a retry after a failed delivery targets that launched agent rather
  than launching another. The FS-13 overall instruction stays desktop-only. The structured anchor, excerpt clipping, bounded browser-local drafts, delivery, durable source
  event, failure preservation, and target validation are the same as FS-13.R2–R9/R11–R17. Terminal
  agents remain ineligible. This supersedes R16's blanket annotate-and-assign exclusion only for
  live diff lines; other transcript-event and archive annotation interactions remain desktop-only.
- **R33 (shipped 2026-10-02) — The phone follows the desktop's dashboard → project → chat flow.** Home
  is the phone form of the desktop project dashboard (FS-02.R29/R30): every active configured
  project, including one with no agents, plus an unavailable-project entry for a force-deleted
  project still referenced by a non-archived agent, each showing its title and color (a deleted
  project reads *Unavailable project*, never its id — FS-02.R69),
  its agent count, and its live per-state summary, ordered as the desktop orders them. Above the
  projects, a compact **Needs you** list keeps R11's attention items for agents and pipeline runs,
  oldest first, each opening its card or conversation; it is hidden when empty. R11's **Moving** and
  **Since you last looked** sections leave the phone. Archived projects and agents do not appear;
  archive browsing and search stay desktop-only. This supersedes R11's Home layout.
- **R34 (shipped 2026-10-02) — A project page lists its agents.** Selecting a project opens its phone
  project page, the phone form of `/project/:project-id` (FS-02.R31): one row per non-archived agent
  with its name, role, backend · model, state badge, and single-line preview (FS-02.R2/R3/R5),
  running agents first and stopped agents dimmed (FS-02.R6/R45); the project's pipeline runs that
  are not terminal; and two separate actions, **New agent** (R35) and **Start pipeline** (R41).
  Selecting an agent opens its phone conversation (R13);
  a stopped agent offers Resume under FS-01.R10/R31. Agents launched for tasks appear here as
  ordinary agents.
- **R35 (shipped 2026-10-02) — New agent starts work from a project page.** **New agent** on a project
  page asks for a role, shows a suggested editable name (FS-01.R1/R4), and offers the runtime choice
  of R31 — the Mac's configured backend/model and each model's allowed effort and fast-mode values,
  preselected to the defaults the desktop New Agent form would choose (FS-01.R5/R30/R35). It has no
  message field; the person writes to the agent in its conversation. The phone launches only the
  chat interface; terminal agents, worktree forks, groups, and per-launch permission overrides stay
  desktop-only. The new agent opens in its phone conversation. A rejected launch shows the desktop's
  reason and keeps every entered value (R27). The global **New work** screen — Ask Chucky, New
  task, and its Start pipeline — leaves the phone; R41 moves Start pipeline to the project page.
  This supersedes R15 and R31's defaults-only rule for new agents.
- **R36 (shipped 2026-10-02) — Agent management actions on the phone.** An agent's phone screen offers,
  each under its desktop rules and only where the desktop would offer it:
  - **Rename** (FS-01.R4 name contract);
  - **Fast mode** on a running chat agent, applied without a restart (FS-03.R47). The running
    chat's effort is changed from the conversation toolbar control in R43, so Manage does not
    repeat the same next-turn setting. The staged runtime switch below still includes Effort;
  - **Switch runtime** — backend, model, and effort — on a running chat agent (FS-01.R13–R15),
    choosing from R31's runtime options; switching the interface stays desktop-only;
  - **Clone** under FS-01.R36, showing its unavailable reason when Clone is not available, and
    opening the new agent;
  - **Stop** opens the same confirmation from the agent screen and project row actions (R48).
    **Stop** leaves the session available to resume. **Stop and archive** uses the existing archive
    action, which stops the agent, removes it from phone lists, and leaves restore on the desktop.
    Cancel closes the confirmation. Both choices are disabled offline or while a request is
    pending. Offline, the confirmation itself says to reconnect; while pending, only the chosen
    choice shows progress. A refusal is shown in the confirmation. A reply that arrives after the
    user has left the agent screen does not move the phone.
  - **Archive** under FS-05.R32. Because restoring an archived agent stays desktop-only (R33), the
    phone asks once to confirm and says that restore is on the desktop; the agent then leaves every
    phone list and its open phone screen returns to its project.
  This supersedes R16 for rename, clone, and switch runtime, and for archive of a single agent.
- **R37 (shipped 2026-10-02) — The phone shows what an agent changed and ran.** An agent's phone screen
  has **Files** and **Commands** views of its FS-05.R15/R16 tracking: each changed file with its
  edit count and last-touched time, and each command with its exit status, newest first. A changed
  file with a diff opens that diff in the conversation; **Open file** shows the file's current
  text read-only in the R56 reader with the desktop's size, binary, and encoding limits (FS-03.R64).
  File reads admit paths in that agent's own changed-files list and shared resources under R65.
  The phone cannot search arbitrary files or follow a symlink at the tracked path. R55 governs
  annotation of tracked-file text.
- **R38 (shipped 2026-10-02) — Agent mail stays off the phone.** The phone offers no mailbox reading or
  mail sending; agent mail remains agent-to-agent (FS-06).
- **R40 (shipped 2026-10-02) — Tasks leave the phone.** The phone has no task screen, task list, task
  rows, or task controls: Retry, Re-arm and its prerequisite editor (R30), Record result, Cancel, and
  New task become desktop-only. Tasks in `interrupted` or `dependency_failed` no longer appear in
  **Needs you** and no longer notify phones; the agents those tasks launched remain ordinary agents
  on their project pages, and their own attention states still appear and notify. Opening a former
  task link, such as an older notification, shows Home. Diff annotation's new-task target (R32)
  stays, because it opens the launched agent rather than a task page. This supersedes R11, R14, and
  R18 for tasks and supersedes R30.
- **R41 (shipped 2026-10-02) — Start pipeline from a project page.** **Start pipeline** on a project page
  is the former New work pipeline flow with that project fixed: a valid existing template, an
  optional display name, the run goal, and the template's required inputs, using the configured
  stage runtimes and the same shared-workspace acknowledgment as the desktop (FS-14.R3/R80). The new
  run opens on its phone run screen; a refused start shows the desktop's reason and keeps entered
  values (R27).

### 2.4 Phone notifications

- **R18 — Installed phones can receive attention notifications.** After the person
  allows notifications in the installed app, the phone is notified when an agent raises a permission
  request or enters `waiting_input` or `error`, when a task enters `interrupted` or
  `dependency_failed`, and on `pipeline_needs_attention`. Completions (`done`, `pipeline_completed`)
  do not notify the phone. The desktop per-type mutes (FS-02.R24) also apply, and each phone has its
  own notifications switch.
- **R19 — Notification text is minimal.** A notification names the agent or run, the
  project title, and the kind of attention (for example "Atlas in My App needs permission"); it
  never shows the project id (FS-02.R69); a project no longer configured still notifies, as
  "in an unavailable project". It never
  includes commands, diffs, message text, or file contents; those appear only inside the app.
- **R20 — Notifications are grouped.** Attention from one project or run arriving within a
  short window replaces or updates one notification instead of stacking many.
- **R21 — Tapping opens the decision; nothing is decided from a notification.** Tapping
  opens the matching card. Notifications carry no Approve, Deny, reply, or other action buttons.

### 2.5 Keeping the Mac awake

- **R22 — Optional keep-awake while work is active.** The Remote section offers **Keep
  this Mac awake while work is active**, off by default and usable with or without remote control.
  While on, Chuck prevents idle system sleep whenever any agent is busy or waiting on a
  permission request or any pipeline run is active, and allows sleep again once none is. It states
  that closing the lid or choosing Sleep still sleeps the Mac. Chuck on Ubuntu omits this control.

- **R42 — Commands leaves the phone agent views.** The agent screen offers Chat,
  Files and Manage without Commands. This supersedes only R37's Commands-view promise; its Files
  behavior and access restrictions remain unchanged. Transcript command activity and capture/API
  behavior remain under FS-05.R40. Web links and tables follow FS-03.R78–R79; no new phone file
  access, annotation or custom touch-menu behavior is introduced.

- **R43 — The companion adopts the Figma mobile composition.** The `/mobile`
  study in AgentDeck — Theme Exploration (`OykxmXqZnnyA67QA1lv3AU`) governs the phone's
  visual overhaul: a quiet unframed header — only the navigation menu trigger, Chuck logo and
  “Chuck” over the page background, with no bar fill, rule or label — opening a Home/This phone
  navigation menu, omitted entirely on an agent chat,
  a connected-workspace introduction, separated attention cards, compact project and agent rows,
  clear page identity, quiet Chat/Files/Manage tabs, readable conversation and inset composer,
  pipeline stage summary and progress timeline, phone connection/notification panels, and
  phone-sized setup/confirmation sheets. The product uses real state and existing controls,
  including Manage, rather than the study's synthetic content, preview controls, device frame,
  status bar or surrounding studio. Pairing retains R6's eight-character code and iPhone install
  handoff. The shield beside **Private to your tailnet** stays aligned immediately beside the
  heading text, including when the heading wraps. Long content, empty/error/offline states and
  action refusal remain usable at 360–430px.
  All three Chuck appearances share this composition and use their existing semantic palettes;
  the phone follows the shared durable appearance preference, with selection under R50.
  The appearance's existing background wallpaper remains visible behind phone content; Sky &
  Grove shows only its soft glows on the phone, without the ring layer that stretches across a
  tall, narrow viewport. Home opens with the connection status and no tagline, and lists each
  project as its own card with space between cards. While a turn is active, Cancel sits in the
  composer beside Attach; there is no separate control row below the conversation.
  This supersedes R16's skins exclusion for applying and selecting the configured appearance.
  Manage uses quiet, compact fields and actions separated by rules rather than stacked cards.
  Files has compact text actions. The chat composer has one outline enclosing the textbox and
  Send inside at the bottom right. Above the composer, outside it, sit two outlined,
  slightly raised buttons with Send's small-radius inset surface and compact horizontal padding:
  the button at the left shows only the model name and opens the Switch runtime sheet. The effort at
  the right, shown only when the live model declares efforts, changes the running agent's effort
  to the next one in the model's order on each tap, wrapping after the last (model default
  counts as the model's default effort). Typing adds no blue
  highlight to the textbox. Send uses R68's quiet outlined surface within a 44px touch target.
  The New agent modal is centered in the viewport; other phone sheets retain their placement.
  The agent header places an icon-only back chevron beside the persona line above the name, with no separate
  project/back action row. Context usage sits between the identity header and tabs, using
  live percentage and exact token counts when known. Stop sits at the tabs row's right edge,
  outside the tablist. In a stopped chat agent's Chat tab, a full-width Resume button follows
  the transcript in place of the composer, with a refused resume shown next to the button.
  Other views retain Resume at the tabs row's right edge for stopped agents.

- **R44 — Live chat work is visible on the phone.** At the conversation tail,
  a running, busy chat agent shows the desktop's spinner and **Working…** label, including
  while thinking or streaming. Idle, waiting for input, stopped, terminal and disconnected
  views show no working indicator. Reduced motion uses the desktop's slower rotation.

- **R45 — Group membership is visible on the phone.** A project's agent list
  displays collapsible named group sections with member counts and Ungrouped last, retaining each
  agent's name and live state. Each group header uses the shared desktop state-count summary,
  including waiting, busy, idle and stopped counts. The summary can wrap inside the group toggle
  so the New agent button stays clear at phone widths. Agent labels on the list and conversation
  use the desktop vocabulary: Waiting, a neutral dash for unknown, Error for a stopped failure,
  and Stopped for other stopped agents. A visible chevron beside the group label and count shows its
  collapsed or expanded state; group actions remain separate controls. Within each section,
  conversations with recorded user or assistant messages appear newest first, including stopped
  conversations. Conversations without messages follow those with messages. New messages update
  the order while the project is open. Membership changes from either device reach both desktop
  and phone through shared live state. This extends R34.

- **R46 — Group selection and actions work on the phone.** Phone New agent
  offers FS-02.R72–R73's optional Group picker. Manage offers the same picker for reassignment
  and blank removal. Group headers offer FS-02.R75–R76's Stop group and Archive group with their
  confirmations and result feedback. Each group header, including the ungrouped one, also offers
  a New agent in this group button: it opens the same New agent dialog with that group
  preselected, the dialog still starts with Advanced collapsed and its other defaults, and the
  collapsed summary names the group. Offline disables these actions under R23; a refused move or
  launch retains entered values. This supersedes R35's groups exclusion and extends phone
  management only for these group actions. Desktop uses drag and the picker; the phone uses
  the picker, with no mobile drag. These actions update desktop and other phones live.

- **R47 — Phone group choices survive navigation.** Each project's expanded and
  collapsed agent groups, including Ungrouped, retain their choices while moving between phone
  screens in the same page session. Choices are device-local and project-scoped; a reload may reset
  them and they never write the desktop layout. Every group, including Ungrouped, starts collapsed
  until the person expands it.

- **R48 — Long pressing a phone agent row opens its actions.** A stationary
  half-second press opens a dismissible action sheet instead of navigating. A tap still opens chat;
  movement, scrolling, cancellation and unmount cancel the press. Offer Open chat, Rename,
  Stop/Resume, Switch runtime, Clone, Move to group and Archive with the same phone permissions,
  availability, confirmations and failure feedback as the existing conversation controls. Runtime
  changes remain chat-only; terminal reveal and interface switching remain desktop-only.
  Keyboard context-menu invocation opens the same sheet. Offline permits inspection and navigation
  but disables mutations. Forms retain values on refusal and closing returns focus to the row.

## 3. States & transitions

Desktop remote connection: `Off → Needs Tailscale sign-in → Connecting → On`; `On → Connecting` on
network loss; any state `→ Unavailable` on a failure with a stated repair; any state `→ Off` when
the person turns it off.

Pairing: `Code shown → Awaiting allow → Paired`; `Code shown → Expired | Used`;
`Awaiting allow → Declined`; `Paired → Revoked | Unpaired`.

Phone connection: `Connected ↔ Reconnecting → Mac unreachable (since <time>)`; any state
`→ Unpaired` when the pairing ends.

## 4. Edge cases & errors

- **R23 — An unreachable Mac is stated, not hidden.** When the Mac is asleep, offline, or
  not running Chuck, or remote control is off, the phone shows **Mac unreachable since <time>**,
  keeps the last-known content visibly marked as stale, and disables every action. Nothing typed or
  tapped is queued for later delivery.
- **R24 — The first decision wins.** When the desktop and a phone, or two phones, act on
  the same permission, question, task, or run, the first accepted action wins and the later one sees
  what already happened (for example **Already answered on the Mac**) with the current state; it is
  never applied twice.
- **R25 — A stale notification opens the current truth.** Tapping a notification whose
  item was already resolved opens that item in its current state with what resolved it.
- **R26 — Loss of Tailscale sign-in is repairable on the desktop.** When the tailnet
  device's sign-in expires or it is removed from the tailnet, the Remote section returns to **Needs
  Tailscale sign-in** and phones see **Mac unreachable** until it is repaired.
- **R27 — Refused actions explain themselves.** An action the Mac refuses (for example
  Steer on a runtime without steering, Resume on an archived agent, Re-arm in a disallowed state)
  shows the same reason the desktop would, and the composer keeps the person's typed text.
- **R39 (shipped 2026-10-02) — Phone screens follow archival and removal.** When an agent is archived or
  its project archived from either device, it leaves every phone list and an open phone screen for it
  shows **Archived on the Mac** with a way back to its project or Home; when a project is archived,
  its open project screen says so and returns to Home.
- **R28 — Notification delivery failures are visible.** When a phone's notification
  permission is withdrawn or its subscription expires, the phone's desktop entry shows
  **Notifications off**, and the installed app offers to turn them back on.

- **R49 — Phone chat keeps browser-local drafts.** The mobile composer uses
  FS-03.R36's exact per-agent text, navigation/reload restoration, twenty-draft retention,
  deletion cleanup and newer-draft protection for Send and Steer. Drafts stay on this browser
  and never queue delivery on reconnect.
- **R50 — This phone offers Theme.** Choose Chuck Core, Sky & Grove or Studio
  to save the same durable appearance preference used by desktop and other paired phones.
  The setting explicitly says it applies to all Chuck browsers. Saving is disabled offline;
  a failed save reports the refusal and leaves the previous appearance active. This supersedes
  R16's configuration/skins exclusion only for appearance selection.
- **R51 — Returning to the open phone app recovers current state automatically.**
  When an existing phone page returns from the background, including restoration from the browser's
  page cache, it recovers its live connection and catches up to the Mac without a manual refresh.
  Restoring network access while the page is visible also recovers automatically. The phone keeps
  last-known content visible while reconnecting, identifies recovery through its existing connection
  status, and enables actions only with a verified live connection and its completed agent snapshot;
  replacing a stale connection requires a new snapshot. An unavailable Mac
  follows R23; a revoked pairing follows R8. Repeated foreground/network signals do not disrupt a
  recovery already in progress. No action or draft is queued, sent or replayed by recovery.
- **R52 — Connection recovery preserves the person's place and unsent input.**
  Recovery happens within the existing page: retain its route, selected tab, open form and entered
  values, composer text and selected attachments, and transcript reading position rather than
  navigating Home, reloading the page or jumping to the newest message. Refreshed state follows the
  existing archival/removal behavior (R39) and bounded transcript/history recovery (R13), including
  its explicit latest-window fallback when the loaded history cannot be bridged. Draft ownership,
  retention and deletion remain R49 and FS-03.R36/R86; recovery never overwrites newer input.
  Browser termination or a cold launch retains existing route/draft restoration behavior and adds
  no promise to restore transient forms or scroll position across page destruction.
- **R53 — Recovery avoids unnecessary traffic and repeated failed attempts.**
  Returning to an already healthy phone connection does not replace it. A silently stalled
  connection is also detected and recovered while the app remains visible, without requiring a
  return event or manual refresh. Repeated failures retry at increasing, capped delays while the
  page is visible; connection checks and recovery retries pause while hidden. An existing healthy
  live connection may remain open while hidden; zero background traffic is not promised. A revoked
  pairing stops recovery until paired again. Recovery adds no recurring HTTP health polling to a
  healthy connection and does not alter desktop behavior.
- **R54 — Leaving and reopening a screen returns to the same place.** Within one page session the
  phone remembers each conversation's reading position and each other screen's scroll position.
  Reopening a conversation returns to the message that was at the top of the screen; a
  conversation left at its newest message, or opened for the first time, opens at its newest
  message. If the remembered message is no longer in the loaded history, the conversation opens at
  the oldest loaded message. Home, project and run pages return to their previous scroll position
  when revisited. Positions are not kept across a reload or browser termination. While a
  conversation is scrolled away from its newest message, a floating **Jump to latest** button,
  matching the desktop transcript's, returns it there.

- **R55 — Phone annotations cover conversation events and tracked-file text.**
  FS-13.R28–R31 extend the existing diff annotation flow to selected text or a whole eligible
  transcript event and selected text in an already permitted tracked-file preview, with one
  source-agent batch accessible from Chat and Files and an optional overall instruction. This
  supersedes R16/R32's transcript-event exclusion, R32's desktop-only overall instruction, and
  the initial opened-file annotation exclusion. File annotation remains limited to the agent's
  tracked files. R65 adds a read-only preview scope.
  New task follows FS-13.R30's preflight and configurable, source-prefilled New agent form instead
  of R32's immediate default-only launch; R40's exclusion of a phone task page remains. Tracked
  Markdown previews support Source/Rendered capture under FS-13.R25/R28. Recorded annotation cards
  and duplicate-prompt suppression follow FS-13.R31. Terminal agents remain ineligible; archive and
  Think Tank annotation phone surfaces are outside this change. Stopped sources can still assign captured context to another
  running chat agent or a new task; current-agent delivery follows FS-13.R37's wake, queue and Steer rule.

- **R56 — Saved file tabs extend the existing Files view.** Apply
  FS-03.R101–R106 to the phone's permitted tracked files. Opening a file from Files or
  a transcript file link opens a full-screen reader over the current view. Both reader Back and
  system Back return to
  that view without closing the saved file tab. The compact header keeps Back and the file
  name visible; File options contains display controls, reload, annotation and open-file tabs.
  The document uses the remaining viewport; ordinary metadata does not consume a reading row.
  Transcript links preserve cited lines and use the existing filtered remote file read;
  unavailable or unpermitted files show a reader error without navigating the browser. R65 also
  admits project shared-resource links in this reader.
  This supersedes only R37's single preview moving between rows; tab closure is explicit and
  Open file opens/selects instead of toggling a preview closed. Restore membership, active tab,
  modes and positions from this phone browser's site data on entering Files after navigation or
  reload. R37's tracked-path/no-follow access, R55's annotation scope and the existing offline
  rules remain unchanged. Tabs add no arbitrary-file route, archive reader or phone room screen.
  System Back also closes the New agent or Start pipeline sheet over a project before leaving it.

- **R57 — Find skills and commands while composing on the phone.** In a running chat
  agent's phone composer, typing `/`, `#`, `$`, or `@` at the start of the draft or after
  whitespace opens the same list of that agent's advertised entries eligible under FS-03.R122.
  Typing after the prefix filters by advertised name or description, ignoring case. An empty query
  shows all eligible entries. Rows show FS-03.R122's readable name, the description and the input
  hint when supplied.
  The list has command entries only. Prefixes inside a word, such as the `@` in an email address, stay plain text.
- **R58 — Insert a command and keep editing.** The non-modal popup sits above the
  composer, stays usable with the phone keyboard open and scrolls when its rows exceed the
  available space. Tapping a row replaces the active token with a blue name under FS-03.R121 and a
  separating space, preserving surrounding draft text and attachments. The caret lands after the
  insertion and the composer remains ready to type. For example, `$rev` can complete to blue
  `review` when the agent advertises `$review`. The invocation `/$review ` is the text saved in
  the browser-local draft under R49 and delivered if sent. For adapters outside FS-03.R121,
  tapping a row inserts the invocation as ordinary text.
  The person sends it via the normal Send or Steer action. Dismissing the popup or leaving the
  token preserves the draft. While looking up commands, with no match, or if the list is
  unavailable, the composer remains usable. Suggestions belong to the active chat and token, and
  the popup closes when leaving the chat. The feature covers the phone agent composer.
- **R59 — Pull up at the newest message to refresh.** The browser's own pull-down at the top of
  a phone conversation reloads the page. Pulling up past a clear threshold while the
  conversation is already at its newest message gives the same reload from the bottom. During
  the pull, a hint near the bottom edge says whether letting go will refresh. Letting go short of
  the threshold, starting away from the newest message, starting in a text field or sheet,
  pulling while a sheet or dialog has focus, pulling within about a second of editing a focused
  text field, or using more than one finger does not refresh. A focused but idle composer does
  not block the pull.
  Ordinary scrolling outside R60's captured gesture and the existing composer, draft (R49) and
  position (R54) rules stay unchanged.
- **R60 — Native-style bottom refresh feedback and cancellation.** R59's bottom
  pull uses a small circular arrow near the bottom edge instead of a text popup. The arrow
  rotates with the current pull distance. It rises from below the viewport, slowing to a stop
  with its center about 12% of the viewport height above the bottom at the refresh threshold.
  Reaching the threshold takes finger travel of about 40% of the viewport height.
  Reversing the pull lowers the indicator and unwinds the arrow. Once an upward
  pull at the newest message begins, finger movement cannot scroll the thread until release
  or cancellation, even when the finger returns past its starting position. Release below the
  threshold cancels; release beyond it reloads and shows a spinning arrow while refreshing.
  A gesture beginning downward or horizontally remains ordinary scrolling. R59's exclusions
  still apply. Accessible status distinguishes pulling, release-to-refresh and refreshing;
  reduced motion shows the indicator at its resting position and disables continuous spin while
  keeping threshold feedback.

- **R61 — Cycle runtime choices in the phone New agent modal.** In both the project
  and annotation launch flows, show Backend, Model, and applicable Effort in the main section
  with Advanced closed. Each shows its current value and advances one choice per activation,
  wrapping at the end of its list without opening a menu. Use the available backends and the
  selected backend's models in catalog order, and the selected model's advertised effort order.
  A fresh launch starts at the configured backend, its default model, and that model's default
  effort under R35. Use the first catalog entry when a backend or model default is unavailable.
  If a model advertises efforts without a configured default, start at **Model default** and
  include it in the cycle. A choice with only one value remains readable without a cycle action.
  Omit Effort when the selected model offers no effort choices. Show a **Fast mode** on/off
  toggle alongside the cycling controls when the selected model supports it. Fast mode starts off.
  This supersedes FS-01.R37/R47's runtime placement for the phone New agent form.

- **R62 — Show a compatible launch selection before submitting.** Changing backend
  immediately selects that backend's default model and the model's default effort. Changing
  model immediately resets effort to the new model's default. Both changes turn off Fast mode.
  Cycling effort preserves the current Fast mode setting.
  Runtime selections belong to the open form and take effect when the person submits the launch.
  The form submits exactly the selection it shows. If a catalog refresh withdraws a backend,
  model, effort or Fast mode the person chose, the form keeps that choice visible, marks it
  unavailable, explains why and blocks submission until the person picks an offered value.
  A refused launch retains the draft and shows the reason under R35. Closing the form discards
  its selections. The desktop launch form, chat runtime switching, and existing remote launch
  request and validation rules retain their behavior.

- **R64 — A quota bar sits between model and effort.** On a running chat agent whose
  subscription view (FS-09.R80) has a known 5-hour used percentage, the runtime row above the
  composer (R43) shows a hairline between the model and effort buttons, divided into four quarters
  by small gaps in R66's style, followed by the time until that window resets (amended
  2026-12-09). When the 5-hour percentage is unknown but the Weekly one is known, the line and
  countdown show the Weekly window instead. The fill is the share remaining (100 minus used), in
  the secondary text colour over a faint track with plenty left, amber when low and red when
  nearly empty. A nearly empty line keeps a red track even at zero. The countdown uses R66's
  format in a fixed-width slot, so the line's length stays steady, and is absent when the shown
  window has no future reset. No percentage or window name is visible. The line's accessible name
  names the window shown and states the share left, and the countdown reads as "Resets in …". A
  retained value that is no longer current keeps a dimmed fill over a dotted track, and its
  accessible name says it is not current (FS-09.R80). A value is not current when the last read
  failed or timed out, or when the shown window's reset has passed before the next read. With
  neither window known, or for an agent without a subscription view, the line is absent and the
  row is unchanged. When the effort button is absent, the line takes the remaining width. The
  Subscription quota disclosure keeps the detailed values.

- **R63 (implemented 2026-12-02) — Answer agent questions from the phone.** A pending agent question
  (FS-03.R124–R129) appears in Needs you as a question. It opens as a card that shows the agent,
  the runtime's message, every field and the agent's latest message. It offers **Submit** and
  **Skip** with the same validation, remaining time, outcomes and secret-field handling as the
  desktop. The first answer from any device wins (R24), and a phone that loses the race shows the
  resolved outcome. Fields fit a 360 px viewport with the phone keyboard open. A question Chuck cannot render on the
  desktop is not offered on the phone either. Notifications follow R18–R21, so a question is
  never answered from a notification.

- **R65 — Open project shared resources from phone chat.** A paired phone can open an absolute
  local file link (including a local `file://` link) or activate a local image in a chat when the
  path is inside that chat agent's project shared folder (FS-11). The existing reader and image
  viewer apply their format and size limits and open read-only. The project comes from the
  conversation. Reject other projects' shared-resource links, traversal, symlinks and special
  files. This extends R37/R56 and TS-13.R22 without adding tracked-file entries or project
  resource browsing on the phone. Saved viewer tabs recheck access on open and reload.

- **R66 (implemented 2026-12-09) — Project pages show active providers' quota.** The project
  screen heading shows compact quota rings to the right of the eyebrow and title. It shows one
  ring pair per backend that has a running agent anywhere on the Mac, because subscription quota
  is not scoped to a project, with the backend's name beneath. The outer ring is the 5-hour
  window and the inner ring the Weekly window. Each hairline ring is divided into four quarter
  segments by small gaps. The remaining share fills clockwise from the top in the secondary text
  colour, or amber or red at R64's low and nearly-empty thresholds, and the rest shows a faint
  track. No percentage is visible. Each ring's accessible name gives the backend, window and share
  left. Under the name, the time until the nearer future reset of the shown windows appears as its
  two largest units (`3d 5h`, `2h 14m`, `45m`), rounded up to the minute and updated each minute;
  it is absent when neither shown window has a future reset. Where several
  running agents share a backend, the most recently checked snapshot is shown. A window with no
  known percentage has no ring, and a backend with neither window known is left out, so the
  heading is unchanged when nothing is known. Stale values follow R64. Showing the rings starts no
  runtime and no read (FS-09.R83).

  Planned Antigravity phone bar and rings follow FS-09.R93, using the confirmed model group
  and proven scope for the R64 bar and grouping rings by backend, scope and model group.

## 5. Acceptance criteria

- **A1 (planned)** (R1–R4, R29) — Turning remote control on joins the tailnet, shows each connection
  state including the MagicDNS and HTTPS-certificate repairs and the certificate-log disclosure, and
  serves the phone address over HTTPS; turning it off closes open phone connections, and
  the loopback desktop interface behaves identically with remote control on or off. — server tests
  with a fake tailnet listener; manual gate on a real tailnet.
- **A2** (R6–R8) — A pairing code works once within five minutes and only after the desktop
  allows the phone; an expired, reused, or declined code pairs nothing; an unpaired or revoked device
  receives no data and no action, including the live stream; revoking closes an open phone
  connection. — server tests.
- **A3** (R11–R13, R17) — At a 390px-wide phone viewport, Home shows Needs you from seeded agents
  and runs (R33 replaced Moving and Since you last looked); a permission card approves and denies
  with the desktop result; a conversation sends, holds a follow-up, steers, cancels, and stops. —
  UI tests plus a fakeACP browser pass at phone size.
- **A4** (R14, R27) — From the phone, continue a paused run; a refused action shows the desktop
  reason and keeps typed text. Task retry, task creation, Ask Chucky, and the New work screen
  left the phone under R40/R33; starting a pipeline is A10's project-page journey. — server and UI
  tests plus the fakeACP browser pass.
- **A5 (planned)** (R18–R21, R25, R28) — Each attention event notifies a subscribed phone once,
  honoring desktop mutes and the per-phone switch; completions never notify; payload text contains
  no command, diff, message, or file content; notifications carry no actions; a resolved item's
  notification opens its current state. — server tests on the notification payload; manual gate on
  a real Android phone and a real iPhone.
- **A6 (planned)** (R22) — With keep-awake on, idle sleep is prevented exactly while work is active
  and released when idle; with it off, nothing is prevented. — server tests on the sleep-assertion
  lifecycle; manual `pmset -g assertions` check.
- **A7** (R23, R24, R26) — With Chuck stopped, the phone shows Mac unreachable, stale
  content, and disabled actions, and delivers nothing on reconnect; concurrent desktop and phone
  permission answers apply once and the loser sees what happened. — server and UI tests.
- **A8 (planned)** (all) — Real end-to-end journey: pair an Android phone and an iPhone over a real
  tailnet off the home network, receive a permission notification, approve it with details, reply
  to a question, launch a new agent from a project page, then revoke one phone. — manual gate.
- **A9 (planned)** (R31, R32) — At a 390px phone viewport, replace a pipeline orchestrator with a
  different configured model/effort/fast selection and annotate diff lines to each supported
  target; invalid runtime choices are rejected without mutation, and a failed annotation send
  preserves its draft. R30's Re-arm editing left the phone with tasks (R40).
  — server and UI tests plus a fakeACP browser pass at phone size.
- **A10 (planned)** (R33–R35, R41) — At a 390px phone viewport with seeded projects (one empty, one
  unavailable, one archived) and running, stopped, and archived agents: Home shows the Needs you
  list and exactly the active and unavailable projects with desktop counts and per-state summaries,
  updating live; a project page lists its non-archived agents in desktop order and its active runs,
  opens an agent's conversation, and resumes a stopped agent; New agent launches a chat agent with a
  non-default model/effort/fast selection; Start pipeline from that page starts a run in that
  project; an invalid runtime choice or a permission-bypass or interface field is rejected without
  launching, and a rejected launch keeps entered values; the global New work screen is gone. — server tests (launch body filter, shared
  validator) and UI tests plus a fakeACP browser pass at phone size.
- **A11 (planned)** (R36, R39) — From the phone: rename an agent, change effort and fast mode on a
  running chat agent, switch its model, clone it at idle (and see the unavailable reason while a
  turn is active), and archive it after the confirmation; the desktop shows each result; an
  interface switch, a restore, and every refused action return the desktop's reason; archiving an
  agent or its project on the desktop while its phone screen is open shows the archived state. —
  server and UI tests plus the fakeACP browser pass.
- **A12 (planned)** (R37, R38) — The phone lists an agent's changed files and commands, opens a
  changed file's diff and current text, and refuses reads of untracked paths outside R65's shared
  folder, another agent's tracked-only paths, relative escapes, and tracked paths replaced by a
  symbolic link. File search and mailbox routes remain unreachable from the tailnet. Verify with
  server route tests and UI tests.
- **A13 (planned)** (R40) — The phone shows no task screen, row, control, or New task; an
  `interrupted` task neither appears in Needs you nor notifies a phone, while its launched agent
  appears on its project page and its own attention still notifies; a `/task/<id>` link opens Home;
  every task route is unreachable from the tailnet. — server tests on attention, push, and the route
  inventory; UI tests.

- **A14** (R42) — At phone width, open an agent with recorded command/file activity.
  Chat, Files and Manage work; Commands is absent, recorded command activity remains inspectable,
  web-link taps open separately and wide tables scroll locally. *Verify:* phone component tests
  and FS-03.A59–A61's focused browser journey. This supersedes only A12's Commands-list check;
  its file-access and route-restriction checks remain owed.

- **A15** (R43) — Compare Home, project, populated permission conversation,
  Files/Manage, pipeline progress/recovery, This phone, pairing and setup sheets against the
  Figma `/mobile` reference at 390px, with 360px/430px long-content and offline checks.
  Core, Sky & Grove and Studio retain the common geometry and distinct existing palettes;
  changing desktop appearance reaches the phone after configuration refresh, unknown/failed
  configuration falls back to Core, and the phone appearance control follows R50. Exercise navigation,
  launch, conversation/permission, pipeline and unpair actions with existing refusal/draft
  preservation. Verify focused remote tests, presentation checks, development visual matrix
  and real-browser screenshots of the actual phone entry.
  Verify that the in-chat switch shows just the model, still opens the runtime sheet, and a
  stopped chat shows one full-width Resume action below the transcript. Resume restores the
  composer when the agent is running and stays available after a refusal.

- **A16** (R44) — A phone chat entering busy shows the working indicator;
  leaving busy or losing the connection removes it. Waiting for approval, idle, stopped
  and terminal agents show none. Verify focused state-transition tests and a real-phone-width
  browser pass across all three appearances, including reduced motion.

- **A17** (R45) — At 390px with agents in two groups and without a group,
  verify sections, counts, collapse, long names without horizontal overflow and bidirectional
  reassignment with a desktop session open. Verify per-group message order with a recent stopped
  conversation, an older running conversation and a conversation without messages. Deliver a new
  message and verify the receiving conversation moves up, including after reconnect.
  — phone component tests and a browser pass in all three appearances.

- **A18** (R46) — Create in an existing/new/blank group (including from a group header's New
  agent button, which opens collapsed with that group preselected), move through Manage,
  Stop group and Archive group; verify desktop reflects each accepted change and each device
  reflects changes from the other. Offline permits no action; refusals preserve the form values.
  — focused remote route/form tests and FS-02.A57's two-device browser journey at 390px.

- **A19** (R47–R48) — Collapse one project's group, visit an agent and another project,
  then return and verify independent retained choices. Tap a row; long press it; cancel by moving,
  scrolling and releasing early. Verify the action sheet at phone widths, keyboard dismissal/focus,
  running/stopped and offline availability, confirmation and a refused mutation retaining values.
  — focused phone tests and a phone-width browser journey.

- **A20** (R49) — Type exact multiline text, leave the agent screen, open another
  agent, return and reload: each draft is restored independently. Accepted Send/Steer clears
  only the submitted draft; refused delivery and newer text during delivery remain intact.
  Agent deletion removes its draft. — focused phone tests and browser journey.
- **A21** (R50) — From This phone choose Core, Sky & Grove and Studio; each saves
  the shared preference and applies across routes. A refused save keeps the previous appearance
  and reports the error; offline disables selection. Other config fields are refused by the
  paired-phone route without modifying configuration. — server/UI tests and phone browser journey.
- **A22 (planned)** (R17, R51) — Start connected, background the phone page, change agent status,
  resolve a permission and append transcript messages on the Mac, then foreground the page with
  its old live stream stalled and emitting neither open nor error. Without refreshing, the phone
  receives the current snapshot, refreshes the visible view and transcript without duplicates,
  and continues receiving new activity. Actions remain disabled through snapshot hydration.
  Verify phone connection/component tests for visible-return and page-cache restoration, plus a
  paired real iPhone Home Screen app and Android browser/installed-app background-return journey;
  simulated events alone do not prove device suspension recovery.
- **A23 (planned)** (R13, R49, R52) — Open a phone conversation with retained older history,
  scroll to an older message, type multiline text and select an attachment; recover after backgrounding
  while new messages arrive. The same conversation/tab and visible message position remain, with
  exact unsent input and attachments intact and nothing delivered. Repeat with a Files/Manage tab
  and an entered form; verify current values survive recovery. Exercise R13's bounded-gap fallback
  separately and confirm its explanation remains visible with the draft preserved. Verify component
  tests plus a phone-width real-browser journey with rendered scroll and network recovery.
- **A24 (planned)** (R8, R23, R51–R52) — Foreground while the Mac is unavailable: show stale
  cached content and the existing unreachable status, preserve input, and allow no mutation.
  Restore network access with the page visible and recover without refresh; deliver no previously
  attempted action. Closely spaced return/network signals do not create competing recoveries.
  Revoke pairing while backgrounded, then return: show the existing unpaired screen and admit no
  further protected stream data or actions. Verify connection/component tests for failures,
  overlapping lifecycle events and revocation, plus the paired-device recovery journey.
- **A25** (R51, R53) — Keep a hydrated stream healthy with server heartbeats and
  send repeated return/network signals: no replacement stream or recovery health request is made.
  Stall the stream while the page stays visible and emit no lifecycle/error events: recover through
  a new snapshot. During a prolonged outage, request counts follow the capped backoff rather than
  two-second browser retries; hidden pages make no recovery attempts, and returning resumes without
  competing streams or resetting backoff through duplicate signals. Verify fake-clock connection
  tests including initial connect/hydration timeouts, old callbacks after replacement and teardown;
  measure request counts in the phone-width browser journey. Real-device suspension remains A22's gate.
- **A26** (R54) — Open a conversation for the first time: it shows its newest message. Scroll to an
  older message, go back to the project and open another conversation, then return: the same
  message is at the top. Leave a conversation at its newest message, let a new message arrive, and
  return: the newest message shows. Scroll a long project page, open a chat and go back: the
  project page keeps its position. Verify phone component tests plus a phone-width real-browser
  journey with rendered scroll.

- **A27 (planned)** (R55) — Complete FS-13.A19–A21's phone capture, delivery and card journeys from Chat
  and Files. Verify that stopped-source routing preserves the batch, new-task success opens the
  launched agent, and terminal sources remain unavailable. Retain server rejection tests for
  untracked paths outside R65's shared folder, another agent's tracked-only path and symbolic
  links. Keep the remote route inventory covered. *Verify by:* phone
  component tests, remote-file/annotation route tests, a phone browser journey and the paired-device
  selection/keyboard gates in FS-13.A19.

- **A28** (R56) — Complete FS-03.A80–A82's phone portions at 360/390/430px:
  open a transcript file link and a Files list item into the full-screen reader; confirm
  Back returns to the originating view, cited lines are retained, the header stays reachable,
  and the document gets the viewport below the compact header. Open File options to switch
  modes and tabs; unavailable file links show an error inside the reader.
  Open an absolute workspace report link whose Files row is relative, then Reload and
  reopen its saved tab. The reader preserves the cited line and reads by the tracked spelling.
  open two tracked files, select/reorder/close tabs by touch/pointer and keyboard controls,
  navigate away and reload, and return to Files with saved order/mode/position. Long names and
  overflow keep controls reachable. Untracked reads outside R65's shared folder, symbolic-link
  and unavailable reads remain refused from restored descriptors and rendered-file links. Offline
  restored tabs do not show a saved file snapshot as current, and reconnect uses normal read
  authority. *Verify:* phone component/storage integration and existing remote-filter tests,
  phone browser journeys in each appearance; actual-device touch/reconnect remains a manual gate.

- **A29** (R57–R58) — In a live phone chat with an advertised `$review` skill, open the
  popup with each prefix, narrow by name and description, and tap the skill in a draft that also
  has other text and an attachment. Verify the blue `review` insertion, caret, exact `/$review `
  in the saved draft, continued typing, and delivery only after Send or Steer. Verify with
  phone component tests, a rendered phone-width browser journey, and tap, scroll, and keyboard
  checks on paired iPhone and Android devices.
- **A30** (R57–R58) — In the phone composer, type an email address, dismiss the popup,
  and exercise no match and an unavailable list. Switch chats while results are pending and verify
  that the new chat never offers the previous chat's suggestions. Check that the draft can still
  be edited and sent normally when suggestions are unavailable. Verify with phone component tests.
- **A31** (R59) — In a phone conversation at its newest message, pull up past the threshold and
  let go: the page reloads, with the hint shown during the pull. A short pull, a pull started
  away from the newest message, in the composer text field, with a sheet field focused, right
  after typing in the composer, or with two fingers does not reload. With the composer focused
  but idle for a second, the pull reloads. *Verify:* phone component tests; the gesture and hint on paired
  iPhone and Android devices remain a manual gate.
- **A32** (R60) — At the newest message, pull up and observe the circular arrow.
  It enters from below the viewport, slows as the pull grows and stops 10–15% of the viewport
  height above the bottom after finger travel of about 40% of the viewport height. Pulling
  farther does not raise it.
  Reverse below the threshold and past the starting point: the arrow unwinds, the thread stays
  still and release does not reload. A fresh downward gesture scrolls normally. Release an
  armed pull to reload once. Check the indicator in every phone appearance and verify reduced
  motion disables continuous spin.
  *Verify:* focused touch tests and native-touch phone browser checks; paired iPhone and Android
  gesture behavior remains a manual gate.

- **A33** (R61–R62) — Open phone New agent from a project with multiple backends,
  models, and efforts, with configured defaults away from the first entries. With Advanced closed,
  see the defaults and cycle Backend, Model, and Effort through wraparound. See model and effort reset on
  backend change and effort reset on model change. Exercise a model without an effort choice,
  a single choice, and a model with efforts and no configured default. Toggle Fast mode on and off
  in the main section, verify it starts off, survives effort cycling, resets on model and backend
  changes, and is absent for unsupported models. Verify correct submission for default and
  overridden runtimes including Fast mode on, a refused launch that retains selections,
  and fresh defaults on reopening. Refresh the catalog after choosing a model, effort and Fast
  mode, then remove each. See the choice marked unavailable with submit blocked. After
  correcting it, the launch sends the corrected runtime. Verify the controls also appear in annotation New agent and
  can be used without firing the launch action. *Verify:* focused phone component tests and a
  rendered phone-width browser journey at 360, 390, and 430px, including keyboard activation,
  focus, and long configured labels.

- **A34** (R36, R48) — Open Stop from the phone agent screen and project row actions.
  Cancel leaves the agent running. Confirm Stop and verify the agent stays visible and resumable.
  Confirm Stop and archive on a running agent and verify it leaves the project list and remains
  restorable on the desktop. Check offline and pending controls and a refused archive that keeps
  its error visible for retry, the reconnect reason inside the open confirmation, progress on
  the chosen choice only, and a late archive reply after Back leaving the phone on Home. *Verify:* focused phone tests and a rendered phone-width journey.

- **A36** (R64) — On a phone-width agent screen, a running chat agent with a known 5-hour
  value shows the hairline between model and effort, divided into quarters and filled to the
  remaining share, with the reset countdown after it and no percentage. With the 5-hour value
  unknown and the Weekly one known, it shows the Weekly share, and its accessible name says
  Weekly. The colour changes to amber and red at the low and nearly-empty thresholds in every
  appearance, and an empty line stays visibly red. A failed or timed-out read, or a passed reset of
  the shown window, marks the retained value not current until the next successful read, and a
  passed reset removes the countdown. Without an effort button the line fills the row. It is
  absent when neither window is known or there is no subscription view.
  *Verify:* `AgentScreen` tests and a rendered check at 360 px across all four appearances.

- **A35 (implemented 2026-12-02; paired-device check owed)** (R63) — On a paired phone, open an agent with a pending multi-field
  question from Needs you. Answer each field type at 360 px with the keyboard open, submit, and
  verify that the desktop card resolves with the same answers. Skip a second question. Try to
  answer a third question after the desktop has answered it, and verify that the phone shows it
  as resolved without sending anything. *Verify:* focused phone tests and a rendered phone-width
  journey, including a paired-device check.

- **A37** (R65) — From a paired phone chat, open a linked PNG and activate an inline PNG in the
  project's shared folder when the file is untracked. The same link works from another chat in
  the project. Verify a read-only preview, unchanged tracking, and refusal for another project's
  resource, traversal, symlinks and requests without a valid pairing. Existing tracked-file
  preview and the desktop project resource browser continue to work.
- **A38** (R66) — Open a phone project screen while Claude and Codex agents run, one of them in
  another project. Both backends appear at the heading's top right as concentric four-segment
  rings, 5-hour outside and Weekly inside, with the nearer reset's countdown beneath. A
  Weekly-only backend shows only the inner ring; stopped-only and unknown backends are absent.
  *Verify:* `ProjectScreen` tests and a rendered check at 360 px.

## 6. Deviations & open decisions

- R55 shipped 2026-10-17 (annotation parity within existing phone surfaces). A27 stays planned
  until FS-13.A19–A21's paired-device selection/keyboard gates pass; component, remote-chain and
  stubbed phone-browser checks pass.

- R51–R53 and A25 shipped 2026-10-14 (phone connection recovery). A23–A24's
  component and phone-width browser parts pass (reading row, text, attachment, route, replacement
  form, outage status and backoff); they and A22 stay planned until a paired iPhone Home Screen
  app and Android browser complete the background-return journey. The stalled-stream suspension
  cause remains inferred, not reproduced on a device.

- R45–R46/A17–A18 are confirmed, including project-only bulk actions and mobile picker
  without drag and the narrow paired-phone route extension.
  Shipped 2026-10-10; the previous group exclusions are superseded by these controls.

- R33–R35 and R40 restructured the phone behavior on 2026-10-02: R11's Moving and Since you
  last looked sections, R14's task controls, R15's New work screen, R30, and the task halves of
  R18 and A3/A4/A9 were retired or narrowed in the same change.

- R39 for an open project screen relies on the live agent stream: archiving a project with no
  agents emits no stream event, so that screen shows the archived state on its next refresh or
  reconnect rather than immediately.
- The phone's pairing credential lives in the installed app's browser storage (R9); a Face ID or
  fingerprint app lock is not part of this version.
- Tailscale is required on both devices; Chuck runs no relay of its own.
- The installed app's icon is SVG only. Android uses it; iPhone Home Screen falls back to a page
  snapshot until a PNG touch icon is added.
- A1, A5, A6, and A8 keep their manual gates owed: no real tailnet, Android phone, iPhone, or
  `pmset -g assertions` check has run. Their automated halves pass.
- A9's server and UI halves pass; its fakeACP browser pass at phone size ran 2026-09-29, leaving
  only the replacement fast-mode picker unexercised.

## 7. Traceability

- A2: `internal/server/remote_routes_test.go`, `remote_pairing_test.go` (guard, node-bound cookie,
  allowlist inventory, single-use claim under `-race`, revoke closing the stream).
- A3/A4: `ui/src/remote/*.test.tsx`, `internal/server/remote_home_test.go`; 2026-09-28 fakeACP
  browser pass at 390×844 through the dev-only fake tailnet (pair, Home, approve, send, stop,
  revoke) with no horizontal overflow; that pass predates R33's Home.
- A5 (automated half): `internal/server/remote_push_test.go`, `internal/remote/push_test.go`.
- A6 (automated half): `internal/server/keepawake_test.go`, `internal/remote/keepawake_test.go`.
- A7: `ui/src/remote/PhoneApp.test.tsx`, `AgentScreen.test.tsx` (unreachable, stale, disabled,
  first decision wins).
- R13: `ui/src/remote/AgentScreen.test.tsx` verifies contiguous, duplicate-free history after
  two successive live gaps, including retry after a failed bridge read, and separately checks
  the visible return to the latest window when the recovery bound is exhausted. It also verifies
  View more to the conversation's start past any fixed count or size, and a reply that grows at the
  live window's edge. `ui/src/remote/historyTraces.test.tsx` checks that a refresh during bridge
  recovery and a delayed first anchored read keep disconnected tails hidden. The traces check
  reading position and the single older or bridge read while the windows are pending and through
  settlement.
  `internal/server/transcript_window_test.go`
  (`TestRemoteTranscriptPagesHoldWholeMessages`) verifies whole-message pages over the paired route.
- Settings: `ui/src/features/settings/RemoteEditor.test.tsx`.
- A9 (automated half): `AgentScreen.test.tsx` (diff annotation);
  `internal/server/remote_routes_test.go` (`TestRemoteReplaceValidatesChosenRuntime`,
  `TestRemoteRuntimeOptionsAreSecretFree`), `annotations_test.go`
  (`TestRemoteAnnotationUsesSharedDelivery`). The phone orchestrator-replacement form has no
  focused UI test yet.
- A10 (automated half): `ProjectScreen.test.tsx` (launch defaults, non-default runtime launch,
  refused launch keeps values, Start pipeline in the project, refused start keeps the goal),
  `PhoneApp.test.tsx` (Home); `remote_routes_test.go` (`TestRemoteAllowlistAndFieldFilter`,
  `TestRemotePipelineStartUsesMacDefaults`).
- A11 (automated half): `AgentScreen.test.tsx` (rename, refused rename keeps the draft and shows
  the reason, fast/effort, clone at idle and its unavailable reason, archive confirmation, desktop
  archival, switch runtime with the chosen model's effort and live-runtime sync),
  `ProjectScreen.test.tsx` (desktop project archival); `RunScreen.test.tsx` (continue, retry, stop,
  refused continue keeps input, offline disables controls).
- A12 (automated half): `AgentScreen.test.tsx` (Commands list, Open file content, Open diff shows
  the requested diff); `remote_routes_test.go` (`TestRemoteTrackedFileRead`,
  `TestRemoteRouteInventoryIsClassified`).
- A13 (automated half): `remote_routes_test.go` (`TestRemoteDeniesEveryTaskRoute`),
  `remote_home_test.go`; `PhoneApp.test.tsx` (`/task/<id>` opens Home).
- A31/A32 (automated half): `ui/src/remote/pullUpRefresh.test.tsx`;
  `ui/scripts/phone-render.mjs --refresh-check` uses native Chromium touch input to check freezing,
  reversal, cancellation, resumed scrolling, reload and four-appearance/reduced-motion feedback
  against the real UI with stubbed APIs.
- A33: `ui/src/remote/NewAgentForm.test.tsx`, `ui/src/remote/ProjectScreen.test.tsx`;
  `ui/scripts/phone-launch-runtime-journey.mjs` drives both launch entry points at 360/390/430px in
  four appearances against the real UI with stubbed APIs.
