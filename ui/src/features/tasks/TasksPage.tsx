import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { useQueries } from "@tanstack/react-query";
import { Badge, Button, PageHeader } from "../../components/ui";
import { useProjects, useRoles } from "../../api/config";
import { UNAVAILABLE_AGENT, projectTitle } from "../../lib/labels";
import { personaIdentityLabel } from "../../lib/personas";
import { limitConcurrency, taskListOptions, useCancelTask, useDeleteTask, useRetryTask } from "../../api/tasks";
import { usePipelineRun } from "../../api/pipelines";
import { scheduleListOptions } from "../../api/schedules";
import { scheduleNeedsAttention, type Schedule } from "../../schemas/schedule";
import type { Task } from "../../schemas/task";
import { taskActions } from "../../schemas/task";
import { useAgentStore } from "../../store/agentStore";
import { CreateTaskForm, FireSignalForm, RearmForm, RecordResultForm, errorMessage } from "./taskForms";
import { ScheduleForm, ScheduleList } from "./scheduleForms";
import {
  needsAttention, projectWork, rowVisibility, startTimeLabel, taskReason, taskStatus,
  type DescendantSummary, type HiddenBy, type ProjectWork, type RowVisibility, type TaskLink, type WorkGroup, type WorkRow,
} from "./taskWork";
import { collapsedIdsForProject, pruneProject, setCollapsed } from "./collapseStore";

export { needsAttention };

/** Project task reads this page may have in flight at once (TS-08.R82). */
const projectReads = limitConcurrency(4);

const ALL = "";

function plural(count: number, word: string) {
  return `${count} ${word}${count === 1 ? "" : "s"}`;
}

/** AgentLabel names an agent through the live identity store, falling back to its
 *  stable id; only a live, unarchived agent gets a chat link (FS-16.R44). */
function AgentLabel({ id }: { id: string }) {
  const agent = useAgentStore((state) => state.agents[id]);
  if (!agent) return <span className="task-agent-unavailable">{UNAVAILABLE_AGENT}</span>;
  if (agent.archived) return <span>{agent.name} <Badge>archived</Badge></span>;
  return <Link to={`/agent/${encodeURIComponent(id)}`}>{agent.name}</Link>;
}

function Creator({ task }: { task: Task }) {
  if (task.created_by_kind === "agent" && task.created_by_agent_id) return <AgentLabel id={task.created_by_agent_id} />;
  return <span>{task.created_by_kind === "person" ? "a person" : task.created_by_kind}</span>;
}

function assigneeID(task: Task) {
  return task.assigned_agent_id || (task.target_kind === "agent" ? task.target_agent_id : "");
}

function linkText(link: TaskLink, ended: boolean): ReactNode {
  const name = link.source ? link.source.display_name : <span className="task-agent-unavailable">unavailable task</span>;
  if (link.kind === "delegation") return <>delegated by {name}</>;
  const mark = link.state === "satisfied" ? "met" : link.state === "unsatisfiable" ? "cannot be met" : ended ? "not met" : "pending";
  return <>after {name} → {link.outcomes.join(" or ")} ({mark})</>;
}

function descendantSummaryText(summary: DescendantSummary): string {
  const parts = [plural(summary.hidden, "task")];
  if (summary.unfinished > 0) parts.push(`${summary.unfinished} unfinished`);
  if (summary.attention > 0) parts.push(`${summary.attention} need${summary.attention === 1 ? "s" : ""} attention`);
  if (summary.cleanup > 0) parts.push(`${summary.cleanup} in cleanup`);
  return parts.join(" · ");
}

/** CollapseToggle is a sibling of the row's own detail disclosure, never
 *  nested inside it, so expanding details and collapsing descendants stay
 *  independent interactions (FS-16.R46, TS-08.R92). */
function CollapseToggle({ taskID, collapsed, summary, childIDs, onToggle }: {
  taskID: string; collapsed: boolean; summary: DescendantSummary; childIDs: string[]; onToggle: () => void;
}) {
  return (
    <Button
      id={`task-collapse-toggle-${taskID}`}
      className="task-collapse-toggle"
      data-slot="collapse-toggle"
      aria-expanded={!collapsed}
      aria-controls={childIDs.map((id) => `task-row-${id}`).join(" ")}
      onClick={onToggle}
    >
      {collapsed ? "Expand tasks" : "Collapse tasks"} · {descendantSummaryText(summary)}
    </Button>
  );
}

function TaskRowView({ row, open, onToggle, onSignal, hidden, children, collapseInfo, hiddenBy, onReveal, onBusyChange }: {
  row: WorkRow;
  open: boolean;
  onToggle: () => void;
  onSignal: (project: string, name: string) => void;
  hidden: boolean;
  children?: Task[];
  collapseInfo?: { collapsed: boolean; summary: DescendantSummary; childIDs: string[]; onToggleCollapse: () => void };
  hiddenBy: Map<string, HiddenBy>;
  onReveal: (path: string[], taskID: string) => void;
  onBusyChange: (taskID: string, busy: boolean) => void;
}) {
  const { task } = row;
  const { data: roles } = useRoles();
  const status = taskStatus(task);
  const reason = taskReason(row);
  const attention = needsAttention(task);
  const assigned = assigneeID(task);
  const delegation = row.links.find((link) => link.kind === "delegation");
  const prerequisites = row.links.filter((link) => link.kind === "prerequisite");
  const context = prerequisites.find((link) => !hiddenBy.has(link.sourceID) && (!reason || link.state === "satisfied"));
  const boundaries = prerequisites.filter((link) => hiddenBy.has(link.sourceID));
  const detailID = `task-detail-${task.task_id}`;
  const nameID = `task-name-${task.task_id}`;
  const statusID = `task-status-${task.task_id}`;
  const reasonID = `task-reason-${task.task_id}`;
  return (
    <li id={`task-row-${task.task_id}`} className={`task-row task-depth-${row.depth}`} data-slot="task" data-state={task.state} data-variant={attention ? "attention" : undefined} hidden={hidden}>
      <button
        type="button" className="task-row-summary" data-slot="controls" aria-expanded={open} aria-controls={detailID}
        aria-labelledby={`${nameID} ${statusID}`} aria-describedby={reason ? reasonID : undefined} onClick={onToggle}
      >
        <span className="task-name" id={nameID}>{task.display_name}</span>
        <Badge className="task-state" id={statusID} variant={status.tone} indicator>{status.label}</Badge>
        <span className="task-detail-chevron" aria-hidden="true" />
        {reason && <span id={reasonID} className={attention ? "task-attention" : "task-waiting"} data-slot={attention ? "attention" : "waiting"}>{reason}</span>}
      </button>
      <div className="task-row-context task-row-meta" data-slot="metadata">
        {task.room
          ? <span>runs as Think Tank · <Link to={`/think-tank/${task.room.room_id}`}>room</Link> · <Link to={`/pipelines/runs/${encodeURIComponent(task.room.run_id)}`}>run</Link></span>
          : assigned ? <span>assigned to <AgentLabel id={assigned} /></span> : task.target_kind === "launch" ? <span>launches {personaIdentityLabel(task.role ?? "", roles?.[task.role ?? ""])}</span> : null}
        {delegation && <span data-slot="links" data-variant="delegation">{linkText(delegation, false)}</span>}
        {context && <span data-slot="links" data-variant="prerequisite">{linkText(context, task.state === "finished")}</span>}
        {boundaries.map((link, index) => (
          <span key={`${link.sourceID}:${index}`} className="task-link-boundary" data-slot="boundary">
            {link.source?.display_name} is hidden under a collapsed stage{" "}
            <Button onClick={() => onReveal(hiddenBy.get(link.sourceID)!.path, link.sourceID)}>Reveal</Button>
          </span>
        ))}
      </div>
      {collapseInfo && (
        <CollapseToggle
          taskID={task.task_id}
          collapsed={collapseInfo.collapsed}
          summary={collapseInfo.summary}
          childIDs={collapseInfo.childIDs}
          onToggle={collapseInfo.onToggleCollapse}
        />
      )}
      {open && <TaskDetail id={detailID} row={row} children={children} onSignal={onSignal} onBusyChange={onBusyChange} />}
    </li>
  );
}

/** StageOwnership withholds controls R36 forbids on an authoritative stage task;
 *  run lineage alone does not make a task the stage (TS-08.R83). */
function useStageOwnership(task: Task): { owned: boolean; known: boolean; failed: boolean; runID: string; runName: string } {
  const runID = task.lineage.pipeline_run_id;
  const run = usePipelineRun(runID || null);
  if (!runID) return { owned: false, known: true, failed: false, runID, runName: "" };
  if (!run.data) return { owned: false, known: false, failed: run.isError, runID, runName: "" };
  return { owned: run.data.stage_tasks.some((stage) => stage.task_id === task.task_id), known: true, failed: false, runID, runName: run.data.run.display_name };
}

function TaskDetail({ id, row, children, onSignal, onBusyChange }: {
  id: string;
  row: WorkRow;
  children?: Task[];
  onSignal: (project: string, name: string) => void;
  onBusyChange: (taskID: string, busy: boolean) => void;
}) {
  const { task } = row;
  const cancel = useCancelTask(task.project);
  const retry = useRetryTask(task.project);
  const remove = useDeleteTask(task.project);
  const [error, setError] = useState("");
  const [confirmDelete, setConfirmDelete] = useState(false);
  const stage = useStageOwnership(task);
  const actions = taskActions(task);
  const restricted = stage.owned || !stage.known;
  // A mutation in flight pins the row visible until it settles, success or
  // not (FS-16.R47) — the collapse view never hides work a person is acting on.
  const act = (run: () => Promise<unknown>) => {
    setError("");
    onBusyChange(task.task_id, true);
    run().catch((err: unknown) => setError(errorMessage(err))).finally(() => onBusyChange(task.task_id, false));
  };
  const outputs = Object.entries(task.outputs);
  // A finished task waits for nothing: an arm it never had met is history,
  // not a live wait (FS-16.R42).
  const ended = task.state === "finished";

  return (
    <div className="task-detail" id={id} data-slot="detail">
      <p className="task-instruction" data-slot="instruction">{task.instruction}</p>
      <p className="task-row-meta"><span>created by <Creator task={task} /></span></p>
      {(row.links.length > 0 || row.external.length > 0 || row.next.length > 0 || Boolean(children?.length)) && (
        <div className="task-detail-section" data-slot="links">
          <strong>Prerequisites and lineage</strong>
          <ul>
            {row.links.map((link, index) => <li key={`l${index}`} data-variant={link.kind}>{linkText(link, ended)}</li>)}
            {row.external.map((wait, index) => wait.kind === "signal" ? (
              <li key={`e${index}`}>
                signal {wait.name} ({wait.state === "satisfied" ? "fired" : ended ? "not fired" : "waiting"})
                {wait.state === "unsatisfied" && !ended && <Button onClick={() => onSignal(task.project, wait.name)}>Go to signal control</Button>}
              </li>
            ) : wait.kind === "time" ? (
              <li key={`e${index}`}>
                starts at {startTimeLabel(wait.dueAt)} ({wait.state === "satisfied" ? (task.late_start ? "started late" : "reached")
                  : wait.state === "unsatisfiable" ? "missed" : ended ? "not reached" : "waiting"})
                {wait.onTimeOnly && " · run only on time"}
              </li>
            ) : (
              <li key={`e${index}`}><Link to={`/pipelines/runs/${encodeURIComponent(wait.runID)}`}>pipeline run</Link> → {wait.outcomes.join(" or ")} ({ended && wait.state === "unsatisfied" ? "not met" : wait.state})</li>
            ))}
            {row.next.map((next) => <li key={`next:${next.task_id}`} data-variant="next">leads to {next.display_name}</li>)}
            {children?.map((child) => <li key={`child:${child.task_id}`} data-variant="delegation">delegated {child.display_name}</li>)}
          </ul>
        </div>
      )}
      {task.outcome && (
        <div className="task-detail-section">
          <strong>Result: {task.outcome}{task.outcome_source ? ` · recorded by ${task.outcome_source}` : ""}</strong>
          {task.outcome_summary && <p>{task.outcome_summary}</p>}
          {task.outcome_details && <p className="task-outcome-details">{task.outcome_details}</p>}
          {outputs.length > 0 && <dl className="task-outputs">{outputs.map(([key, value]) => <div key={key}><dt>{key}</dt><dd>{value}</dd></div>)}</dl>}
        </div>
      )}
      {(task.cleanup_phase || task.cleanup_last_error) && (
        <p className="task-waiting">Cleanup {task.cleanup_phase || "pending"}{task.cleanup_failure_count > 0 ? ` · ${plural(task.cleanup_failure_count, "failed attempt")}` : ""}{task.cleanup_unsafe ? " · needs repair from the run or agent" : " · retries automatically"}</p>
      )}
      {stage.runID && (
        <p className="task-row-meta">
          <span><Link to={`/pipelines/runs/${encodeURIComponent(stage.runID)}`}>{stage.runName || "Pipeline run"}</Link></span>
          {stage.owned && <span>Stage work: continue, retry or stop it from its run.</span>}
          {!stage.known && (stage.failed
            ? <span>Stage ownership could not be loaded; task controls are withheld. Use the run.</span>
            : <span>Checking stage ownership; task controls are withheld until it loads.</span>)}
        </p>
      )}
      {/* The server refuses every generic control on a stage task; its run
          settles it (FS-14.A42/R73). */}
      <div className="task-row-actions" data-slot="actions">
        {actions.cancel && !restricted && <Button onClick={() => act(() => cancel.mutateAsync(task.task_id))}>Cancel</Button>}
        {actions.retry && !restricted && <Button onClick={() => act(() => retry.mutateAsync(task.task_id))}>Retry</Button>}
        {/* Same two-step confirm as a schedule's Delete; FS-16.R18 says what it leaves. */}
        {!restricted && (confirmDelete ? (
          <>
            <Button variant="danger" onClick={() => { setConfirmDelete(false); act(() => remove.mutateAsync(task.task_id)); }}>Delete task</Button>
            <Button onClick={() => setConfirmDelete(false)}>Keep</Button>
          </>
        ) : <Button variant="danger" onClick={() => setConfirmDelete(true)}>Delete…</Button>)}
      </div>
      {confirmDelete && !restricted && <p className="task-waiting">Tasks still waiting on this one will need attention. Its agent, conversation and any recorded result are kept.</p>}
      {actions.recordResult && !restricted && <RecordResultForm task={task} onError={setError} />}
      {actions.rearm && !restricted && <RearmForm task={task} onError={setError} />}
      {error && <p className="form-error" role="alert">{error}</p>}
    </div>
  );
}

function GroupView({ group, open, onToggle, onSignal, collapsed, pinned, onToggleCollapse, onReveal, onBusyChange }: {
  group: WorkGroup;
  open: ReadonlyMap<string, boolean>;
  onToggle: (id: string) => void;
  onSignal: (project: string, name: string) => void;
  collapsed: ReadonlySet<string>;
  pinned: ReadonlySet<string>;
  onToggleCollapse: (id: string) => void;
  onReveal: (path: string[], taskID: string) => void;
  onBusyChange: (taskID: string, busy: boolean) => void;
}) {
  // Pure projection per group (TS-08.R92); recomputed only when its inputs move.
  const visibility: RowVisibility = useMemo(() => rowVisibility(group.rows, collapsed, pinned), [group.rows, collapsed, pinned]);
  // After a pin releases and its row actually hides, return focus to the
  // ancestor's toggle rather than letting it fall back to <body> (TS-08.R92).
  const previouslyHidden = useRef<Set<string>>(new Set());
  useEffect(() => {
    const active = document.activeElement;
    for (const [taskID, info] of visibility.hiddenBy) {
      if (previouslyHidden.current.has(taskID)) continue;
      const rowEl = document.getElementById(`task-row-${taskID}`);
      if (rowEl && active && rowEl.contains(active)) {
        document.getElementById(`task-collapse-toggle-${info.ancestorID}`)?.focus();
        break;
      }
    }
    previouslyHidden.current = new Set(visibility.hiddenBy.keys());
  }, [visibility]);

  return (
    <ol className="task-group" data-slot="group" aria-label={group.rows.length > 1 ? `${group.rows.length} related tasks` : undefined}>
      {group.rows.map((row) => {
        const taskID = row.task.task_id;
        const children = visibility.directChildren.get(taskID);
        const summary = visibility.descendants.get(taskID);
        return (
          <TaskRowView
            key={taskID}
            row={row}
            open={open.has(taskID)}
            onToggle={() => onToggle(taskID)}
            onSignal={onSignal}
            hidden={visibility.hiddenBy.has(taskID)}
            children={children}
            hiddenBy={visibility.hiddenBy}
            onReveal={onReveal}
            onBusyChange={onBusyChange}
            collapseInfo={children && summary ? {
              collapsed: collapsed.has(taskID),
              summary,
              childIDs: children.map((child) => child.task_id),
              onToggleCollapse: () => onToggleCollapse(taskID),
            } : undefined}
          />
        );
      })}
    </ol>
  );
}

type ScheduleRead = { data?: Schedule[]; isError: boolean; refetch: () => unknown };

function ProjectSection({ project, title, query, scheduleQuery, projects, focused, open, onToggle, onSignal, busy, onBusyChange }: {
  project: string;
  title: string;
  query: { data?: Task[]; isLoading: boolean; isError: boolean; error: unknown; refetch: () => unknown };
  scheduleQuery: ScheduleRead;
  projects: string[];
  focused: boolean;
  open: ReadonlyMap<string, boolean>;
  onToggle: (id: string, keepActive: boolean) => void;
  onSignal: (project: string, name: string) => void;
  busy: Set<string>;
  onBusyChange: (taskID: string, busy: boolean) => void;
}) {
  const work: ProjectWork | null = useMemo(
    () => query.data ? projectWork(project, query.data, new Set(query.data.filter((task) => open.get(task.task_id)).map((task) => task.task_id))) : null,
    [project, query.data, open],
  );
  // Collapse choices live in the feature-owned sessionStorage map, keyed by
  // project/task identity (TS-08.R93); this state mirrors it for rendering.
  const [collapsed, setCollapsedState] = useState<Set<string>>(() => collapsedIdsForProject(project));
  const toggleCollapse = (taskID: string) => {
    setCollapsedState((current) => {
      const next = new Set(current);
      const nowCollapsed = !next.has(taskID);
      if (nowCollapsed) next.add(taskID); else next.delete(taskID);
      setCollapsed(project, taskID, nowCollapsed);
      return next;
    });
  };
  const reveal = (path: string[], taskID: string) => {
    if (path.length === 0) return;
    setCollapsedState((current) => {
      const next = new Set(current);
      for (const id of path) {
        next.delete(id);
        setCollapsed(project, id, false);
      }
      return next;
    });
    requestAnimationFrame(() => document.getElementById(`task-row-${taskID}`)?.querySelector<HTMLButtonElement>(".task-row-summary")?.focus());
  };
  // A complete project read is the only authority that prunes stale choices —
  // a loading or filtered view never reads as deletion (TS-08.R93).
  useEffect(() => {
    if (!query.data) return;
    const liveIDs = new Set(query.data.map((task) => task.task_id));
    pruneProject(project, liveIDs);
    setCollapsedState((current) => {
      let changed = false;
      const next = new Set<string>();
      for (const id of current) {
        if (liveIDs.has(id)) next.add(id);
        else changed = true;
      }
      return changed ? next : current;
    });
  }, [project, query.data]);
  const pinned = useMemo(() => new Set([...open.keys(), ...busy]), [open, busy]);
  const headingID = `tasks-project-${project}`;
  const schedules = scheduleQuery.data ?? [];
  // An unavailable schedule list is not an empty one: the section stays so the failure and retry show.
  if (work && query.data!.length === 0 && scheduleQuery.data && schedules.length === 0 && !focused && !query.isError && !scheduleQuery.isError) return null;
  // A schedule that paused itself is attention like parked work (FS-16.R57).
  const attention = (work?.attention ?? 0) + schedules.filter(scheduleNeedsAttention).length;

  return (
    <section className="tasks-project" data-slot="project" aria-labelledby={headingID}>
      <header className="tasks-project-header">
        <h2 id={headingID}>{title}</h2>
        {work && !focused && (
          <span className="tasks-project-counts">
            {plural(work.unfinished, "unfinished task")}
            {attention > 0 && <> · <span className="tasks-attention-count" data-slot="attention">{attention} need{attention === 1 ? "s" : ""} attention</span></>}
          </span>
        )}
      </header>
      {query.isLoading && <p className="tasks-empty">Loading tasks…</p>}
      {query.isError && (
        <p className="form-error" role="alert">
          {work ? "Refreshing failed; showing the last loaded tasks, which may be stale. " : `Tasks for ${title} could not be loaded. `}
          <Button onClick={() => void query.refetch()}>Try again</Button>
        </p>
      )}
      {work && query.data!.length === 0 && <p className="tasks-empty">No tasks in this project. Tasks agents create for dependent work appear here.</p>}
      {work && work.active.length > 0 && (
        <div className="tasks-groups" data-slot="list">
          {work.active.map((group) => (
            <GroupView key={group.id} group={group} open={open} onToggle={(id) => onToggle(id, true)} onSignal={onSignal}
              collapsed={collapsed} pinned={pinned} onToggleCollapse={toggleCollapse} onReveal={reveal} onBusyChange={onBusyChange} />
          ))}
        </div>
      )}
      {scheduleQuery.isError && (
        <p className="form-error" role="alert">
          {scheduleQuery.data ? "Refreshing failed; showing the last loaded schedules, which may be stale. " : `Schedules for ${title} could not be loaded. `}
          <Button onClick={() => void scheduleQuery.refetch()}>Try again</Button>
        </p>
      )}
      <ScheduleList project={project} schedules={schedules} tasks={query.data ?? []} projects={projects} />
      {work && work.history.length > 0 && (
        <details className="tasks-history" data-slot="history">
          <summary>Completed history · {plural(work.history.length, "group")}, {plural(work.history.reduce((total, group) => total + group.rows.length, 0), "task")}</summary>
          <div className="tasks-groups">
            {work.history.map((group) => (
              <GroupView key={group.id} group={group} open={open} onToggle={(id) => onToggle(id, false)} onSignal={onSignal}
                collapsed={collapsed} pinned={pinned} onToggleCollapse={toggleCollapse} onReveal={reveal} onBusyChange={onBusyChange} />
            ))}
          </div>
        </details>
      )}
    </section>
  );
}

export function TasksPage() {
  const [search, setSearch] = useSearchParams();
  const projectsQuery = useProjects();
  const catalog = projectsQuery.data ?? {};
  // Archived projects leave the all-projects view and filter; an explicit focus still shows them (FS-02.R70).
  const projectNames = useMemo(() => Object.entries(projectsQuery.data ?? {}).filter(([, item]) => !item.archived).map(([name]) => name).sort((a, b) => a.localeCompare(b)), [projectsQuery.data]);
  const focus = search.get("project") ?? ALL;
  const unknownFocus = focus !== ALL && projectsQuery.isSuccess && !(focus in catalog);
  const archivedFocus = focus !== ALL && Boolean(catalog[focus]?.archived);
  const scope = focus === ALL ? projectNames : [focus];
  const queries = useQueries({ queries: scope.map((project) => taskListOptions(project, projectReads)) });
  const scheduleQueries = useQueries({ queries: scope.map((project) => scheduleListOptions(project)) });
  const schedulesOf = (index: number): Schedule[] => scheduleQueries[index]?.data ?? [];
  // Details opened in active work pin their group when it finishes. Opening a
  // settled task in history keeps it in history, with its disclosure focused.
  const [open, setOpen] = useState<Map<string, boolean>>(new Map());
  const [busy, setBusy] = useState<Set<string>>(new Set());
  const [signalOpen, setSignalOpen] = useState(false);
  const [signalDraft, setSignalDraft] = useState<{ project: string; name: string }>();
  const authoringProject = focus === ALL || unknownFocus ? "" : focus;
  const toggle = (id: string, keepActive: boolean) => setOpen((current) => {
    const next = new Map(current);
    if (next.has(id)) next.delete(id);
    else next.set(id, keepActive);
    return next;
  });
  // A mutation in flight pins its task visible through the collapse view
  // regardless of ancestor state (FS-16.R47).
  const setBusyState = (taskID: string, isBusy: boolean) => setBusy((current) => {
    if (isBusy === current.has(taskID)) return current;
    const next = new Set(current);
    if (isBusy) next.add(taskID); else next.delete(taskID);
    return next;
  });
  const showSignal = (project: string, name: string) => {
    setSignalDraft({ project, name });
    setSignalOpen(true);
    // Focus, not firing: the person confirms the release explicitly (FS-16.R45).
    requestAnimationFrame(() => document.querySelector<HTMLInputElement>("#tasks-signal input")?.focus());
  };

  const loaded = queries.filter((query) => query.data);
  const incomplete = loaded.length < queries.length || queries.some((query) => query.isError)
    || scheduleQueries.some((query) => !query.data || query.isError);
  const unfinished = loaded.reduce((total, query) => total + query.data!.filter((task) => task.state !== "finished").length, 0);
  const attention = loaded.reduce((total, query) => total + query.data!.filter(needsAttention).length, 0)
    + scope.reduce((total, _, index) => total + schedulesOf(index).filter(scheduleNeedsAttention).length, 0);
  const globallyEmpty = focus === ALL && queries.length > 0 && !incomplete && loaded.every((query) => query.data!.length === 0)
    && scheduleQueries.every((query) => query.data && !query.isError && query.data.length === 0);

  return (
    <div className="tasks-page" data-ui="tasks">
      <div className="tasks-heading" data-slot="toolbar">
        <PageHeader compact title="Tasks" actions={(
          <label className="tasks-toolbar">
            Project
            <select value={focus} onChange={(e) => setSearch(e.target.value ? { project: e.target.value } : {})}>
              <option value={ALL}>All projects</option>
              {projectNames.map((name) => <option key={name} value={name}>{projectTitle(catalog, name)}</option>)}
              {archivedFocus && <option value={focus}>{projectTitle(catalog, focus)}</option>}
              {unknownFocus && <option value={focus}>{focus} (unknown)</option>}
            </select>
          </label>
        )} />
        <p className="tasks-summary" data-slot="attention">
          {plural(unfinished, "unfinished task")} ·{" "}
          <span className={attention > 0 ? "tasks-attention-count" : undefined}>{attention} need{attention === 1 ? "s" : ""} attention</span>
          {incomplete ? " (some projects not loaded)" : ""}
        </p>
      </div>

      {projectsQuery.isError && <p className="form-error" role="alert">Projects could not be loaded.</p>}
      {unknownFocus && <p className="form-error" role="alert">No project named “{focus}” exists. Choose another project or All projects.</p>}
      {globallyEmpty && <p className="tasks-empty">No tasks yet. When agents hand work to each other, the tasks they create appear here grouped by project.</p>}

      {!unknownFocus && scope.map((project, index) => (
        <ProjectSection
          key={project}
          project={project}
          title={projectTitle(catalog, project)}
          query={queries[index]}
          scheduleQuery={scheduleQueries[index]}
          projects={projectNames}
          focused={focus !== ALL}
          open={open}
          onToggle={toggle}
          onSignal={showSignal}
          busy={busy}
          onBusyChange={setBusyState}
        />
      ))}

      <div className="tasks-authoring" data-slot="authoring">
        <details className="tasks-disclosure">
          <summary>Create task manually</summary>
          <CreateTaskForm projects={projectNames} initialProject={authoringProject} />
        </details>
        <details className="tasks-disclosure">
          <summary>Create schedule</summary>
          <ScheduleForm projects={projectNames} initialProject={authoringProject} />
        </details>
        <details className="tasks-disclosure" id="tasks-signal" open={signalOpen} onToggle={(event) => setSignalOpen(event.currentTarget.open)}>
          <summary>Fire a signal</summary>
          <FireSignalForm projects={projectNames} project={signalDraft?.project ?? authoringProject} name={signalDraft?.name ?? ""} onChange={setSignalDraft} />
        </details>
      </div>
    </div>
  );
}
