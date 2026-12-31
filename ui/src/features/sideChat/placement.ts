import type { AgentState } from "../../api/types";

export const sideChatPath = (id: string) => `/side-chat/${encodeURIComponent(id)}`;
export const sideChatDesktopPath = (id: string, child?: string) =>
  `/agent/${encodeURIComponent(id)}?sideChat=${encodeURIComponent(child ?? "")}`;

export function eligibleSideChatParent(agent: AgentState) {
  return agent.interface === "chat" && !agent.archived && !agent.side_chat?.active;
}

export function linkedChildren(agents: Record<string, AgentState>, parentId: string, includeArchived = false) {
  return Object.values(agents).filter((child) =>
    child.side_chat?.active && child.side_chat.parent_agent_id === parentId && (includeArchived || !child.archived));
}

export function sideChatConflict(error: unknown, agents: Record<string, AgentState>) {
  const reason = error instanceof Error ? error.message : String(error);
  const ids = (error as { details?: { child_agent_ids?: unknown } })?.details?.child_agent_ids;
  return Array.isArray(ids) ? `${reason} ${ids.filter((id) => typeof id === "string").map((id) => agents[id]?.name || id).join(", ")}` : reason;
}

// Keep full group membership for counts and bulk actions. Only placement folds
// a child under its parent. If the parent is missing, keep the child reachable.
export function placeSideChats(agents: AgentState[]) {
  const parents = new Set(agents.map((agent) => agent.agent_id));
  const children = new Map<string, AgentState[]>();
  const roots = agents.filter((agent) => {
    const link = agent.side_chat;
    if (!link?.active || !parents.has(link.parent_agent_id)) return true;
    const siblings = children.get(link.parent_agent_id) ?? [];
    siblings.push(agent);
    children.set(link.parent_agent_id, siblings);
    return false;
  });
  return { roots, children };
}
