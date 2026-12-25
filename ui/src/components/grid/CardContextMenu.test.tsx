import React from "react";
import { describe, it, expect, beforeAll, afterAll, afterEach, beforeEach, vi } from "vitest";
import { render, screen, fireEvent, waitFor, cleanup } from "@testing-library/react";
import { MemoryRouter, useLocation } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { http, HttpResponse } from "msw";
import { CardContextMenu } from "./CardContextMenu";
import { useAgentStore } from "../../store/agentStore";
import { useUiStore } from "../../store/uiStore";
import type { AgentState } from "../../api/types";
import { BACKEND_SUPPORT_WIRE } from "../../test/backendSupport";
import { strictRequestServer } from "../../test/strictRequests";

const agent: AgentState = {
  agent_id: "a_1",
  name: "alpha",
  role: "implementer",
  project: "my-app",
  backend: "claude",
  model: "sonnet",
  interface: "chat",
  created_at: "2026-06-30T00:00:00Z",
  running: true,
  state: "idle",
  detail: "",
  context_pct: 0.1,
  updated_at: 1,
};

const requests = strictRequestServer(
  http.get("/api/backends", () => HttpResponse.json(switchBackends())),
  http.get("/api/capabilities", () => HttpResponse.json({ terminal: { available: true } })),
);
const { server } = requests;

beforeAll(requests.listen);
afterAll(() => server.close());

beforeEach(() => {
  useAgentStore.setState({ agents: { a_1: agent }, order: ["a_1"], hydrating: false });
  useUiStore.setState({ contextMenu: { agentId: "a_1", x: 0, y: 0 }, toasts: [] });
});

afterEach(() => {
  cleanup();
  requests.reset();
  vi.restoreAllMocks();
});

function renderMenu() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
  const view = render(
    <QueryClientProvider client={client}>
      <MemoryRouter>
        <CardContextMenu />
        <LocationProbe />
      </MemoryRouter>
    </QueryClientProvider>,
  );
  return { client, ...view };
}

function switchBackends() {
  return {
    version: 2,
    backends: {
      claude: { name: "Claude", type: "claude-acp", default_model: "sonnet", models: { sonnet: { name: "Sonnet", model: "sonnet" }, opus: { name: "Opus", model: "opus" } } },
      codex: { name: "Codex", type: "codex-acp", default_model: "gpt", models: { gpt: { name: "GPT", model: "gpt" } } },
    },
    backend_support: BACKEND_SUPPORT_WIRE as unknown,
  };
}

function LocationProbe() {
  return <output data-testid="location">{useLocation().pathname}</output>;
}

describe("CardContextMenu error surfacing", () => {
  it("resumes a stopped agent from its card", async () => {
    useAgentStore.setState({ agents: { a_1: { ...agent, running: false } }, order: ["a_1"], hydrating: false });
    let calls = 0;
    server.use(
      http.post("/api/sessions/:id/resume", () => {
        calls += 1;
        return HttpResponse.json({ resumed: true });
      }),
    );

    renderMenu();
    fireEvent.click(screen.getByRole("button", { name: /^Resume$/i }));

    await waitFor(() => expect(calls).toBe(1));
  });

  it("omits Resume for a running agent", () => {
    renderMenu();
    expect(screen.queryByRole("button", { name: /^Resume$/i })).not.toBeInTheDocument();
  });

  it("shows an error toast when resume fails", async () => {
    useAgentStore.setState({ agents: { a_1: { ...agent, running: false } }, order: ["a_1"], hydrating: false });
    server.use(
      http.post("/api/sessions/:id/resume", () =>
        HttpResponse.json({ error: { code: "resume_failed", message: "session is unavailable" } }, { status: 422 }),
      ),
    );

    renderMenu();
    fireEvent.click(screen.getByRole("button", { name: /^Resume$/i }));
    await waitFor(() =>
      expect(useUiStore.getState().toasts.some((toast) => toast.type === "error" && toast.title === "Resume failed" && toast.body === "session is unavailable")).toBe(true),
    );
  });

  it("shows an error toast with the server message when switch-runtime fails", async () => {
    server.use(
      http.get("/api/backends", () => HttpResponse.json(switchBackends())),
      http.get("/api/capabilities", () => HttpResponse.json({ terminal: { available: true } })),
      http.post("/api/sessions/:id/switch-runtime", () =>
        HttpResponse.json({ error: { code: "no_change", message: "no runtime change requested" } }, { status: 400 }),
      ),
    );

    renderMenu();
    fireEvent.click(screen.getByRole("button", { name: /Switch runtime/i }));
    const interfaceSelect = await screen.findByLabelText("Interface");
    fireEvent.change(interfaceSelect, { target: { value: "terminal" } });
    fireEvent.click(screen.getByRole("button", { name: /^Switch runtime$/i }));

    await waitFor(() =>
      expect(useUiStore.getState().toasts.some((t) => t.type === "error" && t.body === "no runtime change requested")).toBe(true),
    );
  });

  // UR-2026-11-21 J7: a multi-second switch read as a silent, still-open
  // dialog. It shows progress while the request runs, then the rolled-back
  // reason inside the dialog with the submit available again.
  it("shows switch progress, then the server failure inside the dialog", async () => {
    let answer: (() => void) | undefined;
    server.use(
      http.get("/api/backends", () => HttpResponse.json(switchBackends())),
      http.get("/api/capabilities", () => HttpResponse.json({ terminal: { available: true } })),
      http.post("/api/sessions/:id/switch-runtime", async () => {
        await new Promise<void>((resolve) => { answer = resolve; });
        return HttpResponse.json({ error: { code: "switch_failed_rolled_back", message: "switch failed, rolled back to previous runtime: target did not start" } }, { status: 500 });
      }),
    );

    renderMenu();
    fireEvent.click(screen.getByRole("button", { name: /Switch runtime/i }));
    fireEvent.change(await screen.findByLabelText("Interface"), { target: { value: "terminal" } });
    fireEvent.click(screen.getByRole("button", { name: /^Switch runtime$/i }));

    const pending = await screen.findByRole("button", { name: /Switching/i });
    expect(pending).toBeDisabled();
    await waitFor(() => expect(answer).toBeDefined());
    answer?.();

    const dialog = await screen.findByRole("dialog");
    expect(await screen.findByText(/rolled back to previous runtime: target did not start/)).toBeInTheDocument();
    expect(dialog).toContainElement(screen.getByText(/rolled back to previous runtime/));
    expect(screen.getByRole("button", { name: /^Switch runtime$/i })).toBeEnabled();
  });

  // FS-09.A31 / R63: the Switch runtime dialog's Terminal comes from the
  // server's launch support plus host availability.
  it("offers Terminal only for a backend whose launch support reports it", async () => {
    server.use(
      http.get("/api/backends", () => HttpResponse.json(switchBackends())),
      http.get("/api/capabilities", () => HttpResponse.json({ terminal: { available: true } })),
    );
    renderMenu();
    fireEvent.click(screen.getByRole("button", { name: /Switch runtime/i }));
    await screen.findByRole("option", { name: "Codex" });
    const terminalOption = screen.getByRole("option", { name: "Terminal" }) as HTMLOptionElement;
    await waitFor(() => expect(terminalOption.disabled).toBe(false));
    fireEvent.change(screen.getByLabelText("Interface"), { target: { value: "terminal" } });
    fireEvent.change(screen.getByLabelText("Backend"), { target: { value: "codex" } });
    await waitFor(() => expect(terminalOption.disabled).toBe(true));
    expect(screen.getByLabelText("Interface")).toHaveValue("chat");
    expect(screen.getByLabelText("Interface")).toHaveAccessibleDescription("This backend does not support Terminal");
  });

  it("withholds an unverified Terminal switch and keeps the target through retry", async () => {
    let withSupport = false;
    let switched: Record<string, unknown> | undefined;
    server.use(
      http.get("/api/backends", () => {
        const doc = switchBackends();
        if (!withSupport) delete (doc as { backend_support?: unknown }).backend_support;
        return HttpResponse.json(doc);
      }),
      http.get("/api/capabilities", () => HttpResponse.json({ terminal: { available: true } })),
      http.post("/api/sessions/:id/switch-runtime", async ({ request }) => {
        switched = await request.json() as Record<string, unknown>;
        return HttpResponse.json({ agent });
      }),
    );
    useAgentStore.setState({ agents: { a_1: { ...agent, interface: "terminal" } }, order: ["a_1"], hydrating: false });
    renderMenu();
    fireEvent.click(screen.getByRole("button", { name: /Switch runtime/i }));
    expect(await screen.findByText(/Retry to verify the Terminal switch/)).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Model"), { target: { value: "opus" } });
    expect((screen.getByLabelText("Interface") as HTMLSelectElement).value).toBe("terminal");
    expect(screen.getByRole("button", { name: /^Switch runtime$/i })).toBeDisabled();

    withSupport = true;
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(screen.queryByText(/Launch options could not be loaded/)).not.toBeInTheDocument());
    expect((screen.getByLabelText("Interface") as HTMLSelectElement).value).toBe("terminal");
    expect((screen.getByLabelText("Model") as HTMLSelectElement).value).toBe("opus");
    fireEvent.click(screen.getByRole("button", { name: /^Switch runtime$/i }));
    await waitFor(() => expect(switched).toMatchObject({ interface: "terminal", backend: "claude", model: "opus" }));
  });

  it("shows an error toast when rename fails", async () => {
    server.use(
      http.post("/api/sessions/:id/rename", () =>
        HttpResponse.json({ error: { code: "validation", message: "bad name" } }, { status: 422 }),
      ),
    );

    renderMenu();
    fireEvent.click(screen.getByRole("button", { name: /Rename/i }));
    fireEvent.change(await screen.findByLabelText("Name"), { target: { value: "beta" } });
    fireEvent.click(screen.getByRole("button", { name: /^Rename$/i }));

    await waitFor(() =>
      expect(useUiStore.getState().toasts.some((t) => t.type === "error" && t.title === "Rename failed")).toBe(true),
    );
  });

  it("shows an error toast when stop fails", async () => {
    server.use(
      http.post("/api/sessions/:id/stop", () =>
        HttpResponse.json({ error: { code: "internal", message: "boom" } }, { status: 500 }),
      ),
    );

    renderMenu();
    fireEvent.click(screen.getByRole("button", { name: /^Stop$/i }));
    fireEvent.click(await screen.findByRole("button", { name: "Stop agent" }));

    await waitFor(() =>
      expect(useUiStore.getState().toasts.some((t) => t.type === "error" && t.title === "Stop failed")).toBe(true),
    );
  });

  // FS-09.A65: unpublished terminal ownership keeps a Stop that retries its
  // cleanup, with the server's reason and no generation guard.
  it("offers Stop to retry pending terminal cleanup on a stopped card", async () => {
    const reason = "Terminal cleanup is pending: could not close the owned tmux view";
    useAgentStore.setState({ agents: { a_1: { ...agent, interface: "terminal", running: false, terminal_recovery: { phase: "startup", reason } } } });
    let stopped: string | null = null;
    server.use(
      http.post("/api/sessions/:id/stop", ({ request }) => {
        stopped = new URL(request.url).search;
        return HttpResponse.json({ stopped: true });
      }),
    );
    renderMenu();
    const stop = screen.getByRole("button", { name: /^Stop$/i });
    expect(stop).toBeEnabled();
    expect(stop).toHaveAttribute("title", reason);
    fireEvent.click(stop);
    expect(await screen.findByText(new RegExp(`${reason}.*retries the cleanup`))).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Stop agent" }));
    await waitFor(() => expect(stopped).toBe(""));
  });

  // FS-09.R97: Resume uses the saved driver and current model, not the item default.
  it("reads the Antigravity Resume verdict for the saved driver and model", async () => {
    const agy = { name: "Antigravity", type: "antigravity-acp", default_model: "flash",
      models: { flash: { name: "Flash", model: "f" }, pro: { name: "Pro", model: "p" } } };
    server.use(http.get("/api/backends", () => HttpResponse.json({
      ...switchBackends(),
      backends: { ...switchBackends().backends, agy },
      terminal_operations: { agy: { resume: { available: true } } },
      terminal_selections: { agy: {
        flash: { xterm: { resume: { available: true } }, tmux: { resume: { available: false, reason: "No tmux Resume receipt." } } },
        pro: { xterm: { resume: { available: false, reason: "No Pro Resume receipt." } } },
      } },
    })));
    const stopped = { ...agent, backend: "agy", model: "flash", interface: "terminal", running: false, terminal_driver: "tmux" };
    useAgentStore.setState({ agents: { a_1: stopped } });
    renderMenu();
    await waitFor(() => expect(screen.getByRole("button", { name: /^Resume$/i })).toHaveAttribute("title", "No tmux Resume receipt."));
    expect(screen.getByRole("button", { name: /^Resume$/i })).toBeDisabled();
    cleanup();
    useAgentStore.setState({ agents: { a_1: { ...stopped, terminal_driver: "xterm" } } });
    useUiStore.setState({ contextMenu: { agentId: "a_1", x: 0, y: 0 } });
    renderMenu();
    await waitFor(() => expect(screen.getByRole("button", { name: /^Resume$/i })).toBeEnabled());
    cleanup();
    useAgentStore.setState({ agents: { a_1: { ...stopped, model: "pro", terminal_driver: "xterm" } } });
    useUiStore.setState({ contextMenu: { agentId: "a_1", x: 0, y: 0 } });
    renderMenu();
    await waitFor(() => expect(screen.getByRole("button", { name: /^Resume$/i })).toHaveAttribute("title", "No Pro Resume receipt."));
  });

  // Mirrors TestAntigravityTerminalEligibilityAtAPIBoundary: the direction
  // can be qualified while the running terminal's restore plan is refused.
  it("blocks a qualified terminal-to-chat switch until the source can be restored", async () => {
    const agy = { name: "Antigravity", type: "antigravity-acp", default_model: "flash",
      models: { flash: { name: "Flash", model: "f" } } };
    const refusal = "The saved terminal cannot be restored.";
    const direction = { available: true };
    let restore = { available: false, reason: refusal };
    const switched: unknown[] = [];
    server.use(
      http.get("/api/backends", () => HttpResponse.json({
        ...switchBackends(),
        backends: { ...switchBackends().backends, agy },
        terminal_operations: { agy: { resume: direction, terminal_to_chat: direction } },
        terminal_selections: { agy: { flash: {
          xterm: { resume: direction, terminal_to_chat: direction },
          tmux: { resume: restore, terminal_to_chat: direction },
        } } },
      })),
      http.post("/api/sessions/:id/switch-runtime", async ({ request }) => {
        switched.push(await request.json());
        return HttpResponse.json({ history_handoff: "native_resume" });
      }),
    );
    useAgentStore.setState({ agents: { a_1: { ...agent, backend: "agy", model: "flash", interface: "terminal", driver: "tmux" } } });

    const { client } = renderMenu();
    fireEvent.click(screen.getByRole("button", { name: /^Switch runtime$/i }));
    await screen.findByRole("option", { name: "Antigravity" });
    fireEvent.change(screen.getByLabelText("Interface"), { target: { value: "chat" } });
    expect(await screen.findByText(refusal)).toBeInTheDocument();
    const submit = screen.getByRole("button", { name: /^Switch runtime$/i });
    expect(submit).toBeDisabled();
    fireEvent.submit(submit.closest("form")!);
    expect(switched).toEqual([]);

    restore = { available: true, reason: "" };
    await client.refetchQueries();
    await waitFor(() => expect(submit).toBeEnabled());
    fireEvent.click(submit);
    await waitFor(() => expect(switched).toEqual([{ interface: "chat", backend: "agy", model: "flash", effort: "" }]));
  });

  it("keeps Stop disabled for a stopped card without pending cleanup", () => {
    useAgentStore.setState({ agents: { a_1: { ...agent, running: false } } });
    renderMenu();
    expect(screen.getByRole("button", { name: /^Stop$/i })).toBeDisabled();
  });

  // FS-01.A20: Clone is the explicit fork route, never a settings-only launch.
  it("clones through the fork route with no client-supplied settings", async () => {
    useAgentStore.setState({ agents: { a_1: { ...agent, clone: { available: true, reason: "" } } } });
    let cloned: string | null = null;
    let launched = false;
    server.use(
      http.post("/api/sessions/:id/clone", ({ params }) => {
        cloned = String(params.id);
        return HttpResponse.json({ agent: { agent_id: "a_2" }, history_handoff: "native_fork", forked_from_agent_id: "a_1", forked_from_seq: 7 }, { status: 201 });
      }),
      http.post("/api/sessions", () => {
        launched = true;
        return HttpResponse.json({}, { status: 201 });
      }),
    );

    renderMenu();
    fireEvent.click(screen.getByRole("button", { name: /^Clone$/i }));

    await waitFor(() => expect(cloned).toBe("a_1"));
    await waitFor(() => expect(screen.getByTestId("location")).toHaveTextContent("/agent/a_2"));
    expect(launched).toBe(false);
  });

  it("explains an unavailable Clone and offers no weaker path", () => {
    useAgentStore.setState({ agents: { a_1: { ...agent, clone: { available: false, reason: "Cloning needs a completed conversation point. Wait for the current turn or permission to finish." } } } });
    renderMenu();
    const clone = screen.getByRole("button", { name: /^Clone$/i });
    expect(clone).toBeDisabled();
    expect(clone).toHaveAttribute("title", expect.stringContaining("completed conversation point"));
  });

  it("says fork support is unknown, not refused, when the runtime never reported it (FS-01.R36)", () => {
    const unknown = "This agent's runtime has not reported whether it can fork. Resume the agent so Chuck can check, then clone it.";
    useAgentStore.setState({ agents: { a_1: { ...agent, clone: { available: false, reason: unknown } } } });
    renderMenu();
    const clone = screen.getByRole("button", { name: /^Clone$/i });
    expect(clone).toBeDisabled();
    expect(clone).toHaveAttribute("title", unknown);
    expect(clone.getAttribute("title")).not.toMatch(/cannot fork/);
  });

  it("shows an error toast when clone fails", async () => {
    useAgentStore.setState({ agents: { a_1: { ...agent, clone: { available: true, reason: "" } } } });
    server.use(
      http.post("/api/sessions/:id/clone", () =>
        HttpResponse.json({ error: { code: "clone_unavailable", message: "This agent's runtime cannot fork its conversation." } }, { status: 422 }),
      ),
    );

    renderMenu();
    fireEvent.click(screen.getByRole("button", { name: /^Clone$/i }));

    await waitFor(() =>
      expect(useUiStore.getState().toasts.some((t) => t.type === "error" && t.title === "Clone failed")).toBe(true),
    );
  });

  it("shows an error toast when move-to-group fails", async () => {
    server.use(
      http.post("/api/sessions/:id/identity", () =>
        HttpResponse.json({ error: { code: "validation", message: "bad group" } }, { status: 422 }),
      ),
    );

    renderMenu();
    fireEvent.click(screen.getByRole("button", { name: /Move to group/i }));
    fireEvent.change(await screen.findByLabelText("Group"), { target: { value: "squad" } });
    fireEvent.click(screen.getByRole("button", { name: /^Move$/i }));

    await waitFor(() =>
      expect(useUiStore.getState().toasts.some((t) => t.type === "error" && t.title === "Move to group failed")).toBe(true),
    );
  });

  it("cancels rename without sending a request", async () => {
    let calls = 0;
    server.use(http.post("/api/sessions/:id/rename", () => { calls += 1; return HttpResponse.json({}); }));

    renderMenu();
    fireEvent.click(screen.getByRole("button", { name: /Rename/i }));
    fireEvent.click(await screen.findByRole("button", { name: "Cancel" }));

    expect(calls).toBe(0);
  });
});

// J5 (FS-12.A8, INV §8): jsdom reports zero-size rects, so the geometry itself
// is proved in menuPlacement.test.ts. This proves the wiring — the card menu
// really measures itself and renders the clamped position rather than the raw
// pointer coordinates (INV §10).
describe("CardContextMenu viewport placement", () => {
  it("keeps a lower-row menu inside the viewport instead of below it", async () => {
    vi.spyOn(window, "innerHeight", "get").mockReturnValue(720);
    vi.spyOn(window, "innerWidth", "get").mockReturnValue(1280);
    vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({
      width: 210, height: 290, top: 0, left: 0, right: 0, bottom: 0, x: 0, y: 0, toJSON: () => ({}),
    } as DOMRect);
    useUiStore.setState({ contextMenu: { agentId: "a_1", x: 400, y: 640 }, toasts: [] });

    renderMenu();
    const menu = await screen.findByRole("menu");

    // 720 - 290 - 8: the whole menu, Archive included, fits above the fold.
    await waitFor(() => expect(menu.style.top).toBe("422px"));
    expect(menu.style.left).toBe("400px");
  });
});
