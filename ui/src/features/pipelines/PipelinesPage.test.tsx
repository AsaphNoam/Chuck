import React from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { HttpResponse, http } from "msw";
import { setupServer } from "msw/node";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import { PipelineTemplatePage, PipelinesIndex, PipelinesLayout, RunsPage, TemplatesPage } from "./PipelinesPage";
import { PIPELINE_QUERY_KEYS } from "../../api/pipelines";

const template = {
  version: 2, title: "Delivery", orchestrator_role: "implementer", inputs: [],
  stages: [{ id: "work", title: "Work", objective: "Do the work", coordination: "standing", inputs: [], outputs: [] }],
};
const server = setupServer(
  http.get("/api/pipeline-proposals", () => HttpResponse.json({ pending: [], declined: [] })),
  http.get("/api/pipeline-runs", () => HttpResponse.json([], { headers: { "X-Total-Count": "0" } })),
  http.get("/api/pipelines", () => HttpResponse.json([{ id: "delivery", template, valid: true, diagnostics: [] }])),
  http.get("/api/roles", () => HttpResponse.json({ implementer: { title: "Implementer", system_prompt: "", skip_permissions: false } })),
  http.get("/api/projects", () => HttpResponse.json({ app: { title: "App", cwd: "/tmp/app", color: [1, 2, 3], add_dirs: [], context_prompt: "" } })),
  http.get("/api/backends", () => HttpResponse.json({ version: 2, backends: {} })),
  http.get("/api/config", () => HttpResponse.json({ default_project: "app" })),
);

beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => server.resetHandlers());
afterAll(() => server.close());

function renderPipelines(path: string, client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } })) {
  return render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[path]}><Routes>
    <Route path="/pipelines" element={<PipelinesLayout />}>
      <Route index element={<PipelinesIndex />} />
      <Route path="runs" element={<RunsPage />} />
      <Route path="templates" element={<TemplatesPage />} />
      <Route path="templates/:templateID" element={<PipelineTemplatePage />} />
      <Route path="runs/:runID" element={<div>Run route</div>} />
    </Route>
  </Routes></MemoryRouter></QueryClientProvider>);
}

describe("Pipelines routing", () => {
  // FS-14.A14/A19: the destination opens on Runs, each job owns its route, and
  // old selected-run links resolve to the addressable run page.
  it("separates Runs and Templates and reloads a template editor route", async () => {
    renderPipelines("/pipelines");
    expect(await screen.findByRole("heading", { name: "Runs", level: 2 })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("link", { name: "Templates" }));
    expect(await screen.findByRole("heading", { name: "Templates", level: 2 })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Start run" })).not.toBeInTheDocument();
    fireEvent.click(await screen.findByRole("link", { name: /Delivery/ }));
    expect(await screen.findByRole("heading", { name: "Delivery", level: 2 })).toBeInTheDocument();
    expect(screen.queryByText("Operational ledger")).not.toBeInTheDocument();
  });

  // FS-14.R36: with no runnable template, Start run is not a dead end that opens
  // a dialog which can never proceed.
  it("points a template-less home to Templates instead of an unusable start dialog", async () => {
    server.use(http.get("/api/pipelines", () => HttpResponse.json([])));
    renderPipelines("/pipelines/runs");

    expect(await screen.findByRole("heading", { name: "Runs", level: 2 })).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: "Start run" })).toBeDisabled());
    expect(screen.getByRole("link", { name: "Create one in Templates" })).toHaveAttribute("href", "/pipelines/templates");
  });

  it("redirects a legacy selected-run link to the run page", async () => {
    renderPipelines("/pipelines?run=run_legacy");
    expect(await screen.findByText("Run route")).toBeInTheDocument();
  });

  // FS-14.A18 (R42): while Runs is open, the switcher carries a count for each
  // kind, so the save_template proposal waiting on Templates is never hidden by
  // whichever sub-destination happens to be open.
  it("counts each pending proposal kind on the switcher while one destination is open", async () => {
    // A declined offer waits on nobody, so it never contributes to either count
    // (FS-14.R49).
    server.use(http.get("/api/pipeline-proposals", () => HttpResponse.json({
      pending: [
        { proposal_id: "pp_save", kind: "save_template", digest: "d1", created_at: "2026-09-04T09:00:00Z", payload: { id: "delivery", template } },
        {
          proposal_id: "pp_start", kind: "start_run", digest: "d2", created_at: "2026-09-04T09:00:00Z",
          payload: { request_id: "r1", template_id: "delivery", display_name: "Ship", project: "app", goal: "Ship it", inputs: {}, assignments: {} },
        },
      ],
      declined: [
        { proposal_id: "pp_old", kind: "save_template", digest: "d3", created_at: "2026-09-04T08:00:00Z", declined_at: "2026-09-04T09:30:00Z", payload: { id: "delivery", template } },
      ],
    })));
    // This file configures no global afterEach cleanup, so earlier cases leave
    // their trees mounted; every query below is scoped to this render's own nav.
    const { container } = renderPipelines("/pipelines/runs");
    const nav = within(container).getByRole("navigation", { name: "Pipeline destinations" });

    await waitFor(() => expect(within(nav).getByRole("link", { name: /^Runs/ }).textContent).toBe("Runs1"));
    expect(within(nav).getByRole("link", { name: /^Templates/ }).textContent).toBe("Templates1");
  });

  // FS-14.A19: a transport failure on a template deep link must not be
  // presented as confirmation that the template was deleted.
  it("distinguishes a failed template read from a deleted template", async () => {
    server.use(http.get("/api/pipelines", () => HttpResponse.json(
      { error: { code: "read_failed", message: "Template storage is unavailable" } },
      { status: 500 },
    )));
    renderPipelines("/pipelines/templates/delivery");

    expect(await screen.findByRole("heading", { name: "This template could not be loaded." })).toBeInTheDocument();
    expect(screen.getByText("Template storage is unavailable")).toBeInTheDocument();
    expect(screen.queryByText("This template is gone.")).not.toBeInTheDocument();
  });

  it("keeps an open template draft when the library refresh removes its record", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const { container } = renderPipelines("/pipelines/templates/delivery", client);
    const view = within(container);
    const instructions = await view.findByLabelText("Stage instructions");
    fireEvent.change(instructions, { target: { value: "Still editing this stage" } });
    server.use(http.get("/api/pipelines", () => HttpResponse.json([])));
    await act(async () => { await client.invalidateQueries({ queryKey: PIPELINE_QUERY_KEYS.templates }); });
    expect(await view.findByText(/This template was removed from the library/)).toBeInTheDocument();
    expect(view.getByLabelText("Stage instructions")).toHaveValue("Still editing this stage");
  });
});
