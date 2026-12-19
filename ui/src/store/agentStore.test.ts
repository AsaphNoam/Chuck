import { describe, expect, it, beforeEach } from "vitest";
import { useAgentStore } from "./agentStore";

const agent = {
  agent_id: "a_1",
  name: "Atlas",
  role: "implementer",
  project: "chuck",
  backend: "claude",
  model: "sonnet",
  interface: "chat",
  created_at: "2026-06-28T00:00:00Z",
  running: true,
  state: "idle" as const,
  detail: "",
  context_pct: 0,
  updated_at: 1,
};

beforeEach(() => {
  useAgentStore.setState({ agents: {}, order: [], expected: {}, hydrating: false, hydrated: false });
});

describe("agentStore", () => {
  it("upserts agents and leaves the stored manual order alone", () => {
    useAgentStore.getState().applyStateUpdate(agent);
    useAgentStore.getState().applyStateUpdate({ ...agent, state: "busy" });
    expect(useAgentStore.getState().agents.a_1.state).toBe("busy");
    expect(useAgentStore.getState().order).toEqual([]);
  });

  it("removes stale agents after hydration completes", () => {
    useAgentStore.setState({ order: ["a_1", "a_2"] });
    useAgentStore.getState().applyStateUpdate(agent);
    useAgentStore.getState().applyStateUpdate({ ...agent, agent_id: "a_2" });
    useAgentStore.getState().hydrateComplete(["a_2"]);
    expect(Object.keys(useAgentStore.getState().agents)).toEqual(["a_2"]);
    expect(useAgentStore.getState().order).toEqual(["a_1", "a_2"]);
    expect(useAgentStore.getState().hydrated).toBe(true);
  });

  it("clears last_sent_at only when the timestamp still matches", () => {
    useAgentStore.getState().applyStateUpdate({ ...agent, last_sent_at: "t1" });
    useAgentStore.getState().clearLastSentAt("a_1", "old");
    expect(useAgentStore.getState().agents.a_1.last_sent_at).toBe("t1");
    useAgentStore.getState().clearLastSentAt("a_1", "t1");
    expect(useAgentStore.getState().agents.a_1.last_sent_at).toBeUndefined();
  });

  // FS-02.R86: a confirmed launch is expected until its own state or removal
  // settles it, or the server denies it. A hydration snapshot alone does not:
  // it may predate the launch.
  it("settles an expected agent by its state, its removal or the server's denial", () => {
    const store = () => useAgentStore.getState();
    store().expectAgent("a_1");
    store().expectAgent("a_gone");
    store().expectAgent("a_denied");
    expect(store().expected).toEqual({ a_1: true, a_gone: true, a_denied: true });

    store().applyStateUpdate(agent);
    store().removeAgent("a_gone");
    expect(store().expected).toEqual({ a_denied: true });

    store().expectAgent("a_1");
    store().hydrateBegin();
    store().hydrateComplete(["a_1"]);
    expect(store().expected).toEqual({ a_denied: true });

    store().dropExpected("a_denied");
    expect(store().expected).toEqual({});
  });
});
