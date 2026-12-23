import React from "react";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { http, HttpResponse, delay } from "msw";
import { setupServer } from "msw/node";
import { TasksPage, needsAttention } from "./TasksPage";
import { useAgentStore } from "../../store/agentStore";
import { resetCollapseStoreForTests } from "./collapseStore";
import fixture from "./fixtures/taskLists.json";
import scheduleFixture from "./fixtures/scheduleLists.json";

// Task lists come from the Go-marshalled fixture (internal/server/
// task_wire_fixture_test.go), so the view is tested against the server's real
// wire shape — including `waiting`, lineage and cleanup fields (INV §11/§17).
type WireTask = (typeof fixture)["my-app"]["tasks"][number];
const wire = (project: keyof typeof fixture): WireTask[] => structuredClone(fixture[project].tasks) as WireTask[];
const byID = (id: string) => [...wire("my-app"), ...wire("other")].find((task) => task.task_id === id)!;

const runSummary = {
  run_id: "pr_1", template_id: "release", display_name: "Release", project: "my-app", state: "completed",
  revision: 1, pending_action: "", current_stage_id: "", current_stage_title: "", current_agent_id: "",
  attention_reason: "", final_outcome: "success", updated_at: "2026-08-24T10:00:00Z", diagnostics: [],
};

let lastRequest: { url: string; body: unknown } | null = null;
let taskLists: Record<string, unknown[] | "error"> = {};
let scheduleLists: Record<string, unknown[] | "error"> = {};
const wireSchedules = () => structuredClone(scheduleFixture.schedules);

const server = setupServer(
  http.get("/api/projects", () => HttpResponse.json({
    "my-app": { title: "My App", cwd: "/tmp" },
    other: { title: "Other", cwd: "/tmp/other" },
    quiet: { title: "Quiet", cwd: "/tmp/quiet" },
  })),
  http.get("/api/roles", () => HttpResponse.json({ chucky: { title: "Chucky" }, impl: { title: "Impl" } })),
  http.get("/api/config", () => HttpResponse.json({ default_role: "impl" })),
  http.get("/api/backends", () => HttpResponse.json({ version: 2, backends: {
    codex: { name: "Codex", type: "codex-acp", default: true, default_model: "gpt-5", models: { "gpt-5": { name: "GPT-5", model: "gpt-5", efforts: ["low", "high"], fast: true }, basic: { name: "Basic", model: "basic" } } },
  } })),
  http.get("/api/tasks", ({ request }) => {
    const project = new URL(request.url).searchParams.get("project") ?? "";
    const list = taskLists[project] ?? [];
    if (list === "error") return HttpResponse.json({ error: { code: "internal", message: "store unavailable" } }, { status: 500 });
    return HttpResponse.json({ tasks: list });
  }),
  http.get("/api/schedules", ({ request }) => {
    const project = new URL(request.url).searchParams.get("project") ?? "";
    const list = scheduleLists[project] ?? [];
    if (list === "error") return HttpResponse.json({ error: { code: "internal", message: "schedules unavailable" } }, { status: 500 });
    return HttpResponse.json({ schedules: list });
  }),
  http.post("/api/schedules/:id/:action", ({ params }) => {
    lastRequest = { url: `${params.action}:${params.id}`, body: null };
    const current = wireSchedules().find((item) => item.schedule_id === params.id)!;
    return HttpResponse.json({ ...current, state: params.action === "pause" ? "paused" : "active", pause_reason: "" });
  }),
  http.put("/api/schedules/:id", async ({ params, request }) => {
    lastRequest = { url: `edit:${params.id}`, body: await request.json() };
    return HttpResponse.json(wireSchedules().find((item) => item.schedule_id === params.id));
  }),
  http.post("/api/schedules", async ({ request }) => {
    lastRequest = { url: "create-schedule", body: await request.json() };
    return HttpResponse.json(wireSchedules()[0], { status: 201 });
  }),
  http.get("/api/pipeline-runs", () => HttpResponse.json([runSummary], { headers: { "X-Total-Count": "1" } })),
  http.get("/api/pipeline-runs/:id", () => HttpResponse.json({ error: { code: "internal", message: "run unavailable" } }, { status: 500 })),
  http.post("/api/tasks/:id/retry", ({ params }) => {
    lastRequest = { url: `retry:${params.id}`, body: null };
    return HttpResponse.json({ error: { code: "validation", message: "re-arm it instead", details: { code: "retry_requires_rearm" } } }, { status: 422 });
  }),
  http.post("/api/tasks/:id/rearm", async ({ params, request }) => {
    lastRequest = { url: `rearm:${params.id}`, body: await request.json() };
    return HttpResponse.json({ ...byID(String(params.id)), state: "ready" });
  }),
  http.post("/api/tasks/:id/result", async ({ params, request }) => {
    lastRequest = { url: `result:${params.id}`, body: await request.json() };
    return HttpResponse.json({ ...byID(String(params.id)), state: "finished", outcome: "success" });
  }),
  http.post("/api/tasks", async ({ request }) => {
    lastRequest = { url: "create", body: await request.json() };
    return HttpResponse.json({ ...byID("tk_r"), state: "ready" }, { status: 201 });
  }),
  http.post("/api/signals", async ({ request }) => {
    lastRequest = { url: "signal", body: await request.json() };
    return HttpResponse.json({ released: 1 });
  }),
);

beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
beforeEach(() => {
  taskLists = { "my-app": wire("my-app"), other: wire("other"), quiet: [] };
  scheduleLists = {};
  useAgentStore.setState({ agents: {}, order: [], hydrated: true, hydrating: false });
  resetCollapseStoreForTests();
});
afterEach(() => {
  cleanup();
  lastRequest = null;
  server.resetHandlers();
  resetCollapseStoreForTests();
});
afterAll(() => server.close());

function renderPage(initialEntry = "/tasks") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const result = render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[initialEntry]}><TasksPage /></MemoryRouter>
    </QueryClientProvider>,
  );
  return { ...result, client };
}

/** rowOf returns the list item for a task, by its row's summary button. A
 *  collapsed row stays in the DOM (hidden, not unmounted) so detail drafts
 *  survive; `hidden: true` finds it there too, the same as any other
 *  disclosure state this page already reads past (TS-08.R92). */
async function rowOf(name: string) {
  const button = await screen.findByRole("button", { name: new RegExp(`^${name}`), hidden: true });
  return button.closest("li") as HTMLElement;
}

async function openTask(name: string) {
  const row = await rowOf(name);
  fireEvent.click(within(row).getByRole("button", { name: new RegExp(`^${name}`) }));
  return row;
}

function createForm() {
  return within(screen.getByText("Create task manually").closest("details") as HTMLElement);
}

describe("Tasks work in motion", () => {
  it("uses the latest filter for untouched forms and retains an already-started task draft", async () => {
    renderPage("/tasks?project=my-app");
    await screen.findByRole("heading", { name: "My App" });
    const filter = within(document.querySelector('[data-slot="toolbar"]') as HTMLElement).getByRole("combobox", { name: "Project" });
    fireEvent.change(filter, { target: { value: "other" } });
    for (const title of ["Create task manually", "Create schedule", "Fire a signal"]) {
      const summary = screen.getByText(title, { selector: "summary" });
      fireEvent.click(summary);
      const form = within(summary.parentElement!);
      expect(form.getByRole("combobox", { name: /^(Signal )?project$/i })).toHaveValue("other");
    }
    fireEvent.change(createForm().getByLabelText("Name"), { target: { value: "Draft for Other" } });
    fireEvent.change(filter, { target: { value: "my-app" } });
    expect(createForm().getByLabelText("Project")).toHaveValue("other");
    expect(createForm().getByLabelText("Name")).toHaveValue("Draft for Other");
    fireEvent.change(createForm().getByLabelText("Instruction"), { target: { value: "Check project routing" } });
    fireEvent.click(createForm().getByRole("button", { name: "Create task" }));
    await createForm().findByText(/Created “Draft for Other” in Other/);
    expect(lastRequest?.body).toMatchObject({ project: "other" });
    expect(createForm().getByLabelText("Project")).toHaveValue("my-app");
  });
  // FS-02.A52 — archived projects leave the all-projects view and filter, but
  // an explicit focus on one still shows its tasks.
  it("omits archived projects from all projects while an explicit focus still works", async () => {
    server.use(http.get("/api/projects", () => HttpResponse.json({
      "my-app": { title: "My App", cwd: "/tmp" },
      other: { title: "Other", cwd: "/tmp/other", archived: true },
    })));
    renderPage();
    await screen.findByRole("heading", { name: "My App" });
    expect(screen.queryByRole("heading", { name: "Other" })).not.toBeInTheDocument();
    const filter = within(document.querySelector("[data-slot=\"toolbar\"]") as HTMLElement).getByRole("combobox", { name: "Project" });
    expect(within(filter).queryByRole("option", { name: "Other" })).not.toBeInTheDocument();
    cleanup();

    renderPage("/tasks?project=other");
    expect(await screen.findByText("Rotate keys")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(within(document.querySelector("[data-slot=\"toolbar\"]") as HTMLElement).getByRole("combobox", { name: "Project" })).toHaveDisplayValue("Other");
  });

  // FS-16.A27/A29 — no project means All projects, grouped by project and by
  // recorded relationships, with authoring closed below the work.
  it("opens on all projects with connected groups and closed authoring at the bottom", async () => {
    renderPage();
    const myApp = (await screen.findByRole("heading", { name: "My App" })).closest("section") as HTMLElement;
    const other = screen.getByRole("heading", { name: "Other" }).closest("section") as HTMLElement;
    expect(screen.queryByRole("heading", { name: "Quiet" })).not.toBeInTheDocument();
    await within(myApp).findByText("Implement API");
    expect(within(myApp).getByText(/12 unfinished tasks/)).toBeInTheDocument();
    expect(within(myApp).getByText("2 need attention")).toBeInTheDocument();
    expect(within(other).getByText("Rotate keys")).toBeInTheDocument();

    const chain = (await rowOf("Write API docs")).closest("ol") as HTMLElement;
    expect(within(chain).getAllByRole("listitem").map((item) => within(item).getAllByRole("button")[0].textContent)).toEqual([
      expect.stringMatching(/^Design schema/), expect.stringMatching(/^Implement API/), expect.stringMatching(/^Write API docs/),
    ]);
    const waiting = within(await rowOf("Write API docs"));
    expect(waiting.getByText("Waits for Implement API → success")).toBeInTheDocument();
    expect(waiting.queryByText(/after Implement API/)).not.toBeInTheDocument();
    expect(within(await rowOf("Draft release notes")).getByText(/delegated by Coordinate release/)).toBeInTheDocument();
    expect(within(await rowOf("Coordinate release")).queryByText(/leads to/)).not.toBeInTheDocument();
    const design = within(await rowOf("Design schema"));
    expect(design.queryByText(/leads to Implement API/)).not.toBeInTheDocument();
    expect(design.queryByText(/created by/)).not.toBeInTheDocument();
    expect(within(await openTask("Design schema")).getByText("leads to Implement API")).toBeInTheDocument();
    expect(within(await openTask("Write API docs")).getByText("after Implement API → success (pending)")).toBeInTheDocument();
    expect(within(await openTask("Coordinate release")).getByText("delegated Draft release notes")).toBeInTheDocument();
    expect(within(await rowOf("Follow up on removed work")).getByText(/a prerequisite task is unavailable/)).toBeInTheDocument();
    expect(within(await rowOf("Migrate orders")).getByText("Waiting for work updates")).toBeInTheDocument();
    expect(within(await rowOf("Publish notes")).getByText("Finishing cleanup")).toBeInTheDocument();

    const history = within(myApp).getByText(/Completed history · 1 group, 2 tasks/).closest("details") as HTMLDetailsElement;
    expect(history.open).toBe(false);
    expect(within(history).getByText("Failure")).toBeInTheDocument();
    expect(within(history).getByText("Cancelled")).toBeInTheDocument();

    const authoring = screen.getByText("Create task manually").closest("details") as HTMLDetailsElement;
    expect(authoring.open).toBe(false);
    expect(myApp.compareDocumentPosition(authoring) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(other.compareDocumentPosition(authoring) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("narrows to an existing project link and explains a focused empty project", async () => {
    renderPage("/tasks?project=other");
    expect(await screen.findByText("Rotate keys")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "My App" })).not.toBeInTheDocument();
    cleanup();
    renderPage("/tasks?project=quiet");
    expect(await screen.findByText(/No tasks in this project/)).toBeInTheDocument();
  });

  it("reports an unknown focused project instead of substituting another", async () => {
    renderPage("/tasks?project=gone");
    expect(await screen.findByText(/No project named “gone” exists/)).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "My App" })).not.toBeInTheDocument();
  });

  it("explains a globally empty page without promoting manual creation", async () => {
    taskLists = {};
    renderPage();
    expect(await screen.findByText(/No tasks yet\. When agents hand work to each other/)).toBeInTheDocument();
    expect((screen.getByText("Create task manually").closest("details") as HTMLDetailsElement).open).toBe(false);
  });

  it("keeps one failed project distinct from loaded and empty ones", async () => {
    taskLists.other = "error";
    renderPage();
    expect(await screen.findByText("Tasks for Other could not be loaded.", { exact: false })).toBeInTheDocument();
    expect(await screen.findByText("Implement API")).toBeInTheDocument();
    expect(screen.getByText(/\(some projects not loaded\)/)).toBeInTheDocument();
  });

  it("marks retained data stale when a refresh fails", async () => {
    const { client } = renderPage("/tasks?project=my-app");
    await screen.findByText("Implement API");
    taskLists["my-app"] = "error";
    await client.invalidateQueries({ queryKey: ["tasks", "my-app"] });
    expect(await screen.findByText(/Refreshing failed; showing the last loaded tasks/)).toBeInTheDocument();
    expect(screen.getByText("Implement API")).toBeInTheDocument();
  });

  // TS-08.R82 — at most four project reads are in flight at once.
  it("bounds concurrent project reads to four", async () => {
    let active = 0;
    let peak = 0;
    const names = Array.from({ length: 7 }, (_, index) => `p${index}`);
    server.use(
      http.get("/api/projects", () => HttpResponse.json(Object.fromEntries(names.map((name) => [name, { title: name, cwd: "/tmp" }])))),
      http.get("/api/tasks", async ({ request }) => {
        active++;
        peak = Math.max(peak, active);
        await delay(20);
        active--;
        const project = new URL(request.url).searchParams.get("project")!;
        return HttpResponse.json({ tasks: [{ ...byID("tk_r"), task_id: `tk_${project}`, project, display_name: `work ${project}` }] });
      }),
    );
    renderPage();
    for (const name of names) expect(await screen.findByText(`work ${name}`)).toBeInTheDocument();
    expect(peak).toBeLessThanOrEqual(4);
    expect(peak).toBeGreaterThan(1);
  });

  // FS-16.A28 — an open detail survives its group settling.
  it("keeps an inspected task's group and detail in place when it finishes", async () => {
    const { client } = renderPage("/tasks?project=my-app");
    const row = await openTask("Implement API");
    expect(within(row).getByText("Instruction for Implement API.")).toBeInTheDocument();
    taskLists["my-app"] = wire("my-app").map((task) =>
      task.task_id === "tk_b" || task.task_id === "tk_c" ? { ...task, state: "finished", outcome: "success", finished_at: "2026-10-01T10:00:00Z" } : task);
    await client.invalidateQueries({ queryKey: ["tasks", "my-app"] });
    const settled = await rowOf("Implement API");
    await within(settled).findByText("Success", { selector: "span *, span" });
    expect(within(settled).getByText("Instruction for Implement API.")).toBeInTheDocument();
    expect(settled.closest("details")).toBeNull();
  });

  it("opens a settled task in its history group and keeps the disclosure focused across refresh", async () => {
    const { client } = renderPage("/tasks?project=my-app");
    const summary = await screen.findByText(/Completed history/);
    const history = summary.closest("details")!;
    history.open = true;
    const button = within(history).getByRole("button", { name: /Failure$/ });
    button.focus();
    fireEvent.click(button);
    expect(button).toHaveAttribute("aria-expanded", "true");
    expect(history.querySelector("[data-slot='detail']")).toBeVisible();
    await client.invalidateQueries({ queryKey: ["tasks", "my-app"] });
    expect(button).toHaveFocus();
    expect(history).toContainElement(button);
  });

  it("shows result, outputs, creator and assignee identity in detail", async () => {
    useAgentStore.setState({ agents: {
      ag_a: { agent_id: "ag_a", name: "Schema author", archived: false } as never,
      ag_lead: { agent_id: "ag_lead", name: "Lead", archived: true } as never,
    } });
    renderPage("/tasks?project=my-app");
    const row = await openTask("Design schema");
    expect(within(row).getByText(/Result: success · recorded by agent/)).toBeInTheDocument();
    expect(within(row).getByText("docs/schema.md")).toBeInTheDocument();
    expect(within(row).getByRole("link", { name: "Schema author" })).toHaveAttribute("href", "/agent/ag_a");
    // FS-02.A51 — an archived agent reads as its name plus an **archived** tag.
    const tag = within(row).getByText("archived").closest('[data-ui="badge"]')!;
    expect(tag).not.toBeNull();
    expect(tag.parentElement).toHaveTextContent(/^Lead archived$/);
    expect(within(row).queryByRole("link", { name: /Lead/ })).not.toBeInTheDocument();
    const missing = await rowOf("Draft release notes");
    expect(within(missing).getByText("Unavailable agent")).toBeInTheDocument();
  });

  // FS-16.R23/A11 — parked work offers only the repair that can succeed.
  it("omits retry on parked work and re-arms in place", async () => {
    renderPage("/tasks?project=my-app");
    const row = await openTask("Follow up on removed work");
    expect(within(row).queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
    expect(within(row).getByText(/Task: Unavailable task/)).toBeInTheDocument();
    fireEvent.click(within(row).getByText("Advanced signals"));
    fireEvent.change(within(row).getByLabelText("Wait for signal"), { target: { value: "ci-green" } });
    fireEvent.click(within(row).getByRole("button", { name: "Re-arm" }));
    await waitFor(() => expect(lastRequest?.url).toBe("rearm:tk_s"));
    expect(lastRequest?.body).toEqual({ arms: [{ kind: "signal", signal_name: "ci-green" }] });
  });

  it("keeps the full replacement draft and reports a refused Re-arm", async () => {
    server.use(http.post("/api/tasks/:id/rearm", () => HttpResponse.json({ error: { code: "conflict", message: "wait graph changed" } }, { status: 409 })));
    renderPage("/tasks?project=my-app");
    const row = await openTask("Follow up on removed work");
    expect(within(row).getByText(/Re-arm replaces this entire wait set/)).toBeInTheDocument();
    const named = within(row).getByLabelText("Named prerequisite");
    await within(named).findByRole("option", { name: "Tidy fixtures · Ready to start" });
    fireEvent.change(named, { target: { value: "tk_r" } });
    fireEvent.click(within(row).getByRole("button", { name: "Re-arm" }));
    expect(await within(row).findByRole("alert")).toHaveTextContent("wait graph changed");
    expect((within(row).getByLabelText("Named prerequisite") as HTMLSelectElement).value).toBe("tk_r");
  });

  it("makes an empty Re-arm replacement explicit and submits no waits", async () => {
    renderPage("/tasks?project=my-app");
    const row = await openTask("Follow up on removed work");
    expect(within(row).getByText("None — this removes all waits.")).toBeInTheDocument();
    fireEvent.click(within(row).getByRole("button", { name: "Re-arm" }));
    await waitFor(() => expect(lastRequest?.url).toBe("rearm:tk_s"));
    expect(lastRequest?.body).toEqual({ arms: [] });
  });

  // FS-16.R23/R51-R52, TS-10.R55/R60 — a missed time arm is re-armed to a future time.
  it("re-arms to a future time while keeping another prerequisite", async () => {
    renderPage("/tasks?project=my-app");
    const row = await openTask("Follow up on removed work");
    const named = within(row).getByLabelText("Named prerequisite");
    await within(named).findByRole("option", { name: "Tidy fixtures · Ready to start" });
    fireEvent.change(named, { target: { value: "tk_r" } });
    fireEvent.change(within(row).getByLabelText(/Start at/), { target: { value: "2030-01-15T09:30" } });
    expect(within(row).getByLabelText(/Run only on time/)).toBeChecked();
    expect(within(row).getByText(/Start time: .*\(run only on time\)/)).toBeInTheDocument();
    fireEvent.click(within(row).getByRole("button", { name: "Re-arm" }));
    await waitFor(() => expect(lastRequest?.url).toBe("rearm:tk_s"));
    expect(lastRequest?.body).toEqual({
      arms: [{ kind: "work_result", source_kind: "task", source_id: "tk_r", satisfying_outcomes: ["success"] }],
      start_at: "2030-01-15T09:30",
      run_only_on_time: true,
    });
  });

  it("keeps a disappeared named source visible after a list refresh", async () => {
    const { client } = renderPage("/tasks?project=my-app");
    const row = await openTask("Follow up on removed work");
    const named = within(row).getByLabelText("Named prerequisite");
    await within(named).findByRole("option", { name: "Tidy fixtures · Ready to start" });
    fireEvent.change(named, { target: { value: "tk_r" } });
    taskLists["my-app"] = wire("my-app").filter((task) => task.task_id !== "tk_r");
    await client.invalidateQueries({ queryKey: ["tasks", "my-app"] });
    await waitFor(() => expect(screen.queryByRole("button", { name: /^Tidy fixtures/ })).not.toBeInTheDocument());
    expect((within(row).getByLabelText("Named prerequisite") as HTMLSelectElement).value).toBe("tk_r");
    expect(within(row).getByRole("option", { name: "Unavailable task" })).toBeInTheDocument();
  });

  // INV §2 — retry follows the server's retry_eligible, and a refusal stays visible.
  it("offers retry from server eligibility and reports a refusal", async () => {
    renderPage("/tasks?project=my-app");
    const row = await openTask("Draft release notes");
    fireEvent.click(within(row).getByRole("button", { name: "Retry" }));
    expect(await within(row).findByRole("alert")).toHaveTextContent("re-arm it instead");
    taskLists["my-app"] = wire("my-app").map((task) => task.task_id === "tk_q" ? { ...task, retry_eligible: false } : task);
    cleanup();
    renderPage("/tasks?project=my-app");
    const again = await openTask("Draft release notes");
    expect(within(again).queryByRole("button", { name: "Retry" })).not.toBeInTheDocument();
  });

  // J16: Delete asks first and says what it leaves (FS-16.R18); Keep sends nothing.
  it("confirms Delete before removing a task", async () => {
    let deletes = 0;
    server.use(http.delete("/api/tasks/:id", () => { deletes++; return new HttpResponse(null, { status: 204 }); }));
    renderPage("/tasks?project=my-app");
    const row = await openTask("Follow up on removed work");
    fireEvent.click(within(row).getByRole("button", { name: "Delete…" }));
    expect(within(row).getByText(/Tasks still waiting on this one will need attention/)).toBeInTheDocument();
    fireEvent.click(within(row).getByRole("button", { name: "Keep" }));
    expect(deletes).toBe(0);
    fireEvent.click(within(row).getByRole("button", { name: "Delete…" }));
    fireEvent.click(within(row).getByRole("button", { name: "Delete task" }));
    await waitFor(() => expect(deletes).toBe(1));
  });

  it("records a person's result on running work", async () => {
    renderPage("/tasks?project=my-app");
    const row = await openTask("Implement API");
    fireEvent.change(within(row).getByLabelText("Result summary"), { target: { value: "done by hand" } });
    fireEvent.click(within(row).getByRole("button", { name: "Record result" }));
    await waitFor(() => expect(lastRequest?.url).toBe("result:tk_b"));
    expect(lastRequest?.body).toMatchObject({ outcome: "success", summary: "done by hand" });
  });

  // TS-08.R83 — run lineage withholds stage-restricted controls until the run
  // confirms ownership, and always offers the run link.
  it("withholds stage-restricted controls while run ownership is unavailable", async () => {
    renderPage("/tasks?project=my-app");
    const row = await openTask("Build stage");
    expect(within(row).getAllByRole("link", { name: "Pipeline run" })[0]).toHaveAttribute("href", "/pipelines/runs/pr_1");
    expect(await within(row).findByText(/Stage ownership could not be loaded/)).toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: "Record result" })).not.toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: /^Delete/ })).not.toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: "Cancel" })).not.toBeInTheDocument();
  });

  it("routes a signal wait to the explicit signal control without firing it", async () => {
    renderPage();
    const row = await openTask("Ship release");
    fireEvent.click(within(row).getByRole("button", { name: "Go to signal control" }));
    expect(lastRequest).toBeNull();
    const signal = within(screen.getByText("Fire a signal").closest("details") as HTMLElement);
    expect((signal.getByLabelText("Signal project") as HTMLSelectElement).value).toBe("my-app");
    expect((signal.getByLabelText("Signal name") as HTMLInputElement).value).toBe("ci-green");
    fireEvent.click(signal.getByRole("button", { name: "Fire" }));
    await waitFor(() => expect(lastRequest?.url).toBe("signal"));
    expect(lastRequest?.body).toEqual({ project: "my-app", name: "ci-green" });
    expect(await signal.findByText(/Fired ci-green in My App; 1 wait released/)).toBeInTheDocument();
  });

  it("shows a cancelled task's unfired signal as history, not a live wait (FS-16.R42)", async () => {
    const { client } = renderPage("/tasks?project=my-app");
    await openTask("Ship release");
    taskLists["my-app"] = wire("my-app").map((task) => task.task_id === "tk_t"
      ? { ...task, state: "finished", outcome: "cancelled", finished_at: "2026-08-24T10:00:00Z" }
      : task);
    await client.invalidateQueries({ queryKey: ["tasks", "my-app"] });
    const row = await rowOf("Ship release");
    await within(row).findByText("Cancelled", { selector: "span *, span" });
    expect(within(row).getByText(/signal ci-green \(not fired\)/)).toBeInTheDocument();
    expect(within(row).queryByText(/waiting\)/)).not.toBeInTheDocument();
    expect(within(row).queryByRole("button", { name: "Go to signal control" })).not.toBeInTheDocument();
  });
});

describe("Create task manually", () => {
  // FS-16.R59: uncommon coordination controls must not obscure ordinary creation,
  // or strand the operator when a collapsed dependency needs correction.
  it("keeps advanced options collapsed and reveals them for dependency correction", async () => {
    renderPage("/tasks?project=my-app");
    await screen.findByText("Implement API");
    const create = createForm();
    const advanced = create.getByText("Advanced", { selector: ".task-create > details > summary" }).closest("details") as HTMLDetailsElement;
    expect(advanced.open).toBe(false);
    expect(advanced.contains(create.getByLabelText("Instruction"))).toBe(false);
    expect(advanced.contains(create.getByLabelText("Target"))).toBe(false);
    expect(advanced.contains(create.getByLabelText("Start at (optional)"))).toBe(false);
    expect(advanced.contains(create.getByLabelText("Named prerequisite"))).toBe(true);
    expect(advanced.contains(create.getByLabelText("Context reference ID"))).toBe(true);
    fireEvent.change(create.getByLabelText("Name"), { target: { value: "follow up" } });
    fireEvent.change(create.getByLabelText("Instruction"), { target: { value: "continue" } });
    const prerequisite = create.getByLabelText("Named prerequisite");
    await within(prerequisite).findByRole("option", { name: "Tidy fixtures · Ready to start" });
    fireEvent.change(prerequisite, { target: { value: "tk_r" } });
    expect(create.getByText("Advanced · prerequisite")).toBeInTheDocument();
    fireEvent.click(create.getByLabelText("Success"));
    fireEvent.click(create.getByRole("button", { name: "Create task" }));
    expect((await create.findAllByText("Choose at least one outcome for this prerequisite.")).length).toBeGreaterThan(0);
    expect(advanced.open).toBe(true);
  });

  it("clears incompatible effort and fast mode when the launch model changes", async () => {
    renderPage("/tasks?project=my-app");
    await screen.findByText("Implement API");
    const create = createForm();
    fireEvent.change(create.getByLabelText("Name"), { target: { value: "basic job" } });
    fireEvent.change(create.getByLabelText("Instruction"), { target: { value: "do it" } });
    fireEvent.change(create.getByLabelText("Effort (optional)"), { target: { value: "high" } });
    fireEvent.click(create.getByRole("checkbox", { name: /Fast mode/ }));
    fireEvent.change(create.getByLabelText("Model (optional)"), { target: { value: "basic" } });
    expect(create.queryByLabelText("Effort (optional)")).not.toBeInTheDocument();
    expect(create.queryByRole("checkbox", { name: /Fast mode/ })).not.toBeInTheDocument();
    fireEvent.click(create.getByRole("button", { name: "Create task" }));
    await waitFor(() => expect(lastRequest?.url).toBe("create"));
    expect(lastRequest?.body).toMatchObject({ model: "basic", effort: "", fast: false });
  });

  it("requires a concrete project in All projects and preselects a focused one", async () => {
    renderPage();
    await screen.findByText("Implement API");
    expect((createForm().getByLabelText("Project") as HTMLSelectElement).value).toBe("");
    cleanup();
    renderPage("/tasks?project=other");
    await screen.findByText("Rotate keys");
    expect((createForm().getByLabelText("Project") as HTMLSelectElement).value).toBe("other");
  });

  it("keeps the draft when closed and reopened, and clears only dependency choices on project change", async () => {
    renderPage("/tasks?project=my-app");
    const disclosure = screen.getByText("Create task manually").closest("details") as HTMLDetailsElement;
    disclosure.open = true;
    const create = createForm();
    fireEvent.change(create.getByLabelText("Name"), { target: { value: "draft name" } });
    const named = create.getByLabelText("Named prerequisite");
    await within(named).findByRole("option", { name: "Tidy fixtures · Ready to start" });
    fireEvent.change(named, { target: { value: "tk_r" } });
    disclosure.open = false;
    disclosure.open = true;
    expect((create.getByLabelText("Name") as HTMLInputElement).value).toBe("draft name");
    fireEvent.change(create.getByLabelText("Project"), { target: { value: "other" } });
    expect((create.getByLabelText("Named prerequisite") as HTMLSelectElement).value).toBe("");
    expect((create.getByLabelText("Name") as HTMLInputElement).value).toBe("draft name");
  });

  it("authors a task with a pipeline arm, outcomes, and context", async () => {
    renderPage("/tasks?project=my-app");
    const create = createForm();
    fireEvent.change(create.getByLabelText("Name"), { target: { value: "review" } });
    fireEvent.change(create.getByLabelText("Instruction"), { target: { value: "review it" } });
    fireEvent.change(create.getByLabelText("Source type"), { target: { value: "pipeline_run" } });
    await create.findByRole("option", { name: "Release · completed" });
    fireEvent.change(create.getByLabelText("Named prerequisite"), { target: { value: "pr_1" } });
    fireEvent.click(create.getByLabelText("Failure"));
    fireEvent.change(create.getByLabelText("Context reference ID"), { target: { value: "cx_1" } });
    fireEvent.change(create.getByLabelText("Context label"), { target: { value: "brief" } });
    fireEvent.click(create.getByRole("button", { name: "Create task" }));
    await waitFor(() => expect(lastRequest?.url).toBe("create"));
    expect(lastRequest?.body).toMatchObject({ project: "my-app", target_kind: "launch", arms: [{ source_kind: "pipeline_run", source_id: "pr_1", satisfying_outcomes: ["success", "failure"] }], attachments: [{ context_ref_id: "cx_1", label: "brief" }] });
    expect(await create.findByText(/Created “review” in My App/)).toBeInTheDocument();
  });

  it("disambiguates duplicate task names and submits the selected stable ID", async () => {
    taskLists["my-app"] = [{ ...byID("tk_r"), display_name: "Build", task_id: "tk_x" }, { ...byID("tk_e"), display_name: "Build", task_id: "tk_y", arms: [] }];
    renderPage("/tasks?project=my-app");
    const create = createForm();
    const named = create.getByLabelText("Named prerequisite");
    // Same name and state: the shared duplicate-name rule keeps the choices distinct (FS-02.R69).
    await within(named).findByRole("option", { name: "Build · Ready to start (tk_x)" });
    expect(within(named).getByRole("option", { name: "Build · Ready to start (tk_y)" })).toBeInTheDocument();
    fireEvent.change(named, { target: { value: "tk_y" } });
    fireEvent.change(create.getByLabelText("Name"), { target: { value: "follow up" } });
    fireEvent.change(create.getByLabelText("Instruction"), { target: { value: "continue" } });
    fireEvent.click(create.getByRole("button", { name: "Create task" }));
    await waitFor(() => expect(lastRequest?.url).toBe("create"));
    expect(lastRequest?.body).toMatchObject({ arms: [{ kind: "work_result", source_kind: "task", source_id: "tk_y", satisfying_outcomes: ["success"] }] });
  });

  it("keeps an unavailable outcome visible when changing source type and blocks submission until corrected", async () => {
    renderPage("/tasks?project=my-app");
    const create = createForm();
    await within(create.getByLabelText("Named prerequisite")).findByRole("option", { name: "Tidy fixtures · Ready to start" });
    fireEvent.change(create.getByLabelText("Named prerequisite"), { target: { value: "tk_r" } });
    fireEvent.click(create.getByLabelText("Blocked"));
    fireEvent.change(create.getByLabelText("Source type"), { target: { value: "pipeline_run" } });
    expect(create.getByLabelText("blocked (unavailable for pipeline runs)")).toBeChecked();
    fireEvent.click(create.getByRole("button", { name: "Create task" }));
    expect(await create.findByRole("alert")).toHaveTextContent("Remove outcomes that are unavailable for pipeline runs.");
    expect(lastRequest).toBeNull();
  });

  it("loads a later global run page without treating project-filtered partial results as empty", async () => {
    const firstPage = Array.from({ length: 50 }, (_, index) => ({ ...runSummary, run_id: `pr_other_${index}`, project: "other" }));
    server.use(http.get("/api/pipeline-runs", ({ request }) => {
      const offset = Number(new URL(request.url).searchParams.get("offset") ?? 0);
      return HttpResponse.json(offset === 0 ? firstPage : [{ ...runSummary, run_id: "pr_page2" }], { headers: { "X-Total-Count": "51" } });
    }));
    renderPage("/tasks?project=my-app");
    const create = createForm();
    fireEvent.change(create.getByLabelText("Source type"), { target: { value: "pipeline_run" } });
    expect(await create.findByText("No matching runs in the loaded pages yet.")).toBeInTheDocument();
    fireEvent.click(create.getByRole("button", { name: "Load more runs" }));
    await create.findByRole("option", { name: "Release · completed" });
  });

  // J15: the next task never silently inherits the previous one's wait.
  it("clears the prerequisite and context after a successful create", async () => {
    renderPage("/tasks?project=my-app");
    const create = createForm();
    fireEvent.change(create.getByLabelText("Name"), { target: { value: "first" } });
    fireEvent.change(create.getByLabelText("Instruction"), { target: { value: "do it" } });
    const named = create.getByLabelText("Named prerequisite");
    await within(named).findByRole("option", { name: "Tidy fixtures · Ready to start" });
    fireEvent.change(named, { target: { value: "tk_r" } });
    fireEvent.change(create.getByLabelText("Context reference ID"), { target: { value: "cx_1" } });
    fireEvent.click(create.getByRole("button", { name: "Create task" }));
    expect(await create.findByText(/Created “first”/)).toBeInTheDocument();
    expect((create.getByLabelText("Named prerequisite") as HTMLSelectElement).value).toBe("");
    expect((create.getByLabelText("Context reference ID") as HTMLInputElement).value).toBe("");
    expect(create.getByText("Advanced", { selector: ".task-create > details > summary" })).toBeInTheDocument();
  });

  // J15: wire field names in a refusal reach the person in the form's words, with the limit.
  it("names the field and its limit when the server refuses a name", async () => {
    server.use(http.post("/api/tasks", () => HttpResponse.json({ error: { code: "validation", message: "display_name is required and bounded" } }, { status: 422 })));
    renderPage("/tasks?project=my-app");
    await screen.findByText("Implement API");
    const create = createForm();
    expect(create.getByLabelText("Name")).toHaveAttribute("maxLength", "200");
    fireEvent.change(create.getByLabelText("Name"), { target: { value: "x" } });
    fireEvent.change(create.getByLabelText("Instruction"), { target: { value: "do it" } });
    fireEvent.click(create.getByRole("button", { name: "Create task" }));
    expect(await create.findByRole("alert")).toHaveTextContent("Name is required and must be at most 200 characters.");
  });

  it("keeps manual IDs in the same selection and preserves the draft after refusal", async () => {
    server.use(http.post("/api/tasks", async ({ request }) => {
      lastRequest = { url: "create", body: await request.json() };
      return HttpResponse.json({ error: { code: "validation", message: "source is no longer available", details: { code: "unusable_source" } } }, { status: 422 });
    }));
    renderPage("/tasks?project=my-app");
    await screen.findByText("Implement API");
    const create = createForm();
    fireEvent.change(create.getByLabelText("Name"), { target: { value: "manual follow-up" } });
    fireEvent.change(create.getByLabelText("Instruction"), { target: { value: "continue the work" } });
    fireEvent.click(create.getByLabelText("Enter an ID manually"));
    fireEvent.change(create.getByLabelText("Source ID"), { target: { value: "tk_manual" } });
    fireEvent.click(create.getByLabelText("Choose a named source"));
    fireEvent.click(create.getByLabelText("Enter an ID manually"));
    expect((create.getByLabelText("Source ID") as HTMLInputElement).value).toBe("tk_manual");
    const advanced = create.getByText("Advanced · prerequisite", { selector: ".task-create > details > summary" }).closest("details") as HTMLDetailsElement;
    if (advanced.open) fireEvent.click(advanced.querySelector("summary")!);
    expect(advanced.open).toBe(false);
    fireEvent.click(create.getByRole("button", { name: "Create task" }));
    expect(await create.findByRole("alert")).toHaveTextContent("source is no longer available");
    expect(advanced.open).toBe(true);
    expect((create.getByLabelText("Source ID") as HTMLInputElement).value).toBe("tk_manual");
    expect(lastRequest?.body).toMatchObject({ arms: [{ kind: "work_result", source_kind: "task", source_id: "tk_manual", satisfying_outcomes: ["success"] }] });
    expect((create.getByLabelText("Name") as HTMLInputElement).value).toBe("manual follow-up");
    expect((create.getByLabelText("Instruction") as HTMLTextAreaElement).value).toBe("continue the work");
  });

  it("keeps run query errors distinct from an empty project history", async () => {
    server.use(http.get("/api/pipeline-runs", () => HttpResponse.json({ error: { message: "history unavailable" } }, { status: 503 })));
    renderPage("/tasks?project=my-app");
    const create = createForm();
    fireEvent.change(create.getByLabelText("Source type"), { target: { value: "pipeline_run" } });
    expect(await create.findByText("Pipeline runs could not be loaded. The current selection is kept.")).toBeInTheDocument();
    expect(create.queryByText("No pipeline runs in this project.")).not.toBeInTheDocument();
  });

  // FS-16.A18 (R27) — effort reaches the request only for a launch target.
  it("sends the effort it was given for a launch target", async () => {
    renderPage("/tasks?project=my-app");
    await screen.findByText("Implement API");
    const create = createForm();
    fireEvent.change(create.getByLabelText("Name"), { target: { value: "think hard" } });
    fireEvent.change(create.getByLabelText("Instruction"), { target: { value: "reason about it" } });
    fireEvent.change(create.getByLabelText("Effort (optional)"), { target: { value: "high" } });
    fireEvent.click(create.getByRole("button", { name: "Create task" }));
    await waitFor(() => expect(lastRequest?.url).toBe("create"));
    expect(lastRequest?.body).toMatchObject({ target_kind: "launch", effort: "high" });
    fireEvent.change(create.getByLabelText("Target"), { target: { value: "agent" } });
    expect(create.queryByLabelText("Effort (optional)")).not.toBeInTheDocument();
  });

  it("offers fast mode only for a capable launch model and sends it", async () => {
    renderPage("/tasks?project=my-app");
    const create = createForm();
    fireEvent.change(create.getByLabelText("Name"), { target: { value: "move quickly" } });
    fireEvent.change(create.getByLabelText("Instruction"), { target: { value: "do it" } });
    fireEvent.click(await create.findByRole("checkbox", { name: /Fast mode/ }));
    fireEvent.click(create.getByRole("button", { name: "Create task" }));
    await waitFor(() => expect(lastRequest?.url).toBe("create"));
    expect(lastRequest?.body).toMatchObject({ target_kind: "launch", fast: true });
    fireEvent.change(create.getByLabelText("Target"), { target: { value: "agent" } });
    expect(create.queryByRole("checkbox", { name: /Fast mode/ })).not.toBeInTheDocument();
  });

  it("uses the configured default role for a new launch task", async () => {
    renderPage("/tasks?project=my-app");
    await waitFor(() => expect((createForm().getByLabelText("Role to launch") as HTMLSelectElement).value).toBe("impl"));
  });
});

describe("Per-parent lineage collapse", () => {
  // A coordinator -> worker -> reviewer delegation chain (FS-16.A30/A31).
  function chain(): WireTask[] {
    const template = byID("tk_r");
    const coordinator: WireTask = { ...template, task_id: "tk_coord", display_name: "Coordinate work", state: "running", arms: [], lineage: { ...template.lineage, parent_task_id: "" } };
    const worker: WireTask = { ...template, task_id: "tk_worker", display_name: "Do the work", state: "running", arms: [], lineage: { ...template.lineage, parent_task_id: "tk_coord" } };
    const reviewer: WireTask = { ...template, task_id: "tk_reviewer", display_name: "Review the work", state: "interrupted", attention_reason: "stuck", arms: [], lineage: { ...template.lineage, parent_task_id: "tk_worker" } };
    return [coordinator, worker, reviewer];
  }

  it("collapses a stage, hiding descendants and showing hidden/unfinished/attention counts, and expand restores them (FS-16.A30)", async () => {
    taskLists["my-app"] = chain();
    renderPage("/tasks?project=my-app");
    await screen.findByText("Coordinate work");
    const coordRow = await rowOf("Coordinate work");
    const toggle = within(coordRow).getByRole("button", { name: /Collapse tasks/ });
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    expect(toggle).toHaveTextContent("2 tasks");
    expect(toggle).toHaveTextContent("2 unfinished");
    expect(toggle).toHaveTextContent("1 needs attention");

    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    expect(toggle).toHaveTextContent(/^Expand tasks/);
    expect((await rowOf("Do the work"))).toHaveAttribute("hidden");
    expect((await rowOf("Review the work"))).toHaveAttribute("hidden");
    // The stage's own row, and the stage's own detail toggle, are unaffected.
    expect(coordRow).not.toHaveAttribute("hidden");

    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    expect((await rowOf("Do the work"))).not.toHaveAttribute("hidden");
    expect((await rowOf("Review the work"))).not.toHaveAttribute("hidden");
  });

  it("collapses a nested parent independently, leaving the outer stage expanded (FS-16.A31)", async () => {
    taskLists["my-app"] = chain();
    renderPage("/tasks?project=my-app");
    const workerRow = await rowOf("Do the work");
    const toggle = within(workerRow).getByRole("button", { name: /Collapse tasks/ });
    fireEvent.click(toggle);
    expect(workerRow).not.toHaveAttribute("hidden");
    expect((await rowOf("Coordinate work"))).not.toHaveAttribute("hidden");
    expect((await rowOf("Review the work"))).toHaveAttribute("hidden");
  });

  it("keeps an inspected task visible through nested collapse and returns focus to the visible ancestor", async () => {
    taskLists["my-app"] = chain();
    renderPage("/tasks?project=my-app");
    const reviewerRow = await openTask("Review the work");
    const workerRow = await rowOf("Do the work");
    const workerToggle = within(workerRow).getByRole("button", { name: /Collapse tasks/ });
    const coordinatorToggle = within(await rowOf("Coordinate work")).getByRole("button", { name: /Collapse tasks/ });
    fireEvent.click(workerToggle);
    fireEvent.click(coordinatorToggle);
    // Reviewer is pinned by its open detail, so collapsing its parent does not hide it.
    expect(reviewerRow).not.toHaveAttribute("hidden");
    // Closing the detail releases the pin; the ancestor is still collapsed, so the
    // row now hides, and focus returns to the toggle that controls it (TS-08.R92).
    const reviewerButton = within(reviewerRow).getByRole("button", { name: /^Review the work/ });
    reviewerButton.focus();
    fireEvent.click(reviewerButton);
    expect(reviewerRow).toHaveAttribute("hidden");
    expect(workerRow).toHaveAttribute("hidden");
    expect(coordinatorToggle).toHaveFocus();
  });

  it("preserves a detail draft while its ancestor collapses, since the pinned row never unmounts (TS-08.R93)", async () => {
    taskLists["my-app"] = chain();
    renderPage("/tasks?project=my-app");
    const reviewerRow = await openTask("Review the work");
    fireEvent.change(within(reviewerRow).getByLabelText("Result summary"), { target: { value: "draft in progress" } });
    // Collapsing the ancestor while still inspecting reviewer does not reset or
    // unmount its open detail — the row is pinned visible throughout.
    const workerRow = await rowOf("Do the work");
    fireEvent.click(within(workerRow).getByRole("button", { name: /Collapse tasks/ }));
    expect(reviewerRow).not.toHaveAttribute("hidden");
    expect(within(reviewerRow).getByLabelText("Result summary")).toHaveValue("draft in progress");
  });

  it("reveals and focuses a prerequisite through multiple collapsed stages in one action", async () => {
    const [coordinator, worker, reviewer] = chain();
    const gatekeeper: WireTask = {
      ...byID("tk_r"), task_id: "tk_gate", display_name: "Gate release", arms: [
        { arm_id: "tk_gate_arm00", task_id: "tk_gate", kind: "work_result", source_kind: "task", source_id: "tk_reviewer", satisfying_outcomes: ["success"], state: "unsatisfied" },
      ],
    };
    taskLists["my-app"] = [coordinator, worker, reviewer, gatekeeper];
    renderPage("/tasks?project=my-app");
    const workerRow = await rowOf("Do the work");
    fireEvent.click(within(workerRow).getByRole("button", { name: /Collapse tasks/ }));
    fireEvent.click(within(await rowOf("Coordinate work")).getByRole("button", { name: /Collapse tasks/ }));
    const gateRow = await rowOf("Gate release");
    expect(within(gateRow).getByText(/hidden under a collapsed stage/)).toBeInTheDocument();
    fireEvent.click(within(gateRow).getByRole("button", { name: "Reveal" }));
    const reviewerRow = await rowOf("Review the work");
    expect(reviewerRow).not.toHaveAttribute("hidden");
    expect(within(await rowOf("Gate release")).queryByText(/hidden under a collapsed stage/)).not.toBeInTheDocument();
    await waitFor(() => expect(within(reviewerRow).getByRole("button", { name: /^Review the work/ })).toHaveFocus());
  });

  it("keeps a collapse choice across a refetch and a route remount in the same session (FS-16.R46)", async () => {
    taskLists["my-app"] = chain();
    const { client } = renderPage("/tasks?project=my-app");
    const workerRow = await rowOf("Do the work");
    fireEvent.click(within(workerRow).getByRole("button", { name: /Collapse tasks/ }));
    expect((await rowOf("Review the work"))).toHaveAttribute("hidden");
    await client.invalidateQueries({ queryKey: ["tasks", "my-app"] });
    expect((await rowOf("Review the work"))).toHaveAttribute("hidden");
    cleanup();
    renderPage("/tasks?project=my-app");
    expect((await rowOf("Review the work"))).toHaveAttribute("hidden");
  });
});

describe("Timed and recurring starts", () => {
  const schedulesSection = async () =>
    within((await screen.findByRole("heading", { name: "Schedules" })).closest("section") as HTMLElement);
  const scheduleRow = async (name: string) => (await screen.findByText(name)).closest("li") as HTMLElement;

  // FS-16.A40 — each schedule shows its rule in words, next and last
  // occurrence (with the created task's live state), and Run only on time; a
  // schedule that paused itself says why and counts as attention.
  it("shows schedules after the project's work and counts a self-paused one as attention", async () => {
    scheduleLists["my-app"] = wireSchedules();
    renderPage("/tasks?project=my-app");
    const section = await schedulesSection();
    expect(section.getByText("Every Sunday at 9:00 AM, 3 times")).toBeInTheDocument();
    const weekly = within(await scheduleRow("Weekly review"));
    expect(weekly.getByText(/· Running$/)).toBeInTheDocument();
    expect(weekly.getByRole("checkbox", { name: "Run only on time" })).toBeChecked();
    expect(weekly.getByRole("button", { name: "Pause" })).toBeInTheDocument();

    const paused = within(await scheduleRow("Daily standup notes"));
    expect(paused.getByText(/Paused: the target agent is archived/)).toBeInTheDocument();
    expect(paused.getByRole("button", { name: "Resume" })).toBeInTheDocument();
    expect(within(await scheduleRow("Quarter close")).getByText(/· missed$/)).toBeInTheDocument();
    // Two parked or interrupted tasks plus the self-paused schedule.
    expect(within(document.querySelector("[data-slot=\"toolbar\"]") as HTMLElement).getByText(/3 need attention/)).toBeInTheDocument();
  });

  // INV §7/§8: a failed schedule read beside a good task read is an error with retry, never empty or zero.
  it("reports a failed schedule read with retry instead of an empty list", async () => {
    scheduleLists["my-app"] = "error";
    renderPage("/tasks?project=my-app");
    expect(await screen.findByText("Implement API")).toBeInTheDocument();
    expect(await screen.findByText(/Schedules for My App could not be loaded/)).toBeInTheDocument();
    expect(screen.getByText(/\(some projects not loaded\)/)).toBeInTheDocument();
    scheduleLists["my-app"] = wireSchedules();
    fireEvent.click(within(screen.getByText(/Schedules for My App could not be loaded/).closest("p") as HTMLElement).getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("Daily standup notes")).toBeInTheDocument();
    expect(screen.queryByText(/could not be loaded/)).not.toBeInTheDocument();
  });

  it("keeps cached schedules and marks them stale when a refresh fails", async () => {
    scheduleLists["my-app"] = wireSchedules();
    const { client } = renderPage("/tasks?project=my-app");
    await screen.findByText("Daily standup notes");
    scheduleLists["my-app"] = "error";
    await client.invalidateQueries({ queryKey: ["schedules", "my-app"] });
    expect(await screen.findByText(/Refreshing failed; showing the last loaded schedules/)).toBeInTheDocument();
    expect(screen.getByText("Daily standup notes")).toBeInTheDocument();
  });

  it("pauses, toggles Run only on time without losing attachments, and confirms delete", async () => {
    scheduleLists["my-app"] = wireSchedules();
    renderPage("/tasks?project=my-app");
    const weekly = within(await scheduleRow("Weekly review"));
    fireEvent.click(weekly.getByRole("button", { name: "Pause" }));
    await waitFor(() => expect(lastRequest?.url).toBe("pause:sc_weekly"));

    const paused = within(await scheduleRow("Daily standup notes"));
    fireEvent.click(paused.getByRole("checkbox", { name: "Run only on time" }));
    await waitFor(() => expect(lastRequest?.url).toBe("edit:sc_paused"));
    expect(lastRequest?.body).toMatchObject({
      run_only_on_time: true, revision: 3, target_kind: "agent", target_agent_id: "ag_gone",
      attachments: [{ context_ref_id: "cx_notes", label: "Notes" }],
      rule: { frequency: "weekdays", times: ["09:00", "17:30"] },
    });

    fireEvent.click(weekly.getByRole("button", { name: "Delete…" }));
    expect(weekly.getByText("Tasks this schedule already created are kept.")).toBeInTheDocument();
    expect(weekly.getByRole("button", { name: "Delete schedule" })).toBeInTheDocument();
  });

  it("creates a weekly schedule that ends after three occurrences", async () => {
    renderPage("/tasks?project=my-app");
    // The required project choice exists once projects load.
    await screen.findByRole("heading", { name: "My App" });
    const form = within(screen.getByText("Create schedule", { selector: "summary" }).closest("details") as HTMLElement);
    fireEvent.change(form.getByLabelText("Name"), { target: { value: "Weekly review" } });
    fireEvent.change(form.getByLabelText("Instruction"), { target: { value: "review open work" } });
    fireEvent.change(form.getByLabelText("How often"), { target: { value: "weekly" } });
    fireEvent.click(form.getByLabelText("Sun"));
    fireEvent.change(form.getByLabelText("Times of day"), { target: { value: "09:00, 17:30" } });
    fireEvent.change(form.getByLabelText("Starting"), { target: { value: "2026-11-01" } });
    fireEvent.change(form.getByLabelText("Ends"), { target: { value: "count" } });
    fireEvent.change(form.getByLabelText("Occurrences"), { target: { value: "3" } });
    expect(form.getByRole("checkbox", { name: "Run only on time" })).toBeChecked();
    fireEvent.click(form.getByRole("button", { name: "Create schedule" }));
    await waitFor(() => expect(lastRequest?.url).toBe("create-schedule"));
    expect(lastRequest?.body).toMatchObject({
      project: "my-app", display_name: "Weekly review", target_kind: "launch", role: "impl", run_only_on_time: true,
      rule: { start_date: "2026-11-01", times: ["09:00", "17:30"], frequency: "weekly", weekdays: ["sun"], end_kind: "count", end_count: 3 },
    });
    expect(await form.findByText(/Created “Weekly review”: Every Sunday/)).toBeInTheDocument();
  });

  // FS-16.A40 — a one-time start sends the local wall time; Run only on time
  // appears only once a time is chosen and defaults on.
  it("creates a task that starts at a local time", async () => {
    renderPage("/tasks?project=my-app");
    await screen.findByRole("heading", { name: "My App" });
    const create = createForm();
    fireEvent.change(create.getByLabelText("Name"), { target: { value: "at half five" } });
    fireEvent.change(create.getByLabelText("Instruction"), { target: { value: "ship it" } });
    expect(create.queryByRole("checkbox", { name: "Run only on time" })).not.toBeInTheDocument();
    fireEvent.change(create.getByLabelText("Start at (optional)"), { target: { value: "2026-10-24T17:30" } });
    fireEvent.click(create.getByRole("checkbox", { name: "Run only on time" }));
    fireEvent.click(create.getByRole("button", { name: "Create task" }));
    await waitFor(() => expect(lastRequest?.url).toBe("create"));
    expect(lastRequest?.body).toMatchObject({ start_at: "2026-10-24T17:30", run_only_on_time: false });
  });
});

describe("task helpers", () => {
  // FS-02.A26 — attention is exactly parked and interrupted work.
  it("counts only parked and interrupted work as needing attention", () => {
    for (const state of ["dependency_failed", "interrupted"]) expect(needsAttention({ state } as never)).toBe(true);
    for (const state of ["armed", "ready", "starting", "running", "waiting", "finished"]) expect(needsAttention({ state } as never)).toBe(false);
  });
});
