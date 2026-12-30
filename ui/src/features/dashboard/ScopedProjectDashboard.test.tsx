import React from "react";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes, useNavigate } from "react-router-dom";
import { setupServer } from "msw/node";
import { http, HttpResponse } from "msw";
import { ScopedProjectDashboard } from "./ProjectDashboard";
import { useAgentStore } from "../../store/agentStore";
import { useUiStore } from "../../store/uiStore";

// FS-02.R60's second entry point: the scoped project dashboard's own header
// offers the same fork action, and a worktree project's header names its branch
// (FS-19.R6).

const server = setupServer(
  http.get("/api/layout", () => HttpResponse.json({ order: [], density: { perRow: 3, gap: 12 }, expanded: [] })),
  http.get("/api/roles", () => HttpResponse.json({})),
  http.get("/api/backends", () => HttpResponse.json({ version: 2, backends: {} })),
  http.get("/api/capabilities", () => HttpResponse.json({})),
  http.get("/api/tasks", () => HttpResponse.json({ tasks: [] })),
);

beforeAll(() => server.listen({ onUnhandledRequest: "bypass" }));
afterEach(() => {
  cleanup();
  server.resetHandlers();
  useAgentStore.setState({ agents: {}, order: [] });
});
afterAll(() => server.close());

function renderScoped(id: string) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[`/project/${id}`]}>
        <Routes>
          <Route path="project/:project" element={<ScopedProjectDashboard />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("ScopedProjectDashboard worktree surface", () => {
  // FS-02.R88: the project header has no More menu and no worktree action;
  // the Projects page card menu keeps it (ProjectDashboard.test.tsx).
  it("offers no More menu or fork action, even on a repo-backed project", async () => {
    server.use(http.get("/api/projects", () => HttpResponse.json({
      app: { title: "App", color: [100, 116, 139], cwd: "/tmp/app", add_dirs: [], context_prompt: "", archived: false, repo_backed: true },
    })));
    renderScoped("app");
    await screen.findByRole("button", { name: "Files" });
    expect(screen.queryByRole("button", { name: "More project actions" })).toBeNull();
    expect(screen.queryByRole("button", { name: "New worktree project" })).toBeNull();
  });

  it("names the branch in the header of a worktree project", async () => {
    server.use(http.get("/api/projects", () => HttpResponse.json({
      fork: {
        title: "Fork", color: [100, 116, 139], cwd: "/home/wt/fork", add_dirs: [], context_prompt: "",
        archived: false, repo_backed: true, worktree: { owned: true, branch: "chuck/fork" },
      },
    })));
    renderScoped("fork");
    expect(await screen.findByText("⑂ chuck/fork")).toBeInTheDocument();
  });
});

describe("ScopedProjectDashboard header counts (FS-02.R93)", () => {
  it("counts what agents need and filters the grid until the last match moves on", async () => {
    server.use(http.get("/api/projects", () => HttpResponse.json({
      app: { title: "App", color: [100, 116, 139], cwd: "/tmp/app", add_dirs: [], context_prompt: "", archived: false },
    })));
    const agent = {
      agent_id: "a1", name: "alpha", role: "implementer", project: "app", backend: "claude", model: "sonnet",
      interface: "chat" as const, created_at: "2026-07-29T00:00:00Z", running: true, state: "idle" as const,
      detail: "", context_pct: 0, updated_at: 1, archived: false,
    };
    useAgentStore.setState({ agents: {
      a1: { ...agent, state: "waiting_input" as const },
      a2: { ...agent, agent_id: "a2", name: "beta", new_reply_at: 5 },
      a3: { ...agent, agent_id: "a3", name: "gamma", group: "quiet" },
      a4: { ...agent, agent_id: "a4", archived: true },
      a5: { ...agent, agent_id: "a5", project: "other" },
    }, order: ["a1", "a2", "a3", "a4", "a5"] });
    const { container } = renderScoped("app");
    const description = () => container.querySelector('.grid-toolbar .ad-page-header-title [data-slot="summary"]');
    await waitFor(() => expect(description()).toHaveTextContent("1 needs you1 new reply3 agents"));
    expect(container.querySelectorAll(".agent-group")).toHaveLength(2);
    fireEvent.click(screen.getByRole("button", { name: "1 new reply" }));
    expect(screen.getByRole("link", { name: "beta" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "alpha" })).toBeNull();
    expect(container.querySelectorAll(".agent-group")).toHaveLength(1);
    expect(screen.queryByRole("button", { name: /^Reorder/ })).toBeNull();
    expect(description()).toHaveTextContent("Show all 3");
    act(() => useAgentStore.setState((state) => ({ agents: { ...state.agents, a2: { ...state.agents.a2, state: "busy" as const } } })));
    await waitFor(() => expect(description()).toHaveTextContent("1 needs you1 busy3 agents"));
    expect(screen.getByRole("link", { name: "gamma" })).toBeInTheDocument();
  });
});

describe("ScopedProjectDashboard background menu (FS-02.R77)", () => {
  const catalog = () => server.use(http.get("/api/projects", () => HttpResponse.json({
    app: { title: "App", color: [100, 116, 139], cwd: "/tmp/app", add_dirs: [], context_prompt: "", archived: false },
  })));

  it("offers New agent and New think tank on a background right-click", async () => {
    catalog();
    const { container } = renderScoped("app");
    await screen.findByText("Back to projects");
    fireEvent.contextMenu(container.querySelector(".scoped-project-header")!, { clientX: 30, clientY: 40 });
    expect(screen.getByRole("menuitem", { name: "New agent" })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: "New think tank" })).toBeInTheDocument();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("menu")).toBeNull();
  });

  // FS-02.A58: header form controls retain their own context-menu behavior.
  it("leaves header buttons and their nested content alone", async () => {
    server.use(http.get("/api/projects", () => HttpResponse.json({
      app: { title: "App", color: [100, 116, 139], cwd: "/tmp/app", add_dirs: [], context_prompt: "", archived: false, repo_backed: true },
    })));
    renderScoped("app");
    await screen.findByRole("button", { name: "Files" });
    for (const name of ["Files", "Think Tank", "New Agent"]) {
      const button = screen.getByRole("button", { name });
      const nested = document.createElement("span");
      button.append(nested);
      for (const target of [button, nested]) {
        expect(fireEvent.contextMenu(target)).toBe(true);
        expect(screen.queryByRole("menu")).toBeNull();
      }
    }
  });

  // FS-02.A58: excluded surfaces do not become project background targets.
  it("preserves room, form, dialog and open-menu right-clicks", async () => {
    catalog();
    const { container } = renderScoped("app");
    await screen.findByText("Back to projects");
    const header = container.querySelector(".scoped-project-header")!;
    for (const markup of [
      '<div class="room-card"><span></span></div>',
      '<input>', '<textarea></textarea>', '<select></select>',
      '<div role="dialog"><span></span></div>',
      '<div data-ui="dialog"><span></span></div>',
      '<div class="context-menu"><span></span></div>',
    ]) {
      const fixture = document.createElement("div");
      fixture.innerHTML = markup;
      header.append(fixture);
      expect(fireEvent.contextMenu(fixture.querySelector("span") ?? fixture.firstElementChild!)).toBe(true);
      expect(screen.queryByRole("menu")).toBeNull();
      fixture.remove();
    }
  });

  it("opens the dialog each header button opens", async () => {
    catalog();
    const { container } = renderScoped("app");
    await screen.findByText("Back to projects");
    fireEvent.contextMenu(container.querySelector(".scoped-project-header")!);
    fireEvent.click(screen.getByRole("menuitem", { name: "New think tank" }));
    expect(await screen.findByText("New Think Tank")).toBeInTheDocument();
    expect(screen.queryByRole("menu")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByText("New Think Tank")).toBeNull());

    fireEvent.contextMenu(container.querySelector(".scoped-project-header")!);
    fireEvent.click(screen.getByRole("menuitem", { name: "New agent" }));
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
  });

  it("leaves a right-click on an agent card to the card", async () => {
    catalog();
    useAgentStore.setState({
      agents: { a1: {
        agent_id: "a1", name: "alpha", role: "implementer", project: "app", backend: "claude", model: "sonnet",
        interface: "chat", created_at: "2026-07-29T00:00:00Z", running: false, state: "done", detail: "",
        context_pct: 0, updated_at: 1, archived: false,
      } },
      order: ["a1"],
    });
    const { container } = renderScoped("app");
    const card = await waitFor(() => {
      const el = container.querySelector(".agent-card");
      expect(el).not.toBeNull();
      return el!;
    });
    fireEvent.contextMenu(card);
    expect(screen.queryByRole("menuitem", { name: "New think tank" })).toBeNull();
  });

  it("defaults New agent to the clicked group without carrying it into other openings", async () => {
    catalog();
    const agent = {
      agent_id: "a1", name: "alpha", role: "implementer", project: "app", backend: "claude", model: "sonnet",
      interface: "chat" as const, created_at: "2026-07-29T00:00:00Z", running: false, state: "done" as const,
      detail: "", context_pct: 0, updated_at: 1, archived: false,
    };
    useAgentStore.setState({ agents: { a1: { ...agent, group: "Planning" }, a2: { ...agent, agent_id: "a2" } }, order: ["a1", "a2"] });
    const { container } = renderScoped("app");
    const planning = await screen.findByRole("region", { name: "Group Planning" });
    const openFrom = async (target: Element, expected: string) => {
      fireEvent.contextMenu(target);
      fireEvent.click(screen.getByRole("menuitem", { name: "New agent" }));
      expect(await screen.findByLabelText("Group")).toHaveValue(expected);
      fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    };
    await openFrom(planning.querySelector("strong")!, "Planning");
    await openFrom(screen.getByRole("region", { name: "Group Ungrouped" }), "");
    await openFrom(planning, "Planning");
    await openFrom(container.querySelector(".scoped-project-header")!, "");
  });

  // FS-02.R87: only a named group's header offers Rename group; saving relabels
  // the group through the project route, and a refusal keeps the dialog.
  it("renames a named group from its header", async () => {
    catalog();
    const agent = {
      agent_id: "a1", name: "alpha", role: "implementer", project: "app", backend: "claude", model: "sonnet",
      interface: "chat" as const, created_at: "2026-07-29T00:00:00Z", running: false, state: "done" as const,
      detail: "", context_pct: 0, updated_at: 1, archived: false,
    };
    useAgentStore.setState({ agents: { a1: { ...agent, group: "Planning" }, a2: { ...agent, agent_id: "a2" }, a3: { ...agent, agent_id: "a3", group: "Review" } }, order: ["a1", "a2", "a3"] });
    const bodies: unknown[] = [];
    let refuse = true;
    server.use(http.post("/api/projects/app/groups/rename", async ({ request }) => {
      bodies.push(await request.json());
      if (refuse) { refuse = false; return HttpResponse.json({ error: { code: "conflict", message: "a lifecycle transition is already in progress for a group member" } }, { status: 409 }); }
      return HttpResponse.json({ project: "app", group: "Planning", to: "Design", agent_ids: ["a1"] });
    }));
    renderScoped("app");
    const planning = await screen.findByRole("region", { name: "Group Planning" });

    // Away from the header, and on Ungrouped's header, there is no rename.
    fireEvent.contextMenu(planning);
    expect(screen.queryByRole("menuitem", { name: "Rename group" })).toBeNull();
    fireEvent.keyDown(window, { key: "Escape" });
    fireEvent.contextMenu(screen.getByRole("region", { name: "Group Ungrouped" }).querySelector("strong")!);
    expect(screen.queryByRole("menuitem", { name: "Rename group" })).toBeNull();
    fireEvent.keyDown(window, { key: "Escape" });

    fireEvent.contextMenu(planning.querySelector("strong")!);
    fireEvent.click(screen.getByRole("menuitem", { name: "Rename group" }));
    const input = await screen.findByLabelText("Name");
    expect(input).toHaveValue("Planning");
    expect(screen.getByRole("button", { name: "Rename" })).toBeDisabled();
    fireEvent.change(input, { target: { value: "Review" } });
    expect(screen.getByText(/already exists in this project/)).toBeInTheDocument();
    fireEvent.change(input, { target: { value: " Design " } });
    fireEvent.click(screen.getByRole("button", { name: "Rename" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("lifecycle transition");
    expect(screen.getByLabelText("Name")).toHaveValue(" Design ");
    fireEvent.click(screen.getByRole("button", { name: "Rename" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(bodies).toEqual([{ group: "Planning", to: "Design" }, { group: "Planning", to: "Design" }]);
  });

  // FS-02.R94/A76: menu and arrow keys save the whole order; a refusal restores the saved one.
  it("reorders groups from the header menu and the grip's arrow keys", async () => {
    let saved: string[] = [];
    let refuse = false;
    const puts: string[][] = [];
    server.use(
      http.get("/api/projects", () => HttpResponse.json({ app: { title: "App", color: [0, 0, 0], cwd: "/app", add_dirs: [], context_prompt: "", group_order: saved } })),
      http.put("/api/projects/app/groups/order", async ({ request }) => {
        const { groups } = await request.json() as { groups: string[] };
        puts.push(groups);
        if (refuse) return HttpResponse.json({ error: { code: "internal", message: "disk full" } }, { status: 500 });
        saved = groups;
        return HttpResponse.json({ project: "app", group_order: groups });
      }),
    );
    const agent = {
      agent_id: "a", name: "alpha", role: "implementer", project: "app", backend: "claude", model: "sonnet",
      interface: "chat" as const, created_at: "2026-07-29T00:00:00Z", running: true, state: "idle" as const,
      detail: "", context_pct: 0, updated_at: 1, archived: false,
    };
    const groups = ["UI", "Bugs", "Docs", ""];
    useAgentStore.setState({ agents: Object.fromEntries(groups.map((group, i) => [`a${i}`, { ...agent, agent_id: `a${i}`, group }])), order: [] });
    renderScoped("app");
    const shown = () => screen.getAllByRole("region", { name: /^Group / }).map((region) => region.getAttribute("aria-label")!.slice(6));
    const menu = (group: string, item: string) => {
      fireEvent.contextMenu(screen.getByRole("region", { name: `Group ${group}` }).querySelector("strong")!);
      return screen.getByRole("menuitem", { name: item });
    };
    await screen.findByRole("button", { name: "Reorder group Docs" });
    expect(shown()).toEqual(["Bugs", "Docs", "UI", "Ungrouped"]);
    expect(screen.queryByRole("button", { name: "Reorder group Ungrouped" })).toBeNull();
    expect(menu("Bugs", "Move up")).toBeDisabled();
    expect(screen.getByRole("menuitem", { name: "Sort groups A–Z" })).toBeDisabled();
    fireEvent.click(screen.getByRole("menuitem", { name: "Move down" }));
    expect(shown()).toEqual(["Docs", "Bugs", "UI", "Ungrouped"]);

    const grip = screen.getByRole("button", { name: "Reorder group UI" });
    grip.focus();
    fireEvent.keyDown(grip, { key: "ArrowUp" });
    fireEvent.keyDown(grip, { key: "ArrowUp" });
    fireEvent.keyDown(grip, { key: "ArrowUp" });
    expect(grip).toHaveFocus();
    expect(shown()).toEqual(["UI", "Docs", "Bugs", "Ungrouped"]);
    expect(screen.getByText("UI, position 1 of 3")).toBeInTheDocument();
    await waitFor(() => expect(saved).toEqual(["UI", "Docs", "Bugs"]));
    expect(puts).toHaveLength(3);

    refuse = true;
    fireEvent.click(menu("UI", "Move down"));
    expect(shown()).toEqual(["Docs", "UI", "Bugs", "Ungrouped"]);
    await waitFor(() => expect(shown()).toEqual(["UI", "Docs", "Bugs", "Ungrouped"]));
    expect(useUiStore.getState().toasts.at(-1)).toMatchObject({ title: "Moving group failed", body: "disk full" });

    refuse = false;
    fireEvent.click(menu("UI", "Sort groups A–Z"));
    await waitFor(() => expect(saved).toEqual([]));
    expect(shown()).toEqual(["Bugs", "Docs", "UI", "Ungrouped"]);
  });
});

// FS-05.R55/A34: one project-keyed search owner survives the grid switching between its empty
// and populated headers, and a different project starts with an empty query.
describe("ScopedProjectDashboard chat search owner (FS-05.R55)", () => {
  const agent = {
    agent_id: "a1", name: "alpha", role: "implementer", project: "app", backend: "claude", model: "sonnet",
    interface: "chat" as const, created_at: "2026-07-29T00:00:00Z", running: true, state: "idle" as const,
    detail: "", context_pct: 0, updated_at: 1, archived: false,
  };
  function GoTo({ to }: { to: string }) { const navigate = useNavigate(); return <button type="button" onClick={() => navigate(to)}>Go {to}</button>; }

  it("keeps the open dialog, focus and query through first- and last-agent updates and resets across projects", async () => {
    server.use(
      http.get("/api/projects", () => HttpResponse.json({
        app: { title: "App", color: [100, 116, 139], cwd: "/tmp/app", add_dirs: [], context_prompt: "", archived: false },
        other: { title: "Other", color: [100, 116, 139], cwd: "/tmp/other", add_dirs: [], context_prompt: "", archived: false },
      })),
      http.get("/api/archive/projects/:project", () => HttpResponse.json({ results: [], total: 0, search_mode: "full_text" })),
    );
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/project/app"]}>
          <GoTo to="/project/other" />
          <Routes><Route path="project/:project" element={<ScopedProjectDashboard />} /></Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    fireEvent.click(await screen.findByRole("button", { name: "Search chats" }));
    const field = () => screen.getByRole("combobox", { name: "Search chats" });
    fireEvent.change(field(), { target: { value: "deploy" } });
    const kept = (empty: boolean) => {
      expect(screen.getByRole("dialog", { name: "Search chats in App" })).toBeInTheDocument();
      expect(field()).toHaveValue("deploy");
      expect(field()).toHaveFocus();
      expect(document.querySelector(".grid-view") === null).toBe(empty);
    };
    kept(true);

    // First agent: the header moves from the empty branch to the populated grid.
    act(() => useAgentStore.setState({ agents: { a1: agent }, order: ["a1"] }));
    await waitFor(() => expect(document.querySelector(".grid-view")).not.toBeNull());
    kept(false);

    // Last agent archived: the header moves back to the empty branch.
    act(() => useAgentStore.setState((state) => ({ agents: { a1: { ...state.agents.a1, archived: true } } })));
    await waitFor(() => expect(document.querySelector(".grid-view")).toBeNull());
    kept(true);

    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Search chats" })).toHaveFocus());
    fireEvent.click(screen.getByRole("button", { name: "Search chats" }));
    expect(field()).toHaveValue("deploy");

    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button", { name: "Go /project/other" }));
    fireEvent.click(await screen.findByRole("button", { name: "Search chats" }));
    expect(await screen.findByRole("dialog", { name: "Search chats in Other" })).toBeInTheDocument();
    expect(field()).toHaveValue("");
  });
});
