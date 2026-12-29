import { useCallback, useEffect, useRef, useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { Link } from "react-router-dom";
import { useBackends, useConfig, useCreateBackend, useCreateProject, useLaunchAgent, useProjects, usePutConfig, useRefreshProvider, configErrorMessage } from "../../api/config";
import type { Backend, RefreshProviderResponse } from "../../schemas/backends";
import { BrowseDirectoryButton } from "../../components/ui";
import { DEFAULT_PROJECT_COLOR } from "../../lib/projectColors";
import { antigravitySignInCommand, describeProviderRuntime, providerInstallURL, providerName } from "../../lib/providerRuntime";
import { backendSettingsHref, isProviderSetupErrorCode } from "../settings/backendSettingsLink";
import { getCurrentSessions } from "../../api/client";
import { backendIdFor } from "../settings/AddBackendDialog";

type Check = { pending: boolean; result?: RefreshProviderResponse; error?: string; identity?: string };
type ModelImport = { modelId: string; message: string; saved?: boolean };

function readinessIdentity(backend: Backend, modelId = backend.default_model): string {
  return JSON.stringify({ type: backend.type, env: backend.env ?? {}, modelId, model: backend.models[modelId] });
}

const seededProviders = ["claude", "codex"];

export function FirstChatSetup({ onComplete }: { onComplete: (agentId?: string) => void }) {
  const { data: catalog, refetch: refetchCatalog } = useBackends();
  const { data: config, refetch: refetchConfig } = useConfig();
  const projectsQuery = useProjects();
  const { mutateAsync: refreshProvider } = useRefreshProvider();
  const addBackend = useCreateBackend();
  const create = useCreateProject();
  const launch = useLaunchAgent();
  const complete = usePutConfig();
  const [checks, setChecks] = useState<Record<string, Check>>({});
  const generations = useRef<Record<string, number>>({});
  const started = useRef(false);
  const savedCatalog = useRef(catalog);
  savedCatalog.current = catalog;
  const [backend, setBackend] = useState("");
  const [modelChoices, setModelChoices] = useState<Record<string, string>>({});
  const providerInput = useRef<HTMLSelectElement>(null);
  const addingBackendId = useRef<string>();
  const [adding, setAdding] = useState(false);
  const selected = catalog?.backends[backend];
  const antigravity = selected?.type === "antigravity-acp";
  const antigravityIds = Object.keys(catalog?.backends ?? {}).filter((id) => catalog?.backends[id]?.type === "antigravity-acp");
  const modelId = selected && Object.prototype.hasOwnProperty.call(selected.models, modelChoices[backend] ?? "")
    ? modelChoices[backend] : selected?.default_model;
  // Only the person's own choice is kept against a late result; an automatic preselection
  // yields to the configured default once it is ready (FS-04.R62).
  const backendChosen = useRef(false);
  const [project, setProject] = useState("");
  const projectChosen = useRef(false);
  const [folder, setFolder] = useState("");
  const [createdProject, setCreatedProject] = useState("");
  const [projectNeedsRepair, setProjectNeedsRepair] = useState(false);
  const [launched, setLaunched] = useState<{ id: string; backend: string; project: string; etag?: string }>();
  const [error, setError] = useState<string>();
  const [launchRepair, setLaunchRepair] = useState<string>();
  const [uncertain, setUncertain] = useState(false);
  const [recoveryChats, setRecoveryChats] = useState<Array<{ agent: { agent_id: string; name: string } }>>([]);
  const [pending, setPending] = useState(false);
  const claimed = useRef(false);
  const finished = useRef(false);
  const repairTarget = useRef<string>();
  const mounted = useRef(false);
  const selection = useRef<{ backend: string; modelId: string }>();
  const attemptedImports = useRef(new Set<string>());
  const activeImports = useRef(new Set<string>());
  const [importing, setImporting] = useState<Record<string, boolean>>({});
  const [imports, setImports] = useState<Record<string, ModelImport | undefined>>({});
  const [importNeedsReload, setImportNeedsReload] = useState<Record<string, boolean>>({});
  const eligible = (config?.onboarding.launchable_projects ?? []).filter((id) => projectsQuery.data?.[id] && !projectsQuery.data[id].archived);

  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);

  const importModels = useCallback(async (target: { backend: string; modelId: string }, generation: number, current: NonNullable<typeof catalog>) => {
    const { backend: id, modelId } = target;
    const isCurrent = () => mounted.current && selection.current === target && generations.current[id] === generation;
    if (!isCurrent() || claimed.current || finished.current || savedCatalog.current?.catalogEtag !== current.catalogEtag ||
        activeImports.current.has(id)) return;
    attemptedImports.current.add(id);
    activeImports.current.add(id);
    setImporting((previous) => ({ ...previous, [id]: true }));
    setImports((previous) => ({ ...previous, [id]: undefined }));
    try {
      const result = await refreshProvider({ backendId: id, modelId, catalogEtag: current.catalogEtag });
      const added = result.catalog?.status === "added";
      const latest = added ? await refetchCatalog({ cancelRefetch: false }) : undefined;
      const reloaded = latest?.isSuccess && latest.fetchStatus === "idle" &&
        !!latest.data && latest.data.catalogEtag !== current.catalogEtag;
      if (added && mounted.current) setImportNeedsReload((previous) => ({ ...previous, [id]: !reloaded }));
      if (!isCurrent()) return;
      setChecks((previous) => ({ ...previous, [id]: {
        pending: false, result, identity: readinessIdentity(current.backends[id], modelId),
      } }));
      const count = result.catalog?.added_count ?? 0;
      const saved = `Added ${count} ${count === 1 ? "model" : "models"}.`;
      const message = added ? !reloaded ? `${saved} Saved choices could not be loaded.` :
        latest?.data?.catalogEtag === result.catalogEtag ? `${saved} Choose a model above.` :
          `${saved} Loaded the latest saved choices.` :
        result.catalog?.status === "unchanged" ? "No new models found." :
        result.runtime?.state === "available" && result.credentials?.detail !== "not_logged_in"
          ? "Antigravity returned no usable model list. Retry import or enter a model ID in backend settings."
          : "Model import skipped. Repair Antigravity and check again.";
      setImports((previous) => ({ ...previous, [id]: { modelId, message, saved: added } }));
    } catch (failure) {
      const latest = await refetchCatalog();
      if (mounted.current) setImportNeedsReload((previous) => ({ ...previous, [id]: !latest.isSuccess }));
      if (!isCurrent()) return;
      const message = latest.isSuccess
        ? `${configErrorMessage(failure)} Saved choices reloaded. Check again if settings changed.`
        : `${configErrorMessage(failure)} Saved choices could not be reloaded. Check again before retrying.`;
      setImports((previous) => ({ ...previous, [id]: { modelId, message } }));
    } finally {
      activeImports.current.delete(id);
      if (mounted.current) setImporting((previous) => ({ ...previous, [id]: false }));
    }
  }, [refreshProvider, refetchCatalog]);

  const check = useCallback(async (id: string, chosenModel?: string, allowImport = false) => {
    const current = savedCatalog.current;
    const target = selection.current;
    const generation = (generations.current[id] ?? 0) + 1;
    generations.current[id] = generation;
    if (!current?.backends[id]) {
      setChecks((previous) => ({ ...previous, [id]: { pending: false, error: "This backend is unavailable. Choose another ready provider." } }));
      return;
    }
    setChecks((previous) => ({ ...previous, [id]: { pending: true } }));
    try {
      const result = await refreshProvider({
        backendId: id,
        modelId: chosenModel,
        catalogEtag: current.catalogEtag,
        checkOnly: true,
      });
      if (!mounted.current || generations.current[id] !== generation) return;
      setChecks((previous) => ({ ...previous, [id]: { pending: false, result, identity: readinessIdentity(result.backend ?? current.backends[id], chosenModel) } }));
      if (allowImport && target?.backend === id && target.modelId === chosenModel &&
          current.backends[id].type === "antigravity-acp" && !attemptedImports.current.has(id) &&
          result.runtime?.state === "available" && result.credentials?.status === "ok" && !result.check_error &&
          result.catalogEtag === current.catalogEtag) {
        await importModels(target, generation, current);
      }
    } catch (failure) {
      if (!mounted.current || generations.current[id] !== generation) return;
      setChecks((previous) => ({ ...previous, [id]: { pending: false, error: configErrorMessage(failure) } }));
      if ((failure as { body?: { error?: { code?: string } } }).body?.error?.code === "backend_catalog_changed") void refetchCatalog();
    }
  }, [refreshProvider, refetchCatalog, importModels]);

  useEffect(() => {
    if (!catalog || started.current) return;
    started.current = true;
    const knownReady = seededProviders.filter((id) => {
      const entry = catalog.backends[id];
      return entry && entry.type !== "antigravity-acp" && catalog.credentials?.[id]?.status === "ok" && catalog.provider_runtimes[id]?.[entry.default_model]?.state === "available";
    });
    const preferred = knownReady.find((id) => catalog.backends[id].default) ?? knownReady[0];
    if (preferred) setBackend((previous) => previous || preferred);
    for (const id of seededProviders) {
      if (catalog.backends[id] && catalog.backends[id].type !== "antigravity-acp") void check(id);
    }
  }, [catalog, check]);

  useEffect(() => {
    const refresh = () => {
      if (document.visibilityState === "hidden" || !repairTarget.current) return;
      const id = repairTarget.current;
      const target = selection.current;
      repairTarget.current = undefined;
      void refetchCatalog().then((result) => {
        if (!mounted.current || !result.isSuccess || !result.data) return;
        savedCatalog.current = result.data;
        const entry = result.data?.backends[id];
        if (entry?.type !== "antigravity-acp") return check(id);
        if (selection.current !== target || target?.backend !== id || activeImports.current.has(id)) return;
        const choice = modelChoices[id];
        const model = Object.prototype.hasOwnProperty.call(entry.models, choice ?? "") ? choice : entry.default_model;
        selection.current = { backend: id, modelId: model };
        setImportNeedsReload((previous) => ({ ...previous, [id]: false }));
        return check(id, model, true);
      });
    };
    window.addEventListener("focus", refresh);
    document.addEventListener("visibilitychange", refresh);
    return () => {
      window.removeEventListener("focus", refresh);
      document.removeEventListener("visibilitychange", refresh);
    };
  });

  const ready = useCallback((id: string) => !!catalog?.backends[id] && checks[id]?.identity === readinessIdentity(catalog.backends[id]) && !checks[id]?.pending && checks[id]?.result?.runtime?.state === "available" && checks[id]?.result?.credentials?.status === "ok" && !checks[id]?.result?.check_error, [checks, catalog]);
  useEffect(() => {
    if (!catalog || backendChosen.current || pending || launched) return;
    const defaultId = Object.keys(catalog.backends).find((id) => catalog.backends[id].default);
    if (defaultId && defaultId !== backend && ready(defaultId)) { setBackend(defaultId); return; }
    if (backend) return;
    const selected = seededProviders.find(ready);
    if (selected) setBackend(selected);
  }, [ready, catalog, backend, pending, launched]);
  useEffect(() => {
    if (!projectChosen.current && eligible.length) {
      projectChosen.current = true;
      setProject(eligible.includes(config?.default_project ?? "") ? config!.default_project : eligible[0]);
    }
  }, [eligible, project, config]);

  const addAntigravity = async () => {
    if (!catalog || adding || pending) return;
    setAdding(true);
    setError(undefined);
    const id = addingBackendId.current ?? backendIdFor("Antigravity", "antigravity-acp", Object.keys(catalog.backends));
    addingBackendId.current = id;
    try {
      const created = await addBackend.mutateAsync({ backend_id: id, name: "Antigravity", type: "antigravity-acp", connect_native_configuration: false });
      backendChosen.current = true;
      setBackend(created.backend_id);
      const latest = await refetchCatalog();
      if (!mounted.current) return;
      if (latest.isSuccess && latest.data) savedCatalog.current = latest.data;
      const model = latest.data?.backends[created.backend_id]?.default_model;
      if (model) selection.current = { backend: created.backend_id, modelId: model };
      void check(created.backend_id, model, latest.isSuccess);
      requestAnimationFrame(() => providerInput.current?.focus());
    } catch (failure) {
      if ((failure as { body?: { error?: { code?: string } } }).body?.error?.code === "backend_exists") {
        addingBackendId.current = undefined;
        void refetchCatalog();
      }
      setError(configErrorMessage(failure));
    } finally {
      setAdding(false);
    }
  };

  const agyCheck = antigravity ? checks[backend] : undefined;
  const agyResult = antigravity && agyCheck?.identity === readinessIdentity(selected, modelId) ? agyCheck?.result : undefined;
  const agyAvailable = agyResult?.runtime?.state === "available";
  const agyUnknown = agyAvailable && agyResult?.credentials?.detail === "status_check_unavailable";
  const canTryAntigravity = agyAvailable && !agyCheck?.pending && !agyResult?.check_error && (agyUnknown || agyResult?.credentials?.status === "ok");
  const importFeedback = imports[backend]?.modelId === modelId ? imports[backend] : undefined;
  const checkAntigravityAgain = async () => {
    if (!modelId || agyCheck?.pending || activeImports.current.has(backend)) return;
    let target = selection.current;
    if (importNeedsReload[backend]) {
      const latest = await refetchCatalog({ cancelRefetch: false });
      if (!mounted.current || selection.current !== target || claimed.current ||
          !latest.isSuccess || latest.fetchStatus !== "idle" || !latest.data) return;
      savedCatalog.current = latest.data;
      const entry = latest.data.backends[backend];
      setImportNeedsReload((previous) => ({ ...previous, [backend]: false }));
      if (entry?.type !== "antigravity-acp") return;
      if (imports[backend]?.saved) {
        setImports((previous) => ({ ...previous, [backend]: { modelId, message: "Saved model choices reloaded." } }));
        return;
      }
      const model = Object.prototype.hasOwnProperty.call(entry.models, modelId) ? modelId : entry.default_model;
      target = { backend, modelId: model };
      selection.current = target;
      setImports((previous) => ({ ...previous, [backend]: undefined }));
      void check(backend, target.modelId, true);
      return;
    }
    if (target?.backend !== backend || target.modelId !== modelId) {
      const entry = savedCatalog.current?.backends[backend];
      if (!entry) return;
      target = { backend, modelId: Object.prototype.hasOwnProperty.call(entry.models, modelId) ? modelId : entry.default_model };
      selection.current = target;
    }
    void check(backend, target.modelId, true);
  };

  const finish = async (selection: { id: string; backend: string; project: string; etag?: string }) => {
    // The server fills the default only if the stored one is unusable (FS-04.R64).
    await complete.mutateAsync({ onboarding_complete: true, onboarding_backend: selection.backend, onboarding_catalog_etag: selection.etag, onboarding_default_project: selection.project });
    onComplete(selection.id);
  };
  const start = async () => {
    if (claimed.current || activeImports.current.has(backend)) return;
    claimed.current = true;
    setPending(true);
    setError(undefined);
    setLaunchRepair(undefined);
    let phase: "create" | "launch" | "complete" = launched ? "complete" : "create";
    try {
      if (launched) { await finish(launched); return; }
      let projectId = createdProject || project;
      if (!projectId) {
        const cwd = folder.trim();
        const title = cwd.replace(/\/+$/, "").split("/").pop() || "My project";
        const result = await create.mutateAsync({ project: "", title, cwd, color: [...DEFAULT_PROJECT_COLOR] as [number, number, number], add_dirs: [], context_prompt: "", base_branch: "", setup_command: "", resource_dir: "", require_cwd: true });
        setCreatedProject(result.project);
        projectId = result.project;
        if (result.warnings?.some((warning) => warning.code === "cwd_not_found")) {
          setProjectNeedsRepair(true);
          setError("The project was created, but its folder was not found. Repair its folder in Settings before starting your chat.");
          return;
        }
      }
      phase = "launch";
      const result = await launch.mutateAsync({ project: projectId, backend, ...(antigravity && modelId ? { model: modelId } : {}), role: config?.default_role || "default", interface: "chat" });
      const confirmed = { id: result.agent.agent_id, backend, project: projectId, etag: catalog?.catalogEtag };
      finished.current = true;
      setLaunched(confirmed);
      phase = "complete";
      await finish(confirmed);
    } catch (failure) {
      const typed = failure as { body?: { error?: { code?: string }; code?: string }; code?: string };
      const code = typed.body?.error?.code ?? typed.body?.code ?? typed.code;
      const agyRefusal = phase === "launch" && antigravity && code === "runtime_start_failed";
      if (isProviderSetupErrorCode(code) || agyRefusal) setLaunchRepair(backend);
      const status = (failure as { status?: number }).status;
      const fieldErrors = (failure as { body?: { errors?: Array<{ code?: string; message?: string }> } }).body?.errors;
      const unusableFolder = fieldErrors?.find((fieldError) => fieldError.code === "cwd_unusable");
      if (unusableFolder) setError(`Chuck can't use that folder. ${unusableFolder.message ?? ""}`.trim());
      else if (phase !== "complete" && !agyRefusal && (!status || status >= 500)) {
        setUncertain(true);
        void projectsQuery.refetch();
        if (phase === "launch") void getCurrentSessions().then(setRecoveryChats).catch((readFailure) => setError(`The chat launch outcome is unknown, and current chats could not be loaded: ${configErrorMessage(readFailure)}. Use Set up later to inspect your chats before starting another.`));
        setError(`The ${phase === "create" ? "project creation" : "chat launch"} outcome is unknown. Use Set up later to inspect Projects and your chats before starting another.`);
      } else setError(configErrorMessage(failure));
    } finally {
      claimed.current = false;
      setPending(false);
    }
  };
  const later = async () => {
    if (claimed.current) return;
    claimed.current = true;
    setPending(true);
    try { await complete.mutateAsync({ onboarding_complete: true }); finished.current = true; onComplete(); }
    catch (failure) { setError(configErrorMessage(failure)); }
    finally { claimed.current = false; setPending(false); }
  };

  const ProviderDisclosure = antigravity ? "details" : "div";
  return <Dialog.Root open modal><Dialog.Portal>
    <Dialog.Overlay className="dialog-overlay onboarding-overlay" data-ui="dialog" data-slot="overlay" />
    <Dialog.Content className="dialog-content onboarding-wizard" data-ui="dialog" data-variant="onboarding" aria-describedby={undefined} onInteractOutside={(event) => event.preventDefault()} onEscapeKeyDown={(event) => event.preventDefault()}>
      <div className="onboarding-flow" data-ui="onboarding" data-variant="launch">
        <Dialog.Title>Welcome to Chuck</Dialog.Title>
        <div className="wizard-step" data-ui="onboarding" data-slot="step" data-variant="launch">
          <h3>Start your first chat</h3>
          <p className="wizard-step-desc">Choose a provider and project for your first chat.</p>
          <ProviderDisclosure className={antigravity ? "new-agent-options" : undefined}>
            {antigravity && <summary>Claude and Codex setup</summary>}
          <div aria-live="polite">
            {seededProviders.map((id) => {
              const entry = catalog?.backends[id];
              if (!entry || entry.type === "antigravity-acp") return null;
              const outcome = checks[id];
              const result = outcome?.result;
              const detail = result?.credentials?.detail;
              const missing = result?.runtime?.state === "missing" && result.runtime.source === "detected";
              const runtimeProblem = result?.runtime ? describeProviderRuntime(entry.type, result.runtime).problem : undefined;
              return <div className="form-field" key={id}>
                <strong>{providerName(entry.type)}</strong>
                <p className="form-hint">{outcome?.pending || !outcome ? "Checking…" : ready(id) ? "Ready" : outcome.error || result?.check_error?.message || runtimeProblem || (detail === "cli_incompatible" ? "The installed CLI does not support this sign-in check. Update it, then check again." : detail === "not_logged_in" ? "Sign in to continue." : "The check could not complete. Native sign-in could not be confirmed.")}</p>
                {!outcome?.pending && !ready(id) && <>
                  {detail === "not_logged_in" && <p className="form-hint">Run <code>chuck auth {id}</code> in your terminal, then check again.</p>}
                  {missing && <a href={providerInstallURL(entry.type)} target="_blank" rel="noopener">Install {providerName(entry.type)}</a>}
                  <button className="ad-button-secondary onboarding-provider-action" type="button" onClick={() => void check(id)} disabled={pending}>Check again</button>
                  <a href={backendSettingsHref(id)} target="_blank" rel="noopener" onClick={() => { repairTarget.current = id; }} aria-label={`Open backend settings for ${providerName(entry.type)} in a new tab`}>Open backend settings ↗</a>
                </>}
              </div>;
            })}
          </div>
          </ProviderDisclosure>
          {catalog && <p className="form-hint">When Google sign-in is confirmed, Chuck imports available models into the selected Antigravity backend.</p>}
          {catalog && antigravityIds.length === 0 && <button className="ad-button-secondary onboarding-provider-action" type="button" onClick={() => void addAntigravity()} disabled={adding || pending || !!launched}>
            {adding ? "Adding Antigravity…" : "Add Antigravity"}
          </button>}
          <div className="form-field"><label htmlFor="first-chat-provider">Provider</label><select ref={providerInput} id="first-chat-provider" value={backend} onChange={(event) => {
            const id = event.target.value;
            backendChosen.current = true;
            setBackend(id);
            const entry = catalog?.backends[id];
            selection.current = undefined;
            if (entry?.type === "antigravity-acp") {
              const choice = modelChoices[id];
              const model = Object.prototype.hasOwnProperty.call(entry.models, choice ?? "") ? choice : entry.default_model;
              selection.current = { backend: id, modelId: model };
              if (!activeImports.current.has(id)) void check(id, model, true);
              else setChecks((previous) => ({ ...previous, [id]: { pending: false } }));
            }
          }} disabled={adding || pending || !!launched}>
            {!backend && <option value="">Waiting for a ready provider</option>}
            {seededProviders.filter((id) => !antigravityIds.includes(id) && (ready(id) || id === backend)).map((id) => <option key={id} value={id} disabled={!ready(id)}>{catalog?.backends[id]?.name || id}</option>)}
            {antigravityIds.map((id) => <option key={id} value={id}>{catalog?.backends[id]?.name}</option>)}
          </select><p className="form-hint">Your selected provider becomes the default for new agents if the original default is unchanged.</p></div>
          {antigravity && <div className="form-field">
            <label htmlFor="first-chat-model">Model</label>
            <select id="first-chat-model" value={modelId} disabled={pending || !!launched} onChange={(event) => {
              const choice = event.target.value;
              setModelChoices((previous) => ({ ...previous, [backend]: choice }));
              setError(undefined);
              setLaunchRepair(undefined);
              selection.current = { backend, modelId: choice };
              void check(backend, choice);
            }}>
              {Object.entries(selected.models).map(([id, model]) => <option key={id} value={id}>{model.name || id}</option>)}
            </select>
            <div aria-live="polite">
              {agyResult?.runtime && <p className="form-hint">{describeProviderRuntime(selected.type, agyResult.runtime).summary}</p>}
              <p className="form-hint">{agyCheck?.pending ? "Checking Antigravity…" :
                agyCheck?.error || agyResult?.check_error?.message ||
                (!agyResult ? "Check your installed Antigravity CLI." :
                  agyResult.runtime?.state === "missing" ? "Install the Antigravity CLI (agy) and check again." :
                  agyUnknown ? "This CLI could not report sign-in status. You can try first chat." :
                  agyResult.credentials?.status === "ok" ? "Google sign-in confirmed. Model access is checked at launch." :
                  "Sign in with Google, then check again.")}</p>
              {importing[backend] ? <p className="form-hint">Importing models…</p> :
                importFeedback && <p className="form-hint">{importFeedback.message}</p>}
            </div>
            {agyResult?.runtime?.state === "missing" && <a href={providerInstallURL(selected.type)} target="_blank" rel="noopener">Install Antigravity</a>}
            {agyAvailable && agyResult?.credentials?.status !== "ok" && <p className="form-hint">To sign in with Google, run <code>{antigravitySignInCommand(backend, modelId === selected.default_model ? undefined : modelId)}</code> in your terminal.</p>}
            <div className="form-actions">
              <button className="ad-button-secondary onboarding-provider-action" type="button" onClick={() => void checkAntigravityAgain()} aria-disabled={agyCheck?.pending || importing[backend]} disabled={pending || !!launched}>{importNeedsReload[backend] ? "Reload models" : "Check again"}</button>
              <button type="button" onClick={() => {
                const current = savedCatalog.current;
                const target = selection.current;
                if (canTryAntigravity && !importNeedsReload[backend] && current && target?.backend === backend && target.modelId === modelId) {
                  void importModels(target, generations.current[backend], current);
                }
              }} aria-disabled={!canTryAntigravity || !!importing[backend] || !!importNeedsReload[backend]} disabled={pending || !!launched}>Import models</button>
            </div>
          </div>}
          {backend && catalog && !catalog.backends[backend] && <p className="form-error">The selected backend is unavailable. Choose another ready provider.</p>}
          <div className="form-field"><label htmlFor="first-chat-project">Project</label><select id="first-chat-project" value={project} onChange={(event) => { projectChosen.current = true; setProject(event.target.value); }} disabled={pending || !!createdProject || !!launched}>
            <option value="">Choose a folder for a new project</option>
            {eligible.map((id) => <option key={id} value={id}>{projectsQuery.data?.[id]?.title || id}</option>)}
          </select></div>
          {!project && <div className="form-field"><label htmlFor="first-chat-folder">Project folder</label><div className="field-with-action"><input id="first-chat-folder" value={folder} onChange={(event) => { projectChosen.current = true; setFolder(event.target.value); }} disabled={pending || !!createdProject || !!launched} placeholder="~/Projects/my-app" /><BrowseDirectoryButton label="Choose project folder" disabled={pending || !!createdProject || !!launched} onPicked={(path) => { projectChosen.current = true; setFolder(path); }} onError={setError} /></div></div>}
          {backend && !antigravity && <details className="new-agent-options"><summary>Advanced</summary><p className="form-hint">Optionally link your native configuration or change provider settings before starting.</p><a href={backendSettingsHref(backend)} target="_blank" rel="noopener" onClick={() => { repairTarget.current = backend; }}>Open backend settings in a new tab</a></details>}
          {error && <p className="form-error" role="alert">{error}</p>}
          {(launchRepair || antigravity) && <a href={backendSettingsHref(launchRepair || backend)} target="_blank" rel="noopener" onClick={() => { repairTarget.current = launchRepair || backend; }}>Open backend settings in a new tab</a>}
          {uncertain && <div className="form-info"><p>Check existing projects and chats before retrying.</p><a href="/settings?tab=projects" target="_blank" rel="noopener">Open Projects in a new tab</a>{recoveryChats.map(({ agent }) => <p key={agent.agent_id}><Link to={`/agent/${agent.agent_id}`} target="_blank">Open {agent.name || agent.agent_id}</Link></p>)}</div>}
          {launched && <p className="form-info">Your chat is ready. <Link to={`/agent/${launched.id}`} target="_blank">Open chat</Link>. Retry finishing setup to keep it from reopening.</p>}
          {projectNeedsRepair && <p className="form-hint"><a href="/settings?tab=projects" target="_blank" rel="noopener">Open project settings in a new tab</a>. <button type="button" onClick={() => { void refetchConfig().then((result) => { if (result.data?.onboarding.launchable_projects?.includes(createdProject)) { setProjectNeedsRepair(false); setError(undefined); } }); }}>Check repaired folder</button></p>}
          <div className="form-actions" data-slot="actions"><button type="button" className="ad-button-primary" onClick={() => void start()} disabled={adding || pending || importing[backend] || uncertain || projectNeedsRepair || (!launched && (!(antigravity ? canTryAntigravity : ready(backend)) || (!project && !folder.trim()))) }>{pending ? launched ? "Finishing setup…" : "Starting chat…" : launched ? "Finish setup" : agyUnknown ? "Try first chat" : "Start chat"}</button></div>
        </div>
        <div className="onboarding-actions" data-slot="footer"><button type="button" className="btn-link" onClick={() => void later()} disabled={adding || pending}>Set up later</button></div>
      </div>
    </Dialog.Content>
  </Dialog.Portal></Dialog.Root>;
}
