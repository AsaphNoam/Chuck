import { useEffect, useRef, useState, type ReactNode } from "react";
import type { AgentState } from "../api/types";
import { archiveAgent, cloneAgent, resumeAgent, stopAgent } from "../api/client";
import { ConfirmDialog } from "../components/ui";
import { AgentManagement } from "./AgentManagement";
import { PhoneSheet } from "./PhoneSheet";
import { StopAgentDialog } from "./StopAgentDialog";
import { linkedChildren, sideChatConflict } from "../features/sideChat/placement";
import { ArchiveLinkedChats } from "../features/sideChat/ArchiveLinkedChats";
import { useConnection } from "./connection";
import { navigate, navigationFromHere } from "./router";
import { hostNoun } from "../lib/host";

export function AgentPress({ onOpen, children }: { onOpen: () => void; children: ReactNode }) {
  const timer = useRef<ReturnType<typeof setTimeout>>();
  const start = useRef<{ x: number; y: number }>();
  const held = useRef(false);
  const cancel = () => { clearTimeout(timer.current); timer.current = undefined; };
  useEffect(() => {
    window.addEventListener("scroll", cancel, true);
    return () => { cancel(); window.removeEventListener("scroll", cancel, true); };
  }, []);
  return <li
    onTouchStart={(event) => {
      cancel(); held.current = false;
      if (event.touches.length !== 1) return;
      start.current = { x: event.touches[0].clientX, y: event.touches[0].clientY };
      const button = event.currentTarget.querySelector("button");
      timer.current = setTimeout(() => {
        held.current = true;
        button?.focus();
        onOpen();
      }, 500);
    }}
    onTouchMove={(event) => {
      const touch = event.touches[0];
      if (!touch || !start.current || Math.hypot(touch.clientX - start.current.x, touch.clientY - start.current.y) > 10) cancel();
    }}
    onTouchEnd={cancel}
    onTouchCancel={cancel}
    onClickCapture={(event) => { if (held.current) { event.preventDefault(); event.stopPropagation(); held.current = false; } }}
    onContextMenu={(event) => { event.preventDefault(); cancel(); held.current = true; event.currentTarget.querySelector("button")?.focus(); onOpen(); }}
    onKeyDown={(event) => { if (event.key === "ContextMenu" || (event.shiftKey && event.key === "F10")) { event.preventDefault(); onOpen(); } }}
  >{children}</li>;
}

export function AgentActions({ agentId, onClose }: { agentId: string; onClose: () => void }) {
  const agents = useConnection((state) => state.agents);
  const agent = agents[agentId];
  const children = linkedChildren(agents, agentId);
  const offline = useConnection((state) => state.link !== "connected");
  const [action, setAction] = useState<"rename" | "group" | "runtime" | null>(null);
  const [confirm, setConfirm] = useState<"stop" | "archive" | null>(null);
  const [name, setName] = useState(agent?.name ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => { if (!agent || agent.archived) onClose(); }, [agent, onClose]);
  if (!agent || agent.archived) return null;
  const act = async (fn: () => Promise<unknown>, after?: (result: unknown) => void) => {
    if (offline || busy) return;
    setBusy(true); setError(null);
    try { const result = await fn(); after?.(result); onClose(); }
    catch (err) { setError(sideChatConflict(err, agents)); }
    finally { setBusy(false); }
  };
  const disabled = offline || busy;
  return <PhoneSheet title={action === "rename" ? "Rename agent" : action === "group" ? "Move to group" : action === "runtime" ? "Switch runtime" : agent.name || "Agent actions"} onClose={onClose}>
    {offline && <p className="phone-meta">Reconnect to the {hostNoun()} to change this agent.</p>}
    {action ? <AgentManagement agent={agent as AgentState} offline={offline} busy={busy} act={(...args) => { void act(...args); }} rename={name} setRename={setName} error={error} action={action} /> : <div className="phone-form">
      <button type="button" onClick={() => { navigate(`/agent/${encodeURIComponent(agentId)}`); onClose(); }}>Open chat</button>
      <button type="button" disabled={disabled} onClick={() => setAction("rename")}>Rename</button>
      <button type="button" disabled={disabled} onClick={() => agent.running ? setConfirm("stop") : void act(() => resumeAgent(agentId))}>{agent.running ? "Stop" : "Resume"}</button>
      <button type="button" disabled={disabled || !agent.running || agent.interface !== "chat"} title={agent.running && agent.interface === "chat" ? undefined : "A running chat agent is required"} onClick={() => setAction("runtime")}>Switch runtime</button>
      <button type="button" disabled={disabled || !agent.clone?.available} title={agent.clone?.reason} onClick={() => { const go = navigationFromHere(); void act(() => cloneAgent(agentId), (result) => go(`/agent/${encodeURIComponent((result as { agent: { agent_id: string } }).agent.agent_id)}`)); }}>Clone</button>
      {agent.clone && !agent.clone.available && <p className="phone-meta">{agent.clone.reason}</p>}
      <button type="button" disabled={disabled || agent.side_chat?.active} onClick={() => setAction("group")}>Move to group</button>
      <button type="button" className="ad-button-danger" disabled={disabled} onClick={() => setConfirm("archive")}>Archive</button>
      {!confirm && error && <p className="phone-error" role="alert">{error}</p>}
    </div>}
    <StopAgentDialog
      open={confirm === "stop"}
      busy={busy}
      offline={offline}
      error={error}
      onCancel={() => setConfirm(null)}
      onStop={() => void act(() => stopAgent(agentId))}
      onArchive={() => void act(() => archiveAgent(agentId))}
      archiveBlocked={children}
      onOpenChild={(id) => { navigate(`/agent/${encodeURIComponent(id)}`); onClose(); }}
    />
    <ConfirmDialog open={confirm === "archive"} title="Archive this agent?" confirmLabel="Archive agent" destructive pending={busy} confirmDisabled={offline || children.length > 0} confirmDisabledReason={offline ? `Reconnect to the ${hostNoun()} to archive this agent.` : undefined} onCancel={() => setConfirm(null)} onConfirm={() => void act(() => archiveAgent(agentId))}>
      {children.length ? <ArchiveLinkedChats children={children} onOpen={(id) => { navigate(`/agent/${encodeURIComponent(id)}`); onClose(); }} /> : <p>Restore is available on the desktop.</p>}
      {error && <p className="phone-error" role="alert">{error}</p>}
    </ConfirmDialog>
  </PhoneSheet>;
}
