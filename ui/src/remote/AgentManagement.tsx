import { ConfirmDialog } from "../components/ui";
import { useEffect, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { archiveAgent, cloneAgent, renameAgent, setSessionConfig, switchRuntime, updateAgentIdentity } from "../api/client";
import type { AgentState } from "../api/types";
import { useConnection } from "./connection";
import { getRuntimeOptions } from "./api";
import { navigate, navigationFromHere } from "./router";
import { GroupPicker, groupNameError, projectGroupLabels } from "../components/ui/GroupPicker";
import { useRoles } from "../api/config";
import { personaIdentityLabel } from "../lib/personas";
import { hostNoun } from "../lib/host";
import { linkedChildren } from "../features/sideChat/placement";
import { ArchiveLinkedChats } from "../features/sideChat/ArchiveLinkedChats";

export function AgentManagement({ agent, offline, busy, act, rename, setRename, error, action }: { agent: AgentState; offline: boolean; busy: boolean; act: (fn: () => Promise<unknown>, after?: (result: unknown) => void) => void; rename: string; setRename: (value: string) => void; error: string | null; action?: "rename" | "group" | "runtime" }) {
  const { data: roles } = useRoles();
  const options = useQuery({ queryKey: ["runtime-options"], queryFn: getRuntimeOptions });
  const [runtime, setRuntime] = useState({ backend: agent.backend, model: agent.model, effort: agent.effort ?? "" });
  const allAgents = useConnection((state) => state.agents);
  const children = linkedChildren(allAgents, agent.agent_id);
  const groups = useMemo(() => projectGroupLabels(allAgents, agent.project), [allAgents, agent.project]);
  const [group, setGroup] = useState(agent.group ?? "");
  const groupInvalid = !!groupNameError(group);
  const [archiveConfirm, setArchiveConfirm] = useState(false);
  // A runtime change from either device restarts the switch draft from the
  // agent's live runtime (FS-20.R17).
  useEffect(() => setRuntime({ backend: agent.backend, model: agent.model, effort: agent.effort ?? "" }), [agent.backend, agent.model, agent.effort]);
  useEffect(() => setGroup(agent.group ?? ""), [agent.agent_id, agent.group]);
  const findModel = (backendID: string, modelID: string) => options.data?.backends.find((item) => item.id === backendID)?.models.find((item) => item.id === modelID);
  const backend = options.data?.backends.find((item) => item.id === runtime.backend);
  const model = findModel(runtime.backend, runtime.model);
  const disable = offline || busy || !agent.running || agent.interface !== "chat";
  // Choosing a model always starts from that model's default effort.
  const selectModel = (backendID: string, modelID: string) => setRuntime({ backend: backendID, model: modelID, effort: findModel(backendID, modelID)?.default_effort ?? "" });
  const selectBackend = (backendID: string) => {
    const next = options.data?.backends.find((item) => item.id === backendID);
    selectModel(backendID, (next?.models.find((item) => item.id === next.default_model) ?? next?.models[0])?.id ?? "");
  };
  return (
    <section className="phone-section phone-manage" aria-label="Agent management">
      {(!action || action === "rename") && <form className="phone-card phone-form phone-manage-rename" onSubmit={(event) => { event.preventDefault(); if (rename.trim()) act(() => renameAgent(agent.agent_id, rename.trim()), () => setRename("")); }}>
        <label className="phone-field">Name<input value={rename} placeholder={agent.name || personaIdentityLabel(agent.role, roles?.[agent.role])} onChange={(event) => setRename(event.target.value)} /></label>
        <button type="submit" disabled={offline || busy || !rename.trim()}>Rename</button>
      </form>}
      {(!action || action === "group") && agent.side_chat?.active && <p>Group follows the parent while this Side Chat is linked.</p>}
      {(!action || action === "group") && !agent.side_chat?.active && <form className="phone-card phone-form phone-manage-group" onSubmit={(event) => { event.preventDefault(); if (groupInvalid) return; act(() => updateAgentIdentity(agent.agent_id, { group: group.trim() }), () => setGroup(group.trim())); }}>
        <label className="phone-field">Group<GroupPicker id="phone-manage-group" value={group} groups={groups} onChange={setGroup} disabled={offline || busy} /></label>
        <button type="submit" disabled={offline || busy || groupInvalid}>Save group</button>
      </form>}
      {(!action || action === "runtime") && agent.running && agent.interface === "chat" && (
        <form className="phone-card phone-form" onSubmit={(event) => { event.preventDefault(); act(() => switchRuntime(agent.agent_id, runtime)); }}>
          <p className="phone-card-kicker">Runtime</p>
          <label className="phone-field">Backend<select value={runtime.backend} onChange={(event) => selectBackend(event.target.value)}><option value="">Choose…</option>{(options.data?.backends ?? []).map((item) => <option key={item.id} value={item.id}>{item.name || item.id}</option>)}</select></label>
          <label className="phone-field">Model<select value={runtime.model} onChange={(event) => selectModel(runtime.backend, event.target.value)}>{(backend?.models ?? []).map((item) => <option key={item.id} value={item.id}>{item.name || item.id}</option>)}</select></label>
          {(model?.efforts.length ?? 0) > 0 && <label className="phone-field">Effort<select value={runtime.effort} onChange={(event) => setRuntime({ ...runtime, effort: event.target.value })}><option value="">Model default</option>{model!.efforts.map((effort) => <option key={effort} value={effort}>{effort}</option>)}</select></label>}
          <button type="submit" disabled={disable || !runtime.backend || !runtime.model}>Switch runtime</button>
        </form>
      )}
      {!action && <>
      {agent.fast_available && <label className="phone-card phone-check"><input type="checkbox" checked={agent.fast} disabled={disable} onChange={(event) => act(() => setSessionConfig(agent.agent_id, { fast: event.target.checked }))} /> Fast mode</label>}
      <div className="phone-card phone-manage-lifecycle">
        <button type="button" disabled={offline || busy || !agent.clone?.available} title={agent.clone?.reason} onClick={() => { const go = navigationFromHere(); act(() => cloneAgent(agent.agent_id), (result) => go(`/agent/${encodeURIComponent((result as { agent: { agent_id: string } }).agent.agent_id)}`)); }}>Clone</button>
        {agent.clone && !agent.clone.available && <p className="phone-meta">{agent.clone.reason}</p>}
        <button type="button" className="ad-button-danger" disabled={offline || busy} onClick={() => setArchiveConfirm(true)}>Archive</button>
      </div>
      </>}
      {!archiveConfirm && error && <p className="phone-error" role="alert">{error}</p>}
      <ConfirmDialog
        open={archiveConfirm}
        title="Archive this agent?"
        confirmLabel="Archive agent"
        destructive
        pending={busy}
        confirmDisabled={offline || children.length > 0}
        confirmDisabledReason={offline ? `Reconnect to the ${hostNoun()} to archive this agent.` : undefined}
        onCancel={() => setArchiveConfirm(false)}
        onConfirm={() => { const go = navigationFromHere(); act(() => archiveAgent(agent.agent_id), () => go(`/project/${encodeURIComponent(agent.project)}`)); }}
      >
        {children.length ? <ArchiveLinkedChats children={children} onOpen={(id) => navigate(`/agent/${encodeURIComponent(id)}`)} /> : <p>Restore is available on the desktop.</p>}
        {error && <p className="phone-error" role="alert">{error}</p>}
      </ConfirmDialog>
    </section>
  );
}
