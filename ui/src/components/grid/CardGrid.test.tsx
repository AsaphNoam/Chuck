import React from "react";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, it, expect, beforeAll, afterAll, afterEach, vi } from "vitest";
import { render, screen, fireEvent, waitFor, cleanup, act, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes, useLocation, useParams } from "react-router-dom";
import { setupServer } from "msw/node";
import { http, HttpResponse } from "msw";
import { CardGrid, mergeScopedOrder } from "./CardGrid";
import scheduleFixture from "../../features/tasks/fixtures/scheduleLists.json";
import { useAgentStore } from "../../store/agentStore";
import { useUiStore } from "../../store/uiStore";
import type { AgentState } from "../../api/types";

// FS-02.A28 needs two things a real drag in jsdom cannot give: the id order handed to
// dnd-kit (which is what its indices and rect transforms are derived from) and a drop
// whose active/over pair we choose. Both providers are replaced by pass-throughs that
// record what CardGrid passes them; everything else in either package stays real.
const dnd = vi.hoisted(() => ({
  // One entry per SortableContext, in render order. The grid gives each
  // running/stopped block its own context (FS-02.R45/A28), and the items array is
  // exactly what rectSortingStrategy derives every card's preview transform from,
  // so the split itself is the thing worth pinning here.
  itemLists: [] as string[][],
  items: [] as string[],
  onDragEnd: undefined as ((event: { active: { id: string }; over: { id: string } | null }) => void) | undefined,
  onDragOver: undefined as ((event: { active: { id: string }; over: { id: string } | null }) => void) | undefined,
  onDragStart: undefined as (() => void) | undefined,
}));

vi.mock("@dnd-kit/core", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@dnd-kit/core")>()),
  DndContext: ({ children, onDragEnd, onDragOver, onDragStart }: { children: React.ReactNode; onDragEnd: typeof dnd.onDragEnd; onDragOver: typeof dnd.onDragOver; onDragStart: typeof dnd.onDragStart }) => {
    dnd.onDragEnd = onDragEnd;
    dnd.onDragOver = onDragOver;
    dnd.onDragStart = onDragStart;
    // DndContext renders before its children on every pass, so this is where the
    // per-pass record starts.
    dnd.itemLists = [];
    dnd.items = [];
    return <>{children}</>;
  },
}));

vi.mock("@dnd-kit/sortable", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@dnd-kit/sortable")>()),
  SortableContext: ({ children, items }: { children: React.ReactNode; items: string[] }) => {
    dnd.itemLists.push(items);
    dnd.items = dnd.itemLists.flat();
    return <>{children}</>;
  },
}));

vi.mock("./DashboardChatPane", () => ({
  DashboardChatPane: ({ agent }: { agent: AgentState }) => (
    <div data-agent-pane={agent.agent_id}><div className="composer"><textarea aria-label={`Composer ${agent.name}`} /></div></div>
  ),
}));

const server = setupServer(
  http.get("/api/layout", () => HttpResponse.json({ order: [], density: { perRow: 3, gap: 16 }, groups: {} })),
  http.get("/api/roles", () => HttpResponse.json({ implementer: { title: "Implementer", system_prompt: "" } })),
  http.get("/api/projects", () =>
    HttpResponse.json({ "my-app": { title: "My App", color: [1, 2, 3], cwd: "/tmp/my-app", add_dirs: [], context_prompt: "" } }),
  ),
  http.get("/api/backends", () =>
    HttpResponse.json({
      version: 2,
      backends: { claude: { name: "Claude", type: "claude-acp", default: true, default_model: "s", models: { s: { name: "S", model: "s" } } } },
    }),
  ),
  http.get("/api/config", () => HttpResponse.json({})),
  http.get("/api/capabilities", () =>
    HttpResponse.json({ terminal: { available: true, default_driver: "xterm", drivers: { xterm: true } } }),
  ),
);

beforeAll(() => server.listen({ onUnhandledRequest: "bypass" }));
afterEach(() => {
  cleanup();
  server.resetHandlers();
  dnd.items = [];
  dnd.onDragEnd = undefined;
  dnd.onDragOver = undefined;
  act(() => useAgentStore.setState({ agents: {}, order: [], expected: {}, hydrated: false, hydrating: false }));
  // The UI store outlives a mount; layoutRead() needs each case to start from the default.
  useUiStore.setState({ density: { perRow: 3, gap: 16 } });
});
afterAll(() => server.close());

function agent(id: string, overrides: Partial<AgentState> = {}): AgentState {
  return {
    agent_id: id, name: id, role: "implementer", project: "my-app", backend: "claude", model: "s",
    interface: "chat", created_at: "2026-07-10T00:00:00Z", running: true, state: "idle", detail: "",
    context_pct: 0, updated_at: 1, ...overrides,
  };
}

function AgentRouteProbe() {
  const { pathname } = useLocation();
  return <p data-testid="agent-route" data-path={pathname}>{useParams().id}</p>;
}

/** SEEDED_GAP marks seedGrid's layout response; the store default and other cases use 16 or 20. */
const SEEDED_GAP = 17;

/** renderedIDs reads the cards in the order the grid actually drew them. */
function renderedIDs() {
  return [...document.querySelectorAll('[data-ui="agent-card"] [data-slot="identity"]')].map((node) => node.textContent);
}

function renderWithQuery(ui: React.ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>{ui}</MemoryRouter>
    </QueryClientProvider>,
  );
}

// The card body toggles a chat pane (FS-02.R46); the name itself is a link to the
// agent page (FS-12.R65), so expansion clicks land on the card.
async function cardOf(id: string) {
  return (await screen.findByText(id)).closest('[data-ui="agent-card"]')!;
}

describe("CardGrid", () => {
  it("summarizes waiting agents in human language and stopped agents by lifecycle", async () => {
    useAgentStore.setState({
      agents: { waiting: agent("waiting", { state: "waiting_input" }), stopped: agent("stopped", { state: "waiting_input", running: false }) },
      order: ["waiting", "stopped"],
    });
    renderWithQuery(<CardGrid projectID="my-app" />);
    expect(await screen.findByText("1 waiting · 1 stopped")).toBeInTheDocument();
    expect(screen.queryByText(/waiting_input/)).not.toBeInTheDocument();
  });

  // FS-02.R82/A63: leaving before the debounce must retain the toggle, even
  // when reopening races a slow save. The server's retained layout is the oracle.
  it("persists collapse on immediate navigation before a slow save finishes", async () => {
    let layout = { order: ["a_1", "a_2"], density: { perRow: 3, gap: 16 }, groups: {}, projectGroups: {} };
    let reads = 0;
    let writes = 0;
    let release!: () => void;
    const gate = new Promise<void>((resolve) => { release = resolve; });
    server.use(
      http.get("/api/layout", () => { reads++; return HttpResponse.json(layout); }),
      http.put("/api/layout", async ({ request }) => {
        const next = await request.json() as typeof layout;
        writes++;
        await gate;
        layout = next;
        return HttpResponse.json(layout);
      }),
    );
    act(() => useAgentStore.setState({ agents: { a_1: agent("a_1"), a_2: agent("a_2", { group: "Core" }) }, order: ["a_1", "a_2"] }));
    const first = renderWithQuery(<CardGrid projectID="my-app" />);
    await screen.findByText("a_1");
    // A previous debounced save is still in flight when the final choice leaves.
    vi.useFakeTimers();
    try {
      fireEvent.click(within(screen.getByRole("region", { name: "Group Core" })).getByRole("button", { expanded: true }));
      act(() => { vi.advanceTimersByTime(400); });
    } finally {
      vi.useRealTimers();
    }
    await waitFor(() => expect(writes).toBe(1));
    vi.useFakeTimers();
    try {
      fireEvent.click(within(screen.getByRole("region", { name: "Group Ungrouped" })).getByRole("button", { expanded: true }));
      first.unmount();
    } finally {
      vi.useRealTimers();
    }
    const fetchCalls = vi.spyOn(globalThis, "fetch");
    renderWithQuery(<CardGrid projectID="my-app" />);
    try {
      // Both the next PUT and new GET must wait for the earlier PUT.
      await act(async () => { await Promise.resolve(); });
      expect(fetchCalls.mock.calls.filter(([url]) => url === "/api/layout")).toHaveLength(0);
      expect(writes).toBe(1);
      expect(reads).toBe(1);
    } finally {
      fetchCalls.mockRestore();
      release();
    }
    await waitFor(() => expect(reads).toBe(2));
    expect(writes).toBe(2);
    await waitFor(() => expect(screen.getByRole("region", { name: "Group Ungrouped" })).toHaveAttribute("data-state", "collapsed"));
    expect(screen.getByRole("region", { name: "Group Core" })).toHaveAttribute("data-state", "collapsed");
    expect(layout.projectGroups).toEqual({ "my-app": { Core: { collapsed: true }, _ungrouped: { collapsed: true } } });
  });

  // FS-02.A29/A37 — the render and interaction half only: click-to-expand, header
  // click to collapse, the one-track footprint, and a terminal card still
  // navigating. A29's geometry clauses (fixed pane height, internal transcript
  // scrolling, neighbours keeping their own height) are J5's, because jsdom
  // evaluates no grid track sizing, stretch, overflow, or scroll position (INV §13).
  it("toggles chat cards in one track and leaves terminal navigation intact", async () => {
    seedGrid(["a_chat", "a_terminal"], {
      a_chat: agent("a_chat"),
      a_terminal: agent("a_terminal", { interface: "terminal" }),
    });
    renderWithQuery(<CardGrid />);
    await layoutRead();

    fireEvent.click(await cardOf("a_chat"));
    const expandedCard = screen.getByLabelText("Composer a_chat").closest('[data-ui="agent-card"]');
    expect(expandedCard).toHaveAttribute("data-variant", "expanded");
    expect(expandedCard?.getAttribute("style") ?? "").not.toContain("grid-column");
    expect(screen.getByLabelText("Composer a_chat")).toBeInTheDocument();
    // FS-02.R47 withholds the drag grip, which is what makes an expanded card
    // undraggable. It stays in its block's sortable items: it still mounts a
    // sortable node and still occupies a taller grid cell, so dropping it
    // from the list made every neighbour's preview transform compute over a layout
    // that is not on screen (INV §1).
    expect(expandedCard!.querySelector(".drag-handle")).toBeNull();
    expect(dnd.items).toEqual(["a_chat", "a_terminal"]);

    fireEvent.click(expandedCard!.querySelector('[data-slot="header"]')!);
    expect(screen.queryByLabelText("Composer a_chat")).not.toBeInTheDocument();

    fireEvent.click(screen.getByText("a_terminal"));
    expect(screen.queryByLabelText("Composer a_terminal")).not.toBeInTheDocument();
  });

  // FS-02.A39 — the whole-grid action appears only when useful, closes panes
  // across group sections, and preserves retained ids outside this project.
  // FS-02.A63 — legacy shared choices seed every project; a toggle writes only that
  // project's override, leaving the shared choice, order and density untouched.
  it("collapses a same-named group in one project only, falling back to legacy choices", async () => {
    server.use(http.get("/api/layout", () => HttpResponse.json({
      order: ["a_mine", "a_theirs"], density: { perRow: 4, gap: 20 }, groups: { Core: { collapsed: true } },
    })));
    const saved: Record<string, unknown>[] = [];
    server.use(http.put("/api/layout", async ({ request }) => {
      const body = await request.json() as Record<string, unknown>;
      saved.push(body);
      return HttpResponse.json(body);
    }));
    act(() => useAgentStore.setState({
      agents: {
        a_mine: agent("a_mine", { group: "Core" }),
        a_loose: agent("a_loose"),
        a_theirs: agent("a_theirs", { group: "Core", project: "other" }),
      },
      order: ["a_mine", "a_theirs"], hydrated: true, hydrating: false,
    }));
    const view = renderWithQuery(<CardGrid projectID="my-app" />);
    const core = () => screen.getByRole("region", { name: "Group Core" });
    await waitFor(() => expect(core()).toHaveAttribute("data-state", "collapsed"));
    fireEvent.click(within(core()).getByRole("button", { expanded: false }));
    fireEvent.click(within(screen.getByRole("region", { name: "Group Ungrouped" })).getByRole("button", { expanded: true }));
    expect(core()).toHaveAttribute("data-state", "expanded");
    await waitFor(() => expect(saved.at(-1)).toEqual(expect.objectContaining({
      order: ["a_mine", "a_theirs"],
      density: { perRow: 4, gap: 20 },
      groups: { Core: { collapsed: true } },
      projectGroups: { "my-app": { Core: { collapsed: false }, _ungrouped: { collapsed: true } } },
    })));

    view.unmount();
    renderWithQuery(<CardGrid projectID="other" />);
    await waitFor(() => expect(core()).toHaveAttribute("data-state", "collapsed"));
  });

  it("collapses every pane on this grid while retaining out-of-project ids", async () => {
    server.use(http.get("/api/layout", () => HttpResponse.json({
      order: ["a_alpha", "a_beta", "a_elsewhere"], density: { perRow: 3, gap: 16 }, groups: {},
      expanded: ["a_alpha", "a_beta", "a_elsewhere"],
    })));
    const saved: string[][] = [];
    server.use(http.put("/api/layout", async ({ request }) => {
      const body = await request.json() as { expanded: string[] };
      saved.push(body.expanded);
      return HttpResponse.json(body);
    }));
    act(() => useAgentStore.setState({
      agents: {
        a_alpha: agent("a_alpha", { group: "alpha" }),
        a_beta: agent("a_beta", { group: "beta" }),
        a_elsewhere: agent("a_elsewhere", { project: "other" }),
      },
      order: ["a_alpha", "a_beta", "a_elsewhere"], hydrated: true, hydrating: false,
    }));
    renderWithQuery(<CardGrid projectID="my-app" />);

    expect(await screen.findAllByLabelText(/Composer a_/)).toHaveLength(2);
    // FS-02.A49 — Collapse all is an icon button named by its label and tooltip.
    expect(screen.getByRole("button", { name: "Collapse all" })).toHaveAttribute("title", "Collapse all");
    expect(screen.getByRole("button", { name: "Collapse all" }).querySelector("svg")).not.toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Collapse all" }));

    expect(screen.queryByLabelText(/Composer a_/)).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Collapse all" })).not.toBeInTheDocument();
    await waitFor(() => expect(saved.at(-1)).toEqual(["a_elsewhere"]));
  });

  // FS-02.A31 — the fifth expansion collapses exactly the least-recently-used
  // pane, with no confirmation, and each of R48's three recency events is
  // exercised as the thing that saves a pane. The retained composer text is
  // FS-03.R36's, covered by drafts.test.ts.
  it("evicts the least-recently-used fifth pane and persists recency order", async () => {
    const agents = Object.fromEntries([1, 2, 3, 4, 5].map((n) => [`a_${n}`, agent(`a_${n}`)]));
    seedGrid(Object.keys(agents), agents);
    const saved: string[][] = [];
    server.use(http.put("/api/layout", async ({ request }) => {
      const body = await request.json() as { expanded: string[] };
      saved.push(body.expanded);
      return HttpResponse.json(body);
    }));
    renderWithQuery(<CardGrid />);
    await layoutRead();

    for (const id of ["a_1", "a_2", "a_3", "a_4"]) fireEvent.click(await cardOf(id));
    fireEvent.pointerDown(screen.getByLabelText("Composer a_1"));
    fireEvent.click(await cardOf("a_5"));

    expect(screen.getByLabelText("Composer a_1")).toBeInTheDocument();
    expect(screen.queryByLabelText("Composer a_2")).not.toBeInTheDocument();
    expect(screen.getAllByLabelText(/Composer a_/)).toHaveLength(4);
    await waitFor(() => expect(saved.at(-1)).toEqual(["a_3", "a_4", "a_1", "a_5"]));
  });

  // FS-02.A32 — the load and payload half: a persisted set is restored, an
  // unknown or archived id expands nothing and leaves the next PUT, and another
  // project's id expands nothing yet is written back unchanged.
  it("restores persisted panes, prunes unknown ids, and retains another project's id", async () => {
    server.use(http.get("/api/layout", () => HttpResponse.json({
      order: ["a_here", "a_elsewhere"], density: { perRow: 1, gap: 16 }, groups: {},
      expanded: ["a_unknown", "a_elsewhere", "a_here"],
    })));
    const saved: string[][] = [];
    server.use(http.put("/api/layout", async ({ request }) => {
      const body = await request.json() as { expanded: string[] };
      saved.push(body.expanded);
      return HttpResponse.json(body);
    }));
    act(() => useAgentStore.setState({
      agents: { a_here: agent("a_here"), a_elsewhere: agent("a_elsewhere", { project: "other" }) },
      order: ["a_here", "a_elsewhere"], hydrated: true, hydrating: false,
    }));
    renderWithQuery(<CardGrid projectID="my-app" />);

    expect(await screen.findByLabelText("Composer a_here")).toBeInTheDocument();
    expect(screen.queryByLabelText("Composer a_elsewhere")).not.toBeInTheDocument();
    await waitFor(() => expect(saved.at(-1)).toEqual(["a_elsewhere", "a_here"]));
  });

  // FS-02.A33 — the keyboard half: forward, backward, wrap at both ends, and no
  // interception while the composer picker is open. The real-browser focus and
  // scroll-into-view behaviour is J5's.
  it("cycles composer focus in displayed order and wraps", async () => {
    seedGrid(["a_1", "a_2", "a_3"], { a_1: agent("a_1"), a_2: agent("a_2"), a_3: agent("a_3") });
    Element.prototype.scrollIntoView = vi.fn();
    renderWithQuery(<CardGrid />);
    await layoutRead();
    for (const id of ["a_1", "a_2", "a_3"]) fireEvent.click(await cardOf(id));
    const first = screen.getByLabelText("Composer a_1");
    const second = screen.getByLabelText("Composer a_2");
    const third = screen.getByLabelText("Composer a_3");
    first.focus();
    fireEvent.keyDown(first, { key: "ArrowDown", ctrlKey: true, altKey: true });
    expect(second).toHaveFocus();
    fireEvent.keyDown(second, { key: "ArrowUp", ctrlKey: true, altKey: true });
    expect(first).toHaveFocus();
    fireEvent.keyDown(first, { key: "ArrowUp", ctrlKey: true, altKey: true });
    expect(third).toHaveFocus();

    first.focus();
    const picker = document.createElement("ul");
    picker.className = "composer-picker";
    first.closest(".composer")!.appendChild(picker);
    fireEvent.keyDown(first, { key: "ArrowDown", ctrlKey: true, altKey: true });
    expect(first).toHaveFocus();
  });

  // FS-02.R50/A33: the cap of four panes (R48) is a whole-grid cap and the cycle
  // order is "the panes as displayed", so a pane in each of two task groups (R18)
  // must still cycle. Bound per section, both bindings saw one pane and did nothing.
  it("cycles composer focus across group sections", async () => {
    Element.prototype.scrollIntoView = vi.fn();
    seedGrid(["a_1", "a_2"], {
      a_1: agent("a_1", { group: "alpha" }),
      a_2: agent("a_2", { group: "beta" }),
    });
    renderWithQuery(<CardGrid />);
    await layoutRead();
    for (const id of ["a_1", "a_2"]) fireEvent.click(await cardOf(id));
    expect(document.querySelectorAll('[data-ui="agent-group"]')).toHaveLength(2);

    const first = screen.getByLabelText("Composer a_1");
    const second = screen.getByLabelText("Composer a_2");
    first.focus();
    fireEvent.keyDown(first, { key: "ArrowDown", ctrlKey: true, altKey: true });
    expect(second).toHaveFocus();
    fireEvent.keyDown(second, { key: "ArrowDown", ctrlKey: true, altKey: true });
    expect(first).toHaveFocus();
  });

  // FS-02.A30 — pane membership is not keyed to `running`: an agent that stops
  // with its pane open keeps it, and a removal tombstone takes the pane with the card.
  // FS-03.A23 covers the same boundary from the pane's side — the durable transcript and
  // composer survive the stop. R51 still opens nothing on every transition except the one
  // R61 names, so `done` is what proves it here; `waiting_input` is A43's below.
  it("keeps a stopped pane open, opens nothing on a done transition, and removes a pane with its card", async () => {
    seedHydratedGrid(["a_1", "a_2"], { a_1: agent("a_1"), a_2: agent("a_2") });
    renderWithQuery(<CardGrid />);
    await layoutRead();
    fireEvent.click(await cardOf("a_1"));
    expect(screen.getByLabelText("Composer a_1")).toBeInTheDocument();

    act(() => useAgentStore.getState().applyStateUpdate(agent("a_1", { running: false, state: "done" })));
    expect(screen.getByLabelText("Composer a_1")).toBeInTheDocument();

    act(() => useAgentStore.getState().applyStateUpdate(agent("a_2", { running: false, state: "done" })));
    expect(screen.queryByLabelText("Composer a_2")).not.toBeInTheDocument();

    act(() => useAgentStore.getState().removeAgent("a_1"));
    expect(screen.queryByLabelText("Composer a_1")).not.toBeInTheDocument();
    expect(screen.queryByText("a_1")).not.toBeInTheDocument();
  });

  // FS-02.A43 — the transition itself opens the pane, answering it leaves the pane open,
  // and a pane collapsed while its agent is still waiting stays collapsed until the agent
  // asks again. Nothing here delivers a `notification`: the grid reads the durable state,
  // which is why a muted `waiting_input` notification — dropped by sse.ts inside the
  // notification handler, which never touches agent state — does not suppress the opening.
  it("opens a pane on a new waiting-input transition and keeps a collapsed one collapsed", async () => {
    seedHydratedGrid(["a_1", "a_2"], {
      a_1: agent("a_1", { state: "busy" }), a_2: agent("a_2", { state: "busy" }),
    });
    renderWithQuery(<CardGrid projectID="my-app" />);
    await layoutRead();
    expect(screen.queryByLabelText(/Composer a_/)).not.toBeInTheDocument();

    act(() => useAgentStore.getState().applyStateUpdate(agent("a_1", { state: "waiting_input" })));
    expect(await screen.findByLabelText("Composer a_1")).toBeInTheDocument();
    expect(screen.queryByLabelText("Composer a_2")).not.toBeInTheDocument();

    // Answering the request closes nothing.
    act(() => useAgentStore.getState().applyStateUpdate(agent("a_1", { state: "busy" })));
    expect(screen.getByLabelText("Composer a_1")).toBeInTheDocument();

    act(() => useAgentStore.getState().applyStateUpdate(agent("a_1", { state: "waiting_input" })));
    const card = screen.getByLabelText("Composer a_1").closest('[data-ui="agent-card"]')!;
    fireEvent.click(card.querySelector('[data-slot="header"]')!);
    expect(screen.queryByLabelText("Composer a_1")).not.toBeInTheDocument();

    // A repeat of the state it is already in is not a new transition.
    act(() => useAgentStore.getState().applyStateUpdate(agent("a_1", { state: "waiting_input", detail: "still waiting" })));
    expect(screen.queryByLabelText("Composer a_1")).not.toBeInTheDocument();

    // The next one is.
    act(() => useAgentStore.getState().applyStateUpdate(agent("a_1", { state: "busy" })));
    act(() => useAgentStore.getState().applyStateUpdate(agent("a_1", { state: "waiting_input" })));
    expect(screen.getByLabelText("Composer a_1")).toBeInTheDocument();
  });

  // FS-02.A43 — only a newly observed transition opens a pane. An agent already waiting
  // when the grid mounts, a burst that arrives before hydration completes, and a
  // reconnect's replay all reseed the record and open nothing; otherwise every reload and
  // every dropped connection would reopen panes the person deliberately collapsed.
  it("opens nothing for an agent already waiting across a load, a hydration burst, and a reconnect", async () => {
    seedHydratedGrid(["a_1"], { a_1: agent("a_1", { state: "waiting_input" }) });
    const first = renderWithQuery(<CardGrid projectID="my-app" />);
    await screen.findByText("a_1");
    expect(screen.queryByLabelText("Composer a_1")).not.toBeInTheDocument();

    // A reload: the grid remounts with an empty record and the agent is still waiting.
    first.unmount();
    renderWithQuery(<CardGrid projectID="my-app" />);
    await screen.findByText("a_1");
    expect(screen.queryByLabelText("Composer a_1")).not.toBeInTheDocument();

    // A reconnect: hydrateBegin re-arms the burst, so the transition inside it reseeds.
    act(() => useAgentStore.getState().applyStateUpdate(agent("a_1", { state: "busy" })));
    act(() => useAgentStore.getState().hydrateBegin());
    act(() => useAgentStore.getState().applyStateUpdate(agent("a_1", { state: "waiting_input" })));
    act(() => useAgentStore.getState().hydrateComplete(["a_1"]));
    expect(screen.queryByLabelText("Composer a_1")).not.toBeInTheDocument();
  });

  // FS-02.A43 — the opened card must be one the grid is rendering. A pane nobody can see
  // would spend one of R48's four slots and evict a visible one, so a collapsed section
  // opens nothing and is not itself expanded.
  it("opens nothing for terminal, cross-project, and collapsed-section agents", async () => {
    seedHydratedGrid(["a_term", "a_elsewhere", "a_hidden"], {
      a_term: agent("a_term", { interface: "terminal", state: "busy" }),
      a_elsewhere: agent("a_elsewhere", { project: "other", state: "busy" }),
      a_hidden: agent("a_hidden", { group: "alpha", state: "busy" }),
    }, { alpha: { collapsed: true } });
    renderWithQuery(<CardGrid projectID="my-app" />);
    // The UI store survives between component mounts. Wait for the persisted layout
    // read to install this case's collapsed choice before delivering the transition.
    await waitFor(() => expect(screen.getByRole("region", { name: "Group alpha" })).toHaveAttribute("data-state", "collapsed"));

    act(() => {
      for (const id of ["a_term", "a_elsewhere", "a_hidden"]) {
        const before = useAgentStore.getState().agents[id];
        useAgentStore.getState().applyStateUpdate({ ...before, state: "waiting_input" });
      }
    });

    expect(screen.queryByLabelText(/Composer a_/)).not.toBeInTheDocument();
    expect(document.querySelector('[data-ui="agent-group"][data-state="collapsed"]')).not.toBeNull();
  });

  it("does not spend a pane on a waiting agent excluded by Busy", async () => {
    const agents = Object.fromEntries(["a1", "a2", "a3", "a4", "a5"].map((id) => [id, agent(id, { state: "busy" })]));
    seedHydratedGrid(Object.keys(agents), agents);
    renderWithQuery(<CardGrid projectID="my-app" />);
    await layoutRead();
    for (const id of ["a1", "a2", "a3", "a4"]) fireEvent.click(await cardOf(id));
    fireEvent.click(screen.getByRole("button", { name: /busy/ }));
    act(() => useAgentStore.getState().applyStateUpdate({ ...agents.a5, state: "waiting_input" }));
    for (const id of ["a1", "a2", "a3", "a4"]) expect(screen.getByLabelText(`Composer ${id}`)).toBeInTheDocument();
    expect(screen.queryByLabelText("Composer a5")).not.toBeInTheDocument();
  });

  it("does not persist a waiting transition received before a collapsed layout finishes loading", async () => {
    let release!: () => void;
    const layoutReady = new Promise<void>((resolve) => { release = resolve; });
    const saved: { expanded: string[] }[] = [];
    useUiStore.setState({ groupLayout: {}, projectGroupLayout: {} });
    seedHydratedGrid(["a_hidden", "a_visible"], {
      a_hidden: agent("a_hidden", { group: "alpha", state: "busy" }),
      a_visible: agent("a_visible", { state: "busy" }),
    });
    server.use(
      http.get("/api/layout", async () => {
        await layoutReady;
        return HttpResponse.json({ order: ["a_hidden", "a_visible"], density: { perRow: 3, gap: 16 }, groups: { alpha: { collapsed: true } }, expanded: [] });
      }),
      http.put("/api/layout", async ({ request }) => {
        saved.push(await request.json() as { expanded: string[] });
        return HttpResponse.json({});
      }),
    );
    renderWithQuery(<CardGrid projectID="my-app" />);
    await screen.findByText("a_hidden");

    // Before the layout response, alpha appears open and this can transiently open
    // the pane unless auto-opening waits for layout settlement.
    act(() => useAgentStore.getState().applyStateUpdate(agent("a_hidden", { group: "alpha", state: "waiting_input" })));
    expect(screen.queryByLabelText("Composer a_hidden")).not.toBeInTheDocument();
    release();
    await waitFor(() => expect(screen.getByRole("region", { name: "Group alpha" })).toHaveAttribute("data-state", "collapsed"));
    expect(screen.queryByLabelText("Composer a_hidden")).not.toBeInTheDocument();

    // A later valid expansion persists through the real layout consumer; the hidden
    // agent must not be retained in the saved expanded list.
    fireEvent.click(await cardOf("a_visible"));
    await waitFor(() => expect(saved.at(-1)?.expanded).toEqual(["a_visible"]));
    expect(saved.at(-1)?.expanded).not.toContain("a_hidden");
  });

  // FS-02.A43 — an automatic opening is an ordinary expansion in every respect: it takes
  // R48's cap and its least-recently-used eviction through the same path a click takes,
  // and a batch that arrives together leaves the four that transitioned last.
  it("evicts the least-recently-used pane for a waiting agent and keeps the last four of a batch", async () => {
    const agents = Object.fromEntries([1, 2, 3, 4, 5].map((n) =>
      [`a_${n}`, agent(`a_${n}`, { state: "busy", updated_at: n })]));
    seedHydratedGrid(Object.keys(agents), agents);
    const saved: string[][] = [];
    server.use(http.put("/api/layout", async ({ request }) => {
      const body = await request.json() as { expanded: string[] };
      saved.push(body.expanded);
      return HttpResponse.json(body);
    }));
    renderWithQuery(<CardGrid projectID="my-app" />);
    await layoutRead();
    for (const id of ["a_1", "a_2", "a_3", "a_4"]) fireEvent.click(await cardOf(id));

    act(() => useAgentStore.getState().applyStateUpdate(agent("a_5", { state: "waiting_input", updated_at: 5 })));

    expect(screen.queryByLabelText("Composer a_1")).not.toBeInTheDocument();
    expect(screen.getAllByLabelText(/Composer a_/)).toHaveLength(4);
    await waitFor(() => expect(saved.at(-1)).toEqual(["a_2", "a_3", "a_4", "a_5"]));

    fireEvent.click(screen.getByRole("button", { name: "Collapse all" }));
    act(() => {
      for (const n of [1, 2, 3, 4, 5]) {
        useAgentStore.getState().applyStateUpdate(agent(`a_${n}`, { state: "busy", updated_at: 10 + n }));
      }
    });
    act(() => {
      for (const n of [1, 2, 3, 4, 5]) {
        useAgentStore.getState().applyStateUpdate(agent(`a_${n}`, { state: "waiting_input", updated_at: 20 + n }));
      }
    });

    expect(screen.getAllByLabelText(/Composer a_/)).toHaveLength(4);
    expect(screen.queryByLabelText("Composer a_1")).not.toBeInTheDocument();
    await waitFor(() => expect(saved.at(-1)).toEqual(["a_2", "a_3", "a_4", "a_5"]));
  });

  // FS-02.A43 / TS-08.R49 — the same five-at-once batch when every update carries the
  // same `updated_at`. A millisecond wall clock is not an ordering: a burst shares one
  // value, so what decides which pane is evicted has to be the order this client
  // observed the transitions in. Here that order is the reverse of the order the agent
  // record enumerates, so the two cannot be confused for one another.
  it("keeps the last four observed when a batch of waiting transitions shares one timestamp", async () => {
    const agents = Object.fromEntries([1, 2, 3, 4, 5].map((n) =>
      [`a_${n}`, agent(`a_${n}`, { state: "busy", updated_at: 1 })]));
    seedHydratedGrid(Object.keys(agents), agents);
    const saved: string[][] = [];
    server.use(http.put("/api/layout", async ({ request }) => {
      const body = await request.json() as { expanded: string[] };
      saved.push(body.expanded);
      return HttpResponse.json(body);
    }));
    renderWithQuery(<CardGrid projectID="my-app" />);
    await layoutRead();

    act(() => {
      for (const n of [5, 4, 3, 2, 1]) {
        useAgentStore.getState().applyStateUpdate(agent(`a_${n}`, { state: "waiting_input", updated_at: 7 }));
      }
    });

    // a_5 transitioned first and is the one the cap drops; ordering by the tied
    // timestamp would have dropped a_1 instead, because a stable sort over a tie
    // falls back to the enumeration order a_1…a_5.
    expect(screen.getAllByLabelText(/Composer a_/)).toHaveLength(4);
    expect(screen.queryByLabelText("Composer a_5")).not.toBeInTheDocument();
    await waitFor(() => expect(saved.at(-1)).toEqual(["a_4", "a_3", "a_2", "a_1"]));
  });

  // FS-02.R44 / A26: the dashboard's only task-shaped element is how many tasks
  // in view need a person — parked work and work whose agent went away — and it
  // counts no ordinary armed, ready, starting, or running task.
  it("counts only the tasks in view that need attention", async () => {
    server.use(http.get("/api/tasks", () => HttpResponse.json({
      tasks: [
        { task_id: "tk_1", project: "my-app", display_name: "parked", instruction: "x", target_kind: "launch", state: "dependency_failed", created_by_kind: "person", revision: 1, created_at: "2026-08-24T10:00:00Z", arms: [], attachments: [] },
        { task_id: "tk_2", project: "my-app", display_name: "abandoned", instruction: "x", target_kind: "launch", state: "interrupted", created_by_kind: "person", revision: 1, created_at: "2026-08-24T10:00:00Z", arms: [], attachments: [] },
        { task_id: "tk_3", project: "my-app", display_name: "running", instruction: "x", target_kind: "launch", state: "running", created_by_kind: "person", revision: 1, created_at: "2026-08-24T10:00:00Z", arms: [], attachments: [] },
        { task_id: "tk_4", project: "my-app", display_name: "armed", instruction: "x", target_kind: "launch", state: "armed", created_by_kind: "person", revision: 1, created_at: "2026-08-24T10:00:00Z", arms: [], attachments: [] },
      ],
    })));
    act(() => useAgentStore.setState({ agents: { a_1: agent("a_1") }, order: ["a_1"] }));
    renderWithQuery(<CardGrid projectID="my-app" projectTitle="My App" />);

    const link = await screen.findByText("2 tasks need attention");
    expect(link).toHaveAttribute("href", "/tasks?project=my-app");
  });

  it("shows nothing when no task needs attention", async () => {
    let read = false;
    server.use(http.get("/api/tasks", () => { read = true; return HttpResponse.json({ tasks: [] }); }));
    act(() => useAgentStore.setState({ agents: { a_1: agent("a_1") }, order: ["a_1"] }));
    renderWithQuery(<CardGrid projectID="my-app" projectTitle="My App" />);
    await waitFor(() => expect(read).toBe(true));
    await screen.findByRole("button", { name: "New agent" });
    expect(screen.queryByText(/need attention/)).not.toBeInTheDocument();
  });

  it("does not claim zero attention when the task query fails", async () => {
    server.use(http.get("/api/tasks", () => HttpResponse.json({ error: "unavailable" }, { status: 500 })));
    act(() => useAgentStore.setState({ agents: { a_1: agent("a_1") }, order: ["a_1"] }));
    renderWithQuery(<CardGrid projectID="my-app" projectTitle="My App" />);
    expect(await screen.findByText("Task attention unavailable")).toHaveAttribute("href", "/tasks?project=my-app");
    expect(screen.queryByText("0 tasks need attention")).not.toBeInTheDocument();
  });

  it("does not claim zero attention when only the schedule query fails", async () => {
    server.use(
      http.get("/api/tasks", () => HttpResponse.json({ tasks: [] })),
      http.get("/api/schedules", () => HttpResponse.json({ error: "unavailable" }, { status: 500 })),
    );
    act(() => useAgentStore.setState({ agents: { a_1: agent("a_1") }, order: ["a_1"] }));
    renderWithQuery(<CardGrid projectID="my-app" projectTitle="My App" />);
    expect(await screen.findByText("Task attention unavailable")).toHaveAttribute("href", "/tasks?project=my-app");
    expect(screen.queryByText("0 tasks need attention")).not.toBeInTheDocument();
  });

  it("keeps cached attention and marks it stale when a refresh fails", async () => {
    const paused = scheduleFixture.schedules.find((item) => item.state === "paused")!;
    let fail = false;
    server.use(
      http.get("/api/tasks", () => HttpResponse.json({ tasks: [] })),
      http.get("/api/schedules", () => fail ? HttpResponse.json({ error: "unavailable" }, { status: 500 }) : HttpResponse.json({ schedules: [paused] })),
    );
    act(() => useAgentStore.setState({ agents: { a_1: agent("a_1") }, order: ["a_1"] }));
    const qc = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(<QueryClientProvider client={qc}><MemoryRouter><CardGrid projectID="my-app" projectTitle="My App" /></MemoryRouter></QueryClientProvider>);
    expect(await screen.findByText("1 task needs attention")).toBeInTheDocument();
    fail = true;
    await act(() => qc.invalidateQueries({ queryKey: ["schedules", "my-app"] }));
    expect(await screen.findByText("1 task needs attention (may be stale)")).toBeInTheDocument();
  });

	 it("keeps task attention visible when the project has no agents", async () => {
		server.use(http.get("/api/tasks", () => HttpResponse.json({ tasks: [
			{ task_id: "tk_1", project: "my-app", display_name: "parked", instruction: "x", target_kind: "launch", state: "dependency_failed", created_by_kind: "person", revision: 1, created_at: "2026-08-24T10:00:00Z", arms: [], attachments: [] },
		] })));
		renderWithQuery(<CardGrid projectID="my-app" projectTitle="My App" />);
		expect(await screen.findByText("1 task needs attention")).toHaveAttribute("href", "/tasks?project=my-app");
	 });

  // FS-02.A25: New Agent opened from a project dashboard is bound to that
  // route's project (via fixedProject), so a person cannot accidentally launch it
  // elsewhere.
  it("locks a scoped New Agent launch to the fixed project", async () => {
    let capturedBody: unknown;
    server.use(
      http.post("/api/sessions", async ({ request }) => {
        capturedBody = await request.json();
        return HttpResponse.json({ agent: { agent_id: "a_2", name: "Atlas" } }, { status: 201 });
      }),
    );

    renderWithQuery(<CardGrid projectID="my-app" fixedProject="my-app" projectTitle="My App" />);
    fireEvent.click(await screen.findByText("New Agent"));
    await screen.findByText("New agent");

    const dialog = within(screen.getByRole("dialog"));
    expect(dialog.queryByText("Project")).toBeNull();
    expect(dialog.queryByText("Advanced")).toBeNull();
    expect(dialog.queryByText("Terminal")).toBeNull();
    fireEvent.change(dialog.getByRole("textbox", { name: "Name" }), { target: { value: "Atlas" } });
    fireEvent.change(dialog.getByRole("combobox", { name: "Group" }), { target: { value: "Design" } });
    fireEvent.click(screen.getByText("Launch"));

    await waitFor(() => expect(capturedBody).toBeDefined());
    expect(capturedBody).toMatchObject({ project: "my-app", interface: "chat", name: "Atlas", group: "Design" });
  });

  // FS-02.R86/A67: a successful dashboard launch opens the new agent's chat; a
  // rejected launch keeps the person on the dashboard with the modal's error.
  it.each([
    { name: "opens the launched agent's chat", ok: true },
    { name: "stays on the dashboard when the launch is rejected", ok: false },
  ])("$name", async ({ ok }) => {
    server.use(
      http.post("/api/sessions", () => ok
        ? HttpResponse.json({ agent: { agent_id: "a 2", name: "Atlas" } }, { status: 201 })
        : HttpResponse.json({ error: { code: "launch_failed", message: "runtime refused" } }, { status: 502 })),
    );
    const qc = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter initialEntries={["/project/my-app"]}>
          <Routes>
            <Route path="/project/:project" element={<CardGrid projectID="my-app" fixedProject="my-app" projectTitle="My App" />} />
            <Route path="/agent/:id" element={<AgentRouteProbe />} />
          </Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    fireEvent.click(await screen.findByText("New Agent"));
    await screen.findByText("New agent");
    fireEvent.click(screen.getByText("Launch"));

    if (ok) {
      const route = await screen.findByTestId("agent-route");
      expect(route).toHaveTextContent("a 2");
      expect(route).toHaveAttribute("data-path", "/agent/a%202");
      // The chat it opens waits for this agent's state rather than calling it missing.
      expect(useAgentStore.getState().expected).toEqual({ "a 2": true });
    } else {
      expect(await screen.findByText("runtime refused")).toBeInTheDocument();
      expect(screen.getByText("New agent")).toBeInTheDocument();
      expect(screen.queryByTestId("agent-route")).toBeNull();
      expect(useAgentStore.getState().expected).toEqual({});
    }
  });

  // INV §10 / FS-02.R43: a scoped grid for a project that is NOT a current catalog
  // member (e.g. an unavailable project shown because it still has live agents)
  // passes projectID for filtering but no fixedProject, so New Agent must keep the
  // Project picker rather than hiding it and submitting a project the server
  // rejects with `unknown project`.
  it("keeps the Project picker when no fixedProject is supplied", async () => {
    act(() => useAgentStore.setState({ agents: { a_1: agent("a_1") }, order: ["a_1"] }));
    renderWithQuery(<CardGrid projectID="my-app" projectTitle="My App" />);
    // The populated grid header uses "New agent"; the empty state uses "New Agent".
    fireEvent.click(await screen.findByText("New agent"));

    // The modal opened with no fixedProject, so the Project picker is present.
    expect(await screen.findByText("Project")).toBeInTheDocument();
  });

  it("merges a scoped reorder back into the shared layout", () => {
    expect(mergeScopedOrder(
      ["a-one", "b-one", "a-two", "b-two"],
      ["a-one", "a-two"],
      ["a-two", "a-one"],
    )).toEqual(["a-two", "b-one", "a-one", "b-two"]);
  });

  // FS-02.A13: agent state keeps the durable project id, but Dashboard metadata
  // must use the project's human-readable title whenever configuration resolves it.
  it("uses the configured project title on agent cards", async () => {
    act(() => useAgentStore.setState({ agents: { a_1: agent("a_1") }, order: ["a_1"] }));
    renderWithQuery(<CardGrid />);

    expect(await screen.findByText("implementer · My App")).toBeInTheDocument();
    expect(screen.queryByText("implementer · my-app")).not.toBeInTheDocument();
  });

  // J3b regression: the New-Agent modal must not remount when the first agent
  // appears (0→1). If it lived inside the empty/populated branches it would
  // unmount mid-launch and its onSuccess→onClose would never fire, leaving the
  // overlay stuck. Guard by asserting the exact modal DOM node survives the flip.
  it("keeps the open New-Agent modal mounted across the 0→1 transition", async () => {
    act(() => useAgentStore.setState({ agents: {}, order: [] }));
    renderWithQuery(<CardGrid />);

    // Empty state renders once the layout query resolves.
    const openButton = await screen.findByText("New Agent");
    fireEvent.click(openButton);

    // The modal is open — capture its DOM node.
    const title = await screen.findByText("New agent");
    const modalNode = title.closest(".dialog-content");
    expect(modalNode).toBeTruthy();

    // First agent arrives: the grid replaces the empty state (0→1).
    act(() => useAgentStore.getState().applyStateUpdate(agent("a_1")));
    await waitFor(() => expect(screen.getByText("Agents")).toBeInTheDocument());

    // The SAME modal node is still connected (not remounted) and still open.
    expect(modalNode && document.body.contains(modalNode)).toBe(true);
    expect(modalNode?.textContent).toContain("New agent");
  });
  // ---- FS-02.R45 / A28, FS-12.R37 / A13: running agents lead each group section ----

  function seedGrid(
    manualOrder: string[],
    agents: Record<string, AgentState>,
    groups: Record<string, { collapsed: boolean }> = {},
  ) {
    server.use(http.get("/api/layout", () =>
      HttpResponse.json({ order: manualOrder, density: { perRow: 3, gap: SEEDED_GAP }, groups })));
    act(() => useAgentStore.setState({ agents, order: manualOrder }));
  }

  /** layoutRead waits until seedGrid's layout has been applied. Cards render before that
   *  read settles; a click before it is overwritten by the read's `expanded`, and a
   *  waiting transition before it only reseeds (FS-02.R61). Under full-suite load the
   *  read lands late enough to lose either, so interacting cases wait for its gap. */
  async function layoutRead() {
    await waitFor(() => expect(document.querySelector<HTMLElement>('[data-slot="grid"]')?.style.gap).toBe(`${SEEDED_GAP}px`));
  }

  /** seedHydratedGrid leaves the store the way a completed hydration burst leaves it.
   *  FS-02.R61's detection reseeds and opens nothing until the store has hydrated once
   *  (TS-08.R49), so every automatic-opening case has to start from a settled store. */
  function seedHydratedGrid(
    manualOrder: string[],
    agents: Record<string, AgentState>,
    groups: Record<string, { collapsed: boolean }> = {},
  ) {
    seedGrid(manualOrder, agents, groups);
    act(() => useAgentStore.setState({ hydrated: true, hydrating: false }));
  }

  function capturedLayoutOrders() {
    const orders: string[][] = [];
    server.use(http.put("/api/layout", async ({ request }) => {
      const body = (await request.json()) as { order: string[] };
      orders.push(body.order);
      return HttpResponse.json(body);
    }));
    return orders;
  }

  it("keeps running manual order and sorts stopped agents by latest message", async () => {
    seedGrid(["a_1", "a_2", "a_3", "a_4"], {
      a_1: agent("a_1", { running: false, last_message_at: 10 }),
      a_2: agent("a_2"),
      a_3: agent("a_3", { running: false, last_message_at: 20 }),
      a_4: agent("a_4"),
    });
    renderWithQuery(<CardGrid />);

    await waitFor(() => expect(renderedIDs()).toEqual(["a_2", "a_4", "a_3", "a_1"]));
  });

  it("updates stopped recency without saving and restores manual position on resume", async () => {
    const orders = capturedLayoutOrders();
    seedGrid(["a_3", "a_2", "a_1", "a_4"], {
      a_1: agent("a_1", { running: false }),
      a_2: agent("a_2", { running: false, last_message_at: 20 }),
      a_3: agent("a_3", { running: false, last_message_at: 20 }),
      a_4: agent("a_4", { last_message_at: 100 }),
    });
    renderWithQuery(<CardGrid />);
    await layoutRead();
    await waitFor(() => expect(renderedIDs()).toEqual(["a_4", "a_2", "a_3", "a_1"]));
    act(() => useAgentStore.getState().setMessageRecency("a_1", 30));
    await waitFor(() => expect(renderedIDs()).toEqual(["a_4", "a_1", "a_2", "a_3"]));
    expect(orders).toHaveLength(0);
    act(() => useAgentStore.getState().applyStateUpdate(agent("a_3")));
    await waitFor(() => expect(renderedIDs()).toEqual(["a_3", "a_4", "a_1", "a_2"]));
    expect(useAgentStore.getState().order).toEqual(["a_3", "a_2", "a_1", "a_4"]);
  });

  // STOPPED-RECENCY-1: recency reaches the grid through the real desktop stream
  // consumer in the wire shapes the server writes — never inside state_update.data.
  it("orders stopped cards from desktop stream recency across live, revision and reconnect", async () => {
    const streams: Array<{ onopen: (() => void) | null; emit: (type: string, body: unknown) => void }> = [];
    class WireEventSource {
      onopen: (() => void) | null = null;
      onerror: (() => void) | null = null;
      private listeners: Record<string, Array<(event: MessageEvent<string>) => void>> = {};
      constructor() { streams.push(this); }
      addEventListener(type: string, cb: (event: MessageEvent<string>) => void) { (this.listeners[type] ??= []).push(cb); }
      emit(type: string, body: unknown) {
        (this.listeners[type] ?? []).forEach((cb) => cb({ data: JSON.stringify(body) } as MessageEvent<string>));
      }
      close() {}
    }
    vi.stubGlobal("EventSource", WireEventSource as unknown as typeof EventSource);
    vi.stubGlobal("SharedWorker", undefined);
    const orders = capturedLayoutOrders();
    server.use(http.get("/api/layout", () =>
      HttpResponse.json({ order: ["a_1", "a_2", "a_3", "a_4"], density: { perRow: 3, gap: SEEDED_GAP }, groups: {} })));
    act(() => useAgentStore.setState({ agents: {}, observed: {}, order: ["a_1", "a_2", "a_3", "a_4"], hydrated: false }));
    const { sseClient } = await import("../../api/sse");
    const states = { a_1: agent("a_1", { running: false }), a_2: agent("a_2"), a_3: agent("a_3", { running: false }), a_4: agent("a_4", { running: false }) };
    const hydrate = () => {
      const es = streams[streams.length - 1];
      act(() => {
        es.onopen?.();
        for (const state of Object.values(states)) es.emit("state_update", { type: "state_update", seq: 1, ts: 1, agent_id: state.agent_id, data: state });
        es.emit("state_update", { type: "state_update", seq: 2, ts: 1, agent_id: "__hydrated__", data: { hydrated: true } });
      });
      return es;
    };
    const recency = (es: (typeof streams)[number], id: string, at: number) =>
      act(() => es.emit("message_recency", { type: "message_recency", seq: 3, ts: 1, agent_id: id, data: null, last_message_at: at }));
    const message = (es: (typeof streams)[number], id: string, type: string, at?: number) =>
      act(() => es.emit("new_message", { type: "new_message", seq: 4, ts: 1, agent_id: id, data: { type, seq: 9, ts: "t", data: {} }, ...(at === undefined ? {} : { last_message_at: at }) }));
    try {
      sseClient.connect();
      let es = hydrate();
      renderWithQuery(<CardGrid />);
      await layoutRead();
      await waitFor(() => expect(renderedIDs()).toEqual(["a_2", "a_1", "a_3", "a_4"]));

      // History seeds after hydration, then a live assistant message advances one card.
      recency(es, "a_4", 30);
      recency(es, "a_1", 10);
      await waitFor(() => expect(renderedIDs()).toEqual(["a_2", "a_4", "a_1", "a_3"]));
      message(es, "a_3", "assistant_text", 50);
      message(es, "a_1", "tool_call");
      await waitFor(() => expect(renderedIDs()).toEqual(["a_2", "a_3", "a_4", "a_1"]));
      // A state update carries no message time and keeps the current value.
      act(() => es.emit("state_update", { type: "state_update", seq: 5, ts: 1, agent_id: "a_3", data: { ...states.a_3, detail: "x" } }));
      expect(renderedIDs()).toEqual(["a_2", "a_3", "a_4", "a_1"]);

      // A revision clears recency until the server's next history read arrives.
      message(es, "a_4", "conversation_revision");
      await waitFor(() => expect(renderedIDs()).toEqual(["a_2", "a_3", "a_1", "a_4"]));
      recency(es, "a_4", 5);
      expect(useAgentStore.getState().agents.a_4.last_message_at).toBe(5);

      // a_3's history may be revised while disconnected, so a reconnect keeps no
      // earlier value: until its reads arrive only messages since hydration count.
      act(() => { es.onerror?.(); });
      es = hydrate();
      await waitFor(() => expect(renderedIDs()).toEqual(["a_2", "a_1", "a_3", "a_4"]));
      message(es, "a_4", "assistant_text", 45);
      await waitFor(() => expect(renderedIDs()).toEqual(["a_2", "a_4", "a_1", "a_3"]));
      recency(es, "a_3", 20);
      recency(es, "a_1", 60);
      await waitFor(() => expect(renderedIDs()).toEqual(["a_2", "a_1", "a_4", "a_3"]));

      // Resume returns a_1 to its manual slot in the running block.
      act(() => es.emit("state_update", { type: "state_update", seq: 6, ts: 1, agent_id: "a_1", data: agent("a_1") }));
      await waitFor(() => expect(renderedIDs()).toEqual(["a_1", "a_2", "a_4", "a_3"]));
      expect(orders).toHaveLength(0);
      expect(useAgentStore.getState().order).toEqual(["a_1", "a_2", "a_3", "a_4"]);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("moves only the flipped card across the running boundary on a state_update", async () => {
    seedGrid(["a_1", "a_2", "a_3", "a_4"], {
      a_1: agent("a_1", { running: false }),
      a_2: agent("a_2"),
      a_3: agent("a_3", { running: false }),
      a_4: agent("a_4"),
    });
    renderWithQuery(<CardGrid />);
    await waitFor(() => expect(renderedIDs()).toEqual(["a_2", "a_4", "a_1", "a_3"]));

    act(() => useAgentStore.getState().applyStateUpdate(agent("a_2", { running: false })));

    // a_2 leaves the running block for its manual slot among the stopped cards; the
    // remaining running card and the other stopped cards hold their relative order.
    await waitFor(() => expect(renderedIDs()).toEqual(["a_4", "a_1", "a_2", "a_3"]));
  });

  it("keeps a raised-salience card in place, so only running moves a card", async () => {
    seedGrid(["a_1", "a_2", "a_3"], {
      a_1: agent("a_1"),
      a_2: agent("a_2"),
      a_3: agent("a_3", { running: false }),
    });
    renderWithQuery(<CardGrid />);
    await waitFor(() => expect(renderedIDs()).toEqual(["a_1", "a_2", "a_3"]));

    // FS-12.A13: waiting_input and error raise salience without reordering.
    act(() => useAgentStore.getState().applyStateUpdate(agent("a_2", { state: "waiting_input" })));
    await waitFor(() =>
      expect(document.querySelector('[data-ui="agent-card"][data-state="waiting_input"]')).not.toBeNull());
    expect(renderedIDs()).toEqual(["a_1", "a_2", "a_3"]);

    act(() => useAgentStore.getState().applyStateUpdate(agent("a_1", { state: "error" })));
    await waitFor(() =>
      expect(document.querySelector('[data-ui="agent-card"][data-state="error"]')).not.toBeNull());
    expect(renderedIDs()).toEqual(["a_1", "a_2", "a_3"]);
  });

  it("hands dnd-kit the exact rendered id order, skipping collapsed sections", async () => {
    seedGrid(
      ["a_1", "a_2", "a_3", "a_4"],
      {
        a_1: agent("a_1", { group: "alpha", running: false }),
        a_2: agent("a_2", { group: "alpha" }),
        a_3: agent("a_3", { running: false }),
        a_4: agent("a_4"),
      },
    );
    renderWithQuery(<CardGrid />);

    await waitFor(() => expect(renderedIDs()).toEqual(["a_2", "a_1", "a_4", "a_3"]));
    expect(dnd.items).toEqual(renderedIDs());

    cleanup();
    seedGrid(
      ["a_1", "a_2", "a_3", "a_4"],
      {
        a_1: agent("a_1", { group: "alpha", running: false }),
        a_2: agent("a_2", { group: "alpha" }),
        a_3: agent("a_3", { running: false }),
        a_4: agent("a_4"),
      },
      { alpha: { collapsed: true } },
    );
    renderWithQuery(<CardGrid />);

    // A collapsed section mounts no card, so its ids must not occupy sortable indices.
    await waitFor(() => expect(renderedIDs()).toEqual(["a_4", "a_3"]));
    expect(dnd.items).toEqual(["a_4", "a_3"]);
  });

  it("keeps the Ungrouped section last", async () => {
    seedGrid(["a_1", "a_2"], {
      a_1: agent("a_1"),
      a_2: agent("a_2", { group: "alpha" }),
    });
    renderWithQuery(<CardGrid />);

    await waitFor(() => expect(renderedIDs()).toEqual(["a_2", "a_1"]));
    expect([...document.querySelectorAll('[data-ui="agent-group"] header strong')].map((n) => n.textContent))
      .toEqual(["alpha", "Ungrouped"]);
  });

  it("does not save a layout for a same-group stopped-agent drag", async () => {
    const orders = capturedLayoutOrders();
    seedGrid(["a_1", "a_2", "a_3", "a_4"], {
      a_1: agent("a_1", { running: false }),
      a_2: agent("a_2"),
      a_3: agent("a_3", { running: false }),
      a_4: agent("a_4"),
    });
    renderWithQuery(<CardGrid />);
    await layoutRead();
    await waitFor(() => expect(renderedIDs()).toEqual(["a_2", "a_4", "a_1", "a_3"]));

    // Recency owns the stopped block, so manual reorder is refused.
    act(() => dnd.onDragEnd?.({ active: { id: "a_1" }, over: { id: "a_3" } }));

    expect(useAgentStore.getState().order).toEqual(["a_1", "a_2", "a_3", "a_4"]);
    expect(renderedIDs()).toEqual(["a_2", "a_4", "a_1", "a_3"]);
    expect(orders).toHaveLength(0);
  });

  // FS-02.A28's "cards in the other block hold their positions" clause. dnd-kit
  // derives every card's in-drag preview transform from the items of the
  // SortableContext it sits in, so one shared list across both blocks moved cards
  // on the far side of the boundary while the drag was still in flight — the
  // cross-block drop below is refused, but only after that preview had happened.
  // Splitting the contexts is what makes the clause true; jsdom cannot evaluate the
  // resulting transforms, so J5 still owns the visual half.
  it("gives each running/stopped block its own sortable context", async () => {
    seedGrid(["a_1", "a_2", "a_3", "a_4"], {
      a_1: agent("a_1", { group: "alpha", running: false }),
      a_2: agent("a_2", { group: "alpha" }),
      a_3: agent("a_3", { running: false }),
      a_4: agent("a_4"),
    });
    renderWithQuery(<CardGrid />);

    await waitFor(() => expect(renderedIDs()).toEqual(["a_2", "a_1", "a_4", "a_3"]));
    // Two sections, two blocks each: no list ever mixes a running and a stopped id.
    expect(dnd.itemLists).toEqual([["a_2"], ["a_1"], ["a_4"], ["a_3"]]);
  });

  it("neither reorders nor saves a layout for a drop onto the other block", async () => {
    const orders = capturedLayoutOrders();
    seedGrid(["a_1", "a_2", "a_3", "a_4"], {
      a_1: agent("a_1", { running: false }),
      a_2: agent("a_2"),
      a_3: agent("a_3", { running: false }),
      a_4: agent("a_4"),
    });
    renderWithQuery(<CardGrid />);
    await waitFor(() => expect(renderedIDs()).toEqual(["a_2", "a_4", "a_1", "a_3"]));

    // a_1 is stopped and a_2 is running: manual order cannot cross the boundary.
    act(() => dnd.onDragEnd?.({ active: { id: "a_1" }, over: { id: "a_2" } }));

    await new Promise((resolve) => setTimeout(resolve, 600));
    expect(orders).toHaveLength(0);
    expect(renderedIDs()).toEqual(["a_2", "a_4", "a_1", "a_3"]);
  });

  // FS-02.A35 — the state half. The pointer treatment itself is J5's, because jsdom
  // evaluates no CSS (INV §13).
  it("marks a drag over the other block refused and clears the mark", async () => {
    seedGrid(["a_1", "a_2"], { a_1: agent("a_1"), a_2: agent("a_2", { running: false }) });
    renderWithQuery(<CardGrid />);
    await waitFor(() => expect(renderedIDs()).toEqual(["a_1", "a_2"]));
    const stack = document.querySelector(".group-stack") as HTMLElement;
    expect(stack).not.toHaveAttribute("data-drop");

    act(() => dnd.onDragOver?.({ active: { id: "a_1" }, over: { id: "a_2" } }));
    expect(document.querySelector(".group-stack")).toHaveAttribute("data-drop", "refused");

    act(() => dnd.onDragOver?.({ active: { id: "a_1" }, over: { id: "a_1" } }));
    expect(document.querySelector(".group-stack")).not.toHaveAttribute("data-drop");

    act(() => dnd.onDragOver?.({ active: { id: "a_1" }, over: { id: "a_2" } }));
    act(() => dnd.onDragEnd?.({ active: { id: "a_1" }, over: { id: "a_2" } }));
    expect(document.querySelector(".group-stack")).not.toHaveAttribute("data-drop");
  });

  // The mark above is worthless if the cursor never changes, and the card under the
  // pointer sets `cursor: pointer` for itself while its controls set theirs, so the
  // refused rule only wins if it reaches descendants. jsdom evaluates no CSS, so the
  // stylesheet is the only witness (FS-02.R53/A35, INV §13).
  it("scopes the refused cursor to everything under the pointer, not the stack alone", () => {
    const css = readFileSync(join(process.cwd(), "src/styles/features/dashboard.css"), "utf8");
    expect(css).toMatch(/\.agent-card \{[^}]*cursor: pointer/);
    const refused = css.match(/([^{}]*)\{\s*cursor: not-allowed;\s*\}/)![1];
    expect(refused).toMatch(/\.group-stack\[data-drop="refused"\]\s*,/);
    expect(refused).toMatch(/\.group-stack\[data-drop="refused"\]\[data-slot="groups"\] \*/);
  });

  // GROUP-HEADER-WIDTH-1 — a valid group label can be one unbreakable grapheme
  // cluster (TS-03.R56). Every grid between the page and the header must bound its
  // track, and the label must clip, or the page scrolls sideways and hides the
  // group actions. jsdom has no layout; the 1024 px Chromium run is in the handoff.
  it("bounds every group track and clips an unbreakable group label", () => {
    const css = readFileSync(join(process.cwd(), "src/styles/features/dashboard.css"), "utf8");
    for (const selector of ["grid-view", "group-stack", "agent-group"]) {
      expect(css).toMatch(new RegExp(`\\.${selector} \\{[^}]*grid-template-columns: minmax\\(0, 1fr\\)`));
    }
    expect(css).toMatch(/\.agent-group-header > strong \{[^}]*max-width: 100%[^}]*min-width: 0[^}]*overflow: hidden/);
  });

  // FS-02.R78/A59 — a load is not a user action: reading the layout and the agent
  // stream arriving (including an archived agent a drag had pruned from the stored
  // order) write nothing, and agents without a stored position fall back to creation
  // time then id, not whichever order the snapshot map happened to enumerate.
  it("writes no layout on load and orders unstored agents by creation then id", async () => {
    const orders = capturedLayoutOrders();
    seedGrid(["a_1"], {
      a_late: agent("a_late", { created_at: "2026-07-12T00:00:00Z" }),
      a_1: agent("a_1"),
      a_b: agent("a_b", { created_at: "2026-07-11T00:00:00Z" }),
      a_a: agent("a_a", { created_at: "2026-07-11T00:00:00Z" }),
    });
    renderWithQuery(<CardGrid />);
    await waitFor(() => expect(renderedIDs()).toEqual(["a_1", "a_a", "a_b", "a_late"]));

    act(() => useAgentStore.getState().applyStateUpdate(agent("a_archived", { archived: true })));
    act(() => useAgentStore.getState().applyStateUpdate(agent("a_new", { created_at: "2026-07-13T00:00:00Z" })));
    await waitFor(() => expect(renderedIDs()).toEqual(["a_1", "a_a", "a_b", "a_late", "a_new"]));
    expect(useAgentStore.getState().order).toEqual(["a_1"]);

    await new Promise((resolve) => setTimeout(resolve, 600));
    expect(orders).toEqual([]);
  });

  // A failed layout read once left saving disarmed for the rest of the session with
  // nothing said, so the person's later arrangement was silently never stored
  // (INV §7/§8).
  it("reports a failed layout read and still saves a later reorder", async () => {
    const orders = capturedLayoutOrders();
    act(() => useUiStore.setState({ toasts: [] }));
    seedGrid(["a_1", "a_2"], { a_1: agent("a_1"), a_2: agent("a_2") });
    // After seedGrid, whose own handler would otherwise answer this read.
    server.use(http.get("/api/layout", () => new HttpResponse(null, { status: 500 })));
    renderWithQuery(<CardGrid />);

    await waitFor(() => expect(useUiStore.getState().toasts.at(-1)?.title).toBe("Loading layout failed"));
    expect(useUiStore.getState().toasts.at(-1)?.type).toBe("error");

    act(() => dnd.onDragEnd?.({ active: { id: "a_1" }, over: { id: "a_2" } }));

    await waitFor(() => expect(orders.at(-1)).toEqual(["a_2", "a_1"]));
  });

  // FS-14.A33 / R58: a run's stage agents arrive carrying their stage's label, so
  // the grid's ordinary label-keyed sectioning — with no pipeline awareness — puts a
  // retried stage's two agents in one section and each other stage's agent in its own.
  // Clearing the label with Move to group takes a card out of its section and leaves
  // its run/stage association untouched, because the label is never identity (R16).
  it("sections a run's stage agents by their stage label", async () => {
    const stage = (id: string, stageID: string, attemptNo: number, group: string) =>
      agent(id, {
        group,
        state: attemptNo === 1 ? "idle" : "busy",
        pipeline: { run_id: "pr_1", run_name: "Ship", stage_id: stageID, attempt_id: `pa_${id}`, attempt_no: attemptNo },
      });
    seedGrid(["a_work", "a_review_1", "a_review_2", "a_moved"], {
      a_work: stage("a_work", "work", 1, "Work — Ship"),
      a_review_1: stage("a_review_1", "review", 1, "Review — Ship"),
      a_review_2: stage("a_review_2", "review", 2, "Review — Ship"),
      // A person moved this stage agent out of its section by hand.
      a_moved: stage("a_moved", "work", 2, ""),
    }, { "Work — Ship": { collapsed: true } });
    renderWithQuery(<CardGrid projectID="my-app" />);
    await layoutRead();

    const headers = () => [...document.querySelectorAll('[data-ui="agent-group"] header')];
    await waitFor(() => expect(headers()).toHaveLength(3));
    expect(headers().map((h) => h.querySelector("strong")?.textContent))
      .toEqual(["Review — Ship", "Work — Ship", "Ungrouped"]);

    // The retried stage's section counts both its agents and summarizes their states;
    // every named stage section offers project-scoped Stop group.
    const review = headers()[0];
    expect([...review.querySelectorAll('[data-slot="summary"]')].map((n) => n.textContent))
      .toEqual(["2 agents", "1 busy · 1 idle"]);
    expect(headers().slice(0, 2).every((h) => h.querySelector(".group-release"))).toBe(true);
    expect(within(headers()[2]).getByRole("button", { name: "Stop group" })).toBeEnabled();
    expect(within(headers()[2]).getByRole("button", { name: "Archive group" })).toBeEnabled();

    // Persisted collapse applies per stage section, so only the expanded ones mount cards.
    expect([...document.querySelectorAll('[data-ui="agent-group"]')].map((s) => s.getAttribute("data-state")))
      .toEqual(["expanded", "collapsed", "expanded"]);
    expect(renderedIDs()).toEqual(["a_review_1", "a_review_2", "a_moved"]);

    // The moved-out agent keeps the run/stage badge its association drives.
    const ungrouped = document.querySelectorAll('[data-ui="agent-group"]')[2];
    expect(ungrouped.querySelectorAll('[data-ui="agent-card"]')).toHaveLength(1);
    const moved = ungrouped.querySelector('.pipeline-association[href="/pipelines/runs/pr_1"]');
    expect(moved?.textContent).toBe("Ship · work · attempt 2");
  });

  it("moves across groups through identity without changing manual order, including a collapsed header", async () => {
    const bodies: unknown[] = [];
    seedGrid(["a_1", "a_2", "a_3"], {
      a_1: agent("a_1", { group: "Alpha" }),
      a_2: agent("a_2", { group: "Beta", running: false }),
      a_3: agent("a_3"),
    }, { Beta: { collapsed: true } });
    server.use(http.post("/api/sessions/a_1/identity", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json({});
    }));
    renderWithQuery(<CardGrid projectID="my-app" />);
    await screen.findByText("a_1");
    act(() => dnd.onDragOver?.({ active: { id: "a_1" }, over: { id: "group:Beta" } }));
    expect(screen.getByRole("region", { name: "Group Beta" })).toHaveClass("agent-group-drop");
    act(() => dnd.onDragEnd?.({ active: { id: "a_1" }, over: { id: "group:Beta" } }));
    await waitFor(() => expect(bodies).toEqual([{ group: "Beta" }]));
    expect(useAgentStore.getState().order).toEqual(["a_1", "a_2", "a_3"]);
    expect(useAgentStore.getState().agents.a_1.group).toBe("Alpha");
    await act(async () => { await Promise.resolve(); });
    act(() => dnd.onDragEnd?.({ active: { id: "a_1" }, over: { id: "group:_ungrouped" } }));
    await waitFor(() => expect(bodies).toEqual([{ group: "Beta" }, { group: "" }]));
  });

  it("keeps membership and order on a rejected move and reports the server reason", async () => {
    seedGrid(["a_1", "a_2"], { a_1: agent("a_1", { group: "Alpha" }), a_2: agent("a_2", { group: "Beta", running: false }) });
    server.use(http.post("/api/sessions/a_1/identity", () => HttpResponse.json({ error: { code: "conflict", message: "Archive in progress" } }, { status: 409 })));
    renderWithQuery(<CardGrid projectID="my-app" />);
    await screen.findByText("a_1");
    act(() => dnd.onDragEnd?.({ active: { id: "a_1" }, over: { id: "a_2" } }));
    await waitFor(() => expect(useUiStore.getState().toasts.at(-1)?.body).toBe("Archive in progress"));
    expect(useAgentStore.getState().order).toEqual(["a_1", "a_2"]);
    expect(useAgentStore.getState().agents.a_1.group).toBe("Alpha");
  });

  it("offers an empty Ungrouped drop target only while dragging when all agents are grouped", async () => {
    seedGrid(["a_1"], { a_1: agent("a_1", { group: "Alpha" }) });
    renderWithQuery(<CardGrid projectID="my-app" />);
    await screen.findByText("a_1");
    expect(screen.queryByRole("region", { name: "Group Ungrouped" })).toBeNull();
    act(() => dnd.onDragStart?.());
    expect(screen.getByRole("region", { name: "Group Ungrouped" })).toHaveTextContent("0 agents");
    act(() => dnd.onDragEnd?.({ active: { id: "a_1" }, over: null }));
    expect(screen.queryByRole("region", { name: "Group Ungrouped" })).toBeNull();
    expect(useAgentStore.getState().agents.a_1.group).toBe("Alpha");
  });
});
