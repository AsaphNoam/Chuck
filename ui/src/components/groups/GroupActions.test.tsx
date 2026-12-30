import React from "react";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { setupServer } from "msw/node";
import type { AgentState } from "../../api/types";
import { groupAgents } from "../../lib/groups";
import { useGroupActions } from "./GroupActions";

const server = setupServer();
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => { cleanup(); server.resetHandlers(); });
afterAll(() => server.close());
const agents = [{ agent_id: "a", name: "Builder", running: true }, { agent_id: "b", name: "Reviewer", running: false }] as AgentState[];
function Surface({ disabled = false, group = "work/review" }: { disabled?: boolean; group?: string }) {
  const actions = useGroupActions({ project: "app", projectTitle: "My App", disabled });
  return <><button onClick={() => actions.open("archive", { key: group, label: group === "_ungrouped" ? "Ungrouped" : group }, agents)}>Archive</button>{actions.feedback}</>;
}
/** Uses the shared desktop/phone projection, so labels come from the real grouping rule. */
function Sections({ members }: { members: AgentState[] }) {
  const actions = useGroupActions({ project: "app", projectTitle: "My App" });
  return <>{groupAgents(members).map((group) => <button key={group.key} aria-label={`Archive ${group.label}`} onClick={() => actions.open("archive", group, group.agents)}>Archive</button>)}{actions.feedback}</>;
}

describe("Group actions", () => {
  it("confirms Ungrouped by name and submits an explicit empty group", async () => {
    const bodies: unknown[] = [];
    server.use(http.post("/api/projects/app/groups/archive", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json({ project: "app", group: "", results: [{ agent_id: "a", ok: true }] });
    }));
    render(<Surface group="_ungrouped" />);
    fireEvent.click(screen.getByText("Archive"));
    expect(screen.getByRole("dialog", { name: "Archive group “Ungrouped”?" })).toHaveTextContent("2 members · 1 running");
    fireEvent.click(screen.getByRole("button", { name: "Archive group" }));
    await screen.findByRole("status");
    expect(bodies).toEqual([{ group: "", expected_agent_ids: ["a", "b"] }]);
    expect(screen.getByRole("status")).toHaveTextContent("group “Ungrouped”");
  });

  it("keeps a named Ungrouped group distinct from agents with no group", async () => {
    const bodies: unknown[] = [];
    server.use(http.post("/api/projects/app/groups/archive", async ({ request }) => {
      const body = await request.json() as { group: string };
      bodies.push(body);
      return HttpResponse.json({ project: "app", group: body.group, results: [{ agent_id: body.group ? "named" : "loose", ok: true }] });
    }));
    render(<Sections members={[
      { agent_id: "named", name: "Named", running: true, group: "Ungrouped" },
      { agent_id: "loose", name: "Loose", running: true },
    ] as AgentState[]} />);
    expect(screen.getAllByRole("button", { name: /^Archive / }).map((button) => button.getAttribute("aria-label"))).toEqual(["Archive Ungrouped", "Archive Ungrouped (no group)"]);

    fireEvent.click(screen.getByRole("button", { name: "Archive Ungrouped" }));
    expect(screen.getByRole("dialog", { name: "Archive group “Ungrouped”?" })).toHaveTextContent("Group: Ungrouped.");
    fireEvent.click(screen.getByRole("button", { name: "Archive group" }));
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("Archive group “Ungrouped” in My App: 1 succeeded."));

    fireEvent.click(screen.getByRole("button", { name: "Archive Ungrouped (no group)" }));
    expect(screen.getByRole("dialog", { name: "Archive group “Ungrouped (no group)”?" })).toHaveTextContent("Group: Ungrouped (no group), agents with no group.");
    fireEvent.click(screen.getByRole("button", { name: "Archive group" }));
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("Archive group “Ungrouped (no group)” in My App"));
    expect(bodies).toEqual([{ group: "Ungrouped", expected_agent_ids: ["named"] }, { group: "", expected_agent_ids: ["loose"] }]);
  });

  it("confirms scope with Cancel focused and retains named partial results", async () => {
    const bodies: unknown[] = [];
    server.use(http.post("/api/projects/app/groups/archive", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json({ project: "app", group: "work/review", results: [{ agent_id: "a", ok: true }, { agent_id: "b", ok: false, error: { code: "archive_failed", message: "Could not save" } }] });
    }));
    render(<Surface />);
    fireEvent.click(screen.getByText("Archive"));
    expect(screen.getByText("Project: My App. Group: work/review.")).toBeInTheDocument();
    expect(screen.getByText("2 members · 1 running.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Cancel" })).toHaveFocus();
    fireEvent.click(screen.getByRole("button", { name: "Archive group" }));
    await screen.findByText("Reviewer: Could not save");
    expect(bodies).toEqual([{ group: "work/review", expected_agent_ids: ["a", "b"] }]);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.getByRole("status")).toHaveTextContent("1 succeeded, 1 failed");
  });

  it("keeps the confirmation on preflight failure and blocks offline actions", async () => {
    server.use(http.post("/api/projects/app/groups/archive", () => HttpResponse.json({ error: { code: "conflict", message: "Resume in progress" } }, { status: 409 })));
    const view = render(<Surface />);
    fireEvent.click(screen.getByText("Archive"));
    fireEvent.click(screen.getByRole("button", { name: "Archive group" }));
    await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("Resume in progress"));
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    view.rerender(<Surface disabled />);
    fireEvent.click(screen.getByText("Archive"));
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});
