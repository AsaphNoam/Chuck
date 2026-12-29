import React from "react";
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { http, HttpResponse } from "msw";
import { setupServer } from "msw/node";
import { FirstChatSetup } from "./FirstChatSetup";

const catalog = { version: 2, backends: {
  claude: { name: "Claude", type: "claude-acp", default: true, default_model: "sonnet", models: { sonnet: { name: "Sonnet", model: "sonnet" } } },
  codex: { name: "Codex", type: "codex-acp", default: false, default_model: "gpt", models: { gpt: { name: "GPT", model: "gpt" } } },
} };
const ready = { runtime: { source: "detected", state: "available" }, credentials: { status: "ok" }, catalog: { status: "disabled", added_count: 0 } };
const server = setupServer(
  http.get("/api/backends", () => HttpResponse.json(catalog, { headers: { ETag: '"catalog"' } })),
  http.get("/api/config", () => HttpResponse.json({ default_role: "default", default_project: "", onboarding: { first_chat: true, launchable_projects: [] } })),
  http.get("/api/projects", () => HttpResponse.json({})),
);
beforeAll(() => server.listen({ onUnhandledRequest: "error" }));
afterEach(() => { cleanup(); server.resetHandlers(); });
afterAll(() => server.close());

function show() {
  const onComplete = vi.fn();
  render(<MemoryRouter><QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><FirstChatSetup onComplete={onComplete} /></QueryClientProvider></MemoryRouter>);
  return onComplete;
}

describe("first chat setup", () => {
  // FS-09.A73: sign-in readiness and discovery use distinct requests and
  // outcomes. Neither a model change nor another check replays the import.
  it("imports once after confirmed sign-in and keeps the selected model, folder and focus", async () => {
    const starter = { name: "Starter", model: "starter" };
    const extra = { name: "New model", model: "new-model" };
    let signedIn = false;
    let imported = false;
    let imports = 0;
    let checks = 0;
    const etag = () => imported ? '"imported"' : '"catalog"';
    server.use(
      http.get("/api/backends", () => HttpResponse.json({ ...catalog, backends: { ...catalog.backends, google: {
        name: "Google work", type: "antigravity-acp", default: false, default_model: "starter",
        models: imported ? { starter, "new-model": extra } : { starter },
      } } }, { headers: { ETag: etag() } })),
      http.post("/api/backends/:id/refresh-provider", async ({ params, request }) => {
        if (params.id !== "google") return HttpResponse.json(ready);
        const body = await request.json() as { check_only?: boolean; model_id?: string };
        expect(request.headers.get("If-Match")).toBe(etag());
        if (body.check_only) {
          checks++;
          return HttpResponse.json({ ...ready, credentials: signedIn ? ready.credentials :
            { status: "skipped", detail: "status_check_unavailable" } }, { headers: { ETag: etag() } });
        }
        imports++;
        if (imports === 1) {
          expect(body).toEqual({ model_id: "starter" });
          imported = true;
          return HttpResponse.json({ ...ready, credentials: { status: "skipped", detail: "status_check_unavailable" },
            catalog: { status: "added", added_count: 1 } }, { headers: { ETag: etag() } });
        }
        expect(body).toEqual({ model_id: "new-model" });
        return HttpResponse.json({ ...ready, catalog: { status: "unavailable", added_count: 0 } }, { headers: { ETag: etag() } });
      }),
    );
    show();
    await screen.findByText(/Chuck imports available models/);
    fireEvent.change(screen.getByLabelText("Project folder"), { target: { value: "/tmp/kept" } });
    fireEvent.change(screen.getByLabelText("Provider"), { target: { value: "google" } });
    expect(await screen.findByRole("button", { name: "Try first chat" })).toBeEnabled();
    expect(imports).toBe(0);
    signedIn = true;
    const check = screen.getByRole("button", { name: "Check again" });
    check.focus();
    fireEvent.click(check);
    await screen.findByText("Added 1 model. Choose a model above.");
    await screen.findByRole("option", { name: "New model" });
    expect(check).toHaveFocus();
    expect(screen.getByLabelText("Model")).toHaveValue("starter");
    expect(screen.getByLabelText("Project folder")).toHaveValue("/tmp/kept");
    expect(screen.getByRole("button", { name: "Try first chat" })).toBeEnabled();
    fireEvent.change(screen.getByLabelText("Model"), { target: { value: "new-model" } });
    await waitFor(() => expect(screen.getByRole("button", { name: "Start chat" })).toBeEnabled());
    fireEvent.click(check);
    await waitFor(() => expect(checks).toBe(4));
    await waitFor(() => expect(screen.getByRole("button", { name: "Start chat" })).toBeEnabled());
    expect(imports).toBe(1);
    fireEvent.click(screen.getByRole("button", { name: "Import models" }));
    await screen.findByText(/Antigravity returned no usable model list/);
    expect(imports).toBe(2);
    expect(screen.getByRole("button", { name: "Start chat" })).toBeEnabled();
  });

  it("reloads saved choices after a successful import and a failed catalog read", async () => {
    let imports = 0;
    let catalogRestored = false;
    const starter = { name: "Starter", model: "starter" };
    const extra = { name: "New model", model: "new-model" };
    server.use(
      http.get("/api/backends", () => {
        if (imports && !catalogRestored) return new HttpResponse(null, { status: 503 });
        return HttpResponse.json({ ...catalog, backends: { ...catalog.backends, google: {
          name: "Google work", type: "antigravity-acp", default: false, default_model: "starter",
          models: imports ? { starter, "new-model": extra } : { starter },
        } } }, { headers: { ETag: imports ? '"imported"' : '"catalog"' } });
      }),
      http.post("/api/backends/:id/refresh-provider", async ({ params, request }) => {
        const headers = { ETag: imports ? '"imported"' : '"catalog"' };
        if (params.id !== "google") return HttpResponse.json(ready, { headers });
        expect(request.headers.get("If-Match")).toBe(headers.ETag);
        if ((await request.json() as { check_only?: boolean }).check_only) return HttpResponse.json(ready, { headers });
        imports++;
        return HttpResponse.json({ ...ready, catalog: {
          status: imports === 1 ? "added" : "unchanged", added_count: imports === 1 ? 1 : 0,
        } }, { headers: { ETag: '"imported"' } });
      }),
    );
    show();
    await screen.findByText(/Chuck imports available models/);
    fireEvent.change(screen.getByLabelText("Project folder"), { target: { value: "/tmp/kept" } });
    const provider = screen.getByLabelText("Provider");
    provider.focus();
    fireEvent.change(provider, { target: { value: "google" } });
    await screen.findByText("Added 1 model. Saved choices could not be loaded.");
    expect(screen.queryByText(/Choose a model above/)).not.toBeInTheDocument();
    expect(screen.queryByRole("option", { name: "New model" })).not.toBeInTheDocument();
    expect(provider).toHaveFocus();
    expect(screen.getByRole("button", { name: "Start chat" })).toBeEnabled();
    const retry = screen.getByRole("button", { name: "Import models" });
    expect(retry).toHaveAttribute("aria-disabled", "true");
    fireEvent.click(retry);

    catalogRestored = true;
    const reload = screen.getByRole("button", { name: "Reload models" });
    reload.focus();
    fireEvent.click(reload);
    await screen.findByRole("option", { name: "New model" });
    expect(reload).toHaveFocus();
    expect(screen.getByLabelText("Model")).toHaveValue("starter");
    expect(screen.getByLabelText("Project folder")).toHaveValue("/tmp/kept");
    expect(imports).toBe(1);
    fireEvent.click(retry);
    await screen.findByText("No new models found.");
    expect(imports).toBe(2);
  });

  it("keeps waiting for saved choices when a sibling check supersedes the catalog read", async () => {
    let finishClaude!: () => void;
    const claudeCheck = new Promise<void>((resolve) => { finishClaude = resolve; });
    let finishRead!: () => void;
    const catalogRead = new Promise<void>((resolve) => { finishRead = resolve; });
    let imported = false;
    let reads = 0;
    const starter = { name: "Starter", model: "starter" };
    const extra = { name: "New model", model: "new-model" };
    server.use(
      http.get("/api/backends", async () => {
        const afterImport = imported;
        if (afterImport) {
          reads++;
          await catalogRead;
        }
        return HttpResponse.json({ ...catalog, backends: { ...catalog.backends, google: {
          name: "Google work", type: "antigravity-acp", default: false, default_model: "starter",
          models: afterImport ? { starter, "new-model": extra } : { starter },
        } } }, { headers: { ETag: afterImport ? '"imported"' : '"catalog"' } });
      }),
      http.post("/api/backends/:id/refresh-provider", async ({ params, request }) => {
        if (params.id === "claude") await claudeCheck;
        if (params.id !== "google" || (await request.json() as { check_only?: boolean }).check_only) {
          return HttpResponse.json(ready, { headers: { ETag: imported ? '"imported"' : '"catalog"' } });
        }
        imported = true;
        return HttpResponse.json({ ...ready, catalog: {
          status: "added", added_count: 1,
        } }, { headers: { ETag: '"imported"' } });
      }),
    );
    try {
      show();
      await screen.findByText(/Chuck imports available models/);
      fireEvent.change(screen.getByLabelText("Provider"), { target: { value: "google" } });
      await waitFor(() => expect(reads).toBeGreaterThan(0));
      const beforeClaudeSettled = reads;
      await act(async () => { finishClaude(); });
      await waitFor(() => expect(reads).toBeGreaterThan(beforeClaudeSettled));
      expect(screen.getByText("Importing models…")).toBeVisible();
      expect(screen.getByRole("button", { name: "Import models" })).toHaveAttribute("aria-disabled", "true");
      await act(async () => { finishRead(); });
      await screen.findByText("Added 1 model. Choose a model above.");
      expect(screen.getByRole("option", { name: "New model" })).toBeVisible();
    } finally {
      finishClaude();
      finishRead();
    }
  });

  it("drops a confirmed check superseded by a provider change before import", async () => {
    let finishCheck!: () => void;
    const barrier = new Promise<void>((resolve) => { finishCheck = resolve; });
    let waiting = false;
    let refetchAfterCheck = false;
    let responded = false;
    let imports = 0;
    server.use(
      http.get("/api/backends", () => {
        refetchAfterCheck ||= responded;
        return HttpResponse.json({ ...catalog, backends: { ...catalog.backends, google: {
        name: "Google work", type: "antigravity-acp", default: false, default_model: "starter",
        models: { starter: { name: "Starter", model: "starter" } },
        } } }, { headers: { ETag: '"catalog"' } });
      }),
      http.post("/api/backends/:id/refresh-provider", async ({ params, request }) => {
        if (params.id !== "google") return HttpResponse.json(ready);
        if ((await request.json() as { check_only?: boolean }).check_only) {
          waiting = true;
          await barrier;
          responded = true;
        } else imports++;
        return HttpResponse.json(ready, { headers: { ETag: '"catalog"' } });
      }),
    );
    show();
    await waitFor(() => expect(screen.getByLabelText("Provider")).toHaveValue("claude"));
    fireEvent.change(screen.getByLabelText("Provider"), { target: { value: "google" } });
    await waitFor(() => expect(waiting).toBe(true));
    fireEvent.change(screen.getByLabelText("Provider"), { target: { value: "claude" } });
    await act(async () => {
      finishCheck();
      await waitFor(() => expect(refetchAfterCheck).toBe(true));
    });
    expect(screen.getByLabelText("Provider")).toHaveValue("claude");
    expect(imports).toBe(0);
  });

  it("disables a selected provider removed during Settings repair while preserving input", async () => {
    let removed = false;
    server.use(
      http.get("/api/backends", () => HttpResponse.json(removed ? { ...catalog, backends: { claude: catalog.backends.claude } } : catalog)),
      http.post("/api/backends/:id/refresh-provider", ({ params }) => HttpResponse.json(params.id === "claude" ? { ...ready, credentials: { status: "failed", detail: "not_logged_in" } } : ready)),
    );
    show();
    await waitFor(() => expect(screen.getByLabelText("Provider")).toHaveValue("codex"));
    fireEvent.change(screen.getByLabelText("Project folder"), { target: { value: "/tmp/kept" } });
    fireEvent.click(screen.getByText("Advanced"));
    fireEvent.click(screen.getByRole("link", { name: "Open backend settings in a new tab" }));
    removed = true;
    fireEvent.focus(window);
    await screen.findByText("The selected backend is unavailable. Choose another ready provider.");
    expect(screen.getByLabelText("Provider")).toHaveValue("codex");
    expect(screen.getByLabelText("Project folder")).toHaveValue("/tmp/kept");
    expect(screen.getByRole("button", { name: "Start chat" })).toBeDisabled();
  });

  it("rechecks an externally installed provider without saving settings or losing form input", async () => {
    let installed = false;
    const requests: Array<{ id: string; body: unknown }> = [];
    server.use(http.post("/api/backends/:id/refresh-provider", async ({ params, request }) => {
      const body = await request.json();
      requests.push({ id: String(params.id), body });
      return HttpResponse.json(params.id === "claude" && !installed ? { ...ready, runtime: { source: "detected", state: "missing" }, credentials: { status: "skipped", detail: "cli_not_installed" } } : ready);
    }));
    show();
    await waitFor(() => expect(screen.getByLabelText("Provider")).toHaveValue("codex"));
    fireEvent.change(screen.getByLabelText("Project folder"), { target: { value: "/tmp/work" } });
    expect(await screen.findByRole("link", { name: "Install Claude Code" })).toHaveAttribute("href", "https://code.claude.com/docs/en/setup");
    installed = true;
    fireEvent.click(screen.getByRole("button", { name: "Check again" }));
    await waitFor(() => expect(screen.getByRole("option", { name: "Claude" })).toBeEnabled());
    expect(requests[2]).toEqual({ id: "claude", body: { check_only: true } });
    // The repaired configured default replaces the automatic Codex preselection (FS-04.R62).
    // It commits from a passive effect after the enabled option, so wait for it.
    await waitFor(() => expect(screen.getByLabelText("Provider")).toHaveValue("claude"));
    expect(screen.getByLabelText("Project folder")).toHaveValue("/tmp/work");
  });

  // CI-FIRSTCHAT-BUNDLE-1: the default replaces the preselection in a passive effect one commit
  // after the readiness result renders. Forcing React's scheduler to yield between them, as on a
  // loaded host, exposes that intermediate commit; a synchronous value read there sees codex.
  it("selects the repaired default provider when the scheduler yields after commit", async () => {
    let installed = false;
    server.use(http.post("/api/backends/:id/refresh-provider", ({ params }) =>
      HttpResponse.json(params.id === "claude" && !installed ? { ...ready, runtime: { source: "detected", state: "missing" }, credentials: { status: "skipped", detail: "cli_not_installed" } } : ready)));
    show();
    await waitFor(() => expect(screen.getByLabelText("Provider")).toHaveValue("codex"));
    const check = await screen.findByRole("button", { name: "Check again" });
    let now = performance.now();
    const clock = vi.spyOn(performance, "now").mockImplementation(() => (now += 10));
    try {
      installed = true;
      fireEvent.click(check);
      await waitFor(() => expect(screen.getByRole("option", { name: "Claude" })).toBeEnabled());
      await waitFor(() => expect(screen.getByLabelText("Provider")).toHaveValue("claude"));
    } finally {
      clock.mockRestore();
    }
  });

  it("refreshes only the repaired provider on return without losing the folder or launching", async () => {
    const checks: string[] = [];
    server.use(http.post("/api/backends/:id/refresh-provider", ({ params }) => {
      checks.push(String(params.id));
      return HttpResponse.json(params.id === "claude" ? { ...ready, credentials: { status: "failed", detail: "not_logged_in" } } : ready);
    }));
    show();
    await waitFor(() => expect(screen.getByLabelText("Provider")).toHaveValue("codex"));
    fireEvent.change(screen.getByLabelText("Project folder"), { target: { value: "/tmp/kept" } });
    fireEvent.click(screen.getByRole("link", { name: "Open backend settings for Claude Code in a new tab" }));
    fireEvent.focus(window);
    await waitFor(() => expect(checks).toHaveLength(3));
    expect(checks[2]).toBe("claude");
    expect(screen.getByLabelText("Provider")).toHaveValue("codex");
    expect(screen.getByLabelText("Project folder")).toHaveValue("/tmp/kept");
  });

  it("reports an unavailable Codex credential observation without claiming sign-in is needed", async () => {
    server.use(http.post("/api/backends/:id/refresh-provider", ({ params }) => HttpResponse.json(params.id === "codex" ? { ...ready, credentials: { status: "skipped", detail: "no_api_key" } } : ready)));
    show();
    await screen.findByText("The check could not complete. Native sign-in could not be confirmed.");
    expect(screen.queryByText("Sign in to continue.")).not.toBeInTheDocument();
    expect(screen.queryByText("chuck auth codex")).not.toBeInTheDocument();
  });
  // UR1207-FIRSTCHAT-2: an automatic preselection yields to the configured default once it is
  // ready; the folder the person typed is untouched.
  it("checks independently and moves an automatic preselection to the default when it finishes later", async () => {
    let finishClaude!: () => void;
    const claudeBarrier = new Promise<void>((resolve) => { finishClaude = resolve; });
    const checked: string[] = [];
    server.use(http.post("/api/backends/:id/refresh-provider", async ({ params, request }) => {
      expect(await request.json()).toEqual({ check_only: true });
      checked.push(String(params.id));
      if (params.id === "claude") await claudeBarrier;
      return HttpResponse.json(ready);
    }));
    show();
    await waitFor(() => expect(screen.getByLabelText("Provider")).toHaveValue("codex"));
    expect(checked.sort()).toEqual(["claude", "codex"]);
    fireEvent.change(screen.getByLabelText("Project folder"), { target: { value: "/tmp/work" } });
    expect(screen.getByRole("button", { name: "Start chat" })).toBeEnabled();
    finishClaude();
    await waitFor(() => expect(screen.getByLabelText("Provider")).toHaveValue("claude"));
    expect(screen.getByLabelText("Project folder")).toHaveValue("/tmp/work");
  });

  it("keeps a provider the person chose when the default is checked again", async () => {
    const checked: string[] = [];
    server.use(http.post("/api/backends/:id/refresh-provider", ({ params }) => { checked.push(String(params.id)); return HttpResponse.json(ready); }));
    show();
    await waitFor(() => expect(screen.getByRole("option", { name: "Codex" })).toBeEnabled());
    expect(screen.getByLabelText("Provider")).toHaveValue("claude");
    fireEvent.click(screen.getByText("Advanced"));
    fireEvent.click(screen.getByRole("link", { name: "Open backend settings in a new tab" }));
    fireEvent.change(screen.getByLabelText("Provider"), { target: { value: "codex" } });
    fireEvent.focus(window);
    await waitFor(() => expect(checked.filter((id) => id === "claude")).toHaveLength(2));
    await waitFor(() => expect(screen.getByRole("option", { name: "Claude" })).toBeEnabled());
    expect(screen.getByLabelText("Provider")).toHaveValue("codex");
  });

  // UR1207-FIRSTCHAT-1 (FS-04.R64): an unusable folder is refused before any project exists, and
  // the person can correct it in place and start once.
  it("refuses an unusable folder without creating a project and starts after correction", async () => {
    const bodies: Array<{ cwd?: string; require_cwd?: boolean }> = [];
    let launches = 0;
    server.use(
      http.post("/api/backends/:id/refresh-provider", () => HttpResponse.json(ready)),
      http.post("/api/projects", async ({ request }) => {
        const body = await request.json() as { cwd?: string; require_cwd?: boolean };
        bodies.push(body);
        if (body.cwd === "relative/dir") return HttpResponse.json({ errors: [{ field: "cwd", code: "cwd_unusable", message: "Choose an existing folder by its full path, such as ~/Projects/my-app." }] }, { status: 400 });
        return HttpResponse.json({ project: "work" });
      }),
      http.post("/api/sessions", () => { launches++; return HttpResponse.json({ agent: { agent_id: "first", name: "First" } }); }),
      http.put("/api/config", () => HttpResponse.json({})),
    );
    const onComplete = show();
    await waitFor(() => expect(screen.getByLabelText("Provider")).toHaveValue("claude"));
    fireEvent.change(screen.getByLabelText("Project folder"), { target: { value: "relative/dir" } });
    fireEvent.click(screen.getByRole("button", { name: "Start chat" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Chuck can't use that folder.");
    expect(launches).toBe(0);
    const field = screen.getByLabelText("Project folder");
    expect(field).toBeEnabled();
    expect(field).toHaveValue("relative/dir");
    fireEvent.change(field, { target: { value: "/tmp/work" } });
    fireEvent.click(screen.getByRole("button", { name: "Start chat" }));
    await waitFor(() => expect(onComplete).toHaveBeenCalledWith("first"));
    expect(bodies.map((body) => [body.cwd, body.require_cwd])).toEqual([["relative/dir", true], ["/tmp/work", true]]);
    expect(launches).toBe(1);
  });

  it("retries only completion after a confirmed launch and keeps the exact chat link", async () => {
    let creates = 0;
    let launches = 0;
    let completions = 0;
    server.use(
      http.post("/api/backends/:id/refresh-provider", () => HttpResponse.json(ready)),
      http.post("/api/projects", async ({ request }) => {
        creates++;
        expect(await request.json()).toMatchObject({ cwd: "/tmp/work", title: "work" });
        return HttpResponse.json({ project: "work" });
      }),
      http.post("/api/sessions", async ({ request }) => {
        launches++;
        expect(await request.json()).toMatchObject({ project: "work", backend: "claude", interface: "chat" });
        return HttpResponse.json({ agent: { agent_id: "first", name: "First" } });
      }),
      http.put("/api/config", async ({ request }) => {
        completions++;
        const body = await request.json();
        expect(body).toMatchObject({ onboarding_complete: true, onboarding_backend: "claude", onboarding_default_project: "work" });
        expect(body).not.toHaveProperty("default_project");
        return completions === 1 ? HttpResponse.json({ error: { message: "Disk unavailable" } }, { status: 500 }) : HttpResponse.json({});
      }),
    );
    const onComplete = show();
    await waitFor(() => expect(screen.getByLabelText("Provider")).toHaveValue("claude"));
    fireEvent.change(screen.getByLabelText("Project folder"), { target: { value: "/tmp/work" } });
    fireEvent.click(screen.getByRole("button", { name: "Start chat" }));
    expect(await screen.findByRole("link", { name: "Open chat" })).toHaveAttribute("href", "/agent/first");
    fireEvent.click(screen.getByRole("button", { name: "Finish setup" }));
    await waitFor(() => expect(onComplete).toHaveBeenCalledWith("first"));
    expect([creates, launches, completions]).toEqual([1, 1, 2]);
  });

  it("offers backend repair and retries a refused setting in the same project", async () => {
    let creates = 0;
    let launches = 0;
    server.use(
      http.post("/api/backends/:id/refresh-provider", () => HttpResponse.json(ready)),
      http.post("/api/projects", () => { creates++; return HttpResponse.json({ project: "work" }); }),
      http.post("/api/sessions", async ({ request }) => {
        expect(await request.json()).toMatchObject({ project: "work", backend: "claude" });
        launches++;
        if (launches === 1) return HttpResponse.json({ error: { code: "provider_setting_refused", message: "Change the required effort in backend settings." } }, { status: 422 });
        return HttpResponse.json({ agent: { agent_id: "first", name: "First" } });
      }),
      http.put("/api/config", () => HttpResponse.json({})),
    );
    const onComplete = show();
    await waitFor(() => expect(screen.getByLabelText("Provider")).toHaveValue("claude"));
    fireEvent.change(screen.getByLabelText("Project folder"), { target: { value: "/tmp/work" } });
    fireEvent.click(screen.getByRole("button", { name: "Start chat" }));
    await screen.findByText("Change the required effort in backend settings.");
    expect(screen.getByLabelText("Project folder")).toHaveValue("/tmp/work");
    expect(screen.getAllByRole("link", { name: "Open backend settings in a new tab" }).some((link) => link.getAttribute("href")?.includes("claude"))).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "Start chat" }));
    await waitFor(() => expect(onComplete).toHaveBeenCalledWith("first"));
    expect(launches).toBe(2);
    expect(creates).toBe(1);
  });
});
