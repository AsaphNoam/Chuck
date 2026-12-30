import { AutoGrowTextarea } from "../components/ui";
import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { listPipelineTemplates, pipelineDiagnostics, sharedWorkspaceConflicts, startPipelineRun } from "../api/pipelines";
import type { AgentState } from "../api/types";
import { deriveDashboardProjects } from "../features/dashboard/projectDashboardData";
import { getHome, phoneFetch } from "./api";
import { useConnection } from "./connection";
import { navigate, usePhoneOverlay } from "./router";
import { PhoneIcon } from "./PhoneIcon";
import { PhoneSheet } from "./PhoneSheet";
import { useGroupActions } from "../components/groups/GroupActions";
import { groupAgents, mostRecentMessageFirst } from "../lib/groups";
import { placeSideChats } from "../features/sideChat/placement";
import { personaLabel } from "../lib/personas";
import { agentStateSummary, countNoun } from "../lib/agentStateCounts";
import { agentStatus } from "../lib/agentStatus";
import { AgentActions, AgentPress } from "./AgentActions";
import { NewAgentForm } from "./NewAgentForm";
import { ProjectQuota } from "./ProjectQuota";
import { usePhoneGroupChoices } from "./groupChoices";
import type { PipelineStartRequest } from "../schemas/pipeline";
import { focusStartDiagnostic, startDiagnosticText } from "../features/pipelines/startDiagnostics";
import { pipelineActionError, pipelineOptionLabels, pipelineStageLabels } from "../features/pipelines/pipelineLabels";
import { hostNoun } from "../lib/host";

function StartPipeline({ project, onClose }: { project: string; onClose: () => void }) {
  const offline = useConnection((state) => state.link !== "connected");
  const templates = useQuery({ queryKey: ["templates"], queryFn: listPipelineTemplates });
  const valid = (templates.data ?? []).filter((template) => template.valid);
  const [templateID, setTemplateID] = useState("");
  const template = valid.find((item) => item.id === templateID) ?? valid[0];
  const [name, setName] = useState("");
  const [customNameOpen, setCustomNameOpen] = useState(false);
  const [goal, setGoal] = useState("");
  const [inputs, setInputs] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<{ text: string; field?: string } | null>(null);
  const [worktree, setWorktree] = useState(false);
  const [branch, setBranch] = useState("");
  const [base, setBase] = useState("");
  const [shared, setShared] = useState<{ request: PipelineStartRequest; conflicts: { name: string }[] } | null>(null);
  const formRef = useRef<HTMLFormElement>(null);

  useEffect(() => {
    if (!busy && error?.field) focusStartDiagnostic(formRef.current, error.field);
  }, [busy, error]);

  if (templates.isLoading) return <p className="phone-empty">Loading pipeline templates…</p>;
  if (templates.isError && !template) return <p className="phone-error" role="alert">Could not load pipeline templates. Reopen this form to try again.</p>;
  if (!template) return <p className="phone-empty">No valid pipeline templates. Create one on the {hostNoun()}.</p>;

  const runName = name.trim() || template.template.title;
  const requiredMissing = template.template.inputs.some((input) => input.required && !inputs[input.name]?.trim());
  const cannotStart = offline || busy || !goal.trim() || requiredMissing || (worktree && !branch.trim());
  const edit = () => { setShared(null); setError(null); };
  const submit = async (acknowledged?: PipelineStartRequest) => {
    if (cannotStart) return;
    const request: PipelineStartRequest = acknowledged ?? {
      request_id: crypto.randomUUID(),
      template_id: template.id,
      display_name: runName,
      project,
      goal,
      inputs: Object.fromEntries(template.template.inputs.filter(({ name }) => name in inputs).map(({ name }) => [name, inputs[name]])),
      orchestrator: { backend: "", model: "", effort: "", fast: false },
      dedicated_assignments: {},
      ...(worktree ? { workspace: { mode: "new_worktree", branch: branch.trim(), ...(base.trim() ? { base: base.trim() } : {}) } } : {}),
    };
    setBusy(true);
    setError(null);
    setShared(null);
    try {
      const result = await startPipelineRun(request, Boolean(acknowledged));
      navigate(`/run/${encodeURIComponent(result.run.run.run_id)}`);
    } catch (err) {
      const conflicts = sharedWorkspaceConflicts(err);
      if (conflicts.length) {
        setShared({ request, conflicts });
      } else {
        const issues = pipelineDiagnostics(err);
        if (issues.some((issue) => issue.field === "display_name")) setCustomNameOpen(true);
        setError({ text: issues.length ? issues.map((item) => startDiagnosticText(item, undefined, pipelineStageLabels(template.template.stages))).join(" ") : pipelineActionError(err), field: issues[0]?.field });
      }
    } finally {
      setBusy(false);
    }
  };

  return <form ref={formRef} className="phone-card phone-form" aria-label="Start pipeline" onChange={edit} onSubmit={(event) => { event.preventDefault(); void submit(); }}>
    <h2>Start pipeline</h2>
    <label className="phone-field" data-field="template_id">Template<select disabled={busy} value={template.id} onChange={(event) => setTemplateID(event.target.value)}>{pipelineOptionLabels(valid.map((item) => [item.id, item.template.title]), "template").map(([id, title]) => <option key={id} value={id}>{title}</option>)}</select></label>
    <label className="phone-field" data-field="goal">Run goal<AutoGrowTextarea disabled={busy} rows={3} value={goal} onChange={(event) => setGoal(event.target.value)} /></label>
    {customNameOpen || name ? <label className="phone-field" data-field="display_name">Run name (optional)<input autoFocus={customNameOpen} disabled={busy} value={name} placeholder={template.template.title} onChange={(event) => setName(event.target.value)} /></label>
      : <p><span>Run name: {runName}</span>{" "}<button type="button" onClick={() => setCustomNameOpen(true)}>Use a custom name</button></p>}
    {template.template.inputs.map((input) => <label key={input.name} className="phone-field" data-field={`inputs.${input.name}`}>{input.name}{input.required ? " (required)" : " (optional)"}<input disabled={busy} value={inputs[input.name] ?? ""} onChange={(event) => setInputs({ ...inputs, [input.name]: event.target.value })} /></label>)}
    <label className="phone-field" data-field="workspace">Workspace<select disabled={busy} value={worktree ? "new_worktree" : "project"} onChange={(event) => setWorktree(event.target.value === "new_worktree")}><option value="project">Project checkout</option><option value="new_worktree">New worktree</option></select></label>
    {worktree ? <><p className="phone-meta">The whole run shares one new checkout of this project on a new branch. The project itself is unchanged.</p><label className="phone-field" data-field="workspace.branch">Branch<input disabled={busy} value={branch} placeholder="New branch name" onChange={(event) => setBranch(event.target.value)} /></label><label className="phone-field" data-field="workspace.base">Base (optional)<input disabled={busy} value={base} placeholder="Project's base branch" onChange={(event) => setBase(event.target.value)} /></label></> : <p className="phone-meta">Agents work in the project's current checkout.</p>}
    {error && <p className="phone-error" role="alert">{error.text}</p>}
    {shared && <div className="phone-card"><p>Other work is using this workspace: {shared.conflicts.map((item) => item.name).join(", ")}.</p><button type="button" disabled={cannotStart} onClick={() => void submit(shared.request)}>Start anyway</button></div>}
    <div className="phone-actions"><button type="button" onClick={onClose}>Cancel</button><button className="ad-button-primary" type="submit" disabled={cannotStart}>Start pipeline</button></div>
  </form>;
}

export function ProjectScreen({ projectID }: { projectID: string }) {
  const agents = useConnection((state) => state.agents); const revision = useConnection((state) => state.revision);
  const { value: form, open: openForm, close: closeForm } = usePhoneOverlay<"agent" | "pipeline">(`project-form:${projectID}`);
  const [newGroup, setNewGroup] = useState("");
  const offline = useConnection((state) => state.link !== "connected");
  const roleCatalog = useQuery({ queryKey: ["roles", revision], queryFn: () => phoneFetch<Record<string, { title: string; system_prompt?: string; skip_permissions?: boolean | null; chuck_aware?: boolean | null }>>("/api/roles"), placeholderData: (previous) => previous });
  // Project configuration follows the live revision so desktop archival reaches an open screen (FS-20.R39).
  const projects = useQuery({ queryKey: ["projects", revision], queryFn: () => phoneFetch<Record<string, { title: string; color: [number, number, number]; archived?: boolean; group_order?: string[] }>>("/api/projects"), placeholderData: (previous) => previous });
  const home = useQuery({ queryKey: ["home", revision], queryFn: getHome, placeholderData: (previous) => previous });
  const project = useMemo(() => deriveDashboardProjects(projects.data, agents).find((item) => item.id === projectID), [agents, projectID, projects.data]);
  const groupActions = useGroupActions({ project: projectID, projectTitle: project?.title, disabled: offline });
  const groups = useMemo(() => groupAgents(project?.agents ?? [], mostRecentMessageFirst, projects.data?.[projectID]?.group_order), [project?.agents, projectID, projects.data]);
  const choices = usePhoneGroupChoices((state) => state.choices);
  const toggleGroup = usePhoneGroupChoices((state) => state.toggle);
  const [actionAgent, setActionAgent] = useState<string | null>(null);
  if (projects.data?.[projectID]?.archived) return <p className="phone-empty">Archived on the {hostNoun()}. <button type="button" className="phone-link ad-button-secondary" onClick={() => navigate("/")}>Home</button></p>;
  if (!project) return <p className="phone-empty">{projects.data ? `This project is no longer on the ${hostNoun()}.` : "Loading…"} <button type="button" className="phone-link ad-button-secondary" onClick={() => navigate("/")}>Home</button></p>;
  const runs = (home.data?.active_runs ?? []).filter((run) => run.project === projectID);
  const roleLabel = (id: string) => roleCatalog.data?.[id] ? personaLabel(id, roleCatalog.data[id]) : id;
  return <div className="phone-project">
    <header className="phone-page-heading phone-project-heading"><span className="phone-eyebrow">Project</span><h1>{project.title}</h1><ProjectQuota agents={Object.values(agents)} /><p>{countNoun(project.agents.length, "agent")} · {project.stateSummary}</p></header>
    <div className="phone-actions"><button type="button" className="ad-button-primary" onClick={() => { setNewGroup(""); openForm("agent"); }}><PhoneIcon name="plus" size={16} />New agent</button><button type="button" onClick={() => openForm("pipeline")}><PhoneIcon name="pipeline" size={16} />Start pipeline</button></div>
    {form && <PhoneSheet title={form === "agent" ? "New agent" : "Start pipeline"} centered={form === "agent"} onClose={closeForm}>{form === "agent" ? <NewAgentForm project={projectID} initialGroup={newGroup} onClose={closeForm} /> : <StartPipeline project={projectID} onClose={closeForm} />}</PhoneSheet>}
    {groupActions.feedback}
    {actionAgent && <AgentActions agentId={actionAgent} onClose={() => setActionAgent(null)} />}
    {runs.length > 0 && <section className="phone-section" aria-label="Active runs"><div className="phone-section-title"><h2>Active pipelines</h2><span className="phone-count">{countNoun(runs.length, "run")}</span></div><ul className="phone-list">{runs.map((run) => <li key={run.id}><button className="phone-row phone-run-card" type="button" onClick={() => navigate(`/run/${encodeURIComponent(run.id)}`)}><span className="phone-attention-meta"><span><PhoneIcon name="pipeline" size={16} />Pipeline</span><PhoneIcon name="arrow" size={17} /></span><span className="phone-row-title">{run.title}</span><span className="phone-row-reason">{run.reason}</span>{run.stage_number && run.stage_count ? <span className="phone-row-meta">Stage {run.stage_number} of {run.stage_count}</span> : null}</button></li>)}</ul></section>}
    <section className="phone-section" aria-label="Agents">
      <div className="phone-section-title">
        <h2>Agents</h2>
        <span className="phone-count">{countNoun(project.agents.length, "agent")}</span>
      </div>
      {project.agents.length === 0 ? <p className="phone-empty">No agents yet.</p> : <div className="phone-agent-groups">
        {groups.map((group) => {
          const isCollapsed = !choices[JSON.stringify([projectID, group.key])];
          const running = group.agents.filter((agent) => agent.running).length;
          const { roots, children } = placeSideChats(group.agents);
          return <section className="phone-agent-group" key={group.key} aria-label={`${group.label} group`}>
            <header className="phone-agent-group-header">
              <button type="button" aria-expanded={!isCollapsed} onClick={() => toggleGroup(projectID, group.key)}>
                <PhoneIcon name="down" size={18} />
                <span className="phone-agent-group-label">
                  <strong>{group.label}</strong>
                  <span>{countNoun(group.agents.length, "agent")} · {agentStateSummary(group.agents)}</span>
                </span>
              </button>
              <button type="button" className="phone-group-new" aria-label={`New agent in ${group.label}`} title={`New agent in ${group.label}`} disabled={offline} onClick={() => { setNewGroup(group.key === "_ungrouped" ? "" : group.key); openForm("agent"); }}>
                <PhoneIcon name="plus" size={18} />
              </button>
              <span className="phone-agent-group-actions">
                <button type="button" className="ad-button-danger" disabled={offline || groupActions.pending || running === 0} onClick={() => groupActions.open("stop", group, group.agents)}>Stop group</button>
                <button type="button" className="ad-button-danger" disabled={offline || groupActions.pending} onClick={() => groupActions.open("archive", group, group.agents)}>Archive group</button>
              </span>
            </header>
            {!isCollapsed && <ul className="phone-list phone-agent-list">
              {roots.map((agent: AgentState) => <AgentPress key={agent.agent_id} onOpen={() => setActionAgent(agent.agent_id)}>
                <button type="button" data-tone={agentStatus(agent).state} className={`phone-row phone-agent-row${agent.running ? "" : " phone-row-stopped"}`} onClick={() => navigate(`/agent/${encodeURIComponent(agent.agent_id)}`)}>
                  <span className="phone-avatar"><PhoneIcon name="agent" /></span>
                  <span className="phone-row-text">
                    <span className="phone-row-title">{agent.name || `${roleLabel(agent.role)}@${project.id}`}</span>
                    <span className="phone-row-reason">{agent.detail || roleLabel(agent.role)}</span>
                    <span className="phone-row-meta">{roleLabel(agent.role)} · {agent.backend} · {agent.model}</span>
                  </span>
                  <span className="phone-agent-status">
                    <span className="phone-status" data-tone={agentStatus(agent).state}>{agentStatus(agent).label}</span>
                    <PhoneIcon name="arrow" size={16} />
                  </span>
                </button>
                {!!children.get(agent.agent_id)?.length && <ul className="side-chat-child-list" aria-label="Linked Side Chats"
                  onTouchStart={(event) => event.stopPropagation()} onContextMenu={(event) => event.stopPropagation()} onKeyDown={(event) => event.stopPropagation()}>
                  {children.get(agent.agent_id)?.map((child) => <AgentPress key={child.agent_id} onOpen={() => setActionAgent(child.agent_id)}>
                    <button type="button" className="ad-button-secondary" onClick={() => navigate(`/agent/${encodeURIComponent(child.agent_id)}`)}>{child.name}</button>
                    <span>{agentStatus(child).label}{child.unread_messages ? ` · Mail ${child.unread_messages}` : ""}</span>
                  </AgentPress>)}
                </ul>}
              </AgentPress>)}
            </ul>}
          </section>;
        })}
      </div>}
    </section>
  </div>;
}
