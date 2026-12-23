import { AutoGrowTextarea } from "../../components/ui";
import * as Dialog from "@radix-ui/react-dialog";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import { useBackends, useConfig, useProjects, useRoles } from "../../api/config";
import { personaLabel } from "../../lib/personas";
import { resetRuntimeForBackend, resetRuntimeForModel } from "../../lib/runtimeSelection";
import {
  pipelineDiagnostics,
  previewPipelineWorkspace,
  sharedWorkspaceConflicts,
  type PipelineWorkspacePreview,
  usePipelineTemplates,
  useStartPipelineRun,
} from "../../api/pipelines";
import type {
  PipelineDiagnostic,
  PipelineProposal,
  PipelineRuntimeAssignment,
  PipelineStartRequest,
  PipelineWorkspaceConflict,
  PipelineWorkspaceSelection,
} from "../../schemas/pipeline";
import type { Backend, BackendsConfig } from "../../schemas/backends";
import { projectTitle } from "../../lib/labels";
import { describeWorkspace } from "./proposalSummary";
import { pipelineActionError, pipelineOptionLabels, pipelineParticipantLabel, pipelineStageLabels, workspaceConflictLines } from "./pipelineLabels";
import { focusStartDiagnostic, isRuntimeDiagnostic, startDiagnosticField, startDiagnosticText } from "./startDiagnostics";

type Assignment = PipelineStartRequest["orchestrator"];
type RoomAssignments = NonNullable<PipelineStartRequest["think_tank_assignments"]>;
type RuntimeSlot = { key: string; label: string; editLabel?: string; field: string; value: Assignment; set: (value: Assignment) => void };

function groupRuntimes(slots: RuntimeSlot[], catalog: BackendsConfig | undefined) {
  const groups = new Map<string, RuntimeSlot[]>();
  for (const slot of slots) {
    const { backend, model, effort, fast } = slot.value;
    const resolvedEffort = effort || resetRuntimeForModel(catalog, backend, model).effort;
    const key = catalog?.backends[backend]?.models[model] ? JSON.stringify([backend, model, resolvedEffort, fast]) : slot.field;
    const group = groups.get(key);
    if (group) group.push(slot);
    else groups.set(key, [slot]);
  }
  return [...groups.values()];
}

function requestID() {
  return typeof crypto !== "undefined" && "randomUUID" in crypto
    ? `ui_${crypto.randomUUID()}`
    : `ui_${Date.now()}_${Math.random().toString(16).slice(2)}`;
}

function RuntimeAssignment({ label, field, number = 1, value, catalog, entries, onChange }: {
  label: string;
  field: string;
  number?: number;
  value: PipelineRuntimeAssignment;
  catalog: BackendsConfig | undefined;
  entries: [string, Backend][];
  onChange: (value: PipelineRuntimeAssignment) => void;
}) {
  const backend = catalog?.backends[value.backend];
  return <div className="pipeline-runtime-row" data-field={field}>
    <span className="pipeline-stage-number">{number}</span>
    <strong className="pipeline-runtime-label">{label}</strong>
    <div className="pipeline-runtime-fields">
    <label className="form-field"><span>Backend</span><select value={value.backend} onChange={(event) => onChange({ ...resetRuntimeForBackend(catalog, event.target.value), fast: false })}><option value="">Select configured backend</option>{pipelineOptionLabels(entries.map(([backendID, item]) => [backendID, item.name]), "backend").map(([backendID, name]) => <option key={backendID} value={backendID}>{name}</option>)}</select></label>
    <label className="form-field"><span>Model</span><select value={value.model} onChange={(event) => onChange({ ...resetRuntimeForModel(catalog, value.backend, event.target.value), fast: false })}><option value="">Select configured model</option>{pipelineOptionLabels(Object.entries(backend?.models ?? {}).map(([modelID, model]) => [modelID, model.name]), "model").map(([modelID, name]) => <option key={modelID} value={modelID}>{name}</option>)}</select></label>
    {(backend?.models[value.model]?.efforts ?? []).length > 0 && <label className="form-field pipeline-runtime-effort"><span>Effort</span><select value={value.effort} onChange={(event) => onChange({ ...value, effort: event.target.value })}>{!value.effort && <option value="">Model default</option>}{(backend?.models[value.model]?.efforts ?? []).map((effort) => <option key={effort} value={effort}>{effort}</option>)}</select></label>}
    {backend?.models[value.model]?.fast && <label className="form-field pipeline-runtime-speed"><span>Speed</span><span className="pipeline-check"><input type="checkbox" checked={value.fast} onChange={(event) => onChange({ ...value, fast: event.target.checked })} /> Fast mode</span></label>}
    </div>
  </div>;
}

function runtimeSummary(value: PipelineRuntimeAssignment, catalog: BackendsConfig | undefined) {
  const backends = catalog?.backends;
  const backend = backends?.[value.backend];
  const model = backend?.models[value.model];
  const backendLabel = pipelineOptionLabels(Object.entries(backends ?? {}).map(([id, item]) => [id, item.name]), "backend").find(([id]) => id === value.backend)?.[1] ?? (value.backend ? "Backend unavailable" : "Choose a backend");
  const modelLabel = pipelineOptionLabels(Object.entries(backend?.models ?? {}).map(([id, item]) => [id, item.name]), "model").find(([id]) => id === value.model)?.[1] ?? (value.model ? "model unavailable" : "choose a model");
  const fastLabel = value.fast ? "Fast mode on" : model?.fast ? "Fast mode off" : "";
  const effort = value.effort || resetRuntimeForModel(catalog, value.backend, value.model).effort;
  return [backendLabel, modelLabel, effort, fastLabel].filter(Boolean).join(" · ");
}

export function RunStartForm({
  proposal: proposalSeed,
  onStarted,
  stepMode = false,
  onCancel,
}: {
  proposal?: Extract<PipelineProposal, { kind: "start_run" }> | null;
  onStarted: (runID: string) => void;
  stepMode?: boolean;
  onCancel?: () => void;
}) {
  const templates = usePipelineTemplates();
  const projects = useProjects();
  const backends = useBackends();
  const config = useConfig();
  const { data: roles } = useRoles();
  const roleLabel = (id: string) => roles?.[id]?.title ? personaLabel(id, roles[id]) : "Persona unavailable";
  const start = useStartPipelineRun();
  const workspaceGroup = useId();
  const [templateID, setTemplateID] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [customNameOpen, setCustomNameOpen] = useState(false);
  const [project, setProject] = useState("");
  const [goal, setGoal] = useState("");
  const [inputs, setInputs] = useState<Record<string, string>>({});
  const [orchestrator, setOrchestrator] = useState<PipelineStartRequest["orchestrator"]>({ backend: "", model: "", effort: "", fast: false });
  const [dedicatedAssignments, setDedicatedAssignments] = useState<PipelineStartRequest["dedicated_assignments"]>({});
  const [roomAssignments, setRoomAssignments] = useState<RoomAssignments>({});
  const [workspaceMode, setWorkspaceMode] = useState<"project" | "new_worktree">("project");
  const [branch, setBranch] = useState("");
  const [base, setBase] = useState("");
  const [proposal, setProposal] = useState<typeof proposalSeed>();
  const [pendingRequest, setPendingRequest] = useState<PipelineStartRequest | null>(null);
  const [conflicts, setConflicts] = useState<PipelineWorkspaceConflict[]>([]);
  const conflictLines = workspaceConflictLines(conflicts);
  const [diagnostics, setDiagnostics] = useState<PipelineDiagnostic[]>([]);
  const [notice, setNotice] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [step, setStep] = useState(0);
  const [plan, setPlan] = useState<PipelineWorkspacePreview | null>(null);
  const [planning, setPlanning] = useState(false);
  const previewSeq = useRef(0);
  const [runtimeOpen, setRuntimeOpen] = useState(false);
  const [seededTemplate, setSeededTemplate] = useState<unknown>(null);
  const [runtimeSource, setRuntimeSource] = useState<"defaults" | "proposal" | "selected">("defaults");
  const formRef = useRef<HTMLElement>(null);

  const templateRecord = useMemo(
    () => templates.data?.find((entry) => entry.id === templateID),
    [templateID, templates.data],
  );
  const template = templateRecord?.template;
  const backendEntries = Object.entries(backends.data?.backends ?? {});
  const defaultBackend = backendEntries.find(([, backend]) => backend.default)?.[0] ?? backendEntries[0]?.[0] ?? "";

  useEffect(() => {
    if (!proposalSeed) return;
    const payload = proposalSeed.payload;
    setTemplateID(payload.template_id);
    setDisplayName(payload.display_name);
    setProject(payload.project);
    setGoal(payload.goal);
    setInputs({ ...payload.inputs });
    setOrchestrator(structuredClone(payload.orchestrator));
    setDedicatedAssignments(structuredClone(payload.dedicated_assignments));
    setRoomAssignments(structuredClone(payload.think_tank_assignments ?? {}));
    setWorkspaceMode(payload.workspace?.mode === "new_worktree" ? "new_worktree" : "project");
    setBranch(payload.workspace?.branch ?? "");
    setBase(payload.workspace?.base ?? "");
    setProposal(proposalSeed);
    setRuntimeSource("proposal");
    setPendingRequest(null);
    setConflicts([]);
    setDiagnostics([]);
    setNotice("Review the exact Chucky run proposal before confirming Start.");
    setError(null);
    setStep(0);
  }, [proposalSeed]);

  useEffect(() => {
    if (diagnostics.length === 0) return;
    setStep(0);
    if (diagnostics.some(({ field }) => isRuntimeDiagnostic(field))) setRuntimeOpen(true);
    if (diagnostics.some(({ field }) => field === "display_name")) setCustomNameOpen(true);
  }, [diagnostics]);

  useEffect(() => {
    const field = diagnostics[0]?.field;
    if (!field || step !== 0) return;
    focusStartDiagnostic(formRef.current, field);
  }, [customNameOpen, diagnostics, runtimeOpen, step]);

  useEffect(() => {
    if (project || !config.data?.default_project) return;
    if (projects.data?.[config.data.default_project] && !projects.data[config.data.default_project].archived) setProject(config.data.default_project);
  }, [config.data?.default_project, project, projects.data]);

  useEffect(() => {
    if (project && projects.data && (!projects.data[project] || projects.data[project].archived)) setProject("");
  }, [project, projects.data]);

  useEffect(() => {
    if (!template || proposal) return;
    setInputs((current) => Object.fromEntries(template.inputs.map((input) => [input.name, current[input.name] ?? ""])));
    // Configured defaults fill only absent selections (FS-14.R80).
    const seed = (current?: Assignment): Assignment => {
      const backendID = current?.backend || defaultBackend;
      const selection = current?.model
        ? resetRuntimeForModel(backends.data, backendID, current.model)
        : resetRuntimeForBackend(backends.data, backendID);
      return { ...selection, effort: current?.effort || selection.effort, fast: current?.fast ?? false };
    };
    setOrchestrator((current) => seed(current));
    setDedicatedAssignments((current) => Object.fromEntries(template.stages.filter((stage) => stage.coordination === "dedicated").map((stage) => [stage.id, seed(current[stage.id])])));
    setRoomAssignments((current) => Object.fromEntries(template.stages.filter((stage) => stage.coordination === "think_tank" && stage.think_tank).map((stage) => [stage.id, {
      participants: Object.fromEntries(stage.think_tank!.participants.map((participant) => [participant.id, seed(current[stage.id]?.participants[participant.id])])),
      judge: seed(current[stage.id]?.judge),
    }])));
    if (backends.data) setSeededTemplate(template);
  }, [backends.data, defaultBackend, proposal, template]);

  // Only New worktree is sent; omission means the project checkout. An unedited
  // proposal keeps its explicit project choice so its approved payload stays exact.
  const selectedWorkspace: PipelineWorkspaceSelection | undefined = workspaceMode === "new_worktree"
    ? { mode: "new_worktree", branch: branch.trim(), ...(base.trim() ? { base: base.trim() } : {}) }
    : proposal?.payload.workspace?.mode === "project" ? { mode: "project" } : undefined;
  const workspaceDiagnostics = diagnostics.filter((item) => item.field === "workspace" || item.field.startsWith("workspace."));
  const workspaceMessages = (field: string) => workspaceDiagnostics.filter((item) => item.field === field).map((item) => <small className="form-error" key={`${item.code}-${item.message}`}>{item.message}</small>);

  const edit = () => {
    previewSeq.current += 1;
    setPendingRequest(null);
    setConflicts([]);
    setDiagnostics([]);
    setError(null);
    if (proposal) {
      setProposal(undefined);
      setRuntimeSource("selected");
      setNotice("The proposed run changed. Its confirmation was invalidated; this is now a manual run setup.");
    }
  };

  const buildRequest = (): PipelineStartRequest => proposal?.payload ?? ({
    request_id: requestID(),
    template_id: templateID,
    display_name: displayName,
    project,
    goal,
    inputs,
    orchestrator,
    dedicated_assignments: dedicatedAssignments,
    ...(Object.keys(roomAssignments).length > 0 ? { think_tank_assignments: roomAssignments } : {}),
    ...(selectedWorkspace ? { workspace: selectedWorkspace } : {}),
  });

  // Review shows the checkout Start would freeze, planned by the server from
  // the same selection; a refused choice stays in Setup with its message
  // (FS-14.R113).
  const review = async () => {
    const requestBody = buildRequest();
    // An edit made while the plan loads makes it stale; stay in Setup.
    const seq = ++previewSeq.current;
    setPlanning(true);
    setError(null);
    setDiagnostics([]);
    try {
      const planned = await previewPipelineWorkspace(requestBody.project, requestBody.workspace);
      if (seq !== previewSeq.current) return;
      setPlan(planned);
      setStep(1);
    } catch (reason) {
      if (seq !== previewSeq.current) return;
      const issues = pipelineDiagnostics(reason);
      setDiagnostics(issues);
      setError(issues.length === 0 ? pipelineActionError(reason) : null);
    } finally {
      setPlanning(false);
    }
  };

  const submit = (acknowledge: boolean) => {
    const requestBody = pendingRequest ?? buildRequest();
    setPendingRequest(requestBody);
    setError(null);
    setDiagnostics([]);
    start.mutate(
      { requestBody, acknowledge },
      {
        onSuccess: (response) => {
          setConflicts([]);
          setDiagnostics([]);
          setNotice(response.replay ? "The original idempotent run was returned." : "Run started.");
          setProposal(undefined);
          onStarted(response.run.run.run_id);
        },
        onError: (reason) => {
          const shared = sharedWorkspaceConflicts(reason);
          setConflicts(shared);
          const issues = pipelineDiagnostics(reason);
          setDiagnostics(issues);
          setError(shared.length === 0 && issues.length === 0 ? pipelineActionError(reason) : null);
          if (issues.length > 0) setStep(0);
        },
      },
    );
  };

  const missingInputs = template?.inputs.filter((input) => input.required && !inputs[input.name]?.trim()) ?? [];
  const requiredMissing = template ? missingInputs.length > 0 : true;
  // Every runtime slot the run freezes: the standing owner when an ordinary
  // stage needs one, each dedicated coordinator, and each Think Tank
  // participant and judge (FS-14.R81, TS-08.R95).
  const blank: Assignment = { backend: "", model: "", effort: "", fast: false };
  const setRoomSlot = (stageID: string, participantID: string | null, value: Assignment) => setRoomAssignments((current) => {
    const room = current[stageID] ?? { participants: {}, judge: blank };
    return { ...current, [stageID]: participantID === null ? { ...room, judge: value } : { ...room, participants: { ...room.participants, [participantID]: value } } };
  });
  const stageLabels = pipelineStageLabels(template?.stages ?? []);
  const slots: RuntimeSlot[] = template ? [
    ...(template.stages.some((stage) => stage.coordination !== "think_tank")
      ? [{ key: "orchestrator", label: `Standing owner · ${roleLabel(template.orchestrator_role)}`, field: "orchestrator", value: orchestrator, set: setOrchestrator }]
      : []),
    ...template.stages.filter((stage) => stage.coordination === "dedicated").map((stage) => ({
      key: stage.id,
      label: `${stageLabels.get(stage.id)} coordinator · ${roleLabel(stage.dedicated_role)}`,
      editLabel: `${stageLabels.get(stage.id)} · coordinator ${roleLabel(stage.dedicated_role)}`,
      field: `dedicated_assignments.${stage.id}`,
      value: dedicatedAssignments[stage.id] ?? blank,
      set: (value: Assignment) => setDedicatedAssignments((current) => ({ ...current, [stage.id]: value })),
    })),
    ...template.stages.filter((stage) => stage.coordination === "think_tank" && stage.think_tank).flatMap((stage) => [
      ...stage.think_tank!.participants.map((participant, index) => ({
        key: `${stage.id}:${participant.id}`,
        label: `${stageLabels.get(stage.id)} Think Tank · ${pipelineParticipantLabel(index)} (${roleLabel(participant.role)})`,
        field: `think_tank_assignments.${stage.id}.participants.${participant.id}`,
        value: roomAssignments[stage.id]?.participants[participant.id] ?? blank,
        set: (value: Assignment) => setRoomSlot(stage.id, participant.id, value),
      })),
      {
        key: `${stage.id}:judge`,
        label: `${stageLabels.get(stage.id)} Think Tank · Judge (${roleLabel(stage.think_tank!.judge_role)})`,
        field: `think_tank_assignments.${stage.id}.judge`,
        value: roomAssignments[stage.id]?.judge ?? blank,
        set: (value: Assignment) => setRoomSlot(stage.id, null, value),
      },
    ]),
  ] : [];
  const assignmentsMissing = !template || slots.some((slot) => !slot.value.backend || !slot.value.model);
  // FS-14.R80: defaults that cannot fill every assignment expose the controls
  // that must be set, instead of leaving the blocker behind a closed disclosure.
  useEffect(() => {
    if (template && seededTemplate === template && assignmentsMissing) setRuntimeOpen(true);
  }, [assignmentsMissing, seededTemplate, template]);
  const projectAvailable = Boolean(project && projects.data?.[project] && !projects.data[project].archived);
  const workspaceIncomplete = workspaceMode === "new_worktree" && !branch.trim();
  const cannotStart = !template || !projectAvailable || !goal.trim() || requiredMissing || workspaceIncomplete || assignmentsMissing || start.isPending;
  const setupIncomplete = !template || !projectAvailable || !goal.trim() || requiredMissing || workspaceIncomplete;
  // FS-14.A15: a disabled step control names the value it is still waiting for
  // instead of leaving the person to hunt for it.
  const setupBlocker = !template
    ? "Select a template to continue."
    : !projectAvailable
      ? "Select an active project to continue."
      : !goal.trim()
        ? "Enter the run goal to continue."
        : missingInputs.length > 0
          ? `Fill the required named input${missingInputs.length === 1 ? "" : "s"}: ${missingInputs.map((input) => input.name).join(", ")}`
          : workspaceMode === "new_worktree" && !branch.trim()
            ? "Enter a branch name for the new worktree to continue."
            : null;
  const hasRoom = template?.stages.some((stage) => stage.coordination === "think_tank") ?? false;
  const blocker = setupBlocker ?? (assignmentsMissing
    ? `Customize runtimes for the standing owner and every dedicated coordinator${hasRoom ? ", Think Tank participant and judge" : ""}.`
    : null);

  const runtimeGroups = stepMode ? groupRuntimes(slots, backends.data) : slots.map((slot) => [slot]);
  const effectiveName = displayName || template?.title || "Untitled run";
  const runtimeSourceLabel = runtimeSource === "proposal"
    ? "Proposal selections"
    : runtimeSource === "defaults"
      ? "Configured defaults"
      : "Selected values";

  return (
    <section ref={formRef} className={stepMode ? "pipeline-run-start pipeline-run-start-dialog" : "pipeline-panel pipeline-run-start"} data-ui="pipeline-start-dialog">
      {!stepMode && <div className="pipeline-panel-header">
        <div>
          <p className="pipeline-eyebrow">Frozen run snapshot</p>
          <h2>Start run</h2>
        </div>
      </div>}
      {stepMode && <ol className="pipeline-start-steps" aria-label="Start run steps" data-slot="steps">
        {["Setup", "Review"].map((label, index) => <li key={label} className={step === index ? "pipeline-start-step-active" : step > index ? "pipeline-start-step-complete" : ""}><span>{index + 1}</span>{label}</li>)}
      </ol>}
      {(!stepMode || step === 0) && <div className="pipeline-start-pane" data-slot="content"><div className="pipeline-form-grid">
        <label className="form-field" data-field="template_id"><span>Template</span><select value={templateID} onChange={(event) => { edit(); setTemplateID(event.target.value); }}>
          <option value="">Select a valid template</option>
          {pipelineOptionLabels((templates.data ?? []).filter((record) => record.valid).map((record) => [record.id, record.template.title]), "template").map(([id, title]) => <option key={id} value={id}>{title}</option>)}
        </select></label>
        <label className="form-field" data-field="project"><span>Project</span><select value={project} onChange={(event) => { edit(); setProject(event.target.value); }}>
          <option value="">Select project</option>
          {pipelineOptionLabels(Object.entries(projects.data ?? {}).filter(([, item]) => !item.archived).map(([projectID, item]) => [projectID, item.title]), "project").map(([projectID, title]) => <option key={projectID} value={projectID}>{title}</option>)}
        </select></label>
      </div>
      <label className="form-field" data-field="goal"><span>Run goal</span><AutoGrowTextarea rows={3} value={goal} onChange={(event) => { edit(); setGoal(event.target.value); }} /></label>
      {customNameOpen || displayName ? <label className="form-field" data-field="display_name"><span>Run name (optional)</span><input autoFocus={customNameOpen} value={displayName} placeholder={template?.title || "Untitled run"} onChange={(event) => { edit(); setDisplayName(event.target.value); }} /></label>
        : template && <p><span>Run name: {effectiveName}</span>{" "}<button type="button" onClick={() => setCustomNameOpen(true)}>Use a custom name</button></p>}

      <fieldset className="pipeline-workspace-choice" data-field="workspace">
        <legend>Workspace</legend>
        <label className="pipeline-workspace-option">
          <input type="radio" name={`${workspaceGroup}-workspace`} checked={workspaceMode === "project"} onChange={() => { edit(); setWorkspaceMode("project"); }} />
          <span><strong>Project checkout</strong><small>Agents work in the project's current checkout, alongside anything else using it.</small></span>
        </label>
        <label className="pipeline-workspace-option">
          <input type="radio" name={`${workspaceGroup}-workspace`} checked={workspaceMode === "new_worktree"} onChange={() => { edit(); setWorkspaceMode("new_worktree"); }} />
          <span><strong>New worktree</strong><small>The whole run shares one new checkout of this project on a new branch. The project's own checkout is unchanged.</small></span>
        </label>
        {workspaceMode === "new_worktree" && <div className="pipeline-form-grid">
          <label className="form-field" data-field="workspace.branch"><span>Branch</span><input value={branch} placeholder="New branch name" onChange={(event) => { edit(); setBranch(event.target.value); }} />{workspaceMessages("workspace.branch")}</label>
          <label className="form-field" data-field="workspace.base"><span>Base (optional)</span><input value={base} placeholder="Project's base branch" onChange={(event) => { edit(); setBase(event.target.value); }} />{workspaceMessages("workspace.base")}</label>
        </div>}
        {workspaceMessages("workspace")}
        {workspaceMessages("workspace.mode")}
      </fieldset>

      {template && template.inputs.length > 0 && <div className="pipeline-subsection">
        <h3>Named inputs</h3>
        <div className="pipeline-input-list">
          {template.inputs.map((input) => <label className={input.required && !inputs[input.name]?.trim() ? "form-field pipeline-field-missing" : "form-field"} data-field={`inputs.${input.name}`} key={input.name}>
            <span>{input.name}{input.required ? " · required" : ""}</span>
            <small>{input.description}</small>
            <AutoGrowTextarea rows={2} value={inputs[input.name] ?? ""} onChange={(event) => { edit(); setInputs((current) => ({ ...current, [input.name]: event.target.value })); }} />
          </label>)}
        </div>
      </div>}
      {template && <section className="pipeline-runtime-summary" aria-label="Selected runtimes">
        <div className="pipeline-runtime-summary-heading"><h3>Selected runtimes</h3><span>{runtimeSourceLabel}</span></div>
        <ol>{runtimeGroups.map(([row, ...others]) => <li key={row.field}><strong>{others.length ? `${others.length + 1} runtime assignments` : row.label}</strong><small>{runtimeSummary(row.value, backends.data)}</small></li>)}</ol>
      </section>}
      {template && <details className="pipeline-disclosure pipeline-runtime-customize" open={runtimeOpen} onToggle={(event) => setRuntimeOpen(event.currentTarget.open)}>
        <summary>Customize runtimes</summary>
        <div className="pipeline-disclosure-body"><div className="pipeline-runtime-list">
          {slots.map((slot, index) => <RuntimeAssignment key={slot.key} label={slot.editLabel ?? slot.label} field={slot.field} number={index + 1} value={slot.value} catalog={backends.data} entries={backendEntries} onChange={(value) => { edit(); setRuntimeSource("selected"); slot.set(value); }} />)}
        </div></div>
      </details>}</div>}

      {template && (!stepMode || step === 1) && <div className={stepMode ? "pipeline-start-pane pipeline-start-review" : "pipeline-subsection"} data-slot="content">
        {stepMode && <>
        <div className="pipeline-review-hero"><p className="pipeline-eyebrow">Ready to launch</p><h3>{effectiveName}</h3><p>{goal}</p></div>
        <dl className="pipeline-review-facts"><div><dt>Template</dt><dd>{template?.title || "Untitled pipeline"}</dd></div><div><dt>Project</dt><dd>{projectTitle(projects.data, project)}</dd></div><div><dt>Workspace</dt><dd>{describeWorkspace(selectedWorkspace, plan ?? undefined)}</dd></div><div><dt>Stages</dt><dd>{template?.stages.length ?? 0}</dd></div><div><dt>Named inputs</dt><dd>{Object.values(inputs).filter((value) => value.trim()).length}</dd></div></dl>
        <ol className="pipeline-review-runtimes">{slots.map((row, index) => <li key={row.key}><span>{index + 1}</span><div><strong>{row.label}</strong><small>{runtimeSummary(row.value, backends.data)}</small></div></li>)}</ol>
        </>}
      </div>}

      {proposal && <details className="pipeline-disclosure"><summary>Exact proposal details</summary><pre className="pipeline-proposal-payload">{JSON.stringify(proposal.canonicalPayload, null, 2)}</pre></details>}
      {conflicts.length > 0 && <div className="pipeline-warning">
        <strong>Shared project workspace</strong>
        <p>These active agents or runs use the same project directory. Chuck does not isolate their filesystem changes.</p>
        <ul>{conflictLines.lines.map((line) => <li key={line}>{line}</li>)}{conflictLines.hidden > 0 && <li>and {conflictLines.hidden} more</li>}</ul>
        <button type="button" className="ad-button-primary pipeline-warning-confirm" disabled={start.isPending} onClick={() => submit(true)}>Confirm shared workspace and start</button>
      </div>}
      {notice && <p className="form-info">{notice}</p>}
      {diagnostics.length > workspaceDiagnostics.length && (
        <ul className="pipeline-diagnostics">
          {diagnostics.filter((item) => !workspaceDiagnostics.includes(item)).map((diagnostic, index) => {
            const field = startDiagnosticField(diagnostic.field);
            const slot = slots.find((item) => field === item.field || field.startsWith(`${item.field}.`));
            return <li key={`${field}-${diagnostic.code}-${index}`}>{startDiagnosticText(diagnostic, slot?.label, stageLabels)}</li>;
          })}
        </ul>
      )}
      {error && <p className="form-error">{error}</p>}
      {stepMode ? <div className="pipeline-start-actions" data-slot="actions">
        <button type="button" onClick={onCancel}>Cancel</button>
        <span className="pipeline-start-blocker">{blocker}</span>
        {step === 0 && <button type="button" className="ad-button-primary" disabled={setupIncomplete || assignmentsMissing || planning} onClick={() => void review()}>{planning ? "Checking checkout…" : "Review"}</button>}
        {step === 1 && <button type="button" onClick={() => setStep(0)}>Back</button>}
        {step === 1 && <button type="button" className="ad-button-primary" disabled={cannotStart} onClick={() => submit(false)}>{start.isPending ? "Starting…" : proposal ? "Confirm and start exact proposal" : "Start run"}</button>}
      </div> : <div className="form-actions"><span className="pipeline-start-blocker">{blocker}</span><button type="button" className="ad-button-primary" disabled={cannotStart} onClick={() => submit(false)}>{start.isPending ? "Starting…" : proposal ? "Confirm and start exact proposal" : "Start run"}</button></div>}
    </section>
  );
}

export function RunStartDialog({
  open,
  onOpenChange,
  proposal,
  onStarted,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  proposal?: Extract<PipelineProposal, { kind: "start_run" }> | null;
  onStarted: (runID: string) => void;
}) {
  return <Dialog.Root open={open} onOpenChange={onOpenChange}>
    <Dialog.Portal>
      <Dialog.Overlay className="dialog-overlay pipeline-start-overlay" data-ui="dialog" data-slot="overlay" />
      <Dialog.Content className="dialog-content pipeline-start-modal" data-ui="dialog" data-slot="content" data-variant="default">
        <Dialog.Title data-slot="title">Start pipeline run</Dialog.Title>
        <Dialog.Description className="pipeline-start-description">Configure one frozen run snapshot. Nothing launches until the final review.</Dialog.Description>
        <RunStartForm stepMode proposal={proposal} onCancel={() => onOpenChange(false)} onStarted={(runID) => { onOpenChange(false); onStarted(runID); }} />
      </Dialog.Content>
    </Dialog.Portal>
  </Dialog.Root>;
}
