import { useEffect, useMemo, useRef, useState } from "react";
import { useDialogFocusReturn } from "../../components/ui/useDialogFocusReturn";
import * as Dialog from "@radix-ui/react-dialog";
import { getCapabilities } from "../../api/client";
import { useRoles, useRefreshProvider, configErrorMessage } from "../../api/config";
import { useProjects } from "../../api/config";
import { useBackends } from "../../api/config";
import { useConfig } from "../../api/config";
import { useLaunchAgent, type LaunchParams } from "../../api/config";
import { useConfigSources } from "../../api/configSources";
import { launchSupportFor } from "../../schemas/backends";
import { defaultRuntimeBackend, resetRuntimeForBackend, resetRuntimeForModel, terminalTargetEligibility, type RuntimeSelection } from "../../lib/runtimeSelection";
import { displayLabel, displayLabels, effortLabel } from "../../lib/labels";
import { describeProviderRuntime, hasProviderSource } from "../../lib/providerRuntime";
import { ChoiceTrack, LaunchRuntimePicker, withSelected, type Choice } from "./LaunchRuntimePicker";
import { useSuggestedName } from "./useSuggestedName";
import { useAgentStore } from "../../store/agentStore";
import { BackendSettingsLink, isProviderSetupErrorCode } from "../settings/backendSettingsLink";
import { GroupPicker, groupNameError, projectGroupLabels } from "../../components/ui/GroupPicker";
import { isCanonicalNoPersona, personaLabel } from "../../lib/personas";


type ConfiguredChatLaunch = LaunchParams & { room_explicit_effort?: string };

interface NewAgentModalProps {
  open: boolean;
  onClose: () => void;
  /** Pre-select role (e.g. from onboarding wizard). */
  initialRole?: string;
  /** Pre-select project (e.g. from onboarding wizard). */
  initialProject?: string;
  /** Pre-select the group for this opening (e.g. from a group background menu). */
  initialGroup?: string;
  /** Fix the launch to a project and omit the project chooser. */
  fixedProject?: string;
  projectDashboard?: boolean;
  /** Called after a successful launch, before this modal closes. */
  onLaunched?: (agentId: string) => void;
  /** Collect chat launch settings without launching. Think Tank setup and judge
   *  repair reuse this form; the room launches later (FS-21.R11, R36). */
  onConfigure?: (params: ConfiguredChatLaunch) => void;
  /** Dialog title; defaults to "New agent". */
  title?: string;
  /** Enable the ordinary dashboard group assignment. Room setup callers leave it off. */
  groupPicker?: boolean;
  /** Prefill an edited launch draft; read once when this instance mounts
   *  (FS-21.R62). Catalog defaults apply only after the person changes the
   *  backend or model. */
  initialLaunch?: Partial<ConfiguredChatLaunch>;
  /** Submit label for onConfigure; defaults to "Use these settings". */
  configureLabel?: string;
}

export function NewAgentModal({ open, onClose, initialRole, initialProject, initialGroup = "", fixedProject, projectDashboard = false, onLaunched, onConfigure, title = "New agent", groupPicker = true, initialLaunch, configureLabel = "Use these settings" }: NewAgentModalProps) {
  const dialogFocus = useDialogFocusReturn(open);
  const { data: rolesData } = useRoles();
  const { data: projectsData } = useProjects();
  const { data: backendsData, refetch: refetchBackends, isFetching: backendsFetching, isError: backendsError } = useBackends();
  const { data: configData, isError: configError } = useConfig();
  const launch = useLaunchAgent();
  const agents = useAgentStore((state) => state.agents);

  const roleEntries = Object.entries(rolesData ?? {});
  const personaLabels = roleEntries.map(([id, value]) => [id, personaLabel(id, value)] as [string, string]);
  const projectEntries = Object.entries(projectsData ?? {}).filter(([, project]) => !project.archived);
  const projectLabels = projectEntries.map(([id, project]) => [id, project.title] as [string, string]);

  const defaultBackendId = defaultRuntimeBackend(backendsData);

  const seed = initialLaunch?.backend ? initialLaunch : undefined;
  const [role, setRole] = useState(initialLaunch?.role || initialRole || "");
  const roleInvalid = Boolean(role && rolesData && !rolesData[role]);
  const [project, setProject] = useState(fixedProject ?? initialProject ?? "");
  const [backendId, setBackendId] = useState(seed?.backend || defaultBackendId);
  const [modelId, setModelId] = useState(seed?.model ?? "");
  const [deliberateModel, setDeliberateModel] = useState(!!seed?.model);
  const [effort, setEffort] = useState(initialLaunch?.room_explicit_effort ?? seed?.effort ?? "");
  const [retainEmptyEffort, setRetainEmptyEffort] = useState(initialLaunch?.room_explicit_effort === "");
  const [fast, setFast] = useState(seed?.fast ?? false);
  const [selectedInterface, setAgentInterface] = useState<"chat" | "terminal">("chat");
  const agentInterface = projectDashboard ? "chat" : selectedInterface;
  const [optionsOpen, setOptionsOpen] = useState(false);
  const [terminalAvailable, setTerminalAvailable] = useState(true);
  const [launchError, setLaunchError] = useState<{ message: string; backendId?: string; modelId?: string } | null>(null);
  const [repairBackendId, setRepairBackendId] = useState<string | null>(null);
  const [repairMessage, setRepairMessage] = useState<string | null>(null);
  const returnedCheckStarted = useRef(false);
  const activeBackendId = useRef(backendId);
  activeBackendId.current = backendId;
  const activeModelId = useRef(modelId);
  activeModelId.current = modelId;
  const refreshProvider = useRefreshProvider();
  const [group, setGroup] = useState("");
  const groups = useMemo(() => projectGroupLabels(agents, project), [agents, project]);
  const groupInvalid = groupPicker && !!groupNameError(group);
  // A group belongs to its launch project, so a project change clears it (FS-02.R80).
  useEffect(() => setGroup(""), [project]);
  useEffect(() => {
    if (open) setGroup(initialGroup);
  }, [open, initialGroup]);

  const [name, setName] = useSuggestedName(role, initialLaunch ? initialLaunch.name ?? "" : undefined);

  // Set defaults once data loads: prefer the configured default_role/
  // default_project, falling back to the first available entry only when the
  // configured id is absent (or unset).
  useEffect(() => {
    if (role || roleEntries.length === 0 || !rolesData || (!configData && !configError)) return;
    const configured = configData?.default_role;
    if (configured && roleEntries.some(([id]) => id === configured)) {
      setRole(configured);
    } else if (roleEntries.some(([id, value]) => isCanonicalNoPersona(id, value))) {
      setRole("default");
    } else {
      setRole(roleEntries[0][0]);
    }
  }, [roleEntries.length, configData?.default_role, configData, configError, rolesData, role]);


  useEffect(() => {
    if (project || projectEntries.length === 0) return;
    const configured = configData?.default_project;
    if (configured && projectEntries.some(([id]) => id === configured)) {
      setProject(configured);
    } else {
      setProject(projectEntries[0][0]);
    }
  }, [projectEntries.length, configData?.default_project]); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    if (fixedProject) setProject(fixedProject);
  }, [fixedProject]);

  useEffect(() => {
    if (!fixedProject && project && projectsData && (!projectsData[project] || projectsData[project].archived)) setProject("");
  }, [fixedProject, project, projectsData]);

  // Catalog defaults fill an empty draft, and keep an untouched one current
  // while the dialog is closed. Once shown or edited, only the person's own
  // choices change it: a catalog update never picks for them (FS-01.R65).
  const runtimeChosen = useRef(!!seed);
  const applyRuntime = (runtime: RuntimeSelection, keepEmptyEffort = false) => {
    setBackendId(runtime.backend);
    setModelId(runtime.model);
    setEffort(keepEmptyEffort ? "" : runtime.effort);
    setFast(false);
  };
  useEffect(() => {
    if (!backendsData || (modelId && (open || runtimeChosen.current))) return;
    applyRuntime(resetRuntimeForBackend(backendsData, (!modelId && backendId) || defaultBackendId), retainEmptyEffort);
  }, [backendsData, open, modelId, backendId, defaultBackendId, retainEmptyEffort]);

  useEffect(() => {
    if (!open) return;
    if (projectDashboard) return;
    void getCapabilities().then((caps) => setTerminalAvailable(caps.terminal.available)).catch(() => setTerminalAvailable(false));
  }, [open, projectDashboard]);

  useEffect(() => {
    if (!open || !repairBackendId) return;
    const refreshAfterReturn = async () => {
      if (returnedCheckStarted.current || document.visibilityState === "hidden") return;
      returnedCheckStarted.current = true;
      if (activeBackendId.current !== repairBackendId) return;
      const checkedModelId = activeModelId.current;
      try {
        const fresh = await refetchBackends();
        if (activeBackendId.current !== repairBackendId || activeModelId.current !== checkedModelId) return;
        const target = fresh.data?.backends[repairBackendId];
        if (!target || !target.models[checkedModelId] || !hasProviderSource(target.type)) {
          setRepairMessage("This backend is unavailable. Choose a configured backend.");
          return;
        }
        const result = await refreshProvider.mutateAsync({
          backendId: repairBackendId,
          modelId: checkedModelId,
          catalogEtag: fresh.data?.catalogEtag,
          checkOnly: true,
        });
        if (activeBackendId.current !== repairBackendId || activeModelId.current !== checkedModelId) return;
        const ready = !result.check_error && result.runtime?.state === "available" && result.credentials?.status === "ok";
        if (ready) setLaunchError((previous) => previous?.backendId === repairBackendId && previous.modelId === checkedModelId ? null : previous);
        setRepairMessage(result.check_error?.message ?? (ready
          ? "Provider checked. Review your choices and launch when ready."
          : "Provider checked. Review its readiness before launching."));
      } catch (error) {
        if (activeBackendId.current === repairBackendId && activeModelId.current === checkedModelId) setRepairMessage(`Provider check failed: ${configErrorMessage(error)}`);
      }
    };
    window.addEventListener("focus", refreshAfterReturn);
    document.addEventListener("visibilitychange", refreshAfterReturn);
    return () => {
      window.removeEventListener("focus", refreshAfterReturn);
      document.removeEventListener("visibilitychange", refreshAfterReturn);
    };
  }, [open, repairBackendId, refetchBackends, refreshProvider]);

  const selectedBackend = backendsData?.backends[backendId];
  const backendEntries = Object.entries(backendsData?.backends ?? {});
  const backendLabels = backendEntries.map(([id, backend]) => [id, backend.name] as [string, string]);
  const modelEntries = Object.entries(selectedBackend?.models ?? {});
  const modelLabels = modelEntries.map(([id, model]) => [id, model.name] as [string, string]);
  const selectedModel = selectedBackend?.models[modelId];
  const effortLevels = selectedModel?.efforts ?? [];
  // The saved next-start provider for this backend/model (FS-09.R72). New
  // Agent reports it; the choice itself lives in Settings.
  const providerRuntime = selectedBackend && hasProviderSource(selectedBackend.type)
    ? backendsData?.provider_runtimes?.[backendId]?.[modelId]
    : undefined;
  const providerDescription = selectedBackend && providerRuntime && describeProviderRuntime(selectedBackend.type, providerRuntime);

  // Federation preflight: if the chosen backend has a linked configuration source
  // that is stale or broken, launch will be blocked server-side (422/409). Warn the
  // user up front so they can refresh/fix it in Settings instead of only hitting a
  // late error after clicking Launch.
  const sourcesQuery = useConfigSources(project || undefined);
  const sources = sourcesQuery.data;
  const sourceBinding = (sources?.bindings ?? []).find((b) => b.backend_id === backendId);
  const currentConnectedSource = sourceBinding?.provider === "antigravity" && sourceBinding.binding_revision ? sourceBinding : undefined;
  const [displayedSource, setDisplayedSource] = useState(currentConnectedSource);
  const connectedSource = displayedSource?.backend_id === backendId ? displayedSource : currentConnectedSource;
  useEffect(() => {
    if (currentConnectedSource && displayedSource?.backend_id !== backendId) {
      setDisplayedSource(currentConnectedSource);
    }
  }, [backendId, currentConnectedSource, displayedSource?.backend_id]);
  const checkConnectedSource = selectedBackend?.type === "antigravity-acp" && agentInterface === "chat" && !onConfigure;
  const sourceReadBlocked = checkConnectedSource && (!sourcesQuery.isSuccess || sourcesQuery.isFetching);
  const boundPicker = checkConnectedSource && connectedSource;
  const useConnectedModel = boundPicker && !deliberateModel;
  const connectedModelLabel = connectedSource?.overrides?.model
    ? `Connected override (${connectedSource.overrides.model})`
    : "Connected native model";
  const [sourceNeedsReload, setSourceNeedsReload] = useState(false);
  const reloadSource = async () => {
    const result = await sourcesQuery.refetch();
    if (result.isError || activeBackendId.current !== backendId) return;
    setDisplayedSource(result.data?.bindings?.find((b) => b.backend_id === backendId && b.provider === "antigravity"));
    setSourceNeedsReload(false);
    setLaunchError(null);
  };
  const sourceNeedsAttention =
    !!sourceBinding &&
    (sourceBinding.stale ||
      ["source_invalid", "approval_required", "source_conflict"].includes(sourceBinding.health ?? ""));

  // Optional launch choices come from the server's adapter launch support
  // (FS-09.R61): Terminal also needs the host, effort/fast also need the model's
  // declaration. Missing metadata offers none of them and never infers support
  // from the backend type.
  const support = backendsData?.backend_support;
  const chatSupport = launchSupportFor(support, selectedBackend?.type, "chat");
  const terminalSupport = launchSupportFor(support, selectedBackend?.type, "terminal");
  const antigravity = selectedBackend?.type === "antigravity-acp";
  const terminalTarget = terminalTargetEligibility(backendsData, backendId, modelId || selectedBackend?.default_model, "launch", terminalAvailable);
  const terminalReason = terminalTarget.state === "available" ? undefined : terminalTarget.reason;
  const interfaceSupport = agentInterface === "terminal" ? terminalSupport : chatSupport;
  const chatSupportMissing = !!selectedBackend && !chatSupport;
  const terminalSupportMissing = !projectDashboard && !!selectedBackend && !antigravity && !terminalSupport;
  const supportMissing = chatSupportMissing || terminalSupportMissing;
  // Room participants and judges are chat agents (FS-21.R34).
  const canTerminal = !onConfigure && terminalTarget.state === "available";
  const offerEffort = effortLevels.length > 0 && !!interfaceSupport?.effort;
  const offerFast = !!selectedModel?.fast && !!interfaceSupport?.fast;
  const defaultEffort = selectedModel?.default_effort ?? "";
  // A choice the catalog stops offering stays shown and blocks submission until
  // the person replaces it. Missing support metadata is handled below instead.
  const backendUnavailable = !!backendsData && !!backendId && !selectedBackend;
  const modelUnavailable = !!selectedBackend && !!modelId && !selectedModel && !useConnectedModel;
  const effortUnavailable = !!selectedModel && !!interfaceSupport && !!effort &&
    (interfaceSupport.effort ? !effortLevels.includes(effort) : effort !== defaultEffort);
  const fastUnavailable = !!selectedModel && !!interfaceSupport && fast && !offerFast;
  const unavailableChoice = backendUnavailable ? "This backend is unavailable. Choose another backend."
    : modelUnavailable ? "This model is unavailable. Choose another model."
    : effortUnavailable ? "This effort is unavailable for this model. Choose another effort."
    : fastUnavailable ? "Fast mode is unavailable for this model. Turn it off to continue."
    : "";
  // A non-default choice made before support went missing must be re-verified
  // or cleared; an ordinary chat launch with defaults is never gated.
  const unverifiedSelection =
    (!backendsData && (!!effort || fast)) ||
    (agentInterface === "terminal" && terminalTarget.state !== "available") ||
    (agentInterface === "chat" && chatSupportMissing && (fast || effort !== defaultEffort));

  // A known-unsupported Terminal must not leave a stale selection; unknown
  // support keeps it for re-verification instead of silently changing it.
  useEffect(() => {
    if (terminalTarget.state === "unavailable" && !antigravity && agentInterface === "terminal") setAgentInterface("chat");
  }, [terminalTarget.state, antigravity, agentInterface]);

  const effortChoices: Choice[] = offerEffort ? effortLevels.map((level) => [level, effortLabel(level)]) : [];
  if (!offerEffort || !defaultEffort || !effort) effortChoices.unshift(["", effortLevels.length && !retainEmptyEffort ? "Model default" : "No effort setting"]);
  const modelChoices = withSelected(displayLabels(modelLabels), modelId);

  const chooseBackend = (id: string) => {
    setDisplayedSource(undefined);
    setSourceNeedsReload(false);
    setDeliberateModel(false);
    runtimeChosen.current = true;
    setRetainEmptyEffort(false);
    applyRuntime(resetRuntimeForBackend(backendsData, id));
  };
  const chooseModel = (id: string) => {
    if (boundPicker) {
      setDeliberateModel(id !== "");
      if (!id) return;
    }
    runtimeChosen.current = true;
    setRetainEmptyEffort(false);
    applyRuntime(resetRuntimeForModel(backendsData, backendId, id));
  };
  const chooseEffort = (level: string) => {
    runtimeChosen.current = true;
    if (level !== "") setRetainEmptyEffort(false);
    setEffort(level);
  };
  const chooseFast = (on: boolean) => {
    runtimeChosen.current = true;
    setFast(on);
  };
  const chooseInterface = (next: "chat" | "terminal") => {
    setAgentInterface(next);
    const nextSupport = next === "terminal" ? terminalSupport : chatSupport;
    if (nextSupport && !nextSupport.fast) setFast(false);
  };

  const clearUnverified = () => {
    setAgentInterface("chat");
    setFast(false);
    setEffort(defaultEffort);
    setRetainEmptyEffort(false);
  };

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    setLaunchError(null);
    if (unverifiedSelection || unavailableChoice || roleInvalid || !role || groupInvalid || sourceReadBlocked) return;
    const params: LaunchParams = {
      name: name || undefined, role, project, backend: backendId || undefined,
      model: useConnectedModel ? undefined : modelId || undefined,
      config_source_revision: boundPicker ? connectedSource.binding_revision : undefined,
      effort: (offerEffort && effort) || undefined, fast: offerFast && fast, interface: agentInterface,
      ...(groupPicker && group.trim() ? { group: group.trim() } : {}),
    };
    if (onConfigure) {
      onConfigure(retainEmptyEffort
        ? { ...params, interface: "chat", effort: undefined, room_explicit_effort: "" }
        : { ...params, interface: "chat" });
      onClose();
      return;
    }
    launch.mutate(
      params,
      {
        onSuccess: (result) => {
          onLaunched?.(result.agent.agent_id);
          onClose();
        },
        onError: (err) => {
          // Surface the server's actual reason (e.g. a nonexistent project cwd
          // → runtime launch failure) instead of an opaque "HTTP 502".
          const e = err as { body?: { error?: { code?: string; message?: string } } };
          setOptionsOpen(true);
          if (boundPicker && (e?.body?.error?.code === "approval_required" || e?.body?.error?.code === "source_changed")) {
            setSourceNeedsReload(true);
          }
          if (isProviderSetupErrorCode(e?.body?.error?.code)) {
            returnedCheckStarted.current = false;
            setRepairBackendId(backendId);
          }
          setLaunchError({ message: e?.body?.error?.message ?? String(err), ...(isProviderSetupErrorCode(e?.body?.error?.code) ? { backendId, modelId } : {}) });
        },
      },
    );
  };

  const optional = projectDashboard && <span className="form-hint" aria-hidden="true"> (optional)</span>;
  const identityFields = (
    <>
      <div className="form-field">
        <label htmlFor="new-agent-name">Name{optional}</label>
        <input id="new-agent-name" value={name} onChange={(e) => setName(e.target.value)} placeholder="e.g. Atlas" />
      </div>
      {groupPicker && (
        <div className="form-field">
          <label htmlFor="new-agent-group">Group{optional}</label>
          <GroupPicker id="new-agent-group" value={group} groups={groups} onChange={setGroup} disabled={!project} />
          {!projectDashboard && <span className="form-hint">Leave blank to launch ungrouped.</span>}
        </div>
      )}
    </>
  );

  return (
    <Dialog.Root open={open} onOpenChange={(o) => { if (!o) onClose(); }}>
      <Dialog.Portal>
        <Dialog.Overlay className="dialog-overlay" data-ui="dialog" data-slot="overlay" />
        <Dialog.Content {...dialogFocus} className="dialog-content" data-ui="dialog" data-slot="content" data-variant="default">
          <Dialog.Title>{title}</Dialog.Title>
          <form onSubmit={handleSubmit} className="config-form">
            {projectDashboard ? (
              <div className="new-agent-identity">{identityFields}</div>
            ) : fixedProject ? (
              <div className="form-field">
                <label htmlFor="new-agent-project">Project</label>
                <output id="new-agent-project">{projectsData?.[fixedProject]?.title || fixedProject}</output>
              </div>
            ) : projectsData && projectEntries.length === 0 ? (
              // No project is seeded (FS-04.R14), so a home can have none: say
              // what blocks Launch and where to fix it (INV §8).
              <div className="form-field">
                <span>Project</span>
                <p className="form-warning" role="status">
                  No active projects yet. Add one in Settings → Projects to launch an agent.
                </p>
              </div>
            ) : (
              <div className="form-field">
                <label htmlFor="new-agent-project">Project</label>
                <select id="new-agent-project" value={project} onChange={(e) => setProject(e.target.value)}>
                  {projectEntries.map(([id]) => <option key={id} value={id}>{displayLabel(projectLabels, id)}</option>)}
                </select>
              </div>
            )}

            <div className="form-field">
              <span className="form-label">Runs with</span>
              {backendsError && (
                <p className="form-error" role="alert">
                  {backendsData ? "Backends could not be refreshed. These choices may be out of date." : "Backends could not be loaded."}{" "}
                  <button type="button" className="btn-link" onClick={() => void refetchBackends()} disabled={backendsFetching}>Retry</button>
                </p>
              )}
              {backendsData ? (
                <LaunchRuntimePicker
                  backends={withSelected(displayLabels(backendLabels), backendId)}
                  backend={backendId}
                  onBackend={chooseBackend}
                  models={boundPicker ? [["", `Use connected configuration · ${connectedModelLabel}`], ...modelChoices] : modelChoices}
                  model={useConnectedModel ? "" : modelId}
                  onModel={chooseModel}
                  modelControls={<>
                    {(offerFast || fastUnavailable) && (
                      <label className="chat-fast-toggle" title="Faster responses with higher provider usage">
                        {fastUnavailable ? "Fast mode (unavailable)" : "Fast mode"}<input type="checkbox" checked={fast} onChange={(e) => chooseFast(e.target.checked)} />
                      </label>
                    )}
                    {(offerEffort || effortUnavailable) && <ChoiceTrack label="Effort" choices={withSelected(effortChoices, effort)} value={effort} onChange={chooseEffort} />}
                    {selectedModel && !useConnectedModel && effortLevels.length === 0 && !effortUnavailable && <span className="form-hint">No effort setting</span>}
                  </>}
                />
              ) : !backendsError && <p className="form-hint" role="status">Loading backends…</p>}
              {unavailableChoice && <span className="form-error" role="alert">{unavailableChoice}</span>}
              {offerFast && fast && <span className="form-hint">Fast mode gives faster responses with higher provider usage.</span>}
              {sourceNeedsReload && <button type="button" className="btn-link" onClick={() => void reloadSource()}>Reload connected configuration</button>}
            </div>
            {providerDescription && (
              <p className={providerDescription.problem ? "form-warning" : "new-agent-provider"}>
                {providerDescription.problem ?? providerDescription.summary}
                {providerDescription.problem && <> <BackendSettingsLink backendId={backendId} onClick={() => { returnedCheckStarted.current = false; setRepairBackendId(backendId); }} /></>}
              </p>
            )}

            <div className="form-field">
              <span className="form-label">Persona</span>
              {rolesData && roleEntries.length === 0 && !role
                ? <span className="form-hint">No personas</span>
                : <ChoiceTrack label="Persona" choices={rolesData ? withSelected(displayLabels(personaLabels), role) : []} value={role} onChange={setRole} />}
              {roleInvalid && <span className="form-error">This persona is unavailable. Choose another persona.</span>}
            </div>

            {!projectDashboard && <details className="new-agent-options" open={optionsOpen} onToggle={(event) => setOptionsOpen(event.currentTarget.open)}>
              <summary>Advanced{agentInterface === "terminal" && !optionsOpen && <span className="form-hint">Terminal</span>}</summary>
              <div className="config-form">
                {identityFields}

                <div className="form-field">
                  <label>Interface</label>
                  <div className="interface-controls">
                    <label className="interface-option">
                      <input type="radio" name="interface" value="chat" checked={agentInterface === "chat"} onChange={() => chooseInterface("chat")} />
                      Chat
                    </label>
                    <label className={canTerminal ? "interface-option" : "interface-option interface-disabled"} title={terminalReason ?? (canTerminal ? "Terminal runtime" : "This backend does not support Terminal")}>
                      <input type="radio" name="interface" value="terminal" checked={agentInterface === "terminal"} disabled={!canTerminal} onChange={() => chooseInterface("terminal")} />
                      Terminal
                    </label>
                  </div>
                  {antigravity && terminalReason && <p className="form-hint">{terminalReason}</p>}
                </div>
              </div>
            </details>}

            {boundPicker && connectedSource.launch_unavailable_reason && (
              <p className="source-warning">{connectedSource.launch_unavailable_reason}</p>
            )}
            {sourceNeedsAttention && (
              <p className="source-warning">
                This backend's linked configuration needs attention
                {sourceBinding!.health ? ` (${sourceBinding!.health}${sourceBinding!.stale ? ", stale" : ""})` : ""}.
                Launch may be blocked — refresh or fix it in Settings → Backends → Configuration source first.
              </p>
            )}
            {checkConnectedSource && sourcesQuery.isError ? (
              <p className="form-error">Connected configuration could not be checked.{" "}
                <button type="button" className="btn-link" onClick={() => void reloadSource()}>Retry</button>
              </p>
            ) : sourceReadBlocked && <p role="status">Checking connected configuration…</p>}
            {supportMissing && (
              <div className="form-warning" role="status">
                <p>
                  Launch options could not be loaded for {[
                    chatSupportMissing ? "Chat" : "",
                    terminalSupportMissing ? "Terminal" : "",
                  ].filter(Boolean).join(" and ")}. Optional choices for those interfaces are unavailable.
                  {unverifiedSelection && " Retry to verify your selected options, or clear them to launch with defaults."}
                </p>
                <button type="button" onClick={() => void refetchBackends()} disabled={backendsFetching}>
                  {backendsFetching ? "Retrying…" : "Retry"}
                </button>
                {unverifiedSelection && <button type="button" onClick={clearUnverified}>Clear options</button>}
              </div>
            )}
            {launchError && <p className="form-error">{launchError.message}{launchError.backendId === backendId && <> <BackendSettingsLink backendId={backendId} onClick={() => { returnedCheckStarted.current = false; setRepairBackendId(backendId); }} /></>}</p>}
            {repairMessage && repairBackendId === backendId && <p role="status">{repairMessage}</p>}

            <div className="form-actions">
              <button type="button" onClick={onClose} disabled={launch.isPending}>Cancel</button>
              <button
                type="submit"
                className="ad-button-primary"
                disabled={launch.isPending || !role || roleInvalid || !project || unverifiedSelection || !!unavailableChoice || groupInvalid || sourceReadBlocked}
              >
                {onConfigure ? configureLabel : launch.isPending ? "Launching…" : "Launch"}
              </button>
            </div>
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
