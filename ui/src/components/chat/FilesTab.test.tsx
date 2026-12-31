import React from "react";
import { describe, it, expect, beforeAll, afterAll, afterEach, vi } from "vitest";
import { render, screen, fireEvent, waitFor, within, cleanup } from "@testing-library/react";
import { setupServer } from "msw/node";
import { http, HttpResponse } from "msw";
import { FilesTab } from "./FilesTab";
import type { TrackedFile } from "../../api/types";
import { RevealInFinderProvider, resetRevealSupportedForTest } from "../../lib/revealInFinder";

const mockFiles: TrackedFile[] = [
  {
    path: "src/auth.ts",
    edit_count: 3,
    first_seq: 1,
    last_seq: 10,
    first_ts: "2026-06-28T10:00:01Z",
    last_ts: "2026-06-28T10:00:10Z",
    has_diff: true,
    diff_refs: [{ seq: 5, tool_call_id: "tc_5" }],
  },
  {
    path: "src/db.ts",
    edit_count: 1,
    first_seq: 3,
    last_seq: 3,
    first_ts: "2026-06-28T10:00:03Z",
    last_ts: "2026-06-28T10:00:03Z",
    has_diff: false,
    diff_refs: [],
  },
];

const server = setupServer(
  http.get("/api/sessions/:id/files", () =>
    HttpResponse.json({ agent_id: "a_1", files: mockFiles }),
  ),
);

beforeAll(() => server.listen({ onUnhandledRequest: "bypass" }));
afterEach(() => { cleanup(); server.resetHandlers(); });
afterAll(() => server.close());

const tracked = (path: string, extra: Partial<TrackedFile> = {}): TrackedFile => ({ ...mockFiles[1], path, ...extra });
const list = (files: TrackedFile[], workspace_root?: string) =>
  server.use(http.get("/api/sessions/:id/files", () => HttpResponse.json({ agent_id: "a_1", files, workspace_root })));
const openFolder = (name: RegExp) => fireEvent.click(screen.getByRole("button", { name }));
const trail = () => within(screen.getByRole("navigation", { name: "Current folder" }));

// FS-05.R56/A35: one folder at a time, names rather than paths.
describe("FilesTab folders", () => {
  it.each([
    ["/work", "/work/shared", "shared/docs/plan.md", "Shared folder"],
    ["/work/app", "/work/shared", "../shared/docs/plan.md", "Shared folder"],
    ["/work/app", "/work", "docs/plan.md", "app"],
    ["/", "/shared", "docs/plan.md", "Project files"],
  ])("classifies relative paths with nested roots %s %s", async (cwd, shared, path, heading) => {
    list([tracked(path)], cwd);
    const open = vi.fn();
    render(<FilesTab agentId="a_1" sharedRoot={shared} onOpenFile={open} />);
    expect(await screen.findByRole("heading")).toHaveTextContent(heading);
    openFolder(/^docs folder/);
    fireEvent.click(screen.getByRole("button", { name: "plan.md" }));
    expect(open).toHaveBeenCalledWith({ path });
  });
  it("groups files by where they live and shows only names inside a folder", async () => {
    list([
      tracked("ui/src/chat/Turn.tsx", { edit_count: 3 }),
      tracked("/work/app/docs/plan.md"),
      tracked("/home/shared/app/notes/idea.md"),
      tracked("/tmp/scratch.txt"),
    ], "/work/app");
    render(<FilesTab agentId="a_1" sharedRoot="/home/shared/app" onOpenFile={() => {}} />);
    expect((await screen.findAllByRole("heading")).map((h) => h.textContent)).toEqual(["app", "Shared folder", "Other locations"]);
    // ui holds one folder holding one folder: a single press passes all three.
    openFolder(/^ui \/ src \/ chat folder/);
    expect(screen.getByRole("button", { name: "Turn.tsx" })).toHaveAttribute("title", "ui/src/chat/Turn.tsx");
    expect(screen.getByText("3 edits")).toBeInTheDocument();
    expect(screen.queryByText("plan.md")).toBeNull();
    expect(trail().getByText("chat")).toHaveAttribute("aria-current", "location");
    fireEvent.click(trail().getByRole("button", { name: "All files" }));
    openFolder(/^docs folder/);
    expect(screen.getByRole("button", { name: "plan.md" })).toBeInTheDocument();
  });

  it("keeps focus in the list: into the first row, back to the folder left", async () => {
    list([tracked("a/x/one.md"), tracked("a/y/two.md")], "/work/app");
    render(<FilesTab agentId="a_1" onOpenFile={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: /^a folder/ }));
    expect(screen.getByRole("button", { name: /^x folder/ })).toHaveFocus();
    fireEvent.keyDown(document.activeElement!, { key: "ArrowDown" });
    expect(screen.getByRole("button", { name: /^y folder/ })).toHaveFocus();
    fireEvent.click(document.activeElement!);
    expect(screen.getByRole("button", { name: "two.md" })).toHaveFocus();
    fireEvent.keyDown(document.activeElement!, { key: "Backspace" });
    expect(screen.getByRole("button", { name: /^y folder/ })).toHaveFocus();
  });

  it("searches every folder and tells same-named files apart", async () => {
    list([tracked("a/x/y/plan.md"), tracked("b/x/y/plan.md"), tracked("b/other.md")], "/work/app");
    render(<FilesTab agentId="a_1" onOpenFile={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: /^a \/ x \/ y folder/ }));
    const search = screen.getByRole("searchbox", { name: "Search files" });
    fireEvent.change(search, { target: { value: "PLAN" } });
    expect(screen.getByText("2 matches")).toBeInTheDocument();
    expect(screen.getByText("… / a / x / y")).toBeInTheDocument();
    expect(screen.getByText("… / b / x / y")).toBeInTheDocument();
    fireEvent.change(search, { target: { value: "zzz" } });
    expect(screen.getByText("No files match this search.")).toBeInTheDocument();
    fireEvent.change(search, { target: { value: "" } });
    expect(trail().getByText("y")).toHaveAttribute("aria-current", "location");
  });

  it("returns to the same folder and search after a file was shown instead", async () => {
    list([tracked("a/one.md"), tracked("b/two.md")], "/work/app");
    const place = { current: { folder: "", filter: "", scroll: 0 } };
    const first = render(<FilesTab agentId="a_1" place={place} onOpenFile={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: /^b folder/ }));
    first.unmount();
    const second = render(<FilesTab agentId="a_1" place={place} onOpenFile={() => {}} />);
    expect(await screen.findByRole("button", { name: "two.md" })).toBeInTheDocument();
    second.unmount();
    // The folder's only file is no longer listed: the nearest folder left shows.
    list([tracked("a/one.md")], "/work/app");
    render(<FilesTab agentId="a_1" place={place} onOpenFile={() => {}} />);
    expect(await screen.findByRole("button", { name: /^a folder/ })).toBeInTheDocument();
  });

  it("shows empty state when no files", async () => {
    list([]);
    render(<FilesTab agentId="a_1" />);
    await screen.findByText(/No files tracked yet/);
  });
});

// FS-05.A20 (R37) — a tracked-file row opens the same viewer a chat file link
// does, and Copy/Diff keep working beside it rather than being replaced.
describe("tracked rows as a file-viewer entry point", () => {
  it("opens the named file while Copy and Diff still work", async () => {
    const onOpenFile = vi.fn();
    const onReveal = vi.fn();
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, { clipboard: { writeText } });
    render(<FilesTab agentId="a_1" onReveal={onReveal} onOpenFile={onOpenFile} />);

    fireEvent.click(await screen.findByRole("button", { name: /^src folder/ }));
    fireEvent.click(screen.getByRole("button", { name: "auth.ts" }));
    expect(onOpenFile).toHaveBeenCalledWith({ path: "src/auth.ts" });

    fireEvent.click(screen.getByRole("button", { name: "Copy path of auth.ts" }));
    expect(writeText).toHaveBeenCalledWith("src/auth.ts");
    expect(screen.queryByRole("button", { name: "Diff db.ts" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Diff auth.ts" }));
    expect(onReveal).toHaveBeenCalledWith(5);
  });

  it("leaves the name inert on a surface with no viewer", async () => {
    render(<FilesTab agentId="a_1" />);
    fireEvent.click(await screen.findByRole("button", { name: /^src folder/ }));
    expect(screen.getByTitle("src/auth.ts")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "auth.ts" })).not.toBeInTheDocument();
  });
});

describe("FilesTab Open in Finder", () => {
  async function openMenu(supported: boolean) {
    resetRevealSupportedForTest();
    server.use(http.get("/api/capabilities", () => HttpResponse.json({ reveal_in_finder: supported })));
    render(<RevealInFinderProvider agentId="a_1"><FilesTab agentId="a_1" /></RevealInFinderProvider>);
    fireEvent.click(await screen.findByRole("button", { name: /^src folder/ }));
    const path = screen.getByTitle("src/auth.ts");
    await new Promise((resolve) => setTimeout(resolve, 20));
    fireEvent.contextMenu(path);
  }

  it("reveals the file through the chat route when the host supports it", async () => {
    let body: unknown;
    server.use(http.post("/api/sessions/a_1/file/reveal-in-finder", async ({ request }) => { body = await request.json(); return new HttpResponse(null, { status: 204 }); }));
    await openMenu(true);
    fireEvent.click(await screen.findByText("Open in Finder"));
    await waitFor(() => expect(body).toEqual({ path: "src/auth.ts" }));
  });

  it("omits it when the host does not support it", async () => {
    await openMenu(false);
    expect(await screen.findByText("Copy path")).toBeInTheDocument();
    expect(screen.queryByText("Open in Finder")).toBeNull();
  });
});
