import type { AgentState } from "../api/types";
import { stoppedOnError } from "./agentStatus";
import { decodeQuotaState } from "./quota";

// One reading of an agent for its card, the project header's counts and their
// filter (FS-02.R91–R93, TS-08.R201). Other summaries keep `agentStatus`.

export type CardStatusKind = "needs" | "busy" | "quota" | "agents" | "error" | "stopped" | "new_reply" | "idle";

export interface CardStatus {
  kind: CardStatusKind;
  /** The card's `data-state`, which picks its status color. */
  tone: "waiting_input" | "busy" | "waiting" | "error" | "stopped" | "new_reply" | "idle" | "done" | "unknown";
  label: string;
  /** When this status began, epoch milliseconds; absent when Chuck did not record it. */
  since?: number;
  /** For a quota wait: when it resumes or checks again. */
  until?: number;
  checking?: boolean;
  /** What the agent needs or why it failed; `command` text is shown as code. */
  reason?: { text: string; command: boolean };
}

const millis = (value?: string | null) => {
  const at = value ? Date.parse(value) : Number.NaN;
  return Number.isFinite(at) ? at : undefined;
};

/** A quota interruption that resolves without a person, or undefined. */
export function pendingQuota(agent: Pick<AgentState, "quota">) {
  const quota = decodeQuotaState(agent.quota);
  if (!quota) return undefined;
  const checking = quota.next_action === "check";
  const pending = quota.continuation_state === "scheduled" || quota.continuation_state === "waiting" ||
    (checking && quota.continuation_state === "starting");
  return pending ? { until: millis(quota.due_at), checking } : undefined;
}

export function cardStatus(agent: AgentState): CardStatus {
  const since = agent.state_since || undefined;
  if (agent.running && agent.state === "waiting_input") {
    const [, gate, text] = /^(Permission|Question)(?:: ([^]*))?$/.exec(agent.detail) ?? [undefined, undefined, agent.detail];
    return {
      kind: "needs", tone: "waiting_input", since,
      label: gate === "Permission" ? "Needs permission" : gate === "Question" ? "Asked you a question" : "Waiting",
      reason: text ? { text, command: gate === "Permission" } : undefined,
    };
  }
  if (agent.running && agent.state === "busy") return { kind: "busy", tone: "busy", label: "Busy", since: millis(agent.busy_since) ?? since };
  const quota = pendingQuota(agent);
  if (quota) return { kind: "quota", tone: "waiting", label: "Waiting for quota", ...quota };
  if (agent.state === "error" && (agent.running || stoppedOnError(agent))) {
    return { kind: "error", tone: "error", label: "Error", since, reason: agent.detail ? { text: agent.detail, command: false } : undefined };
  }
  const waitingOn = agent.task?.waiting_on ?? 0;
  if (waitingOn > 0) return { kind: "agents", tone: "waiting", label: `Waiting for ${waitingOn} ${waitingOn === 1 ? "agent" : "agents"}`, since };
  if (!agent.running) return { kind: "stopped", tone: "stopped", label: "Stopped", since };
  if (agent.new_reply_at) return { kind: "new_reply", tone: "new_reply", label: "New reply", since: agent.new_reply_at };
  if (agent.state === "done") return { kind: "idle", tone: "done", label: "Done", since };
  if (agent.state === "idle") return { kind: "idle", tone: "idle", label: "Idle", since };
  return { kind: "idle", tone: "unknown", label: "Unknown" };
}

const elapsed = (ms: number) => {
  const minutes = Math.floor(ms / 60_000);
  if (minutes < 1) return "<1 min";
  if (minutes < 60) return `${minutes} min`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} hr`;
  const days = Math.floor(hours / 24);
  return `${days} day${days === 1 ? "" : "s"}`;
};

const clock = (at: number, now: number) => new Intl.DateTimeFormat(undefined, {
  ...(new Date(at).toDateString() === new Date(now).toDateString() ? {} : { month: "short", day: "numeric" }),
  hour: "numeric", minute: "2-digit",
}).format(at);

/** The time beside the label: how long it has lasted, or when a quota wait ends. */
export function cardStatusTime(status: CardStatus, now: number): string {
  if (status.kind === "quota") {
    if (!status.until || status.until <= now) return "";
    return `${status.checking ? "next check" : "until"} ${clock(status.until, now)}`;
  }
  if (!status.since) return "";
  const time = elapsed(Math.max(0, now - status.since));
  return status.kind === "error" || status.kind === "stopped" ? `${time} ago` : time;
}

export type CardWork =
  | { kind: "pipeline"; text: string; runID: string }
  | { kind: "task" | "message"; text: string };

const openTask = new Set(["ready", "starting", "running", "waiting"]);

/** What the agent is working on, or was last asked to do (FS-02.R91). */
export function cardWork(agent: AgentState): CardWork | undefined {
  const { pipeline, task } = agent;
  if (pipeline) return { kind: "pipeline", runID: pipeline.run_id, text: `${pipeline.run_name} · ${pipeline.stage_id} · attempt ${pipeline.attempt_no}` };
  if (task && openTask.has(task.state)) return { kind: "task", text: task.name };
  if (agent.last_user_message) return { kind: "message", text: agent.last_user_message };
  return task ? { kind: "task", text: task.name } : undefined;
}

export type CardFilter = "needs" | "failed" | "new_reply" | "busy" | "waiting";

const FILTERS: { filter: CardFilter; kinds: CardStatusKind[]; one: string; many: string }[] = [
  { filter: "needs", kinds: ["needs"], one: "needs you", many: "need you" },
  { filter: "failed", kinds: ["error"], one: "failed", many: "failed" },
  { filter: "new_reply", kinds: ["new_reply"], one: "new reply", many: "new replies" },
  { filter: "busy", kinds: ["busy"], one: "busy", many: "busy" },
  { filter: "waiting", kinds: ["quota", "agents"], one: "waiting", many: "waiting" },
];

export function matchesCardFilter(agent: AgentState, filter: CardFilter): boolean {
  return FILTERS.some((entry) => entry.filter === filter && entry.kinds.includes(cardStatus(agent).kind));
}

/** The header's non-zero counts, most urgent first (FS-02.R93). */
export function cardFilterCounts(agents: readonly AgentState[]): { filter: CardFilter; count: number; label: string }[] {
  const kinds = agents.map((agent) => cardStatus(agent).kind);
  return FILTERS
    .map(({ filter, kinds: matching, one, many }) => {
      const count = kinds.filter((kind) => matching.includes(kind)).length;
      return { filter, count, label: count === 1 ? one : many };
    })
    .filter(({ count }) => count > 0);
}
