import { describe, expect, it } from "vitest";
import { agentStateSummary, countNoun } from "./agentStateCounts";

const agent = (running: boolean, state: string) => ({ running, state } as never);

// UR1207-COUNTS-1: group and project summaries read as words, never state keys.
describe("agentStateSummary", () => {
  it("labels states readably, attention first, and counts stopped agents as stopped", () => {
    expect(agentStateSummary([agent(true, "idle"), agent(true, "waiting_input"), agent(false, "done"), agent(false, "idle"), agent(true, "idle")]))
      .toBe("1 waiting · 2 idle · 2 stopped");
    expect(agentStateSummary([])).toBe("");
  });
});

describe("countNoun", () => {
  it("uses the singular only for one", () => {
    expect(countNoun(1, "agent")).toBe("1 agent");
    expect(countNoun(0, "agent")).toBe("0 agents");
    expect(countNoun(2, "item")).toBe("2 items");
  });
});
