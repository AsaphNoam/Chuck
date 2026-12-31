import React from "react";
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, Route, Routes, useNavigate } from "react-router-dom";
import { setupServer } from "msw/node";
import { http, HttpResponse } from "msw";
import { ScopedProjectDashboard } from "./ProjectDashboard";
import { useAgentStore } from "../../store/agentStore";
import { useUiStore } from "../../store/uiStore";

// FS-11.R11–R16: the project Files dialog. The oracle is the server catalog
// shape of TS-03.R93, already sorted newest first.

const entry = (path: string, kind = "file", mod_time: string | null = "2026-11-01T12:00:00Z") =>
  ({ path, name: path.split("/").pop()!, kind, mod_time });

const catalog = {
  project_id: "app", folder: "", partial: false,
  entries: [
    entry("docs/Plan.md", "file", "2026-11-03T12:00:00Z"),
    entry("zz/plan.md", "file", "2026-11-03T12:00:00Z"),
    entry("data/Report.CSV", "file", "2026-11-02T12:00:00Z"),
    entry("tool.ts"),
    entry("Makefile"),
    entry("page.html"),
    entry(".hidden"),
    entry("link", "symlink"),
    entry("docs", "directory"),
    entry("data", "directory"),
    entry("empty", "directory"),
    entry("zz", "directory"),
  ],
};

let catalogBody: unknown = catalog;
let catalogStatus = 200;
const reads: string[] = [];
const reveals: string[] = [];

const server = setupServer(
  http.get("/api/layout", () => HttpResponse.json({ order: [], density: { perRow: 3, gap: 12 }, expanded: [] })),
  http.get("/api/roles", () => HttpResponse.json({})),
  http.get("/api/backends", () => HttpResponse.json({ version: 2, backends: {} })),
  http.get("/api/capabilities", () => HttpResponse.json({ terminal: { available: true, default_driver: "xterm", drivers: {} }, reveal_in_finder: true })),
  http.get("/api/tasks", () => HttpResponse.json({ tasks: [] })),
  http.get("/api/projects", () => HttpResponse.json({
    app: { title: "App", color: [100, 116, 139], cwd: "/tmp/app", add_dirs: [], context_prompt: "", archived: false, resource_dir: "/home/.chuck/project-resources/app" },
  })),
  http.get("/api/projects/app/resource-files", () => HttpResponse.json(catalogBody as object, { status: catalogStatus })),
  http.get("/api/projects/app/resource-file", ({ request }) => {
    const path = new URL(request.url).searchParams.get("path")!;
    reads.push(path);
    if (path === "gone.md") return HttpResponse.json({ error: { code: "not_found", message: "that file no longer exists" } }, { status: 404 });
    return HttpResponse.json({ agent_id: "", project_id: "app", path, size: 6, mod_time: "", line_count: 1, content: "# Plan", truncated: false, language: "markdown", editable: false, edit_refusal: "project_read_only" });
  }),
  http.post("/api/projects/app/resource-file/reveal-in-finder", async ({ request }) => {
    reveals.push(((await request.json()) as { path: string }).path);
    return new HttpResponse(null, { status: 204 });
  }),
);

beforeAll(() => server.listen({ onUnhandledRequest: "bypass" }));
afterEach(() => {
  cleanup();
  server.resetHandlers();
  catalogBody = catalog;
  catalogStatus = 200;
  reads.length = 0;
  reveals.length = 0;
  useAgentStore.setState({ agents: {}, order: [] });
});
afterAll(() => server.close());

async function openFiles() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/project/app"]}>
        <Routes><Route path="project/:project" element={<ScopedProjectDashboard />} /></Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
  fireEvent.click(await screen.findByRole("button", { name: "Files" }));
  const dialog = await screen.findByRole("dialog");
  await within(dialog).findByRole("table");
  return dialog;
}

const openRow = (dialog: HTMLElement, path: string) => fireEvent.click(dialog.querySelector(`tr[data-path="${path}"]`)!);
const trail = (dialog: HTMLElement) => within(within(dialog).getByRole("navigation", { name: "Current folder" }));

const rowNames = (dialog: HTMLElement) => within(dialog).getAllByRole("row").slice(1).map((row) => row.getAttribute("data-path"));

describe("Project Files dialog", () => {
  it("retains project-wide search scope through Refresh inside a folder", async () => {
    const dialog = await openFiles();
    openRow(dialog, "zz");
    fireEvent.change(within(dialog).getByRole("searchbox"), { target: { value: "tool.ts" } });
    const scopes: string[] = [];
    server.use(http.get("/api/projects/:id/resource-files", ({ request }) => {
      const folder = new URL(request.url).searchParams.get("folder") ?? "";
      scopes.push(folder);
      return HttpResponse.json(folder === "" ? catalog : { ...catalog, folder, entries: [] });
    }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Refresh" }));
    await within(dialog).findByText("tool.ts");
    expect(scopes).toEqual([""]);
    expect(within(dialog).getByPlaceholderText("Search all files")).toBeInTheDocument();
  });

  it("confirms a missing folder directly after a partial refresh before reporting removal", async () => {
    const dialog = await openFiles();
    openRow(dialog, "zz");
    const scopes: string[] = [];
    server.use(http.get("/api/projects/:id/resource-files", ({ request }) => {
      const folder = new URL(request.url).searchParams.get("folder") ?? "";
      scopes.push(folder);
      return folder === "" ? HttpResponse.json({ ...catalog, partial: true, partial_reason: "limit", entries: [] }) : HttpResponse.json({ error: { code: "not_found", message: "missing" } }, { status: 404 });
    }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Refresh" }));
    await within(dialog).findByText(/no longer exists/);
    expect(scopes).toEqual(["", "zz"]);
  });
  it("keeps subsecond folder order and breaks exact ties by name", async () => {
    catalogBody = { ...catalog, entries: [
      entry("z/new.md", "file", "2026-11-02T09:00:00.900000000Z"),
      entry("a/old.md", "file", "2026-11-02T09:00:00.100000000Z"),
      entry("b/tie.md", "file", "2026-11-02T09:00:00.100000000Z"),
    ] };
    expect(rowNames(await openFiles())).toEqual(["z", "a", "b"]);
  });

  it("refreshes the open folder directly when the root could become incomplete", async () => {
    const dialog = await openFiles();
    openRow(dialog, "zz");
    const scopes: string[] = [];
    server.use(http.get("/api/projects/:id/resource-files", ({ request }) => {
      const folder = new URL(request.url).searchParams.get("folder") ?? "";
      scopes.push(folder);
      return HttpResponse.json(folder === "" ? { ...catalog, partial: true, partial_reason: "limit", entries: [] } : { ...catalog, folder, entries: [entry("zz/still.md")] });
    }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Refresh" }));
    await within(dialog).findByText("still.md");
    expect(scopes).toEqual(["", "zz"]);
    expect(within(dialog).queryByText(/no longer exists/)).toBeNull();
  });
  it("opens on the shared folder: folders first, newest first, and focuses search", async () => {
    const dialog = await openFiles();
    // docs and zz tie on time and sort by name; the empty folder falls back to its own time.
    expect(rowNames(dialog)).toEqual(["docs", "zz", "data", "empty", "tool.ts", "Makefile", "page.html", ".hidden", "link"]);
    expect(within(dialog).getByRole("searchbox", { name: "Search files" })).toHaveFocus();
    expect(within(dialog).getByRole("heading", { name: "Files · App" })).toBeInTheDocument();
    expect(within(dialog).getByText("link · unavailable")).toBeInTheDocument();
    expect(dialog.querySelector('tr[data-path="docs"]')).toHaveTextContent("1 file");
    fireEvent.click(within(dialog).getByRole("button", { name: "Name" }));
    expect(rowNames(dialog)).toEqual(["data", "docs", "empty", "zz", ".hidden", "link", "Makefile", "page.html", "tool.ts"]);
    expect(within(dialog).getByRole("columnheader", { name: "Name" })).toHaveAttribute("aria-sort", "ascending");
  });

  it("goes into a folder and back by keyboard, keeping focus in the list", async () => {
    const dialog = await openFiles();
    const zz = dialog.querySelector<HTMLElement>('tr[data-path="zz"]')!;
    fireEvent.keyDown(zz, { key: "Enter" });
    expect(rowNames(dialog)).toEqual(["zz/plan.md"]);
    expect(trail(dialog).getByText("zz")).toHaveAttribute("aria-current", "location");
    expect(dialog.querySelector('tr[data-path="zz/plan.md"]')).toHaveFocus();
    fireEvent.keyDown(document.activeElement!, { key: "Backspace" });
    expect(dialog.querySelector('tr[data-path="zz"]')).toHaveFocus();
    fireEvent.keyDown(document.activeElement!, { key: "ArrowUp" });
    expect(dialog.querySelector('tr[data-path="docs"]')).toHaveFocus();
  });

  it("searches every folder with type badges, then returns to the open folder", async () => {
    const dialog = await openFiles();
    openRow(dialog, "data");
    const search = within(dialog).getByRole("searchbox", { name: "Search files" });
    fireEvent.change(search, { target: { value: "PLAN" } });
    expect(rowNames(dialog)).toEqual(["docs/Plan.md", "zz/plan.md"]);
    expect(within(dialog).getByText("2 matches")).toBeInTheDocument();
    expect(dialog.querySelector('tr[data-path="zz/plan.md"]')).toHaveTextContent("zz");
    fireEvent.change(search, { target: { value: "" } });
    const typePicker = within(dialog).getByRole("combobox", { name: "Add a file type filter" });
    fireEvent.change(typePicker, { target: { value: "md" } });
    fireEvent.change(typePicker, { target: { value: "csv" } });
    expect(rowNames(dialog)).toEqual(["docs/Plan.md", "zz/plan.md", "data/Report.CSV"]);
    fireEvent.change(typePicker, { target: { value: "" } });
    expect(rowNames(dialog)).toContain("Makefile");
    // Backspace in the empty search removes the last badge by keyboard.
    fireEvent.keyDown(search, { key: "Backspace" });
    expect(within(dialog).queryByRole("button", { name: "Remove No extension filter" })).toBeNull();
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove CSV filter" }));
    expect(rowNames(dialog)).toEqual(["docs/Plan.md", "zz/plan.md"]);
    fireEvent.change(search, { target: { value: "nothing" } });
    expect(within(dialog).getByText("No files match this search.")).toBeInTheDocument();
    fireEvent.change(search, { target: { value: "" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Remove Markdown (.md) filter" }));
    expect(rowNames(dialog)).toEqual(["data/Report.CSV"]);
  });

  // FILES-TYPE-PICKER-1: a click on the attached type picker must not move focus
  // to the search input, which would close the native dropdown as it opens.
  it("keeps focus on the type picker when it is clicked", async () => {
    const dialog = await openFiles();
    const typePicker = within(dialog).getByRole("combobox", { name: "Add a file type filter" });
    typePicker.focus();
    fireEvent.click(typePicker);
    expect(typePicker).toHaveFocus();
  });

  it("distinguishes an empty folder from no matches", async () => {
    const dialog = await openFiles();
    openRow(dialog, "empty");
    expect(within(dialog).getByText("This folder is empty.")).toBeInTheDocument();
  });

  it("previews a file by keyboard and returns to the same list and row", async () => {
    const dialog = await openFiles();
    const search = within(dialog).getByRole("searchbox", { name: "Search files" });
    fireEvent.change(search, { target: { value: "plan" } });
    const row = dialog.querySelector<HTMLElement>('tr[data-path="zz/plan.md"]')!;
    fireEvent.keyDown(row, { key: "Enter" });
    await waitFor(() => expect(reads).toEqual(["zz/plan.md"]));
    expect(await within(dialog).findByRole("heading", { name: "Plan" })).toBeInTheDocument();
    expect(within(dialog).queryByRole("button", { name: "Edit" })).toBeNull();
    fireEvent.click(within(dialog).getByRole("button", { name: "Back to files" }));
    await waitFor(() => expect(dialog.querySelector('tr[data-path="zz/plan.md"]')).toHaveFocus());
    expect(search).toHaveValue("plan");
  });

  it("explains a vanished file in the viewer and keeps Back to files", async () => {
    catalogBody = { ...catalog, entries: [entry("gone.md")] };
    const dialog = await openFiles();
    fireEvent.click(dialog.querySelector('tr[data-path="gone.md"]')!);
    expect(await within(dialog).findByText(/no longer exists/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Back to files" }));
    await waitFor(() => expect(dialog.querySelector('tr[data-path="gone.md"]')).toHaveFocus());
  });

  it("offers Copy path, Open in Finder and an HTML new tab from the row menu", async () => {
    const open = vi.spyOn(window, "open").mockReturnValue(null);
    const dialog = await openFiles();
    fireEvent.contextMenu(dialog.querySelector('tr[data-path="page.html"]')!);
    expect(within(dialog).getAllByRole("button").map((b) => b.textContent)).toEqual(expect.arrayContaining(["Copy path", "Open in Finder", "Open in new tab"]));
    fireEvent.click(within(dialog).getByRole("button", { name: "Open in new tab" }));
    expect(open).toHaveBeenCalledWith(expect.stringContaining("#page.html"), "_blank", expect.stringContaining("noopener"));
    fireEvent.contextMenu(dialog.querySelector('tr[data-path="tool.ts"]')!);
    expect(within(dialog).queryByRole("button", { name: "Open in new tab" })).toBeNull();
    fireEvent.click(within(dialog).getByRole("button", { name: "Open in Finder" }));
    await waitFor(() => expect(reveals).toEqual(["tool.ts"]));
    expect(rowNames(dialog)).toHaveLength(9);
    open.mockRestore();
  });

  // MODAL-TOAST-1 (FS-11.R16, FS-03.R138, INV §8): the dialog covers the desktop
  // toast, so a row-menu failure shows inside it, for Copy path and Open in Finder.
  it("shows row-menu Copy path and Open in Finder failures inside the dialog", async () => {
    const writeText = vi.fn(() => Promise.reject(new Error("Write blocked")));
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    server.use(http.post("/api/projects/app/resource-file/reveal-in-finder", () =>
      HttpResponse.json({ error: { code: "reveal_failed", message: "Finder is unavailable" } }, { status: 500 })));
    try {
      const dialog = await openFiles();
      const toastsBefore = useUiStore.getState().toasts.length;
      fireEvent.contextMenu(dialog.querySelector('tr[data-path="tool.ts"]')!);
      fireEvent.click(within(dialog).getByRole("button", { name: "Copy path" }));
      expect(await within(dialog).findByRole("alert")).toHaveTextContent("Copy failed: Write blocked");
      expect(writeText).toHaveBeenCalledWith("/home/.chuck/project-resources/app/tool.ts");
      fireEvent.contextMenu(dialog.querySelector('tr[data-path="tool.ts"]')!);
      fireEvent.click(within(dialog).getByRole("button", { name: "Open in Finder" }));
      await waitFor(() => expect(within(dialog).getByRole("alert")).toHaveTextContent("Could not open in Finder: Finder is unavailable"));
      expect(useUiStore.getState().toasts).toHaveLength(toastsBefore);
      fireEvent.click(within(within(dialog).getByRole("alert")).getByRole("button", { name: "Dismiss" }));
      expect(within(dialog).queryByRole("alert")).toBeNull();
    } finally {
      Reflect.deleteProperty(navigator, "clipboard");
    }
  });

  // MODAL-TOAST-1 (INV §8): a Finder failure that lands after the dialog closed is
  // not lost; with no dialog to show it, it goes to the toast.
  it("reports a row-menu Finder failure that lands after the dialog closes as a toast", async () => {
    let fail: () => void = () => {};
    const gate = new Promise<void>((resolve) => { fail = resolve; });
    server.use(http.post("/api/projects/app/resource-file/reveal-in-finder", async () => {
      await gate;
      return HttpResponse.json({ error: { code: "reveal_failed", message: "Finder is unavailable" } }, { status: 500 });
    }));
    const dialog = await openFiles();
    const toastsBefore = useUiStore.getState().toasts.length;
    fireEvent.contextMenu(dialog.querySelector('tr[data-path="tool.ts"]')!);
    fireEvent.click(within(dialog).getByRole("button", { name: "Open in Finder" }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    fail();
    await waitFor(() => expect(useUiStore.getState().toasts).toHaveLength(toastsBefore + 1));
    expect(useUiStore.getState().toasts.at(-1)).toMatchObject({ title: "Could not open in Finder" });
  });

  it("shows a failed read with Retry, and a partial catalog as incomplete", async () => {
    catalogStatus = 429;
    catalogBody = { error: { code: "resource_scan_busy", message: "busy" } };
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/project/app"]}>
          <Routes><Route path="project/:project" element={<ScopedProjectDashboard />} /></Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    fireEvent.click(await screen.findByRole("button", { name: "Files" }));
    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByText(/Try again in a moment/)).toBeInTheDocument();
    catalogStatus = 200;
    catalogBody = { ...catalog, partial: true, partial_reason: "unreadable" };
    fireEvent.click(within(dialog).getByRole("button", { name: "Retry" }));
    expect(await within(dialog).findByText(/some entries could not be read/)).toBeInTheDocument();
  });

  // TS-08.R172: the table always shows the folder the trail names, through a
  // pending folder read and a failed scoped Refresh.
  it("keeps the opened folder through a pending folder read and a failed Retry", async () => {
    const requests: string[] = [];
    let release = () => {};
    let folderFails = false;
    server.use(http.get("/api/projects/app/resource-files", async ({ request }) => {
      const folder = new URL(request.url).searchParams.get("folder") ?? "";
      requests.push(folder);
      if (folder === "") return HttpResponse.json({ ...catalog, partial: true, partial_reason: "limit" });
      if (folderFails) return HttpResponse.json({ error: { code: "file_unreadable", message: "that folder could not be read" } }, { status: 422 });
      await new Promise<void>((resolve) => { release = resolve; });
      return HttpResponse.json({ project_id: "app", folder, partial: false, entries: [entry("docs/Plan.md"), entry("docs/late.md")] });
    }));
    const dialog = await openFiles();
    // An incomplete read promises no counts.
    expect(dialog.querySelector('tr[data-path="docs"]')).not.toHaveTextContent("1 file");
    openRow(dialog, "docs");
    await waitFor(() => expect(requests).toEqual(["", "docs"]));
    fireEvent.click(trail(dialog).getByRole("button", { name: "Shared folder" }));
    await waitFor(() => expect(requests).toEqual(["", "docs", ""]));
    await within(dialog).findByRole("table");
    release();
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(rowNames(dialog)).toHaveLength(9);

    openRow(dialog, "docs");
    await waitFor(() => expect(requests).toHaveLength(4));
    release();
    await waitFor(() => expect(rowNames(dialog)).toEqual(["docs/Plan.md", "docs/late.md"]));
    expect(dialog.querySelector('tr[data-path="docs/Plan.md"]')).toHaveFocus();
    expect(within(dialog).getByPlaceholderText("Search this folder")).toBeInTheDocument();

    folderFails = true;
    fireEvent.click(within(dialog).getByRole("button", { name: "Refresh" }));
    expect(await within(dialog).findByText("that folder could not be read")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(requests).toEqual(["", "docs", "", "docs", "docs", "docs"]));
  });

  it("explains a folder removed before Refresh and offers the way back", async () => {
    const dialog = await openFiles();
    openRow(dialog, "zz");
    catalogBody = { ...catalog, entries: catalog.entries.filter((e) => !e.path.startsWith("zz")) };
    fireEvent.click(within(dialog).getByRole("button", { name: "Refresh" }));
    expect(await within(dialog).findByText(/no longer exists/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Back to shared folder" }));
    await within(dialog).findByRole("table");
    expect(rowNames(dialog)).toHaveLength(8);
  });

  // FS-11.R13, INV §1: a route change to another project closes the dialog, so
  // neither a loaded nor an in-flight preview of the old project stays visible.
  it("closes at a project switch with a loaded or an in-flight preview", async () => {
    let release = () => {};
    let hold = false;
    server.use(
      http.get("/api/projects", () => HttpResponse.json({
        app: { title: "App", color: [100, 116, 139], cwd: "/tmp/app", add_dirs: [], context_prompt: "", archived: false, resource_dir: "/r/app" },
        other: { title: "Other", color: [100, 116, 139], cwd: "/tmp/other", add_dirs: [], context_prompt: "", archived: false, resource_dir: "/r/other" },
      })),
      http.get("/api/projects/app/resource-file", async ({ request }) => {
        const path = new URL(request.url).searchParams.get("path")!;
        if (hold) await new Promise<void>((resolve) => { release = resolve; });
        return HttpResponse.json({ agent_id: "", project_id: "app", path, size: 6, mod_time: "", line_count: 1, content: "# Plan", truncated: false, language: "markdown", editable: false, edit_refusal: "project_read_only" });
      }),
    );
    function Switch({ to }: { to: string }) {
      const navigate = useNavigate();
      return <button type="button" onClick={() => navigate(to)}>{`go ${to}`}</button>;
    }
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/project/app"]}>
          <Switch to="/project/other" />
          <Switch to="/project/app" />
          <Routes><Route path="project/:project" element={<ScopedProjectDashboard />} /></Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    for (const pending of [false, true]) {
      hold = pending;
      fireEvent.click(await screen.findByRole("button", { name: "Files" }));
      const dialog = await screen.findByRole("dialog");
      await within(dialog).findByRole("table");
      openRow(dialog, "docs");
      openRow(dialog, "docs/Plan.md");
      if (!pending) await within(dialog).findByRole("heading", { name: "Plan" });
      fireEvent.click(screen.getByRole("button", { name: "go /project/other", hidden: true }));
      await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
      release();
      await new Promise((resolve) => setTimeout(resolve, 20));
      expect(screen.queryByRole("heading", { name: "Plan" })).toBeNull();
      fireEvent.click(screen.getByRole("button", { name: "go /project/app" }));
    }
  });

  // FS-11.R13/R16: dismissal returns focus to Files; a keyboard menu takes focus
  // and returns it to its row on Escape or an action.
  it("returns focus to Files on Close and Escape, and to the row from a keyboard menu", async () => {
    let dialog = await openFiles();
    const files = screen.getByRole("button", { name: "Files", hidden: true });
    fireEvent.click(within(dialog).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(files).toHaveFocus());

    fireEvent.click(files);
    dialog = await screen.findByRole("dialog");
    await within(dialog).findByRole("table");
    const row = dialog.querySelector<HTMLElement>('tr[data-path="tool.ts"]')!;
    row.focus();
    fireEvent.keyDown(row, { key: "F10", shiftKey: true });
    await waitFor(() => expect(document.activeElement?.closest(".context-menu")).not.toBeNull());
    fireEvent.keyDown(document.activeElement!, { key: "Escape" });
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    expect(row).toHaveFocus();
    fireEvent.keyDown(row, { key: "ContextMenu" });
    await waitFor(() => expect(document.activeElement?.closest(".context-menu")).not.toBeNull());
    fireEvent.click(within(dialog).getByRole("button", { name: "Copy path" }));
    expect(row).toHaveFocus();

    fireEvent.keyDown(row, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(files).toHaveFocus());
  });

  // FS-03.R119/R138: the preview's file menu reveals the literal file in the project's scope.
  it("reveals the previewed file, with a literal # in its name, from the preview's menu", async () => {
    catalogBody = { ...catalog, entries: [entry("notes#v2.md")] };
    const dialog = await openFiles();
    fireEvent.click(dialog.querySelector('tr[data-path="notes#v2.md"]')!);
    await within(dialog).findByRole("button", { name: "Back to files" });
    await within(dialog).findByRole("heading", { name: "Plan" });
    fireEvent.contextMenu(dialog.querySelector<HTMLElement>(".file-viewer-path")!, { clientX: 5, clientY: 6 });
    fireEvent.click(await within(dialog).findByRole("button", { name: "Open in Finder" }));
    await waitFor(() => expect(reveals).toEqual(["notes#v2.md"]));
  });

  it("closes the preview's own file menu on Escape before the dialog", async () => {
    const dialog = await openFiles();
    fireEvent.click(dialog.querySelector('tr[data-path="page.html"]')!);
    await within(dialog).findByRole("button", { name: "Back to files" });
    const header = dialog.querySelector<HTMLElement>(".file-viewer-path")!;
    fireEvent.contextMenu(header, { clientX: 5, clientY: 6 });
    expect(dialog.querySelector(".context-menu")).not.toBeNull();
    fireEvent.keyDown(document.activeElement!, { key: "Escape" });
    await waitFor(() => expect(dialog.querySelector(".context-menu")).toBeNull());
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("shows an empty shared folder for a project with no files", async () => {
    catalogBody = { project_id: "app", folder: "", partial: false, entries: null };
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/project/app"]}>
          <Routes><Route path="project/:project" element={<ScopedProjectDashboard />} /></Routes>
        </MemoryRouter>
      </QueryClientProvider>,
    );
    fireEvent.click(await screen.findByRole("button", { name: "Files" }));
    expect(await screen.findByText(/No shared files yet/)).toBeInTheDocument();
  });
});
