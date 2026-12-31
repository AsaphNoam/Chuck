import { useState } from "react";
import { useInfiniteQuery } from "@tanstack/react-query";
import type { AgentState } from "../../api/types";
import { cardStatus, type CardStatusKind } from "../../lib/cardStatus";
import { readChildren, type SideChatLink } from "./api";

export interface SideChatItem {
  id: string;
  name: string;
  link: SideChatLink;
  /** The live record, absent until this client receives it. */
  agent?: AgentState;
  label?: string;
  kind?: CardStatusKind;
}

const selectionKey = (parent: string) => `chuck:side-chat-selected:${parent}`;

function remembered(parent: string) {
  try { return localStorage.getItem(selectionKey(parent)) ?? ""; } catch { return ""; }
}

/** One parent's open side chats and the last one viewed (FS-25.R2). */
export function useSideChats(parentId: string, agents: Record<string, AgentState>, { paused, initial }: { paused?: boolean; initial?: string } = {}) {
  const [selected, setSelected] = useState(() => initial || remembered(parentId));
  const list = useInfiniteQuery({
    queryKey: ["side-chats", parentId],
    queryFn: ({ pageParam, signal }) => readChildren(parentId, pageParam, signal),
    initialPageParam: "",
    getNextPageParam: (page) => page.next_after || undefined,
    retry: false,
    refetchOnMount: "always",
    refetchInterval: paused ? false : 5_000,
  });
  const item = (link: SideChatLink, name?: string, state?: string): SideChatItem => {
    const live = agents[link.child_agent_id];
    const status = live && cardStatus(live);
    return {
      id: link.child_agent_id, name: live?.name ?? name ?? link.child_agent_id, link,
      agent: live && { ...live, side_chat: live.side_chat ?? link },
      label: status?.label ?? state, kind: status?.kind,
    };
  };
  const chats = (list.data?.pages.flatMap((page) => page.children ?? []) ?? [])
    .filter((entry) => {
      const live = agents[entry.child_agent_id];
      return (live?.side_chat?.active ?? entry.active) && !(live ?? entry.agent)?.archived;
    })
    .map((entry) => item(entry, entry.agent?.name, entry.status?.state));
  // The last one viewed can sit on a page this client has not read yet, or be newer than the list.
  const chosen = agents[selected];
  if (chosen?.side_chat?.active && chosen.side_chat.parent_agent_id === parentId && !chosen.archived && !chats.some((chat) => chat.id === selected)) {
    chats.unshift(item(chosen.side_chat));
  }
  return {
    list,
    chats,
    selected: chats.find((chat) => chat.id === selected) ?? chats[0],
    select: (child: string) => {
      setSelected(child);
      try { localStorage.setItem(selectionKey(parentId), child); } catch { /* Optional preference. */ }
    },
  };
}
