import type { AgentState, AgentStatus } from "../api/types";

export function statusLabel(state: AgentStatus): string {
  return state === "waiting_input" ? "Waiting" : state === "unknown" ? "-" : state;
}

// Preserve stopped failures as Error (FS-02.R79, FS-03.R89).
export function stoppedOnError(agent: Pick<AgentState, "running" | "state">): boolean {
  return !agent.running && agent.state === "error";
}

export function agentStatus(agent: Pick<AgentState, "running" | "state">) {
  const state = agent.running || stoppedOnError(agent) ? agent.state : "stopped";
  return { state, label: state === "stopped" ? "Stopped" : stoppedOnError(agent) ? "Error" : statusLabel(state) };
}
