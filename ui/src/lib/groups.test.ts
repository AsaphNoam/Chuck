import { describe, expect, it } from "vitest";
import type { AgentState } from "../api/types";
import { groupAgents, ungroupedLabel } from "./groups";

describe("ungroupedLabel (FS-02.R75)", () => {
  it("stays Ungrouped unless a named group would share the name", () => {
    expect(ungroupedLabel(["Core", "_ungrouped"])).toBe("Ungrouped");
    expect(ungroupedLabel([" ungrouped "])).toBe("Ungrouped (no group)");
    expect(ungroupedLabel(["Ungrouped", "Ungrouped (No group)"])).toBe("Ungrouped (no group 2)");
  });

  it("gives every projected section a distinct label", () => {
    const labels = groupAgents([
      { agent_id: "a", group: "Ungrouped" },
      { agent_id: "b", group: "Ungrouped (no group)" },
      { agent_id: "c" },
    ] as AgentState[]).map((group) => group.label);
    expect(labels).toEqual(["Ungrouped", "Ungrouped (no group)", "Ungrouped (no group 2)"]);
  });
});

// FS-02.R94: placed groups, then unplaced ones by name, then Ungrouped.
describe("groupAgents order", () => {
  const items = ["UI", "", "Docs", "Bugs", "API"].map((group, index) => ({ agent_id: `a${index}`, group })) as AgentState[];
  const keys = (order?: string[]) => groupAgents(items, undefined, order).map((group) => group.key);
  it("is alphabetical until a person orders it", () => {
    expect(keys()).toEqual(["API", "Bugs", "Docs", "UI", "_ungrouped"]);
    expect(keys(["UI", "Gone", "Bugs"])).toEqual(["UI", "Bugs", "API", "Docs", "_ungrouped"]);
    expect(keys(["_ungrouped", "UI"])).toEqual(["UI", "API", "Bugs", "Docs", "_ungrouped"]);
  });
});
