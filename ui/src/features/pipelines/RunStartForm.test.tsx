import React from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { HttpResponse, http } from "msw";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import { asPipelineProposal } from "./proposalSummary";
import { RunStartForm } from "./RunStartForm";
import { strictRequestServer } from "../../test/strictRequests";

const template = {
  version: 2,
  title: "Delivery",
  orchestrator_role: "implementer",
  inputs: [],
  stages: [
    { id: "work", title: "Work", objective: "Do the work.", coordination: "standing", inputs: [], outputs: [] },
    { id: "design", title: "Design", objective: "Design the work.", coordination: "dedicated", dedicated_role: "designer", inputs: [], outputs: [] },
    { id: "review", title: "Review", objective: "Review the work.", coordination: "dedicated", dedicated_role: "reviewer", inputs: [], outputs: [] },
  ],
};

let starts: unknown[] = [];

const requests = strictRequestServer(
  http.get("/api/pipelines", () => HttpResponse.json([{ id: "delivery", template, valid: true, diagnostics: [] }])),
  http.get("/api/projects", () => HttpResponse.json({ app: { title: "App", cwd: "/tmp/app", color: [1, 2, 3], add_dirs: [], context_prompt: "" } })),
  http.get("/api/backends", () => HttpResponse.json({
    version: 2,
    backends: {
      codex: {
        name: "Codex", type: "codex-acp", default: true, default_model: "gpt-5.6-sol",
        models: { "gpt-5.6-sol": { name: "GPT-5.6-Sol", model: "gpt-5.6-sol", fast: true } },
      },
      alternate: {
        name: "Alternate", type: "codex-acp", default: false, default_model: "opus",
        models: { opus: { name: "Opus", model: "opus", fast: true, efforts: ["low", "high"], default_effort: "high" } },
      },
    },
  })),
  http.get("/api/config", () => HttpResponse.json({ default_project: "app" })),
  http.get("/api/roles", () => HttpResponse.json({
    implementer: { title: "Implementer" }, designer: { title: "Designer" }, reviewer: { title: "Reviewer" },
  })),
  // Mirrors PlanWorkspace's project-mode answer for the default checkout.
  http.post("/api/pipeline-workspaces/preview", () => HttpResponse.json({ mode: "project", cwd: "/tmp/app", branch: "", base: "" })),
  http.post("/api/pipeline-runs", async ({ request }) => {
    starts.push(await request.json());
    return HttpResponse.json({
    error: {
      code: "validation_failed",
      message: "run cannot start",
      details: {
        diagnostics: [{ field: "assignments.standing", code: "unavailable", message: "unknown model \"gpt-5.6-sol\"" }],
      },
    },
    }, { status: 422 });
  }),
);

const { server } = requests;
beforeAll(requests.listen);
afterEach(() => {
  cleanup();
  starts = [];
  requests.reset();
});
afterAll(() => server.close());

describe("RunStartForm", () => {
  it("renders field diagnostics from a rejected run start", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(<QueryClientProvider client={client}><RunStartForm onStarted={() => {}} /></QueryClientProvider>);

    await screen.findByRole("option", { name: "Delivery" });
    fireEvent.change(screen.getByLabelText("Template"), { target: { value: "delivery" } });
    fireEvent.change(screen.getByLabelText("Run goal"), { target: { value: "Ship it" } });
    const start = screen.getByRole("button", { name: "Start run" });
    await waitFor(() => expect(start).toBeEnabled());
    fireEvent.click(start);

    expect(await screen.findByText("Standing owner · Implementer uses a model that is no longer configured.")).toBeInTheDocument();
    expect(screen.queryByText("assignments.standing")).not.toBeInTheDocument();
    expect(screen.getAllByLabelText("Backend")[0]).toHaveFocus();
  });

  // FS-14.A15: a disabled Review names the value it is still waiting for, and the
  // empty required input is marked, so the gate is not silent.
  it("names the missing required input while Next stays disabled", async () => {
    server.use(http.get("/api/pipelines", () => HttpResponse.json([{
      id: "delivery",
      template: { ...template, inputs: [{ name: "spec_url", description: "Where the spec lives", required: true }] },
      valid: true,
      diagnostics: [],
    }])));
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    const { container } = render(<QueryClientProvider client={client}><RunStartForm stepMode onCancel={() => {}} onStarted={() => {}} /></QueryClientProvider>);

    await screen.findByRole("option", { name: "Delivery" });
    fireEvent.change(screen.getByLabelText("Template"), { target: { value: "delivery" } });
    fireEvent.change(screen.getByLabelText("Run goal"), { target: { value: "Ship it" } });

    expect(await screen.findByText("Fill the required named input: spec_url")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Review" })).toBeDisabled();
    expect(container.querySelector('[data-field="inputs.spec_url"]')).toHaveClass("pipeline-field-missing");

    fireEvent.change(screen.getByLabelText(/spec_url/), { target: { value: "https://example.invalid/spec" } });
    await waitFor(() => expect(screen.getByRole("button", { name: "Review" })).toBeEnabled());
    expect(screen.queryByText(/Fill the required named input/)).not.toBeInTheDocument();
    expect(container.querySelector('[data-field="inputs.spec_url"]')).not.toHaveClass("pipeline-field-missing");
  });

  it("reaches Review with configured defaults and submits every coordinator assignment", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(<QueryClientProvider client={client}><RunStartForm stepMode onCancel={() => {}} onStarted={() => {}} /></QueryClientProvider>);

    await screen.findByRole("option", { name: "Delivery" });
    fireEvent.change(screen.getByLabelText("Template"), { target: { value: "delivery" } });
    fireEvent.change(screen.getByLabelText("Run goal"), { target: { value: "Ship it" } });
    await waitFor(() => expect(screen.getByRole("button", { name: "Review" })).toBeEnabled());
    expect(screen.getByText("Configured defaults")).toBeInTheDocument();
    expect(screen.getByText("Run name: Delivery")).toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: "Run name (optional)" })).not.toBeInTheDocument();
    const summary = within(screen.getByRole("region", { name: "Selected runtimes" }));
    expect(summary.getByText("3 runtime assignments")).toBeInTheDocument();
    expect(summary.getAllByRole("listitem")).toHaveLength(1);
    expect(screen.getByText("Customize runtimes").closest("details")).not.toHaveAttribute("open");

    fireEvent.click(screen.getByRole("button", { name: "Review" }));
    expect(await screen.findByRole("heading", { name: "Delivery" })).toBeInTheDocument();
    expect(screen.getByText("Project checkout · /tmp/app")).toBeInTheDocument();
    expect(screen.getByText("Design coordinator · Designer")).toBeInTheDocument();
    expect(screen.getByText("Review coordinator · Reviewer")).toBeInTheDocument();
    expect(screen.getAllByText(/Codex · GPT-5.6-Sol/)).toHaveLength(3);
    fireEvent.click(screen.getByRole("button", { name: "Start run" }));
    await waitFor(() => expect(starts).toHaveLength(1));
    expect(starts[0]).toMatchObject({
      template_id: "delivery",
      display_name: "",
      orchestrator: { backend: "codex", model: "gpt-5.6-sol", fast: false },
      dedicated_assignments: {
        design: { backend: "codex", model: "gpt-5.6-sol", fast: false },
        review: { backend: "codex", model: "gpt-5.6-sol", fast: false },
      },
    });
  });

  // FS-14.A48: a room-only template needs no standing owner; every participant
  // and the judge get explicit defaults, and one override survives to Start.
  it("submits every Think Tank participant and judge slot", async () => {
    server.use(http.get("/api/pipelines", () => HttpResponse.json([{ id: "debate", valid: true, diagnostics: [], template: {
      ...template, title: "Debate",
      stages: [{ id: "deliberate", title: "Deliberate", objective: "Decide.", coordination: "think_tank", inputs: [], outputs: [{ name: "decision", value: "decision", description: "Synthesis" }],
        think_tank: { participants: [{ id: "pro", role: "implementer", limit: 2 }, { id: "con", role: "reviewer", limit: 2 }], openings: false, judge_role: "reviewer" } }],
    } }])));
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(<QueryClientProvider client={client}><RunStartForm stepMode onCancel={() => {}} onStarted={() => {}} /></QueryClientProvider>);

    await screen.findByRole("option", { name: "Debate" });
    fireEvent.change(screen.getByLabelText("Template"), { target: { value: "debate" } });
    fireEvent.change(screen.getByLabelText("Run goal"), { target: { value: "Pick" } });
    await waitFor(() => expect(screen.getByRole("button", { name: "Review" })).toBeEnabled());
    expect(screen.queryByText(/Standing owner/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByText("Customize runtimes"));
    expect(screen.getByText("Deliberate Think Tank · Participant 1 (Implementer)")).toBeInTheDocument();
    expect(screen.getByText("Deliberate Think Tank · Judge (Reviewer)")).toBeInTheDocument();
    fireEvent.change(screen.getAllByLabelText("Backend")[1], { target: { value: "alternate" } });
    fireEvent.click(screen.getByRole("button", { name: "Review" }));
    fireEvent.click(await screen.findByRole("button", { name: "Start run" }));
    await waitFor(() => expect(starts).toHaveLength(1));
    expect(starts[0]).toMatchObject({ think_tank_assignments: { deliberate: {
      participants: { pro: { backend: "codex", model: "gpt-5.6-sol" }, con: { backend: "alternate", model: "opus" } },
      judge: { backend: "codex", model: "gpt-5.6-sol" },
    } } });
  });

  // CONFIG-1: the server's oversized Think Tank context names the stage and the
  // limit, returns to Setup with the goal focused, and keeps the draft.
  it("names the stage whose combined context is too large and focuses the run goal", async () => {
    server.use(
      http.get("/api/pipelines", () => HttpResponse.json([{ id: "critique", valid: true, diagnostics: [], template: {
        ...template, title: "Critique",
        stages: [{ id: "stage-7f3a", title: "Design critique", objective: "Critique.", coordination: "think_tank", inputs: [], outputs: [{ name: "verdict", value: "verdict", description: "Synthesis" }],
          think_tank: { participants: [{ id: "pro", role: "implementer", limit: 2 }], openings: false, judge_role: "reviewer" } }],
      } }])),
      http.post("/api/pipeline-runs", () => HttpResponse.json({ error: { code: "validation_failed", message: "stage context is too large", details: { diagnostics: [
        { field: "stages.stage-7f3a.context", code: "too_large", message: "the goal, objective and inputs for this Think Tank stage exceed 262144 bytes" },
      ] } } }, { status: 422 })),
    );
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(<QueryClientProvider client={client}><RunStartForm stepMode onCancel={() => {}} onStarted={() => {}} /></QueryClientProvider>);

    await screen.findByRole("option", { name: "Critique" });
    fireEvent.change(screen.getByLabelText("Template"), { target: { value: "critique" } });
    fireEvent.change(screen.getByLabelText("Run goal"), { target: { value: "A very long goal" } });
    await waitFor(() => expect(screen.getByRole("button", { name: "Review" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Review" }));
    fireEvent.click(await screen.findByRole("button", { name: "Start run" }));

    expect(await screen.findByText("Design critique: the run goal, stage instructions and inputs together exceed the 262,144-byte stage context limit. Shorten the run goal or inputs.")).toBeInTheDocument();
    expect(screen.queryByText(/stage-7f3a/)).not.toBeInTheDocument();
    await waitFor(() => expect(screen.getByLabelText("Run goal")).toHaveFocus());
    expect(screen.getByLabelText("Run goal")).toHaveValue("A very long goal");
  });

  it("opens the runtime controls when the defaults leave an assignment missing", async () => {
    server.use(http.get("/api/backends", () => HttpResponse.json({
      version: 2,
      backends: { empty: { name: "Empty", type: "codex-acp", default: true, default_model: "", models: {} } },
    })));
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(<QueryClientProvider client={client}><RunStartForm stepMode onCancel={() => {}} onStarted={() => {}} /></QueryClientProvider>);

    await screen.findByRole("option", { name: "Delivery" });
    fireEvent.change(screen.getByLabelText("Template"), { target: { value: "delivery" } });
    fireEvent.change(screen.getByLabelText("Run goal"), { target: { value: "Ship it" } });

    expect(await screen.findByText(/Customize runtimes for the standing owner/)).toBeInTheDocument();
    await waitFor(() => expect(screen.getByText("Customize runtimes").closest("details")).toHaveAttribute("open"));
    expect(screen.getAllByLabelText("Backend")[0]).toBeVisible();
    expect(screen.getByRole("button", { name: "Review" })).toBeDisabled();
  });

  it("keeps customized runtimes and fast mode through disclosure toggles and review", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(<QueryClientProvider client={client}><RunStartForm stepMode onCancel={() => {}} onStarted={() => {}} /></QueryClientProvider>);

    await screen.findByRole("option", { name: "Delivery" });
    fireEvent.change(screen.getByLabelText("Template"), { target: { value: "delivery" } });
    fireEvent.change(screen.getByLabelText("Run goal"), { target: { value: "Ship it" } });
    fireEvent.click(screen.getByText("Customize runtimes"));
    const backendFields = screen.getAllByLabelText("Backend");
    fireEvent.change(backendFields[0], { target: { value: "alternate" } });
    await waitFor(() => expect(screen.getAllByLabelText("Model")[0]).toHaveValue("opus"));
    fireEvent.click(screen.getAllByRole("checkbox")[0]);

    const disclosure = screen.getByText("Customize runtimes").closest("details");
    expect(disclosure).not.toBeNull();
    fireEvent.click(screen.getByText("Customize runtimes"));
    expect(disclosure).not.toHaveAttribute("open");
    expect(screen.getByText(/Alternate · Opus.*Fast mode on/)).toBeInTheDocument();
    fireEvent.click(screen.getByText("Customize runtimes"));
    expect(screen.getAllByRole("checkbox")[0]).toBeChecked();

    fireEvent.click(screen.getByRole("button", { name: "Use a custom name" }));
    fireEvent.change(screen.getByLabelText("Run name (optional)"), { target: { value: "Release train" } });
    await waitFor(() => expect(screen.getByRole("button", { name: "Review" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Review" }));
    expect(await screen.findByRole("heading", { name: "Release train" })).toBeInTheDocument();
    expect(screen.getByText(/Alternate · Opus.*Fast mode on/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Back" }));
    expect(screen.getByLabelText("Run name (optional)")).toHaveValue("Release train");
    expect(screen.getByLabelText("Run goal")).toHaveValue("Ship it");
    fireEvent.click(screen.getByRole("button", { name: "Review" }));
    fireEvent.click(await screen.findByRole("button", { name: "Start run" }));
    await waitFor(() => expect(starts).toHaveLength(1));
    expect(starts[0]).toMatchObject({ orchestrator: { backend: "alternate", model: "opus", fast: true } });
  });

  it("keeps proposal runtimes exact while customizing is toggled and the catalog refreshes", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    const listed = {
      proposal_id: "proposal-1", digest: "digest-1", created_at: "2026-09-26T00:00:00Z", kind: "start_run" as const,
      payload: {
        request_id: "proposal-request", template_id: "delivery", display_name: "Proposed run", project: "app", goal: "Ship it", inputs: {},
        orchestrator: { backend: "alternate", model: "opus", effort: "high", fast: true },
        dedicated_assignments: {
          design: { backend: "alternate", model: "opus", effort: "high", fast: false },
          review: { backend: "alternate", model: "opus", effort: "", fast: false },
        },
        think_tank_assignments: {},
      },
    };
    const proposal = asPipelineProposal(listed);
    if (proposal?.kind !== "start_run") throw new Error("Expected a start proposal");
    render(<QueryClientProvider client={client}><RunStartForm stepMode proposal={proposal} onCancel={() => {}} onStarted={() => {}} /></QueryClientProvider>);

    expect(await screen.findByText("Proposal selections")).toBeInTheDocument();
    expect(screen.getByLabelText("Run name (optional)")).toHaveValue("Proposed run");
    expect(screen.getByText(/Alternate · Opus.*high.*Fast mode on/)).toBeInTheDocument();
    expect(screen.getByText("2 runtime assignments")).toBeInTheDocument();
    fireEvent.click(screen.getByText("Customize runtimes"));
    expect(screen.getAllByLabelText("Backend")[0]).toHaveValue("alternate");
    expect(screen.getAllByLabelText("Model")[0]).toHaveValue("opus");

    client.setQueryData(["backends"], {
      version: 2,
      backends: {
        codex: { name: "Updated Codex", type: "codex-acp", default: false, default_model: "gpt-5.6-sol", models: { "gpt-5.6-sol": { name: "Updated GPT", model: "gpt-5.6-sol", fast: true } } },
        alternate: { name: "Updated Alternate", type: "codex-acp", default: true, default_model: "opus", models: { opus: { name: "Updated Opus", model: "opus", fast: true, efforts: ["low", "high"], default_effort: "high" } } },
      },
    });
    expect(await screen.findAllByText(/Updated Alternate · Updated Opus/)).toHaveLength(2);
    expect(screen.getAllByLabelText("Backend")[0]).toHaveValue("alternate");
    expect(screen.getAllByLabelText("Model")[0]).toHaveValue("opus");
    expect(screen.getAllByRole("checkbox")[0]).toBeChecked();
    fireEvent.click(screen.getByText("Customize runtimes"));
    fireEvent.click(screen.getByRole("button", { name: "Review" }));
    const details = (await screen.findByText("Exact proposal details")).closest("details");
    expect(details).not.toHaveAttribute("open");
    fireEvent.click(screen.getByText("Exact proposal details"));
    expect(details).toHaveAttribute("open");
    fireEvent.click(screen.getByRole("button", { name: "Confirm and start exact proposal" }));
    await waitFor(() => expect(starts).toEqual([{ ...proposal.payload, acknowledge_shared_workspace: false }]));
  });

  it("shows the canonical start payload when a removed template prevents advancing", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    const listed = {
      proposal_id: "pp_removed", digest: "digest-removed", created_at: "2026-09-26T00:00:00Z", kind: "start_run",
      payload: {
        request_id: "pp_removed", template_id: "removed", display_name: "Proposed run", project: "app",
        goal: "Ship it", inputs: {}, orchestrator: { backend: "alternate", model: "opus" }, dedicated_assignments: {},
      },
    };
    const proposal = asPipelineProposal(listed);
    if (proposal?.kind !== "start_run") throw new Error("Expected a start proposal");
    render(<QueryClientProvider client={client}><RunStartForm stepMode proposal={proposal} onCancel={() => {}} onStarted={() => {}} /></QueryClientProvider>);

    await screen.findByRole("option", { name: "Delivery" });
    expect(screen.getByRole("button", { name: "Review" })).toBeDisabled();
    const disclosure = screen.getByText("Exact proposal details");
    fireEvent.click(disclosure);
    expect(JSON.parse(disclosure.parentElement!.querySelector("pre")!.textContent!)).toEqual(listed.payload);
    expect(starts).toHaveLength(0);
  });
});
