import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { HttpResponse, http } from "msw";
import { setupServer } from "msw/node";
import { afterAll, afterEach, beforeAll, expect, it } from "vitest";
import type { AgentState } from "../../api/types";
import { useAgentStore } from "../../store/agentStore";
import { RunBrowser, RunsLedger } from "./RunBrowser";
import { PIPELINE_QUERY_KEYS } from "../../api/pipelines";

const template = { version: 2, title: "Delivery", orchestrator_role: "implementer", inputs: [], stages: [{ id: "work", title: "Work", objective: "Do the work.", coordination: "standing", inputs: [], outputs: [] }] };
const controls = { continue: { eligible: false, reason: "" }, retry: { eligible: false, reason: "" }, replace: { eligible: false, reason: "" }, stop: { eligible: true, reason: "" }, repair_cleanup: { eligible: false, reason: "" } };
const run = {
  run_id: "run_1", template_id: "delivery", template_snapshot: template, display_name: "Ship", project: "app", goal: "Ship it", inputs: {}, assignments: { standing: { backend: "codex", model: "gpt-5.6-sol" } }, orchestrator: { backend: "codex", model: "gpt-5.6-sol" }, dedicated_assignments: {}, state: "running", revision: 4, pending_action: "dispatch_stage_task", current_stage_id: "work", current_task_id: "task_1", current_attempt_id: "", current_agent_id: "a_live", attention_reason: "", final_outcome: "", created_at: "2026-07-26T00:00:00Z", updated_at: "2026-07-26T00:00:00Z",
};
const stageTask = {
  task_id: "task_1", run_id: "run_1", stage_id: "work", stage_index: 0, attempt_number: 1, state: "running", assignment_text: "Do the work.", standing_owner: { agent_id: "a_live", name: "Standing", state: "busy", route: "live", runtime: { backend: "codex", model: "gpt-5.6-sol" } }, work: [], created_at: "2026-07-26T00:00:00Z", updated_at: "2026-07-26T00:00:00Z",
};
const detail = { run, template, inputs: {}, assignments: run.assignments, orchestrator: run.orchestrator, dedicated_assignments: {}, stage_tasks: [stageTask], attempts: [], values: [], diagnostics: [], controls };
const server = setupServer(
  http.get("/api/pipeline-runs", () => HttpResponse.json([])),
  http.get("/api/pipeline-runs/run_1", () => HttpResponse.json(detail)),
  http.get("/api/projects", () => HttpResponse.json({ app: { title: "App Project" } })),
);

beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => { cleanup(); server.resetHandlers(); });
afterAll(() => server.close());

function renderRun() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
  return render(<QueryClientProvider client={client}><MemoryRouter><RunBrowser selectedID="run_1" /></MemoryRouter></QueryClientProvider>);
}

it("shows a cancelled run with no standing owner from persisted detail", async () => {
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({
    ...detail,
    run: { ...run, state: "stopped", final_outcome: "cancelled", current_agent_id: "" },
    stage_tasks: [{ ...stageTask, state: "finished", result: { outcome: "cancelled", summary: "" }, standing_owner: {
      ...stageTask.standing_owner, agent_id: "", name: "", state: "unknown", route: "unavailable",
    } }],
  })));
  renderRun();
  expect(await screen.findByText("No owner started this attempt")).toBeVisible();
  expect(screen.queryByText("Starting")).not.toBeInTheDocument();
});

// FS-14.R38: details read as prose; a manifest opens the scoped read-only reader.
it("reads result details and opens a manifest without leaving the run", async () => {
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({ ...detail, stage_tasks: [{ ...stageTask,
    result: { outcome: "success", summary: "Finished", details: "Checked the build.\nReady for review.", outputs: { manifest: "reports/manifest.txt", note: "All checks passed" } },
  }] })));
  server.use(http.get("/api/sessions/a_live/file", ({ request }) => {
    expect(new URL(request.url).searchParams.get("path")).toBe("reports/manifest.txt");
    return HttpResponse.json({ path: "reports/manifest.txt", content: "Delivered artifact", language: "text" });
  }));
  renderRun();
  expect((await screen.findByText("Checked the build. Ready for review.")).tagName).toBe("P");
  fireEvent.click(screen.getByRole("button", { name: "reports/manifest.txt" }));
  const modal = await screen.findByRole("dialog", { name: "Output manifest" });
  expect(await within(modal).findByText("Delivered artifact")).toBeInTheDocument();
  expect(within(modal).queryByRole("textbox")).not.toBeInTheDocument();
  fireEvent.keyDown(modal, { key: "Escape" });
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  expect(screen.getByRole("button", { name: "reports/manifest.txt" })).toHaveFocus();
});

// FS-14.R38 (PIPELINE-RESULT-1): only an output named as a manifest is a path, and
// that path reaches the reader byte-for-byte. `#`, `?`, brackets and a `:12`
// suffix are ordinary filename characters, not URL parts or line citations.
it.each([
  ["manifest", "[manifest].txt"],
  ["output-manifest", "reports/output#2.txt"],
  ["delivery-manifest-file", "reports/output?2.txt"],
  ["manifest-path", "notes/report.md:12"],
  ["review-manifest-path", "reports/a b.txt"],
  ["manifest", "{draft} manifest.txt"],
])("opens output %s at the literal path %s", async (name, path) => {
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({ ...detail, stage_tasks: [{ ...stageTask,
    result: { outcome: "success", summary: "Finished", outputs: { [name]: path } },
  }] })));
  const requested: string[] = [];
  server.use(http.get("/api/sessions/a_live/file", ({ request }) => {
    requested.push(new URL(request.url).searchParams.get("path") ?? "");
    return HttpResponse.json({ path, content: "Delivered artifact", language: "text" });
  }));
  renderRun();
  fireEvent.click(await screen.findByRole("button", { name: path }));
  const modal = await screen.findByRole("dialog", { name: "Output manifest" });
  expect(await within(modal).findByText("Delivered artifact")).toBeInTheDocument();
  expect(requested).toEqual([path]);
});

it("keeps manifest-related prose and ownerless paths as text", async () => {
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({ ...detail, stage_tasks: [
    { ...stageTask, result: { outcome: "success", summary: "Finished", outputs: {
      "manifest-summary": "The manifest lists three reports.",
      "manifests-checked": "reports/manifest.txt",
      manifest: " reports/padded.txt",
    } } },
    { ...stageTask, task_id: "task_0", attempt_number: 0, standing_owner: { ...stageTask.standing_owner, agent_id: "" }, result: { outcome: "success", summary: "Earlier", outputs: { manifest: "reports/ownerless.txt" } } },
  ] })));
  renderRun();
  for (const text of ["The manifest lists three reports.", "reports/manifest.txt", "reports/padded.txt", "reports/ownerless.txt"]) {
    expect((await screen.findByText(text)).tagName).toBe("P");
  }
  expect(screen.queryByRole("button", { name: /reports\// })).not.toBeInTheDocument();
});

it("renders only durable stage-task provenance", async () => {
  renderRun();
  // The owner strip and the attempt's stage-agent card both name the owner.
  expect(await screen.findAllByText("Standing")).toHaveLength(2);
  expect(screen.getByText("1 task")).toBeInTheDocument();
});

it("groups output recovery with its retry, room route and stop while retaining the server rationale", async () => {
  // The projection owns the reason and limit; the attention text is opaque (ARCH-POST028-18).
  const attention = "output acceptance failed";
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({
    ...detail,
    run: { ...run, state: "paused", pending_action: "accept_room_output", attention_reason: attention },
    stage_tasks: [{ ...stageTask, state: "interrupted", attention_reason: attention, execution_kind: "think_tank", output_refusal: { code: "synthesis_too_large", output: "decision", limit: 64000 }, room: { room_id: "room_1", run_id: "run_1", stage_id: "work", phase: "ended", judge_status: "completed", source_entry_seq: 0 } }],
    controls: { ...controls, retry: { eligible: true, reason: "Retry checks the same published synthesis again." } },
  })));
  renderRun();
  const panel = await screen.findByRole("region", { name: "Run needs attention" });
  expect(within(panel).getByRole("heading", { name: "Synthesis exceeds the output limit" })).toBeInTheDocument();
  expect(within(panel).getByText(/64,000-character limit\. Retry checks the same published synthesis again\./)).toBeInTheDocument();
  expect(within(panel).getByRole("button", { name: "Retry output acceptance" })).toBeEnabled();
  expect(within(panel).getByRole("link", { name: "Open Think Tank" })).toHaveAttribute("href", "/think-tank/room_1");
  fireEvent.click(within(panel).getByRole("button", { name: "Stop run" }));
  expect(await screen.findByRole("dialog", { name: "Stop this run?" })).toBeInTheDocument();
});

it("does not infer an output limit from attention prose without the projected refusal", async () => {
  const attention = "output acceptance failed: output decision: the synthesis is empty";
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({
    ...detail,
    run: { ...run, state: "paused", pending_action: "accept_room_output", attention_reason: attention },
    stage_tasks: [{ ...stageTask, state: "interrupted", attention_reason: attention, execution_kind: "think_tank", output_refusal: { code: "synthesis_empty", output: "decision" }, room: { room_id: "room_1", run_id: "run_1", stage_id: "work", phase: "ended", judge_status: "completed", source_entry_seq: 0 } }],
    controls: { ...controls, retry: { eligible: true, reason: "Retry checks the same published synthesis again." } },
  })));
  renderRun();
  const panel = await screen.findByRole("region", { name: "Run needs attention" });
  expect(within(panel).queryByRole("heading", { name: "Synthesis exceeds the output limit" })).not.toBeInTheDocument();
  expect(within(panel).queryByText(/character limit/)).not.toBeInTheDocument();
});

it("shows a room setup hold once above the timeline and retains its stage detail", async () => {
  const hold = "Setup failed for Debate · con: provider unavailable.";
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({
    ...detail,
    run: { ...run, state: "paused", attention_reason: `Think Tank needs attention: ${hold}` },
    stage_tasks: [{ ...stageTask, state: "interrupted", attention_reason: hold, execution_kind: "think_tank", room: { room_id: "room_1", run_id: "run_1", stage_id: "work", phase: "setup", judge_status: "waiting", source_entry_seq: 0 } }],
  })));
  renderRun();
  const panel = await screen.findByRole("region", { name: "Run needs attention" });
  expect(within(panel).getByRole("heading", { name: `Think Tank needs attention: ${hold}` })).toBeInTheDocument();
  expect(screen.getAllByText(hold, { exact: false })).toHaveLength(2);
});

it("gives Repair cleanup priority when it is the only recovery action", async () => {
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({
    ...detail,
    run: { ...run, state: "finishing", pending_action: "release_stage_task", attention_reason: "cleanup_failed" },
    controls: { ...controls, repair_cleanup: { eligible: true, reason: "Retries only the retained cleanup effects." } },
  })));
  renderRun();
  const panel = await screen.findByRole("region", { name: "Run needs attention" });
  expect(within(panel).getByRole("button", { name: "Repair cleanup" })).toHaveClass("ad-button-primary");
  expect(within(panel).getByRole("button", { name: "Stop run" })).not.toHaveClass("ad-button-primary");
});

// FS-14.R79/A46: position, next stage and attempt titles come from the frozen
// template; no setup or value panel competes with the timeline.
const threeStages = { ...template, stages: [
  { id: "spec", title: "Write spec", objective: "", coordination: "standing", inputs: [], outputs: [] },
  { id: "work", title: "Implement", objective: "", coordination: "standing", inputs: [], outputs: [] },
  { id: "review", title: "Correctness review", objective: "", coordination: "standing", inputs: [], outputs: [] },
] };

it("names stage position, the next stage, and human attempt titles without setup or value panels", async () => {
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({ ...detail, template: threeStages, values: [{ run_id: "run_1", name: "plan", value: "long value", source_kind: "stage_output", source_attempt_id: "att_1", updated_at: "2026-07-26T00:00:00Z" }] })));
  server.use(http.get("/api/projects", () => HttpResponse.json({ app: { title: "App Project" } })));
  const { container } = renderRun();
  expect(await screen.findByText("Stage 2 of 3")).toBeInTheDocument();
  expect(screen.getByText("Usual next: Correctness review")).toBeInTheDocument();
  expect(await screen.findByText("App Project · Delivery")).toBeInTheDocument();
  expect(screen.getAllByText("Implement")).toHaveLength(2);
  expect(container.querySelector('[data-slot="setup"], [data-slot="values"]')).toBeNull();
  expect(screen.queryByText("Named values")).toBeNull();
  expect(screen.queryByText("long value")).toBeNull();
});

it("shows no next stage once the run is finished and falls back to a neutral label for an unmatched stage", async () => {
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({ ...detail, template: threeStages, run: { ...run, state: "completed", current_stage_id: "gone" }, stage_tasks: [{ ...stageTask, stage_id: "gone", state: "finished" }] })));
  renderRun();
  expect(await screen.findByText("Final position")).toBeInTheDocument();
  expect(screen.getAllByText("Stage unavailable")).toHaveLength(2);
  expect(screen.queryByText("gone")).toBeNull();
  expect(screen.queryByText(/^Stage \d+ of/)).toBeNull();
  expect(screen.queryByText(/^Usual next:/)).toBeNull();
});

// CONFIG-3, FS-02.R69: the projection leaves a deleted owner's or coordinator's name
// empty; the owner strip and stage card show the shared label, never the ID.
it("labels a deleted owner and coordinator as unavailable without showing their IDs", async () => {
  const gone = { agent_id: "a_deleted_owner", name: "", state: "unknown", route: "unavailable" };
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({ ...detail, stage_tasks: [{ ...stageTask, standing_owner: gone, coordinator: { ...gone, task_id: "task_c", agent_id: "a_deleted_coordinator" } }] })));
  renderRun();
  // Owner strip, coordinator strip, and the attempt's non-linking stage-agent card.
  expect(await screen.findAllByText("Unavailable agent")).toHaveLength(3);
  expect(screen.getAllByText("Unavailable agent").every((node) => node.closest("a") === null)).toBe(true);
  expect(screen.getByText(/^Unavailable agent · step 1/)).toBeInTheDocument();
  expect(screen.queryByText(/a_deleted/)).toBeNull();
});

it("resumes a paused run without invented text, offering optional instructions", async () => {
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({ ...detail, run: { ...run, state: "paused", attention_reason: "recovery_exhausted", recovery_rounds_used: 3, recovery_limit: 3 }, stage_tasks: [{ ...stageTask, state: "finished", result: { outcome: "failure", summary: "Tests fail", details: "", checks: "", outputs: {} } }], controls: { ...controls, continue: { eligible: true, reason: "Resumes the run with a fresh recovery allowance; instructions are optional." } } })));
  renderRun();
  expect(await screen.findByRole("button", { name: "Resume run" })).toBeEnabled();
  expect(screen.getByText("Instructions (optional)")).toBeInTheDocument();
  expect(screen.getByText("Automatic recovery 3 of 3")).toBeInTheDocument();
});

it("shows the owner's question and requires an answer", async () => {
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({ ...detail, run: { ...run, state: "paused", attention_reason: "needs_input", pause_question: "Postgres or SQLite?" }, stage_tasks: [{ ...stageTask, state: "finished", result: { outcome: "blocked", summary: "Need a decision", details: "", checks: "", outputs: {} }, decision: { action: "needs_input", question: "Postgres or SQLite?", reason: "spec allows both" } }], controls: { ...controls, continue: { eligible: true, reason: "Answers the run's question; an answer is required." } } })));
  renderRun();
  expect(await screen.findByRole("button", { name: "Send answer" })).toBeDisabled();
  expect(screen.getAllByText(/Postgres or SQLite\?/).length).toBeGreaterThan(0);
  fireEvent.change(screen.getByRole("textbox"), { target: { value: "SQLite" } });
  expect(screen.getByRole("button", { name: "Send answer" })).toBeEnabled();
});

it("offers Resume for a retained controller action without showing instructions", async () => {
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({
    ...detail,
    run: { ...run, state: "paused", pending_action: "activate_replacement", attention_reason: "controller_recovery_failed" },
    controls: { ...controls, continue: { eligible: true, requires_empty_input: true } },
  })));
  renderRun();
  expect(await screen.findByRole("button", { name: "Resume run" })).toBeEnabled();
  expect(screen.queryByRole("textbox", { name: "Instructions (optional)" })).toBeNull();
});

it("offers Retry and explains why a restart-paused stage cannot be opened", async () => {
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({
    ...detail,
    run: { ...run, state: "paused", pending_action: "", attention_reason: "restart_interrupted" },
    stage_tasks: [{ ...stageTask, state: "interrupted" }],
    controls: { ...controls, retry: { eligible: true, reason: "Retries the interrupted assignment on the same standing owner." } },
  })));
  renderRun();
  expect(await screen.findByRole("button", { name: "Retry stage" })).toBeEnabled();
  expect(screen.queryByRole("link", { name: "Open agent" })).toBeNull();
  expect(screen.getByText("Chuck restarted while the stage agent was working.")).toBeInTheDocument();
  expect(screen.getByText("Chuck stopped the stage agent when it restarted, so its chat can no longer report against this run.")).toBeInTheDocument();
  expect(screen.getByText("Retries the interrupted assignment on the same standing owner.")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Resume run" })).toBeNull();
});

// FS-14.R48/A26: any pause over an interrupted stage assignment withholds Open
// agent, whatever the recorded reason, and names every route that works.
it("withholds Open agent for an interrupted non-reporting owner and names Resume and Retry", async () => {
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({
    ...detail,
    run: { ...run, state: "paused", pending_action: "", attention_reason: "owner_not_reporting" },
    stage_tasks: [{ ...stageTask, state: "interrupted" }],
    controls: { ...controls, continue: { eligible: true, reason: "Resumes the interrupted owner." }, retry: { eligible: true, reason: "Retries the interrupted assignment on the same standing owner." } },
  })));
  renderRun();
  expect(await screen.findByRole("button", { name: "Resume run" })).toBeEnabled();
  expect(screen.queryByRole("link", { name: "Open agent" })).toBeNull();
  expect(screen.getByText("The stage agent ended several turns without reporting a result.")).toBeInTheDocument();
  expect(screen.getByText(/no longer working on this stage, so its chat can no longer report against this run\./)).toBeInTheDocument();
  expect(screen.getByText("Resumes the interrupted owner.")).toBeInTheDocument();
  expect(screen.getByText("Retries the interrupted assignment on the same standing owner.")).toBeInTheDocument();
  expect(screen.queryByText(/owner not reporting/)).toBeNull();
});

it("keeps Open agent for a paused run whose stage agent is still assigned", async () => {
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({
    ...detail,
    run: { ...run, state: "paused", pending_action: "", attention_reason: "needs_input", pause_question: "Which?" },
    stage_tasks: [{ ...stageTask, state: "finished", result: { outcome: "blocked", summary: "", details: "", checks: "", outputs: {} } }],
  })));
  renderRun();
  expect(await screen.findByRole("link", { name: "Open agent" })).toBeInTheDocument();
});

it("asks before stopping a run or deleting its record", async () => {
  const posts: string[] = [];
  server.use(http.post("/api/pipeline-runs/run_1/stop", () => { posts.push("stop"); return HttpResponse.json({ error: { code: "conflict", message: "stale" } }, { status: 409 }); }));
  renderRun();
  fireEvent.click(await screen.findByRole("button", { name: "Stop run" }));
  expect(screen.getByRole("dialog", { name: "Stop this run?" })).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(posts).toEqual([]);
  fireEvent.click(screen.getByRole("button", { name: "Stop run" }));
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Stop run" }));
  await waitFor(() => expect(posts).toEqual(["stop"]));
  cleanup();

  const deletes: string[] = [];
  server.use(
    http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({ ...detail, run: { ...run, state: "stopped", final_outcome: "cancelled" } })),
    http.delete("/api/pipeline-runs/run_1", () => { deletes.push("delete"); return new HttpResponse(null, { status: 204 }); }),
  );
  renderRun();
  fireEvent.click(await screen.findByRole("button", { name: "Delete run record" }));
  expect(screen.getByText(/agents, transcripts and tasks are kept/)).toBeInTheDocument();
  expect(deletes).toEqual([]);
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Delete run record" }));
  await waitFor(() => expect(deletes).toEqual(["delete"]));
});

it.each(["success", "cancelled"])("hides cached %s controls when a revisited run is gone", async (outcome) => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const completed = { ...detail, run: { ...run, state: outcome === "success" ? "completed" : "stopped", final_outcome: outcome } };
  client.setQueryData(PIPELINE_QUERY_KEYS.run("run_1"), completed);
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({ error: { code: "not_found", message: "Missing run" } }, { status: 404 })));
  render(<QueryClientProvider client={client}><MemoryRouter><RunBrowser selectedID="run_1" /></MemoryRouter></QueryClientProvider>);
  expect(await screen.findByText("This run is gone.")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Delete run record" })).not.toBeInTheDocument();
  expect(screen.queryByText("Ship it")).not.toBeInTheDocument();
});

it("surfaces retained stage cleanup and its repair action", async () => {
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({
    ...detail,
    run: { ...run, state: "finishing", pending_action: "release_stage_task" },
    stage_tasks: [{ ...stageTask, state: "finished", cleanup: { state: "release_needs_attention", reason: "permission denied stopping the runtime" } }],
    controls: { ...controls, repair_cleanup: { eligible: true, reason: "Retries only the retained cleanup effects." } },
  })));
  renderRun();
  expect(await screen.findByText((_, element) => element?.tagName === "P" && element.textContent === "Cleanup: release needs attention · permission denied stopping the runtime")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Repair cleanup" })).toBeInTheDocument();
});

// FS-14.R39/A17/A23: stage-work cards open the live chat or archived transcript;
// an unidentified agent stays an honest non-linking card, and a live update
// re-routes a card in place.
it("links stage-work cards to their agents by live or archive route", async () => {
  const work = [
    { task_id: "w1", display_name: "Builder", state: "running", agent_id: "a_run", agent_name: "Ada", route: "live" },
    { task_id: "w2", display_name: "Reviewer", state: "finished", agent_id: "a_done", agent_name: "Grace", route: "archive" },
    { task_id: "w3", display_name: "Lost", state: "running", agent_id: "", route: "unavailable" },
  ];
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({ ...detail, stage_tasks: [{ ...stageTask, work }] })));
  useAgentStore.setState({ agents: {} });
  renderRun();
  expect((await screen.findByRole("link", { name: /Builder/ })).getAttribute("href")).toBe("/agent/a_run");
  expect(screen.getByRole("link", { name: /Reviewer/ }).getAttribute("href")).toBe("/archive/a_done");
  expect(screen.getByText("Lost").closest("a")).toBeNull();
  // Each delegated card names the agent its task was assigned to (FS-14.R39).
  expect(screen.getByRole("link", { name: /Builder/ })).toHaveTextContent("assigned to Ada · running");
  expect(screen.getByRole("link", { name: /Reviewer/ })).toHaveTextContent("assigned to Grace · finished");
  expect(screen.getByText("Lost").closest(".pipeline-agent-card")).toHaveTextContent("assigned to Unassigned · running");
  act(() => useAgentStore.getState().applyStateUpdate({ agent_id: "a_run", name: "Ada renamed", running: false } as AgentState));
  expect(screen.getByRole("link", { name: /Builder/ }).getAttribute("href")).toBe("/archive/a_run");
  expect(screen.getByRole("link", { name: /Builder/ })).toHaveTextContent("assigned to Ada renamed · running");
});

// FS-14.R39/A17: each attempt carries its own stage-agent card, so a replaced
// owner stays reachable from its attempt; delegation is followed one hop.
it("keeps each attempt's stage agent card after Replace and shows one card per delegated task", async () => {
  const replaced = { ...stageTask, state: "cancelled", standing_owner: { agent_id: "a_old", name: "First owner", state: "stopped", route: "archive", runtime: stageTask.standing_owner.runtime }, work: [
    { task_id: "w1", display_name: "Builder", state: "running", agent_id: "a_build", route: "live" },
    { task_id: "w2", display_name: "Reviewer", state: "finished", agent_id: "a_review", route: "archive", children: [{ task_id: "w3", display_name: "Grandchild", state: "running", agent_id: "a_grand", route: "live" }] },
  ] };
  const current = { ...stageTask, task_id: "task_2", attempt_number: 2, standing_owner: { ...stageTask.standing_owner, agent_id: "a_new", name: "Second owner" } };
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({ ...detail, run: { ...run, current_task_id: "task_2", current_agent_id: "a_new" }, stage_tasks: [replaced, current] })));
  useAgentStore.setState({ agents: {} });
  const { container } = renderRun();
  expect((await screen.findByRole("link", { name: /First owner/ })).getAttribute("href")).toBe("/archive/a_old");
  expect(screen.getByRole("link", { name: /Second owner/ }).getAttribute("href")).toBe("/agent/a_new");
  const [first, second] = Array.from(container.querySelectorAll('[data-slot="attempt"]'));
  expect(Array.from(first.querySelectorAll(".pipeline-agent-card")).map((card) => card.querySelector("strong")?.textContent)).toEqual(["First owner", "Builder", "Reviewer"]);
  expect(Array.from(second.querySelectorAll(".pipeline-agent-card")).map((card) => card.querySelector("strong")?.textContent)).toEqual(["Second owner"]);
  expect(screen.queryByText("Grandchild")).toBeNull();
});

it("loads retained run pages to an exact complete-history state", async () => {
  const retained = Array.from({ length: 51 }, (_, index) => ({ run_id: `run_${index}`, template_id: "delivery", display_name: `Run ${index + 1}`, project: index === 0 ? "gone" : "app", state: "completed", revision: 1, pending_action: "", current_stage_id: "work", current_stage_title: "Work", current_agent_id: "", attention_reason: "", final_outcome: "success", updated_at: new Date(Date.UTC(2026, 6, 26, 0, 0, 51 - index)).toISOString(), diagnostics: [] }));
  Object.assign(retained[0], { current_stage_id: "stage-opaque", current_stage_title: "stage-opaque", diagnostics: [{ field: "current_stage_title", code: "frozen_stage_title_unavailable", message: "frozen template snapshot has no current stage title" }] });
  server.use(http.get("/api/pipeline-runs", ({ request }) => { const url = new URL(request.url); const offset = Number(url.searchParams.get("offset") ?? 0); const limit = Number(url.searchParams.get("limit") ?? 50); return HttpResponse.json(retained.slice(offset, offset + limit), { headers: { "X-Total-Count": "51" } }); }));
  const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
  render(<QueryClientProvider client={client}><MemoryRouter><RunsLedger /></MemoryRouter></QueryClientProvider>);
  expect(await screen.findByText("50 of 51 retained runs")).toBeInTheDocument();
  // FS-02.R69: configured titles render; a removed project reads neutrally, never as its id.
  expect(await screen.findAllByText("App Project")).toHaveLength(49);
  expect(screen.getByText("Unavailable project")).toBeInTheDocument();
  expect(screen.queryByText("gone")).toBeNull();
  expect(screen.getByText("Stage unavailable")).toBeInTheDocument();
  expect(screen.queryByText("stage-opaque")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "More runs" }));
  expect(await screen.findByText("51 of 51 retained runs")).toBeInTheDocument();
});
import React from "react";

it("shows the older successful visit a complete decision cites as evidence and labels decision-only visits", async () => {
  const two = { ...template, stages: [...template.stages, { id: "review", title: "Review", objective: "Review.", coordination: "standing", inputs: [], outputs: [] }] };
  const visit = (id: string, stage: string, index: number, seq: number, outcome: string, extra = {}) => ({ ...stageTask, task_id: id, stage_id: stage, stage_index: index, visit_sequence: seq, state: "finished", result: { outcome, summary: `${id} ${outcome}`, details: "", checks: "", outputs: {} }, ...extra });
  server.use(http.get("/api/pipeline-runs/run_1", () => HttpResponse.json({ ...detail, template: two, run: { ...run, state: "completed", current_stage_id: "review", current_task_id: "t4" }, stage_tasks: [
    visit("t1", "work", 0, 1, "success"), visit("t2", "review", 1, 2, "failure"), visit("t3", "work", 0, 3, "failure"),
    visit("t4", "review", 1, 4, "success", { decision: { action: "complete", reason: "Work v1 verified", required_checks: { work: "t1" } } }),
    visit("t5", "review", 1, 5, "success", { decision_source_task_id: "t4", decision: { action: "complete", reason: "Confirmed" } }),
  ] })));
  renderRun();
  const link = await screen.findByRole("link", { name: "Visit 1" });
  expect(link.getAttribute("href")).toBe("#visit-t1");
  expect(link.parentElement?.textContent).toBe("Work → Visit 1");
  expect(screen.getByText("Decision about room result, visit 4")).toBeInTheDocument();
});
