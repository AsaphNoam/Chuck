import { useFollowUps } from "../../api/followUps";
import { ProjectFollowUpsDialog } from "../followUps/ProjectFollowUpsDialog";
import { useNavigate, useParams, Link } from "react-router-dom";
import { RoomList } from "../thinktank/RoomList";
import { useThinkTanks } from "../../api/thinkTanks";
import { useEffect, useMemo, useRef, useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { createPortal } from "react-dom";
import { configErrorMessage, QUERY_KEYS, useCreateProject, useProjects, useUpdateProject } from "../../api/config";
import { UNAVAILABLE_PROJECT } from "../../lib/labels";
import { useAgentStore } from "../../store/agentStore";
import { CardGrid, type CardGridOpeners, type GroupMoves } from "../../components/grid/CardGrid";
import { archiveProject, getWorktreeStatus } from "../../api/client";
import type { CheckoutConsent } from "../../api/client";
import { useUiStore } from "../../store/uiStore";
import { useMenuPlacement } from "../../lib/menuPlacement";
import { ConfirmDialog, ProjectColorPicker } from "../../components/ui";
import { ProjectForm } from "../settings/ProjectForm";
import { WorktreeForkDialog } from "./WorktreeForkDialog";
import { ProjectFilesDialog } from "./ProjectFilesDialog";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { ProjectResponse } from "../../schemas/project";
import type { MouseEvent } from "react";
import { deriveDashboardProjects } from "./projectDashboardData";
import { agentStateCounts } from "../../lib/agentStateCounts";


type ProjectEdit ={ id: string; project: Omit<ProjectResponse, "project"> };
type ProjectMenu = { id: string; x: number; y: number };
/** `renameable` marks a right-click on a named group's header (FS-02.R87). */
type BackgroundMenu = { x: number; y: number; group?: string; renameable?: boolean; moves?: GroupMoves | null };

export function ProjectDashboard() {
  const navigate = useNavigate();
  const projects = useProjects();
  const agents = useAgentStore((state) => state.agents);
  const pushError = useUiStore((state) => state.pushError);
  const queryClient = useQueryClient();
  const updateProject = useUpdateProject();
  const createProject = useCreateProject();
  const [contextMenu, setContextMenu] = useState<ProjectMenu | null>(null);
  const [bgMenu, setBgMenu] = useState<BackgroundMenu | null>(null);
  const cardMenuPlacement = useMenuPlacement(contextMenu);
  const bgMenuPlacement = useMenuPlacement(bgMenu);
  const [createOpen, setCreateOpen] = useState(false);
  const [createError, setCreateError] = useState("");
  const [edit, setEdit] = useState<ProjectEdit | null>(null);
  const [archiveID, setArchiveID] = useState<string | null>(null);
  const [archiveError, setArchiveError] = useState("");
  const [forkSource, setForkSource] = useState<string | null>(null);
  const archive = useMutation({
    mutationFn: ({ id, consent }: { id: string; consent: CheckoutConsent }) => archiveProject(id, consent),
    onSuccess: ({ project, checkout_warning: checkoutWarning }) => {
      queryClient.setQueryData<Record<string, Omit<ProjectResponse, "project">>>(QUERY_KEYS.projects, (current) => (
        current ? { ...current, [project.project]: { ...current[project.project], ...project, archived: true } } : current
      ));
      void queryClient.invalidateQueries({ queryKey: QUERY_KEYS.projects });
      // The archive succeeded either way; a refused checkout deletion is
      // reported rather than swallowed (FS-19.R8, INV §8).
      if (checkoutWarning) pushError("Checkout not deleted", checkoutWarning);
      setArchiveID(null);
    },
    onError: (err) => { const message = err instanceof Error ? err.message : String(err); setArchiveError(message); pushError("Archive project failed", message); },
  });
  const dashboardProjects = useMemo(() => deriveDashboardProjects(projects.data, agents), [agents, projects.data]);
  useEffect(() => {
    if (!contextMenu && !bgMenu) return;
    const close = () => { setContextMenu(null); setBgMenu(null); };
    const dismiss = (event: globalThis.MouseEvent) => {
      if (!(event.target as HTMLElement).closest(".context-menu")) close();
    };
    const escape = (event: KeyboardEvent) => { if (event.key === "Escape") close(); };
    window.addEventListener("mousedown", dismiss);
    window.addEventListener("keydown", escape);
    return () => {
      window.removeEventListener("mousedown", dismiss);
      window.removeEventListener("keydown", escape);
    };
  }, [contextMenu, bgMenu]);

  const updateColor = (id: string, project: Omit<ProjectResponse, "project">, color: readonly number[]) => {
    queryClient.setQueryData<Record<string, Omit<ProjectResponse, "project">>>(QUERY_KEYS.projects, (current) => (
      current ? { ...current, [id]: { ...current[id], color: [...color] as [number, number, number] } } : current
    ));
    updateProject.mutate(
      { id, data: { ...project, color: [...color] as [number, number, number] } },
      { onError: (err) => { void queryClient.invalidateQueries({ queryKey: QUERY_KEYS.projects }); pushError("Change project color failed", configErrorMessage(err)); } },
    );
  };
  const openCreate = () => { setCreateError(""); setCreateOpen(true); setContextMenu(null); setBgMenu(null); };
  const createEntry = (data: ProjectResponse) => {
    setCreateError("");
    createProject.mutate(data, {
      onSuccess: () => setCreateOpen(false),
      onError: (err) => setCreateError(configErrorMessage(err)),
    });
  };
  // The projects-home background opens a New project menu, but a right-click that
  // lands on a project card must fall through to that card's own menu (R41).
  const openBackgroundMenu = (event: MouseEvent) => {
    if ((event.target as HTMLElement).closest(".project-card")) return;
    event.preventDefault();
    setContextMenu(null);
    setBgMenu({ x: event.clientX, y: event.clientY });
  };

  if (projects.isLoading) return <section className="project-dashboard" data-ui="project-dashboard"><p>Loading projects…</p></section>;
  if (projects.isError) return <section className="project-dashboard" data-ui="project-dashboard"><p className="form-error">Could not load projects. Please retry.</p></section>;

  const archiveProjectEntry = archiveID ? projects.data?.[archiveID] : null;
  const runningTotal = dashboardProjects.reduce((total, project) => total + project.agents.filter((agent) => agent.running).length, 0);
  return (
    <section className="project-dashboard" data-ui="project-dashboard" onContextMenu={openBackgroundMenu}>
      <div className="project-dashboard-header">
        <div>
          <p className="project-dashboard-eyebrow">Workspace <span>/ Projects</span></p>
          <h1>Projects</h1>
          <span className="project-dashboard-note">{dashboardProjects.length} {dashboardProjects.length === 1 ? "project" : "projects"} · {runningTotal} {runningTotal === 1 ? "agent" : "agents"} running</span>
        </div>
        <button type="button" className="ad-button-primary" onClick={openCreate}>New project</button>
      </div>
      <div className="project-card-grid">
        {dashboardProjects.map((project) => {
          const configured = projects.data?.[project.id];
          const running = project.agents.filter((agent) => agent.running).length;
          return <article className={`project-card${project.unavailable ? " unavailable" : ""}`} key={project.id} style={project.color ? { "--ad-project-accent": `rgb(${project.color.join(",")})` } as React.CSSProperties : undefined} onClick={() => navigate(`/project/${project.id}`)} onContextMenu={(event: MouseEvent) => { if (project.unavailable) return; event.preventDefault(); setBgMenu(null); setContextMenu({ id: project.id, x: event.clientX, y: event.clientY }); }}>
            <div className="project-card-head">
              <span className="project-card-tile" aria-hidden="true">{project.unavailable ? "?" : project.title.trim().charAt(0).toUpperCase()}</span>
              <div className="project-card-identity">
                <strong className="project-card-title">{project.title}</strong>
                {configured?.worktree?.owned && <span className="project-card-branch" title={`Worktree on ${configured.worktree.branch}`}>⑂ {configured.worktree.branch}</span>}
              </div>
            </div>
            <ul className="project-card-states" aria-label="Agent states">
              {project.unavailable ? <li>Project unavailable</li>
                : project.agents.length === 0 ? <li>No agents</li>
                  : agentStateCounts(project.agents).map(({ state, label, count }) => <li key={state} className={`project-state-${state}`}>{count} {label}</li>)}
            </ul>
            <div className="project-card-footer">
              <span>{project.agents.length} {project.agents.length === 1 ? "agent" : "agents"}</span>
              <span>{running} running</span>
            </div>
          </article>;
        })}
      </div>
      {contextMenu && projects.data?.[contextMenu.id] && createPortal(
        <div className="context-menu" data-ui="context-menu" role="menu" ref={cardMenuPlacement.ref} style={cardMenuPlacement.style}>
          <button type="button" data-slot="item" onClick={() => { setEdit({ id: contextMenu.id, project: projects.data![contextMenu.id] }); setContextMenu(null); }}>Rename</button>
          <div className="context-menu-color" role="menuitem">
            <span>Change color</span>
            <ProjectColorPicker value={projects.data[contextMenu.id].color} onChange={(color) => updateColor(contextMenu.id, projects.data![contextMenu.id], color)} />
          </div>
          {projects.data[contextMenu.id].repo_backed && (
            <button type="button" data-slot="item" onClick={() => { setForkSource(contextMenu.id); setContextMenu(null); }}>New worktree project</button>
          )}
          <button type="button" data-slot="item" onClick={() => { setArchiveError(""); setArchiveID(contextMenu.id); setContextMenu(null); }}>Archive</button>
        </div>,
        document.body,
      )}
      {bgMenu && createPortal(
        <div className="context-menu" data-ui="context-menu" role="menu" ref={bgMenuPlacement.ref} style={bgMenuPlacement.style}>
          <button type="button" data-slot="item" onClick={openCreate}>New project</button>
        </div>,
        document.body,
      )}
      {createOpen && (
        <Dialog.Root open onOpenChange={(open) => { if (!open) setCreateOpen(false); }}>
          <Dialog.Portal>
            <Dialog.Overlay className="dialog-overlay" data-ui="dialog" data-slot="overlay" />
            <Dialog.Content className="dialog-content" data-ui="dialog" data-slot="content" data-variant="default">
              <Dialog.Title>New project</Dialog.Title>
              <ProjectForm
                onSubmit={createEntry}
                onCancel={() => setCreateOpen(false)}
                submitting={createProject.isPending}
                error={createError}
              />
            </Dialog.Content>
          </Dialog.Portal>
        </Dialog.Root>
      )}
      {edit && <ProjectEditDialog key={edit.id} edit={edit} onCancel={() => setEdit(null)} onSave={(data, setError) => updateProject.mutate({ id: edit.id, data }, { onSuccess: () => setEdit(null), onError: (err) => { const message = configErrorMessage(err); setError(message); pushError("Rename project failed", message); } })} />}
      {archiveProjectEntry && (
        <ProjectArchiveDialog
          id={archiveID!}
          title={`Archive ${archiveProjectEntry.title}?`}
          ownsCheckout={archiveProjectEntry.worktree?.owned ?? false}
          error={archiveError}
          pending={archive.isPending}
          onCancel={() => { setArchiveError(""); setArchiveID(null); }}
          onConfirm={(consent) => archive.mutate({ id: archiveID!, consent })}
        >
          <p>Running agents will be stopped and every agent in this project will be archived.</p>
        </ProjectArchiveDialog>
      )}
      {forkSource && projects.data?.[forkSource] && (
        <WorktreeForkDialog
          sourceID={forkSource}
          sourceTitle={projects.data[forkSource].title}
          onClose={() => setForkSource(null)}
        />
      )}
    </section>
  );
}

// FS-19.R8: archiving a project that owns a checkout offers — never forces —
// deleting it. The offer defaults to keeping, says the branch and commits
// survive either way, and discloses whether the checkout holds uncommitted
// work. An undeterminable answer says so rather than claiming it is clean.
export function ProjectArchiveDialog({ id, title, ownsCheckout, error, pending, onCancel, onConfirm, confirmLabel = "Archive project", children }: {
  id: string;
  title: string;
  ownsCheckout: boolean;
  error: string;
  pending: boolean;
  onCancel: () => void;
  onConfirm: (consent: CheckoutConsent) => void;
  confirmLabel?: string;
  children: React.ReactNode;
}) {
  const [deleteCheckout, setDeleteCheckout] = useState(false);
  const [scope] = useState(() => {
    const snapshot = useAgentStore.getState();
    return confirmLabel === "Archive project" && snapshot.hydrated
      ? Object.values(snapshot.agents).filter((agent) => agent.project === id)
      : undefined;
  });
  const linked = scope?.filter((agent) => agent.side_chat?.active && !agent.archived) ?? [];
  const status = useQuery({
    queryKey: ["worktree", id],
    queryFn: () => getWorktreeStatus(id),
    enabled: ownsCheckout,
    staleTime: 0,
  });
  const checkingStatus = ownsCheckout && status.isLoading;
  const dirtyLine = checkingStatus
    ? "Checking for uncommitted changes…"
    : status.isError || !status.data || !status.data.dirty_known
      ? "Chuck could not read this checkout, so it cannot tell whether it holds uncommitted changes."
      : status.data.dirty
        ? "This checkout holds uncommitted changes, which deleting it would lose."
        : "This checkout has no uncommitted changes.";
  return (
    <ConfirmDialog
      open
      title={title}
      confirmLabel={confirmLabel}
      destructive
      onCancel={onCancel}
      onConfirm={() => onConfirm({
        deleteCheckout,
        ...(deleteCheckout ? { dirtyKnown: status.data?.dirty_known ?? false, dirty: status.data?.dirty ?? false } : {}),
        ...(scope ? { expectedAgentIds: scope.map((agent) => agent.agent_id) } : {}),
      })}
      pending={pending}
      confirmDisabled={checkingStatus}
    >
      {children}
      {linked.length > 0 && <>
        <p>Linked Side Chats included</p>
        <ul>{linked.map((child) => <li key={child.agent_id}>{child.name}</li>)}</ul>
      </>}
      {ownsCheckout && (
        <div className="form-field">
          <label>
            <input type="checkbox" checked={deleteCheckout} disabled={checkingStatus || pending} onChange={(event) => setDeleteCheckout(event.target.checked)} />
            {" "}Also delete this project&apos;s worktree checkout
          </label>
          <span className="form-hint">
            The branch and its commits are kept either way. {dirtyLine}
          </span>
        </div>
      )}
      {error && <p className="form-error">{error}</p>}
    </ConfirmDialog>
  );
}

function ProjectEditDialog({ edit, onCancel, onSave }: { edit: ProjectEdit; onCancel: () => void; onSave: (data: Omit<ProjectResponse, "project">, setError: (message: string) => void) => void }) {
  const [title, setTitle] = useState(edit.project.title);
  const [error, setError] = useState("");
  const submit = (event: React.FormEvent) => {
    event.preventDefault();
    if (!title.trim()) { setError("Project name is required."); return; }
    onSave({ ...edit.project, title: title.trim() }, setError);
  };
  return (
    <Dialog.Root open onOpenChange={(open) => { if (!open) onCancel(); }}>
      <Dialog.Portal>
        <Dialog.Overlay className="dialog-overlay" data-ui="dialog" data-slot="overlay" />
        <Dialog.Content className="dialog-content" data-ui="dialog" data-slot="content" data-variant="default">
          <Dialog.Title data-slot="title">Rename project</Dialog.Title>
          <form className="config-form" onSubmit={submit}>
            <div className="form-field"><label htmlFor="project-title">Name</label><input id="project-title" value={title} onChange={(event) => setTitle(event.target.value)} /></div>
            {error && <p className="form-error">{error}</p>}
            <div className="form-actions" data-slot="actions"><button type="button" onClick={onCancel}>Cancel</button><button type="submit" className="ad-button-primary">Save</button></div>
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

export function ScopedProjectDashboard() {
  const { project: id = "" } = useParams();
  const projects = useProjects();
  const hasAgents = useAgentStore((state) => Object.values(state.agents).some((agent) => agent.project === id && !agent.archived));
  const project = projects.data?.[id];
  if (projects.isLoading) return <section className="project-route-state"><p>Loading project…</p></section>;
  if (projects.isError) return <section className="project-route-state"><p className="form-error">Could not load this project. Please retry.</p><Link to="/">Back to projects</Link></section>;
  if (project?.archived) return <section className="project-route-state"><h1>{project.title} is archived</h1><Link to="/">Back to projects</Link> · <Link to="/archive">Open Archive</Link></section>;
  if (!project && !hasAgents) return <section className="project-route-state"><h1>Project unavailable</h1><Link to="/">Back to projects</Link></section>;
  // fixedProject only when the route project is a current, non-archived catalog
  // member. On the `!project && hasAgents` fall-through (a live agent naming a
  // removed project) the New Agent picker must stay available so a launch can
  // target a real project instead of the rejected route id (INV §10).
  // Keyed by project: a route change to another project resets every dialog,
  // menu and pending read the old project owned (FS-11.R13, INV §1).
  return <ScopedProjectView key={id} id={id} project={project} />;
}

function ScopedProjectView({ id, project }: { id: string; project?: Omit<ProjectResponse, "project"> }) {
  const rooms = useThinkTanks(id);
  const [filesOpen, setFilesOpen] = useState(false);
  const filesButton = useRef<HTMLButtonElement>(null);
  const [followUpsOpen, setFollowUpsOpen] = useState(false);
  const followUpsButton = useRef<HTMLButtonElement>(null);
  const followUps = useFollowUps(project ? id : undefined);
  const [bgMenu, setBgMenu] = useState<BackgroundMenu | null>(null);
  const bgMenuPlacement = useMenuPlacement(bgMenu);
  const openersRef = useRef<CardGridOpeners | null>(null);
  const canThinkTank = Boolean(project && !project.archived);
  useEffect(() => {
    if (!bgMenu) return;
    const dismiss = (event: globalThis.MouseEvent) => {
      if (!(event.target as HTMLElement).closest(".context-menu")) setBgMenu(null);
    };
    const escape = (event: KeyboardEvent) => { if (event.key === "Escape") setBgMenu(null); };
    window.addEventListener("mousedown", dismiss);
    window.addEventListener("keydown", escape);
    return () => {
      window.removeEventListener("mousedown", dismiss);
      window.removeEventListener("keydown", escape);
    };
  }, [bgMenu]);
  // A right-click on a card, room, form control, dialog or open menu keeps its own behavior.
  const openBackgroundMenu = (event: MouseEvent) => {
    if ((event.target as HTMLElement).closest(".agent-card, .room-card, .context-menu, [role='dialog'], [data-ui='dialog'], button, input, textarea, select")) return;
    event.preventDefault();
    const section = (event.target as HTMLElement).closest<HTMLElement>("[data-agent-group]");
    const group = section?.dataset.agentGroup === "_ungrouped" ? undefined : section?.dataset.agentGroup;
    const onHeader = Boolean((event.target as HTMLElement).closest(".agent-group-header"));
    setBgMenu({ x: event.clientX, y: event.clientY, group, renameable: Boolean(group && onHeader && project && !project.archived),
      moves: group && onHeader ? openersRef.current?.groupOrder.moves(group) : null });
  };
  const choose = (open: "newAgent" | "thinkTank" | "renameGroup") => {
    if (open === "newAgent") openersRef.current?.newAgent(bgMenu?.group);
    else if (open === "renameGroup") { if (bgMenu?.group) openersRef.current?.renameGroup(bgMenu.group); }
    else openersRef.current?.thinkTank();
    setBgMenu(null);
  };
  const reorderGroup = (by: number) => {
    const groupOrder = openersRef.current?.groupOrder;
    if (by && bgMenu?.group) groupOrder?.move(bgMenu.group, by);
    else groupOrder?.sort();
    setBgMenu(null);
  };
  return (
    <section onContextMenu={openBackgroundMenu}>
      <div className="scoped-project-header">
        <Link to="/">Back to projects</Link>
        {project?.worktree?.owned && (
          <span className="project-card-branch" title={`Worktree on ${project.worktree.branch}`}>⑂ {project.worktree.branch}</span>
        )}
      </div>
      {/* Files and the rest of the project's actions join the grid's own header (FS-02.R85). */}
      <CardGrid
        projectID={id}
        hasRooms={Boolean(rooms.data?.length)}
        fixedProject={project ? id : undefined}
        projectTitle={project?.title || UNAVAILABLE_PROJECT}
        openersRef={openersRef}
        projectActions={project ? {
          files: { open: () => setFilesOpen(true), ref: filesButton },
          followUps: { open: () => setFollowUpsOpen(true), ref: followUpsButton, count: followUps.data?.open_total ?? 0 },
        } : undefined}
      />
      {/* Rooms follow the agent grid, one card per row (FS-02.R71). */}
      <RoomList project={id} />
      {bgMenu && createPortal(
        <div className="context-menu" data-ui="context-menu" role="menu" ref={bgMenuPlacement.ref} style={bgMenuPlacement.style}>
          <button type="button" role="menuitem" data-slot="item" onClick={() => choose("newAgent")}>New agent</button>
          {bgMenu.renameable && <button type="button" role="menuitem" data-slot="item" onClick={() => choose("renameGroup")}>Rename group</button>}
          {bgMenu.moves && <>
            <button type="button" role="menuitem" data-slot="item" disabled={!bgMenu.moves.up} onClick={() => reorderGroup(-1)}>Move up</button>
            <button type="button" role="menuitem" data-slot="item" disabled={!bgMenu.moves.down} onClick={() => reorderGroup(1)}>Move down</button>
            <button type="button" role="menuitem" data-slot="item" disabled={!bgMenu.moves.sort} onClick={() => reorderGroup(0)}>Sort groups A–Z</button>
          </>}
          {canThinkTank && <button type="button" role="menuitem" data-slot="item" onClick={() => choose("thinkTank")}>New think tank</button>}
        </div>,
        document.body,
      )}
      {followUpsOpen && project && (
        <ProjectFollowUpsDialog projectId={id} title={project.title} returnFocus={followUpsButton} onClose={() => setFollowUpsOpen(false)} />
      )}
      {filesOpen && project && (
        <ProjectFilesDialog projectId={id} title={project.title} resourceDir={project.resource_dir} returnFocus={filesButton} onClose={() => setFilesOpen(false)} />
      )}
    </section>
  );
}
