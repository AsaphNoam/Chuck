import React from "react";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { http, HttpResponse } from "msw";
import { setupServer } from "msw/node";
import { ProjectScreen } from "./ProjectScreen";
import { useConnection } from "./connection";
import type { AgentState } from "../api/types";
import { usePhoneGroupChoices } from "./groupChoices";

const server = setupServer(
  http.get("/api/projects", () => HttpResponse.json({ app: { title: "App", color: [1, 2, 3] } })),
  http.get("/api/remote/home", () => HttpResponse.json({ needs_you: [], active_runs: [] })),
  http.get("/api/roles", () => HttpResponse.json({ implementer: { title: "Implementer" }, reviewer: { title: "Reviewer" } })),
  http.get("/api/config", () => HttpResponse.json({ default_role: "reviewer" })),
  http.get("/api/remote/runtime-options", () => HttpResponse.json({ backends: [{ id: "codex", name: "Codex", default: true, default_model: "preferred", models: [{ id: "fallback", name: "Fallback", efforts: [], fast: false }, { id: "preferred", name: "Preferred", efforts: ["high"], default_effort: "high", fast: true }] }] })),
  http.post("/api/sessions", async ({ request }) => {
    launches.push(await request.json());
    if (launchStatus === 400) return HttpResponse.json({ error: { code: "invalid_request", message: "unknown model" } }, { status: 400 });
    return HttpResponse.json({ agent: { agent_id: "a9" } }, { status: 201 });
  }),
  http.post("/api/projects/:project/groups/:action", async ({ params, request }) => {
    groupActions.push({ project: params.project, action: params.action, body: await request.json() });
    return HttpResponse.json({ project: params.project, group: "Alpha", results: [{ agent_id: "a", ok: true }, { agent_id: "b", ok: true }] });
  }),
  http.get("/api/pipelines", () => HttpResponse.json([{ id: "delivery", template, valid: true, diagnostics: [] }])),
  http.post("/api/pipeline-runs", async ({ request }) => {
    starts.push(await request.json());
    if (startStatus === 422) return HttpResponse.json({ error: { code: "validation_failed", message: "run cannot start", details: { diagnostics: [{ field: "orchestrator", code: "unavailable", message: "unknown model" }] } } }, { status: 422 });
    return HttpResponse.json({ run: detail, replay: false, workspace_conflicts: [] }, { status: 201 });
  }),
);

const template = { version: 2, title: "Delivery", orchestrator_role: "implementer", inputs: [], stages: [{ id: "work", title: "Work", objective: "Do the work.", coordination: "standing", inputs: [], outputs: [] }] };
const controls = { continue: { eligible: false, reason: "" }, retry: { eligible: false, reason: "" }, replace: { eligible: false, reason: "" }, stop: { eligible: true, reason: "" }, repair_cleanup: { eligible: false, reason: "" } };
const run = { run_id: "run_1", template_id: "delivery", template_snapshot: template, display_name: "Delivery", project: "app", goal: "Ship it", inputs: {}, assignments: {}, orchestrator: { backend: "codex", model: "preferred" }, dedicated_assignments: {}, state: "running", revision: 1, pending_action: "", current_stage_id: "work", current_task_id: "", current_attempt_id: "", current_agent_id: "", attention_reason: "", final_outcome: "", created_at: "2026-10-05T00:00:00Z", updated_at: "2026-10-05T00:00:00Z" };
const detail = { run, template, inputs: {}, orchestrator: run.orchestrator, dedicated_assignments: {}, stage_tasks: [], assignments: {}, values: [], diagnostics: [], controls };

const phoneAgent = (agent_id: string, group: string | undefined, running: boolean): AgentState => ({
  agent_id, name: agent_id, role: "implementer", project: "app", backend: "codex", model: "preferred", fast: false,
  fast_available: false, steering_available: false, interface: "chat", group, created_at: "", running,
  state: running ? "busy" : "idle", detail: "", context_pct: 0, updated_at: 0, archived: false,
});

let launches: unknown[] = [];
let starts: unknown[] = [];
let launchStatus = 201;
let startStatus = 201;
let groupActions: unknown[] = [];

it("uses desktop labels and tones for mobile agent states", async () => {
  const states = ["busy", "idle", "waiting_input", "done", "error", "unknown"] as const;
  usePhoneGroupChoices.setState({ choices: { [JSON.stringify(["app", "Alpha"])]: true } });
  useConnection.setState({ agents: Object.fromEntries([
    ...states.map((state) => [state, { ...phoneAgent(state, "Alpha", true), state }]),
    ["failed", { ...phoneAgent("failed", "Alpha", false), state: "error" }],
    ["stopped", phoneAgent("stopped", "Alpha", false)],
  ]) });
  renderScreen();
  const group = await screen.findByRole("region", { name: "Alpha group" });
  const labels = [...group.querySelectorAll(".phone-status")].map((node) => node.textContent);
  expect(labels).toEqual(expect.arrayContaining(["busy", "idle", "Waiting", "done", "error", "-", "Error", "Stopped"]));
  const failed = within(group).getByRole("button", { name: /^failed / });
  expect(failed).toHaveAttribute("data-tone", "error");
  expect(within(failed).getByText("Error")).toHaveAttribute("data-tone", "error");
  expect(within(group).getByText("8 agents · 1 waiting · 1 error · 1 busy · 1 idle · 1 done · 1 unknown · 2 stopped")).toBeInTheDocument();
});

beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
beforeEach(() => {
  usePhoneGroupChoices.setState({ choices: {} });
  useConnection.setState({ link: "connected", revision: 0, agents: {} });
  window.history.replaceState(null, "", "/");
  launches = [];
  starts = [];
  groupActions = [];
  launchStatus = 201;
  startStatus = 201;
});
afterEach(() => { cleanup(); server.resetHandlers(); });
afterAll(() => server.close());

function renderScreen() {
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><ProjectScreen projectID="app" /></QueryClientProvider>);
}

// FS-02.R94/A76: the phone shows the project's saved order and follows a desktop change live.
it("orders groups as the project saved them", async () => {
  let order = ["Beta", "Alpha"];
  server.use(http.get("/api/projects", () => HttpResponse.json({ app: { title: "App", color: [1, 2, 3], group_order: order } })));
  useConnection.setState({ agents: { a: phoneAgent("a", "Alpha", true), b: phoneAgent("b", "Beta", true), c: phoneAgent("c", undefined, true) } });
  renderScreen();
  const shown = () => screen.getAllByRole("region", { name: / group$/ }).map((region) => region.getAttribute("aria-label"));
  await waitFor(() => expect(shown()).toEqual(["Beta group", "Alpha group", "Ungrouped group"]));
  order = [];
  act(() => useConnection.getState().bump());
  await waitFor(() => expect(shown()).toEqual(["Alpha group", "Beta group", "Ungrouped group"]));
});

describe("ProjectScreen new agent", () => {
  it("uses the configured default role, an editable suggested name, and backend default model", async () => {
    renderScreen();
    const opener = await screen.findByRole("button", { name: "New agent" });
    opener.focus();
    fireEvent.click(opener);
    const role = await screen.findByRole("combobox", { name: "Persona" });
    await waitFor(() => expect(role).toHaveValue("reviewer"));
    expect(screen.getByRole("button", { name: "Model Preferred; change to Fallback" })).toBeInTheDocument();
    fireEvent.click(screen.getByText("Advanced"));
    expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue("Reviewer");
    fireEvent.change(screen.getByRole("textbox", { name: "Name" }), { target: { value: "Remote reviewer" } });
    expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue("Remote reviewer");
  });

  it("falls back to a usable persona when configuration cannot be read", async () => {
    server.use(http.get("/api/config", () => HttpResponse.json({ error: { message: "config unavailable" } }, { status: 500 })));
    renderScreen();
    fireEvent.click(await screen.findByRole("button", { name: "New agent" }));
    const role = await screen.findByRole("combobox", { name: "Persona" });
    await waitFor(() => expect(role).toHaveValue("implementer"));
    expect(screen.queryByText("Loading persona…")).toBeNull();
    expect(screen.getByRole("button", { name: "Create agent" })).toBeEnabled();
  });

  it("returns focus to the New agent opener after dismissal", async () => {
    renderScreen();
    const opener = await screen.findByRole("button", { name: "New agent" });
    opener.focus();
    fireEvent.click(opener);
    fireEvent.keyDown(await screen.findByRole("dialog", { name: "New agent" }), { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "New agent" })).toBeNull());
    expect(document.activeElement).toBe(opener);
  });

  // FS-20.A10 — a non-default runtime reaches the launch request; a refusal keeps the form.
  async function fillLaunch() {
    renderScreen();
    fireEvent.click(await screen.findByRole("button", { name: "New agent" }));
    fireEvent.click(await screen.findByText("Advanced"));
    await waitFor(() => expect(screen.getByRole("combobox", { name: "Persona" })).toHaveValue("reviewer"));
    fireEvent.change(screen.getByRole("textbox", { name: "Name" }), { target: { value: "Remote reviewer" } });
    fireEvent.click(screen.getByRole("button", { name: "Model Preferred; change to Fallback" }));
    fireEvent.click(screen.getByRole("button", { name: "Model Fallback; change to Preferred" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Fast mode" }));
    fireEvent.click(screen.getByRole("button", { name: "Create agent" }));
  }
  const launchBody = { project: "app", role: "reviewer", name: "Remote reviewer", backend: "codex", model: "preferred", effort: "high", fast: true };

  it("launches with the chosen runtime and opens the new agent", async () => {
    await fillLaunch();
    await waitFor(() => expect(launches).toEqual([launchBody]));
    await waitFor(() => expect(window.location.pathname).toBe("/agent/a9"));
  });

  it("shows the Mac's reason and keeps entered values when the launch is refused", async () => {
    launchStatus = 400;
    await fillLaunch();
    expect(await screen.findByText("unknown model")).toBeInTheDocument();
    expect(launches).toEqual([launchBody]);
    expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue("Remote reviewer");
    expect(screen.getByRole("checkbox", { name: "Fast mode" })).toBeChecked();
    expect(window.location.pathname).toBe("/");
  });
});

// FS-20.A10 — Start pipeline from the project page starts a run in that project.
describe("ProjectScreen start pipeline", () => {
  async function fillStart() {
    renderScreen();
    fireEvent.click(await screen.findByRole("button", { name: "Start pipeline" }));
    fireEvent.change(await screen.findByRole("textbox", { name: "Run goal" }), { target: { value: "Ship it" } });
    fireEvent.click(screen.getByRole("dialog", { name: "Start pipeline" }).querySelector('button[type="submit"]')!);
  }

  it("starts a run in this project and opens it", async () => {
    await fillStart();
    expect(screen.getByText("Run name: Delivery")).toBeInTheDocument();
    await waitFor(() => expect(window.location.pathname).toBe("/run/run_1"));
    expect(starts).toEqual([expect.objectContaining({ template_id: "delivery", display_name: "Delivery", project: "app", goal: "Ship it", acknowledge_shared_workspace: false })]);
  });

  // FS-14.R96 — the phone shows the workspace choice and sends it only for New worktree.
  it("sends a new-worktree workspace only when chosen and requires its branch", async () => {
    renderScreen();
    fireEvent.click(await screen.findByRole("button", { name: "Start pipeline" }));
    fireEvent.change(await screen.findByRole("textbox", { name: "Run goal" }), { target: { value: "Ship it" } });
    fireEvent.click(screen.getByRole("button", { name: "Use a custom name" }));
    fireEvent.change(screen.getByRole("textbox", { name: "Run name (optional)" }), { target: { value: "Release train" } });
    fireEvent.change(screen.getByLabelText("Workspace"), { target: { value: "new_worktree" } });
    const submit = screen.getByRole("dialog", { name: "Start pipeline" }).querySelector('button[type="submit"]') as HTMLButtonElement;
    expect(submit).toBeDisabled();
    fireEvent.change(screen.getByLabelText("Branch"), { target: { value: "chuck/ship" } });
    fireEvent.click(submit);
    await waitFor(() => expect(starts).toHaveLength(1));
    expect(starts[0]).toMatchObject({ display_name: "Release train", workspace: { mode: "new_worktree", branch: "chuck/ship" } });
    expect(starts[0]).not.toHaveProperty("workspace.base");
  });

  it("shows the Mac's reason and keeps the goal when the start is refused", async () => {
    startStatus = 422;
    await fillStart();
    expect(await screen.findByText("Standing owner uses a model that is no longer configured.")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Run goal" })).toHaveValue("Ship it");
    expect(window.location.pathname).toBe("/");
  });

  // CONFIG-1: the phone uses the same named stage-context message and focuses the goal.
  it("names the stage whose combined context is too large and focuses the run goal", async () => {
    server.use(
      http.get("/api/pipelines", () => HttpResponse.json([{ id: "delivery", valid: true, diagnostics: [], template: { ...template, stages: [{ ...template.stages[0], id: "stage-7f3a", title: "Design critique" }] } }])),
      http.post("/api/pipeline-runs", () => HttpResponse.json({ error: { code: "validation_failed", message: "stage context is too large", details: { diagnostics: [
        { field: "stages.stage-7f3a.context", code: "too_large", message: "the goal, objective and inputs for this Think Tank stage exceed 262144 bytes" },
      ] } } }, { status: 422 })),
    );
    await fillStart();
    expect(await screen.findByText(/^Design critique: the run goal, stage instructions and inputs together exceed/)).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("textbox", { name: "Run goal" })).toHaveFocus());
    expect(screen.getByRole("textbox", { name: "Run goal" })).toHaveValue("Ship it");
  });

  it("keeps the setup and confirms the same request after a shared checkout conflict", async () => {
    server.use(http.post("/api/pipeline-runs", async ({ request }) => {
      const body = await request.json();
      starts.push(body);
      if (starts.length === 1) return HttpResponse.json({
        error: {
          code: "conflict",
          message: "shared workspace confirmation required",
          details: { code: "shared_workspace_confirmation_required", conflicts: [{ kind: "agent", id: "active-agent", name: "Alex" }] },
        },
      }, { status: 409 });
      return HttpResponse.json({ run: detail, replay: false, workspace_conflicts: [] }, { status: 201 });
    }));

    await fillStart();
    expect(await screen.findByText("Other work is using this workspace: Alex.")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Run goal" })).toHaveValue("Ship it");
    fireEvent.click(screen.getByRole("button", { name: "Start anyway" }));
    await waitFor(() => expect(window.location.pathname).toBe("/run/run_1"));
    expect(starts).toHaveLength(2);
    expect(starts[1]).toEqual({ ...(starts[0] as object), acknowledge_shared_workspace: true });
  });
});

// FS-20.R39 — archiving the project on the desktop reaches an open project screen.
describe("ProjectScreen archival", () => {
  it("shows the archived state after a desktop archive", async () => {
    let archived = false;
    server.use(http.get("/api/projects", () => HttpResponse.json({ app: { title: "App", color: [1, 2, 3], archived } })));
    render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><ProjectScreen projectID="app" /></QueryClientProvider>);
    expect(await screen.findByRole("button", { name: "New agent" })).toBeInTheDocument();
    archived = true;
    act(() => useConnection.setState({ revision: 1 }));
    expect(await screen.findByText(/Archived on the Mac/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "New agent" })).toBeNull();
  });
});

describe("ProjectScreen groups", () => {
  it("starts groups collapsed and retains expansion across screen remounts, independently for each project", async () => {
    server.use(http.get("/api/projects", () => HttpResponse.json({ app: { title: "App" }, other: { title: "Other" } })));
    useConnection.setState({ agents: { a: phoneAgent("a", "Alpha", true), b: { ...phoneAgent("b", "Alpha", true), project: "other" } } });
    renderScreen();
    fireEvent.click(await screen.findByRole("button", { name: /Alpha.*1 agent/ }));
    cleanup();
    render(<QueryClientProvider client={new QueryClient()}><ProjectScreen projectID="other" /></QueryClientProvider>);
    const collapsedGroup = await screen.findByRole("button", { name: /Alpha.*1 agent/ });
    expect(collapsedGroup).toHaveAttribute("aria-expanded", "false");
    expect(collapsedGroup.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
    expect(screen.queryByText("b")).toBeNull();
    cleanup();
    renderScreen();
    const expandedGroup = await screen.findByRole("button", { name: /Alpha.*1 agent/ });
    expect(expandedGroup).toHaveAttribute("aria-expanded", "true");
    expect(expandedGroup.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
    expect(screen.getByText("a")).toBeInTheDocument();
  });

  it("opens actions on a held press without navigating and cancels movement and early release", async () => {
    useConnection.setState({ agents: { a: phoneAgent("a", "Alpha", true) } });
    renderScreen();
    fireEvent.click(await screen.findByRole("button", { name: /^Alpha/ }));
    const row = (await screen.findByText("a")).closest("button")!;
    const touch = { touches: [{ clientX: 20, clientY: 30 }] };
    fireEvent.touchStart(row, touch);
    fireEvent.touchEnd(row);
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 550)); });
    expect(screen.queryByRole("dialog")).toBeNull();
    fireEvent.touchStart(row, touch);
    fireEvent.touchMove(row, { touches: [{ clientX: 20, clientY: 60 }] });
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 550)); });
    expect(screen.queryByRole("dialog")).toBeNull();
    fireEvent.touchStart(row, touch);
    fireEvent.scroll(window);
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 550)); });
    expect(screen.queryByRole("dialog")).toBeNull();
    fireEvent.touchStart(row, touch);
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 550)); });
    fireEvent.touchEnd(row);
    fireEvent.click(row);
    expect(window.location.pathname).toBe("/");
    const sheet = screen.getByRole("dialog", { name: "a" });
    for (const name of ["Open chat", "Rename", "Stop", "Switch runtime", "Clone", "Move to group", "Archive"]) expect(within(sheet).getByRole("button", { name, exact: true })).toBeInTheDocument();
    fireEvent.keyDown(sheet, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.activeElement).toBe(row);
    fireEvent.click(row);
    expect(window.location.pathname).toBe("/agent/a");
  });

  // FS-20.A34 — the row sheet's Stop confirmation explains offline and archives directly.
  it("offers Stop and archive from row actions with the reconnect reason inside the confirmation", async () => {
    const posts: string[] = [];
    server.use(http.post("/api/sessions/a/archive", () => { posts.push("archive"); return HttpResponse.json({ archived: true }); }));
    useConnection.setState({ agents: { a: phoneAgent("a", "Alpha", true) } });
    renderScreen();
    fireEvent.click(await screen.findByRole("button", { name: /^Alpha/ }));
    const row = (await screen.findByText("a")).closest("button")!;
    fireEvent.keyDown(row, { key: "F10", shiftKey: true });
    fireEvent.click(within(screen.getByRole("dialog", { name: "a" })).getByRole("button", { name: "Stop", exact: true }));
    const confirm = screen.getByRole("dialog", { name: "Stop this agent?" });
    act(() => useConnection.setState({ link: "unreachable" }));
    expect(within(confirm).getByRole("button", { name: "Stop and archive" })).toBeDisabled();
    expect(within(confirm).getByRole("status")).toHaveTextContent("Reconnect to the Mac to stop this agent.");
    act(() => useConnection.setState({ link: "connected" }));
    expect(within(confirm).queryByRole("status")).not.toBeInTheDocument();
    fireEvent.click(within(confirm).getByRole("button", { name: "Stop and archive" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Stop this agent?" })).toBeNull());
    expect(posts).toEqual(["archive"]);
    expect(window.location.pathname).toBe("/");
  });

  it("keeps a refused rename draft and disables mutations while offline", async () => {
    server.use(http.post("/api/sessions/:id/rename", () => HttpResponse.json({ error: { message: "Rename refused" } }, { status: 409 })));
    useConnection.setState({ agents: { a: phoneAgent("a", "Alpha", false) } });
    renderScreen();
    fireEvent.click(await screen.findByRole("button", { name: /^Alpha/ }));
    const row = (await screen.findByText("a")).closest("button")!;
    fireEvent.keyDown(row, { key: "F10", shiftKey: true });
    expect(screen.getByRole("button", { name: "Resume" })).toBeEnabled();
    expect(screen.getByRole("button", { name: "Switch runtime" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Rename", exact: true }));
    fireEvent.change(screen.getByRole("textbox", { name: "Name" }), { target: { value: "New name" } });
    fireEvent.click(screen.getByRole("button", { name: "Rename", exact: true }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Rename refused");
    expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue("New name");
    act(() => useConnection.setState({ link: "unreachable" }));
    expect(screen.getByRole("button", { name: "Rename", exact: true })).toBeDisabled();
  });

  it("orders each collapsible group by message recency, with Ungrouped last", async () => {
    useConnection.setState({ agents: {
      z: phoneAgent("z", undefined, false),
      b: phoneAgent("b", "Beta", false),
      a: { ...phoneAgent("a", "Alpha", true), last_message_at: 10 },
      c: { ...phoneAgent("c", "Alpha", false), last_message_at: 20 },
      d: { ...phoneAgent("d", "Alpha", true), updated_at: 30 },
    } });
    renderScreen();
    expect(await screen.findByRole("region", { name: "Alpha group" })).toBeInTheDocument();
    expect([...document.querySelectorAll(".phone-agent-group")].map((node) => node.textContent?.split(" agents")[0])).toHaveLength(3);
    const sections = [...document.querySelectorAll<HTMLElement>(".phone-agent-group")];
    expect(sections.map((section) => section.querySelector("strong")?.textContent)).toEqual(["Alpha", "Beta", "Ungrouped"]);
    expect(within(sections[0]).queryByText("a")).toBeNull();
    fireEvent.click(within(sections[0]).getByRole("button", { name: /^Alpha/ }));
    const order = () => within(sections[0]).getAllByRole("listitem").map((row) =>
      row.querySelector(".phone-row-title")?.textContent,
    );
    expect(order()).toEqual(["c", "a", "d"]);
    expect(within(sections[0]).getByText("3 agents · 2 busy · 1 stopped")).toBeInTheDocument();
    act(() => {
      const { agents } = useConnection.getState();
      useConnection.setState({ agents: { ...agents, a: { ...agents.a, last_message_at: 40 } } });
    });
    expect(order()).toEqual(["a", "c", "d"]);
  });

  it("sends explicit existing, new, and blank group values and retains a refused launch", async () => {
    useConnection.setState({ agents: { existing: phoneAgent("existing", "Existing", true), elsewhere: { ...phoneAgent("elsewhere", "Elsewhere", true), project: "other" } } });
    renderScreen();
    fireEvent.click(await screen.findByRole("button", { name: "New agent" }));
    fireEvent.click(await screen.findByText("Advanced"));
    const picker = await screen.findByRole("combobox", { name: "Group" });
    fireEvent.focus(picker);
    expect(screen.queryByRole("button", { name: "Elsewhere" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Existing" }));
    fireEvent.click(screen.getByRole("button", { name: "Create agent" }));
    await waitFor(() => expect(launches[0]).toEqual(expect.objectContaining({ group: "Existing" })));

    await waitFor(() => expect(screen.queryByRole("dialog", { name: "New agent" })).not.toBeInTheDocument());
    launchStatus = 400;
    fireEvent.click(screen.getByRole("button", { name: "New agent" }));
    fireEvent.click(await screen.findByText("Advanced"));
    const secondPicker = await screen.findByRole("combobox", { name: "Group" });
    fireEvent.change(secondPicker, { target: { value: "Fresh" } });
    fireEvent.click(screen.getByRole("button", { name: "Create agent" }));
    expect(await screen.findByText("unknown model")).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Group" })).toHaveValue("Fresh");
    fireEvent.focus(screen.getByRole("combobox", { name: "Group" }));
    fireEvent.click(screen.getByRole("button", { name: "Ungrouped" }));
    fireEvent.click(screen.getByRole("button", { name: "Create agent" }));
    await waitFor(() => expect(launches[2]).not.toHaveProperty("group"));
    expect(screen.getByRole("combobox", { name: "Group" })).toHaveValue("");
  });

  it("starts New agent from a group header with that group preselected and Advanced collapsed", async () => {
    useConnection.setState({ agents: { existing: phoneAgent("existing", "Existing", true), loose: phoneAgent("loose", undefined, false) } });
    renderScreen();
    fireEvent.click(await screen.findByRole("button", { name: "New agent in Existing" }));
    const dialog = await screen.findByRole("dialog", { name: "New agent" });
    expect(dialog.querySelector("details")).not.toHaveAttribute("open");
    expect(within(dialog).getByText(/· Existing$/)).toBeInTheDocument();
    await waitFor(() => expect(within(dialog).getByRole("button", { name: "Create agent" })).toBeEnabled());
    fireEvent.click(within(dialog).getByRole("button", { name: "Create agent" }));
    await waitFor(() => expect(launches[0]).toEqual(expect.objectContaining({ group: "Existing" })));

    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    fireEvent.click(screen.getByRole("button", { name: "New agent in Ungrouped" }));
    const blank = await screen.findByRole("dialog", { name: "New agent" });
    fireEvent.click(within(blank).getByText("Advanced"));
    expect(within(blank).getByRole("combobox", { name: "Group" })).toHaveValue("");
  });

  it("disables group-header New agent while offline and restores it with preselection on reconnect", async () => {
    useConnection.setState({ agents: { existing: phoneAgent("existing", "Existing", true), loose: phoneAgent("loose", undefined, false) } });
    renderScreen();
    const named = await screen.findByRole("button", { name: "New agent in Existing" });
    const ungrouped = screen.getByRole("button", { name: "New agent in Ungrouped" });
    act(() => useConnection.setState({ link: "unreachable" }));
    expect(named).toBeDisabled();
    expect(ungrouped).toBeDisabled();
    fireEvent.click(named);
    fireEvent.click(ungrouped);
    expect(screen.queryByRole("dialog", { name: "New agent" })).toBeNull();

    act(() => useConnection.setState({ link: "connected" }));
    expect(named).toBeEnabled();
    expect(ungrouped).toBeEnabled();
    fireEvent.click(named);
    const dialog = await screen.findByRole("dialog", { name: "New agent" });
    expect(within(dialog).getByText(/· Existing$/)).toBeInTheDocument();
  });

  it.each(["Alpha", undefined])("keeps group %s action feedback after members disappear", async (group) => {
    useConnection.setState({ agents: { a: phoneAgent("a", group, true), b: phoneAgent("b", group, false) } });
    renderScreen();
    const section = await screen.findByRole("region", { name: `${group || "Ungrouped"} group` });
    fireEvent.click(within(section).getByRole("button", { name: "Archive group" }));
    const dialog = await screen.findByRole("dialog", { name: /Archive group/ });
    expect(dialog).toHaveTextContent("2 members · 1 running");
    fireEvent.click(within(dialog).getByRole("button", { name: "Archive group" }));
    await waitFor(() => expect(screen.getByRole("status", { name: "Group action result" })).toHaveTextContent("2 succeeded"));
    expect(groupActions).toEqual([{ project: "app", action: "archive", body: { group: group || "", expected_agent_ids: ["a", "b"] } }]);
    act(() => useConnection.setState({ agents: {} }));
    expect(screen.getByRole("status", { name: "Group action result" })).toBeInTheDocument();
  });
});

// FS-20.A38 — the heading shows running backends' quota across projects.
describe("ProjectScreen quota summary", () => {
  const quota = (five?: number, week?: number, checked = "2026-12-09T10:00:00Z"): AgentState["subscription_quota"] => ({
    provider: "claude", availability: "complete", checked_at: checked,
    windows: { five_hour: five === undefined ? {} : { used_percent: five }, weekly: week === undefined ? {} : { used_percent: week } },
  });
  const withQuota = (id: string, backend: string, running: boolean, q: AgentState["subscription_quota"], project = "app"): AgentState =>
    ({ ...phoneAgent(id, undefined, running), backend, project, subscription_quota: q });

  it("lists each running backend once with its known windows", async () => {
    server.use(http.get("/api/remote/runtime-options", () => HttpResponse.json({ backends: [
      { id: "claude", name: "Work Claude", models: [] },
      { id: "codex", name: "Codex", models: [] },
    ] })));
    useConnection.setState({ agents: {
      a: withQuota("a", "claude", true, quota(30, 60, "2026-12-09T09:00:00Z")),
      b: withQuota("b", "claude", true, quota(40, 70, "2026-12-09T11:00:00Z"), "other"),
      c: withQuota("c", "codex", true, quota(undefined, 15)),
      d: withQuota("d", "gemini", false, quota(10, 10)),
      e: withQuota("e", "unknown", true, quota()),
    } });
    renderScreen();
    const summary = await screen.findByRole("list", { name: "Subscription quota" });
    await within(summary).findByText("Work Claude");
    const entries = within(summary).getAllByRole("listitem");
    expect(within(entries[1]).getByText("Codex")).toBeVisible();
    // Outer 5-hour ring first, then the inner Weekly ring; four segments each.
    expect(within(entries[0]).getAllByRole("meter").map((meter) => meter.getAttribute("aria-label"))).toEqual(["Work Claude 5-hour quota 60% left", "Work Claude Weekly quota 30% left"]);
    // 60% left fills two full quarters and part of a third; the faint track covers the rest.
    expect(within(entries[0]).getAllByRole("meter")[0].querySelectorAll(".phone-quota-ring-fill")).toHaveLength(3);
    expect(within(entries[0]).getAllByRole("meter")[0].querySelectorAll(".phone-quota-ring-track")).toHaveLength(2);
    expect(within(entries[1]).getAllByRole("meter").map((meter) => meter.getAttribute("aria-label"))).toEqual(["Codex Weekly quota 85% left"]);
  });

  it("omits a backend whose newest snapshot has neither window known", async () => {
    const older = withQuota("a", "claude", true, quota(30, 60, "2026-12-09T09:00:00Z"));
    const newer = withQuota("b", "claude", true, {
      provider: "claude", availability: "unavailable", reason_code: "no_subscription",
      checked_at: "2026-12-09T11:00:00Z", windows: { five_hour: {}, weekly: {} },
    }, "other");
    useConnection.setState({ agents: { a: older } });
    renderScreen();
    await screen.findByRole("meter", { name: /5-hour quota 70% left/ });
    act(() => useConnection.setState({ agents: { a: older, b: newer } }));
    expect(screen.queryByRole("list", { name: "Subscription quota" })).toBeNull();
  });

  it("groups Antigravity by effective quota scope and model group", async () => {
    const grouped = (scope: string, group: string, used: number, checked: string): SubscriptionQuota => ({
      ...quota(used, 10, checked), provider: "antigravity", scope_id: scope,
      model_group: { id: group, label: group },
    });
    useConnection.setState({ agents: {
      a: withQuota("a", "antigravity", true, grouped("a", "Flash", 10, "2026-12-09T09:00:00Z")),
      b: withQuota("b", "antigravity", true, grouped("a", "Flash", 30, "2026-12-09T10:00:00Z")),
      c: withQuota("c", "antigravity", true, grouped("b", "Flash", 40, "2026-12-09T09:00:00Z")),
      d: withQuota("d", "antigravity", true, grouped("a", "Pro", 50, "2026-12-09T09:00:00Z")),
      e: withQuota("e", "antigravity", true, {
        ...grouped("a", "Count", 0, ""), windows: { five_hour: { remaining_count: 4 }, weekly: {} },
      }),
    } });
    renderScreen();
    const summary = await screen.findByRole("list", { name: "Subscription quota" });
    expect(within(summary).getAllByRole("listitem")).toHaveLength(3);
    for (const [group, share] of [["Flash", 70], ["Flash", 60], ["Pro", 50]]) {
      expect(within(summary).getByRole("meter", { name: new RegExp(`${group} 5-hour quota ${share}% left`) })).toBeInTheDocument();
    }
  });

  it("counts down to the nearer future reset of the two windows", async () => {
    const at = (ms: number) => new Date(Date.now() + ms).toISOString();
    const hour = 3_600_000;
    useConnection.setState({ agents: {
      a: withQuota("a", "claude", true, { provider: "claude", availability: "complete", windows: { five_hour: { used_percent: 20, reset_at: at(2 * hour + 13.5 * 60_000) }, weekly: { used_percent: 40, reset_at: at(80 * hour) } } }),
      b: withQuota("b", "codex", true, { provider: "codex", availability: "complete", windows: { five_hour: { used_percent: 20, reset_at: at(-hour) }, weekly: { used_percent: 40, reset_at: at(77.5 * hour) } } }),
      c: withQuota("c", "other", true, quota(10, 10)),
    } });
    renderScreen();
    const entries = within(await screen.findByRole("list", { name: "Subscription quota" })).getAllByRole("listitem");
    expect(entries.map((item) => item.querySelector(".phone-project-quota-reset")?.textContent ?? null))
      .toEqual(["Resets in 2h 14m", "Resets in 3d 5h", null]);
  });

  it("is absent when no running backend has a known window", async () => {
    useConnection.setState({ agents: { a: withQuota("a", "claude", false, quota(30, 60)) } });
    renderScreen();
    await screen.findByRole("button", { name: "New agent" });
    expect(screen.queryByRole("list", { name: "Subscription quota" })).toBeNull();
  });
});
