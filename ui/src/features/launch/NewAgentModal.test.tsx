import React from "react";
import { describe, it, expect, beforeAll, afterAll, afterEach } from "vitest";
import { act, render, screen, fireEvent, waitFor, within, cleanup } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { http, HttpResponse } from "msw";
import { NewAgentModal } from "./NewAgentModal";
import { BACKEND_SUPPORT_WIRE } from "../../test/backendSupport";
import { strictRequestServer } from "../../test/strictRequests";
import { useAgentStore } from "../../store/agentStore";

const requests = strictRequestServer(
  http.get("/api/roles", () =>
    HttpResponse.json({
      implementer: { title: "Implementer", system_prompt: "", skip_permissions: null },
      "implementer-copy": { title: "Implementer", system_prompt: "", skip_permissions: null },
      reviewer: { title: "Reviewer", system_prompt: "", skip_permissions: null },
    }),
  ),
  http.get("/api/projects", () =>
    HttpResponse.json({
      "my-app": { title: "My App", color: [100, 180, 255], cwd: "/tmp/my-app", add_dirs: [], context_prompt: "" },
      "my-app-copy": { title: "My App", color: [100, 180, 255], cwd: "/tmp/my-app-copy", add_dirs: [], context_prompt: "" },
      billing: { title: "Billing", color: [200, 100, 50], cwd: "/tmp/billing", add_dirs: [], context_prompt: "" },
    }),
  ),
  http.get("/api/backends", () => HttpResponse.json(backendsFixture())),
  http.get("/api/config", () => HttpResponse.json({})),
  http.get("/api/config-sources", () => HttpResponse.json({ bindings: [], candidates: [] })),
  http.post("/api/sessions", () =>
    HttpResponse.json(
      { agent: { agent_id: "a1", name: "Atlas", role: "implementer", project: "my-app" } },
      { status: 201 },
    ),
  ),
  http.get("/api/capabilities", () =>
    HttpResponse.json({
      terminal: { available: true, default_driver: "xterm", drivers: { xterm: true } },
    }),
  ),
);

function backendsFixture() {
  return {
      version: 2,
      backends: {
        claude: {
          name: "Claude",
          type: "claude-acp",
          default: true,
          default_model: "sonnet",
          models: {
            // sonnet (the default) declares no efforts so the effort control is
            // hidden by default and the fixed combobox indices below stay stable.
            sonnet: { name: "Sonnet 4.6", model: "claude-sonnet-4-6", efforts: [] },
            haiku: { name: "Haiku 4.5", model: "claude-haiku-4-5", efforts: ["low", "medium", "high"], default_effort: "medium" },
          },
        },
        codex: {
          name: "Codex",
          type: "codex-acp",
          default: false,
          default_model: "gpt-4o",
          models: {
            "gpt-4o": { name: "GPT-4o", model: "gpt-4o", efforts: ["low", "high"], default_effort: "high", fast: true },
          },
        },
      },
      codex_runtime: {
        path: "/private/runtime/codex",
        version: "0.144.0",
        cache_version: "0.153.4",
        catalog_status: "mismatch",
      },
      backend_support: BACKEND_SUPPORT_WIRE as unknown,
      provider_runtimes: {
        claude: {
          sonnet: { source: "detected", state: "available", path: "/Users/me/.local/bin/claude", version: "2.1.300", checked_at: "2026-10-04T10:00:00Z" },
          haiku: { source: "model", state: "missing", path: "/old/claude" },
        },
        codex: { "gpt-4o": { source: "bundled", state: "available", path: "/app/runtime/codex" } },
      } as unknown,
  };
}

const { server } = requests;
beforeAll(requests.listen);
afterEach(() => {
  cleanup();
  useAgentStore.setState({ agents: {}, order: [] });
  requests.reset();
});
afterAll(() => server.close());

function renderWithQuery(ui: React.ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
  return { qc, ...render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>) };
}

async function openOptions() {
  // Roles, projects, and backends load independently. Wait until the selected
  // backend's default model has reached component state before changing runtime
  // controls; no model is selected while modelId is
  // still empty, and the pending defaulting effect would then overwrite a test
  // change made in that window.
  await waitFor(() => expect(choice("Model", "Sonnet 4.6")).toBeChecked());
  fireEvent.click(screen.getByText("Advanced"));
}

// The launch choices are native radios inside labelled groups (FS-01.R65).
const group = (name: string) => screen.getByLabelText(name, { selector: "[role]" });
const choice = (name: string, option: string) => within(group(name)).getByRole("radio", { name: option });
const choose = (name: string, option: string) => fireEvent.click(choice(name, option));
const optionsOf = (name: string) => within(group(name)).getAllByRole("radio").map((radio) => radio.parentElement!.textContent);

// Launch stays disabled until persona, project and saved configuration settle
// and while a launch is pending; clicking it earlier is a silent no-op.
async function clickLaunch() {
  await waitFor(() => expect(screen.getByRole("button", { name: "Launch" })).toBeEnabled());
  fireEvent.click(screen.getByRole("button", { name: "Launch" }));
}

// FS-01.A30/A47: the shown choices and the request agree.
describe("NewAgentModal", () => {
  it("preserves deliberate Antigravity catalog choices and omits model for connected configuration", async () => {
    let defaultModel = "catalog-alias";
    let finishRead!: () => void;
    const heldRead = new Promise<void>((resolve) => { finishRead = resolve; });
    const launches: unknown[] = [];
    server.use(
      http.get("/api/backends", () => HttpResponse.json({
        version: 2, backend_support: BACKEND_SUPPORT_WIRE,
        backends: { agy: {
          name: "Antigravity", type: "antigravity-acp", default: true, default_model: defaultModel,
          models: {
            "catalog-alias": { name: "Catalog default", model: "provider-catalog" },
            alternative: { name: "Alternative", model: "provider-alternative" },
          },
        } },
      })),
      http.get("/api/config-sources", async () => {
        await heldRead;
        return HttpResponse.json({
          bindings: [{ backend_id: "agy", provider: "antigravity", mode: "linked", binding_revision: "connected-1", overrides: { model: "provider-override" } }],
          candidates: [],
        });
      }),
      http.post("/api/sessions", async ({ request }) => {
        launches.push(await request.json());
        return HttpResponse.json({ agent: { agent_id: "fixture", name: "Fixture" } }, { status: 201 });
      }),
    );
    const { qc } = renderWithQuery(<NewAgentModal open onClose={() => {}} />);
    await screen.findByText("Checking connected configuration…");
    const launch = screen.getByRole("button", { name: "Launch" });
    expect(launch).toBeDisabled();
    fireEvent.submit(launch.closest("form")!);
    expect(launches).toHaveLength(0);
    finishRead();
    await screen.findByText(/Connected override \(provider-override\)/);
    const connected = choice("Model", "Use connected configuration · Connected override (provider-override)");
    expect(connected).toBeChecked();
    await clickLaunch();
    await waitFor(() => expect(launches).toHaveLength(1));
    expect(launches[0]).toMatchObject({ config_source_revision: "connected-1" });
    expect(launches[0]).not.toHaveProperty("model");
    choose("Model", "Catalog default");
    defaultModel = "alternative";
    await act(async () => { await qc.invalidateQueries({ queryKey: ["backends"] }); });
    expect(choice("Model", "Catalog default")).toBeChecked();
    await clickLaunch();
    await waitFor(() => expect(launches).toHaveLength(2));
    expect(launches[1]).toMatchObject({ model: "catalog-alias", config_source_revision: "connected-1" });
    fireEvent.click(connected);
    await clickLaunch();
    await waitFor(() => expect(launches).toHaveLength(3));
    expect(launches[2]).not.toHaveProperty("model");
  });

  it("requires a successful source lookup before launching unbound Antigravity", async () => {
    let failLookup = true;
    const launches: unknown[] = [];
    server.use(
      http.get("/api/backends", () => HttpResponse.json({
        version: 2, backend_support: BACKEND_SUPPORT_WIRE,
        backends: { agy: {
          name: "Antigravity", type: "antigravity-acp", default: true, default_model: "catalog",
          models: { catalog: { name: "Catalog default", model: "provider-catalog" } },
        } },
      })),
      http.get("/api/config-sources", () => failLookup
        ? new HttpResponse(null, { status: 503 })
        : HttpResponse.json({ bindings: [], candidates: [] })),
      http.post("/api/sessions", async ({ request }) => {
        launches.push(await request.json());
        return HttpResponse.json({ agent: { agent_id: "fixture", name: "Fixture" } }, { status: 201 });
      }),
    );
    renderWithQuery(<NewAgentModal open onClose={() => {}} />);
    await screen.findByText("Connected configuration could not be checked.");
    expect(screen.getByRole("button", { name: "Launch" })).toBeDisabled();
    failLookup = false;
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await clickLaunch();
    await waitFor(() => expect(launches).toHaveLength(1));
    expect(launches[0]).toMatchObject({ backend: "agy", model: "catalog" });
    expect(launches[0]).not.toHaveProperty("config_source_revision");
  });
  it("renders personas and projects from API", async () => {
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    expect(await screen.findByRole("radio", { name: "Implementer (implementer)" })).toBeInTheDocument();
    expect(await screen.findByRole("option", { name: "My App (my-app)" })).toBeInTheDocument();
  });

  // FS-04.R14/A45: with no project seeded, a home with no active project gets
  // a real empty state naming the fix, and Launch stays blocked.
  it("shows an empty state instead of a blank picker when no active project exists", async () => {
    server.use(http.get("/api/projects", () => HttpResponse.json({
      old: { title: "Old", color: [1, 2, 3], cwd: "/tmp/old", add_dirs: [], context_prompt: "", archived: true },
    })));
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    expect(await screen.findByText("No active projects yet. Add one in Settings → Projects to launch an agent.")).toBeInTheDocument();
    expect(screen.queryByLabelText("Project")).toBeNull();
    expect(screen.getByRole("button", { name: "Launch" })).toBeDisabled();
  });

  // FS-09.R72: New Agent reports the saved next-start provider for the chosen
  // backend/model and points a broken one at Settings, without a selector.
  it("reports the selected backend/model provider and its repair", async () => {
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    expect(await screen.findByText(/Installed Claude Code · \/Users\/me\/\.local\/bin\/claude · version 2\.1\.300/)).toBeInTheDocument();
    await openOptions();
    choose("Model", "Haiku 4.5");
    expect(await screen.findByText(/The Claude Code executable path was not found/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open backend settings (opens in a new tab)" })).toHaveAttribute("href", "/settings?tab=backends&backend=claude");
    choose("Backend", "Codex");
    expect(await screen.findByText(/Chuck bundle Codex · \/app\/runtime\/codex · version not checked/)).toBeInTheDocument();
    expect(screen.queryByRole("radio", { name: "Chuck bundle" })).toBeNull();
  });

  it("refetches the selected model on return from typed repair without replaying launch or clearing input", async () => {
    let returned = false;
    let checkedValidator: string | null = null;
    let launches = 0;
    server.use(
      http.get("/api/backends", () => HttpResponse.json(backendsFixture(), { headers: { ETag: returned ? '"repaired"' : '"old"' } })),
      http.post("/api/backends/claude/refresh-provider", async ({ request }) => {
        checkedValidator = request.headers.get("If-Match");
        expect(await request.json()).toEqual({ model_id: "haiku", check_only: true });
        return HttpResponse.json({ credentials: { status: "ok" }, catalog: { status: "unchanged", added_count: 0 }, runtime: { state: "available", source: "detected", version: "2.1.300" } }, { headers: { ETag: '"repaired"' } });
      }),
      http.post("/api/sessions", () => { launches++; return HttpResponse.json({ error: { code: "provider_executable_missing", message: "Provider needs repair" } }, { status: 422 }); }),
    );
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await openOptions();
    choose("Model", "Haiku 4.5");
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Keep this name" } });
    const launch = screen.getByRole("button", { name: "Launch" });
    await waitFor(() => expect(launch).toBeEnabled());
    fireEvent.click(launch);
    await screen.findByText("Provider needs repair");
    fireEvent.click(screen.getAllByRole("link", { name: "Open backend settings (opens in a new tab)" }).at(-1)!);
    returned = true;
    fireEvent.focus(window);
    expect(await screen.findByText("Provider checked. Review your choices and launch when ready.")).toBeInTheDocument();
    expect(checkedValidator).toBe('"repaired"');
    expect(choice("Model", "Haiku 4.5")).toBeChecked();
    expect(screen.getByLabelText("Name")).toHaveValue("Keep this name");
    expect(screen.queryByText("Provider needs repair")).toBeNull();
    expect(launches).toBe(1);
  });

  // FS-09.A40: a cache version difference is not an incompatibility warning.
  it("shows no Codex cache-version warning, even from a legacy runtime field", async () => {
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();
    choose("Backend", "Codex");
    expect(await screen.findByRole("radio", { name: "GPT-4o" })).toBeInTheDocument();
    expect(screen.queryByText(/Model auto-sync skipped cache/)).toBeNull();
    expect(screen.queryByText(/Codex runtime 0\.144\.0/)).toBeNull();
  });

  it("shows project titles without internal project ids in the chooser", async () => {
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("option", { name: "My App (my-app)" });

    const projectSelect = screen.getByLabelText("Project") as HTMLSelectElement;
    expect(projectSelect).toHaveTextContent("My App (my-app)");
    expect(projectSelect).toHaveTextContent("My App (my-app-copy)");
    expect(projectSelect).toHaveTextContent("Billing");
    expect(projectSelect).not.toHaveTextContent("Billing (billing)");
    expect(optionsOf("Persona")).toEqual(["Implementer (implementer)", "Implementer (implementer-copy)", "Reviewer"]);
  });

  it("shows a scoped launch's fixed project without rendering a picker", async () => {
    let capturedBody: unknown;
    server.use(
      http.post("/api/sessions", async ({ request }) => {
        capturedBody = await request.json();
        return HttpResponse.json({ agent: { agent_id: "a1", name: "Atlas" } }, { status: 201 });
      }),
    );

    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} fixedProject="billing" />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });

    expect(await screen.findByLabelText("Project")).toHaveTextContent("Billing");
    expect(screen.queryByRole("combobox", { name: "Project" })).toBeNull();
    const launchButton = screen.getByRole("button", { name: "Launch" });
    await waitFor(() => expect(launchButton).toBeEnabled());
    fireEvent.click(launchButton);

    await waitFor(() => expect(capturedBody).toBeDefined());
    expect((capturedBody as Record<string, unknown>).project).toBe("billing");
  });

  it("updates the fixed project when a scoped route changes", async () => {
    let capturedBody: unknown;
    server.use(
      http.post("/api/sessions", async ({ request }) => {
        capturedBody = await request.json();
        return HttpResponse.json({ agent: { agent_id: "a1", name: "Atlas" } }, { status: 201 });
      }),
    );

    const qc = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    const onClose = () => {};
    const view = render(
      <QueryClientProvider client={qc}>
        <NewAgentModal open={true} onClose={onClose} fixedProject="my-app" />
      </QueryClientProvider>,
    );
    await screen.findByRole("radio", { name: "Implementer (implementer)" });

    view.rerender(
      <QueryClientProvider client={qc}>
        <NewAgentModal open={true} onClose={onClose} fixedProject="billing" />
      </QueryClientProvider>,
    );
    const launchButton = screen.getByRole("button", { name: "Launch" });
    await waitFor(() => expect(launchButton).toBeEnabled());
    fireEvent.click(launchButton);

    await waitFor(() => expect(capturedBody).toBeDefined());
    expect((capturedBody as Record<string, unknown>).project).toBe("billing");
  });

  it("auto-suggests name from the role", async () => {
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    // The suggested name is just the (capitalized) role once the role default loads.
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    const nameInput = screen.getByPlaceholderText("e.g. Atlas") as HTMLInputElement;
    await waitFor(() => expect(nameInput.value).toBe("Implementer"));
  });

  it("model select shows only models for the chosen backend", async () => {
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();
    // Default backend is "claude" with sonnet and haiku.
    expect(optionsOf("Model")).toEqual(["Sonnet 4.6", "Haiku 4.5"]);
  });

  it("changing backend resets model to that backend's default", async () => {
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();

    // Change backend to codex
    choose("Backend", "Codex");

    await waitFor(() => expect(choice("Model", "GPT-4o")).toBeChecked());
    expect(within(group("Model")).queryByRole("radio", { name: "Sonnet 4.6" })).toBeNull();
  });

  // FS-09.R37/A14 — the effort control is offered only for models that declare
  // efforts, preselects default_effort, and follows the selected model.
  it("shows an effort control preselecting the model's default_effort", async () => {
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();

    // Sonnet declares no efforts → no control until a model with efforts is picked.
    expect(screen.queryByRole("radiogroup", { name: "Effort" })).toBeNull();
    choose("Model", "Haiku 4.5");

    await waitFor(() => expect(choice("Effort", "Medium")).toBeChecked());
    expect(optionsOf("Effort")).toEqual(["Low", "Medium", "High"]);
  });

  it("hides the effort control for a model that declares no efforts", async () => {
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();

    // Reveal it on haiku, then switch back to effort-less sonnet: it disappears.
    choose("Model", "Haiku 4.5");
    await screen.findByRole("radiogroup", { name: "Effort" });
    expect(screen.queryByText("No effort setting")).toBeNull();
    choose("Model", "Sonnet 4.6");
    await waitFor(() => expect(screen.queryByRole("radiogroup", { name: "Effort" })).toBeNull());
  });

  it("resets effort to the new model's default when the model changes", async () => {
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();

    // Switch backend to codex → gpt-4o defaults its effort to "high".
    choose("Backend", "Codex");
    await waitFor(() => expect(choice("Effort", "High")).toBeChecked());
  });

  it("terminal interface option is enabled when capabilities allow it", async () => {
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();

    const terminalRadio = screen.getByRole("radio", { name: /Terminal/i });
    await waitFor(() => expect(terminalRadio).toBeEnabled());
  });

  it("disables the Terminal option for a non-claude backend", async () => {
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();

    const terminalRadio = screen.getByRole("radio", { name: /Terminal/i }) as HTMLInputElement;
    // Default backend is claude-acp → terminal enabled.
    await waitFor(() => expect(terminalRadio).toBeEnabled());

    // Switch to codex (codex-acp, no verified terminal path) → terminal disabled.
    choose("Backend", "Codex");
    await waitFor(() => expect(terminalRadio).toBeDisabled());
  });

  it("resets a terminal selection to chat when switching to a non-claude backend", async () => {
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();

    const terminalRadio = screen.getByRole("radio", { name: /Terminal/i }) as HTMLInputElement;
    const chatRadio = screen.getByRole("radio", { name: /Chat/i }) as HTMLInputElement;
    await waitFor(() => expect(terminalRadio).toBeEnabled());
    fireEvent.click(terminalRadio);
    expect(terminalRadio.checked).toBe(true);

    choose("Backend", "Codex");
    await waitFor(() => expect(chatRadio.checked).toBe(true));
    expect(terminalRadio.checked).toBe(false);
  });

  // FS-09.A31: choices come from adapter launch support, not the backend type.
  it("offers only the options the selected backend/interface supports", async () => {
    server.use(http.get("/api/backends", () => {
      const doc = backendsFixture();
      // An adapter reporting no chat effort/fast hides them even for a model
      // that declares both, and a reported Terminal is offered for Codex.
      doc.backend_support = {
        ...BACKEND_SUPPORT_WIRE,
        "codex-acp": {
          chat: { available: true, effort: false, fast: false },
          terminal: { available: true, effort: true, fast: false },
        },
      };
      return HttpResponse.json(doc);
    }));
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();
    choose("Backend", "Codex");
    const terminalRadio = screen.getByRole("radio", { name: /Terminal/i });
    await waitFor(() => expect(terminalRadio).toBeEnabled());
    expect(screen.queryByRole("radiogroup", { name: "Effort" })).not.toBeInTheDocument();
    expect(screen.queryByLabelText(/Fast mode/)).not.toBeInTheDocument();
    fireEvent.click(terminalRadio);
    expect(await screen.findByRole("radiogroup", { name: "Effort" })).toBeInTheDocument();
    expect(screen.queryByLabelText(/Fast mode/)).not.toBeInTheDocument();
  });

  it("keeps verified Chat choices usable when Terminal support is malformed", async () => {
    let posted: Record<string, unknown> | undefined;
    server.use(
      http.get("/api/backends", () => {
        const doc = backendsFixture();
        doc.backend_support = {
          ...BACKEND_SUPPORT_WIRE,
          "claude-acp": {
            chat: { available: true, effort: true, fast: true },
            terminal: { available: "bad", effort: true, fast: false },
          },
        };
        return HttpResponse.json(doc);
      }),
      http.post("/api/sessions", async ({ request }) => {
        posted = await request.json() as Record<string, unknown>;
        return HttpResponse.json({ agent: { agent_id: "a4", name: "Atlas" } }, { status: 201 });
      }),
    );
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();
    choose("Model", "Haiku 4.5");

    expect(await screen.findByRole("radiogroup", { name: "Effort" })).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: /Terminal/i })).toBeDisabled();
    expect(screen.getByText(/Launch options could not be loaded for Terminal/)).toBeInTheDocument();

    await clickLaunch();
    await waitFor(() => expect(posted).toBeDefined());
    expect(posted).toMatchObject({ interface: "chat", effort: "medium", fast: false });
  });

  it("keeps verified Terminal choices usable when Chat support is malformed", async () => {
    let posted: Record<string, unknown> | undefined;
    server.use(
      http.get("/api/backends", () => {
        const doc = backendsFixture();
        doc.backend_support = {
          ...BACKEND_SUPPORT_WIRE,
          "claude-acp": {
            chat: { available: true, effort: "bad", fast: true },
            terminal: { available: true, effort: true, fast: false },
          },
        };
        return HttpResponse.json(doc);
      }),
      http.post("/api/sessions", async ({ request }) => {
        posted = await request.json() as Record<string, unknown>;
        return HttpResponse.json({ agent: { agent_id: "a5", name: "Atlas" } }, { status: 201 });
      }),
    );
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();
    choose("Model", "Haiku 4.5");
    const terminalRadio = screen.getByRole("radio", { name: /Terminal/i });
    await waitFor(() => expect(terminalRadio).toBeEnabled());
    fireEvent.click(terminalRadio);

    expect(await screen.findByRole("radiogroup", { name: "Effort" })).toBeInTheDocument();
    expect(screen.getByText(/Launch options could not be loaded for Chat/)).toBeInTheDocument();

    await clickLaunch();
    await waitFor(() => expect(posted).toBeDefined());
    expect(posted).toMatchObject({ interface: "terminal", effort: "medium", fast: false });
  });

  it("withholds Terminal when the host lacks it even if the backend supports it", async () => {
    server.use(http.get("/api/capabilities", () => HttpResponse.json({ terminal: { available: false } })));
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();
    await waitFor(() => expect(screen.getByRole("radio", { name: /Terminal/i })).toBeDisabled());
  });

  it("reads the Antigravity Launch verdict for the selected item and preserves a refused Terminal choice", async () => {
    const fixture = backendsFixture();
    const first = { name: "Antigravity one", type: "antigravity-acp", default: false, default_model: "flash",
      models: { flash: { name: "Flash", model: "gemini-fixture" }, pro: { name: "Pro", model: "gemini-pro-fixture" } } };
    server.use(http.get("/api/backends", () => HttpResponse.json({
      ...fixture,
      backends: { ...fixture.backends, one: first, two: { ...first, name: "Antigravity two" } },
      // The item default alone says nothing about another model (FS-09.R97).
      terminal_operations: {
        one: { launch: { available: true } },
        two: { launch: { available: true } },
      },
      terminal_selections: {
        one: {
          flash: { xterm: { launch: { available: true } } },
          pro: { xterm: { launch: { available: false, reason: "No Terminal receipt covers this model." } } },
        },
        two: { flash: { xterm: { launch: { available: false, reason: "This item's Terminal receipt is stale." }, resume: { available: true } } } },
      },
    })));
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await openOptions();
    const terminal = screen.getByRole("radio", { name: /Terminal/i });
    choose("Backend", "Antigravity one");
    expect(terminal).toBeEnabled();
    choose("Model", "Pro");
    expect(await screen.findByText("No Terminal receipt covers this model.")).toBeInTheDocument();
    expect(terminal).toBeDisabled();
    choose("Model", "Flash");
    await waitFor(() => expect(terminal).toBeEnabled());
    fireEvent.click(terminal);
    choose("Backend", "Antigravity two");
    expect(await screen.findByText("This item's Terminal receipt is stale.")).toBeInTheDocument();
    expect(terminal).toBeDisabled();
    expect(terminal).toBeChecked();
    expect(screen.getByRole("button", { name: "Launch" })).toBeDisabled();
    fireEvent.click(screen.getByRole("radio", { name: "Chat" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Launch" })).toBeEnabled());
  });

  it("offers no optional choices and a retry when support metadata is missing, keeping ordinary chat launchable", async () => {
    let posted: Record<string, unknown> | undefined;
    server.use(
      http.get("/api/backends", () => {
        const { backend_support: _omit, ...doc } = backendsFixture();
        return HttpResponse.json(doc);
      }),
      http.post("/api/sessions", async ({ request }) => {
        posted = await request.json() as Record<string, unknown>;
        return HttpResponse.json({ agent: { agent_id: "a3", name: "Atlas" } }, { status: 201 });
      }),
    );
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();
    choose("Backend", "Codex");
    expect(await screen.findByText(/Launch options could not be loaded/)).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: /Terminal/i })).toBeDisabled();
    expect(screen.queryByRole("radiogroup", { name: "Effort" })).not.toBeInTheDocument();
    expect(screen.queryByLabelText(/Fast mode/)).not.toBeInTheDocument();

    await clickLaunch();
    await waitFor(() => expect(posted).toBeDefined());
    expect(posted).toMatchObject({ backend: "codex", model: "gpt-4o", fast: false, interface: "chat" });
    expect(posted!.effort).toBeUndefined();
  });

  it("blocks a selection made before support went missing until retry or clear, preserving other input", async () => {
    let withSupport = true;
    server.use(http.get("/api/backends", () => {
      const doc = backendsFixture();
      if (!withSupport) delete (doc as { backend_support?: unknown }).backend_support;
      return HttpResponse.json(doc);
    }));
    const qc = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(<QueryClientProvider client={qc}><NewAgentModal open={true} onClose={() => {}} /></QueryClientProvider>);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Kept" } });
    choose("Model", "Haiku 4.5");
    const terminalRadio = screen.getByRole("radio", { name: /Terminal/i }) as HTMLInputElement;
    await waitFor(() => expect(terminalRadio).toBeEnabled());
    fireEvent.click(terminalRadio);

    withSupport = false;
    await act(() => qc.refetchQueries({ queryKey: ["backends"] }));
    expect(await screen.findByText(/Retry to verify your selected options/)).toBeInTheDocument();
    expect(terminalRadio.checked).toBe(true);
    expect(screen.getByRole("button", { name: "Launch" })).toBeDisabled();

    withSupport = true;
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(screen.queryByText(/Launch options could not be loaded/)).not.toBeInTheDocument());
    expect(terminalRadio.checked).toBe(true);
    expect((screen.getByLabelText("Name") as HTMLInputElement).value).toBe("Kept");
    expect(choice("Model", "Haiku 4.5")).toBeChecked();
    expect(screen.getByRole("button", { name: "Launch" })).toBeEnabled();

    withSupport = false;
    await act(() => qc.refetchQueries({ queryKey: ["backends"] }));
    fireEvent.click(await screen.findByRole("button", { name: "Clear options" }));
    expect((screen.getByRole("radio", { name: /Chat/i }) as HTMLInputElement).checked).toBe(true);
    expect(screen.getByRole("button", { name: "Launch" })).toBeEnabled();
  });

  it("preselects configured default_role / default_project over the first entry", async () => {
    server.use(
      http.get("/api/config", () =>
        HttpResponse.json({
          onboarding_complete: true,
          default_role: "reviewer",
          default_project: "billing",
        }),
      ),
    );

    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await screen.findByRole("option", { name: "My App (my-app)" });

    const projectSelect = screen.getByLabelText("Project") as HTMLSelectElement;
    // Configured defaults (the second entries) must win over the first entry.
    await waitFor(() => expect(choice("Persona", "Reviewer")).toBeChecked());
    await waitFor(() => expect(projectSelect.value).toBe("billing"));
  });

  it("surfaces the server error message when launch fails", async () => {
    server.use(
      http.post("/api/sessions", () =>
        HttpResponse.json(
          { error: { code: "runtime_start_failed", message: "project cwd does not exist: ~/Projects/my-app" } },
          { status: 502 },
        ),
      ),
    );

    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });

    const launchButton = screen.getByRole("button", { name: "Launch" });
    await waitFor(() => expect(launchButton).toBeEnabled());
    fireEvent.click(launchButton);

    expect(await screen.findByText(/project cwd does not exist/)).toBeInTheDocument();
    expect(screen.getByLabelText("Name")).toBeVisible();
  });

  it("submits correct payload on Launch", async () => {
    let capturedBody: unknown;
    server.use(
      http.post("/api/sessions", async ({ request }) => {
        capturedBody = await request.json();
        return HttpResponse.json(
          { agent: { agent_id: "a1", name: "Atlas" } },
          { status: 201 },
        );
      }),
    );

    const onClose = { called: false };
    renderWithQuery(<NewAgentModal open={true} onClose={() => { onClose.called = true; }} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });

    const launchButton = screen.getByRole("button", { name: "Launch" });
    await waitFor(() => expect(launchButton).toBeEnabled());
    fireEvent.click(launchButton);

    await waitFor(() => expect(capturedBody).toBeDefined());
    const body = capturedBody as Record<string, unknown>;
    expect(body.role).toBeTruthy();
    expect(body.project).toBeTruthy();
    expect(body.backend).toBe("claude");
    expect(body.model).toBe("sonnet");
    expect(body.effort).toBeUndefined();
    expect(body.fast).toBe(false);
    expect(body.interface).toBe("chat");
    expect(screen.getByText("Advanced").closest("details")).not.toHaveAttribute("open");
    await waitFor(() => expect(onClose.called).toBe(true));
  });

  it("keeps customized launch values through Advanced toggles and submits the shown runtime", async () => {
    let capturedBody: Record<string, unknown> | undefined;
    server.use(http.post("/api/sessions", async ({ request }) => {
      capturedBody = await request.json() as Record<string, unknown>;
      return HttpResponse.json({ agent: { agent_id: "a2", name: "Custom Worker" } }, { status: 201 });
    }));

    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();
    fireEvent.change(screen.getByLabelText("Name"), { target: { value: "Custom Worker" } });
    choose("Backend", "Codex");
    choose("Effort", "Low");
    fireEvent.click(screen.getByLabelText(/Fast mode/));

    fireEvent.click(screen.getByText("Advanced"));
    expect(screen.getByLabelText("Name")).not.toBeVisible();
    expect(choice("Backend", "Codex")).toBeVisible();
    expect(choice("Effort", "Low")).toBeVisible();
    expect(screen.getByText(/higher provider usage/)).toBeVisible();
    fireEvent.click(screen.getByText("Advanced"));
    expect((screen.getByLabelText("Name") as HTMLInputElement).value).toBe("Custom Worker");
    expect(choice("Backend", "Codex")).toBeChecked();
    expect(choice("Effort", "Low")).toBeChecked();
    expect((screen.getByLabelText(/Fast mode/) as HTMLInputElement).checked).toBe(true);

    await clickLaunch();
    await waitFor(() => expect(capturedBody).toBeDefined());
    expect(capturedBody).toMatchObject({
      name: "Custom Worker",
      backend: "codex",
      model: "gpt-4o",
      effort: "low",
      fast: true,
      interface: "chat",
    });
  });

  it("warns before launch when the chosen backend's linked source needs attention", async () => {
    server.use(
      http.get("/api/config-sources", () =>
        HttpResponse.json({
          bindings: [
            { backend_id: "claude", provider: "claude-code", mode: "linked", root: "/h/.claude", claims: [], approved_roots: [], health: "source_invalid", stale: true },
          ],
          candidates: [],
        }),
      ),
    );

    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    // The stale/invalid bound source for the default (claude) backend is flagged
    // BEFORE launch, rather than only surfacing as a late server error.
    expect(await screen.findByText(/linked configuration needs attention/)).toBeInTheDocument();
    expect(screen.getByText(/source_invalid/)).toBeInTheDocument();
  });

  it.each([
    ["an existing suggestion", "co", "Core"],
    ["typed text accepted with Enter", "Co", "Co"],
  ])("launches with %s as the group", async (kind, typed, expected) => {
    let capturedBody: Record<string, unknown> | undefined;
    useAgentStore.setState({ agents: { existing: { group: "Core", project: "my-app", archived: false } as never }, order: ["existing"] });
    server.use(http.post("/api/sessions", async ({ request }) => {
      capturedBody = await request.json() as Record<string, unknown>;
      return HttpResponse.json({ agent: { agent_id: "a1", name: "Atlas" } }, { status: 201 });
    }));
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();
    const picker = screen.getByRole("combobox", { name: "Group" });
    fireEvent.focus(picker);
    fireEvent.change(picker, { target: { value: typed } });
    if (kind === "an existing suggestion") fireEvent.click(screen.getByRole("button", { name: "Core" }));
    else fireEvent.keyDown(picker, { key: "Enter" });
    expect(capturedBody).toBeUndefined();
    await clickLaunch();
    await waitFor(() => expect(capturedBody).toBeDefined());
    expect(capturedBody?.group).toBe(expected);
  });

  it("suggests only the launch project's groups and clears the group when the project changes", async () => {
    useAgentStore.setState({
      agents: {
        mine: { group: "Shared", project: "my-app", archived: false } as never,
        stopped: { group: "Solo", project: "my-app", archived: false, running: false } as never,
        theirs: { group: "Billing team", project: "billing", archived: false } as never,
        alsoTheirs: { group: "Shared", project: "billing", archived: false } as never,
      },
      order: [],
    });
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();
    const picker = screen.getByRole("combobox", { name: "Group" });
    fireEvent.focus(picker);
    expect(screen.getByRole("button", { name: "Shared" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Solo" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Billing team" })).toBeNull();
    fireEvent.change(picker, { target: { value: "Draft" } });
    const name = screen.getByLabelText(/^Name/) as HTMLInputElement;
    fireEvent.change(name, { target: { value: "Kept name" } });
    fireEvent.change(screen.getByLabelText("Project"), { target: { value: "billing" } });
    expect(picker).toHaveValue("");
    expect(name).toHaveValue("Kept name");
    fireEvent.focus(picker);
    expect(screen.getByRole("button", { name: "Billing team" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Solo" })).toBeNull();
  });

  // Launch stays disabled until saved configuration settles; a slow config
  // response must not turn the Launch click into a no-op.
  it("launches a selected group when saved configuration arrives late", async () => {
    let capturedBody: Record<string, unknown> | undefined;
    server.use(
      http.get("/api/config", async () => {
        await new Promise((resolve) => setTimeout(resolve, 300));
        return HttpResponse.json({});
      }),
      http.post("/api/sessions", async ({ request }) => {
        capturedBody = await request.json() as Record<string, unknown>;
        return HttpResponse.json({ agent: { agent_id: "a1", name: "Atlas" } }, { status: 201 });
      }),
    );
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();
    const picker = screen.getByRole("combobox", { name: "Group" });
    fireEvent.focus(picker);
    fireEvent.change(picker, { target: { value: "New team" } });
    fireEvent.blur(picker);
    await clickLaunch();
    await waitFor(() => expect(capturedBody).toBeDefined());
    expect(capturedBody?.group).toBe("New team");
  });

  it("launches blank as ungrouped and retains a selected group after refusal", async () => {
    let calls = 0;
    const bodies: Record<string, unknown>[] = [];
    server.use(http.post("/api/sessions", async ({ request }) => {
      calls += 1;
      bodies.push(await request.json() as Record<string, unknown>);
      return calls === 1
        ? HttpResponse.json({ agent: { agent_id: "a1", name: "Atlas" } }, { status: 201 })
        : calls === 2
          ? HttpResponse.json({ error: { message: "runtime unavailable" } }, { status: 422 })
          : HttpResponse.json({ agent: { agent_id: "a2", name: "Atlas 2" } }, { status: 201 });
    }));
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();
    await clickLaunch();
    await waitFor(() => expect(bodies[0]).toBeDefined());
    expect(bodies[0].group).toBeUndefined();
    const picker = screen.getByRole("combobox", { name: "Group" });
    fireEvent.focus(picker);
    fireEvent.change(picker, { target: { value: "Retry group" } });
    await clickLaunch();
    expect(await screen.findByText(/runtime unavailable/)).toBeInTheDocument();
    expect(bodies[1]?.group).toBe("Retry group");
    expect(screen.getByRole("combobox", { name: "Group" })).toHaveValue("Retry group");
    await clickLaunch();
    await waitFor(() => expect(calls).toBe(3));
  });

  it("offers every persona without opening Advanced and exposes no creation awareness control", async () => {
    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    expect(screen.queryByRole("checkbox", { name: /Chuck aware agent/ })).toBeNull();
    choose("Persona", "Reviewer");
    expect(screen.getByText("Advanced").closest("details")).not.toHaveAttribute("open");
    expect(choice("Persona", "Reviewer")).toBeVisible();
    expect(choice("Persona", "Reviewer")).toBeChecked();
  });

  // FS-01.A47: launch choices need no disclosure, and only the chosen model's
  // row carries that model's own controls.
  it("launches choices made with Advanced closed and drops them when the model changes", async () => {
    const launches: Record<string, unknown>[] = [];
    server.use(
      http.get("/api/backends", () => {
        const doc = backendsFixture();
        Object.assign(doc.backends.codex.models, {
          plain: { name: "Plain", model: "plain", efforts: [] },
          undecided: { name: "Undecided", model: "undecided", efforts: ["low", "xhigh"], fast: true },
        });
        return HttpResponse.json(doc);
      }),
      http.post("/api/sessions", async ({ request }) => {
        launches.push(await request.json() as Record<string, unknown>);
        return HttpResponse.json({ agent: { agent_id: "a", name: "A" } }, { status: 201 });
      }),
    );
    renderWithQuery(<NewAgentModal open onClose={() => {}} />);
    await waitFor(() => expect(choice("Model", "Sonnet 4.6")).toBeChecked());
    expect(screen.getByText("No effort setting")).toBeInTheDocument();
    choose("Persona", "Reviewer");
    choose("Backend", "Codex");
    await waitFor(() => expect(choice("Effort", "High")).toBeChecked());
    choose("Effort", "Low");
    fireEvent.click(screen.getByLabelText(/Fast mode/));
    expect(screen.getAllByRole("radiogroup", { name: "Effort" })).toHaveLength(1);
    expect(group("Effort").closest(".launch-model")).toHaveTextContent("GPT-4o");
    await clickLaunch();
    await waitFor(() => expect(launches).toHaveLength(1));
    expect(launches[0]).toMatchObject({ role: "reviewer", backend: "codex", model: "gpt-4o", effort: "low", fast: true });

    choose("Model", "Undecided");
    await waitFor(() => expect(choice("Effort", "Model default")).toBeChecked());
    expect(optionsOf("Effort")).toEqual(["Model default", "Low", "X-high"]);
    expect(screen.getByLabelText(/Fast mode/)).not.toBeChecked();
    await clickLaunch();
    await waitFor(() => expect(launches).toHaveLength(2));
    expect(launches[1]).toMatchObject({ model: "undecided", fast: false });
    expect(launches[1]).not.toHaveProperty("effort");
    choose("Model", "Plain");
    expect(await screen.findByText("No effort setting")).toBeInTheDocument();
    expect(screen.getByText("Advanced").closest("details")).not.toHaveAttribute("open");
  });

  it("keeps a removed model visible as unavailable and names a hidden Terminal choice", async () => {
    let removed = false;
    server.use(http.get("/api/backends", () => {
      const doc = backendsFixture();
      if (removed) delete (doc.backends.claude.models as Record<string, unknown>).haiku;
      return HttpResponse.json(doc);
    }));
    const { qc } = renderWithQuery(<NewAgentModal open onClose={() => {}} />);
    await openOptions();
    choose("Model", "Haiku 4.5");
    const terminal = screen.getByRole("radio", { name: /Terminal/i });
    await waitFor(() => expect(terminal).toBeEnabled());
    fireEvent.click(terminal);
    fireEvent.click(screen.getByText("Advanced"));
    expect(await screen.findByText("Terminal", { selector: "summary span" })).toBeVisible();
    removed = true;
    await act(() => qc.refetchQueries({ queryKey: ["backends"] }));
    await waitFor(() => expect(choice("Model", "haiku (unavailable)")).toBeChecked());
    choose("Model", "Sonnet 4.6");
    await waitFor(() => expect(within(group("Model")).queryByRole("radio", { name: /unavailable/ })).toBeNull());
  });

  it("reports a failed backend load and recovers on Retry", async () => {
    let fail = true;
    server.use(http.get("/api/backends", () => fail ? new HttpResponse(null, { status: 503 }) : HttpResponse.json(backendsFixture())));
    renderWithQuery(<NewAgentModal open onClose={() => {}} />);
    const alert = await screen.findByText(/Backends could not be loaded/);
    fail = false;
    fireEvent.click(within(alert).getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(choice("Model", "Sonnet 4.6")).toBeChecked());
  });

  // FS-01.A47: catalog updates never choose for the person.
  function mutableCatalog() {
    const state = { doc: backendsFixture(), fail: false, launches: [] as Record<string, unknown>[] };
    server.use(
      http.get("/api/backends", () => state.fail ? new HttpResponse(null, { status: 503 }) : HttpResponse.json(state.doc)),
      http.post("/api/sessions", async ({ request }) => {
        state.launches.push(await request.json() as Record<string, unknown>);
        return HttpResponse.json({ agent: { agent_id: "a", name: "A" } }, { status: 201 });
      }),
    );
    return state;
  }
  const refetch = (qc: QueryClient) => act(() => qc.refetchQueries({ queryKey: ["backends"] }));

  it("keeps a removed default model selected as unavailable instead of adopting the new default", async () => {
    const catalog = mutableCatalog();
    const { qc } = renderWithQuery(<NewAgentModal open onClose={() => {}} />);
    await waitFor(() => expect(choice("Model", "Sonnet 4.6")).toBeChecked());
    await waitFor(() => expect(screen.getByRole("button", { name: "Launch" })).toBeEnabled());
    delete (catalog.doc.backends.claude.models as Record<string, unknown>).sonnet;
    catalog.doc.backends.claude.default_model = "haiku";
    await refetch(qc);
    await waitFor(() => expect(choice("Model", "sonnet (unavailable)")).toBeChecked());
    expect(choice("Model", "Haiku 4.5")).not.toBeChecked();
    expect(screen.getByText("This model is unavailable. Choose another model.")).toBeInTheDocument();
    const launch = screen.getByRole("button", { name: "Launch" });
    expect(launch).toBeDisabled();
    fireEvent.submit(launch.closest("form")!);
    choose("Model", "Haiku 4.5");
    await clickLaunch();
    await waitFor(() => expect(catalog.launches).toHaveLength(1));
    expect(catalog.launches[0]).toMatchObject({ model: "haiku", effort: "medium" });
  });

  it("keeps the chosen model, effort and Fast mode when only the catalog default changes", async () => {
    const catalog = mutableCatalog();
    const { qc } = renderWithQuery(<NewAgentModal open onClose={() => {}} />);
    await waitFor(() => expect(choice("Model", "Sonnet 4.6")).toBeChecked());
    choose("Backend", "Codex");
    choose("Effort", "Low");
    fireEvent.click(screen.getByLabelText(/Fast mode/));
    Object.assign(catalog.doc.backends.codex.models, { next: { name: "Next", model: "next", efforts: ["high"], default_effort: "high" } });
    catalog.doc.backends.codex.default_model = "next";
    await refetch(qc);
    await waitFor(() => expect(choice("Model", "Next")).not.toBeChecked());
    await clickLaunch();
    await waitFor(() => expect(catalog.launches).toHaveLength(1));
    expect(catalog.launches[0]).toMatchObject({ backend: "codex", model: "gpt-4o", effort: "low", fast: true });
  });

  it("opens on the current default when it changed while the dialog was closed and untouched", async () => {
    const catalog = mutableCatalog();
    const qc = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    const ui = (open: boolean) => <QueryClientProvider client={qc}><NewAgentModal open={open} onClose={() => {}} /></QueryClientProvider>;
    const { rerender } = render(ui(true));
    await waitFor(() => expect(choice("Model", "Sonnet 4.6")).toBeChecked());
    rerender(ui(false));
    catalog.doc.backends.claude.default_model = "haiku";
    await refetch(qc);
    // Query notifications are batched on a timer; deliver them while closed.
    await act(() => new Promise((resolve) => setTimeout(resolve, 0)));
    rerender(ui(true));
    await waitFor(() => expect(choice("Model", "Haiku 4.5")).toBeChecked());
    expect(choice("Effort", "Medium")).toBeChecked();
  });

  it("keeps a selected effort and Fast mode visible when the model stops offering them", async () => {
    const catalog = mutableCatalog();
    const { qc } = renderWithQuery(<NewAgentModal open onClose={() => {}} />);
    await waitFor(() => expect(choice("Model", "Sonnet 4.6")).toBeChecked());
    choose("Backend", "Codex");
    choose("Effort", "Low");
    fireEvent.click(screen.getByLabelText(/Fast mode/));
    Object.assign(catalog.doc.backends.codex.models, { "gpt-4o": { name: "GPT-4o", model: "gpt-4o", efforts: [] } });
    await refetch(qc);
    await waitFor(() => expect(choice("Effort", "low (unavailable)")).toBeChecked());
    const launch = screen.getByRole("button", { name: "Launch" });
    expect(launch).toBeDisabled();
    fireEvent.submit(launch.closest("form")!);
    choose("Effort", "No effort setting");
    expect(launch).toBeDisabled();
    fireEvent.click(screen.getByLabelText("Fast mode (unavailable)"));
    expect(screen.getByText("No effort setting")).toBeInTheDocument();
    await clickLaunch();
    await waitFor(() => expect(catalog.launches).toHaveLength(1));
    expect(catalog.launches[0]).toMatchObject({ model: "gpt-4o", fast: false });
    expect(catalog.launches[0]).not.toHaveProperty("effort");
  });

  it("does not erase a saved effort from an edited launch when all levels are removed", async () => {
    const catalog = mutableCatalog();
    const configured: Record<string, unknown>[] = [];
    const { qc } = renderWithQuery(
      <NewAgentModal open onClose={() => {}} groupPicker={false} configureLabel="Apply changes"
        initialLaunch={{ role: "reviewer", backend: "claude", model: "haiku", effort: "high", name: "Cy" }}
        onConfigure={(params) => configured.push({ ...params })} />,
    );
    await waitFor(() => expect(choice("Effort", "High")).toBeChecked());
    const apply = screen.getByRole("button", { name: "Apply changes" });
    await waitFor(() => expect(apply).toBeEnabled());
    const levels = catalog.doc.backends.claude.models.haiku;
    Object.assign(catalog.doc.backends.claude.models, { haiku: { name: "Haiku 4.5", model: "claude-haiku-4-5", efforts: [] } });
    await refetch(qc);
    await waitFor(() => expect(choice("Effort", "high (unavailable)")).toBeChecked());
    expect(apply).toBeDisabled();
    fireEvent.submit(apply.closest("form")!);
    expect(configured).toHaveLength(0);
    Object.assign(catalog.doc.backends.claude.models, { haiku: levels });
    await refetch(qc);
    await waitFor(() => expect(choice("Effort", "High")).toBeChecked());
    fireEvent.click(apply);
    expect(configured).toHaveLength(1);
    expect(configured[0]).toMatchObject({ model: "haiku", effort: "high" });
  });

  it("reports a failed catalog refresh beside the retained choices and recovers without changing them", async () => {
    const catalog = mutableCatalog();
    const { qc } = renderWithQuery(<NewAgentModal open onClose={() => {}} />);
    await waitFor(() => expect(choice("Model", "Sonnet 4.6")).toBeChecked());
    choose("Model", "Haiku 4.5");
    choose("Effort", "High");
    catalog.fail = true;
    await refetch(qc);
    const alert = await screen.findByText(/Backends could not be refreshed/);
    expect(choice("Model", "Haiku 4.5")).toBeChecked();
    catalog.fail = false;
    fireEvent.click(within(alert).getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(screen.queryByText(/Backends could not be refreshed/)).toBeNull());
    expect(choice("Model", "Haiku 4.5")).toBeChecked();
    expect(choice("Effort", "High")).toBeChecked();
  });

  it("holds a saved effort and Fast mode while the first catalog load fails", async () => {
    const catalog = mutableCatalog();
    catalog.fail = true;
    const configured: Record<string, unknown>[] = [];
    renderWithQuery(
      <NewAgentModal open onClose={() => {}} groupPicker={false} configureLabel="Apply changes"
        initialLaunch={{ role: "reviewer", backend: "codex", model: "gpt-4o", effort: "low", fast: true, name: "Cy" }}
        onConfigure={(params) => configured.push({ ...params })} />,
    );
    const alert = await screen.findByText(/Backends could not be loaded/);
    await waitFor(() => expect(screen.getByLabelText("Project")).toHaveValue("my-app"));
    await waitFor(() => expect(choice("Persona", "Reviewer")).toBeChecked());
    const apply = screen.getByRole("button", { name: "Apply changes" });
    expect(apply).toBeDisabled();
    fireEvent.submit(apply.closest("form")!);
    expect(configured).toHaveLength(0);
    catalog.fail = false;
    fireEvent.click(within(alert).getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(choice("Effort", "Low")).toBeChecked());
    fireEvent.click(apply);
    expect(configured[0]).toMatchObject({ model: "gpt-4o", effort: "low", fast: true });
  });

  it("keeps Model default selected when the model gains a default effort", async () => {
    const catalog = mutableCatalog();
    const undecided = { name: "Undecided", model: "undecided", efforts: ["low", "high"] };
    Object.assign(catalog.doc.backends.claude.models, { undecided });
    const { qc } = renderWithQuery(<NewAgentModal open onClose={() => {}} />);
    await waitFor(() => expect(choice("Model", "Sonnet 4.6")).toBeChecked());
    choose("Model", "Undecided");
    Object.assign(catalog.doc.backends.claude.models, { undecided: { ...undecided, name: "Decided", default_effort: "high" } });
    await refetch(qc);
    await waitFor(() => expect(choice("Model", "Decided")).toBeChecked());
    expect(choice("Effort", "Model default")).toBeChecked();
    await clickLaunch();
    await waitFor(() => expect(catalog.launches).toHaveLength(1));
    expect(catalog.launches[0]).not.toHaveProperty("effort");
  });

  it("waits for saved configuration before choosing a fallback persona", async () => {
    let release!: () => void;
    const config = new Promise<Response>((resolve) => {
      release = () => resolve(HttpResponse.json({ default_role: "reviewer", default_project: "billing" }));
    });
    server.use(http.get("/api/config", () => config));

    renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    expect(screen.getByRole("button", { name: "Launch" })).toBeDisabled();

    release();
    await waitFor(() => expect(choice("Persona", "Reviewer")).toBeChecked());
    expect(screen.getByRole("button", { name: "Launch" })).toBeEnabled();
  });

  // FS-01.A30: the internal role id never becomes an automatically shown name.
  it("uses the ordinary server name suggestion for No persona", async () => {
    let sent: Record<string, unknown> | undefined;
    server.use(
      http.get("/api/roles", () => HttpResponse.json({ default: { title:"Default", system_prompt:"", skip_permissions:null, chuck_aware:true } })),
      http.get("/api/config", () => HttpResponse.json({ default_role:"default" })),
      http.post("/api/sessions", async ({ request }) => {
        sent = await request.json() as Record<string, unknown>;
        return HttpResponse.json({ agent:{ agent_id:"a_default", name:"Atlas" } }, { status:201 });
      }),
    );
    renderWithQuery(<NewAgentModal open onClose={() => {}} />);
    await screen.findByRole("radio", { name:"No persona" });
    await waitFor(() => expect(screen.getByRole("button", { name:"Launch" })).toBeEnabled());
    await openOptions();
    expect(screen.getByLabelText("Name")).toHaveValue("");
    fireEvent.click(screen.getByRole("button", { name:"Launch" }));
    await waitFor(() => expect(sent).toBeDefined());
    expect(sent?.role).toBe("default");
    expect(sent).not.toHaveProperty("name");
  });

  it("preserves an explicit persona through config and role refetches", async () => {
    server.use(http.get("/api/config", () => HttpResponse.json({ default_role: "implementer" })));
    const { qc } = renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();
    choose("Persona", "Reviewer");

    await qc.refetchQueries({ queryKey: ["config"] });
    await qc.refetchQueries({ queryKey: ["roles"] });
    expect(choice("Persona", "Reviewer")).toBeChecked();
  });

  it("retains a removed explicit persona as unavailable and blocks launch", async () => {
    let currentRoles = {
      implementer: { title: "Implementer", system_prompt: "", skip_permissions: null },
      "implementer-copy": { title: "Implementer", system_prompt: "", skip_permissions: null },
      reviewer: { title: "Reviewer", system_prompt: "", skip_permissions: null },
    };
    server.use(
      http.get("/api/config", () => HttpResponse.json({ default_role: "implementer" })),
      http.get("/api/roles", () => HttpResponse.json(currentRoles)),
    );
    const { qc } = renderWithQuery(<NewAgentModal open={true} onClose={() => {}} />);
    await screen.findByRole("radio", { name: "Implementer (implementer)" });
    await openOptions();
    choose("Persona", "Reviewer");
    currentRoles = { implementer: { title: "Implementer", system_prompt: "", skip_permissions: null } };
    await qc.refetchQueries({ queryKey: ["roles"] });
    await qc.setQueryData(["roles"], currentRoles);

    await waitFor(() => {
      expect(screen.getByRole("radio", { name: "reviewer (unavailable)" })).toBeInTheDocument();
      expect(screen.getByText("This persona is unavailable. Choose another persona.")).toBeInTheDocument();
    });
    expect(screen.getByRole("button", { name: "Launch" })).toBeDisabled();
  });
});

// FS-21.R62: editing a room launch draft reopens these settings with its
// saved values; catalog defaults must not overwrite the saved model or effort
// once backends load.
describe("NewAgentModal prefilled launch", () => {
  it("returns the saved launch choices unchanged", async () => {
    let configured: Record<string, unknown> | null = null;
    renderWithQuery(
      <NewAgentModal open onClose={() => undefined} groupPicker={false} initialProject="billing" configureLabel="Apply changes"
        initialLaunch={{ role: "reviewer", backend: "codex", model: "gpt-4o", effort: "low", name: "Cy" }}
        onConfigure={(params) => { configured = params as unknown as Record<string, unknown>; }} />,
    );
    await waitFor(() => expect(choice("Model", "GPT-4o")).toBeChecked());
    await waitFor(() => expect(choice("Persona", "Reviewer")).toBeChecked());
    expect(screen.getByLabelText(/name/i)).toHaveValue("Cy");
    fireEvent.click(screen.getByRole("button", { name: "Apply changes" }));
    await waitFor(() => expect(configured).not.toBeNull());
    expect(configured).toMatchObject({ role: "reviewer", project: "billing", backend: "codex", model: "gpt-4o", effort: "low", name: "Cy" });
  });
});
