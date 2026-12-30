import type { AgentState } from "../api/types";

export const UNGROUPED_KEY = "_ungrouped";

/** Stored card positions come first. New agents use a stable creation-time order. */
export function orderedCardIDs(agents: Record<string, AgentState>, order: string[]): string[] {
  const placed = new Set(order);
  const unplaced = Object.values(agents)
    .filter((agent) => !placed.has(agent.agent_id))
    .sort((a, b) => (Date.parse(a.created_at) || 0) - (Date.parse(b.created_at) || 0) || a.agent_id.localeCompare(b.agent_id))
    .map((agent) => agent.agent_id);
  return [...order, ...unplaced].filter((id) => agents[id] && !agents[id].archived);
}

export function mostRecentMessageFirst(a: AgentState, b: AgentState) {
  return (b.last_message_at ?? 0) - (a.last_message_at ?? 0) || a.agent_id.localeCompare(b.agent_id);
}

/**
 * Label for agents with no group. A valid named group may itself be called
 * "Ungrouped"; qualify the no-group label then so the two scopes never share
 * a visible or accessible name (FS-02.R75).
 */
export function ungroupedLabel(namedGroups: Iterable<string>) {
  const taken = new Set([...namedGroups].filter((name) => name !== UNGROUPED_KEY).map((name) => name.trim().toLowerCase()));
  if (!taken.has("ungrouped")) return "Ungrouped";
  let label = "Ungrouped (no group)";
  for (let n = 2; taken.has(label.toLowerCase()); n++) label = `Ungrouped (no group ${n})`;
  return label;
}

/** Existing identity labels, projected consistently on desktop and phone. `order` is the
 *  project's saved group order (FS-02.R94); groups it lacks follow alphabetically and
 *  Ungrouped is always last. */
export function groupAgents(
  items: AgentState[],
  compare = (a: AgentState, b: AgentState) => Number(b.running) - Number(a.running),
  order: readonly string[] = [],
) {
  const map = new Map<string, AgentState[]>();
  for (const agent of items) {
    if (agent.archived) continue;
    const key = agent.group?.trim() || UNGROUPED_KEY;
    const members = map.get(key) ?? [];
    members.push(agent);
    map.set(key, members);
  }
  const noGroup = ungroupedLabel(map.keys());
  const places = new Map(order.map((key, index) => [key, index]));
  const place = (key: string) => key === UNGROUPED_KEY ? Infinity : places.get(key) ?? order.length;
  return [...map.entries()]
    .sort(([a], [b]) => place(a) === place(b) ? a.localeCompare(b) : place(a) - place(b))
    .map(([key, agents]) => ({
      key,
      label: key === UNGROUPED_KEY ? noGroup : key,
      agents: agents.sort(compare),
    }));
}
