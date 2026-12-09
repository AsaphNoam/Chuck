import React from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { HttpResponse, http } from "msw";
import { setupServer } from "msw/node";
import { afterAll, afterEach, beforeAll, describe, expect, it } from "vitest";
import type { AgentState } from "../../api/types";
import { useAgentStore } from "../../store/agentStore";
import { ChuckyBuilder } from "./ChuckyBuilder";

const BUILDER_KEY = "chuck.pipeline-builder-agent";

const server = setupServer(
  http.get("/api/roles", () => HttpResponse.json({ chucky: { title: "Chucky", prompt: "" } })),
  http.get("/api/config", () => HttpResponse.json({ default_project: "app" })),
  http.get("/api/projects", () => HttpResponse.json({
    app: { title: "App", cwd: "~/Projects/app", color: [0, 0, 0], add_dirs: [], context_prompt: "", resource_dir: "" },
    other: { title: "Other", cwd: "~/Projects/other", color: [0, 0, 0], add_dirs: [], context_prompt: "", resource_dir: "" },
  })),
  http.get("/api/backends", () => HttpResponse.json({
    version: 2,
    backends: {
      codex: {
        name: "Codex", type: "codex-acp", default: true, default_model: "gpt-5.6-sol",
        models: { "gpt-5.6-sol": { name: "GPT-5.6-Sol", model: "gpt-5.6-sol" } },
      },
    },
  })),
  http.get("/api/sessions/:id/transcript", ({ params }) => HttpResponse.json({ agent_id: params.id, events: [] })),
  http.get("/api/pipelines", () => HttpResponse.json([])),
  http.get("/api/pipeline-proposals", () => HttpResponse.json(collections())),
);

// The list route always returns both collections, never null (TS-03.R36).
function collections(pending: unknown[] = [], declined: unknown[] = []) {
  return { pending, declined };
}

function agent(id: string, running: boolean): AgentState {
  return {
    agent_id: id, name: "Pipeline Builder", role: "chucky", project: "app", backend: "codex",
    model: "gpt-5.6-sol", interface: "chat", created_at: "2026-07-26T00:00:00Z", running,
    state: running ? "idle" : "error", detail: "", context_pct: 0, updated_at: 1,
  };
}

function renderBuilder() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter><ChuckyBuilder onTemplateProposal={() => {}} onRunProposal={() => {}} /></MemoryRouter>
    </QueryClientProvider>,
  );
}

beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => {
  cleanup();
  server.resetHandlers();
  localStorage.clear();
  useAgentStore.setState({ agents: {}, order: [], hydrated: false, hydrating: false });
});
afterAll(() => server.close());

const templateProposal = {
  proposal_id: "pp_123",
  kind: "save_template",
  digest: "digest-123",
  created_at: "2026-09-04T09:00:00Z",
  payload: { id: "review", template: { version: 2, title: "Review", orchestrator_role: "implementer", inputs: [], stages: [] } },
};

const runProposal = {
  proposal_id: "pp_456",
  kind: "start_run",
  digest: "digest-456",
  created_at: "2026-09-04T09:00:00Z",
  payload: {
    request_id: "req_1", template_id: "delivery", display_name: "Ship", project: "app",
    goal: "Ship it", inputs: {}, orchestrator: { backend: "claude", model: "sonnet" }, dedicated_assignments: {},
  },
};

// FS-14.R42/A18: Runs only acts on `start_run` proposals and Templates only on
// `save_template` proposals, so each surface's `proposalKind` prop must filter
// the other kind out rather than offering an approval action it cannot own.
describe("ChuckyBuilder proposal filtering", () => {
  it("shows only the start_run proposal and its action for proposalKind=start_run", async () => {
    server.use(http.get("/api/pipeline-proposals", () => HttpResponse.json(collections([templateProposal, runProposal]))));
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter><ChuckyBuilder proposalKind="start_run" showLauncher={false} onRunProposal={() => {}} /></MemoryRouter>
      </QueryClientProvider>,
    );

    expect(await screen.findAllByRole("button", { name: "Review proposal" })).toHaveLength(1);
    expect(screen.getByText("Start run")).toBeInTheDocument();
    expect(screen.queryByText("Save template")).not.toBeInTheDocument();
  });

  it("shows only the save_template proposal and its action for proposalKind=save_template", async () => {
    server.use(http.get("/api/pipeline-proposals", () => HttpResponse.json(collections([templateProposal, runProposal]))));
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter><ChuckyBuilder proposalKind="save_template" showLauncher onTemplateProposal={() => {}} /></MemoryRouter>
      </QueryClientProvider>,
    );

    expect(await screen.findAllByRole("button", { name: "Review proposal" })).toHaveLength(1);
    expect(screen.getByText("Save template")).toBeInTheDocument();
    expect(screen.queryByText("Start run")).not.toBeInTheDocument();
  });

  it("shows every proposal when no proposalKind is given", async () => {
    server.use(http.get("/api/pipeline-proposals", () => HttpResponse.json(collections([templateProposal, runProposal]))));
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter><ChuckyBuilder onTemplateProposal={() => {}} onRunProposal={() => {}} /></MemoryRouter>
      </QueryClientProvider>,
    );

    expect(await screen.findAllByRole("button", { name: "Review proposal" })).toHaveLength(2);
    expect(screen.getByText("Start run")).toBeInTheDocument();
    expect(screen.getByText("Save template")).toBeInTheDocument();
  });
});

// INV §1: a stopped builder cannot keep a dead chat link, but a durable
// transcript proposal must remain reachable for the required human approval.
describe("ChuckyBuilder persisted session", () => {
  it("expires a persisted builder id once hydration shows it stopped", async () => {
    localStorage.setItem(BUILDER_KEY, "a_builder");
    useAgentStore.setState({
      agents: { a_builder: agent("a_builder", false) }, order: ["a_builder"], hydrated: true, hydrating: false,
    });

    renderBuilder();

    await waitFor(() => expect(localStorage.getItem(BUILDER_KEY)).toBeNull());
    expect(screen.queryByRole("link", { name: "Open Chucky chat" })).not.toBeInTheDocument();
  });

  it("keeps the session link while the builder is still running", async () => {
    localStorage.setItem(BUILDER_KEY, "a_builder");
    useAgentStore.setState({
      agents: { a_builder: agent("a_builder", true) }, order: ["a_builder"], hydrated: true, hydrating: false,
    });

    renderBuilder();

    const link = await screen.findByRole("link", { name: "Open Chucky chat" });
    expect(link.getAttribute("href")).toBe("/agent/a_builder");
    expect(localStorage.getItem(BUILDER_KEY)).toBe("a_builder");
  });

  it("retains the persisted id before hydration completes", async () => {
    localStorage.setItem(BUILDER_KEY, "a_builder");
    useAgentStore.setState({ agents: {}, order: [], hydrated: false, hydrating: true });

    renderBuilder();

    expect(screen.getByText("Loading builder session…")).toBeInTheDocument();
    expect(localStorage.getItem(BUILDER_KEY)).toBe("a_builder");
  });

  // FS-14.R27/A10 / TS-09.R15,R23: a new Pipelines view has no browser-local
  // builder pointer and a real ACP adapter may have stored the terminal result
  // as content:null. The durable proposal API is therefore the only authority.
  it("reviews one durable proposal without a builder pointer or transcript result", async () => {
    const reviewed: unknown[] = [];
    let saveCalls = 0;
    server.use(
      http.get("/api/pipeline-proposals", () => HttpResponse.json(collections([templateProposal]))),
      http.post("/api/pipelines", () => {
        saveCalls++;
        return HttpResponse.json({});
      }),
    );

    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(<QueryClientProvider client={client}><MemoryRouter><ChuckyBuilder onTemplateProposal={(proposal) => reviewed.push(proposal)} onRunProposal={() => {}} /></MemoryRouter></QueryClientProvider>);

    expect(localStorage.getItem(BUILDER_KEY)).toBeNull();
    const review = await screen.findByRole("button", { name: "Review proposal" });
    expect(screen.getAllByRole("button", { name: "Review proposal" })).toHaveLength(1);
    expect(saveCalls).toBe(0);
    fireEvent.click(review);
    expect(reviewed).toEqual([{ ...templateProposal, canonicalPayload: templateProposal.payload }]);
    expect(saveCalls).toBe(0);
  });

  // FS-14.R33/A13 / TS-09.R26: the approval surface follows the server's pending
  // records. Once the approved Save or Start commits, the server consumes that
  // proposal, so a refetch (SSE invalidation or a fresh page load) must stop
  // offering the same approval instead of leaving it listed forever.
  it("drops an approved proposal once the server no longer lists it", async () => {
    let pending = [templateProposal];
    server.use(http.get("/api/pipeline-proposals", () => HttpResponse.json(collections(pending))));

    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(<QueryClientProvider client={client}><MemoryRouter><ChuckyBuilder onTemplateProposal={() => {}} onRunProposal={() => {}} /></MemoryRouter></QueryClientProvider>);

    await screen.findByRole("button", { name: "Review proposal" });
    expect(screen.getByText("Pending exact proposals")).toBeInTheDocument();

    pending = [];
    await client.invalidateQueries({ queryKey: ["pipelines", "proposals"] });

    await waitFor(() => expect(screen.queryByText("Pending exact proposals")).not.toBeInTheDocument());
    expect(screen.queryByRole("button", { name: "Review proposal" })).not.toBeInTheDocument();
  });
});

function stagedTemplateProposal(stages: number) {
  return {
    ...templateProposal,
    payload: {
      id: "review",
      template: {
        version: 2, title: "Thirty-two stage review", orchestrator_role: "implementer", inputs: [],
        stages: Array.from({ length: stages }, (_, index) => ({
          id: `s${index}`, title: `Stage ${index}`, objective: "Do the work.", inputs: [], outputs: [], coordination: "standing", dedicated_role: "", approval_after_success: false,
        })),
      },
    },
  };
}

// The refusal the server sends when an approval consumed the record this action
// was offered on (FS-14.R57, TS-03.R36).
function consumedRefusal() {
  return HttpResponse.json(
    { error: { code: "conflict", message: "an approval already committed this proposal", details: { pipeline_code: "consumed" } } },
    { status: 409 },
  );
}

function proposalAges() {
  return [...document.querySelectorAll(".pipeline-proposal-age")].map((node) => node.textContent ?? "");
}

function renderProposals(pending: unknown[], declined: unknown[] = []) {
  server.use(http.get("/api/pipeline-proposals", () => HttpResponse.json(collections(pending, declined))));
  const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
  render(<QueryClientProvider client={client}><MemoryRouter>
    <ChuckyBuilder showLauncher={false} onTemplateProposal={() => {}} onRunProposal={() => {}} />
  </MemoryRouter></QueryClientProvider>);
  return client;
}

// FS-14.A28 / R51: one 32-stage draft previously rendered its whole canonical
// payload and pushed the template library off the screen. Every proposal is now
// a scannable summary; the exact payload is reviewed on the approval surface.
describe("ChuckyBuilder proposal collapse", () => {
  it("collapses a 32-stage save proposal to its kind, title, stage count, and age", async () => {
    renderProposals([stagedTemplateProposal(32)]);

    expect(await screen.findByText("Save template")).toBeInTheDocument();
    expect(screen.getByText("Thirty-two stage review")).toBeInTheDocument();
    expect(screen.getByText("32 stages")).toBeInTheDocument();
    expect(proposalAges()).toEqual([expect.stringMatching(/^Pending /)]);
    expect(document.querySelector(".pipeline-proposal-payload")).toBeNull();

    // The card never renders the payload; Review and Reject are its primary
    // actions and Review hands the exact proposal to the approval surface.
    expect(screen.queryByRole("button", { name: /exact payload/ })).toBeNull();
    expect(screen.getByRole("button", { name: "Review proposal" })).toHaveClass("ad-button-primary");
    expect(screen.getByRole("button", { name: "Reject" })).toHaveClass("ad-button-primary", "ad-button-danger");
  });

  it("summarizes each of the pending and declined × save and start cases", async () => {
    server.use(http.get("/api/pipelines", () => HttpResponse.json([
      { id: "delivery", template: { version: 2, title: "Delivery loop", orchestrator_role: "implementer", inputs: [], stages: [] }, valid: true, diagnostics: [] },
    ])));
    renderProposals(
      [templateProposal, runProposal],
      [
        { ...templateProposal, proposal_id: "pp_d1", declined_at: "2026-09-04T10:00:00Z" },
        { ...runProposal, proposal_id: "pp_d2", declined_at: "2026-09-04T10:00:00Z" },
      ],
    );

    await screen.findByText("Pending exact proposals");
    expect(screen.getByText("Declined")).toBeInTheDocument();
    // A start proposal names its template by id alone, so the summary resolves
    // the title from the library as it stands now.
    expect(screen.getAllByText("Delivery loop")).toHaveLength(2);
    expect(screen.getAllByText("Ship")).toHaveLength(2);
    expect(screen.getAllByText("Ship it")).toHaveLength(2);
    // A pending entry states how long it has been pending; a declined one states
    // when it was declined.
    expect(proposalAges().filter((text) => text.startsWith("Pending "))).toHaveLength(2);
    expect(proposalAges().filter((text) => text.startsWith("Declined "))).toHaveLength(2);
    // A declined entry offers Delete and no approval action; a pending one is the
    // other way round.
    expect(screen.getAllByRole("button", { name: "Delete" })).toHaveLength(2);
    expect(screen.getAllByRole("button", { name: "Reject" })).toHaveLength(2);
  });

  it("names a start proposal's template as gone once that template is deleted", async () => {
    renderProposals([runProposal]);
    expect(await screen.findByText("Template is gone")).toBeInTheDocument();
  });

  it("lists a proposal whose payload cannot be summarized with its kind", async () => {
    renderProposals([{ ...runProposal, payload: { unexpected: true } }]);

    expect(await screen.findByText("Start run")).toBeInTheDocument();
    expect(screen.queryByText("pp_456")).toBeNull();
    expect(screen.getByText("This proposal cannot be summarized.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Review proposal" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Reject" })).toBeEnabled();
  });
});

// FS-14.A27 / R49: Reject withdraws one offer into the declined list, Delete
// removes the record from there, and a refusal leaves the entry visible with its
// action retryable rather than failing silently.
describe("ChuckyBuilder reject and delete", () => {
  it("rejects a pending offer and then deletes the declined record", async () => {
    let pending: unknown[] = [templateProposal];
    let declined: unknown[] = [];
    const declineCalls: string[] = [];
    const deleteCalls: string[] = [];
    server.use(
      http.get("/api/pipeline-proposals", () => HttpResponse.json(collections(pending, declined))),
      http.post("/api/pipeline-proposals/:id/decline", ({ params }) => {
        declineCalls.push(String(params.id));
        pending = [];
        declined = [{ ...templateProposal, declined_at: "2026-09-04T10:00:00Z" }];
        return HttpResponse.json(declined[0]);
      }),
      http.delete("/api/pipeline-proposals/:id", ({ params }) => {
        deleteCalls.push(String(params.id));
        declined = [];
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(<QueryClientProvider client={client}><MemoryRouter>
      <ChuckyBuilder showLauncher={false} onTemplateProposal={() => {}} onRunProposal={() => {}} />
    </MemoryRouter></QueryClientProvider>);

    fireEvent.click(await screen.findByRole("button", { name: "Reject" }));
    await waitFor(() => expect(screen.getByText("Declined")).toBeInTheDocument());
    expect(declineCalls).toEqual(["pp_123"]);
    expect(screen.queryByText("Pending exact proposals")).not.toBeInTheDocument();
    expect(proposalAges()).toEqual([expect.stringMatching(/^Declined /)]);
    // A pending entry offers no Delete; the declined one it became does.
    fireEvent.click(screen.getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(screen.queryByText("Declined")).not.toBeInTheDocument());
    expect(deleteCalls).toEqual(["pp_123"]);
  });

  it("keeps a refused Reject visible and retryable with the state the server reports", async () => {
    let attempts = 0;
    server.use(
      // already_declined leaves the record durable in the declined collection, so
      // the list the refusal refetches returns it there rather than pending.
      http.get("/api/pipeline-proposals", () => HttpResponse.json(
        attempts === 0
          ? collections([templateProposal])
          : collections([], [{ ...templateProposal, declined_at: "2026-09-04T10:00:00Z" }]),
      )),
      http.post("/api/pipeline-proposals/:id/decline", () => {
        attempts++;
        return HttpResponse.json(
          { error: { code: "conflict", message: "this proposal was already rejected", details: { pipeline_code: "already_declined" } } },
          { status: 409 },
        );
      }),
    );
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(<QueryClientProvider client={client}><MemoryRouter>
      <ChuckyBuilder showLauncher={false} onTemplateProposal={() => {}} onRunProposal={() => {}} />
    </MemoryRouter></QueryClientProvider>);

    fireEvent.click(await screen.findByRole("button", { name: "Reject" }));
    expect(await screen.findByText("this proposal was already rejected")).toBeInTheDocument();
    // The entry moved to the declined list, where its remaining action is Delete,
    // and the explanation for the move is still on the surface beside it.
    await waitFor(() => expect(screen.getByText("Declined")).toBeInTheDocument());
    expect(screen.getByRole("button", { name: "Delete" })).toBeEnabled();
    expect(screen.getByText("this proposal was already rejected")).toBeInTheDocument();
    expect(attempts).toBe(1);
  });

  // FS-14.R49/R57 with INV §8: a consumed refusal is exactly the case where the
  // record leaves both collections, so the card that raised it unmounts while its
  // settled mutation is still awaiting the durable refetch. The refusal message
  // has to outlive that card, or the person is left with an offer that silently
  // vanished and no statement of what happened to it.
  it.each([
    { action: "Reject", route: (mark: () => void) => http.post("/api/pipeline-proposals/:id/decline", () => { mark(); return consumedRefusal(); }) },
    { action: "Delete", route: (mark: () => void) => http.delete("/api/pipeline-proposals/:id", () => { mark(); return consumedRefusal(); }) },
  ])("explains a consumed $action after the record leaves every list", async ({ action, route }) => {
    let refused = false;
    const declined = action === "Delete" ? [{ ...templateProposal, declined_at: "2026-09-04T10:00:00Z" }] : [];
    const pending = action === "Delete" ? [] : [templateProposal];
    server.use(
      // Consumption lists the record in neither collection, so the refetch this
      // refusal awaits empties the surface the card was rendered on.
      http.get("/api/pipeline-proposals", () => HttpResponse.json(refused ? collections() : collections(pending, declined))),
      route(() => { refused = true; }),
    );
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(<QueryClientProvider client={client}><MemoryRouter>
      <ChuckyBuilder showLauncher={false} onTemplateProposal={() => {}} onRunProposal={() => {}} />
    </MemoryRouter></QueryClientProvider>);

    fireEvent.click(await screen.findByRole("button", { name: action }));
    expect(await screen.findByText("an approval already committed this proposal")).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole("button", { name: action })).not.toBeInTheDocument());
    expect(screen.getByText("an approval already committed this proposal")).toBeInTheDocument();
  });
});

// FS-14.R26/A10: the builder launches an ordinary chat agent, which needs a real
// project directory. It previously sent `default_project` with no picker, so a
// seeded-but-absent default could only be discovered as a rejected launch and
// could not be changed from this page.
describe("ChuckyBuilder project selection", () => {
  async function openSetup() {
    renderBuilder();
    fireEvent.click(await screen.findByRole("button", { name: "Create with Chucky" }));
  }

  it("launches into the chosen project rather than the configured default", async () => {
    const launches: Array<Record<string, unknown>> = [];
    server.use(http.post("/api/sessions", async ({ request }) => {
      launches.push((await request.json()) as Record<string, unknown>);
      return HttpResponse.json({ agent: { agent_id: "a_new" } });
    }));
    server.use(http.post("/api/sessions/:id/prompt", () => HttpResponse.json({ ok: true })));

    await openSetup();
    const select = await screen.findByLabelText("Project");
    await waitFor(() => expect((select as HTMLSelectElement).value).toBe("app"));

    fireEvent.change(select, { target: { value: "other" } });
    fireEvent.change(screen.getByLabelText("Describe the pipeline"), { target: { value: "Build then review." } });
    fireEvent.click(screen.getByRole("button", { name: "Launch Chucky builder" }));

    await waitFor(() => expect(launches).toHaveLength(1));
    expect(launches[0].project).toBe("other");
  });

  it("clears a selection that leaves the catalog and holds the launch closed", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(
      <QueryClientProvider client={client}>
        <MemoryRouter><ChuckyBuilder onTemplateProposal={() => {}} onRunProposal={() => {}} /></MemoryRouter>
      </QueryClientProvider>,
    );
    fireEvent.click(await screen.findByRole("button", { name: "Create with Chucky" }));
    const select = await screen.findByLabelText("Project");
    await waitFor(() => expect((select as HTMLSelectElement).value).toBe("app"));

    fireEvent.change(select, { target: { value: "other" } });
    fireEvent.change(screen.getByLabelText("Describe the pipeline"), { target: { value: "Build then review." } });
    expect(screen.getByRole("button", { name: "Launch Chucky builder" })).toBeEnabled();

    // Another tab deletes the selected "other" and the seeded default "app"; the
    // refreshed catalog no longer contains the selection, so the stale id must be
    // cleared and the launch held closed rather than posting a rejected launch.
    server.use(http.get("/api/projects", () => HttpResponse.json({
      keep: { title: "Keep", cwd: "~/Projects/keep", color: [0, 0, 0], add_dirs: [], context_prompt: "", resource_dir: "" },
    })));
    await client.invalidateQueries({ queryKey: ["projects"] });

    await waitFor(() => expect((select as HTMLSelectElement).value).toBe(""));
    expect(screen.getByRole("button", { name: "Launch Chucky builder" })).toBeDisabled();
  });

  it("holds the launch closed when the default project no longer exists", async () => {
    server.use(http.get("/api/projects", () => HttpResponse.json({
      other: { title: "Other", cwd: "~/Projects/other", color: [0, 0, 0], add_dirs: [], context_prompt: "", resource_dir: "" },
    })));

    await openSetup();
    fireEvent.change(await screen.findByLabelText("Describe the pipeline"), { target: { value: "Build then review." } });

    // `default_project` is still "app", but it resolves to no configured project,
    // so nothing is seeded and the launch stays disabled instead of enabling a
    // button whose only outcome is a rejected launch.
    expect((await screen.findByLabelText("Project") as HTMLSelectElement).value).toBe("");
    expect(screen.getByRole("button", { name: "Launch Chucky builder" })).toBeDisabled();
  });
});
