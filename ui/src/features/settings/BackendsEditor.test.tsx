import React from "react";
import { describe, it, expect, beforeAll, afterAll, afterEach } from "vitest";
import { render, screen, fireEvent, waitFor, cleanup, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { setupServer } from "msw/node";
import { http, HttpResponse } from "msw";
import { BackendsEditor } from "./BackendsEditor";
import { BACKEND_SUPPORT_WIRE } from "../../test/backendSupport";
import { BackendSettingsLink, isProviderSetupErrorCode } from "./backendSettingsLink";

// Type selects show the plain provider name (FS-02.R69), the same text as a default backend name,
// so display-value queries name the field kind they mean (a select matches on its option).
const shown = (text: string, tag: "INPUT" | "OPTION") => (value: string, element: Element | null) => value === text && element?.tagName === tag;

const defaultBackendsDoc = {
  version: 2,
  backends: {
    claude: {
      name: "Claude",
      type: "claude-acp",
      default: true,
      default_model: "sonnet",
      models: {
        sonnet: { name: "Sonnet 4.6", model: "claude-sonnet-4-6" },
      },
    },
  },
};

const server = setupServer(
  http.get("/api/backends", () => HttpResponse.json({ ...defaultBackendsDoc, backend_support: BACKEND_SUPPORT_WIRE })),
  http.put("/api/backends", () =>
    HttpResponse.json({
      ...defaultBackendsDoc,
      backend_support: BACKEND_SUPPORT_WIRE,
      credentials: { claude: { status: "ok", detail: "" } },
    }),
  ),
);

beforeAll(() => server.listen({ onUnhandledRequest: "bypass" }));
afterEach(() => {
  cleanup();
  server.resetHandlers();
});
afterAll(() => server.close());

function renderWithQuery(ui: React.ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>);
}

describe("BackendsEditor", () => {
  it.each([
    ["skipped", "cli_incompatible", /installed CLI does not support this sign-in check.*Update it/i],
    ["skipped", "status_check_failed", /sign-in status unknown/i],
    ["failed", "not_logged_in", /sign-in needed/i],
  ])("reports the sign-in check result for %s / %s", async (status, detail, guidance) => {
    server.use(http.post("/api/backends/claude/refresh-provider", () => HttpResponse.json({
      credentials: { status, detail },
      catalog: { status: "unchanged", added_count: 0 },
      runtime: { state: "available", source: "detected" },
    })));
    renderWithQuery(<BackendsEditor />);
    const refresh = await screen.findByRole("button", { name: "Refresh provider" });
    await waitFor(() => expect(refresh).toBeEnabled());
    fireEvent.click(refresh);
    expect(await screen.findByText(guidance)).toBeInTheDocument();
  });

  it("keeps the old validator and draft when another writer advances the catalog after refresh", async () => {
    let refreshed = false;
    let putValidator: string | null = null;
    server.use(
      http.get("/api/backends", () => HttpResponse.json({
        ...defaultBackendsDoc, backend_support: BACKEND_SUPPORT_WIRE,
        backends: refreshed ? { claude: { ...defaultBackendsDoc.backends.claude, name: "Concurrent rename" } } : defaultBackendsDoc.backends,
      }, { headers: { ETag: refreshed ? '"refresh"' : '"initial"' } })),
      http.post("/api/backends/claude/refresh-provider", () => {
        refreshed = true;
        return HttpResponse.json({ credentials: { status: "ok" }, catalog: { status: "unchanged", added_count: 0 }, runtime: { state: "available", source: "detected", version: "2.1.300" } }, { headers: { ETag: '"refresh"' } });
      }),
      http.put("/api/backends", ({ request }) => {
        putValidator = request.headers.get("If-Match");
        return HttpResponse.json({ error: { code: "backend_catalog_changed", message: "Catalog changed" } }, { status: 409 });
      }),
    );
    renderWithQuery(<BackendsEditor />);
    const refresh = await screen.findByRole("button", { name: "Refresh provider" });
    await waitFor(() => expect(refresh).toBeEnabled());
    fireEvent.click(refresh);
    await waitFor(() => expect(screen.queryByRole("button", { name: "Checking…" })).not.toBeInTheDocument());
    fireEvent.change(screen.getByDisplayValue(shown("Claude", "INPUT")), { target: { value: "My draft" } });
    expect(await screen.findByRole("button", { name: "Reload saved catalog" })).toBeInTheDocument();
    expect(screen.getByText("Save")).toBeDisabled();
    fireEvent.click(screen.getByText("Save"));
    expect(putValidator).toBeNull();
    expect(screen.getByDisplayValue("My draft")).toBeInTheDocument();
  });

  it("links a typed provider failure to an encoded backend in a separate tab", () => {
    render(<BackendSettingsLink backendId="custom & provider" />);
    const link = screen.getByRole("link", { name: "Open backend settings (opens in a new tab)" });
    expect(link).toHaveAttribute("href", "/settings?tab=backends&backend=custom+%26+provider");
    expect(link).toHaveAttribute("target", "_blank");
    expect(link).toHaveAttribute("rel", "noopener");
    expect(isProviderSetupErrorCode("provider_executable_missing")).toBe(true);
    expect(isProviderSetupErrorCode("prose mentions provider_executable_missing")).toBe(false);
  });

  it("merges imported models after Save & check while retaining newer and unrelated drafts", async () => {
    let release!: () => void;
    const held = new Promise<void>((resolve) => { release = resolve; });
    let committed: typeof defaultBackendsDoc.backends.claude | undefined;
    const other = { ...defaultBackendsDoc.backends.claude, name: "Other", default: false };
    server.use(
      http.get("/api/backends", () => HttpResponse.json({ ...defaultBackendsDoc, backends: { claude: committed ? { ...committed, models: { ...committed.models, imported: { name: "Imported model", model: "imported-model" } } } : defaultBackendsDoc.backends.claude, other }, backend_support: BACKEND_SUPPORT_WIRE }, { headers: { ETag: committed ? '"saved"' : '"initial"' } })),
      http.post("/api/backends/claude/refresh-provider", async ({ request }) => {
        const body = await request.json() as { backend: typeof defaultBackendsDoc.backends.claude };
        await held;
        committed = body.backend;
        return HttpResponse.json({ backend: committed, credentials: { status: "ok" }, catalog: { status: "added", added_count: 1 }, runtime: { state: "available", source: "detected" } }, { headers: { ETag: '"saved"' } });
      }),
    );
    renderWithQuery(<BackendsEditor />);
    fireEvent.change(await screen.findByDisplayValue(shown("Claude", "INPUT")), { target: { value: "Submitted name" } });
    fireEvent.change(screen.getByDisplayValue(shown("Other", "INPUT")), { target: { value: "Unrelated draft" } });
    fireEvent.click(screen.getAllByRole("button", { name: "Save & check" })[0]);
    await screen.findByRole("button", { name: "Saving & checking…" });
    fireEvent.change(screen.getByDisplayValue("Submitted name"), { target: { value: "Newer edit" } });
    release();
    expect(await screen.findByDisplayValue("Imported model")).toBeInTheDocument();
    expect(screen.getByDisplayValue("Newer edit")).toBeInTheDocument();
    expect(screen.getByDisplayValue("Unrelated draft")).toBeInTheDocument();
    expect(committed?.name).toBe("Submitted name");
  });

  it("renders backend name from GET /api/backends", async () => {
    renderWithQuery(<BackendsEditor />);
    expect(await screen.findByDisplayValue(shown("Claude", "INPUT"))).toBeInTheDocument();
  });

  it("does not crash when a malformed response contains null collections", async () => {
    server.use(
      http.get("/api/backends", () => HttpResponse.json({ version: 2, backends: { claude: { ...defaultBackendsDoc.backends.claude, models: null } } })),
    );
    renderWithQuery(<BackendsEditor />);
    expect(await screen.findByDisplayValue(shown("Claude", "INPUT"))).toBeInTheDocument();
    expect(screen.getByText("+ Add model")).toBeInTheDocument();
  });

  it("shows ok cred chip after Save", async () => {
    renderWithQuery(<BackendsEditor />);
    await screen.findByDisplayValue(shown("Claude", "INPUT"));

    fireEvent.click(screen.getByText("Save"));

    expect(await screen.findByText("ok")).toBeInTheDocument();
  });

  // FS-09.R82/A51 — a blank display name is refused on save as on create; the draft stays.
  it("refuses to save a blank backend display name and keeps the draft", async () => {
    let puts = 0;
    server.use(http.put("/api/backends", () => { puts++; return HttpResponse.json({}); }));
    renderWithQuery(<BackendsEditor />);
    const name = await screen.findByDisplayValue(shown("Claude", "INPUT"));

    fireEvent.change(name, { target: { value: "   " } });
    fireEvent.click(screen.getByText("Save"));

    expect(await screen.findByText("Enter a name for backend claude.")).toBeInTheDocument();
    expect(puts).toBe(0);
    expect(name).toHaveValue("   ");
  });

  // J9: an empty provider model string is named in the person's terms on its
  // own row, not as the server's internal keys beside Save.
  it("refuses to save an empty provider model string and marks its row", async () => {
    let puts = 0;
    server.use(http.put("/api/backends", () => { puts++; return HttpResponse.json({}); }));
    renderWithQuery(<BackendsEditor />);
    await screen.findByDisplayValue(shown("Claude", "INPUT"));

    fireEvent.click(screen.getByText("+ Add model"));
    fireEvent.click(screen.getByText("Save"));

    expect(await screen.findByText("Enter a provider model string for New model in Claude.")).toBeInTheDocument();
    expect(screen.getByText(/Enter the provider model string, for example/)).toBeInTheDocument();
    expect(puts).toBe(0);
  });

  it("shows the server's field error when a save is refused", async () => {
    server.use(
      http.put("/api/backends", () =>
        HttpResponse.json({ error: "validation_failed", errors: [{ field: "backends.claude.name", code: "required", message: "display name is required" }] }, { status: 400 }),
      ),
    );
    renderWithQuery(<BackendsEditor />);
    await screen.findByDisplayValue(shown("Claude", "INPUT"));

    fireEvent.click(screen.getByText("Save"));

    expect(await screen.findByText("backends.claude.name: display name is required")).toBeInTheDocument();
  });

  it("shows failed cred chip when credentials fail", async () => {
    server.use(
      http.put("/api/backends", () =>
        HttpResponse.json({
          ...defaultBackendsDoc,
          credentials: { claude: { status: "failed", detail: "invalid_api_key" } },
        }),
      ),
    );
    renderWithQuery(<BackendsEditor />);
    await screen.findByDisplayValue(shown("Claude", "INPUT"));

    fireEvent.click(screen.getByText("Save"));

    expect(await screen.findByText("failed")).toBeInTheDocument();
  });

  // FS-09.R37/A14 — the model editor lets a person declare/reorder effort levels
  // and choose the default from among them.
  it("edits a model's effort levels and default in the expanded editor", async () => {
    renderWithQuery(<BackendsEditor />);
    await screen.findByDisplayValue(shown("Claude", "INPUT"));

    // Expand the sonnet model row's env/effort editor (the ▾ toggle button).
    fireEvent.click(screen.getByRole("button", { name: "Model settings" }));

    const levels = screen.getByPlaceholderText("low, medium, high") as HTMLInputElement;
    for (const character of "low, medium, high") {
      fireEvent.change(levels, { target: { value: levels.value + character } });
    }
    await waitFor(() => expect(levels.value).toBe("low, medium, high"));

    // The default-effort select now appears and seeds to the first level.
    const defaultSelect = screen.getByText("Default effort").parentElement!.querySelector("select") as HTMLSelectElement;
    expect(Array.from(defaultSelect.options).map((o) => o.value)).toEqual(["low", "medium", "high"]);
    await waitFor(() => expect(defaultSelect.value).toBe("low"));

    fireEvent.change(defaultSelect, { target: { value: "medium" } });
    await waitFor(() => expect(defaultSelect.value).toBe("medium"));
  });

  // FS-09.R45/A18 — a claude-acp backend offers the configured-model import
  // opt-in with Claude-specific copy, and the toggle updates its state.
  it("offers the Claude configured-model import toggle on a claude-acp backend", async () => {
    renderWithQuery(<BackendsEditor />);
    await screen.findByDisplayValue(shown("Claude", "INPUT"));

    const toggle = screen.getByLabelText(/Import configured models from Claude on startup/) as HTMLInputElement;
    expect(toggle.checked).toBe(false);
    fireEvent.click(toggle);
    await waitFor(() => expect(toggle.checked).toBe(true));
  });

  it("offers every backend type in the type dropdown", async () => {
    renderWithQuery(<BackendsEditor />);
    await screen.findByDisplayValue(shown("Claude", "INPUT"));

    const typeSelect = screen.getByDisplayValue(shown("Claude", "OPTION")) as HTMLSelectElement;
    const values = Array.from(typeSelect.options).map((o) => o.value);
    expect(values).toEqual(["claude-acp", "codex-acp", "opencode-acp", "antigravity-acp"]);
  });

  // ---- Add backend dialog (FS-04.A20 / R40) ----

  const codexStarter = {
    name: "Codex / OpenAI",
    type: "codex-acp",
    default: false,
    default_model: "gpt-5.6-sol",
    models: { "gpt-5.6-sol": { name: "GPT-5.6-Sol", model: "gpt-5.6-sol" } },
  };

  async function openAddDialog() {
    renderWithQuery(<BackendsEditor />);
    await screen.findByDisplayValue(shown("Claude", "INPUT"));
    fireEvent.click(screen.getByText("Add backend"));
    return screen.findByLabelText("Provider");
  }

  it("suggests the chosen provider's name and creates only that backend", async () => {
    let created: { backend_id: string; name: string; type: string; connect_native_configuration?: boolean } | null = null;
    server.use(
      http.post("/api/backends", async ({ request }) => {
        created = (await request.json()) as typeof created;
        return HttpResponse.json({ backend_id: "codex-openai", backend: codexStarter }, { status: 201 });
      }),
    );

    const providerSelect = (await openAddDialog()) as HTMLSelectElement;
    // A Claude default gives a Claude name; choosing Codex re-suggests Codex.
    expect((screen.getByLabelText("Name") as HTMLInputElement).value).toBe("Claude");
    fireEvent.change(providerSelect, { target: { value: "codex-acp" } });
    await waitFor(() => expect((screen.getByLabelText("Name") as HTMLInputElement).value).toBe("Codex / OpenAI"));

    fireEvent.click(screen.getByRole("button", { name: "Add backend" }));
    await waitFor(() => expect(created).not.toBeNull());
    expect(created!).toMatchObject({ name: "Codex / OpenAI", type: "codex-acp", connect_native_configuration: false });

    // The created card is merged in with its usable starter model, and the
    // existing backend is still there.
    expect(await screen.findByDisplayValue(shown("Codex / OpenAI", "INPUT"))).toBeInTheDocument();
    expect(screen.getByDisplayValue("gpt-5.6-sol")).toBeInTheDocument();
    expect(screen.getByDisplayValue(shown("Claude", "INPUT"))).toBeInTheDocument();
  });

  // FS-09.R87: Antigravity is offered only here, as an explicit opt-in create
  // that uses the installed agy sign-in and never asks to connect a native
  // configuration.
  it("creates an Antigravity backend with sign-in guidance and no native connection", async () => {
    let created: { type: string; connect_native_configuration?: boolean } | null = null;
    server.use(
      http.post("/api/backends", async ({ request }) => {
        created = (await request.json()) as typeof created;
        return HttpResponse.json(
          {
            backend_id: "antigravity",
            backend: {
              name: "Antigravity",
              type: "antigravity-acp",
              default: false,
              default_model: "gemini-4-hydrogen",
              models: { "gemini-4-hydrogen": { name: "Gemini 4 Hydrogen", model: "gemini-4-hydrogen", efforts: [] } },
            },
          },
          { status: 201 },
        );
      }),
    );
    const providerSelect = (await openAddDialog()) as HTMLSelectElement;
    expect(screen.queryByText(/its Google sign-in/)).not.toBeInTheDocument();
    fireEvent.change(providerSelect, { target: { value: "antigravity-acp" } });
    await waitFor(() => expect((screen.getByLabelText("Name") as HTMLInputElement).value).toBe("Antigravity"));
    expect(screen.getByText(/its Google sign-in/)).toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: "Use my native configuration" })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Add backend" }));
    await waitFor(() => expect(created).not.toBeNull());
    expect(created!).toMatchObject({ type: "antigravity-acp", connect_native_configuration: false });
    expect(await screen.findByDisplayValue("gemini-4-hydrogen")).toBeInTheDocument();
  });

  // The whole-catalog draft is browser-local: creating one backend must not
  // submit, save, or discard an unrelated unsaved edit.
  it("preserves an unrelated dirty draft across a create", async () => {
    let created = false;
    server.use(
      http.get("/api/backends", () => HttpResponse.json({
        ...defaultBackendsDoc, backend_support: BACKEND_SUPPORT_WIRE,
        backends: created ? { ...defaultBackendsDoc.backends, "codex-openai": codexStarter } : defaultBackendsDoc.backends,
      }, { headers: { ETag: created ? '"created"' : '"original"' } })),
      http.post("/api/backends", () => {
        created = true;
        return HttpResponse.json({ backend_id: "codex-openai", backend: codexStarter }, { status: 201, headers: { ETag: '"created"' } });
      }),
    );
    renderWithQuery(<BackendsEditor />);
    const nameInput = (await screen.findByDisplayValue(shown("Claude", "INPUT"))) as HTMLInputElement;
    fireEvent.change(nameInput, { target: { value: "Renamed but unsaved" } });

    fireEvent.click(screen.getByText("Add backend"));
    await screen.findByLabelText("Provider");
    fireEvent.click(screen.getByRole("button", { name: "Add backend" }));

    expect(await screen.findByDisplayValue(shown("Codex / OpenAI", "INPUT"))).toBeInTheDocument();
    expect(screen.getByDisplayValue("Renamed but unsaved")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: "Save", exact: true })).toBeEnabled());
  });

  it("keeps a stale draft fenced when adding another backend", async () => {
    let created = false;
    server.use(
      http.get("/api/backends", () => HttpResponse.json({
        ...defaultBackendsDoc, backend_support: BACKEND_SUPPORT_WIRE,
        backends: created ? {
          claude: { ...defaultBackendsDoc.backends.claude, name: "Renamed in another tab" },
          "codex-openai": codexStarter,
          other: { ...codexStarter, name: "Added in another tab" },
        } : defaultBackendsDoc.backends,
      }, { headers: { ETag: created ? '"created-after-concurrent-edit"' : '"original"' } })),
      http.post("/api/backends", () => {
        created = true;
        return HttpResponse.json({ backend_id: "codex-openai", backend: codexStarter }, { status: 201, headers: { ETag: '"created-after-concurrent-edit"' } });
      }),
    );
    renderWithQuery(<BackendsEditor />);
    fireEvent.change(await screen.findByDisplayValue(shown("Claude", "INPUT")), { target: { value: "My unsaved edit" } });
    fireEvent.click(screen.getByRole("button", { name: "Add backend" }));
    await screen.findByLabelText("Provider");
    fireEvent.click(screen.getByRole("button", { name: "Add backend" }));
    expect(await screen.findByText(/Your draft is preserved/)).toBeInTheDocument();
    expect(screen.getByDisplayValue("My unsaved edit")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Save", exact: true })).toBeDisabled();
  });

  it("keeps model environment rows distinct and validates duplicates before saving", async () => {
    const saved = defaultBackendsDoc.backends.claude;
    const backend = {
      ...saved, env: { FIRST_TOKEN: "backend value" },
      models: { sonnet: { ...saved.models.sonnet, env: { FIRST_TOKEN: "first", SECOND_TOKEN: "second" } } },
    };
    let written: unknown;
    server.use(
      http.get("/api/backends", () => HttpResponse.json({ ...defaultBackendsDoc, backends: { claude: backend }, backend_support: BACKEND_SUPPORT_WIRE })),
      http.put("/api/backends", async ({ request }) => {
        written = await request.json();
        return HttpResponse.json(written);
      }),
    );
    renderWithQuery(<BackendsEditor />);
    await screen.findByDisplayValue(shown("Claude", "INPUT"));
    fireEvent.click(screen.getByRole("button", { name: "Model settings" }));
    const disclosure = screen.getByText("Environment overrides");
    fireEvent.click(disclosure);
    const env = within(disclosure.parentElement!);
    const [first, second] = env.getAllByLabelText("Variable value");
    fireEvent.click(env.getAllByRole("button", { name: "show" })[0]);
    expect(first).toHaveAttribute("type", "text");
    fireEvent.click(env.getAllByRole("button", { name: "Remove variable" })[0]);
    expect(env.getByLabelText("Variable value")).toBe(second);
    expect(second).toHaveAttribute("type", "password");
    const name = env.getByLabelText("Variable name");
    name.focus();
    fireEvent.change(name, { target: { value: "" } });
    expect(name).toHaveFocus();
    expect(second).toHaveValue("second");
    fireEvent.change(name, { target: { value: "FIRST_TOKEN" } });
    fireEvent.click(env.getByRole("button", { name: "+ Env var" }));
    const blank = env.getAllByLabelText("Variable name")[1];
    fireEvent.change(blank, { target: { value: " FIRST_TOKEN " } });
    fireEvent.click(screen.getByRole("button", { name: "Save", exact: true }));
    expect(screen.getByText(/Use FIRST_TOKEN only once/)).toBeInTheDocument();
    expect(written).toBeUndefined();
    fireEvent.change(blank, { target: { value: "OTHER" } });
    fireEvent.change(env.getAllByLabelText("Variable value")[1], { target: { value: "another value" } });
    fireEvent.click(screen.getByRole("button", { name: "Save", exact: true }));
    await waitFor(() => expect(written).toMatchObject({ backends: {
      claude: { env: { FIRST_TOKEN: "backend value" }, models: { sonnet: { env: { FIRST_TOKEN: "second", OTHER: "another value" } } } },
    } }));
  });

  it("keeps the dialog open with the server message when creation fails", async () => {
    server.use(
      http.post("/api/backends", () =>
        HttpResponse.json({ errors: [{ field: "backend_id", message: "backend id must be a slug" }] }, { status: 400 }),
      ),
    );
    await openAddDialog();
    fireEvent.click(screen.getByRole("button", { name: "Add backend" }));

    expect(await screen.findByText(/backend id must be a slug/)).toBeInTheDocument();
    expect(screen.getByLabelText("Provider")).toBeInTheDocument();
  });

  // FS-04.A20: create-and-connect returns a connected backend; a connection
  // failure still leaves it saved, visible, and retryable.
  it("reports a connected create and a saved-but-unbound failure", async () => {
    server.use(
      http.post("/api/backends", async ({ request }) => {
        const body = (await request.json()) as { name: string };
        return HttpResponse.json(
          {
            backend_id: "codex-openai",
            backend: { ...codexStarter, name: body.name },
            connection: { status: "connected", model_sync_enabled: true, models_added: 4 },
          },
          { status: 201 },
        );
      }),
    );
    const providerSelect = (await openAddDialog()) as HTMLSelectElement;
    fireEvent.change(providerSelect, { target: { value: "codex-acp" } });
    fireEvent.click(screen.getByRole("checkbox", { name: "Use my native configuration" }));
    fireEvent.click(screen.getByRole("button", { name: "Add backend" }));

    expect(await screen.findByText(/imported 4 configured models/)).toBeInTheDocument();
    expect(screen.getByText(/not a check of availability or entitlement/)).toBeInTheDocument();

    cleanup();
    server.use(
      http.post("/api/backends", () =>
        HttpResponse.json(
          {
            backend_id: "codex-openai",
            backend: codexStarter,
            connection: { status: "unbound", error: { code: "source_not_found", message: "no native configuration found" } },
          },
          { status: 201 },
        ),
      ),
    );
    const retrySelect = (await openAddDialog()) as HTMLSelectElement;
    fireEvent.change(retrySelect, { target: { value: "codex-acp" } });
    fireEvent.click(screen.getByRole("checkbox", { name: "Use my native configuration" }));
    fireEvent.click(screen.getByRole("button", { name: "Add backend" }));

    expect(await screen.findByText(/is not connected: no native configuration found/)).toBeInTheDocument();
    // The valid backend is still created and rendered so the person can retry.
    expect(screen.getByDisplayValue(shown("Codex / OpenAI", "INPUT"))).toBeInTheDocument();
  });

  // FS-08.A11 / TS-03.R23 / INV §1: a create-and-connect binds the source
  // server-side, so the already-mounted global config-source query is stale and
  // must be refetched — otherwise a sibling backend's panel would still read
  // bindings:[] and the new card would offer to connect an already-bound source.
  it("refetches the config-source query after a connected create", async () => {
    let sourceGets = 0;
    server.use(
      http.get("/api/config-sources", () => {
        sourceGets += 1;
        return HttpResponse.json({
          bindings: sourceGets === 1
            ? []
            : [{ backend_id: "codex-openai", provider: "codex", mode: "linked", root: "/native/codex", health: "ok", stale: false }],
          candidates: [],
        });
      }),
      http.post("/api/backends", () =>
        HttpResponse.json(
          {
            backend_id: "codex-openai",
            backend: codexStarter,
            connection: { status: "connected", model_sync_enabled: true, models_added: 1 },
          },
          { status: 201 },
        ),
      ),
    );

    renderWithQuery(<BackendsEditor />);
    await screen.findByDisplayValue(shown("Claude", "INPUT"));
    // The seeded claude-acp backend mounts the global config-source query once.
    await waitFor(() => expect(sourceGets).toBeGreaterThanOrEqual(1));
    const before = sourceGets;

    fireEvent.click(screen.getByText("Add backend"));
    fireEvent.change(await screen.findByLabelText("Provider"), { target: { value: "codex-acp" } });
    fireEvent.click(screen.getByRole("checkbox", { name: "Use my native configuration" }));
    fireEvent.click(screen.getByRole("button", { name: "Add backend" }));

    await waitFor(() => expect(sourceGets).toBeGreaterThan(before));
    expect(await screen.findByText("/native/codex")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Use my Codex configuration" })).not.toBeInTheDocument();
  });

  it("only offers native configuration for federated providers", async () => {
    const providerSelect = (await openAddDialog()) as HTMLSelectElement;
    expect(screen.getByRole("checkbox", { name: "Use my native configuration" })).toBeInTheDocument();

    fireEvent.change(providerSelect, { target: { value: "opencode-acp" } });
    await waitFor(() =>
      expect(screen.queryByRole("checkbox", { name: "Use my native configuration" })).not.toBeInTheDocument(),
    );
  });

  it("changes nothing when the dialog is cancelled", async () => {
    let posts = 0;
    server.use(http.post("/api/backends", () => { posts += 1; return HttpResponse.json({}, { status: 201 }); }));
    await openAddDialog();
    fireEvent.click(screen.getByText("Cancel"));

    await waitFor(() => expect(screen.queryByLabelText("Provider")).not.toBeInTheDocument());
    expect(posts).toBe(0);
    expect(screen.getByDisplayValue(shown("Claude", "INPUT"))).toBeInTheDocument();
  });

  // ---- Model capability controls (FS-09.R62 / A32) ----

  function fastCheckbox() {
    return screen.getByText("Fast mode capability").parentElement!.querySelector("input") as HTMLInputElement;
  }

  it("keeps fast known when chat is valid and terminal metadata is malformed", async () => {
    server.use(http.get("/api/backends", () => HttpResponse.json({
      ...defaultBackendsDoc,
      backend_support: {
        "claude-acp": {
          chat: { available: true, effort: false, fast: true },
          terminal: { available: true, effort: "invalid", fast: false },
        },
      },
    })));
    renderWithQuery(<BackendsEditor />);
    await screen.findByDisplayValue(shown("Claude", "INPUT"));
    fireEvent.click(screen.getByRole("button", { name: "Model settings" }));

    expect(screen.getByRole("status").textContent).toContain("Effort support could not be loaded.");
    expect(screen.getByRole("status").textContent).not.toContain("Fast support could not be loaded.");
    expect(screen.queryByPlaceholderText("low, medium, high")).not.toBeInTheDocument();
    expect(fastCheckbox().disabled).toBe(false);
  });

  it("keeps effort known when terminal is valid and chat metadata is malformed", async () => {
    server.use(http.get("/api/backends", () => HttpResponse.json({
      ...defaultBackendsDoc,
      backend_support: {
        "claude-acp": {
          chat: { available: true, effort: "invalid", fast: false },
          terminal: { available: true, effort: true, fast: false },
        },
      },
    })));
    renderWithQuery(<BackendsEditor />);
    await screen.findByDisplayValue(shown("Claude", "INPUT"));
    fireEvent.click(screen.getByRole("button", { name: "Model settings" }));

    expect(screen.getByRole("status").textContent).not.toContain("Effort support could not be loaded.");
    expect(screen.getByRole("status").textContent).toContain("Fast support could not be loaded.");
    expect(screen.getByPlaceholderText("low, medium, high")).toBeInTheDocument();
    expect(screen.queryByText("Fast mode capability")).not.toBeInTheDocument();
  });

  it("lets a supported Claude model gain effort and fast declarations", async () => {
    renderWithQuery(<BackendsEditor />);
    await screen.findByDisplayValue(shown("Claude", "INPUT"));
    fireEvent.click(screen.getByRole("button", { name: "Model settings" }));

    const levels = screen.getByPlaceholderText("low, medium, high") as HTMLInputElement;
    expect(levels.disabled).toBe(false);
    fireEvent.change(levels, { target: { value: "low, high" } });
    await waitFor(() => expect(levels.value).toBe("low, high"));

    const fast = fastCheckbox();
    expect(fast.disabled).toBe(false);
    fireEvent.click(fast);
    await waitFor(() => expect(fast.checked).toBe(true));
  });

  it("preserves and explains now-unsupported values after changing type to OpenCode, offers explicit clearing, and saves after clearing", async () => {
    let putBody: { backends: Record<string, { models: Record<string, { efforts?: string[]; default_effort?: string; fast?: boolean }> }> } | null = null;
    server.use(
      http.put("/api/backends", async ({ request }) => {
        putBody = (await request.json()) as typeof putBody;
        return HttpResponse.json({ ...defaultBackendsDoc, backend_support: BACKEND_SUPPORT_WIRE, credentials: {} });
      }),
    );
    renderWithQuery(<BackendsEditor />);
    await screen.findByDisplayValue(shown("Claude", "INPUT"));
    fireEvent.click(screen.getByRole("button", { name: "Model settings" }));
    fireEvent.change(screen.getByPlaceholderText("low, medium, high"), { target: { value: "low, high" } });
    await waitFor(() => expect((screen.getByPlaceholderText("low, medium, high") as HTMLInputElement).value).toBe("low, high"));
    fireEvent.click(fastCheckbox());
    await waitFor(() => expect(fastCheckbox().checked).toBe(true));

    const typeSelect = screen.getByDisplayValue(shown("Claude", "OPTION")) as HTMLSelectElement;
    fireEvent.change(typeSelect, { target: { value: "opencode-acp" } });

    // The values stay, but as disabled controls with a reason and a clear action.
    await waitFor(() => expect(screen.getAllByText("This backend type doesn't support this.")).toHaveLength(2));
    const stillLevels = screen.getByDisplayValue("low, high") as HTMLInputElement;
    expect(stillLevels.disabled).toBe(true);
    const stillFast = fastCheckbox();
    expect(stillFast.checked).toBe(true);
    expect(stillFast.disabled).toBe(true);

    fireEvent.click(screen.getByText("Clear effort levels"));
    fireEvent.click(screen.getByText("Clear fast mode"));

    await waitFor(() => expect(screen.queryByDisplayValue("low, high")).not.toBeInTheDocument());
    expect(screen.queryByText("Fast mode capability")).not.toBeInTheDocument();

    fireEvent.click(screen.getByText("Save"));
    await waitFor(() => expect(putBody).not.toBeNull());
    const savedModel = putBody!.backends.claude.models.sonnet;
    expect(savedModel.efforts).toEqual([]);
    expect(savedModel.default_effort).toBeUndefined();
    expect(savedModel.fast).toBe(false);
  });

  it("shows a collapsed model's now-unsupported declaration without expanding it", async () => {
    server.use(http.get("/api/backends", () => HttpResponse.json({
      version: 2,
      backend_support: BACKEND_SUPPORT_WIRE,
      backends: { claude: { ...defaultBackendsDoc.backends.claude, models: { sonnet: { name: "Sonnet", model: "s", efforts: ["low", "high"], default_effort: "low" } } } },
    })));
    renderWithQuery(<BackendsEditor />);
    await screen.findByDisplayValue(shown("Claude", "INPUT"));
    expect(screen.queryByText("Clear effort levels")).not.toBeInTheDocument();
    fireEvent.change(screen.getByDisplayValue(shown("Claude", "OPTION")), { target: { value: "opencode-acp" } });
    expect(await screen.findByText("Clear effort levels")).toBeInTheDocument();
  });

  it("retains unsupported values when switching back to a supporting type before clearing", async () => {
    renderWithQuery(<BackendsEditor />);
    await screen.findByDisplayValue(shown("Claude", "INPUT"));
    fireEvent.click(screen.getByRole("button", { name: "Model settings" }));
    fireEvent.change(screen.getByPlaceholderText("low, medium, high"), { target: { value: "low, high" } });
    await waitFor(() => expect((screen.getByPlaceholderText("low, medium, high") as HTMLInputElement).value).toBe("low, high"));

    const typeSelect = screen.getByDisplayValue(shown("Claude", "OPTION")) as HTMLSelectElement;
    fireEvent.change(typeSelect, { target: { value: "opencode-acp" } });
    await waitFor(() => expect(screen.getByDisplayValue("low, high")).toBeInTheDocument());

    fireEvent.change(typeSelect, { target: { value: "claude-acp" } });
    await waitFor(() => expect((screen.getByPlaceholderText("low, medium, high") as HTMLInputElement).value).toBe("low, high"));
  });

  it("does not let an empty model under OpenCode gain declarations through the controls", async () => {
    server.use(
      http.get("/api/backends", () =>
        HttpResponse.json({
          version: 2,
          backends: {
            oc: {
              name: "OC",
              type: "opencode-acp",
              default: true,
              default_model: "m1",
              models: { m1: { name: "Model 1", model: "oc-model" } },
            },
          },
          backend_support: BACKEND_SUPPORT_WIRE,
        }),
      ),
    );
    renderWithQuery(<BackendsEditor />);
    await screen.findByDisplayValue("OC");
    fireEvent.click(screen.getByRole("button", { name: "Model settings" }));

    expect(screen.queryByPlaceholderText("low, medium, high")).not.toBeInTheDocument();
    expect(screen.queryByText("Fast mode capability")).not.toBeInTheDocument();
  });

  it("shows retry guidance when backend_support is missing, and Retry refetches support without truncating the unsaved draft or leaking backend_support into the PUT body", async () => {
    let getCount = 0;
    server.use(
      http.get("/api/backends", () => {
        getCount += 1;
        return HttpResponse.json(
          getCount === 1 ? defaultBackendsDoc : { ...defaultBackendsDoc, backend_support: BACKEND_SUPPORT_WIRE },
        );
      }),
    );
    let putBody: Record<string, unknown> | null = null;
    server.use(
      http.put("/api/backends", async ({ request }) => {
        putBody = (await request.json()) as Record<string, unknown>;
        return HttpResponse.json({ ...defaultBackendsDoc, credentials: {} });
      }),
    );

    renderWithQuery(<BackendsEditor />);
    await screen.findByDisplayValue(shown("Claude", "INPUT"));
    fireEvent.click(screen.getByRole("button", { name: "Model settings" }));

    expect(await screen.findByText(/could not be loaded/)).toBeInTheDocument();
    expect(screen.queryByPlaceholderText("low, medium, high")).not.toBeInTheDocument();

    // An unsaved edit made while support is missing must survive the retry.
    const nameInput = screen.getByDisplayValue(shown("Claude", "INPUT")) as HTMLInputElement;
    fireEvent.change(nameInput, { target: { value: "Renamed Claude" } });

    fireEvent.click(screen.getByText("Retry"));

    await waitFor(() => expect(screen.getByPlaceholderText("low, medium, high")).toBeInTheDocument());
    expect(screen.getByDisplayValue("Renamed Claude")).toBeInTheDocument();

    fireEvent.click(screen.getByText("Save"));
    await waitFor(() => expect(putBody).not.toBeNull());
    expect(putBody!.backend_support).toBeUndefined();
  });

  // FS-09.R72/R75–R76/A40/A43/A45 — the provider choice, executable path,
  // next-start metadata and Refresh provider in Settings.
  describe("provider", () => {
    const runtimes = (version?: string) => ({
      claude: { sonnet: { source: "backend", state: "available", path: "/Users/me/bin/claude", ...(version ? { version, checked_at: "2026-10-04T10:00:00Z" } : {}) } },
    });
    const savedDoc = {
      ...defaultBackendsDoc,
      backends: {
        claude: {
          ...defaultBackendsDoc.backends.claude,
          autosync_models: true,
          env: { CLAUDE_CODE_EXECUTABLE: "/Users/me/bin/claude", ANTHROPIC_BASE_URL: "https://proxy" },
        },
      },
    };

    it("shows the next-start provider and saves its executable without deleting other overrides", async () => {
      let putBody: { backends: Record<string, { provider_mode?: string; env?: Record<string, string> }> } | null = null;
      server.use(
        http.get("/api/backends", () => HttpResponse.json({ ...savedDoc, backend_support: BACKEND_SUPPORT_WIRE, provider_runtimes: runtimes() })),
        http.put("/api/backends", async ({ request }) => {
          putBody = (await request.json()) as typeof putBody;
          return HttpResponse.json({ ...savedDoc, credentials: {} });
        }),
      );
      renderWithQuery(<BackendsEditor />);
      expect(await screen.findByText(/Next start: Installed \(backend path\) Claude Code · \/Users\/me\/bin\/claude · version not checked/)).toBeInTheDocument();
      expect(screen.getByLabelText("Executable path")).toHaveValue("/Users/me/bin/claude");

      fireEvent.change(screen.getByLabelText("Executable path"), { target: { value: "claude-beta" } });
      expect(screen.getByText("This backend has unsaved changes.")).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Save & check" })).toBeEnabled();

      fireEvent.click(screen.getByText("Save"));
      await waitFor(() => expect(putBody).not.toBeNull());
      expect(putBody!.backends.claude.provider_mode).toBeUndefined();
      expect(putBody!.backends.claude.env).toEqual({ CLAUDE_CODE_EXECUTABLE: "claude-beta", ANTHROPIC_BASE_URL: "https://proxy" });
      expect((putBody as unknown as Record<string, unknown>).provider_runtimes).toBeUndefined();
    });

    it("hides the provider executable control on backends without path overrides", async () => {
      let putBody: { backends: Record<string, { type: string; provider_mode?: string; env?: Record<string, string> }> } | null = null;
      server.use(
        http.get("/api/backends", () => HttpResponse.json({ ...savedDoc, backend_support: BACKEND_SUPPORT_WIRE })),
        http.put("/api/backends", async ({ request }) => {
          putBody = (await request.json()) as typeof putBody;
          return HttpResponse.json({ ...savedDoc, credentials: {} });
        }),
      );
      renderWithQuery(<BackendsEditor />);
      await screen.findByLabelText("Executable path");
      fireEvent.change(screen.getAllByRole("combobox")[0], { target: { value: "opencode-acp" } });
      expect(screen.queryByLabelText("Executable path")).not.toBeInTheDocument();
      fireEvent.click(screen.getByText("Save"));
      await waitFor(() => expect(putBody).not.toBeNull());
      expect(putBody!.backends.claude.provider_mode).toBeUndefined();
    });

    it("refreshes a clean saved backend and folds new models in without changing the default", async () => {
      let refreshed = false;
      let ifMatch: string | null = null;
      server.use(
        http.get("/api/backends", () => {
          const doc = refreshed
            ? { ...savedDoc, backends: { claude: { ...savedDoc.backends.claude, models: { ...savedDoc.backends.claude.models, opus: { name: "claude-opus-5-5", model: "claude-opus-5-5" } } } } }
            : savedDoc;
          return HttpResponse.json(
            { ...doc, backend_support: BACKEND_SUPPORT_WIRE, provider_runtimes: runtimes(refreshed ? "2.1.300" : undefined) },
            { headers: { ETag: refreshed ? '"v2"' : '"v1"' } },
          );
        }),
        http.post("/api/backends/claude/refresh-provider", async ({ request }) => {
          ifMatch = request.headers.get("If-Match");
          expect(await request.json()).toEqual({ model_id: "sonnet" });
          refreshed = true;
          return HttpResponse.json({
            runtime: runtimes("2.1.300").claude.sonnet,
            credentials: { status: "ok" },
            catalog: { status: "added", added_count: 1 },
          }, { headers: { ETag: '"v2"' } });
        }),
      );
      renderWithQuery(<BackendsEditor />);
      const refresh = await screen.findByRole("button", { name: "Refresh provider" });
      await waitFor(() => expect(refresh).toBeEnabled());
      fireEvent.click(refresh);
      expect(await screen.findByText("Version 2.1.300; signed in; 1 new model added.")).toBeInTheDocument();
      expect(ifMatch).toBe('"v1"');
      expect((await screen.findAllByDisplayValue("claude-opus-5-5")).length).toBe(2);
      expect(screen.getByText(/version 2\.1\.300, last checked/)).toBeInTheDocument();
      expect(screen.getAllByRole("radio", { name: /Default/ }).length).toBeGreaterThan(0);
    });

    it("keeps edits made while a refresh runs and folds in only the added models", async () => {
      let refreshed = false;
      let release!: () => void;
      const held = new Promise<void>((resolve) => { release = resolve; });
      let putBody: { catalogEtag?: string; backends: Record<string, { name: string; models: Record<string, unknown> }> } | null = null;
      let putIfMatch: string | null = null;
      server.use(
        http.get("/api/backends", () => {
          const doc = refreshed
            ? { ...savedDoc, backends: { claude: { ...savedDoc.backends.claude, models: { ...savedDoc.backends.claude.models, opus: { name: "claude-opus-5-5", model: "claude-opus-5-5" } } } } }
            : savedDoc;
          return HttpResponse.json(
            { ...doc, backend_support: BACKEND_SUPPORT_WIRE, provider_runtimes: runtimes(refreshed ? "2.1.300" : undefined) },
            { headers: { ETag: refreshed ? '"v2"' : '"v1"' } },
          );
        }),
        http.post("/api/backends/claude/refresh-provider", async () => {
          await held;
          refreshed = true;
          return HttpResponse.json({
            runtime: runtimes("2.1.300").claude.sonnet,
            credentials: { status: "ok" },
            catalog: { status: "added", added_count: 1 },
          }, { headers: { ETag: '"v2"' } });
        }),
        http.put("/api/backends", async ({ request }) => {
          putIfMatch = request.headers.get("If-Match");
          putBody = (await request.json()) as typeof putBody;
          return HttpResponse.json({ ...savedDoc, credentials: {} });
        }),
      );
      renderWithQuery(<BackendsEditor />);
      const refresh = await screen.findByRole("button", { name: "Refresh provider" });
      await waitFor(() => expect(refresh).toBeEnabled());
      fireEvent.click(refresh);
      await screen.findByRole("button", { name: "Checking…" });

      fireEvent.change(screen.getByDisplayValue(shown("Claude", "INPUT")), { target: { value: "Claude edited" } });
      release();

      expect((await screen.findAllByDisplayValue("claude-opus-5-5")).length).toBe(2);
      expect(screen.getByDisplayValue("Claude edited")).toBeInTheDocument();

      fireEvent.click(screen.getByText("Save"));
      await waitFor(() => expect(putBody).not.toBeNull());
      expect(putBody!.backends.claude.name).toBe("Claude edited");
      expect(Object.keys(putBody!.backends.claude.models)).toContain("opus");
      expect(putIfMatch).toBe('"v2"');
    });

    it("runs one refresh at a time across backends", async () => {
      const twoDoc = {
        ...savedDoc,
        backends: { ...savedDoc.backends, other: { ...savedDoc.backends.claude, name: "Claude two", default: false } },
      };
      let release!: () => void;
      const held = new Promise<void>((resolve) => { release = resolve; });
      server.use(
        http.get("/api/backends", () => HttpResponse.json(
          { ...twoDoc, backend_support: BACKEND_SUPPORT_WIRE, provider_runtimes: { ...runtimes(), other: runtimes().claude } },
          { headers: { ETag: '"v1"' } },
        )),
        http.post("/api/backends/claude/refresh-provider", async () => {
          await held;
          return HttpResponse.json({
            runtime: runtimes("2.1.300").claude.sonnet,
            credentials: { status: "ok" },
            catalog: { status: "unchanged", added_count: 0 },
          }, { headers: { ETag: '"v1"' } });
        }),
      );
      renderWithQuery(<BackendsEditor />);
      await waitFor(() => expect(screen.getAllByRole("button", { name: "Refresh provider" })).toHaveLength(2));
      const [first] = screen.getAllByRole("button", { name: "Refresh provider" });
      await waitFor(() => expect(first).toBeEnabled());
      fireEvent.click(first);
      await screen.findByRole("button", { name: "Checking…" });
      expect(screen.getByRole("button", { name: "Refresh provider" })).toBeDisabled();

      release();
      expect(await screen.findByText("Version 2.1.300; signed in; no new models.")).toBeInTheDocument();
      await waitFor(() => screen.getAllByRole("button", { name: "Refresh provider" }).forEach((b) => expect(b).toBeEnabled()));
    });

    it("keeps the catalog editable when provider metadata is malformed", async () => {
      server.use(
        http.get("/api/backends", () => HttpResponse.json({ ...savedDoc, backend_support: BACKEND_SUPPORT_WIRE, provider_runtimes: { claude: { sonnet: { source: "weird" } } } })),
      );
      renderWithQuery(<BackendsEditor />);
      expect(await screen.findByDisplayValue(shown("Claude", "INPUT"))).toBeInTheDocument();
      expect(screen.getByText("Provider status is not available yet.")).toBeInTheDocument();
    });

    it("explains a missing installed provider with an install link", async () => {
      server.use(
        http.get("/api/backends", () => HttpResponse.json({ ...defaultBackendsDoc, backend_support: BACKEND_SUPPORT_WIRE, provider_runtimes: { claude: { sonnet: { source: "detected", state: "missing" } } } })),
      );
      renderWithQuery(<BackendsEditor />);
      expect(await screen.findByText(/Claude Code was not found/)).toBeInTheDocument();
      expect(screen.getByRole("link", { name: "Install Claude Code" })).toHaveAttribute("href", "https://code.claude.com/docs/en/setup");
    });
  });
});
