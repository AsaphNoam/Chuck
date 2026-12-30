# FS-02 — Dashboard (card grid home view)

**Status:** Current
**Code:** `ui/src/components/grid/`, `ui/src/store/`, `ui/src/components/shell/NotificationCenter.tsx`, `ui/src/features/settings/NotificationsEditor.tsx`, `ui/src/api/sse.ts` · `internal/bus/`, `internal/state/`, `internal/server/handlers.go` (layout, reconcile) · **Journeys:** J5 (grid & layout), J11 (failure & recovery), J12 (restart durability)
**Absorbed:** [`agent-dashboard-prd.md`](../../archive/agent-dashboard-prd.md) F1/F2/F11 and the [phase archive manifest](../../archive/phases/README.md)

## 1. Purpose

The dashboard is the home view: one live card per agent (running or stopped), laid out in a
reorderable, density-adjustable grid with collapsible task-group sections. It is the primary
supervision surface — every agent's identity and live state at a glance — and the launch point for
per-agent lifecycle actions (FS-01) and the chat panel (FS-03). It also owns the notification
surface: in-app toasts and desktop Web Notifications on significant state transitions.

The dashboard is a pure view over server state delivered by the SSE bus; it holds no authoritative
state of its own beyond persisted layout preferences (`layout.json`).

## 2. Behavior — card grid

**R1.** The home route (`/`) renders one card per agent present in the store. Cards are seeded from
the SSE hydration burst on connect and kept live thereafter; no manual refresh is required.

**R2.** Each card displays: agent **name**; **role · project** subtitle; a **backend · model** pill;
a color-coded **state badge**; a **context-usage** meter; and a single-line **output preview**.

**R3.** The state badge maps the agent's `state` to a fixed vocabulary and palette: `busy` (amber,
animated pulsing dot), `idle` (slate), `waiting_input` (blue, "Waiting"), `done` (green), `error`
(red), and `unknown` (gray — no status row reported yet). `waiting_input` and `error` are the
actionable states and additionally draw a highlighted card treatment.

**R4 — retired 2026-07-26:** The context-usage meter rendered missing or zero values as an empty bar
with no label. This made an ordinary zero-value meter resemble an unloaded placeholder; superseded
by R26.

**R5.** The output-preview line is `status.detail` when present; otherwise the latest `assistant_text`
delta observed for that agent (client-tracked fallback); if both are empty the line is omitted. The
preview is truncated to a single line.

**R6.** A card whose agent is not running (`running === false`) is visually dimmed and shows a
`stopped` marker. A stopped agent remains a card until its identity is removed (a removal tombstone,
R21) — stopping is not removal.

**R7.** A card for a `terminal`-interface agent shows a `terminal` pill (with the driver name when
present). A card with pending inbound mail shows an unread badge (`Mail <n>`); a card that recently
sent a message shows a transient `Sent` pulse. (Unread/mail semantics are owned by FS-06.)

**R8.** Clicking a card body navigates to that agent's chat panel (`/agent/:id`, FS-03).
Right-clicking a card opens its context menu at the cursor (R15).

## 3. States & transitions

**R9.** Card state is driven entirely by `state_update` SSE events carrying the effective
`AgentState` (identity ⊕ running ⊕ status). A card reflects an underlying state change within ~1s of
the server applying it. Each `state_update` carries the full `AgentState`, so a dropped frame is
self-correcting on the next update.

**R10.** On a new or reconnected SSE stream the client replaces its agent set with the server's
hydration burst (a `state_update` per current agent, terminated by a `__hydrated__` marker). Any
agent in the store but absent from the completed burst is dropped — no stale cards survive a
reconnect. Because the burst is rebuilt from `state.db`, a still-running agent reappears after a
server restart.

**R11.** The five live states form no fixed client-side transition graph — the card renders whatever
`state` the server reports. A process that disappears (its PID is no longer alive) is reconciled to
`done` with detail "process exited", not `error` (see Deviations).

## 4. Behavior — layout, groups, context menu, empty state, notifications

### Layout & density

**R12.** Cards are drag-reorderable within the grid. A drag commits a new display `order`; the order
is persisted to `layout.json`.

**R13.** Grid density is adjustable: cards-per-row (`perRow`, 1–8) and inter-card `gap` (0–48px).
Density is persisted to `layout.json`.

**R14.** `order` + `density` + per-group collapse state load once at boot via `GET /api/layout`
(defaults returned if the file is missing — never a 404) and save on change via `PUT /api/layout`,
debounced ~400ms. `PUT` validates `perRow` (1–8) and `gap` (0–48) and writes atomically. Reload and
server restart both preserve the persisted layout.

### Context-menu actions (route to FS-01 lifecycle verbs)

**R15.** The card context menu offers: **Open chat** (navigate to `/agent/:id`), **Rename**, **Stop**
(disabled unless running), **Switch runtime**, **Clone**, **Move to group**, and — for terminal
agents — **Reveal terminal**. Click-outside or Escape closes it; it renders in a portal so card
overflow cannot clip it.

**R16.** Each mutating menu action maps to an FS-01 verb (or FS-04 identity edit):
- Rename → `POST /api/sessions/{id}/rename` (FS-01).
- Stop → `POST /api/sessions/{id}/stop` after a confirm (FS-01).
- Switch runtime → `POST /api/sessions/{id}/switch-runtime {interface?, backend?, model?}` (FS-01).
- Clone → `POST /api/sessions/{id}/clone`, a native conversation fork (FS-01.R36); it launches
  immediately with no confirmation and is disabled with the server's reason when unavailable.
- Move to group → identity update of the `group` field via `POST /api/sessions/{id}/identity`.

**R17.** A failed menu action surfaces an error toast carrying the server message; it does not fail
silently.

**R37.** Dashboard confirmations and inputs use core application dialogs rather than
browser `prompt`/`confirm` (FS-12.R26). **Stop** (R16) and project **Stop group**/**Archive group** open consequence-aware
confirmation dialogs that state the effect and default focus to Cancel. **Move to group** (R16)
opens a combobox that suggests the current group labels, where a blank value clears the group. A
configured active project card's **Rename**, **Change color**, and **Archive** (R34) open,
respectively, a name form validated as the project title, the R,G,B color control (FS-04.R5)
(superseded by the inline preset picker in R39), and a
consequence-aware confirmation. Cancel performs no action; each confirmed action issues the same
request as today.

### Task groups

**R18.** Agents carrying a non-empty `group` label are rendered under a collapsible group section;
agents with no group fall under a trailing "Ungrouped" section (which sorts last). A group header
shows the group label, member count, and a per-state count summary. This summary, R30's project
summary and the phone's project summaries share one rule: readable state words (`waiting`, not
`waiting_input`) with attention first, and a stopped agent counted as `stopped` rather than
under its last state. Counts on desktop and phone use a singular noun for one (`1 agent`).
A label too long for the grid width wraps, or is clipped when it cannot break (one grapheme
cluster at TS-03.R56's limit); it never widens the page or pushes header controls out of view.

**R19.** A group section's collapsed/expanded state is toggled from its header and is persisted per
group in `layout.json` (`groups.<name>.collapsed`).

**R20.** Named and Ungrouped group headers offer project-scoped **Stop group** and
**Archive group** under R75–R76. A lifecycle transition already in progress for any member rejects
the whole operation before it changes a member.

### Empty state & removal

**R21.** When no agents are present, the grid renders a dedicated empty state with a "New agent"
trigger (FS-04 launch). A removal tombstone (`state_update` with `removed: true`) deletes the card;
the New-Agent modal stays mounted across the 0→1 transition so an in-flight launch is not unmounted.

### Notifications

**R22.** The server emits `notification` SSE events for significant transitions: `done` and
`waiting_input` fire only when an agent's `state` actually changes into that state;
`done` requires a live, unarchived agent. Stopping or archiving an agent does not announce a completed turn.
`permission_required` fires when a permission request is raised for a person; a request that
`skip_permissions` auto-approves raises none. (`budget_exceeded` rides the same
pipeline; its semantics belong to FS-06.) Each payload carries `notification_type`, `agent_id`,
`agent_name`, `address` (`role@project`), `title`, and `body`.

**R23.** A received notification is shown in-app as a toast (newest-first stack, capped at 4, each
auto-dismissing after ~6s and dismissable on click). When the browser tab is hidden **and** desktop
notifications are enabled **and** the browser has granted `Notification` permission, a desktop Web
Notification is raised instead of the toast (deduped per agent via the notification `tag`). A
permission request shows one toast: its `permission_required` toast replaces, and suppresses, the
same agent's `waiting_input` toast. An agent's `waiting_input` and `permission_required` toasts
leave as soon as a `state_update` shows it no longer waiting.
The stack leaves the composer actions reachable. Long titles wrap inside their cards.

**R24.** Notifications are mutable per type (`done`, `waiting_input`, `permission_required`,
`budget_exceeded`) via Settings; a muted type is dropped client-side before any toast or desktop
notification. Desktop notifications can be disabled wholesale, and desktop permission is requested
from the Notifications settings editor.

**R64** — **Every agent notification opens that agent's conversation.** Clicking an
agent notification toast of any type (`permission_required`, `waiting_input`, `done`,
`budget_exceeded`) opens the full conversation (`/agent/<agent_id>`) and dismisses the toast; a
separate close control dismisses it without navigating. Clicking a desktop Web Notification brings
the Chuck tab forward, opens the same conversation, and closes the notification. Nothing is
approved, denied, or replied to from a notification. A stale target opens current truth: an
already-answered permission shows its conversation as it now stands, and a vanished agent shows the
existing **Agent not found** view. Error toasts that name no agent stay non-navigating. Mutes,
per-agent desktop dedupe, the four-toast cap, and per-toast auto-dismiss (R23/R24) are unchanged,
and phone push taps keep FS-20.R21. A desktop notification whose Chuck tab was closed has no
page to open and does nothing.

**R27.** A stopped agent's card context menu additionally offers **Resume**. It is absent from a
running agent's menu, because a resume while a running row exists is rejected (FS-01.R25). The
Dashboard Resume action reuses the session's frozen configuration and history as specified by
FS-01.R10.

**R28.** The Dashboard **Resume** action calls `POST /api/sessions/{id}/resume`. A rejected request
shows the server's message in an error toast and leaves the card available for another attempt.
The agent page's Resume uses the same toast and also keeps "Resume failed: <message>" under its
header until the next attempt or until the agent runs.

**R25.** A card's project subtitle displays the current configured project title, not its durable
project id. If the corresponding project definition is unavailable (for example, it was force-deleted
after the agent launched), the subtitle omits the project rather than showing its id (R69); the agent
name identifies the card.

**R26.** The context-usage meter renders `context_pct` (0..1) as a proportional bar with a rounded,
visible percentage label, color-ramped green (`< 0.6`) → amber (`0.6–0.85`) → red (`> 0.85`). Zero
and absent values normalize to and visibly label `0% context used`; the track alone is never the only
indication of its meaning.
The meter tracks the live value during a turn, not only at turn end: each context-usage report the
runtime receives mid-turn republishes the agent, so a long turn shows the percentage moving rather
than the figure it started with (TS-04.R25).

**R29.** The home route (`/`) replaces the agent-card grid in R1 with a live project-card
grid. It contains every configured project, including projects with no agents, plus one unavailable
project card for each durable project id still referenced by at least one non-archived agent after
its configuration was force-deleted. This preserves access to stopped agent cards rather than hiding
them when their configuration disappears. The unavailable card disappears when its last
non-archived agent is archived; those archived agents remain reachable under the missing-project
group in Archive. Archived projects (FS-04.R35) are excluded from this active grid.

**R30.** A project card displays the configured project title and color, or its durable id
when configuration is unavailable; it also displays its dashboard-visible agent count and live
per-state summary. Individually archived agents and agents under an archived project (FS-05.R32) are
not counted. It updates from the same project catalog query and `state_update` stream that drive the
existing dashboard, with no manual refresh.

**R31.** Selecting a project card navigates to `/project/:project-id`. That route renders
the dashboard card grid for precisely the non-archived agents whose immutable `project` id matches
the route and whose project is active or whose project configuration is unavailable;
grouping, state, context, previews, context-menu lifecycle actions, and live updates retain their
existing FS-02 behavior. An agent card on this scoped route displays its role but not its project,
because the route heading identifies the common project.

**R32.** The scoped-dashboard header identifies the selected project using its current
title (with durable-id fallback) and includes a route back to the project-card home. An unknown
project route shows an unavailable-project state with the same return path, rather than an empty grid
that implies a valid project with no agents. A known archived-project route instead shows an
archived-project state with the same return path and a route to that project in Archive; a bookmark,
Back navigation, or stale tab never renders an empty scoped grid for an archived project.

**R33.** The Archive workspace is project-based. It lists a project for every archived
agent it contains and every archived project, then nests that project's archived agents beneath it
with access to their retained transcripts and tracking data. Each project row displays its archived-
agent count and whether the project itself remains active on the main dashboard. Thus a project with
both active and archived agents appears in both collections. Project archival neither deletes project
configuration nor any agent history.

**R34.** Right-clicking a configured active project card offers **Rename**, **Change
color**, and **Archive** (menu presentation and the color control refined by R38–R39).
Rename and Change color use the existing project configuration fields and
update the card immediately. Archive presents a warning confirmation stating that every running agent
will be stopped and every agent in the project will be archived; on confirmation it performs exactly
that and moves the project to the Archive workspace. A failed action surfaces an error toast and
leaves the project card unchanged. An unavailable-project card has no project-configuration actions;
its visible agent cards retain the Archive action in R35.

**R35.** Every dashboard-visible agent card offers **Archive** in its context menu.
Archive requires no confirmation: it stops a running agent, waits for that stop to complete, then
archives the agent; a stopped agent is archived immediately. The action removes only that agent from
the active project dashboard and nests it under its project in the Archive workspace; it does not
archive the project or other agents. A project remains visible on both the active dashboard and
Archive while it has agents in both collections.

**R36.** Project dashboards introduce no project-specific layout persistence. The
existing shared agent-card layout preferences continue to order, group, and size any scoped agent
grid; project cards use their normal responsive presentation and have no persisted reorder state.

**R38.** The project card context menu (R34) renders as a cursor-positioned portal at the
pointer, reusing the same `context-menu` presentation hook, click-outside/Escape dismissal, and
overflow-proof portaling as the agent card menu (R15), rather than expanding inline within the card
body. Its offered actions and their targets are otherwise unchanged from R34.

**R39.** Within that menu, **Change color** is presented as an inline row of the six
preset accent swatches defined in FS-04.R39; selecting one applies immediately through the existing
project update and recolors the card, and the card's current color is indicated when it equals a
preset. No color dialog opens. This supersedes the Change-color dialog clause of R37; **Rename** and
**Archive** continue to open their dialogs (R37).

**R40.** A project's accent color (FS-04.R5) visibly tints every card belonging to that
project — each agent card on a scoped grid and the project card on the home grid — as a soft full-card
background wash and a tinted card border, so an otherwise empty card still reads as that project's
hue. This is in addition to the existing inset left-edge accent, which is retained. The top state bar
keeps showing the agent's live state color (R8/state), not the project color. The wash and border are
bounded so body text keeps its contrast under Core and every built-in skin, and the treatment derives
from the single project-accent value without any per-card presentational literal (TS-08.R37).

### Project creation

**R41.** The projects home (`/`, R29) offers a **New project** action from a persistent
header button and from a cursor-positioned context menu opened by right-clicking the projects-home
background — any point in the projects view that is not a project card. Right-clicking a project card
continues to open that card's menu (R34/R38) and does not also open the background menu. The
background menu reuses the same `context-menu` portal presentation, click-outside/Escape dismissal,
and overflow-proof portaling as the card menus (R15/R38), and offers the single **New project** item.
This action exists only on the projects home, not on the scoped `/project/:id` route.

**R42.** Both entry points (R41) open one modal containing the project creation form reused
from the Settings project form (FS-04.R5/R7/R39): **Title**, **Color** (six-preset swatches),
**Working directory (cwd)**, **Additional directories**, and **Context prompt**, validated as
FS-04.R7 requires (title and cwd required). Submitting issues `POST /api/projects` with no id so the
server derives it (FS-04.R31). On success the modal closes and the new project's card appears in the
live project grid with no manual refresh (it derives from the same project catalog query as R30). On
a validation or API failure the modal stays open and surfaces the server's field/error message;
Cancel or Escape closes it with no change. A non-existent `cwd` is a non-blocking warning, not a
failure (FS-04.R7). The action creates a project only; it does not launch an agent or navigate away.

**R43.** On an active scoped project dashboard, each **New agent** action opens the
existing New Agent modal with that route's project fixed as the launch target. Show optional
Name and Group side by side first, then Runs with and Persona (FS-01.R65). Omit the project
row, Advanced and interface controls. Always launch in Chat with the route's project id.
The unscoped New Agent
modal and prefilled launches outside a scoped dashboard retain their existing project selection
behavior.

**R65** — An active scoped project dashboard offers a **Think Tank** creation action
beside **New agent**, opening the separate room workspace defined by FS-21.R27. Participants remain
normal agents/cards in their own projects; a room is not inserted as a synthetic provider-agent
card. Archived projects offer no Think Tank creation action. Existing agent creation, grouping and
card navigation behavior remain unchanged.

**R66** — Every multi-line text field in Chuck (chat and Think Tank composers, forms,
annotation trays) has no manual resize handle. It starts at its current minimum height and grows and
shrinks with its content so every line is visible without inner scrolling. The agent chat and Think
Tank composers stop growing at about 40% of the window height and scroll inside beyond that; every
other field grows without a cap.

**R67** — The chat composer's Send, Cancel and Attach files actions and the agent card's
Collapse and the grid's Collapse all actions are icon buttons (send arrow, stop square,
paperclip, chevron) with an accessible name and hover tooltip equal to the former text
(Attach files: operator request 2026-11-30). Steer and Withdraw queued remain text.
Keyboard submission and every action's behavior are unchanged.

**R68** — An expanded agent card on a scoped project dashboard places its state badge and
Collapse control at the top right of the header row beside the agent identity; the context meter
occupies its own full-width row below that header.

**R69** — Chuck labels models, backends/providers, projects, roles, pipeline templates and
pipeline runs by their readable name alone, without a parenthesised id or provider string (for
example `Claude Sonnet`, not `Claude Sonnet (sonnet)`). A parenthesised id is added only when two
entries in the same list share a readable name. Status suffixes such as `(archived)` become a small
**archived** tag beside the name. Selected values, stored data and the API stay keyed by id.
Beyond that duplicate-name case, no surface (desktop or phone, including headings, chips,
tooltips, toasts and errors) shows an internal agent, project, session, task, run, room,
template or proposal id: a missing name reads as a neutral phrase such as *Unnamed agent*,
*Unavailable project*, *Untitled pipeline* or *Untitled stage*, and an unloaded name is left blank
rather than filled with the id (operator decision 2026-11-11). Ids the person authors and edits as
such — settings slug fields, template stage and participant ids, model ids — and CLI commands
remain visible.

**R70** — The Tasks page's all-projects view and its project filter omit archived
projects. Their tasks are not changed. A Tasks route or saved focus naming an archived project
still shows that project's tasks.

**R71** — A scoped project's Think Tanks section follows its agent grid at the bottom of the
page and displays one wide room card per row, independently of agent column density. When the
project has rooms and no agent cards, the agent empty state uses content-sized height so the room
section follows it in view. Its heading
collapses and expands the cards; the choice is one browser preference shared by every project's
room section and Archive's (FS-05.R39), and the heading keeps the room count and any failed-read
message visible while collapsed. Room title/phase lead a quiet
goal preview, full wrapping roster, current speaker(s), per-member/collective remaining ceilings,
judge state and attention/completion reason under FS-21.R43–R44. The card has familiar Chuck
geometry with a restrained collective cue distinct from agent cards. Room and participant links
are separate accessible actions. Ordinary agent cards remain in their project/groups; FS-21.R51
narrowly extends R65 by assigning the title group to newly deployed room agents. A room card is
a navigation surface for canonical room history, with no provider identity or agent lifecycle.


**R60.** A project card whose project is active and repo-backed (its expanded `cwd`
resolves inside a Git working tree) offers **New worktree project** in its context menu (R34/R38).
The action opens FS-19.R1's creation form. On success the new project's card appears in the live
project grid without manual refresh, exactly like R42's create. A worktree project's card and its
scoped project header show the branch name so parallel streams stay distinguishable at a glance
(FS-19.R6). A project that is not repo-backed, or is archived, shows no such action. R88 supersedes
this requirement's former scoped-header entry point.

- **R44** — The dashboard shows how many tasks in view need attention, covering parked
  `dependency_failed` work and `interrupted` work whose agent went away without a result (FS-16.R8,
  R16), plus schedules that paused themselves because their target cannot run (FS-16.R57).
  The indicator opens the Tasks view (FS-16.R14); the card grid itself gains no task object, and the
  state badge vocabulary in R3 is unchanged, because an armed task has no agent and therefore no card.
  If the task query fails, the indicator says attention is unavailable rather than asserting a zero count.

- **R45** — Within each group section of an agent card grid, running agents are
  placed before agents that are not running, and the persisted manual order (R12) is preserved
  within the running block. Stopped agents are ordered by `last_message_at` descending (missing
  timestamps count as zero), then agent id, matching mobile message recency. `running` is the sole test, matching the dimmed stopped treatment
  in R6; the five live `state` values in R3 do not affect placement, so a `busy` and an `idle`
  running agent keep their relative manual order. Group sections keep the order R18 gives them, with
  Ungrouped last, and this rule reorders cards only inside a section. The split is applied when the
  grid renders, so a card moves across the boundary as soon as its agent starts or stops, with no
  reload. Nothing is persisted for it: `layout.json` continues to hold exactly the order, density,
  and per-group collapse state it holds today (R14), a drag still commits and persists the manual
  order it produced, and the same shared preferences continue to drive every scoped project grid
  (R36). Because the manual order is one flat list shared by every project view, a drag inside one
  running block is recorded in that shared list and does not become a per-project or per-status preference.
  During that drag, only cards in the same running/stopped block shift to show the possible drop;
  cards in the other block hold their positions. Dropping onto a card in the other block performs no
  reorder and does not save the layout, because manual drag order cannot override the running-first
  boundary. Stopped agents cannot be manually reordered within a group: such a drag shows no
  sorting preview, is marked refused, and saves no layout. Their saved manual positions remain
  available if they resume. The existing separate cross-group drag behavior is unchanged.

- **R53** — A drag that cannot be dropped says so while it is still in flight.
  While a dragged card is over a card in the other running/stopped block, or a stopped card is
  over another card in its own group, the grid marks the drag
  refused and the pointer states it, so the person learns the drop will not land before releasing
  it rather than only from an unexplained snap-back (R45). The mark clears when the pointer returns
  to the card's own block and when the drag ends or is cancelled. Nothing else about the drag
  changes: no card moves that would not otherwise move, no request is made, and no message
  interrupts the drag.

### Expanded chat panes

- **R46** — An agent card whose agent has the `chat` interface can be
  expanded in place into a chat pane. The host is the agent card grid on a project dashboard
  (`/project/:project`), which after the R29 project-first split is the only surface that renders
  agent cards; the projects home renders project cards and gains nothing here. Clicking a collapsed
  card toggles that expansion. This supersedes
  R8's clause that a card-body click navigates to `/agent/:id`; R8's right-click behavior, the
  context menu's **Open chat** (R15), and the route itself are unchanged. A card whose agent has the
  `terminal` interface does not expand and keeps R8's navigation, because the pane deliberately
  carries no terminal (FS-03.R39) and a terminal agent takes no composer input (FS-07).

- **R47** — An expanded pane occupies `min(2, perRow)` columns of the card
  grid (R13) at a fixed height, and its transcript scrolls inside the pane rather than growing the
  page, so streamed output in one pane never moves the reader's position in another. Collapsed cards
  continue to flow through the remaining grid tracks. A pane stays in its own group section (R18) and
  in its running/stopped block (R45), so expanding or collapsing a card never changes card order or
  grouping and never changes what its context menu offers. An expanded card is not draggable: its
  drag grip is withheld while expanded and returns on collapse, so reordering it means collapsing it
  first. It remains a member of its block's sortable set for the purpose of *other* cards' drags,
  though — a collapsed card dragged past a pane must see the pane's larger footprint, or every
  neighbour's in-drag preview is computed over a layout that is not on screen. That footprint is a
  pane taller than its neighbours once R55 narrows the span to one track (TS-08.R43); the reason to
  keep the expanded id in its sortable set is unchanged either way. Withholding the grip,
  not removing the card from the set, is what makes it undraggable. Collapsing returns the card to
  its ordinary size in the position R45 gives it.

- **R48** — At most four panes are expanded at once. Expanding a fifth
  collapses the least-recently-used expanded pane, without a prompt and without losing work: unsent
  composer text is already retained per agent by the browser (FS-03.R36) and is restored when that
  pane is expanded again. Three events, and only these, mark a pane as used: expanding it, focus
  entering anywhere inside it, and a pointer press inside it. The pointer press is required because
  the transcript's scroll region is not focusable, so an operator who spends minutes reading a pane
  without touching its composer would otherwise still be holding the least-recently-used pane and
  would lose the one they were reading. Panes are ordered least-recently-used first, and the first
  entry is the one a fifth expansion collapses.

- **R49** — The set of expanded panes is an ordered list of agent ids
  persisted in `layout.json` beside order, density, and per-group collapse, loaded by the same
  `GET /api/layout` and saved by the same debounced `PUT /api/layout` (R14). A reload or server
  restart restores the same panes. A layout file that records no expanded panes — including every
  file written before this feature — loads with every card collapsed. An id naming an agent that no
  longer exists or is archived expands nothing and is dropped from the next save. An id naming an
  agent outside the grid's current project is **retained**: it renders no pane and is written back
  unchanged. Pruning it instead would destroy one project's arrangement every time the operator
  opened another project, because R29 gives every agent grid a project scope and only one is ever
  mounted. Like order and density (R36), the list is one shared preference rather than a per-project
  one, so R48's limit of four is a limit on the whole list; a list that somehow exceeds it keeps its
  first four entries.

- **R50** — While focus is inside a card grid, `Ctrl+Alt+ArrowDown` moves
  focus to the next expanded pane's composer and `Ctrl+Alt+ArrowUp` to the previous one, wrapping at
  each end and scrolling the target pane into view. If the pane is taller than the viewport, the
  target agent's name remains visible next to its composer. Order follows the panes as displayed. With fewer
  than two panes expanded, both do nothing. Neither binding reaches the composer's own keys (FS-03.R6)
  or its `@`/`#` picker keys (FS-03.R31), so typing and completion are unaffected.

- **R51** — A pane is opened only by a person. No notification, state
  change, permission request, or `waiting_input` transition expands a card by itself, so the grid
  never reflows while it is being read; R3's badge and salience treatment remain the attention
  signal. That clause alone is superseded by R61, which opens a pane on one named
  transition; every other kind of event still opens nothing, and R3's badge remains the signal for
  all of them. A pane whose agent is removed (R21) closes with its card. A pane whose agent stops
  stays open and keeps showing the durable transcript, matching R6's rule that stopping is not
  removal.


- **R52** — Expanding a card moves its activation target. While a card is
  collapsed, its whole body toggles expansion (R46) and its whole body opens the card context menu
  (R8). While it is expanded, both targets narrow to the card's header region — the row carrying the
  name, state, and collapse control. The pane's content region activates neither: a click on Send,
  Cancel, Approve, Deny, a transcript disclosure, an autocomplete entry, the pane's name link, or a
  text selection does not collapse the pane, and a right-click inside the transcript reaches the
  annotation flow (FS-13) rather than the card menu. The boundary is the region, not a list of
  exempted controls, so a control added to the pane later inherits it and cannot silently reintroduce
  the collapse-on-Send defect.

- **R54** — The persistent application shell offers a compact project-navigation link
  for each configured, non-archived project that has at least one non-archived agent whose
  `running` value is true. Membership updates from the existing project catalog and hydrated
  `state_update` projection without a manual refresh. Selecting a link opens the existing
  `/project/:project-id` dashboard. A project remains represented and selected while the person is
  viewing that project dashboard or an `/agent/:id` route belonging to it, even after its last
  running agent stops; it leaves the shell after the person navigates elsewhere. A deleted or
  otherwise unavailable project configuration receives no shell link, even when a running agent
  still references its id; it remains reachable through the unavailable-project card required by
  R29–R32. Eligible projects are ordered alphabetically by displayed title, with durable project id
  as the deterministic tie-breaker. At most five project links are directly visible. When the
  current project would fall outside the first five, it replaces the fifth visible project; both
  the resulting visible set and the remaining overflow set retain alphabetical order. FS-12.R39
  presents every remaining project under `+n`.

- **R61** — A chat agent that newly enters `waiting_input` opens
  its own pane on the grid the person is looking at, so a conversation that has stopped for an
  approval is in front of them instead of behind a badge. This reverses R51's blanket rule for this
  one transition and nothing else: a notification, a `done` or `error` transition, a mail arrival,
  a pipeline event, and every other state change still open no pane. `waiting_input` is the state a
  permission request sets, and it is also what a hook-driven prompt sets, so both open the pane;
  R3's badge, the highlighted card treatment, and the `permission_required` notification are
  unchanged and remain the signal wherever no pane opens. The notification mute list does not gate
  this: muting a toast silences the toast, it does not decide what the dashboard shows.

  Only a **newly observed** transition opens a pane. An agent already waiting when the grid loads,
  reloads, reconnects, or re-hydrates opens nothing, and an agent seen for the first time already in
  `waiting_input` opens nothing, because otherwise every reload and every dropped connection would
  reopen panes the person had deliberately collapsed. Transitions received before the initial
  layout read settles also seed the observed state without opening panes, since saved
  collapsed-group preferences are not yet known. Those
  transitions are not replayed when the layout arrives. A failed layout read settles this gate
  using the existing visible preferences and reports its error.
  A pane opens only while a card grid is on screen to observe the transition. Arriving at
  or returning to a dashboard where an agent is already waiting shows R3's badge and highlighted
  card, not an opened pane. Collapsing an auto-opened pane while its agent
  is still waiting keeps it collapsed; the next new transition into `waiting_input` opens it again.
  The pane stays open after the request is answered — nothing closes a pane automatically — so
  **Collapse all** (R57) is how a person clears an accumulation.

  The opened card must be one the grid is rendering: a terminal-interface agent never expands
  (R46), an agent outside this grid's project never expands, and an agent inside a collapsed group
  section (R18) does not expand and does not expand its section, because a pane nobody can see would
  spend one of R48's four slots and evict a visible one. Otherwise the expansion is an ordinary one
  in every respect: it counts as a use for R48's recency order, and when four panes are already open
  it evicts the least-recently-used pane exactly as a fifth manual expansion does, without a prompt
  and without losing that pane's unsent composer text. Several agents entering `waiting_input`
  together each open in the order observed, so more than four at once leaves the last four open. The
  result joins the same persisted expanded list as any other expansion (R49). The reflow R51 was
  written to prevent is accepted here and is bounded by R55: an opening pane moves only the rows
  below it, never a card's column or row index.

### Pane stability, collapse, and card legibility

- **R55** — An expanded pane occupies exactly one column track of the
  card grid, superseding R47's `min(2, perRow)` span; every other clause of R47 stands. Expanding or
  collapsing a card therefore changes no card's column or row index and moves no card sideways: the
  card grows taller in the cell it already occupies, its collapsed neighbours in the same grid row
  keep their positions and their own heights, and only the rows below that row move. The card the
  person clicked stays under the pointer, so the same click collapses it again. This removes the
  wrap-and-gap the two-track span produced, in which a pane that did not fit a row's remaining
  tracks jumped to the next row and left a hole behind it. The pane's fixed height, its internally
  scrolling transcript, and the rule that streamed output never moves the grid or the page are
  unchanged.

- **R56** — An expanded card carries a visible, labelled collapse
  control in its header region. It states that it collapses the pane, is reachable and operable from
  the keyboard, and gives hover and focus feedback, so collapsing no longer depends on finding
  unoccupied pixels between the name link and the state badge. R52's rule that the whole header
  region collapses the pane is unchanged and remains the larger secondary target; the header's name
  link keeps navigating to `/agent/:id` rather than collapsing. Collapsing through the control and
  collapsing through the header region have exactly the same effect, including the retention of
  unsent composer text (R48).

- **R57** — The card grid's toolbar offers **Collapse all**, which
  collapses every pane expanded on that grid in one action. It is present only while at least one
  pane on the grid is expanded, so the toolbar never shows a control that would do nothing. It
  spans every group section of the grid rather than one section, matching R48's whole-grid cap and
  R50's whole-grid cycling. It collapses panes and nothing else: group-section collapse (R18), card
  order, density, grouping, and each agent's retained unsent composer text (R48) are untouched, and
  a re-expanded pane restores its draft as it does after any other collapse. Because the expanded
  list is one shared preference (R49), **Collapse all** removes only the ids the current grid is
  showing; an id retained for an agent outside this grid's project stays in the list and is written
  back unchanged, for the same reason R49 retains it. The result persists through the same debounced
  layout save as any other collapse, and a save that fails reports the failure exactly as R49's save
  path already does, leaving the panes collapsed on screen.

- **R58** — An agent's name on a card is legible rather than clipped
  to one line. On both a collapsed and an expanded card the name renders at a smaller type size than
  the shipped card title and wraps onto as many as three lines instead of ending in an ellipsis, so
  the long generated names agents actually carry are readable without opening anything. A name too
  long for three lines is still clipped there, and a single unbroken token wider than the card is
  broken rather than allowed to overlap the state badge, the drag grip, or the card's edge. A
  wrapped name makes its own card taller and changes nothing else: card minimum height, column
  count, gap, and the density control (R13) keep their shipped values and behavior, and no other
  card's geometry changes because one name is long. R2's list of what a card displays is otherwise
  unchanged.

- **R59** — The context-usage meter leaves the collapsed card and
  appears on the expanded card instead, narrowing R2's card-content list and R26 to that placement.
  A collapsed card shows no context usage. An expanded card states the same live value as a compact
  figure in its header region, keeping R26's rounded percentage, its live mid-turn tracking, and its
  rule that zero and absent values are visibly labelled rather than left as an unexplained empty
  track; the proportional bar itself is not required at that size. The agent screen's own context
  meter (FS-12.R12) is unchanged, and no context data is fetched or retained differently.

- **R62** — A context-usage report that includes both the current token count and the
  context-window size exposes those two exact non-negative integers with the live agent state and
  retains them as the agent's last-known context reading alongside `context_pct`. The expanded-card
  context figure renders the reading as, for example,
  **12,345 / 200,000 tokens · 6% context used**, using digit grouping without abbreviating either
  number. A zero count is shown as zero; when either raw number is unavailable, the figure keeps the
  existing percentage-only label and does not invent `0 / 0` or infer integers from the rounded
  percentage. Raw counts update and survive reload, server restart, stop, and resume on the same
  last-known basis as the percentage. Collapsed cards remain without context usage under R59, and
  project-summary cards gain no per-agent or aggregate context figure. FS-12.R67 now displays
  the pair in whole thousands (**12K / 200K tokens**); FS-12.R65 restores context to collapsed
  cards.

- **R63** — An expanded agent card on a scoped project dashboard shows the same compact
  runtime identity already present on its collapsed form: backend, model, and resolved reasoning
  effort in that order, omitting only an empty effort. The identity is quiet technical metadata
  associated with the agent name rather than a new control; long values remain readable without
  displacing the state badge, context figure, or Collapse action. This adds no runtime picker to the
  card and changes no launch, switch, expansion, or project-summary behavior.

**R72.** Move to group lists available group names when opened. Typing filters
the list; a new non-empty name offers an explicit **Create group “<name>”** choice. Selecting
an existing name reuses it; confirming a new name assigns the agent to it. Blank clears the
assignment; Cancel changes nothing. Typing alone never creates or assigns a group. This extends R37.
Suggestions retain the existing all-project scope and unique trimmed labels. The internal
Ungrouped key is not a usable name. Groups remain agent identity labels stored on the Mac;
there is no independently retained empty group. Confirmed membership changes are visible on
desktop and phone through shared live state, regardless of which device made the change.
Filtering matches substrings without case sensitivity, while stored names remain case-sensitive;
trimmed exact matches reuse the existing label. Phone section collapse is local presentation state,
not a membership change. Existing room-deployment and annotation-assignment creation flows retain
their own grouping behavior; this change adds the editable picker to ordinary New agent.

**R73.** New agent offers an optional Group field with R72's selection, filtering
and new-name choice. Blank launches an ungrouped agent; success places the agent in its chosen
group immediately. A refused launch retains the group and other entered values for retry.

**R74.** Dragging a collapsed agent card into a different group section moves
its membership to that group, including from Ungrouped. Dropping into Ungrouped clears it.
Both a section's header and its agent area accept a drop, including collapsed sections. A
different group's running/stopped boundary never prevents a membership move; after success
the agent follows R45's running-first placement in the destination. Same-group reorder keeps
R45/R53. A valid destination is visibly highlighted; Escape or an outside drop does nothing.
Failure shows the server reason and leaves membership and persisted order unchanged. This
supersedes only R45's statement that separate cross-group drag behavior is unchanged.

**R75.** Named and Ungrouped group headers offer **Stop group** and **Archive group** on
desktop and phone. Stop group replaces the user-facing Release group label, stopping running
members while retaining the group, stopped agents and conversations. Archive group stops running
members and archives every non-archived member under FS-05.R32/R34's preservation and individual
restoration rules; it does not archive the project or delete conversations. Both actions first
show the group label, project, total non-archived member count and running count in a confirmation
with Cancel focused. Stop is unavailable when no member is running; Archive includes stopped members.
Ungrouped actions target members with no group, using the label Ungrouped in confirmations and
results. When a named group is called Ungrouped (case-insensitively), the no-group section, its
accessible name, group-picker blank choice, confirmation and result read **Ungrouped (no group)**
(numbered if that name is also taken), so the scopes never share a name. Empty drag-only group targets offer no bulk actions. Both actions affect only members in the current project;
same-named groups in other projects are untouched. This supersedes R20's dashboard Release
group scope and label; the old global release API is replaced by the scoped action API.

**R76.** Group actions disable repeat submission while pending and report
success or the identities and reasons of failed members. A lifecycle conflict discovered before
execution affects no member. Once execution begins, successful member changes remain if another
member fails; retry targets remaining eligible members. Normal per-agent lifecycle restrictions
and owner behavior remain applicable. Membership is resolved at submission; newly joined members
are not silently added to an operation already running.

**R77.** The scoped project page (`/project/:id`) offers a cursor-positioned context menu opened by
right-clicking its background — any point that is not an agent card, room card, form control, dialog,
or open menu, which keep their own behavior. It offers **New agent** (R43) and, only while the page
shows the **Think Tank** button (R65: active, non-archived project), **New think tank**; each item opens
exactly what the matching header button opens. It reuses the `context-menu` portal presentation and
click-outside/Escape dismissal of R41. When opened within a named group section, **New agent**
defaults the editable Group field to that group. Ungrouped and page-level background entry points
default to a blank Group field, including after a previous group-scoped opening.

**R78.** The stored `order` (R12/R14) changes only by a person's action: a page load, the agent
stream, and a reconnect neither append to it nor prune it, and applying a loaded layout writes
nothing back — `PUT /api/layout` follows only a drag, density change, collapse, pane change or
another layout value that differs from what was read or last saved. An agent with no stored position
renders after the stored ones, ordered by `created_at` then agent id, so its place is the same
across reloads and server restarts rather than following stream arrival order.

**R79.** A card whose agent is not running with status `error` (its process crashed, was killed, or
a switch failed) reads **Error** in the error tone instead of **Stopped**, keeps the dimmed stopped
placement of R6 without the grayscale, shows `status.detail` as its preview (R5), and adds the hint
"Send a message or Resume to restart it." ("Resume to restart it." for a terminal agent). A plain
stop keeps the **Stopped** marker.

**R80 — Project-only groups.** Desktop and phone group pickers suggest labels only
from non-archived agents in the target project, including stopped agents. No target project means
no group entry. Changing the launch project clears the group, retaining other form values.
This supersedes R72's all-project suggestions; existing labels, validation and memberships remain.

**R81 — Direct group entry.** Typed text is the pending group: Tab, blur and parent
submission retain it without a separate Create choice. Enter in the open picker accepts that
text, or an explicitly arrow-highlighted suggestion, and closes the list without submitting the
form. Blank means Ungrouped; exact trimmed matches reuse a label. Escape dismisses suggestions;
pointer/touch selection still works. Invalid names show an error and block submission. Cancel
changes nothing; a failed operation retains the entry. Only successful parent submission creates
membership, never an empty group. This supersedes R72's explicit Create-choice prerequisite.

**R82 — Independent collapse.** Desktop group collapse, including Ungrouped, is
project-specific and survives navigation/reload. Existing saved choices supply the initial
value until a project overrides it; subsequent toggles affect that project only. Phone keeps
FS-20.R47. This supersedes R19's shared collapse scope, leaving density/order unchanged.

**R83 — Running background work on the card.** A desktop agent card shows a
compact **N running** count while its live conversation has at least one FS-03.R59 background
task running, and nothing otherwise. It updates live with no refresh, is absent for stopped and
archived agents, and offers no Stop or task list; opening the chat reaches FS-03.R107's popover.
Phone cards show nothing. (Shipped 2026-10-27 ahead of FS-03.R107, which is paused; until it ships
the chat still shows R59's list.)

**R84 — No zero attention indicator.** Clarifies R44: when no task or schedule in view needs
attention, the indicator is absent rather than reading zero (operator request 2026-12-02). An
unavailable or stale count still shows, so a failed read never looks like zero.

**R85 — Scoped project header priority.** On a scoped desktop project page the title row ends
with **Files** (FS-11.R11) and **New agent** as its two largest controls, after a divider. Before
them, quieter, come the attention indicator (R44, R84), **Think Tank**, Collapse all when shown, and
one **Grid layout** control whose popover holds R13's Columns and Gap. R88 supersedes this
requirement's former **More project actions** menu. The row above keeps **Back to projects** and
a worktree project's branch name only. A project with no agents keeps **Files** and the attention
indicator when applicable in its header. Its empty state offers **New agent** and **Think Tank**.

**R86 — Open the launched agent.** A successful desktop dashboard **New agent** launch (R43, R73)
closes the modal and opens the new agent's chat route, matching phone New agent (FS-20). A failed
launch keeps the modal open with its error and stays on the dashboard. The launch confirmation can
arrive before the agent's state; until that state, its removal or the server's report that no such
agent exists, the chat route shows its loading state rather than **Agent not found**. A reconnect
snapshot that omits the agent does not end the wait, because the server may have taken it before the
launch. The same wait applies to an agent this desktop client just cloned or forked.

**R87 — Rename a group.** On a scoped desktop project page, right-clicking a named group's header
(its label or summary, not its buttons) adds **Rename group** to R77's menu, after **New agent**. It
opens a dialog prefilled with the current label. Saving a valid, different, non-blank name (R81's validation)
relabels every non-archived member of that group in this project at once, through TS-03.R98; other
projects and archived agents keep the old label. A name already used in the project merges the two
groups, and the dialog says so before saving. The title and merge notice wrap a maximum-length
label inside the dialog (a label that cannot break, such as joined emoji, is clipped), so the name field, notice and actions stay visible without horizontal
scrolling at the desktop minimum. Ungrouped, archived projects and the all-projects grid
offer no rename.
A conflict or failure changes no member, keeps the dialog open with its error and the typed name.
If the group's members change after the rename selects them, through another rename or an agent
joining or leaving, the rename reports a conflict and changes nobody, so racing renames never
leave a group split.
The old label's collapse choice is not carried over (R82 applies to the new label). Phone has no
rename.

**R88 — No project More menu.** The scoped desktop project header has no **More project actions**
menu and offers no **New worktree project** (operator request 2026-12-12). The project card's
context menu on the Projects page keeps New worktree project (R60), so worktree creation and the
branch name on worktree projects are unchanged. The rest of R85's header order is unchanged.
This supersedes R60's scoped-header entry and R85's More menu.

**R89 — Project state summary in the header.** A scoped desktop project page with agents shows,
on the title row right after its title (revised 2026-12-12 before release, operator choice D with
FS-05.R55), the agent count and per-state summary its Projects card shows (R30), with R18's
shared wording and order, for example `3 agents · 1 waiting · 2 idle`. When the row lacks space
it continues beneath the title, wrapping between its parts, and never overlaps the header's
actions at the desktop floor. It counts the same agents
the grid shows and updates live with no refresh. A project with no agents shows no summary; its
empty state already says so (operator request 2026-12-12).

**R90 — Busy agents on project tabs.** Each R54 project link shows how many of the project's
running, non-archived agents are `busy`. Idle, waiting, done and errored agents are not counted, and
a project with none shows no count. Counts follow live state without a refresh. The `+n` control
shows the total busy across the projects it hides, and each hidden project shows its own count in
the menu. The count never changes which projects appear or their order (operator request
2026-12-24). FS-12.R75 owns its appearance.

**R91 — What an agent card says.** Every desktop agent card replaces R5's output preview with
status and work facts (operator request 2026-12-30). FS-12.R78 owns its appearance.

- **Status and time.** The state line names the status in words and says how long it has lasted:
  **Needs permission**, **Asked you a question** (**Waiting** when Chuck cannot tell which),
  **Busy**, **New reply** (R92), **Waiting for quota**, **Waiting for N agents**, **Error**,
  **Idle**, **Stopped**. Busy counts from the start of the turn, including any approval pauses in it.
  Waiting for quota gives the time work resumes, or the next quota check, instead of a duration.
  A status whose start Chuck did not record shows no duration rather than a guess.
- **Precedence.** A held permission or question comes first, then busy, then a scheduled quota
  wait, an error, a wait on other agents, a stopped process, a new reply and idle. A stopped agent that is waiting
  on agents or quota names that wait and keeps R6's stopped placement and dimming.
- **Waiting for N agents** appears only when the agent has yielded its task to wait for tasks it
  named (FS-16.R30). N counts those tasks that have not finished.
- **Work.** Below the context row the card shows what the agent is working on: its pipeline stage,
  as a link to the run; otherwise its open task's name; otherwise the person's last message, in full wording up to the two
  lines available; otherwise its last task's name. A Status request or an answer to a question is not
  a last message. Nothing is shown when there is none of these.
- **Reason.** When the agent needs a person or failed, the first line keeps the work and the second
  gives the command, question or failure in bold.

This supersedes R5 on agent cards, R3's **Waiting** wording there, and the separate restart hint in
R79, which becomes the failure reason's tooltip and accessible text. A quota interruption with a
scheduled resume or check is stated by the state line and shows no separate quota notice on the
card; one that needs a person keeps its notice (FS-01.R40). Phone screens are unchanged.

**R92 — New reply.** A chat agent whose turn finished normally after a person last had that chat
open reads **New reply** instead of Idle, with the time since the reply. Showing the chat on any
desktop surface (agent page or expanded card) or paired phone clears it everywhere, including while
the reply arrives in a visible chat; a hidden browser tab does not. The marker survives reload and
restart. Chats that existed before this feature start as already opened. It is a card label only: the
agent's state, the counts in R18, R30 and R90, ordering and notifications still treat it as idle.
Cancelled and failed turns leave no marker.

**R93 — Project status filter.** The scoped project header's R89 summary becomes: need you, failed,
new replies, busy and waiting, each shown only when not zero, then the total number of agents.
A linked Side Chat counts like any agent, and choosing its status shows its parent's card. Choosing
one shows only those agents; choosing it again or **Show all** restores the
grid. Groups with no matching agent are hidden while filtering. The filter is not saved, and when its
last matching agent changes status the grid returns to all agents. Filtering changes no order,
membership, collapse choice or open pane, and dragging is unavailable during it. Group headers keep
R18's summary.

**R94 — Group order.** On a scoped desktop project page a person can reorder the project's named groups.
A grip beside a named group's heading appears on hover or keyboard focus. Dragging it folds every
group to its heading, keeps the held heading under the pointer, marks the landing place, and restores
the groups on release; Escape or a lost pointer cancels. With the grip focused, Up and Down move the
group one place and the new position is announced. A named group's header menu (R77, R87) adds **Move
up**, **Move down** and **Sort groups A–Z**, each disabled when it would change nothing. Folding changes
no collapse choice (R82) or open pane.
Each active project keeps one order, shown on its desktop page, phone page (FS-20.R45) and sibling
switcher (FS-03.R98). Until a group is moved the order is alphabetical; Sort returns to that. In a
custom order a group not yet placed follows the placed ones, alphabetically, and Ungrouped is always
last and cannot move. Renaming a group keeps its place; merging it into another keeps the other's.
Reordering changes no membership or card order. It is unavailable while a status filter is on (R93),
in an unconfigured or archived project, on the all-projects grid and from the phone. A failed save
reports the error and restores the saved order. Another desktop window shows a new order when it is
next focused; a connected phone updates live. This extends R18's section order.

## 5. Acceptance criteria

**A1.** Launching an agent adds its card within ~1s with no manual refresh; a status change flips the
badge live. — J3 (launch + status transitions), J5 (grid).

**A2.** `applyStateUpdate` upserts an agent; a single card's `state_update` re-renders only that
card. Its former clause that the update appends the id to `order` is superseded by R78/A59. —
`agentStore.test.ts` "upserts agents and leaves the stored manual order alone"; `sse.test.ts`
state_update selector-isolation cases.

**A3.** After a reconnect, agents absent from the completed hydration burst are pruned (no stale
cards). — `agentStore.test.ts` "removes stale agents after hydration completes"; `sse.test.ts`
"resets the hydration generation on auto-reconnect so deleted agents are pruned".

**A27.** Six same-origin dashboard tabs share one underlying SSE connection and can load and refetch
REST data concurrently without waiting for another tab to close. — `ui/src/api/sse.test.ts` proves
the transport half: one shared stream across ports, a joining port replayed on its own without
restarting the stream or re-hydrating the other tabs, a departing port removed and the stream
dropped with the last one, and all three fallback routes. The six-tab claim itself is a
real-browser check against a `make dist` build and is **owed**, not met: it has never been run
against a build carrying the shared stream. `scripts/stress-fixture` (TS-06 §6) is the fixture for
it.

**A4.** Reorder, density, and group-collapse persist across page reload and server restart. — J5;
`TestPutLayoutValidatesAndPersists`, `TestLayoutDefault`.

**A5.** A `PUT /api/layout` with out-of-range `perRow`/`gap` is rejected. — `TestPutLayoutValidatesAndPersists`.

**A6.** A context-menu action failure surfaces an error toast with the server message. —
`CardContextMenu.test.tsx` "shows an error toast … when switch-runtime/rename/stop/clone/move fails".

**A7.** Clone forks the source through the clone route and offers no settings-only fallback
(superseded meaning: FS-01.R36). — `CardContextMenu.test.tsx` "clones through the fork route with no
client-supplied settings" and "explains an unavailable Clone and offers no weaker path".

**A8.** Releasing a group stops all of its member agents. — `TestReleaseGroupStopsMembers`; J5.

**A9.** A `done`/`waiting_input` notification fires only on a state transition into that state. —
`TestStateUpdateEmitsNotificationOnTransition`; `TestPermissionRuntimeEventEmitsNotification` for
permission_required.

**A10.** A muted notification type produces no toast and no desktop notification; a hidden tab with
granted permission uses a Web Notification. — `sse.test.ts` "drops muted notification types",
"uses Web Notification for hidden tabs when permission is granted"; `NotificationsEditor.test.tsx`
"persists a per-type mute toggle".

**A11.** A disappeared agent process reconciles its card to `done` (not `error`). —
`TestPruneStaleRunning`.

**A12.** Toast auto-dismiss timers are per-toast; a new toast does not restart older timers. —
`NotificationCenter.test.tsx` "dismisses each toast independently".

**A13.** A dashboard card with a configured project renders its title rather than its id, omits the
project if the definition is absent, and visibly labels a zero-value context meter. —
`CardGrid.test.tsx` "uses the configured project title on agent cards"; `AgentCard.test.tsx`
"omits the project when its title is unavailable"; `ContextBar.test.tsx` "labels zero
context usage"; J5.

**A14.** A stopped card's context menu shows **Resume** and resumes through the existing endpoint;
the same menu on a running card omits it, and a rejected resume surfaces a toast. —
`CardContextMenu.test.tsx` "resumes a stopped agent from its card" and "shows an error toast when
resume fails"; J5.

**A15.** The home grid shows configured empty projects and state/count summaries; an
agent whose project definition was removed remains reachable through an unavailable-project card and
updates live, and that card disappears when its last non-archived agent is archived. — project-
dashboard component/store regressions; `ProjectDashboard.test.tsx` "shows project color and live
state summary, with all active-project actions"; J5.

**A16.** Selecting a project filters the dashboard to exactly its agents, omits project
text from their cards, preserves their existing lifecycle actions, lets an unavailable-project card
open its remaining non-archived agents, and supports browser Back to the project grid. — route/
component regressions; J5.

**A17.** An archived project is absent from the active home grid, remains reachable in
the Archive with its agents, and reappears on the active grid after Restore without losing its
configuration. Agents remain archived until individually restored. Direct `/project/:project-id`
navigation while the project is archived shows an archived-project state linking to Archive rather
than an empty dashboard. — project-dashboard/config regressions; J5.

**A18.** A stopped agent remains on its active project's dashboard with Resume available.
Right-clicking that project's card can rename, recolor, or archive it; confirmed project archival
stops running agents and archives every agent, while a rejected action keeps it visible. — project
context-menu/dashboard regressions; `ProjectDashboard.test.tsx` "shows project color and live state
summary, with all active-project actions"; J5, J7.

**A19.** Archiving one agent stops it when necessary without a confirmation, removes only
that agent from the active dashboard, and groups it beneath its project in Archive; that group shows
its count and marks the project active when it still appears on the main dashboard. — agent/archive
dashboard regressions; J5, J7, J8.

**A20.** Switching between project dashboards does not create or migrate layout state;
each scoped agent grid applies the existing shared layout preferences. — `CardGrid.test.tsx` "merges
a scoped reorder back into the shared layout"; J5.

**A21.** (R37) Each dashboard dialog opens from its menu, validates or suggests as specified, issues
the same request on confirm, and performs no action on Cancel; the move-to-group combobox lists
existing group labels. — `CardContextMenu`, `CardGrid`, and `ProjectDashboard` component tests plus
the FS-12.A8 guard.

**A22.** (R38, R39) Right-clicking an active project card opens a cursor-positioned portal
menu — not an inline card expansion — offering Rename, an inline six-swatch color picker, and
Archive; picking a swatch immediately recolors the card and marks the active preset, while Rename and
Archive still open their dialogs. The unavailable-project card offers no such menu. — `ProjectDashboard`
component tests; J5.

**A23.** (R40) Agent cards and the home project card render a project-accent background
wash and a tinted border alongside the retained left-edge accent, while the top bar still reflects
agent state; the visual-matrix fixtures show the tint across the six presets in Core and Sky & Grove
at readable contrast. — `AgentCard`/`ProjectDashboard` component tests and the FS-12 visual matrix; J5.

**A24.** On the projects home, a persistent **New project** button and a background
right-click menu each open the create modal, while right-clicking a project card opens the card menu
rather than the create menu. Submitting a valid project creates it through `POST /api/projects` and
its card appears on the grid without a reload; an invalid submission keeps the modal open showing the
error, and Cancel closes it with no change. The background surface covers the whole canvas including
the shell's padding frame (R41), which the component suite cannot observe (INV §13): the padding's
ownership is asserted against the stylesheets, and J5 checks the live surface. —
`ProjectDashboard` component test (behavior and stylesheet ownership); J5.

**A25.** (R43) Open **New agent** from a scoped project dashboard. Name and Group are
immediately editable above Runs with. No project, Advanced or interface controls appear.
Verify submission sends Chat, the route project's id and the entered name and group.
The general modal continues to offer its project picker. —
`CardGrid.test.tsx`, `NewAgentModal.test.tsx`; J5.

- **A26** (R44) — The needs-attention count reflects exactly the `dependency_failed` and
  `interrupted` tasks in view, updates after their authoritative commit, does not count an ordinary
  `armed`, `ready`, `starting`, or `running` task, and reads zero when no task needs attention:
  dashboard UI tests. A failed task query renders the unavailable state instead of zero.

- **A28** (R45) — In a group containing running and stopped agents in interleaved
  manual order, the grid renders every running agent before every stopped one while preserving the
  manual order inside the running block and most-recent-message order inside the stopped block
  (agent id breaks timestamp ties; missing timestamps count as zero). A stopped agent's message
  update reorders it without saving layout; resuming restores its manual running position.
  The timestamps reach the grid from the desktop event stream itself, at hydration, on live
  messages, after a revision and after a reconnect. A collapsed stopped card's grip is named for
  the group move it supports rather than a reorder.
  Flipping one agent's `running` via a `state_update` moves only that
  card across the boundary and leaves both blocks otherwise unchanged; during a drag inside the running
  block, only that block's cards shift, and the completed drag produces the same `PUT /api/layout`
  order payload it produces today and survives reload; a drop onto the other block leaves both the
  displayed order and persisted layout unchanged; so does a same-group stopped-card reorder;
  and the Ungrouped section stays last. *Verify by*
  new render, drag-geometry, payload, and no-request cases in
  `ui/src/components/grid/CardGrid.test.tsx` beside the existing scoped-reorder case, the
  desktop and phone stream cases in `internal/server/sse_test.go`, the grip-name case in
  `AgentCard.test.tsx`, and by **J5** in
  `docs/features/USABILITY-REVIEW.md` for the live start/stop and drag behavior in a real browser.

- **A35** (R53) — Dragging a running card over a stopped card marks the grid refused;
  moving back over a card in its own block clears the mark, and ending or cancelling the drag clears
  it. *Verify by* a drag-over case in `ui/src/components/grid/CardGrid.test.tsx`, and by **J5** in
  `docs/features/USABILITY-REVIEW.md` for the pointer treatment itself, which jsdom cannot evaluate.

- **A29** (R46, R47) — Clicking a collapsed chat-agent card expands it in place
  instead of navigating; clicking its header again collapses it; the expanded card carries the
  column span R47 requires for `perRow` 4 and for `perRow` 1; and a terminal-agent card still
  navigates to `/agent/:id`. *Verify by* new render and interaction cases in
  `ui/src/components/grid/CardGrid.test.tsx` and `AgentCard.test.tsx` — these assert the rendered
  span and component tree, which is all jsdom can see.

  The geometry itself is verified only in a real browser, by **J5** in
  `docs/features/USABILITY-REVIEW.md`: computed pane height is fixed, streaming a long assistant
  response scrolls that pane's transcript while the page and grid scroll positions do not move, and
  the collapsed cards sharing the pane's row keep their own height and position. jsdom evaluates no
  grid track sizing, stretch, computed overflow, or scroll position, so a jsdom-only claim here would
  pass against a pane that stretches its neighbours or grows the page (INV §13).

- **A30** (R47, R51) — Expanding and collapsing a card changes no card's order,
  group, or context-menu contents, including across the running/stopped boundary; an expanded card
  exposes no drag grip and a collapsed one still does; a `state_update` moving an agent to `done`
  expands nothing, R51's rule holding for every transition except the one R61 names; and a removal
  tombstone for an expanded agent removes both the pane and the card. An agent that goes from running to stopped while its pane is open keeps that
  pane, its durable transcript, and its composer as a wake surface (FS-03.R35/R39) — pane membership
  is not keyed to `running`, which every other case here would fail to catch. *Verify by*
  `CardGrid.test.tsx` cases asserting order, grip presence, and pane membership before and after each
  event, including the running→stopped `state_update`.

- **A31** (R48) — With four panes expanded, expanding a fifth leaves exactly four
  expanded, collapses the least-recently-used one and no other, shows no confirmation, and
  re-expanding the collapsed agent restores the composer text that was unsent when it closed. Each
  of R48's three recency events is exercised separately as the thing that saves a pane from
  eviction: focusing its composer, pressing a pointer inside its transcript without focusing
  anything, and expanding it. — `CardGrid.test.tsx` and `Composer.test.tsx`/`drafts.test.ts` for the
  retained draft.

- **A32** (R49) — A layout response with no expanded field renders every card
  collapsed; expanding and collapsing panes issues the same debounced `PUT /api/layout` that order
  and density issue, carrying the expanded ids; the persisted set is restored on reload; a persisted
  id for an unknown or archived agent expands nothing and is absent from the next `PUT` body; and a
  persisted id belonging to another project expands nothing yet still appears, unchanged, in that
  `PUT` body, so opening a second project does not discard the first project's panes. —
  `CardGrid.test.tsx` payload and load cases plus a Go handler test that round-trips the field and
  accepts a body without it.

- **A33** (R50) — With three panes expanded, `Ctrl+Alt+ArrowDown` from the first
  pane's composer focuses the second, repeats to the third, and wraps to the first;
  `Ctrl+Alt+ArrowUp` reverses it; with one pane expanded neither changes focus; and neither
  intercepts a keystroke while the composer's `@` or `#` picker is open. — `CardGrid.test.tsx`
  keyboard cases and **J5** in `docs/features/USABILITY-REVIEW.md` for the real-browser focus and
  scroll-into-view behavior.

- **A34** (R52) — With a pane expanded, none of the following collapses it or opens
  the card context menu: clicking Send, clicking Cancel mid-turn, deciding a permission request,
  expanding a tool run, accepting an `@` or `#` autocomplete entry, dragging a text
  selection across the transcript, or right-clicking inside the transcript — which instead reaches
  the annotation flow. The pane's name link navigates to `/agent/:id` without first toggling the
  pane. Clicking the card header still collapses it, and every one of these gestures on a *collapsed*
  card behaves as it does today. — `CardGrid.test.tsx` and `AgentCard.test.tsx` interaction cases,
  each asserting both that the pane stayed open and that no card context menu opened.

- **A36** (R54) — With running agents in two configured projects, both project links
  appear from every primary route and each opens the matching scoped dashboard. Stopping the last
  running agent removes its project's link without a reload when another route is open, but keeps
  that link selected while the person remains on the project's dashboard or one of its agent
  routes; leaving that context then removes it. A configured project containing only stopped or
  archived agents and an unavailable project id referenced by a running agent produce no link. A
  completed hydration that omits a formerly running agent removes the corresponding stale link.
  With six alphabetically distinct eligible projects, the first five are directly visible and the
  sixth is under `+1`; selecting that sixth project makes it directly visible, displaces the prior
  fifth project into `+1`, and leaves each set alphabetized. — shell/component and hydration
  regressions; J5.

- **A37** (R55) — In a three-column grid, expanding the first card of a
  six-card section leaves every other card in the column and row index it held before the
  expansion, and collapsing it restores the same layout; no card wraps to a different row and no
  empty track appears. The same holds for expanding a middle card and for a `perRow` of 1. An
  expanded card occupies one track, not two. — `ui/src/components/grid/CardGrid.test.tsx`; a
  real-browser check at the supported desktop floor and at a wide viewport, in Core and Sky & Grove,
  confirming that nothing but the rows below the pane moves.

- **A38** (R56) — An expanded card exposes a collapse control with an
  accessible name that says it collapses; activating it by pointer and by keyboard collapses the
  pane, and the control shows hover and focus feedback. Clicking the header region outside the name
  link still collapses, clicking the name link navigates to `/agent/:id` without collapsing, and
  A34's list of pane interactions still collapses nothing. Composer text typed into the pane is
  present again after re-expanding, whichever of the two collapse routes was used. —
  `ui/src/components/grid/AgentCard.test.tsx`; J5.

- **A39** (R57) — With no pane expanded the toolbar shows no **Collapse
  all**; with panes expanded in two different group sections it appears and one press collapses
  both, leaves both group sections' collapse state, the card order, and the density unchanged, and
  survives a reload. An expanded id belonging to an agent outside the current grid's project is
  still in the saved layout afterwards, and expanding a pane again restores its retained draft. A
  refused layout save reports the failure and leaves the panes collapsed on screen. —
  `ui/src/components/grid/CardGrid.test.tsx`.

- **A40** (R58) — A card whose agent name needs three lines renders all
  three, at a smaller size than the shipped card title and with no ellipsis, without overlapping the
  state badge or the drag grip and without escaping the card; a name longer still is clipped at the
  third line, and a single unbroken token wider than the card is broken rather than overflowing. The
  same name in an expanded card's header behaves the same way. Cards whose names are short keep the
  shipped card height, and the column count and gap the density control produces are unchanged. —
  `ui/src/components/grid/AgentCard.test.tsx`; a real-browser check with a long generated agent name
  in Core and Sky & Grove.

- **A41** (R59) — A collapsed card renders no context meter. An expanded
  card states the live context percentage in its header, updates it mid-turn as further usage
  reports arrive, and labels a zero or absent value rather than showing an unexplained blank. The
  agent screen's context meter is unchanged. — `ui/src/components/grid/AgentCard.test.tsx` and the
  existing context-meter regressions; J5.


- **A42** (R60) — On a repo-backed active project, the card context menu opens the
  worktree creation form, and a completed fork's card appears in the grid
  without manual refresh showing its branch name; a non-repo project and an archived project offer
  no entry point. A69 supersedes this criterion's former scoped-header check.
  — component tests plus the FS-19.A1 journey.

- **A43** (R61) — A running chat agent transitioning from `busy` to
  `waiting_input` expands its pane on the grid; the same agent already in `waiting_input` across a
  reload, a completed hydration burst, and a reconnect expands nothing, and an agent whose first
  observed state is `waiting_input` expands nothing. Collapsing an auto-opened pane while the agent
  is still waiting leaves it collapsed, and a later new transition into `waiting_input` opens it
  again. Answering the request leaves the pane open. With four panes open, a fifth agent entering
  `waiting_input` evicts the least-recently-used pane and that pane's unsent draft is restored when
  it is reopened; five agents entering together leave exactly four open. A terminal-interface agent,
  an agent outside the grid's project, and an agent in a collapsed group section each expand nothing
  and leave the section collapsed. A transition while the initial layout read is deferred opens
  no pane, is not replayed when the collapsed layout arrives, and adds no hidden expansion to a
  subsequent layout save. A muted `waiting_input` notification does not suppress the
  expansion. — `ui/src/components/grid/CardGrid.test.tsx`, which is the whole client evidence
  because the detection and the expanded list both live in `CardGrid`; `agentStore` supplies the
  `observed`/`observedSeq` update-order index beside `agents`, preserving the store's single-writer
  role (TS-08.R49). The reflow and the visibility of the eviction are J5's, because jsdom evaluates
  no layout.

- **A44** (R62) — A fake runtime reporting `used: 12345` and `size: 200000` makes the
  expanded-card figure state **12,345 / 200,000 tokens · 6% context used**, then replaces both
  numbers and the percentage on a later mid-turn report. Zero renders as zero, while an existing
  percentage-only status renders no fabricated token fraction. Reload, server restart, stop, and
  resume preserve the last-known raw reading; a collapsed card and a project-summary card render no
  context figure. *Verify:* ACP mapping and state persistence/projection tests, `ContextBar` and
  `AgentCard` component tests, plus J5 in a real browser.

- **A45** (R63) — Expanding an agent card on a scoped project dashboard keeps its
  backend, model, and non-empty effort visible; an empty effort leaves no dangling separator. Long
  runtime values at the supported desktop floor do not overlap or displace the state badge, context
  figure, or Collapse action in Core, Sky & Grove, or Studio. The metadata is not interactive and
  the project-summary card is unchanged. *Verify:* `AgentCard` component tests, the deterministic
  three-appearance visual matrix, and a focused real-browser check at the desktop floor and a wider
  viewport.

- **A46** (R64) — From the Tasks page, clicking a `permission_required` toast for agent
  X opens X's conversation with the pending permission visible and removes that toast; clicking
  its close control removes it and stays on Tasks. A `done` toast and a `budget_exceeded` toast
  navigate the same way, an error toast only dismisses, and a toast for an agent removed before
  the click shows **Agent not found**. With the tab hidden and permission granted, a desktop
  notification's click focuses the window, opens X's conversation and closes the notification.
  *Verify:* `NotificationCenter.test.tsx` and `sse.test.ts` (stubbed `Notification` click), plus a
  real-browser check of the toast path and a manual macOS desktop-notification click.

- **A47** (R65) — In a non-archived scoped project, use the Think Tank action beside
  New agent to reach the separate room creation/workspace flow; an archived project offers no such
  action. Verify ordinary agent creation and participant cards in their original projects still
  work, without adding a synthetic room-agent card. *Verified by:* scoped dashboard component
  tests and the FS-21.A17 rendered journey, using normal full conversation-page navigation.

- **A48** (R66) — Typing ten lines into a form textarea grows it to show all ten with no
  scrollbar, deleting them shrinks it back, and no resize grip renders; a long chat composer draft
  stops at about 40% of the window and scrolls. *Verify:* shared auto-grow component test plus a
  real-browser check of the composer and one settings form.

- **A49** (R67) — The composer renders Send, Attach files and, while busy, Cancel as icon
  buttons whose accessible names are **Send**, **Attach files** and **Cancel**; Enter still sends; card Collapse and Collapse all
  are icon buttons named **Collapse** and **Collapse all**. *Verify:* `Composer.test.tsx`,
  `CardGrid.test.tsx` role/name queries and a rendered screenshot in each skin.

- **A50** (R68) — An expanded scoped-dashboard card shows badge and Collapse right-aligned
  on the identity row and the context meter on the row beneath. *Verify:* rendered screenshot and a
  `AgentCard.test.tsx` DOM-order check.

- **A51** (R69) — Model, backend, project, role, template and run selectors render
  `Claude Sonnet`, not `Claude Sonnet (sonnet)`; two entries with the same name both show their id;
  an archived agent shows an **archived** tag. Submitted values are unchanged ids. *Verify:* shared
  label-helper tests and selector component tests (`RunStartForm`, `ChatPanel`, `TemplateEditor`).

- **A52** (R70) — With one active and one archived project, the Tasks page lists only the
  active project's section and filter option; opening the archived project's Tasks focus still
  shows its tasks. *Verify:* `TasksPage.test.tsx`.

**A53** — FS-21.A33 exercises R71's distinct titled room cards after the agent grid, collapse/expand
(the choice carrying to another project and Archive; a failed read visible while collapsed),
full roster/allowances, current speaker(s), attention/ended states and separate accessible links in
all three appearances at 1024px and a wider desktop. Existing density/group/card behavior remains;
new room deployments get FS-21.R51's title group. With rooms and no agents, the compact empty state
keeps room discovery visible at the desktop floor. *Verify:* dashboard/wire tests and the real-binary
rendered journey.

**A54** (R72) — Open Move to group, filter existing names, select and confirm;
then choose a new name and confirm Create. Verify membership, blank removal, Cancel, keyboard
selection and a visible assignment error. — focused dialog tests and a desktop browser journey.

**A55** (R73) — Create agents with existing, new and blank groups and verify
initial membership. Refuse a launch and verify all entered values remain for retry. — launch
form tests and a desktop browser journey.

**A56** (R74) — Drag between named groups, from Ungrouped and back; use a
collapsed header and a destination with the other running/stopped status. Verify live membership
on a second device, running-first placement, unchanged same-group reorder restrictions, Cancel,
outside drop and rejected mutation without order/membership changes. — focused drag tests and
a real desktop browser journey at 1024px and a wider viewport in all three appearances.

**A57** (R75–R76) — Seed the same label in two projects with running and
stopped members. Confirm Stop group and Archive group from desktop and phone, checking the
confirmed scope, retained conversations, active project, individual Restore and live updates on
the other device. Verify Cancel, a pre-execution lifecycle conflict with zero changes, and partial
failure with per-member feedback and retry. Exercise a group label containing `/` through the
actual JSON wire and confirm the old global release route is absent on both listeners.
Repeat Stop and Archive for Ungrouped, verifying that named-group members and ungrouped members
in other projects remain untouched; confirm the visible Ungrouped label and explicit blank API group.
With a named group `Ungrouped` and an ungrouped agent in one project, confirm that the headers,
confirmations and results are distinct and that each action affects only its own members.
— server/UI tests and a fake-provider browser journey.

**A58** (R77) — Right-clicking the scoped project page background shows **New agent** and
**New think tank**; each opens the dialog its header button opens. Right-clicking an agent card,
room card, form control (including header buttons and their nested content), dialog or open menu
keeps its own behavior and opens no background menu. Opening **New agent** within a named group
preselects that group; reopening from Ungrouped or outside a group leaves Group blank.
— `ScopedProjectDashboard.test.tsx`.

**A59** (R78) — Load a layout whose stored order omits some agents, then deliver further agents
(one archived) on the stream: unstored agents render by creation time then id, the stored order is
unchanged, and no `PUT /api/layout` is sent. — `CardGrid.test.tsx` "writes no layout on load and
orders unstored agents by creation then id"; `agentStore.test.ts` "upserts agents and leaves the
stored manual order alone".

**A60** (R79) — A non-running agent with status `error` and detail `process exited` renders an
**Error** card (`data-state="error"`) with that detail and the restart hint, and no **Stopped**
marker. — `AgentCard.test.tsx` "distinguishes an agent stopped on error from a plain stop"; J11.

**A61** (R80) — With unique/shared labels in two projects, verify project-only
suggestions on desktop/phone creation and group editing, including stopped/archived members.
Switch the launch project: group clears, other fields survive. *Verify:* focused form tests
and a two-project desktop/phone browser journey; retain A57's bulk-action isolation check.
— `GroupPicker.test.tsx` "suggests only the target project's…", `NewAgentModal.test.tsx`
"suggests only the launch project's groups…", `ProjectScreen.test.tsx` group launch;
`ui/scripts/project-scope-journey.mjs` (A57 stays in `group-journey.mjs`).

**A62** (R81) — Enter accepts a typed new/exact/partial-match name without choosing
Ungrouped or submitting the form; arrow-selected, pointer and touch choices work. Tab, blur and
parent submit preserve text; check clear, Escape, Cancel, invalid input and failed-operation
retry. *Verify:* picker/host-form tests and the A61 browser journey. — `GroupPicker.test.tsx`,
`NewAgentModal.test.tsx` group launch/refusal cases, `project-scope-journey.mjs`. A physical
touch-device selection receipt is not claimed.

**A63** (R82) — Load legacy collapse choices, toggle a same-named group/Ungrouped
in one project, visit the other and reload. Only the first project's choice changes; density,
order and membership remain. *Verify:* layout round-trip tests and the A61 browser journey.
— `TestPutLayoutRoundTripsProjectGroupOverrides`, `CardGrid.test.tsx` "collapses a same-named
group in one project only…" and "persists collapse on immediate navigation before a slow save
finishes" (controlled pre-debounce departure, queued writes and reopen),
`project-scope-journey.mjs`.

**A64** (R83) — With a fake runtime, start two background commands: the card
reads **2 running** without a refresh; one completes and it reads **1 running**; the last ends and
the count disappears. Stopping the agent with a task still running clears the count, and a
reloaded dashboard shows the same value as the live one. The phone card shows nothing.
*Verify:* `AgentCard` component tests, a server agent-state projection test, and the fake-ACP
runtime scenario.

**A65** (R84) — A project with no task needing attention shows no attention indicator; with two it
reads **2 tasks need attention**; a failed read reads **Task attention unavailable**. *Verify:*
`CardGrid.test.tsx`.

**A66** (R85) — On a repo-backed project the title row shows attention, Think Tank, Grid layout,
Files and New agent in that relative order. Grid layout opens Columns and Gap and closes on
Escape or an outside press. A69 supersedes this criterion's former More menu checks.
*Verify:* `ScopedProjectDashboard.test.tsx`, `DensityMenu.test.tsx` and rendered screenshots at
1280 and 1024 px.

**A67** (R86) — Launching from a scoped project dashboard's **New agent** lands on
`/agent/<new id>`; a rejected launch leaves the modal open on the dashboard. When the launch
response precedes the agent's state, that route shows loading and then the chat, never **Agent not
found**; a deep link to an agent that does not exist still shows **Agent not found**.
*Verify:* `CardGrid.test.tsx`, `ChatPanel.test.tsx`, `agentStore.test.ts`, `sse.test.ts` and a
Chromium run with fake ACP that delays agent state events, including across a reconnect.

**A68** (R87) — Right-clicking a named group header on a project page and saving a new name moves
all its active members to that label; the same label in another project is untouched; Ungrouped
offers no menu; a refused rename leaves the dialog open with its error.
*Verify:* `ScopedProjectDashboard.test.tsx`, `groups_rename_test.go`.

**A69** (R88) — A repo-backed active project's page header shows no More project actions and no
New worktree project; its card's context menu on the Projects page still opens the worktree form.
*Verify:* `ScopedProjectDashboard.test.tsx`, `ProjectDashboard.test.tsx`.

**A70** (R89) — A project page with one waiting and two idle agents, plus an archived agent and
an agent in another project, reads `3 agents · 1 waiting · 2 idle` beside its title; when one
agent becomes busy the line updates without refresh. At 1024 px a long title with all seven
states keeps the title and summary clear of every header control.
*Verify:* `ScopedProjectDashboard.test.tsx`, `ui/scripts/project-search-journey.mjs` and a
rendered screenshot.

**A71** (R18) — At 1024 px in Chromium, a project group labelled with one 255-code-point
grapheme cluster and another labelled with 256 `W`s leave the page without horizontal scroll;
each header keeps the logo, its label and Stop group and Archive group visible.
*Verify:* `CardGrid.test.tsx` stylesheet check and a rendered screenshot.

**A72** (R90) — With two busy, one idle and one waiting agent, a project's tab shows `2` and is
named "Alpha: 2 busy agents"; stopped and archived agents add nothing. When its turns end the count
disappears without a reload. A busy agent in an overflowed project counts on `+n` and in its menu
row. *Verify:* `ActiveProjectNav.test.tsx`.

**A73** (R91) — With a fake runtime, cards show each status in R91 with its time, the task, pipeline
stage or last message, and the command, question or failure when one applies. A quota wait shows its
resume time and no notice; one needing a person keeps the notice. An unknown start shows no duration.
*Verify:* `cardStatus.test.ts`, `AgentCard.test.tsx`, `TestAgentCardProjection`,
`TestStatusSince`, `TestLastUserMessage` and a rendered real-server pass.

**A74** (R92) — A finished turn marks the card New reply after reload and server restart. Opening the
chat on the desktop or a paired phone clears it on both; a reply finishing in a visible chat leaves no
marker, and one finishing in a hidden tab does. An opened report for an older reply does not clear a
newer one. Cancelled and failed turns and upgraded chats show none.
*Verify:* `TestNewReplyMarker`, `TestOpenedRoute`, `useMarkReplyOpened.test.tsx`.

**A75** (R93) — The header counts match the cards, zero counts are absent, and choosing a count shows
only its agents and hides empty groups; the grid returns to all when the last one changes status.
*Verify:* `cardStatus.test.ts`, `ScopedProjectDashboard.test.tsx` and a rendered real-server pass.

**A76** (R94) — Dragging a lower group above the first, moving one by menu and by arrow key, and
sorting produce the expected order after reload and on the phone page; every group is folded during a
drag, and Escape restores the order. A new group appears above Ungrouped, a renamed one keeps its
place, and editing the project's settings keeps the order. A refused save shows an error and the saved order.
*Verify:* `groups.test.ts`, `agentSiblings.test.ts`, `ScopedProjectDashboard.test.tsx`,
`ProjectScreen.test.tsx`, `TestProjectGroupOrder` and a rendered real-server pass.

## 6. Deviations & open decisions

- **Confirmed 2026-10-24 (shipped 2026-10-24):** R80–R82/A61–A63; keep this a small change using
  existing controls and persistence. Project-only annotation/room defaults are FS-13.R34 and
  FS-21.R58; global navigation/search and agent cross-project permissions remain unchanged.

- R72–R76/A54–A57 scope confirmed: all-project suggestions, desktop/phone creation,
  collapsible phone sections, bidirectional membership updates, project-only bulk actions,
  desktop drag and phone picker. Archive preserves conversations and individual Restore.
  Project action API replacement and narrow paired-phone route extension are confirmed; the
  legacy global release API has no compatibility requirement and is removed. Shipped 2026-10-10;
  focused UI/server checks and authenticated desktop/phone browser receipts cover the new controls.

- R65/A47 shipped 2026-10-06 (`components/grid/CardGrid.tsx`, `features/thinktank/`); FS-21 governs room
  creation and the conversation-page behavior.

- **Immediate clone UI.** Clone launches immediately with no confirmation, and a disappeared process
  is surfaced as `done` rather than `error` (R11, R16, A11); reversing either requires an explicit
  feature-spec update plus a confirmation or changed process-exit semantics.
- **Context-menu items are all wired.** The Phase-2 tech spec specced Switch runtime / Clone / Move
  to group as visible-but-disabled stubs (tooltips "Available in Phase 3/6"). Phase 6 shipped, so
  current truth is that every menu item is functional; the stubbing described in the tech spec is
  superseded history, not current behavior.
- **`budget_exceeded` notification type.** It shares the notification pipeline and the per-type mute
  list surfaced here, but its emission and meaning are owned by FS-06 (coordination); this spec only
  governs its display and mute in the notification surface.
- ⚠ unverified: the "~1s" freshness bound (R9, A1) is an interactive/manual observation (J3/J5) —
  no automated timing assertion pins it; it is gated behind the credential-limited live E2E journeys
  (credential-gated acceptance).
- **Confirmed project-first boundary.** R29–R36 retain configured projects at the home level,
  surface non-archived agents under an unavailable-project card, and keep the current shared card-
  layout preferences. Independent per-project order, density, and collapsed-group preferences are
  excluded from this change. Archive is project-based; project archival is warning-confirmed, while
  individual agent archive stops and archives immediately without confirmation.
- **Confirmed active-project shell boundary.** R54 uses `running` as the sole activity test,
  excludes unavailable project configurations, retains the current project only across its last
  agent stopping, and uses title/id alphabetical order with a `+n` overflow. It adds no pinning,
  recency tracking, activity ranking, or project-specific persistence. R90 later added the busy
  count, which this boundary originally excluded.

- **Confirmed grid-stability and legibility boundary.** R55–R59 keep expansion in place and change
  only what the reported experience named: the pane's track span, an explicit collapse control, one
  **Collapse all**, a wrapped smaller card name, and the context meter's move onto the expanded
  card. Card minimum height, column count, gap, and the density control keep their shipped values —
  making cards larger was considered and declined. Panes are not moved out of the grid into a
  separate region, expansion gains no keyboard collapse binding beyond the control's own focus,
  **Collapse all** gains no expand-all counterpart and no confirmation, and nothing here changes
  grouping, running-first placement, drag behavior, the four-pane cap, pane persistence, or any
  server surface.

- **Confirmed automatic-open boundary.** R61 opens a pane on exactly one transition — a chat
  agent newly entering `waiting_input` — and adds nothing else. It has no preference to disable it,
  no automatic close after the request is answered, no automatic expansion of a collapsed group
  section, no sound or focus change, and no automatic open for `done`, `error`, mail, budget, or
  pipeline events. Eviction of the least-recently-used pane was chosen over skipping the expansion
  when four panes are already open, so an automatic open can close a pane the person had open;
  R48's draft retention is what makes that recoverable.

## 7. Traceability

- **Grid & cards:** `ui/src/components/grid/CardGrid.tsx`, `AgentCard.tsx`, `StateBadge.tsx`,
  `ContextBar.tsx`, `CardContextMenu.tsx`, `DensityControl.tsx`, `EmptyState.tsx`.
- **Project cards and scoped routes:** `ui/src/features/dashboard/ProjectDashboard.tsx` (project
  cards, context menus, and the New project button/background-menu create modal reusing
  `ui/src/features/settings/ProjectForm.tsx` and `useCreateProject`); archive catalog updates in
  `ui/src/features/archive/ArchivePage.tsx`.
- **Stores:** `ui/src/store/agentStore.ts` (upsert/hydrate/remove/order), `uiStore.ts` (density,
  groupLayout, toasts, context menu), `transcriptStore.ts` (last-line fallback source).
- **SSE + notifications dispatch:** `ui/src/api/sse.ts` (`onStateUpdate`, `onNotification`),
  `ui/src/components/shell/NotificationCenter.tsx`, `ui/src/features/settings/NotificationsEditor.tsx`.
- **Server:** `internal/bus/bus.go` (`state_update`, notification emission on transition),
  `internal/state/manager.go` (effective-state recompute, tombstones),
  `internal/server/handlers.go` (`GET/PUT /api/layout`, `pruneStaleRunning`, release group).
- **Key regression tests:** `TestStateUpdateEmitsNotificationOnTransition`,
  `TestPublishDropsOldestForSlowSubscriber`, `TestManagerRecomputeRunningFalseAndRemovalTombstone`,
  `TestPruneStaleRunning`, `TestReleaseGroupStopsMembers`, `TestPutLayoutValidatesAndPersists`;
  UI: `agentStore.test.ts`, `sse.test.ts`, `CardContextMenu.test.tsx`, `NotificationsEditor.test.tsx`,
  `NotificationCenter.test.tsx`, `ProjectDashboard.test.tsx` (project cards, context menus, and the
  New project create modal — A22/A24), `CardGrid.test.tsx` (running-first placement, the sortable
  registry order, and same-block/cross-block drop behavior — A28).
- **Grid stability and legibility:** R55–R59 and A37–A41 are shipped; their evidence is
  named there and in TS-08.R45–R48 and FS-12.R40.
- **Automatic pane opening:** R61 and A43 are shipped; their architecture is TS-08.R49, and R51
  records the one clause they supersede. The stated limit stands: a pane opens only while a card
  grid is mounted to observe the transition, so an agent that starts waiting while the person is on
  another route shows R3's badge when they arrive, not an opened pane.
