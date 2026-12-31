import { DndContext, pointerWithin, rectIntersection, useDroppable, type DragEndEvent, type DragOverEvent } from "@dnd-kit/core";
import { SortableContext, arrayMove, rectSortingStrategy } from "@dnd-kit/sortable";
import { useEffect, useMemo, useRef, useState, type ComponentProps, type KeyboardEvent, type ReactNode, type Ref } from "react";
import { createPortal } from "react-dom";
import { Link, useNavigate } from "react-router-dom";
import { agentConversationPath } from "../../lib/agentConversation";
import { getLayout, putLayout, updateAgentIdentity } from "../../api/client";
import type { AgentState, AgentStatus } from "../../api/types";
import { useAgentStore } from "../../store/agentStore";
import { groupCollapsed, useUiStore } from "../../store/uiStore";
import { AgentCard } from "./AgentCard";
import { placeSideChats } from "../../features/sideChat/placement";
import { CardContextMenu } from "./CardContextMenu";
import { DensityMenu } from "./DensityMenu";
import { DashboardChatPane } from "./DashboardChatPane";
import { EmptyState } from "./EmptyState";
import { useGroupReorder } from "./useGroupReorder";
import { NewAgentModal } from "../../features/launch/NewAgentModal";
import { ThinkTankSetupDialog } from "../../features/thinktank/ThinkTankSetupDialog";
import { useProjects, useRoles } from "../../api/config";
import { projectTitle as projectTitleFor } from "../../lib/labels";
import { ProjectChatSearch, ProjectChatSearchButton } from "../../features/dashboard/ProjectChatSearch";
import { personaIdentityLabel } from "../../lib/personas";
import { agentStateSummary, countNoun } from "../../lib/agentStateCounts";
import { cardFilterCounts, matchesCardFilter, type CardFilter } from "../../lib/cardStatus";
import { useTasks } from "../../api/tasks";
import { useSchedules } from "../../api/schedules";
import { scheduleNeedsAttention } from "../../schemas/schedule";
import { needsAttention } from "../../features/tasks/taskWork";
import { Button, IconButton, PageHeader, VisuallyHidden } from "../ui";
import { UNGROUPED_KEY, groupAgents, mostRecentMessageFirst, orderedCardIDs, ungroupedLabel } from "../../lib/groups";
import { useGroupActions } from "../groups/GroupActions";
import { RenameGroupDialog } from "../groups/RenameGroupDialog";
import { projectGroupLabels } from "../ui/GroupPicker";
import { CollapseAllIcon, FileIcon, GripIcon, RoomIcon } from "../ui/icons";

const NO_ORDER: string[] = [];

// projectID scopes which agents the grid shows; fixedProject locks New Agent to a
// launch target and hides its project picker. They are separate because a scoped
// route can show a project's live agents while that project is NOT a current
// catalog member (deleted/hand-removed): fixing the launch to it would hide the
// picker and every launch would be rejected as `unknown project` (FS-02.R43/A25,
// INV §10). The caller passes fixedProject only for an active catalog member.
/** TaskAttentionLink is the dashboard's one task-shaped element: how many tasks
 *  in view need a person, opening the Tasks view (FS-02.R44). The card grid
 *  itself gains no task object — an armed task has no agent and so no card. */
function TaskAttentionLink({ projectID }: { projectID?: string }) {
  const { data: tasks, isError: tasksError } = useTasks(projectID);
  const { data: schedules, isError: schedulesError } = useSchedules(projectID);
  // A failed read with nothing cached is unavailable, never zero; a failed refresh keeps the cached count marked stale.
  const unavailable = (tasksError && !tasks) || (schedulesError && !schedules);
  const stale = !unavailable && (tasksError || schedulesError);
  // A schedule that paused itself counts like parked work (FS-16.R57).
  const count = (tasks ?? []).filter((task) => needsAttention(task)).length
    + (schedules ?? []).filter(scheduleNeedsAttention).length;
  // Nothing needing attention shows nothing; an unavailable or stale count still shows.
  if (!projectID || (count === 0 && !unavailable && !stale)) return null;
  return (
    <Link className="task-attention-link" to={`/tasks?project=${encodeURIComponent(projectID)}`}>
      {unavailable ? "Task attention unavailable" : `${count} task${count === 1 ? "" : "s"} ${count === 1 ? "needs" : "need"} attention${stale ? " (may be stale)" : ""}`}
    </Link>
  );
}

/** The project header's counts, each a filter for the grid below (FS-02.R93). */
function ProjectStatusCounts({ counts, total, filter, onFilter }: { counts: ReturnType<typeof cardFilterCounts>; total: number; filter: CardFilter | null; onFilter: (filter: CardFilter | null) => void }) {
  return (
    <span className="grid-toolbar-summary" data-slot="summary" role="group" aria-label="Filter agents by status">
      {counts.map((entry) => (
        <button key={entry.filter} type="button" className="status-count" data-status={entry.filter} aria-pressed={filter === entry.filter} onClick={() => onFilter(filter === entry.filter ? null : entry.filter)}>
          <span className="status-count-dot" aria-hidden="true" /><strong>{entry.count}</strong> {entry.label}
        </button>
      ))}
      {filter ? <button type="button" className="status-count status-count-all" onClick={() => onFilter(null)}>Show all {total}</button> : <span>{countNoun(total, "agent")}</span>}
    </span>
  );
}

/** The scoped project page's own header actions: Files beside New agent, the rest under More (FS-02.R85). */
export type ProjectHeaderActions = {
  files?: { open: () => void; ref?: Ref<HTMLButtonElement> };
  /** The project's Follow-ups with their open count (FS-23.R1). */
  followUps?: { open: () => void; ref?: Ref<HTMLButtonElement>; count: number };
};

/** Lets the scoped project page's background menu run the same openers as the header buttons. */
export type CardGridOpeners = { newAgent: (group?: string) => void; thinkTank: () => void; renameGroup: (group: string) => void; groupOrder: { moves: (group: string) => GroupMoves | null; move: (group: string, by: number) => void; sort: () => void } };

/** What a named group's header menu can do now; null where ordering is unavailable (FS-02.R94). */
export type GroupMoves = { up: boolean; down: boolean; sort: boolean };

export function CardGrid({ projectID, projectTitle, fixedProject, openersRef, projectActions, hasRooms = false }: { projectID?: string; projectTitle?: string; fixedProject?: string; openersRef?: { current: CardGridOpeners | null }; projectActions?: ProjectHeaderActions; hasRooms?: boolean } = {}) {
  const navigate = useNavigate();
  const agents = useAgentStore((state) => state.agents);
  const agentsObserved = useAgentStore((state) => state.observed);
  const agentsHydrated = useAgentStore((state) => state.hydrated);
  const agentsHydrating = useAgentStore((state) => state.hydrating);
  const order = useAgentStore((state) => state.order);
  const setOrder = useAgentStore((state) => state.setOrder);
  const density = useUiStore((state) => state.density);
  const setDensity = useUiStore((state) => state.setDensity);
  const groupLayout = useUiStore((state) => state.groupLayout);
  const projectGroupLayout = useUiStore((state) => state.projectGroupLayout);
  const setGroupLayout = useUiStore((state) => state.setGroupLayout);
  const toggleGroupCollapsed = useUiStore((state) => state.toggleGroupCollapsed);
  const pushError = useUiStore((state) => state.pushError);
  const [showNewAgent, setShowNewAgent] = useState(false);
  const [initialGroup, setInitialGroup] = useState("");
  const [showThinkTank, setShowThinkTank] = useState(false);
  const [renamingGroup, setRenamingGroup] = useState<string | null>(null);
  // FS-05.R55: the project whose search dialog is open. A different project reads closed, and the
  // one owner below keeps the query while the header remounts between empty and populated grids.
  const [searchingProject, setSearchingProject] = useState<string | null>(null);
  const searchButtonRef = useRef<HTMLButtonElement>(null);
  const groupOrderRef = useRef<CardGridOpeners["groupOrder"]>({ moves: () => null, move: () => undefined, sort: () => undefined });
  useEffect(() => {
    if (!openersRef) return;
    openersRef.current = { newAgent: (group = "") => { setInitialGroup(group); setShowNewAgent(true); }, thinkTank: () => setShowThinkTank(true), renameGroup: setRenamingGroup, groupOrder: groupOrderRef.current };
    return () => { openersRef.current = null; };
  }, [openersRef]);
  const groupActions = useGroupActions({ project: projectID, projectTitle });
  const [moving, setMoving] = useState(false);
  const movingRef = useRef(false);
  const [dropGroup, setDropGroup] = useState<string | null>(null);
  const [dragging, setDragging] = useState(false);
  const [expanded, setExpanded] = useState<string[]>([]);
  const [layoutLoaded, setLayoutLoaded] = useState(false);
  const [refusedDrop, setRefusedDrop] = useState(false);
  const projects = useProjects();
  // FS-02.R94: only a configured, active project keeps a group order.
  const orderable = Boolean(fixedProject && !projects.data?.[fixedProject]?.archived);
  const reorder = useGroupReorder(fixedProject, (projectID && projects.data?.[projectID]?.group_order) || NO_ORDER);

  const loaded = useRef(false);
  // The layout last read or written, serialized. Applying a load re-renders with the
  // values just read, and a save of those is a write nobody asked for (FS-02.R78), so
  // only a layout that differs from it is saved.
  const stored = useRef<string | null>(null);
  const pendingSave = useRef<(() => void) | null>(null);

  // A failed read is reported and still arms saving: leaving `loaded` false swallowed
  // the error and silently disabled layout persistence for the whole session, so every
  // later expand, reorder, density, or collapse was lost with nothing on screen saying
  // so (INV §7/§8).
  useEffect(() => {
    void getLayout()
      .then((layout) => {
        const next = { order: layout.order ?? [], density: layout.density, groups: layout.groups ?? {}, projectGroups: layout.projectGroups ?? {}, expanded: (layout.expanded ?? []).slice(0, 4) };
        setOrder(next.order);
        setDensity(next.density);
        setGroupLayout(next.groups, next.projectGroups);
        setExpanded(next.expanded);
        stored.current = JSON.stringify(next);
        loaded.current = true;
        setLayoutLoaded(true);
      })
      .catch((err: unknown) => {
        loaded.current = true;
        setLayoutLoaded(true);
        pushError("Loading layout failed", err instanceof Error ? err.message : String(err));
      });
  }, [pushError, setDensity, setGroupLayout, setOrder]);

  useEffect(() => {
    pendingSave.current = null;
    if (!loaded.current) return;
    const layout = { order, density, groups: groupLayout, projectGroups: projectGroupLayout, expanded };
    const serialized = JSON.stringify(layout);
    if (serialized === stored.current) return;
    const save = () => {
      pendingSave.current = null;
      stored.current = serialized;
      putLayout(layout).catch((err: unknown) =>
        pushError("Saving layout failed", err instanceof Error ? err.message : String(err)),
      );
    };
    pendingSave.current = save;
    const handle = window.setTimeout(save, 400);
    return () => window.clearTimeout(handle);
  }, [density, expanded, groupLayout, order, projectGroupLayout, pushError]);

  // Dependency changes keep debouncing; leaving the grid flushes its last
  // unsaved choice. The API orders this write before the next grid's read.
  useEffect(() => () => { pendingSave.current?.(); }, []);

  useEffect(() => {
    if (!agentsHydrated) return;
    setExpanded((current) => {
      const next = current.filter((id) => agents[id] && !agents[id].archived);
      return next.length === current.length ? current : next;
    });
  }, [agents, agentsHydrated, expanded]);

  const globalIds = useMemo(() => orderedCardIDs(agents, order), [agents, order]);

  const ids = useMemo(
    () => globalIds.filter((id) => !projectID || agents[id].project === projectID),
    [agents, globalIds, projectID],
  );

  // FS-02.R93: the project header counts the agents the grid shows by what they need,
  // and each count filters the grid. A filter whose last agent moved on shows everyone.
  const shown = useMemo(() => projectID ? ids.map((id) => agents[id]).filter((agent) => agent && !agent.archived) : [], [agents, ids, projectID]);
  const statusCounts = useMemo(() => cardFilterCounts(shown), [shown]);
  const [chosenFilter, setChosenFilter] = useState<{ project?: string; filter: CardFilter } | null>(null);
  const filter = chosenFilter && chosenFilter.project === projectID && statusCounts.some((entry) => entry.filter === chosenFilter.filter) ? chosenFilter.filter : null;
  useEffect(() => { if (chosenFilter && !filter) setChosenFilter(null); }, [chosenFilter, filter]);
  const projectSearchButton = projectID && <ProjectChatSearchButton ref={searchButtonRef} onOpen={() => setSearchingProject(projectID)} />;

  const grouped = useMemo(() => {
    const groups = groupAgents(ids.map((id) => agents[id]).filter(Boolean), (a, b) =>
      Number(b.running) - Number(a.running) || (a.running ? 0 : mostRecentMessageFirst(a, b)), reorder.order);
    if (filter) return groups.filter((group) => group.agents.some((agent) => matchesCardFilter(agent, filter)));
    // Clearing membership remains reachable by drag even when everyone is grouped.
    if (dragging && !groups.some((group) => group.key === "_ungrouped")) groups.push({ key: "_ungrouped", label: ungroupedLabel(groups.map((group) => group.key)), agents: [] });
    return groups;
  }, [agents, ids, dragging, filter, reorder.order]);

  const namedGroups = grouped.filter((group) => group.key !== UNGROUPED_KEY).map((group) => group.key);
  const renderedGroups = useMemo(() => grouped.map((group) => {
    const { roots, children } = placeSideChats(group.agents);
    return { group, children, roots: filter ? roots.filter((agent) => [agent, ...(children.get(agent.agent_id) ?? [])].some((one) => matchesCardFilter(one, filter))) : roots };
  }), [grouped, filter]);
  const canReorder = orderable && !filter && namedGroups.length > 1;
  Object.assign(groupOrderRef.current, {
    moves: (group: string) => canReorder ? { up: namedGroups.indexOf(group) > 0, down: namedGroups.indexOf(group) < namedGroups.length - 1, sort: reorder.order.length > 0 } : null,
    move: reorder.move,
    sort: reorder.sort,
  });

  // FS-02.R61 — a chat agent that newly enters `waiting_input` opens its own pane, so a
  // conversation stopped for an approval is in front of the person instead of behind a
  // badge. Eligibility reuses the set the grid already renders: `grouped` is scoped to
  // this project, a collapsed section (R18) renders no cards and so opens none — a pane
  // nobody can see would spend one of R48's four slots and evict a visible one — and a
  // terminal agent has no pane to open (R46). No second copy of what is on screen.
  const openableIDs = useMemo(
    () => new Set(
      renderedGroups
        .filter(({ group }) => !groupCollapsed({ groupLayout, projectGroupLayout }, group.key, projectID))
        .flatMap(({ roots }) => roots)
        .filter((agent) => agent.interface === "chat")
        .map((agent) => agent.agent_id),
    ),
    [renderedGroups, groupLayout, projectGroupLayout, projectID],
  );

  // The transition is read from the durable `state` every `state_update` carries, not
  // from the `notification` event the bus emits for the same moment: NotificationsEditor's
  // per-type mute list filters that stream, so muting a toast would silently disable an
  // unrelated layout behaviour, and the server emits it once and never replays it, so a
  // reconnecting tab would see nothing (TS-08.R49).
  //
  // The record below is state derived from the connection, so it is reseeded rather than
  // fired on every boundary crossing (INV §1): while the store is hydrating, and until it
  // has hydrated once and the layout read has settled, the effect only writes what it
  // observed. Saved collapsed-group preferences are unknown before that read. That makes R61's
  // "newly observed" rule true instead of aspirational — a first load, a reload, a
  // reconnect, and an agent first seen already waiting all open nothing. It lives here,
  // beside `expanded`, so the previous state exists in exactly one place and `agentStore`
  // keeps its single-writer role (INV §2); it is created and discarded with the mounted
  // grid, which is the mechanism behind R61's limit that a pane opens only while a grid is
  // on screen to observe the transition.
  const lastObservedState = useRef(new Map<string, AgentStatus>());
  useEffect(() => {
    const observed = lastObservedState.current;
    const settled = agentsHydrated && !agentsHydrating && layoutLoaded;
    const opening: string[] = [];
    for (const agent of Object.values(agents)) {
      const previous = observed.get(agent.agent_id);
      observed.set(agent.agent_id, agent.state);
      if (!settled || previous === undefined || previous === "waiting_input") continue;
      if (agent.state === "waiting_input" && openableIDs.has(agent.agent_id)) opening.push(agent.agent_id);
    }
    for (const id of [...observed.keys()]) if (!agents[id]) observed.delete(id);
    if (opening.length === 0) return;
    // Transitions React committed together are ordered by when this client applied them,
    // so "the last four" is the four that transitioned last rather than whichever order
    // the agent record happens to enumerate (R61, TS-08.R49). The server time they carry
    // cannot order them: `updated_at` is a millisecond wall clock, a burst shares one
    // value, and a stable sort over a tie falls back to enumeration order.
    opening.sort((a, b) => agentsObserved[a] - agentsObserved[b]);
    // One state update for the whole batch, through the same append-and-cap a click
    // takes, so the cap, its least-recently-used eviction, and the persisted list cannot
    // drift from the manual path (INV §2, §10).
    setExpanded((current) => opening.reduce(expandPane, current));
  }, [agents, agentsObserved, agentsHydrated, agentsHydrating, layoutLoaded, openableIDs]);

  // dnd-kit derives sortable indices and measured-rect transforms from the items
  // each SortableContext is handed, so a drag's live preview is only as correct as
  // that list. One list spanning both blocks let a drag near the running/stopped
  // boundary shift cards on the other side of it, which FS-02.R45/A28 forbid — the
  // cross-block drop was refused at drop time, after the preview had already moved
  // them. Each block therefore gets its own context, in the order its cards render.
  // Expanded ids stay in their block's list: they are already `disabled` through
  // useSortable, but an expanded pane still mounts a sortable node and still spans
  // one column, so omitting it would make every neighbour's preview transform
  // compute over a layout that is not on screen (FS-02.R47, INV §1).
  const blockIDs = (agents: AgentState[], running: boolean) =>
    agents.filter((agent) => agent.running === running).map((agent) => agent.agent_id);

  const toggleExpanded = (agentId: string) => {
    setExpanded((current) => current.includes(agentId)
      ? current.filter((id) => id !== agentId)
      : expandPane(current, agentId));
  };

  const hasExpandedOnGrid = expanded.some((id) => openableIDs.has(id));
  const collapseAll = () => {
    const gridIDs = new Set(ids);
    setExpanded((current) => current.filter((id) => !gridIDs.has(id)));
  };

  const markExpandedUsed = (agentId: string) => {
    setExpanded((current) => current.includes(agentId)
      ? [...current.filter((id) => id !== agentId), agentId]
      : current);
  };

  const cyclePaneFocus = (event: KeyboardEvent<HTMLDivElement>) => {
    if (!event.ctrlKey || !event.altKey || (event.key !== "ArrowDown" && event.key !== "ArrowUp")) return;
    if ((event.target as Element).closest(".composer")?.querySelector(".composer-picker")) return;
    // Bound at the grid container, not at one group section: FS-02.R48's cap of
    // four is a whole-grid cap and R50 orders "the panes as displayed", so one
    // pane in each of two task groups (R18) must still cycle between them.
    const grid = event.currentTarget;
    const panes = [...grid.querySelectorAll<HTMLElement>("[data-agent-pane]")];
    if (panes.length < 2) return;
    const current = panes.findIndex((pane) => pane.contains(document.activeElement));
    const direction = event.key === "ArrowDown" ? 1 : -1;
    const target = panes[(current < 0 ? (direction > 0 ? 0 : panes.length - 1) : current + direction + panes.length) % panes.length];
    const composer = target.querySelector<HTMLTextAreaElement>(".composer textarea");
    if (!composer) return;
    event.preventDefault();
    composer.focus({ preventScroll: true });
    target.scrollIntoView({ block: "nearest" });
    composer.closest(".dashboard-chat-composer")?.scrollIntoView({ block: "nearest" });
  };

  // dnd-kit refuses a cross-block drop only when the pointer is released, so the card
  // followed the pointer into the other block and then snapped home with nothing said.
  // Marking the refusal while the drag is still in flight states it before the release
  // without interrupting the drag (FS-02.R53).
  const onDragOver = ({ active, over }: DragOverEvent) => {
    const destination = destinationGroup(over ? String(over.id) : null);
    const source = agents[String(active.id)];
    const crossGroup = !!source && destination !== null && destination !== (source.group?.trim() || "_ungrouped");
    setDropGroup(crossGroup ? destination : null);
    setRefusedDrop(!!source && !!over && active.id !== over.id && !crossGroup && !!agents[String(over.id)] && (!source.running || source.running !== agents[String(over.id)].running));
  };

  const destinationGroup = (id: string | null) => {
    if (id === null) return null;
    if (id.startsWith("group:")) return id.slice(6);
    return agents[id] ? agents[id].group?.trim() || "_ungrouped" : null;
  };

  const onDragEnd = (event: DragEndEvent) => {
    setDragging(false);
    setRefusedDrop(false);
    setDropGroup(null);
    if (!event.over || event.active.id === event.over.id) return;
    const activeID = String(event.active.id);
    const overID = String(event.over.id);
    const destination = destinationGroup(overID);
    const source = agents[activeID];
    if (!source || expanded.includes(activeID) || movingRef.current) return;
    if (destination !== null && destination !== (source.group?.trim() || "_ungrouped")) {
      movingRef.current = true;
      setMoving(true);
      void updateAgentIdentity(activeID, { group: destination === "_ungrouped" ? "" : destination })
        .catch((err: unknown) => pushError("Moving agent failed", err instanceof Error ? err.message : String(err)))
        .finally(() => { movingRef.current = false; setMoving(false); });
      return;
    }
    if (!agents[overID]) return;
    // Manual order cannot override running-first or stopped-message recency (FS-02.R45).
    if (!source.running || source.running !== agents[overID]?.running) return;
    const oldIndex = ids.indexOf(activeID);
    const newIndex = ids.indexOf(overID);
    // The flat manual order stays the source for the move, so a same-block drag commits
    // exactly the order it committed before the split existed (FS-02.R12/R14).
    const reordered = arrayMove(ids, oldIndex, newIndex);
    if (!projectID) {
      setOrder(reordered);
      return;
    }
    setOrder(mergeScopedOrder(globalIds, ids, reordered));
  };

  // Think Tank starts from an active scoped project only; fixedProject is set
  // only for a current, non-archived project (FS-02.R65).
  const thinkTankAction = fixedProject && !projects.data?.[fixedProject]?.archived
    ? <Button type="button" onClick={() => setShowThinkTank(true)}>Think Tank</Button>
    : null;
  // FS-02.R85: the project header leads with its two main actions at the end of
  // the row; attention, Think Tank and grid layout sit quieter before them. There
  // is no More menu (R88).
  const filesButton = projectActions?.files && (
    <>
      <Button ref={projectActions.files.ref} type="button" className="grid-toolbar-main" onClick={projectActions.files.open}><FileIcon />Files</Button>
      {projectActions.followUps && (
        <Button ref={projectActions.followUps.ref} type="button" className="grid-toolbar-main" onClick={projectActions.followUps.open}
          aria-label={`Follow-ups, ${projectActions.followUps.count} open`}>Follow-ups<span className="follow-ups-badge">{projectActions.followUps.count}</span></Button>
      )}
    </>
  );
  const toolbarThinkTank = thinkTankAction && <Button variant="ghost" type="button" onClick={() => setShowThinkTank(true)}><RoomIcon />Think Tank</Button>;
  const toolbarActions = (main: ReactNode, secondary: ReactNode) => (
    <>
      <div className="grid-toolbar-secondary">{secondary}</div>
      {main && <><span className="grid-toolbar-divider" aria-hidden="true" /><div className="grid-toolbar-main-group">{main}</div></>}
    </>
  );

  const body =
    ids.length === 0 ? (
		<>
			{projectID && <PageHeader className="grid-toolbar" title={projectTitle ?? ""} actions={toolbarActions(filesButton, <>{projectSearchButton}<TaskAttentionLink projectID={projectID} /></>)} />}
			<EmptyState onNewAgent={() => setShowNewAgent(true)} actions={thinkTankAction} compact={Boolean(projectID && hasRooms)} />
		</>
    ) : (
      <section className="grid-view" data-ui="dashboard">
      <PageHeader
        className="grid-toolbar"
        title={projectTitle ?? "Agents"}
        titleAccessory={shown.length ? <ProjectStatusCounts counts={statusCounts} total={shown.length} filter={filter} onFilter={(next) => setChosenFilter(next && { project: projectID, filter: next })} /> : undefined}
        actions={toolbarActions(
          <>{filesButton}<Button variant="primary" type="button" className="grid-toolbar-main" onClick={() => setShowNewAgent(true)}>New agent</Button></>,
          <>{projectSearchButton}<TaskAttentionLink projectID={projectID} />{toolbarThinkTank}{hasExpandedOnGrid && <IconButton type="button" aria-label="Collapse all" title="Collapse all" onClick={collapseAll}><CollapseAllIcon /></IconButton>}<DensityMenu /></>,
        )}
        data-slot="header"
      />
      <DndContext collisionDetection={(args) => args.pointerCoordinates ? pointerWithin(args) : rectIntersection(args)} onDragStart={() => setDragging(true)} onDragEnd={onDragEnd} onDragOver={onDragOver} onDragCancel={() => { setDragging(false); setRefusedDrop(false); setDropGroup(null); }}>
          <div ref={reorder.stack} className={`group-stack${reorder.held ? " group-stack-folded" : ""}`} data-slot="groups" data-drop={refusedDrop ? "refused" : undefined} onKeyDown={cyclePaneFocus}>
            {renderedGroups.map(({ group, roots, children }) => {
              const collapsed = groupCollapsed({ groupLayout, projectGroupLayout }, group.key, projectID);
              return (
                <GroupDropSection group={group.key} disabled={moving} key={group.key}>
                <section className={`agent-group${dropGroup === group.key ? " agent-group-drop" : ""}${reorder.held?.key === group.key ? " agent-group-slot" : ""}`} data-ui="agent-group" data-agent-group={group.key} data-state={collapsed ? "collapsed" : "expanded"} aria-label={`Group ${group.label}`}>
                  <header className="agent-group-header" data-slot="header">
                    {canReorder && group.key !== UNGROUPED_KEY && <button type="button" className="drag-handle group-grip" aria-label={`Reorder group ${group.label}`} aria-keyshortcuts="ArrowUp ArrowDown" title="Drag to reorder, or use the up and down arrow keys" {...reorder.gripProps(group.key)}><GripIcon /></button>}
                    <button type="button" className="ad-button-icon" onClick={() => toggleGroupCollapsed(group.key, projectID)} aria-expanded={!collapsed}>
                      {collapsed ? ">" : "v"}
                    </button>
                    <GroupHeading group={group} />
                    {projectID && group.agents.length > 0 && (
                      <>
                        <button type="button" className="group-release ad-button-danger" disabled={groupActions.pending || !group.agents.some((agent) => agent.running)} onClick={() => groupActions.open("stop", group, group.agents)}>Stop group</button>
                        <button type="button" className="ad-button-danger" disabled={groupActions.pending} onClick={() => groupActions.open("archive", group, group.agents)}>Archive group</button>
                      </>
                    )}
                  </header>
                  {!collapsed && (
                    <div className="card-grid" data-slot="grid" style={{ gridTemplateColumns: `repeat(${density.perRow}, minmax(0, 1fr))`, gap: density.gap }}>
                      {[true, false].map((running) => (
                        // SortableContext renders no element of its own, so the cards
                        // below stay direct children of the grid track.
                        <SortableContext key={running ? "running" : "stopped"} items={blockIDs(roots, running)} strategy={running ? rectSortingStrategy : () => null}>
                          {roots.filter((agent) => agent.running === running).map((agent) => (
                            <LiveAgentCard
                              key={agent.agent_id}
                              agent={agent}
                              sideChats={children.get(agent.agent_id)}
                              projectTitle={projectTitleFor(projects.data, agent.project)}
                              showProject={!projectID}
                              reorderable={!filter}
                              expanded={expanded.includes(agent.agent_id)}
                              onToggle={() => toggleExpanded(agent.agent_id)}
                              onUse={() => markExpandedUsed(agent.agent_id)}
                            />
                          ))}
                        </SortableContext>
                      ))}
                    </div>
                  )}
                </section>
                </GroupDropSection>
              );
            })}
          </div>
      </DndContext>
      <VisuallyHidden role="status">{reorder.status}</VisuallyHidden>
      {reorder.held && createPortal(
        <div ref={reorder.heldNode} className="agent-group-held agent-group-header" style={{ left: reorder.held.left, width: reorder.held.width }} aria-hidden="true">
          <GripIcon />
          {grouped.filter((group) => group.key === reorder.held?.key).map((group) => <GroupHeading key={group.key} group={group} />)}
        </div>,
        document.body,
      )}
      <CardContextMenu />
    </section>
    );

  // The NewAgentModal is kept at a stable position in the returned tree (always
  // the second child of this fragment) so it is NOT remounted when `body` flips
  // between the empty and populated branches. A remount during the 0→1 launch
  // transition would unmount the open modal mid-mutation, so its
  // onSuccess→onClose would never fire and the overlay would stay stuck.
  return (
    <>
      {body}
      {projectID && <ProjectChatSearch key={projectID} project={projectID} projectTitle={projectTitle} open={searchingProject === projectID} onOpenChange={(open) => setSearchingProject(open ? projectID : null)} returnFocusRef={searchButtonRef} />}
      <NewAgentModal open={showNewAgent} onClose={() => { setShowNewAgent(false); setInitialGroup(""); }} fixedProject={fixedProject} projectDashboard={!!fixedProject} initialGroup={initialGroup} onLaunched={(id) => navigate(agentConversationPath(id))} />
      {fixedProject && <ThinkTankSetupDialog open={showThinkTank} onClose={() => setShowThinkTank(false)} originProject={fixedProject} />}
      {groupActions.feedback}
      {projectID && renamingGroup && <RenameGroupDialog key={renamingGroup} project={projectID} group={renamingGroup} groups={projectGroupLabels(agents, projectID)} onClose={() => setRenamingGroup(null)} />}
    </>
  );
}

/** expandPane appends an id under FS-02.R48's cap of four expanded panes, evicting the
 *  least-recently-used entry at the head. A person's click and R61's automatic opening
 *  both go through it, so neither can grow its own cap or recency rule (INV §2). */
function expandPane(current: string[], agentId: string) {
  return current.includes(agentId) ? current : [...current, agentId].slice(-4);
}

export function mergeScopedOrder(globalIDs: string[], scopedIDs: string[], reorderedScopedIDs: string[]) {
  const scoped = new Set(scopedIDs);
  let nextScopedID = 0;
  return globalIDs.map((id) => (scoped.has(id) ? reorderedScopedIDs[nextScopedID++] : id));
}

function GroupHeading({ group }: { group: ReturnType<typeof groupAgents>[number] }) {
  return <>
    <strong title={group.label}>{group.label}</strong>
    <span data-slot="summary">{countNoun(group.agents.length, "agent")}</span>
    <span data-slot="summary">{agentStateSummary(group.agents)}</span>
  </>;
}

function GroupDropSection({ group, disabled, children }: { group: string; disabled: boolean; children: React.ReactNode }) {
  const { setNodeRef } = useDroppable({ id: `group:${group}`, disabled });
  return <div ref={setNodeRef}>{children}</div>;
}

function LiveAgentCard(props: ComponentProps<typeof AgentCard>) {
  const { data: roles } = useRoles();
  return <AgentCard {...props} roleLabel={personaIdentityLabel(props.agent.role, roles?.[props.agent.role])}>{props.expanded ? <DashboardChatPane agent={props.agent} /> : null}</AgentCard>;
}
