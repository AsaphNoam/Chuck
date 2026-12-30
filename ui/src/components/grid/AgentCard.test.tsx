import React from "react";
import { afterEach, describe, it, expect, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { DndContext } from "@dnd-kit/core";
import { SortableContext, rectSortingStrategy } from "@dnd-kit/sortable";
import { AgentCard } from "./AgentCard";

afterEach(cleanup);

describe("AgentCard", () => {
  it("navigates to the agent chat when the card is clicked", () => {
    render(
      <MemoryRouter initialEntries={["/"]}>
        <DndContext>
          <SortableContext items={["a_1"]} strategy={rectSortingStrategy}>
            <Routes>
              <Route
                path="/"
                element={(
                  <AgentCard
                    agent={{
                      agent_id: "a_1",
                      name: "Atlas",
                      role: "implementer",
                      project: "my-app",
                      backend: "claude",
                      model: "sonnet-5",
                      interface: "chat",
                      state: "idle",
                      detail: "ready",
                      running: true,
                      context_pct: 0,
                    }}
                    projectTitle="Chuck demo"
                  />
                )}
              />
              <Route path="/agent/:id" element={<div>Chat view</div>} />
            </Routes>
          </SortableContext>
        </DndContext>
      </MemoryRouter>,
    );

    expect(screen.getByText("implementer · Chuck demo")).toBeInTheDocument();

    fireEvent.click(screen.getByText("Atlas"));

    expect(screen.getByText("Chat view")).toBeInTheDocument();
  });

  it("omits the project when its title is unavailable", () => {
    render(
      <MemoryRouter>
        <DndContext>
          <SortableContext items={["a_1"]} strategy={rectSortingStrategy}>
            <AgentCard agent={{
              agent_id: "a_1", name: "Atlas", role: "implementer", project: "chuck-v0-1-2-demo-20260726t230903z",
              backend: "claude", model: "sonnet", interface: "chat", state: "idle",
              detail: "ready", running: true, context_pct: 0,
            }} />
          </SortableContext>
        </DndContext>
      </MemoryRouter>,
    );

    expect(screen.getByText("implementer")).toBeInTheDocument();
    expect(screen.queryByText(/chuck-v0-1-2-demo-20260726t230903z/)).not.toBeInTheDocument();
  });

  it("links an associated stage agent back to its pipeline run", () => {
    render(
      <MemoryRouter initialEntries={["/"]}>
        <DndContext>
          <SortableContext items={["a_1"]} strategy={rectSortingStrategy}>
            <Routes>
              <Route path="/" element={<AgentCard agent={{
                agent_id: "a_1", name: "Atlas", role: "implementer", project: "my-app",
                backend: "claude", model: "sonnet", interface: "chat", state: "busy",
                detail: "working", running: true, context_pct: 0,
                pipeline: { run_id: "pr_1", run_name: "Delivery", stage_id: "work", attempt_id: "pa_1", attempt_no: 2 },
              }} />} />
              <Route path="/pipelines/runs/:runID" element={<div>Pipeline run</div>} />
            </Routes>
          </SortableContext>
        </DndContext>
      </MemoryRouter>,
    );

    fireEvent.click(screen.getByText("Delivery · work · attempt 2"));

    expect(screen.getByText("Pipeline run")).toBeInTheDocument();
  });

  // STOPPED-RECENCY-2 — a stopped card cannot be reordered inside its group, so its
  // grip names the group move it still supports (FS-02.R45/R74).
  it("names the collapsed grip for the move each lifecycle state supports", () => {
    const card = (running: boolean) => render(
      <MemoryRouter>
        <DndContext>
          <SortableContext items={["a_1"]} strategy={rectSortingStrategy}>
            <AgentCard agent={{
              agent_id: "a_1", name: "Atlas", role: "implementer", project: "my-app",
              backend: "claude", model: "sonnet", interface: "chat", state: "idle",
              detail: "ready", running,
            }} />
          </SortableContext>
        </DndContext>
      </MemoryRouter>,
    );
    const running = card(true);
    expect(screen.getByRole("button", { name: "Reorder Atlas" })).toHaveAttribute("title", "Drag to reorder");
    running.unmount();
    card(false);
    const grip = screen.getByRole("button", { name: "Move Atlas to another group" });
    expect(grip).toHaveAttribute("title", "Drag to another group");
    expect(screen.queryByRole("button", { name: "Reorder Atlas" })).not.toBeInTheDocument();
  });

  // FS-02.A34/A38/A41 — the boundary is the region, not a list of exempted controls: a
  // click and a right-click inside the pane's content reach neither the toggle nor
  // the card menu, the drag grip is withheld, and the header still collapses.
  it("narrows expanded activation to the header and exposes one labelled collapse control", () => {
    const toggle = vi.fn();
    render(
      <MemoryRouter>
        <DndContext>
          <SortableContext items={[]} strategy={rectSortingStrategy}>
            <AgentCard expanded onToggle={toggle} agent={{
              agent_id: "a_1", name: "Atlas", role: "implementer", project: "my-app",
              backend: "claude", model: "sonnet", interface: "chat", state: "idle",
              detail: "ready", running: true, context_pct: 0.72,
            }}><button type="button">Send</button></AgentCard>
          </SortableContext>
        </DndContext>
      </MemoryRouter>,
    );

    expect(screen.queryByLabelText("Reorder Atlas")).not.toBeInTheDocument();
    expect(screen.getByLabelText("72% context used")).toHaveAttribute("data-state", "compact");
    fireEvent.click(screen.getByText("Send"));
    expect(toggle).not.toHaveBeenCalled();
    fireEvent.contextMenu(screen.getByText("Send"));
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    const collapse = screen.getByRole("button", { name: "Collapse" });
    expect(collapse).toHaveAttribute("title", "Collapse");
    expect(collapse.querySelector("svg")).not.toBeNull();
    // FS-12.A37 — the expanded card keeps the whole session-card head: state line,
    // name with the collapse chevron beside it, then the context row; the pane follows.
    const header = screen.getByText("Idle").closest('[data-slot="header"]')!;
    expect(header).toContainElement(collapse);
    expect(header).toContainElement(screen.getByRole("link", { name: "Atlas" }));
    expect(collapse).toHaveAttribute("aria-expanded", "true");
    expect(collapse.parentElement).toContainElement(screen.getByRole("link", { name: "Atlas" }));
    expect(header).toContainElement(screen.getByLabelText("72% context used"));
    expect(header.nextElementSibling).toContainElement(screen.getByText("Send"));
    fireEvent.click(collapse);
    expect(toggle).toHaveBeenCalledOnce();
    fireEvent.click(screen.getByText("Idle").closest('[data-slot="header"]')!);
    expect(toggle).toHaveBeenCalledTimes(2);
  });

  // FS-12.R65/A37 — a collapsed chat card carries the context row (superseding
  // FS-02.R59), an Expand chevron that toggles without navigating, and a name link
  // to the agent page.
  it("shows context, an Expand chevron and a name link while collapsed", () => {
    const toggle = vi.fn();
    render(
      <MemoryRouter initialEntries={["/"]}><DndContext><SortableContext items={["a_1"]} strategy={rectSortingStrategy}>
        <Routes>
          <Route path="/" element={<AgentCard onToggle={toggle} agent={{
            agent_id: "a_1", name: "Atlas", role: "implementer", project: "my-app",
            backend: "claude", model: "sonnet", interface: "chat", state: "idle",
            detail: "ready", running: true, context_pct: 0,
          }} />} />
          <Route path="/agent/:id" element={<div>Chat view</div>} />
        </Routes>
      </SortableContext></DndContext></MemoryRouter>,
    );

    expect(screen.getByLabelText("0% context used")).toHaveAttribute("data-state", "compact");
    const expand = screen.getByRole("button", { name: "Expand" });
    expect(expand).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(expand);
    expect(toggle).toHaveBeenCalledOnce();
    fireEvent.click(screen.getByText("Idle"));
    expect(toggle).toHaveBeenCalledTimes(2);
    fireEvent.click(screen.getByRole("link", { name: "Atlas" }));
    expect(toggle).toHaveBeenCalledTimes(2);
    expect(screen.getByText("Chat view")).toBeInTheDocument();
  });

  // FS-12.R65 — a stopped agent reads "Stopped" on the state line instead of its last state.
  it("marks a stopped agent on the state line", () => {
    render(
      <MemoryRouter><DndContext><SortableContext items={["a_1"]} strategy={rectSortingStrategy}>
        <AgentCard agent={{
          agent_id: "a_1", name: "Atlas", role: "implementer", project: "my-app",
          backend: "claude", model: "sonnet", interface: "terminal", state: "busy",
          detail: "", running: false, context_pct: 0,
        }} />
      </SortableContext></DndContext></MemoryRouter>,
    );

    expect(screen.getByText("Stopped")).toBeInTheDocument();
    expect(screen.queryByTestId("state-badge")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Expand" })).not.toBeInTheDocument();
  });

  // FS-02.R79 — a process that died on error reads "Error", gives its error text, and says how to restart to
  // assistive technology and in the tooltip.
  it("distinguishes an agent stopped on error from a plain stop", () => {
    const { container } = render(
      <MemoryRouter><DndContext><SortableContext items={["a_1"]} strategy={rectSortingStrategy}>
        <AgentCard agent={{
          agent_id: "a_1", name: "Atlas", role: "implementer", project: "my-app",
          backend: "claude", model: "sonnet", interface: "chat", state: "error",
          detail: "process exited", running: false, context_pct: 0,
        }} />
      </SortableContext></DndContext></MemoryRouter>,
    );

    expect(screen.getByText("Error")).toBeInTheDocument();
    expect(screen.queryByText("Stopped")).not.toBeInTheDocument();
    expect(container.querySelector(".agent-card")).toHaveAttribute("data-state", "error");
    expect(screen.getByText("process exited")).toBeInTheDocument();
    expect(screen.getByText("Send a message or Resume to restart it.")).toBeInTheDocument();
    expect(screen.getByTitle("process exited. Send a message or Resume to restart it.")).toBeInTheDocument();
  });

  // FS-02.R62/R63, A44/A45: the expanded card states the exact figure and the
  // same backend/model/effort runtime identity already shown collapsed.
  it("shows the exact context figure and runtime metadata while expanded", () => {
    const { rerender } = render(
      <MemoryRouter><DndContext><SortableContext items={["a_1"]} strategy={rectSortingStrategy}>
        <AgentCard expanded agent={{
          agent_id: "a_1", name: "Atlas", role: "implementer", project: "my-app",
          backend: "claude", model: "sonnet", effort: "high", interface: "chat", state: "idle",
          detail: "ready", running: true, context_pct: 0.06, context_used: 12345, context_size: 200000,
        }} />
      </SortableContext></DndContext></MemoryRouter>,
    );

    expect(screen.getByLabelText("12K / 200K tokens · 6% context used")).toBeInTheDocument();
    expect(runtimeParts()).toEqual(["claude", "sonnet", "high"]);

    // A live update replaces both numbers (and the percentage) in place.
    rerender(
      <MemoryRouter><DndContext><SortableContext items={["a_1"]} strategy={rectSortingStrategy}>
        <AgentCard expanded agent={{
          agent_id: "a_1", name: "Atlas", role: "implementer", project: "my-app",
          backend: "claude", model: "sonnet", effort: "high", interface: "chat", state: "idle",
          detail: "ready", running: true, context_pct: 0.5, context_used: 100000, context_size: 200000,
        }} />
      </SortableContext></DndContext></MemoryRouter>,
    );

    expect(screen.getByLabelText("100K / 200K tokens · 50% context used")).toBeInTheDocument();
    expect(screen.queryByLabelText("12K / 200K tokens · 6% context used")).not.toBeInTheDocument();
  });

  // An empty effort must not leave a dangling separator rule in the runtime row
  // (FS-02.R63/A45).
  it("renders the runtime identity with no dangling separator when effort is empty", () => {
    render(
      <MemoryRouter><DndContext><SortableContext items={["a_1"]} strategy={rectSortingStrategy}>
        <AgentCard expanded agent={{
          agent_id: "a_1", name: "Atlas", role: "implementer", project: "my-app",
          backend: "claude", model: "sonnet", interface: "chat", state: "idle",
          detail: "ready", running: true, context_pct: 0,
        }} />
      </SortableContext></DndContext></MemoryRouter>,
    );

    expect(runtimeParts()).toEqual(["claude", "sonnet"]);
    expect(document.querySelector(".agent-card-effort")).toBeNull();
  });

  // FS-02.R83/A64: the live count follows state updates and a stopped agent's
  // stale value never reads as running work.
  it("shows the running background-command count only while it is live", () => {
    const agent = {
      agent_id: "a_1", name: "Atlas", role: "implementer", project: "my-app",
      backend: "claude", model: "sonnet", interface: "chat" as const, state: "idle",
      detail: "ready", running: true, context_pct: 0,
    };
    const card = (overrides: Partial<typeof agent> & { background_running?: number }) => (
      <MemoryRouter><DndContext><SortableContext items={["a_1"]} strategy={rectSortingStrategy}>
        <AgentCard agent={{ ...agent, ...overrides }} />
      </SortableContext></DndContext></MemoryRouter>
    );
    const { rerender } = render(card({ background_running: 2 }));
    expect(screen.getByText("2 running")).toBeInTheDocument();
    rerender(card({ background_running: 1 }));
    expect(screen.getByText("1 running")).toBeInTheDocument();
    rerender(card({}));
    expect(screen.queryByText(/running$/)).not.toBeInTheDocument();
    rerender(card({ background_running: 1, running: false }));
    expect(screen.queryByText(/running$/)).not.toBeInTheDocument();
  });

  // FS-02.A73 — work, the reason and a self-ending quota wait.
  it("shows the task with the command it needs, and drops the notice for a scheduled quota wait", () => {
    const base = {
      agent_id: "a_1", name: "Atlas", role: "implementer", project: "my-app", backend: "claude", model: "sonnet",
      interface: "chat" as const, running: true, context_pct: 0,
    };
    const card = (overrides: object) => (
      <MemoryRouter><DndContext><SortableContext items={["a_1"]} strategy={rectSortingStrategy}>
        <AgentCard agent={{ ...base, state: "idle", detail: "", ...overrides } as never} />
      </SortableContext></DndContext></MemoryRouter>
    );
    const { container, rerender } = render(card({ state: "waiting_input", detail: "Permission: git push origin main", task: { name: "Publish", state: "running" } }));
    expect(screen.getByText("Needs permission")).toBeInTheDocument();
    expect(screen.getByText("git push origin main").tagName).toBe("CODE");
    expect(screen.getByText("Publish")).toBeInTheDocument();
    const quota = { episode_id: "e", revision: 1, observed_at: "2026-01-01T00:00:00Z", reset_at: null, due_at: "2999-01-01T00:00:00Z", continuation_state: "scheduled" };
    rerender(card({ state: "error", detail: "turn failed", quota, last_user_message: "Compare limits" }));
    expect(screen.getByText("Waiting for quota")).toBeInTheDocument();
    expect(screen.getByText("“Compare limits”")).toBeInTheDocument();
    expect(container.querySelector(".quota-banner")).toBeNull();
    rerender(card({ state: "error", detail: "turn failed", quota: { ...quota, continuation_state: "needs_attention" } }));
    expect(screen.getByText("Error")).toBeInTheDocument();
    expect(container.querySelector(".quota-banner")).not.toBeNull();
  });
});

function runtimeParts() {
  return [...document.querySelector('[data-slot="metadata"]')!.children].map((part) => part.textContent);
}
