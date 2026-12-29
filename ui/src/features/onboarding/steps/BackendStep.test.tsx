import React from "react";
import { describe, it, expect, beforeAll, afterAll, afterEach, vi } from "vitest";
import { render, screen, fireEvent, waitFor, cleanup } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { setupServer } from "msw/node";
import { http, HttpResponse } from "msw";
import { delay } from "msw";
import { BackendStep } from "./BackendStep";

// Mirrors the real seed (internal/config/seed.go): a "claude" backend with two
// pre-configured models and a real default_model — never the literal "default".
const seededBackendsDoc = {
  version: 2,
  backends: {
    claude: {
      name: "Claude",
      type: "claude-acp",
      default: true,
      default_model: "sonnet",
      models: {
        sonnet: { name: "Claude Sonnet", model: "sonnet" },
        opus: { name: "Claude Opus", model: "opus" },
      },
    },
    codex: {
      name: "Codex",
      type: "codex-acp",
      default: false,
      default_model: "gpt-5.6-sol",
      models: { "gpt-5.6-sol": { name: "GPT-5.6-Sol", model: "gpt-5.6-sol" } },
    },
  },
};

let lastPutBody: unknown = null;
let putCount = 0;

const server = setupServer(
  http.get("/api/backends", () => HttpResponse.json(seededBackendsDoc)),
  http.put("/api/backends", async ({ request }) => {
    lastPutBody = await request.json();
    putCount += 1;
    return HttpResponse.json({
      ...seededBackendsDoc,
      credentials: { claude: { status: "ok", detail: "" } },
    });
  }),
);

beforeAll(() => server.listen({ onUnhandledRequest: "bypass" }));
afterEach(() => {
  cleanup();
  server.resetHandlers();
  lastPutBody = null;
  putCount = 0;
});
afterAll(() => server.close());

function renderWithQuery(ui: React.ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>);
}

// The step is ready once the seeded catalog has loaded, which it signals by
// naming the default model it will use.
function waitForLoaded() {
  return screen.findByText(/Using this backend's default model/i);
}

describe("BackendStep", () => {
  // FS-09.R87: onboarding edits a seeded backend, so it never offers the
  // opt-in Antigravity type a fresh home does not hold.
  it("offers only seeded backend types", async () => {
    renderWithQuery(<BackendStep onDone={vi.fn()} />);
    await waitForLoaded();
    const values = Array.from((screen.getByLabelText("Backend type") as HTMLSelectElement).options).map((o) => o.value);
    // FS-09.R86/A55: the removed OpenHands type is never offered.
    expect(values).toEqual(["claude-acp", "codex-acp", "opencode-acp"]);
    expect(screen.queryByText("LLM API key")).toBeNull();
  });

  it("keeps validation disabled until the backends query has loaded", async () => {
    server.use(
      http.get("/api/backends", async () => {
        await delay(200);
        return HttpResponse.json(seededBackendsDoc);
      }),
    );

    renderWithQuery(<BackendStep onDone={vi.fn()} />);

    const button = screen.getByText("Validate & Continue");
    expect(button).toBeDisabled();
    fireEvent.click(button);

    await waitForLoaded();
    expect(button).not.toBeDisabled();
    expect(lastPutBody).toBeNull();
  });

  // FS-04.R33: onboarding no longer asks for model identifiers at all. The step
  // must present neither a Chuck model id nor a provider model string.
  it("asks for no model id or provider model string", async () => {
    renderWithQuery(<BackendStep onDone={vi.fn()} />);
    await waitForLoaded();

    expect(screen.queryByText(/Default model ID/i)).toBeNull();
    expect(screen.queryByText(/Provider model string/i)).toBeNull();
    expect(screen.queryByDisplayValue("sonnet")).toBeNull();

    // Only the backend type selector and no free-text model entry.
    const textboxes = screen.queryAllByRole("textbox");
    expect(textboxes).toHaveLength(0);
  });

  // INV §3: the step submits the seeded catalog unchanged and only marks the
  // chosen backend default. It must never write back a partial on-screen view.
  it("submits the seeded catalog unchanged and uses its existing default model", async () => {
    const onDone = vi.fn();
    renderWithQuery(<BackendStep onDone={onDone} />);
    await waitForLoaded();

    fireEvent.click(screen.getByText("Validate & Continue"));
    await waitFor(() => expect(lastPutBody).not.toBeNull());

    const body = lastPutBody as {
      backends: Record<
        string,
        { default: boolean; default_model: string; models: Record<string, { name: string; model: string }> }
      >;
    };
    const claude = body.backends.claude;

    expect(claude.default_model).toBe("sonnet");
    expect(claude.models).toEqual(seededBackendsDoc.backends.claude.models);
    expect(claude.default).toBe(true);
    // The other seeded backend survives, demoted but otherwise intact.
    expect(body.backends.codex.models).toEqual(seededBackendsDoc.backends.codex.models);
    expect(body.backends.codex.default).toBe(false);

    await waitFor(() => expect(onDone).toHaveBeenCalled());
  });

  // FS-09.R104: a missing Claude executable directs the operator to install it
  // independently and check again.
  it("explains a missing provider in human terms", async () => {
    server.use(
      http.put("/api/backends", () =>
        HttpResponse.json({
          ...seededBackendsDoc,
          credentials: { claude: { status: "skipped", detail: "cli_not_installed" } },
        }),
      ),
    );
    renderWithQuery(<BackendStep onDone={vi.fn()} />);
    await waitForLoaded();
    fireEvent.click(screen.getByText("Validate & Continue"));
    expect(await screen.findByText(/Claude Code was not found.*Install it \(https:\/\/code\.claude\.com\/docs\/en\/setup\), then check again/i)).toBeInTheDocument();
    expect(screen.queryByText(/choose Chuck bundle/i)).toBeNull();
    expect(screen.queryByText(/cli_not_installed/)).toBeNull();
  });

  // J2: a missing OpenCode CLI names the command Chuck runs
  // (FS-09.R11/R12) and its official install page (FS-04.R17).
  it.each([
    ["opencode-acp", "opencode", /OpenCode.*`opencode acp`.*opencode\.ai\/docs.*`opencode`.*PATH/],
  ])("names the missing %s command", async (type, id, expected) => {
    const doc = {
      ...seededBackendsDoc,
      backends: {
        ...seededBackendsDoc.backends,
        [id]: { name: id, type, default: false, default_model: "m", models: { m: { name: "M", model: "p/m" } } },
      },
    };
    server.use(
      http.get("/api/backends", () => HttpResponse.json(doc)),
      http.put("/api/backends", () =>
        HttpResponse.json({
          ...doc,
          credentials: { [id]: { status: "skipped", detail: "cli_not_installed" } },
        }),
      ),
    );
    renderWithQuery(<BackendStep onDone={vi.fn()} />);
    await waitForLoaded();
    fireEvent.change(screen.getByRole("combobox"), { target: { value: type } });
    fireEvent.click(screen.getByText("Validate & Continue"));
    expect(await screen.findByText(expected)).toBeInTheDocument();
  });

  it("guides the operator to update an installed CLI with an unsupported sign-in check", async () => {
    server.use(
      http.put("/api/backends", () =>
        HttpResponse.json({
          ...seededBackendsDoc,
          credentials: { claude: { status: "skipped", detail: "cli_incompatible" } },
        }),
      ),
    );
    renderWithQuery(<BackendStep onDone={vi.fn()} />);
    await waitForLoaded();
    fireEvent.click(screen.getByText("Validate & Continue"));
    expect(await screen.findByText(/installed Claude Code CLI does not support this sign-in check.*Update it/i)).toBeInTheDocument();
    expect(screen.queryByText(/sign-in or API key/i)).toBeNull();
    expect(screen.queryByText(/cli_incompatible/)).toBeNull();
    expect(screen.getByText("Check again")).toBeInTheDocument();
  });

  it("guides the operator to repair a stale executable override", async () => {
    server.use(http.put("/api/backends", () => HttpResponse.json({
      ...seededBackendsDoc,
      credentials: { claude: { status: "skipped", detail: "cli_invalid" } },
    })));
    renderWithQuery(<BackendStep onDone={vi.fn()} />);
    await waitForLoaded();
    fireEvent.click(screen.getByText("Validate & Continue"));
    expect(await screen.findByText(/executable path set for this backend.*Fix or clear it/i)).toBeInTheDocument();
  });

  // FS-04.R34: Claude and Codex sign in with their own tooling, and an unready
  // result must leave a retryable Check again rather than a dead end.
  it("names the provider sign-in command and offers Check again when unready", async () => {
    server.use(
      http.put("/api/backends", async ({ request }) => {
        lastPutBody = await request.json();
        putCount += 1;
        return HttpResponse.json({
          ...seededBackendsDoc,
          credentials: { claude: { status: "failed", detail: "not_logged_in" } },
        });
      }),
    );
    const onDone = vi.fn();
    renderWithQuery(<BackendStep onDone={onDone} />);
    await waitForLoaded();

    expect(screen.getByText(/chuck auth claude/)).toBeInTheDocument();

    fireEvent.click(screen.getByText("Validate & Continue"));
    expect(await screen.findByText(/is not signed in/i)).toBeInTheDocument();
    expect(onDone).not.toHaveBeenCalled();

    // The retry is the same backend save, not a new endpoint (TS-03.R15).
    const again = screen.getByText("Check again");
    fireEvent.click(again);
    await waitFor(() => expect(putCount).toBe(2));
  });

  // J2: an unready choice (and every Check again) must not replace the saved
  // default; the chosen backend becomes default only once its check is ok.
  it("keeps the saved default until the chosen backend is ready", async () => {
    const bodies: { backends: Record<string, { default: boolean }> }[] = [];
    let codexStatus = "failed";
    server.use(
      http.put("/api/backends", async ({ request }) => {
        const body = (await request.json()) as { backends: Record<string, { default: boolean }> };
        bodies.push(body);
        return HttpResponse.json({
          ...body,
          version: 2,
          credentials: { codex: { status: codexStatus, detail: codexStatus === "ok" ? "" : "not_logged_in" } },
        });
      }),
    );
    const onDone = vi.fn();
    renderWithQuery(<BackendStep onDone={onDone} />);
    await waitForLoaded();
    fireEvent.change(screen.getByRole("combobox"), { target: { value: "codex-acp" } });

    fireEvent.click(screen.getByText("Validate & Continue"));
    expect(await screen.findByText(/Run the sign-in command above/i)).toBeInTheDocument();
    expect(bodies).toHaveLength(1);
    expect(bodies[0].backends.claude.default).toBe(true);
    expect(bodies[0].backends.codex.default).toBe(false);

    codexStatus = "ok";
    fireEvent.click(screen.getByText("Check again"));
    await waitFor(() => expect(onDone).toHaveBeenCalledWith({ id: "codex", type: "codex-acp" }));
    expect(bodies).toHaveLength(3);
    expect(bodies[1].backends.claude.default).toBe(true);
    expect(bodies[2].backends.codex.default).toBe(true);
    expect(bodies[2].backends.claude.default).toBe(false);
  });

  // A signed-in Codex has no API key; the field must be optional, and the copy
  // must not imply a key is required (FS-09.R34).
  it("treats the Codex API key as an alternative to native sign-in", async () => {
    renderWithQuery(<BackendStep onDone={vi.fn()} />);
    await waitForLoaded();

    fireEvent.change(screen.getByRole("combobox"), { target: { value: "codex-acp" } });

    expect(screen.getByText(/chuck auth codex/)).toBeInTheDocument();
    expect(screen.getByText(/OpenAI API key \(optional\)/i)).toBeInTheDocument();
    expect(screen.getByText(/only an alternative/i)).toBeInTheDocument();
  });

  // INV §11/§8: a hand-edited catalog with no usable default must be explained,
  // not silently saved with an empty default_model.
  it("refuses to submit a backend whose catalog has no usable default model", async () => {
    server.use(
      http.get("/api/backends", () =>
        HttpResponse.json({
          version: 2,
          backends: { claude: { name: "Claude", type: "claude-acp", default: true, default_model: "", models: {} } },
        }),
      ),
    );
    renderWithQuery(<BackendStep onDone={vi.fn()} />);

    expect(await screen.findByText(/no usable default model/i)).toBeInTheDocument();
    expect(screen.getByText("Validate & Continue")).toBeDisabled();
    expect(lastPutBody).toBeNull();
  });

  // FS-04.R26 / INV §8: a repairable 400 must name its field and reason. The
  // shared config client preserves the validation envelope; the step once
  // stringified the raw Error and rendered only "Error: HTTP 400".
  it("surfaces field-level validation details from a rejected save", async () => {
    server.use(
      http.put("/api/backends", () =>
        HttpResponse.json({
          error: "validation_failed",
          errors: [{ field: "backends.claude.name", code: "too_long", message: "name must be at most 120 characters" }],
        }, { status: 400 }),
      ),
    );
    renderWithQuery(<BackendStep onDone={vi.fn()} />);
    await waitForLoaded();

    fireEvent.click(screen.getByText("Validate & Continue"));

    expect(await screen.findByText(/name must be at most 120 characters/)).toBeInTheDocument();
    expect(screen.getByText(/backends\.claude\.name/)).toBeInTheDocument();
    expect(screen.queryByText(/HTTP 400/)).toBeNull();
  });
});
