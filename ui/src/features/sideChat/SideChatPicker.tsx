import { useEffect, useRef, useState, type ReactNode } from "react";
import { useInfiniteQuery } from "@tanstack/react-query";
import { expectCreatedAgent } from "../../api/client";
import type { AgentState } from "../../api/types";
import { agentStatus } from "../../lib/agentStatus";
import { readChildren, type Creation } from "./api";
import { StartSideChat } from "./StartSideChat";

export const sideChatPath = (id: string) => `/side-chat/${encodeURIComponent(id)}`;
export const sideChatDesktopPath = (id: string, child?: string) =>
  `/agent/${encodeURIComponent(id)}?sideChat=${encodeURIComponent(child ?? "")}`;

function selectionKey(parent: string) { return `chuck:side-chat-selected:${parent}`; }

export function rememberSideChat(parent: string, child: string) {
  try { localStorage.setItem(selectionKey(parent), child); } catch { /* Optional preference. */ }
}

export function SideChatPicker({ parent, agents, phone, initialChild, renderChild, openChild, disabled }: {
  parent: AgentState;
  agents: Record<string, AgentState>;
  phone?: boolean;
  initialChild?: string;
  renderChild?: (child: AgentState) => ReactNode;
  openChild: (id: string) => void;
  disabled?: boolean;
}) {
  const id = parent.agent_id;
  const [selected, setSelected] = useState(() => {
    if (initialChild) return initialChild;
    try { return localStorage.getItem(selectionKey(id)) ?? ""; } catch { return ""; }
  });
  const [starting, setStarting] = useState(false);
  const [created, setCreated] = useState<Creation>();
  const live = useRef(false);
  useEffect(() => {
    live.current = true;
    return () => { live.current = false; };
  }, []);
  const list = useInfiniteQuery({
    queryKey: ["side-chats", id],
    queryFn: ({ pageParam, signal }) => readChildren(id, pageParam, signal),
    initialPageParam: "",
    getNextPageParam: (page) => page.next_after || undefined,
    retry: false,
    refetchOnMount: "always",
    refetchInterval: disabled ? false : 5_000,
  });
  const links = list.data?.pages.flatMap((page) => page.children ?? []) ?? [];
  const available = links.filter((link) => link.active && !(agents[link.child_agent_id] ?? link.agent)?.archived);
  const liveSelection = agents[selected];
  const selectedLink = available.find((link) => link.child_agent_id === selected) ??
    (list.hasNextPage && liveSelection?.side_chat?.active && liveSelection.side_chat.parent_agent_id === id && !liveSelection.archived
      ? { ...liveSelection.side_chat, agent: liveSelection }
      : available[0]);
  const visible = selectedLink && !available.some((link) => link.child_agent_id === selectedLink.child_agent_id) ? [selectedLink, ...available] : available;
  const selectedId = selectedLink?.child_agent_id;
  const child = selectedId && agents[selectedId] ? { ...agents[selectedId], side_chat: agents[selectedId].side_chat ?? selectedLink } : undefined;
  const onCreated = (result: Creation) => {
    const childId = result.child_agent_id;
    if (!live.current) return;
    if (!phone) expectCreatedAgent({ agent: { agent_id: childId } });
    setCreated(result);
    setStarting(false);
    setSelected(childId);
    rememberSideChat(id, childId);
    void list.refetch();
    if (phone) openChild(childId);
  };
  return <div className="side-chat-picker">
    {list.isPending && <p role="status">Loading Side Chats…</p>}
    {list.isError && <p role="alert">Side Chats could not be refreshed. {list.error.message} <button type="button" className="ad-button-secondary" onClick={() => void list.refetch()}>Retry</button></p>}
    <div className="side-chat-actions">
      {visible.length > 0 && <label>Conversation <select value={selectedId} onChange={(event) => {
        setSelected(event.target.value);
        setStarting(false);
        rememberSideChat(id, event.target.value);
      }}>
        {visible.map((link) => {
          const agent = agents[link.child_agent_id] ?? link.agent;
          const live = agents[link.child_agent_id];
          const status = live ? agentStatus(live).label : link.status?.state;
          return <option key={link.child_agent_id} value={link.child_agent_id}>{agent?.name ?? link.child_agent_id}{status ? ` · ${status}` : ""}</option>;
        })}
      </select></label>}
      <button type="button" className="ad-button-secondary" onClick={() => setStarting((open) => !open)}>{starting ? "Back to conversations" : "New"}</button>
      {list.hasNextPage && <button type="button" className="ad-button-secondary" disabled={list.isFetchingNextPage} onClick={() => void list.fetchNextPage()}>More conversations</button>}
    </div>
    {starting ? <StartSideChat parent={parent} onCreated={onCreated} disabled={disabled} /> : <>
      {created && <p role="status">Created {created.link?.agent?.name || agents[created.child_agent_id]?.name || created.child_agent_id}.{created.input_pending && " First input is pending."}</p>}
      {selectedId && <button type="button" className="ad-button-secondary" onClick={() => { rememberSideChat(id, selectedId); openChild(selectedId); }}>{phone ? "Open conversation" : "Expand conversation"}</button>}
      {child && !phone && renderChild?.(child)}
      {list.isSuccess && !available.length && !created && <p>No active Side Chats.</p>}
    </>}
  </div>;
}
