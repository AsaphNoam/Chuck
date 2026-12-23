import React from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { createMemoryRouter, MemoryRouter, RouterProvider } from "react-router-dom";
import { HttpResponse, http } from "msw";
import { setupServer } from "msw/node";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import type { PipelineTemplate } from "../../schemas/pipeline";
import { asPipelineProposal } from "./proposalSummary";
import { TemplateEditor } from "./TemplateEditor";

const stages = Array.from({ length: 32 }, (_, index) => ({
  id: `stage-${index + 1}`, title: `Stage ${index + 1}`, objective: `Instruction ${index + 1}`,
  coordination: "standing" as const, inputs: [], outputs: [],
}));
const template: PipelineTemplate = { version: 2, title: "Maximum delivery", orchestrator_role: "implementer", inputs: [], stages };
const server = setupServer(
  http.get("/api/pipelines", () => HttpResponse.json([{ id: "maximum", template, valid: true, diagnostics: [] }])),
  http.get("/api/roles", () => HttpResponse.json({ implementer: { title: "Implementer", system_prompt: "", skip_permissions: false } })),
);

beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => { cleanup(); server.resetHandlers(); });
afterAll(() => server.close());

describe("TemplateEditor focused workspace", () => {
  it.each(["new", "maximum"])("asks before leaving edits to the %s template", async (id) => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const list = "/pipelines/templates";
    const router = createMemoryRouter([
      { path: list, element: <p>Template library</p> },
      { path: list + "/:id", element: <TemplateEditor seed={id === "maximum" ? { id, template } : undefined} /> },
    ], { initialEntries: [list, list + "/" + id] });
    render(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>);
    fireEvent.change(screen.getByLabelText("Template name"), { target: { value: "Unsaved template" } });
    fireEvent.change(screen.getByLabelText("Stage instructions"), { target: { value: "Keep these instructions" } });
    fireEvent.click(screen.getByRole("link", { name: /All templates/ }));
    const prompt = await screen.findByRole("dialog", { name: "Leave unsaved template edits?" });
    fireEvent.click(within(prompt).getByRole("button", { name: "Cancel" }));
    expect(screen.getByLabelText("Template name")).toHaveValue("Unsaved template");
    expect(screen.getByLabelText("Stage instructions")).toHaveValue("Keep these instructions");
    await act(async () => { await router.navigate(-1); });
    fireEvent.click(await screen.findByRole("button", { name: "Discard edits" }));
    expect(await screen.findByText("Template library")).toBeInTheDocument();
  });
  it("displays the listed save payload without adding form defaults", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    const listed = {
      proposal_id: "pp_save", digest: "digest-save", created_at: "2026-09-26T00:00:00Z", kind: "save_template",
      payload: { id: "maximum", template },
    };
    const proposal = asPipelineProposal(listed);
    if (proposal?.kind !== "save_template") throw new Error("Expected a save proposal");
    render(<QueryClientProvider client={client}><MemoryRouter><TemplateEditor seed={{ ...proposal.payload, proposal }} /></MemoryRouter></QueryClientProvider>);

    const disclosure = await screen.findByText("Exact Chucky proposal");
    fireEvent.click(disclosure);
    expect(JSON.parse(disclosure.parentElement!.querySelector("pre")!.textContent!)).toEqual(listed.payload);
  });

  // FS-14.A20: a maximum-shape template mounts one selected stage form rather
  // than 32 full forms, while local edits survive stage navigation.
  it("edits one selected stage at a time and preserves its unsaved draft", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    const { container } = render(<QueryClientProvider client={client}><MemoryRouter><TemplateEditor seed={{ id: "maximum", template }} /></MemoryRouter></QueryClientProvider>);
    await screen.findByText("Stage 32");
    expect(container.querySelectorAll(".pipeline-stage-card")).toHaveLength(1);
    const title = screen.getByLabelText("Stage name");
    fireEvent.change(title, { target: { value: "work" } });
    fireEvent.click(screen.getByRole("button", { name: /Stage 32/ }));
    expect(container.querySelectorAll(".pipeline-stage-card")).toHaveLength(1);
    expect(screen.getByDisplayValue("Instruction 32")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /1 work/ }));
    expect(screen.getByLabelText("Stage name")).toHaveValue("work");
  });

  // FS-14.R81: switching one stage to Think Tank seeds a two-participant room
  // and judge, and switching back drops only that stage's room config.
  it("switches a stage to Think Tank and back without touching other stages", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(<QueryClientProvider client={client}><MemoryRouter><TemplateEditor seed={{ id: "maximum", template }} /></MemoryRouter></QueryClientProvider>);
    await screen.findByText("Stage 32");
    fireEvent.click(screen.getByText("Coordination", { selector: "summary" }));
    fireEvent.click(screen.getByRole("radio", { name: "Think Tank" }));
    expect(screen.getAllByLabelText(/Participant \d role/)).toHaveLength(2);
    expect(screen.queryByLabelText("Participant id")).not.toBeInTheDocument();
    expect(screen.getByLabelText("Judge role")).toHaveValue("implementer");
    expect(screen.getByText("Think Tank · 2 participants")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Add participant" }));
    expect(screen.getAllByLabelText(/Participant \d role/)).toHaveLength(3);
    fireEvent.click(screen.getByRole("radio", { name: "Standing owner" }));
    expect(screen.queryByLabelText(/Participant \d role/)).not.toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "Standing owner" })).toBeChecked();
  });

  // FS-14.A53: shared orchestrator instructions are entered once, saved
  // exactly, and a refused oversized value names the field and keeps the draft.
  it("saves shared orchestrator instructions exactly and keeps a refused draft", async () => {
    const guidance = "  Name branches by stage id.\nGroup agents by stage.  ";
    const saved: PipelineTemplate[] = [];
    server.use(http.put("/api/pipelines/maximum", async ({ request }) => {
      const body = await request.json() as PipelineTemplate;
      saved.push(body);
      if (saved.length > 1) {
        return HttpResponse.json({ error: { code: "validation", message: "invalid template", details: { diagnostics: [{ field: "orchestrator_instructions", code: "too_long", message: "must be at most 16000 characters" }] } } }, { status: 422 });
      }
      return HttpResponse.json({ id: "maximum", template: body, valid: true, diagnostics: [] });
    }));
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(<QueryClientProvider client={client}><MemoryRouter><TemplateEditor seed={{ id: "maximum", template }} /></MemoryRouter></QueryClientProvider>);
    await screen.findByText("Stage 32");
    fireEvent.click(screen.getByText("Orchestration", { selector: "summary" }));
    const field = screen.getByLabelText("Shared orchestrator instructions");
    fireEvent.change(field, { target: { value: guidance } });
    fireEvent.click(screen.getByRole("button", { name: "Save template" }));
    await screen.findByText("Template saved.");
    expect(saved[0].orchestrator_instructions).toBe(guidance);
    expect(saved[0].stages.every((stage) => !stage.objective.includes("Name branches"))).toBe(true);
    expect(screen.getByLabelText("Shared orchestrator instructions")).toHaveValue(guidance);

    const oversized = "x".repeat(16001);
    fireEvent.change(screen.getByLabelText("Shared orchestrator instructions"), { target: { value: oversized } });
    fireEvent.click(screen.getByText("Orchestration", { selector: "summary" }));
    fireEvent.click(screen.getByRole("button", { name: "Save template" }));
    expect(await screen.findByText("Shared orchestrator instructions", { selector: "strong" })).toBeInTheDocument();
    expect(screen.getByLabelText("Shared orchestrator instructions")).toHaveFocus();
    expect(screen.getByLabelText("Shared orchestrator instructions")).toHaveValue(oversized);
  });

  it("serializes a named handoff with fixed stage and value keys after renaming its producer", async () => {
    const requests: Array<{ id: string; template: PipelineTemplate }> = [];
    server.use(http.post("/api/pipelines", async ({ request }) => {
      const body = await request.json() as typeof requests[number];
      requests.push(body);
      return HttpResponse.json({ ...body, valid: true, diagnostics: [] }, { status: 201 });
    }));
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(<QueryClientProvider client={client}><MemoryRouter><TemplateEditor /></MemoryRouter></QueryClientProvider>);
    const fill = (name: string, value: string) => fireEvent.change(screen.getByLabelText(name), { target: { value } });
    const click = (name: string) => fireEvent.click(screen.getByRole("button", { name }));
    const handoffs = () => fireEvent.click(screen.getByText(/Structured handoffs/, { selector: "summary" }));

    expect(screen.queryByLabelText(/template id|stage id/i)).not.toBeInTheDocument();
    fill("Template name", "Delivery");
    fill("Stage name", "Design");
    fill("Stage instructions", "Write docs/design.md.");
    handoffs();
    click("Add output");
    fill("Output name", "design-file");
    fill("Description", "Location of the design");
    click("Add stage");
    fill("Stage name", "Implement");
    fill("Stage instructions", "Follow docs/design.md.");
    handoffs();
    click("Add handoff");
    const source = screen.getByRole("combobox", { name: "Source" });
    const value = within(source).getByRole<HTMLOptionElement>("option", { name: "Design · design-file" }).value;
    fireEvent.change(source, { target: { value } });
    fill("Input name", "design-to-implement");
    fireEvent.click(screen.getByRole("button", { name: /1 Design/ }));
    fill("Stage name", "Plan");
    click("Save template");

    await screen.findByText("Template saved.");
    expect(requests).toHaveLength(1);
    const saved = requests[0];
    expect(saved.id).toMatch(/^[a-z0-9-]{1,63}$/);
    expect(saved.template.stages[0]).toMatchObject({ title: "Plan", outputs: [{ name: "design-file", value, description: "Location of the design" }] });
    expect(saved.template.stages[1].inputs).toEqual([{ name: "design-to-implement", value, required: true }]);
    expect(saved.template.stages[0].id).not.toBe(saved.template.stages[1].id);
  });

  it("keeps create intent after conflict and reconciles a lost success before retrying", async () => {
    const creates: Array<{ id: string; template: PipelineTemplate }> = [];
    const reads: string[] = [];
    server.use(
      http.post("/api/pipelines", async ({ request }) => {
        creates.push(await request.json() as typeof creates[number]);
        return creates.length === 1
          ? HttpResponse.json({ error: { code: "conflict", message: "pipeline operation conflicts with current state" } }, { status: 409 })
          : HttpResponse.error();
      }),
      http.get("/api/pipelines/:id", ({ params }) => {
        reads.push(String(params.id));
        return HttpResponse.json({ ...creates[1], valid: true, diagnostics: [] });
      }),
    );
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(<QueryClientProvider client={client}><MemoryRouter><TemplateEditor /></MemoryRouter></QueryClientProvider>);
    fireEvent.change(screen.getByLabelText("Template name"), { target: { value: "Delivery" } });
    fireEvent.change(screen.getByLabelText("Stage name"), { target: { value: "Design" } });
    fireEvent.change(screen.getByLabelText("Stage instructions"), { target: { value: "Write docs/design.md." } });
    const save = () => fireEvent.click(screen.getByRole("button", { name: "Save template" }));

    save();
    await screen.findByText(/draft conflicted/);
    expect(screen.getByLabelText("Stage instructions")).toHaveValue("Write docs/design.md.");
    save();
    await screen.findByText(/Could not confirm the save/);
    save();
    await screen.findByText("Template saved.");
    expect(creates).toHaveLength(2);
    expect(creates[0].id).not.toBe(creates[1].id);
    expect(creates[0].template).toEqual(creates[1].template);
    expect(reads).toEqual([creates[1].id]);
  });
});
