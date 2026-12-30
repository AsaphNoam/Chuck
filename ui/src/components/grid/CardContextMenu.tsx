import { useEffect, useMemo, useState } from "react";
import * as Dialog from "@radix-ui/react-dialog";
import { createPortal } from "react-dom";
import { useNavigate } from "react-router-dom";
import { archiveAgent, cloneAgent, expectCreatedAgent, getCapabilities, renameAgent, resumeAgent, stopAgent, switchRuntime, updateAgentIdentity } from "../../api/client";
import { useBackends } from "../../api/config";
import type { AgentState } from "../../api/types";
import { antigravityTerminalReason, launchSupportFor } from "../../schemas/backends";
import { useMenuPlacement } from "../../lib/menuPlacement";
import { resetRuntimeForBackend, resetRuntimeForModel, terminalTargetEligibility } from "../../lib/runtimeSelection";
import { useAgentStore } from "../../store/agentStore";
import { useUiStore } from "../../store/uiStore";
import { ConfirmDialog } from "../ui";
import { displayLabels } from "../../lib/labels";
import { GroupPicker, groupNameError, projectGroupLabels } from "../ui/GroupPicker";
import { linkedChildren, sideChatConflict } from "../../features/sideChat/placement";
import { ArchiveLinkedChats } from "../../features/sideChat/ArchiveLinkedChats";

type DialogKind = "rename" | "stop" | "switch" | "group" | "archive";
type ActiveDialog = { kind: DialogKind; agent: AgentState; opener?: HTMLElement };

export function CardContextMenu() {
  const menu = useUiStore((state) => state.contextMenu);
  const close = useUiStore((state) => state.closeContextMenu);
  const pushError = useUiStore((state) => state.pushError);
  const agents = useAgentStore((state) => state.agents);
  const agent = menu ? agents[menu.agentId] : null;
  const navigate = useNavigate();
  const { data: backends, refetch: refetchBackends, isFetching: backendsFetching } = useBackends();
  const [dialog, setDialog] = useState<ActiveDialog | null>(null);
  const [name, setName] = useState("");
  const [group, setGroup] = useState("");
  const [runtime, setRuntime] = useState({ interface: "chat", backend: "", model: "", effort: "" });
  const [dialogError, setDialogError] = useState("");
  const [switching, setSwitching] = useState(false);
  const [terminalAvailable, setTerminalAvailable] = useState(true);
  const placement = useMenuPlacement(menu);

  useEffect(() => {
    if (!menu) return;
    const onPointerDown = (event: MouseEvent) => {
      if (!(event.target as HTMLElement)?.closest(".context-menu")) close();
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") close();
    };
    window.addEventListener("mousedown", onPointerDown);
    window.addEventListener("keydown", onKeyDown);
    return () => {
      window.removeEventListener("mousedown", onPointerDown);
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [menu, close]);

  useEffect(() => {
    if (dialog?.kind !== "switch") return;
    void getCapabilities().then((caps) => setTerminalAvailable(caps.terminal.available)).catch(() => setTerminalAvailable(false));
  }, [dialog?.kind]);

  useEffect(() => {
    if (!dialog) return;
    setDialogError("");
    setName(dialog.agent.name);
    setGroup(dialog.agent.group ?? "");
    setRuntime({ interface: dialog.agent.interface, backend: dialog.agent.backend, model: dialog.agent.model, effort: dialog.agent.effort ?? "" });
  }, [dialog]);

  const groupLabels = useMemo(() => projectGroupLabels(agents, dialog?.agent.project ?? ""), [agents, dialog?.agent.project]);
  const selectedBackend = backends?.backends[runtime.backend];
  const selectedModel = selectedBackend?.models[runtime.model];
  const modelEntries = Object.entries(selectedBackend?.models ?? {});
  // Terminal needs the host and the server's adapter launch support (FS-09.R63).
  // Missing support withholds a Terminal switch for retry rather than silently
  // retargeting it to chat.
  const terminalSupport = launchSupportFor(backends?.backend_support, selectedBackend?.type, "terminal");
  const targetAntigravity = selectedBackend?.type === "antigravity-acp";
  // Each verdict names the exact item, model and driver the request uses; a
  // terminal source also needs its Resume restore plan (FS-09.R97).
  const sourceIsTerminal = dialog?.agent.interface === "terminal";
  const sourceDriver = sourceIsTerminal ? dialog.agent.driver || dialog.agent.terminal_driver : undefined;
  const terminalTarget = terminalTargetEligibility(backends, runtime.backend, runtime.model,
    sourceIsTerminal ? "resume" : "chat_to_terminal", terminalAvailable, sourceDriver);
  const switchDirectionReason = sourceIsTerminal && runtime.interface === "chat"
    ? antigravityTerminalReason(backends, dialog.agent.backend, "terminal_to_chat", dialog.agent.model, sourceDriver)
    : undefined;
  const sourceRestoreReason = sourceIsTerminal
    ? antigravityTerminalReason(backends, dialog.agent.backend, "resume", dialog.agent.model, sourceDriver)
    : undefined;
  const sourceTerminalReason = switchDirectionReason || sourceRestoreReason;
  const resumeReason = agent?.interface === "terminal" ? antigravityTerminalReason(backends, agent.backend, "resume", agent.model, agent.terminal_driver) : undefined;
  const terminalSupportMissing = !!selectedBackend && !targetAntigravity && !terminalSupport;
  const targetMissing = !selectedBackend || !selectedModel;
  const sourceMissing = sourceIsTerminal && !backends?.backends[dialog.agent.backend];
  const linked = dialog ? linkedChildren(agents, dialog.agent.agent_id, true) : [];
  const terminalLinks = dialog?.agent.side_chat?.active ? [dialog.agent] : linked;
  const terminalOK = !targetMissing && terminalTarget.state === "available" && terminalLinks.length === 0;
  const interfaceReason = (terminalLinks.length > 0 ? `Promote these Side Chats before switching to Terminal: ${terminalLinks.map((child) => child.name).join(", ")}.` : undefined) || sourceTerminalReason ||
    (terminalTarget.state !== "available" && (!terminalSupportMissing || !terminalAvailable)
      ? terminalTarget.reason
      : selectedBackend && !selectedModel && runtime.model ? "The selected model is missing from the catalog." : undefined);
  const terminalBlocked = runtime.interface === "terminal" && !terminalOK;
  const switchBlocked = targetMissing || terminalBlocked || !!sourceTerminalReason;

  useEffect(() => {
    if (runtime.interface === "terminal" && !targetMissing && terminalTarget.state === "unavailable" && !targetAntigravity && !sourceTerminalReason) {
      setRuntime((current) => ({ ...current, interface: "chat" }));
    }
  }, [runtime.interface, targetMissing, terminalTarget.state, targetAntigravity, sourceTerminalReason]);

  const openDialog = (kind: DialogKind) => {
    if (!agent) return;
    setDialog({ kind, agent, opener: menu?.opener });
    close();
  };
  const closeDialog = () => {
    setDialog(null);
    setDialogError("");
  };
  const reportError = (title: string, err: unknown) => {
    const message = sideChatConflict(err, agents);
    setDialogError(message);
    pushError(title, message);
  };

  const submitRename = () => {
    if (!dialog || !name.trim()) {
      setDialogError("Name is required.");
      return;
    }
    renameAgent(dialog.agent.agent_id, name.trim()).then(closeDialog).catch((err) => reportError("Rename failed", err));
  };
  const submitMoveGroup = () => {
    if (!dialog) return;
    if (groupNameError(group)) return;
    updateAgentIdentity(dialog.agent.agent_id, { group: group.trim() }).then(closeDialog).catch((err) => reportError("Move to group failed", err));
  };
  const submitSwitch = () => {
    if (!dialog || switching || switchBlocked) return;
    if (runtime.interface === dialog.agent.interface && runtime.backend === dialog.agent.backend && runtime.model === dialog.agent.model && runtime.effort === (dialog.agent.effort ?? "")) {
		setDialogError("Choose an interface, backend, model, or effort that differs from the current runtime.");
      return;
    }
    setDialogError("");
    setSwitching(true);
    switchRuntime(dialog.agent.agent_id, runtime)
      .then(closeDialog)
      .catch((err) => reportError("Switch runtime failed", err))
      .finally(() => setSwitching(false));
  };

  const menuView = menu && agent ? createPortal(
    <div className="context-menu" data-ui="context-menu" ref={placement.ref} style={placement.style} role="menu">
      <button type="button" data-slot="item" onClick={() => { navigate(`/agent/${agent.agent_id}`); close(); }}>
        Open chat
      </button>
      <button type="button" data-slot="item" onClick={() => openDialog("rename")}>Rename</button>
      <button type="button" data-slot="item" disabled={!agent.running && !agent.terminal_recovery} title={agent.running ? undefined : agent.terminal_recovery?.reason ?? "Agent is not running"} onClick={() => openDialog("stop")}>Stop</button>
      {!agent.running && (
        <button type="button" data-slot="item" disabled={!!resumeReason} title={resumeReason} onClick={() => {
          if (resumeReason) return;
          resumeAgent(agent.agent_id).catch((err) => pushError("Resume failed", err instanceof Error ? err.message : String(err)));
          close();
        }}>
          Resume
        </button>
      )}
      <hr />
      <button type="button" data-slot="item" disabled={!agent.running} title={agent.running ? "Switch interface/backend/model" : "Agent must be running"} onClick={() => openDialog("switch")}>
        Switch runtime
      </button>
      {/* Clone forks this conversation into a new agent; there is no weaker
          settings-only fallback when it is unavailable (FS-01.R36). */}
      <button
        type="button"
        data-slot="item"
        disabled={!agent.clone?.available}
        title={agent.clone?.available ? "Start a new agent that continues this conversation from its last completed turn" : agent.clone?.reason || "Clone is not available for this agent"}
        onClick={() => {
          cloneAgent(agent.agent_id)
            .then(expectCreatedAgent)
            .then((result) => navigate(`/agent/${result.agent.agent_id}`))
            .catch((err) => pushError("Clone failed", err instanceof Error ? err.message : String(err)));
          close();
        }}
      >
        Clone
      </button>
      <button type="button" data-slot="item" disabled={agent.side_chat?.active} title={agent.side_chat?.active ? "Linked Side Chats follow their parent's group" : undefined} onClick={() => openDialog("group")}>Move to group</button>
      <button type="button" data-slot="item" onClick={() => openDialog("archive")}>Archive</button>
      {agent.interface === "terminal" && (
        <button type="button" data-slot="item" onClick={() => { navigate(`/agent/${agent.agent_id}?tab=terminal`); close(); }}>
          Reveal terminal
        </button>
      )}
    </div>,
    document.body,
  ) : null;

  return (
    <>
      {menuView}
      {dialog?.kind === "stop" && (
        <ConfirmDialog
          open
          title={`Stop ${dialog.agent.name}?`}
          confirmLabel="Stop agent"
          destructive
          onCancel={closeDialog}
          onConfirm={() => stopAgent(dialog.agent.agent_id).then(closeDialog).catch((err) => reportError("Stop failed", err))}
        >
          {dialog.agent.terminal_recovery && !dialog.agent.running
            ? <p>{dialog.agent.terminal_recovery.reason} Stop retries the cleanup without starting the agent.</p>
            : <p>This stops the running agent. Its session remains available to resume later.</p>}
          {dialogError && <p className="form-error">{dialogError}</p>}
        </ConfirmDialog>
      )}
      {dialog?.kind === "archive" && <ConfirmDialog open title={`Archive ${dialog.agent.name}?`} confirmLabel="Archive agent" destructive pending={switching} confirmDisabled={linked.some((child) => !child.archived)}
        onCancel={closeDialog} onConfirm={() => {
          setSwitching(true);
          void archiveAgent(dialog.agent.agent_id).then(closeDialog).catch((error) => reportError("Archive failed", error)).finally(() => setSwitching(false));
        }}>
        {linked.some((child) => !child.archived)
          ? <ArchiveLinkedChats children={linked.filter((child) => !child.archived)} onOpen={(id) => { closeDialog(); navigate(`/agent/${encodeURIComponent(id)}`); }} />
          : <p>The conversation will be available in Archive.</p>}
        {dialogError && <p className="form-error" role="alert">{dialogError}</p>}
      </ConfirmDialog>}
      {dialog && dialog.kind !== "stop" && dialog.kind !== "archive" && (
        <Dialog.Root open onOpenChange={(open) => { if (!open) closeDialog(); }}>
          <Dialog.Portal>
            <Dialog.Overlay className="dialog-overlay" data-ui="dialog" data-slot="overlay" />
            <Dialog.Content className="dialog-content" data-ui="dialog" data-slot="content" data-variant="default"
              onCloseAutoFocus={(event) => {
                if (!dialog.opener?.isConnected) return;
                event.preventDefault();
                dialog.opener.focus({ preventScroll: true });
              }}>
              <Dialog.Title data-slot="title">
                {dialog.kind === "rename" ? "Rename agent" : dialog.kind === "switch" ? "Switch runtime" : "Move to group"}
              </Dialog.Title>
              {dialog.kind === "rename" && (
                <form className="config-form" onSubmit={(event) => { event.preventDefault(); submitRename(); }}>
                  <div className="form-field"><label htmlFor="agent-name">Name</label><input id="agent-name" value={name} onChange={(event) => setName(event.target.value)} /></div>
                  {dialogError && <p className="form-error">{dialogError}</p>}
                  <div className="form-actions" data-slot="actions"><button type="button" onClick={closeDialog}>Cancel</button><button type="submit" className="ad-button-primary">Rename</button></div>
                </form>
              )}
              {dialog.kind === "group" && (
                <form className="config-form" onSubmit={(event) => { event.preventDefault(); submitMoveGroup(); }}>
                  <div className="form-field"><label htmlFor="agent-group">Group</label><GroupPicker id="agent-group" value={group} groups={groupLabels} onChange={setGroup} /><span className="form-hint">Leave blank to remove this agent from its group.</span></div>
                  {dialogError && <p className="form-error">{dialogError}</p>}
                  <div className="form-actions" data-slot="actions"><button type="button" onClick={closeDialog}>Cancel</button><button type="submit" className="ad-button-primary" disabled={!!groupNameError(group)}>Move</button></div>
                </form>
              )}
              {dialog.kind === "switch" && (
                <form className="config-form" onSubmit={(event) => { event.preventDefault(); submitSwitch(); }}>
                  <div className="form-field"><label htmlFor="runtime-interface">Interface</label><select id="runtime-interface" aria-describedby={interfaceReason || terminalSupportMissing ? "runtime-interface-reason" : undefined} value={runtime.interface} onChange={(event) => setRuntime((current) => ({ ...current, interface: event.target.value }))}><option value="chat">Chat</option><option value="terminal" disabled={!terminalOK}>Terminal</option></select>
                    {interfaceReason && <p id="runtime-interface-reason" className="form-hint" role="status">{interfaceReason}</p>}
                  </div>
                  <div className="form-field"><label htmlFor="runtime-backend">Backend</label><select id="runtime-backend" value={runtime.backend} onChange={(event) => setRuntime((current) => ({ ...current, ...resetRuntimeForBackend(backends, event.target.value) }))}>
                    {!selectedBackend && runtime.backend && <option value={runtime.backend} disabled>{runtime.backend}</option>}
                    {displayLabels(Object.entries(backends?.backends ?? {}).map(([id, backend]) => [id, backend.name])).map(([id, name]) => <option key={id} value={id}>{name}</option>)}
                  </select></div>
                  <div className="form-field"><label htmlFor="runtime-model">Model</label><select id="runtime-model" value={runtime.model} onChange={(event) => setRuntime((current) => ({ ...current, ...resetRuntimeForModel(backends, current.backend, event.target.value) }))}>
                    {!selectedModel && runtime.model && <option value={runtime.model} disabled>{runtime.model}</option>}
                    {displayLabels(modelEntries.map(([id, model]) => [id, model.name])).map(([id, name]) => <option key={id} value={id}>{name}</option>)}
                  </select></div>
                  {(selectedBackend?.models[runtime.model]?.efforts ?? []).length > 0 && <div className="form-field"><label htmlFor="runtime-effort">Effort</label><select id="runtime-effort" value={runtime.effort} onChange={(event) => setRuntime((current) => ({ ...current, effort: event.target.value }))}>{(selectedBackend?.models[runtime.model]?.efforts ?? []).map((level) => <option key={level} value={level}>{level}</option>)}</select></div>}
                  {(terminalSupportMissing || targetMissing || sourceMissing) && (
                    <div className="form-warning" role="status">
                      {terminalSupportMissing && <p id={interfaceReason ? undefined : "runtime-interface-reason"}>Launch options could not be loaded, so Terminal is not offered.{terminalBlocked && " Retry to verify the Terminal switch."}</p>}
                      <button type="button" className="ad-button-secondary" onClick={() => void refetchBackends()} disabled={backendsFetching}>{backendsFetching ? "Retrying…" : "Retry"}</button>
                    </div>
                  )}
                  {switching && <p className="form-hint" role="status">Stopping the current runtime and starting the new one…</p>}
                  {dialogError && <p className="form-error" role="alert">{dialogError}</p>}
                  <div className="form-actions" data-slot="actions"><button type="button" onClick={closeDialog}>Cancel</button><button type="submit" className="ad-button-primary" disabled={switching || switchBlocked}>{switching ? "Switching…" : "Switch runtime"}</button></div>
                </form>
              )}
            </Dialog.Content>
          </Dialog.Portal>
        </Dialog.Root>
      )}
    </>
  );
}
