import { describe, expect, it } from "vitest";
import type { AgentState } from "../api/types";
import { cardFilterCounts, cardStatus, cardStatusTime, cardWork } from "./cardStatus";

const NOW = Date.parse("2026-06-01T12:00:00");
const agent = (overrides: Partial<AgentState>) => ({
  agent_id: "a", name: "A", interface: "chat", running: true, state: "idle", detail: "", ...overrides,
} as AgentState);
const ago = (minutes: number) => NOW - minutes * 60_000;
const quota = (overrides: object) => ({
  episode_id: "e", revision: 1, observed_at: "2026-06-01T10:00:00Z", reset_at: null,
  due_at: new Date(ago(-120)).toISOString(), continuation_state: "scheduled", ...overrides,
}) as AgentState["quota"];
const line = (overrides: Partial<AgentState>) => {
  const status = cardStatus(agent(overrides));
  return [status.label, cardStatusTime(status, NOW)].filter(Boolean).join(" | ");
};

describe("cardStatus (FS-02.R91)", () => {
  it("names each status and its time", () => {
    expect(line({ state: "waiting_input", detail: "Permission: ls", state_since: ago(3) })).toBe("Needs permission | 3 min");
    expect(line({ state: "waiting_input", detail: "Question: Ship?", state_since: ago(0.5) })).toBe("Asked you a question | <1 min");
    expect(line({ state: "waiting_input", detail: "Pick a theme" })).toBe("Waiting");
    expect(line({ state: "busy", busy_since: new Date(ago(75)).toISOString(), state_since: ago(1) })).toBe("Busy | 1 hr");
    expect(line({ new_reply_at: ago(2), state_since: ago(2) })).toBe("New reply | 2 min");
    expect(line({ state_since: ago(60 * 50) })).toBe("Idle | 2 days");
    expect(line({})).toBe("Idle");
    expect(line({ state: "error", detail: "x", state_since: ago(20) })).toBe("Error | 20 min ago");
    expect(line({ running: false, state: "done", state_since: ago(1500) })).toBe("Stopped | 1 day ago");
    expect(line({ task: { name: "t", state: "waiting", waiting_on: 1 }, state_since: ago(8) })).toBe("Waiting for 1 agent | 8 min");
  });

  it("gives a quota wait its resume or check time, never a past one", () => {
    expect(line({ state: "error", quota: quota({}) })).toMatch(/^Waiting for quota \| until 2:00\sPM$/);
    expect(line({ state: "error", quota: quota({ next_action: "check" }) })).toMatch(/next check 2:00\sPM$/);
    expect(line({ state: "error", quota: quota({ due_at: new Date(ago(1)).toISOString() }) })).toBe("Waiting for quota");
    expect(cardStatus(agent({ state: "error", quota: quota({ continuation_state: "needs_attention" }) })).kind).toBe("error");
  });

  it("puts what needs a person first and never reads a stopped agent's old state as live", () => {
    const waiting = { task: { name: "t", state: "waiting", waiting_on: 2 }, new_reply_at: ago(1) };
    expect(cardStatus(agent({ ...waiting, state: "waiting_input", quota: quota({}) })).kind).toBe("needs");
    expect(cardStatus(agent({ ...waiting, state: "busy", quota: quota({}) })).kind).toBe("busy");
    expect(cardStatus(agent({ ...waiting, running: false, state: "done" })).kind).toBe("agents");
    expect(cardStatus(agent({ running: false, state: "busy", new_reply_at: ago(1) })).kind).toBe("stopped");
    expect(cardStatus(agent({ running: false, state: "waiting_input" })).kind).toBe("stopped");
  });

  it("separates the reason from its gate", () => {
    expect(cardStatus(agent({ state: "waiting_input", detail: "Permission: git push" })).reason).toEqual({ text: "git push", command: true });
    expect(cardStatus(agent({ state: "waiting_input", detail: "Question: A: or B?" })).reason).toEqual({ text: "A: or B?", command: false });
    expect(cardStatus(agent({ state: "waiting_input", detail: "Question" })).reason).toBeUndefined();
  });
});

it("prefers live work over the last message, and the message over finished work", () => {
  const pipeline = { run_id: "r", run_name: "Delivery", stage_id: "work", attempt_id: "p", attempt_no: 2 };
  const running = { name: "Open", state: "running" }, finished = { name: "Old", state: "finished" };
  expect(cardWork(agent({ pipeline, task: running, last_user_message: "Hi" }))).toMatchObject({ kind: "pipeline", text: "Delivery · work · attempt 2" });
  expect(cardWork(agent({ task: running, last_user_message: "Hi" }))).toEqual({ kind: "task", text: "Open" });
  expect(cardWork(agent({ task: finished, last_user_message: "Hi" }))).toEqual({ kind: "message", text: "Hi" });
  expect(cardWork(agent({ task: finished }))).toEqual({ kind: "task", text: "Old" });
  expect(cardWork(agent({}))).toBeUndefined();
});

it("counts by what agents need, omitting zeros (FS-02.R93)", () => {
  const counts = cardFilterCounts([
    agent({ state: "waiting_input" }), agent({ state: "waiting_input" }), agent({ state: "error" }), agent({ new_reply_at: 1 }),
    agent({ task: { name: "t", state: "waiting", waiting_on: 1 } }), agent({ state: "error", quota: quota({}) }), agent({}),
  ]);
  expect(counts.map(({ count, label }) => `${count} ${label}`)).toEqual(["2 need you", "1 failed", "1 new reply", "2 waiting"]);
});
