import type { AgentState, AgentStatus } from "../api/types";

// The one projection of agents into state counts for summaries on the projects canvas, group
// headers and the phone (FS-02.R6, FS-20; UR1207-COUNTS-1). Labels are readable words, never
// state keys, and attention comes first.
const STATE_ORDER: { state: AgentStatus; label: string }[] = [
  { state: "waiting_input", label: "waiting" }, { state: "error", label: "error" }, { state: "busy", label: "busy" },
  { state: "idle", label: "idle" }, { state: "done", label: "done" }, { state: "unknown", label: "unknown" },
];

export type AgentStateCount = { state: AgentStatus | "stopped"; label: string; count: number };

/** Running agents by state, attention first; a stopped agent counts as stopped rather than
 *  under its last state, matching its grayed agent card. */
export function agentStateCounts(agents: readonly Pick<AgentState, "running" | "state">[]): AgentStateCount[] {
  const running = agents.filter((agent) => agent.running);
  const counts: AgentStateCount[] = STATE_ORDER
    .map(({ state, label }) => ({ state, label, count: running.filter((agent) => agent.state === state).length }))
    .filter(({ count }) => count > 0);
  const stopped = agents.length - running.length;
  if (stopped > 0) counts.push({ state: "stopped", label: "stopped", count: stopped });
  return counts;
}

/** `1 waiting · 2 idle · 3 stopped`, or "" for no agents. */
export function agentStateSummary(agents: readonly Pick<AgentState, "running" | "state">[]): string {
  return agentStateCounts(agents).map(({ count, label }) => `${count} ${label}`).join(" · ");
}

/** `1 agent`, `2 agents`. */
export function countNoun(count: number, singular: string, plural = `${singular}s`): string {
  return `${count} ${count === 1 ? singular : plural}`;
}
