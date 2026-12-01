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
