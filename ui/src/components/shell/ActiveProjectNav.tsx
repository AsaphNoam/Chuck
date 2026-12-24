import React, { useMemo } from "react";
import { NavLink, useMatch } from "react-router-dom";
import { useProjects } from "../../api/config";
import type { AgentState } from "../../api/types";
import { capVisible } from "../../lib/navCap";
import { OverflowMenu } from "./OverflowMenu";
import type { ProjectResponse } from "../../schemas/project";
import { useAgentStore } from "../../store/agentStore";

type ProjectCatalog = Record<string, Omit<ProjectResponse, "project">>;

export interface ActiveProjectEntry {
  id: string;
  title: string;
  color: readonly [number, number, number];
  /** Running agents in the middle of a turn (FS-02.R90). */
  busy: number;
}

export function deriveActiveProjects(
  projects: ProjectCatalog | undefined,
  agents: Record<string, AgentState>,
  currentProjectID: string | undefined,
) {
  if (!projects) return { visible: [], overflow: [] };

  const active = Object.values(agents).filter((agent) => agent.running && !agent.archived);
  const eligible = new Set(active.map((agent) => agent.project));
  const busy = new Map<string, number>();
  for (const agent of active) {
    if (agent.state === "busy") busy.set(agent.project, (busy.get(agent.project) ?? 0) + 1);
  }
  if (currentProjectID && projects[currentProjectID] && !projects[currentProjectID].archived) {
    eligible.add(currentProjectID);
  }

  const entries = [...eligible]
    .filter((id) => projects[id] && !projects[id].archived)
    .map((id): ActiveProjectEntry => ({ id, title: projects[id].title, color: projects[id].color, busy: busy.get(id) ?? 0 }))
    .sort((a, b) => a.title.localeCompare(b.title) || a.id.localeCompare(b.id));

  return capVisible(entries, ({ id }) => id === currentProjectID);
}

export function ActiveProjectNav() {
  const { data: projects } = useProjects();
  const agents = useAgentStore((state) => state.agents);
  const projectMatch = useMatch("/project/:projectId");
  const agentMatch = useMatch("/agent/:agentId");
  const currentProjectID = projectMatch?.params.projectId
    ?? (agentMatch?.params.agentId ? agents[agentMatch.params.agentId]?.project : undefined);
  const { visible, overflow } = useMemo(
    () => deriveActiveProjects(projects, agents, currentProjectID),
    [projects, agents, currentProjectID],
  );

  return <ProjectNav visible={visible} overflow={overflow} currentProjectID={currentProjectID} />;
}

export function ProjectNav({ visible, overflow, currentProjectID }: {
  visible: ActiveProjectEntry[];
  overflow: ActiveProjectEntry[];
  currentProjectID?: string;
}) {
  if (!visible.length) return null;
  const hiddenBusy = overflow.reduce((sum, project) => sum + project.busy, 0);

  return (
    <nav className="project-nav" aria-label="Active projects">
      {visible.map((project) => <ProjectLink key={project.id} project={project} selected={project.id === currentProjectID} />)}
      {overflow.length > 0 && (
        <OverflowMenu
          count={overflow.length}
          label={withBusy(`${overflow.length} more active ${overflow.length === 1 ? "project" : "projects"}`, hiddenBusy)}
          badge={<BusyRing count={hiddenBusy} />}
          closeKey={currentProjectID}
          className="project-nav-overflow"
          menuClassName="project-nav-menu"
        >
          {overflow.map((project) => <ProjectLink key={project.id} project={project} menu />)}
        </OverflowMenu>
      )}
    </nav>
  );
}

function withBusy(name: string, busy: number) {
  return busy ? `${name}: ${busy} busy ${busy === 1 ? "agent" : "agents"}` : name;
}

/** The count inside a slowly turning arc (FS-12.R75). Its link or button names the count. */
function BusyRing({ count }: { count: number }) {
  if (!count) return null;
  return (
    <span className="project-nav-busy" aria-hidden="true">
      <svg viewBox="0 0 20 20">
        <circle cx="10" cy="10" r="9" />
        <circle cx="10" cy="10" r="9" pathLength="360" />
      </svg>
      {count}
    </span>
  );
}

function ProjectLink({ project, menu = false, selected = false }: { project: ActiveProjectEntry; menu?: boolean; selected?: boolean }) {
  const name = withBusy(project.title, project.busy);
  return (
    <NavLink
      to={`/project/${encodeURIComponent(project.id)}`}
      title={name}
      aria-label={name}
      role={menu ? "menuitem" : undefined}
      className={({ isActive }) => isActive || selected ? "active" : undefined}
    >
      <span style={{ "--ad-project-accent": `rgb(${project.color.join(",")})` } as React.CSSProperties}>{project.title}</span>
      <BusyRing count={project.busy} />
    </NavLink>
  );
}
