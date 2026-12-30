import { create } from "zustand";
import type { AgentState } from "../api/types";

interface AgentStoreState {
  agents: Record<string, AgentState>;
  /** observed indexes each agent by when this client last applied an update for it.
   *  `updated_at` is a millisecond wall clock, so a burst of updates can share one
   *  value and leave a consumer sorting by it with no order at all; this is the
   *  order the client actually saw them in (TS-08.R49). It lives beside `agents`
   *  so every path that drops an agent drops its index with it (INV §1). */
  observed: Record<string, number>;
  observedSeq: number;
  /** order is the manual card order as `layout.json` stores it (FS-02.R78). An
   *  update or a hydration burst neither appends to it nor prunes it, so a load writes
   *  nothing back and an agent with no stored position takes the grid's deterministic
   *  fallback instead of its arrival order; only a removal drops an id. */
  order: string[];
  /** expected names agents a create response confirmed before their state event
   *  reached this client. A launch and its state event travel separately, so the
   *  chat route waits on these instead of calling a confirmed launch missing. The
   *  agent's own update or removal settles the wait. A hydration snapshot cannot:
   *  the server may have taken it before the launch, so the SSE client asks the
   *  server about any expected agent a hydration omits (FS-02.R86). */
  expected: Record<string, true>;
  hydrating: boolean;
  hydrated: boolean;
  expectAgent: (id: string) => void;
  /** dropExpected settles a wait the server reported has no agent behind it. */
  dropExpected: (id: string) => void;
  applyStateUpdate: (agent: AgentState) => void;
  /** setMessageRecency records a stream-projected conversation message time.
   *  It is view order input only, never layout (FS-02.R45). */
  setMessageRecency: (id: string, at: number, userMessage?: string) => void;
  hydrateBegin: () => void;
  hydrateComplete: (seenIds: string[]) => void;
  removeAgent: (id: string) => void;
  setOrder: (order: string[]) => void;
  clearLastSentAt: (id: string, sentAt: string) => void;
}

export const useAgentStore = create<AgentStoreState>((set) => ({
  agents: {},
  observed: {},
  observedSeq: 0,
  order: [],
  expected: {},
  hydrating: false,
  hydrated: false,
  expectAgent: (id) =>
    set((state) => (state.agents[id] || state.expected[id] ? state : { expected: { ...state.expected, [id]: true } })),
  dropExpected: (id) => set((state) => ({ expected: withoutKey(state.expected, id) })),
  applyStateUpdate: (agent) =>
    set((state) => {
      const observedSeq = state.observedSeq + 1;
      return {
        agents: { ...state.agents, [agent.agent_id]: withRecency(agent, state.agents[agent.agent_id]) },
        observed: { ...state.observed, [agent.agent_id]: observedSeq },
        observedSeq,
        expected: withoutKey(state.expected, agent.agent_id),
      };
    }),
  setMessageRecency: (id, at, userMessage) =>
    set((state) => {
      const agent = state.agents[id];
      if (!agent || !hasRecency(agent) || (agent.last_message_at === at && agent.last_user_message === userMessage)) return state;
      return { agents: { ...state.agents, [id]: { ...agent, last_message_at: at, last_user_message: userMessage } } };
    }),
  // A new stream generation starts with no message times: until its history reads
  // arrive, only messages received since hydration count (TS-08.R118), the same
  // state a tab joining the shared stream starts from.
  hydrateBegin: () =>
    set((state) => ({
      hydrating: true,
      agents: Object.fromEntries(Object.entries(state.agents).map(([id, agent]) =>
        [id, agent.last_message_at === undefined ? agent : { ...agent, last_message_at: undefined }])),
    })),
  hydrateComplete: (seenIds) =>
    set((state) => {
      const seen = new Set(seenIds);
      const agents = Object.fromEntries(Object.entries(state.agents).filter(([id]) => seen.has(id)));
      const observed = Object.fromEntries(Object.entries(state.observed).filter(([id]) => seen.has(id)));
      return {
        agents,
        observed,
        hydrating: false,
        hydrated: true,
      };
    }),
  removeAgent: (id) =>
    set((state) => {
      const { [id]: _removed, ...agents } = state.agents;
      const { [id]: _removedSeq, ...observed } = state.observed;
      return { agents, observed, expected: withoutKey(state.expected, id), order: state.order.filter((item) => item !== id) };
    }),
  setOrder: (order) => set({ order: order ?? [] }),
  clearLastSentAt: (id, sentAt) =>
    set((state) => {
      const agent = state.agents[id];
      if (!agent || agent.last_sent_at !== sentAt) return state;
      return { agents: { ...state.agents, [id]: { ...agent, last_sent_at: undefined } } };
    }),
}));

function hasRecency(agent: AgentState) {
  return !agent.archived && agent.interface === "chat";
}

// State updates do not carry message time; it arrives as its own projection, so
// an update keeps this generation's value until the server's next read replaces it.
function withRecency(agent: AgentState, previous: AgentState | undefined): AgentState {
  const at = hasRecency(agent) ? agent.last_message_at ?? previous?.last_message_at : undefined;
  const text = hasRecency(agent) ? agent.last_user_message ?? previous?.last_user_message : undefined;
  return at === agent.last_message_at && text === agent.last_user_message ? agent : { ...agent, last_message_at: at, last_user_message: text };
}

function withoutKey<T>(record: Record<string, T>, key: string): Record<string, T> {
  if (!(key in record)) return record;
  const { [key]: _removed, ...rest } = record;
  return rest;
}
