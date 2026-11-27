import { useEffect, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { launchAgent } from "../api/client";
import { getRuntimeOptions, phoneFetch } from "./api";
import { useConnection } from "./connection";
import { navigate } from "./router";
import { PhoneIcon } from "./PhoneIcon";
import { useSuggestedName } from "../features/launch/useSuggestedName";
import { GroupPicker, groupNameError, projectGroupLabels } from "../components/ui/GroupPicker";
import { isCanonicalNoPersona, personaLabel } from "../lib/personas";
import { displayLabel, displayLabels, projectTitle } from "../lib/labels";

const errorText = (error: unknown) => error instanceof Error ? error.message : String(error);

type Runtime = { backend: string; model: string; effort: string; fast: boolean };

/** One runtime field titled above its value: a button that advances to the next
 *  choice and wraps, or readable text for a single choice (FS-20.R61, TS-08.R181). */
function CycleChoice<T>({ field, choices, current, label, onPick, disabled }: {
  field: string;
  choices: T[];
  current: T;
  label: (choice: T) => string;
  onPick: (choice: T) => void;
  disabled: boolean;
}) {
  const index = choices.indexOf(current);
  if (choices.length < 2) {
    return <div className="phone-runtime-item"><span className="phone-runtime-field">{field}</span><span className="phone-runtime-fixed">{label(current)}</span></div>;
  }
  const next = choices[(index + 1) % choices.length];
  // The title is visual; the button's own name carries the field for assistive technology.
  return <div className="phone-runtime-item">
    <span className="phone-runtime-field" aria-hidden="true">{field}</span>
    <button type="button" className="phone-model-switch phone-runtime-choice" aria-label={`${field} ${label(current)}; change to ${label(next)}`} disabled={disabled} onClick={() => onPick(next)}><span>{label(current)}</span><PhoneIcon name="cycle" size={14} /></button>
  </div>;
}

/** Phone launch runtime: Backend, Model and Effort cycle in place and Fast mode
 *  toggles, all in the open form's one draft (FS-20.R61–R62, TS-08.R181).
 *  Untouched fields stay blank so the launch resolver picks its defaults. */
function RuntimeCycle({ value, onChange, disabled }: { value: Runtime; onChange: (value: Runtime) => void; disabled: boolean }) {
  const options = useQuery({ queryKey: ["runtime-options"], queryFn: getRuntimeOptions });
  const backends = options.data?.backends ?? [];
  const backend = backends.find((item) => item.id === value.backend) ?? backends.find((item) => item.default) ?? backends[0];
  const models = backend?.models ?? [];
  const model = models.find((item) => item.id === value.model) ?? models.find((item) => item.id === backend?.default_model) ?? models[0];
  if (!backend || !model) return null;
  // A blank effort is the resolver's default, which is the model's default effort when it has one.
  const effort = value.effort || model.default_effort || "";
  const efforts = model.default_effort ? model.efforts : ["", ...model.efforts];
  const pickBackend = (next: typeof backend) => {
    const nextModel = next.models.find((item) => item.id === next.default_model) ?? next.models[0];
    onChange({ backend: next.id, model: nextModel?.id ?? "", effort: nextModel?.default_effort ?? "", fast: false });
  };
  const pickModel = (next: typeof model) => onChange({ backend: backend.id, model: next.id, effort: next.default_effort ?? "", fast: false });
  // Effort and Fast mode overrides bind to the displayed backend and model.
  const bound = { backend: backend.id, model: model.id };
  return <div className="phone-runtime-cycle" role="group" aria-label="Runtime">
    <CycleChoice field="Backend" choices={backends} current={backend} label={(item) => item.name || item.id} onPick={pickBackend} disabled={disabled} />
    <CycleChoice field="Model" choices={models} current={model} label={(item) => item.name || item.id} onPick={pickModel} disabled={disabled} />
    {model.efforts.length > 0 && <CycleChoice field="Effort" choices={efforts} current={effort} label={(item) => item || "Model default"} onPick={(next) => onChange({ ...value, ...bound, effort: next })} disabled={disabled} />}
    {/* The desktop chat's Fast mode switch: a native checkbox drawn as a sliding toggle. */}
    {model.fast && <div className="phone-runtime-item">
      <span className="phone-runtime-field" aria-hidden="true">Fast mode</span>
      <label className="chat-fast-toggle phone-runtime-toggle"><input type="checkbox" aria-label="Fast mode" checked={value.fast} disabled={disabled} onChange={(event) => onChange({ ...value, ...bound, fast: event.target.checked })} /></label>
    </div>}
  </div>;
}

/** The phone's normal chat-agent launch (FS-20.R40). A project page fixes the
 *  project and opens the new agent. An annotation New agent prefills the
 *  source's persona and project, lets the person choose another active project,
 *  and hands the launched id back instead of navigating (FS-13.R30). */
export function NewAgentForm({ project: initialProject, initialGroup = "", initialRole, chooseProject = false, onClose, onLaunched, onBusyChange, summary }: {
  project: string;
  initialGroup?: string;
  initialRole?: string;
  chooseProject?: boolean;
  onClose: () => void;
  onLaunched?: (agentId: string) => void;
  /** Reports a pending launch so the owner can keep the form open through it. */
  onBusyChange?: (busy: boolean) => void;
  /** What happens after launch, shown under the heading. */
  summary?: string;
}) {
  const offline = useConnection((state) => state.link !== "connected");
  const roles = useQuery({ queryKey: ["roles"], queryFn: () => phoneFetch<Record<string, { title: string; system_prompt?: string; skip_permissions?: boolean | null; chuck_aware?: boolean | null }>>("/api/roles") });
  const config = useQuery({ queryKey: ["config"], queryFn: () => phoneFetch<{ default_role?: string }>("/api/config") });
  const projects = useQuery({ queryKey: ["projects"], queryFn: () => phoneFetch<Record<string, { title: string; archived?: boolean }>>("/api/projects"), enabled: chooseProject });
  const [project, setProject] = useState(initialProject);
  const [role, setRole] = useState(initialRole ?? "");
  const [name, setName] = useSuggestedName(role);
  const [runtime, setRuntime] = useState<Runtime>({ backend: "", model: "", effort: "", fast: false });
  const allAgents = useConnection((state) => state.agents);
  const groups = useMemo(() => projectGroupLabels(allAgents, project), [allAgents, project]);
  const [group, setGroup] = useState(initialGroup);
  const groupInvalid = !!groupNameError(group);
  const [busy, setBusy] = useState(false); const [error, setError] = useState("");
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const roleEntries = Object.entries(roles.data ?? {});
  const personaLabels = roleEntries.map(([id, value]) => [id, personaLabel(id, value)] as [string, string]);
  const roleID = role;
  const roleInvalid = Boolean(role && roles.data && !roles.data[role]);
  // Only active configured projects can receive a launch.
  const projectChoices = Object.entries(projects.data ?? {}).filter(([id, value]) => !value.archived || id === project);
  const projectInvalid = chooseProject && !!projects.data && (!projects.data[project] || !!projects.data[project].archived);
  useEffect(() => { if (roleInvalid || projectInvalid) setAdvancedOpen(true); }, [roleInvalid, projectInvalid]);
  useEffect(() => {
    if (role || !roles.data || (!config.data && !config.isError)) return;
    const configured = config.data?.default_role;
    if (configured && roles.data[configured]) setRole(configured);
    else if (roleEntries.some(([id, value]) => isCanonicalNoPersona(id, value))) setRole("default");
    else setRole(roleEntries[0]?.[0] ?? "");
  }, [config.data, config.isError, role, roleEntries, roles.data]);
  const submit = async () => {
    if (!roleID || roleInvalid || projectInvalid || groupInvalid) return;
    setBusy(true); setError(""); onBusyChange?.(true);
    try {
      const result = await launchAgent({ project, role: roleID, name: name.trim() || undefined, group: group.trim() || undefined, ...runtime });
      if (onLaunched) onLaunched(result.agent.agent_id);
      else navigate(`/agent/${encodeURIComponent(result.agent.agent_id)}`);
    } catch (err) { setError(errorText(err)); setAdvancedOpen(true); }
    finally { setBusy(false); onBusyChange?.(false); }
  };
  const projectLabel = projectTitle(projects.data, project);
  return <form className="phone-card phone-form" aria-label="New agent" onSubmit={(event) => { event.preventDefault(); void submit(); }}>
    <h2>New agent</h2>
    <p className="phone-meta">{roleID ? displayLabel(personaLabels, roleID) || roleID : "Loading persona…"} · Chat{chooseProject && projectLabel ? ` · ${projectLabel}` : ""}{group.trim() ? ` · ${group.trim()}` : ""}</p>
    {summary && <p className="phone-meta">{summary}</p>}
    <RuntimeCycle value={runtime} onChange={setRuntime} disabled={busy} />
    <details open={advancedOpen} onToggle={(event) => setAdvancedOpen(event.currentTarget.open)}>
      <summary>Advanced</summary>
      {chooseProject && <label className="phone-field">Project<select value={project} onChange={(event) => { setProject(event.target.value); setGroup(""); }}>
        {!projects.data?.[project] && <option value={project}>{projectLabel || "Loading…"}</option>}
        {projectChoices.map(([id, value]) => <option key={id} value={id}>{projectTitle(projects.data, id)}{value.archived ? " (archived)" : ""}</option>)}
      </select></label>}
      {projectInvalid && <p className="phone-error">This project is unavailable. Choose another project.</p>}
      <label className="phone-field">Persona<select value={roleID} onChange={(event) => setRole(event.target.value)}>
        {roleInvalid && <option value={roleID}>{roleID} (unavailable)</option>}
        {displayLabels(personaLabels).map(([id, label]) => <option key={id} value={id}>{label}</option>)}
      </select></label>
      {roleInvalid && <p className="phone-error">This persona is unavailable. Choose another persona.</p>}
      <label className="phone-field">Name <input value={name} onChange={(event) => setName(event.target.value)} /></label>
      <label className="phone-field">Group<GroupPicker id="phone-new-agent-group" value={group} groups={groups} onChange={setGroup} /></label>
    </details>
    {error && <p className="phone-error" role="alert">{error}</p>}
    <div className="phone-actions"><button type="button" onClick={onClose} disabled={busy}>Cancel</button><button className="ad-button-primary" type="submit" disabled={offline || busy || !roleID || roleInvalid || projectInvalid || groupInvalid}>{onLaunched ? "Launch and send" : "Create agent"}</button></div>
  </form>;
}
