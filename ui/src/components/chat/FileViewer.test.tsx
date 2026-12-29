import React from "react";
import fs from "node:fs";
import path from "node:path";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { setupServer } from "msw/node";
import { http, HttpResponse } from "msw";
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { MemoryRouter, useSearchParams } from "react-router-dom";
import { FileViewer, FileViewerView, useFileReader } from "./FileViewer";
import { useUiStore } from "../../store/uiStore";
import { draftKey, putDraft } from "../../features/fileTabs/drafts";
import { RevealInFinderProvider, resetRevealSupportedForTest } from "../../lib/revealInFinder";
import { CONVERSATION_FILE_KEYS, readFileTarget, writeFileTarget } from "../../features/fileTabs/useFileTabRoute";

const GO_SOURCE = "package state\n\nfunc Read() {}\n";

function fileBody(overrides: Record<string, unknown> = {}) {
  return {
    agent_id: "a_1",
    path: "internal/state/messages.go",
    size: GO_SOURCE.length,
    mod_time: "2026-09-10T10:00:00Z",
    line_count: 3,
    content: GO_SOURCE,
    truncated: false,
    language: "go",
    ...overrides,
  };
}

/** A plain-text snapshot of `count` numbered lines. */
function numbered(count: number) {
  return { line_count: count, content: Array.from({ length: count }, (_, i) => `line ${i + 1}`).join("\n") };
}

let reads: string[] = [];

const server = setupServer(
  http.get("/api/sessions/:id/file", ({ request }) => {
    const requested = new URL(request.url).searchParams.get("path") ?? "";
    reads.push(requested);
    if (requested.endsWith(".md")) {
      return HttpResponse.json(fileBody({ path: requested, content: "# Title\n\nSee [other](other.go).\n", language: "markdown", line_count: 3 }));
    }
    return HttpResponse.json(fileBody({ path: requested }));
  }),
);

beforeAll(() => server.listen({ onUnhandledRequest: "bypass" }));
afterEach(() => { cleanup(); server.resetHandlers(); reads = []; });
afterAll(() => server.close());

function refuse(code: string, message: string, status = 422) {
  server.use(http.get("/api/sessions/:id/file", () =>
    HttpResponse.json({ error: { code, message, details: {} } }, { status })));
}

describe("FileViewer", () => {
  // FS-03.A107 (R139) — the desktop header is a compact icon row.
  it("names its icon toggle and offers Reload only where freshness cannot follow the file", async () => {
    server.use(http.get("/api/sessions/:id/file", ({ request }) => {
      const url = new URL(request.url);
      const path = url.searchParams.get("path") ?? "";
      if (url.searchParams.get("probe")) return HttpResponse.json({ path, observed_revision: "r1" });
      reads.push(path);
      return HttpResponse.json(fileBody({ path, content: "# Title\n", language: "markdown", line_count: 1, observed_revision: "r1" }));
    }));
    render(<FileViewer agentId="a_1" link={{ path: "notes.md" }} onClose={vi.fn()} />);
    await screen.findByRole("heading", { name: "Title" });
    const display = screen.getByRole("group", { name: "Markdown display" });
    expect(within(display).getByRole("button", { name: "Rendered" })).toHaveAttribute("title", "Rendered");
    expect(within(display).getByRole("button", { name: "Rendered" }).textContent).toBe("");
    expect(within(display).getByRole("button", { name: "Source" })).toHaveAttribute("aria-pressed", "false");
    expect(screen.queryByRole("button", { name: "Reload" })).toBeNull();
    // Without tabs the reader keeps its own close control.
    expect(screen.getByRole("button", { name: "Close" })).toBeInTheDocument();
    expect(reads).toEqual(["notes.md"]);
  });

  it("offers Retry beside a failed first read", async () => {
    let fail = true;
    server.use(http.get("/api/sessions/:id/file", ({ request }) => {
      const path = new URL(request.url).searchParams.get("path") ?? "";
      reads.push(path);
      if (fail) return HttpResponse.json({ error: { code: "io_error", message: "That file could not be read.", details: {} } }, { status: 500 });
      return HttpResponse.json(fileBody({ path }));
    }));
    render(<FileViewer agentId="a_1" link={{ path: "x.go" }} onClose={vi.fn()} />);
    const alert = await screen.findByRole("alert");
    fail = false;
    fireEvent.click(within(alert).getByRole("button", { name: "Retry" }));
    expect(await screen.findByText(/package/)).toBeInTheDocument();
    expect(reads).toEqual(["x.go", "x.go"]);
  });

  it("keeps a recovered draft editable when the source file was deleted", async () => {
    const identity = { owner: "conversation:deleted-file-recovery", path: "deleted.txt" };
    putDraft({ ...identity, version: 1, key: draftKey(identity), lineage: "kept", generation: 1, text: "keep my work", baseRevision: "old", displayMode: "source" });
    const save = vi.fn();
    function RecoveredReader() {
      const reader = useFileReader({ agentId: "deleted-file-recovery", link: { path: identity.path },
        load: async () => { throw new Error("File no longer exists"); }, editor: { identity, save } });
      return <FileViewerView reader={reader} />;
    }
    render(<RecoveredReader />);
    expect(await screen.findByLabelText("File source draft")).toHaveValue("keep my work");
    await waitFor(() => expect(screen.getByRole("button", { name: "Save" })).not.toBeDisabled());
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await screen.findByText(/Save was not confirmed/);
    expect(screen.getByLabelText("File source draft")).toHaveValue("keep my work");
    expect(save).not.toHaveBeenCalled();
  });
  // FS-03.R109: verify the actual reader's mode/citation/reload boundary.
  // jsdom cannot prove frame rendering/isolation; the Chromium journey does.
  it("previews complete HTML in an opaque script sandbox and preserves Source and Reload", async () => {
    let content = '<!doctype html><html><head><style>body{color:red}</style></head><body><button>Run</button><script>document.title="Ready"</script></body></html>';
    server.use(http.get("/api/sessions/:id/file", () => HttpResponse.json(fileBody({ path: "page.HTML", content, language: "html" }))));
    render(<FileViewer agentId="a_1" link={{ path: "page.HTML" }} onClose={vi.fn()} />);
    const frame = await screen.findByTitle("HTML preview: page.HTML");
    expect(frame).toHaveAttribute("sandbox", "allow-scripts");
    expect(frame.getAttribute("srcdoc")).toContain(content.replace("<!doctype html>", ""));
    expect(frame.getAttribute("srcdoc")).toContain("default-src 'none'");
    fireEvent.click(screen.getByRole("button", { name: "Source" }));
    expect(screen.queryByTitle("HTML preview: page.HTML")).toBeNull();
    const source = document.querySelector(".file-viewer-body code")!.cloneNode(true) as HTMLElement;
    source.querySelectorAll(".linenumber").forEach((number) => number.remove());
    expect(source.textContent).toBe(content);
    fireEvent.click(screen.getByRole("button", { name: "Rendered" }));
    content = "<h1>Updated</h1>";
    fireEvent.click(screen.getByRole("button", { name: "Reload" }));
    await waitFor(() => expect(screen.getByTitle("HTML preview: page.HTML").getAttribute("srcdoc")).toContain(content));
  });

  it("keeps cited and truncated HTML in Source", async () => {
    Element.prototype.scrollIntoView = vi.fn();
    let truncated = false;
    server.use(http.get("/api/sessions/:id/file", () => HttpResponse.json(fileBody({ path: "page.htm", content: "<h1>Title</h1>", language: "html", truncated }))));
    const view = render(<FileViewer agentId="a_1" link={{ path: "page.htm", line: 1 }} onClose={vi.fn()} />);
    await screen.findByRole("group", { name: "HTML display" });
    // FS-03.A107
    const rendered = screen.getByRole("button", { name: "Rendered" });
    expect(rendered).toBeDisabled();
    expect(rendered.getAttribute("title")).toMatch(/^Rendered\b.*cited source line.*open this file without a line citation/);
    expect(screen.queryByTitle("HTML preview: page.htm")).toBeNull();
    truncated = true;
    view.rerender(<FileViewer agentId="a_1" link={{ path: "large.htm" }} onClose={vi.fn()} />);
    await screen.findByText(/Showing the first/);
    expect(screen.queryByRole("group", { name: "HTML display" })).toBeNull();
    expect(document.querySelector("iframe")).toBeNull();
  });

  it("opens the HTML header menu only on right-click and dispatches only on selection", async () => {
    const open = vi.fn().mockResolvedValue({});
    server.use(http.get("/api/sessions/:id/file", () => HttpResponse.json(fileBody({ path: "page.html", content: "<h1>Title</h1>", language: "html" }))));
    render(<FileViewer agentId="a_1" link={{ path: "page.html" }} onClose={vi.fn()} onOpenInBrowser={open} />);
    await screen.findByTitle("HTML preview: page.html");
    expect(open).not.toHaveBeenCalled();
    fireEvent.contextMenu(screen.getByTitle("page.html"), { clientX: 10, clientY: 20 });
    expect(screen.getByRole("button", { name: "Copy path" })).toBeInTheDocument();
    expect(open).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Open in browser" }));
    expect(open).toHaveBeenCalledWith("page.html");
  });

  it("formats complete JSON and keeps exact Source and cited line numbering", async () => {
    Element.prototype.scrollIntoView = vi.fn();
    const content = '{"name":"Chuck","items":[1,2]}';
    server.use(http.get("/api/sessions/:id/file", () => HttpResponse.json(fileBody({ path: "data.json", content, language: "json" }))));
    const view = render(<FileViewer agentId="a_1" link={{ path: "data.json" }} onClose={vi.fn()} />);
    await screen.findByRole("group", { name: "JSON display" });
    expect(document.querySelector(".file-viewer-body code")?.textContent).toBe('{\n  "name": "Chuck",\n  "items": [\n    1,\n    2\n  ]\n}');
    expect(document.querySelector("[data-file-line]")).toBeNull();
    const body = document.querySelector<HTMLElement>(".file-viewer-body")!;
    body.scrollTop = 40;
    fireEvent.scroll(body);
    fireEvent.click(screen.getByRole("button", { name: "Source" }));
    expect(document.querySelector(".file-viewer-body code")?.textContent).toContain(content);
    fireEvent.click(screen.getByRole("button", { name: "Formatted" }));
    expect(body.scrollTop).toBe(40);
    view.rerender(<FileViewer agentId="a_1" link={{ path: "data.json", line: 1 }} onClose={vi.fn()} />);
    expect(document.querySelector('[data-file-marked="true"]')).not.toBeNull();
    // FS-03.A107
    const formatted = screen.getByRole("button", { name: "Formatted" });
    expect(formatted).toBeDisabled();
    expect(formatted.getAttribute("title")).toMatch(/^Formatted\b.*cited source line.*open this file without a line citation/);
  });

  it.each([{ content: '{"incomplete":', truncated: false }, { content: '{"valid":true}', truncated: true }, { content: "[".repeat(129) + "0" + "]".repeat(129), truncated: false }])("keeps unformattable JSON as source: %j", async (partial) => {
    server.use(http.get("/api/sessions/:id/file", () => HttpResponse.json(fileBody({ path: "data.json", language: "json", ...partial }))));
    render(<FileViewer agentId="a_1" link={{ path: "data.json" }} onClose={vi.fn()} />);
    await screen.findByText("data.json");
    await waitFor(() => expect(document.querySelector("[data-file-line]")).not.toBeNull());
    expect(screen.queryByRole("button", { name: "Formatted" })).not.toBeInTheDocument();
  });

  it("preserves large numbers, duplicate keys and string escapes while formatting JSON", async () => {
    const content = '{"id":12345678901234567890,"id":1e999,"text":"[a,b]\\u0020"}';
    server.use(http.get("/api/sessions/:id/file", () => HttpResponse.json(fileBody({ path: "ids.json", content, language: "json" }))));
    render(<FileViewer agentId="a_1" link={{ path: "ids.json" }} onClose={vi.fn()} />);
    await screen.findByRole("button", { name: "Formatted" });
    expect(document.querySelector(".file-viewer-body code")?.textContent).toBe('{\n  "id": 12345678901234567890,\n  "id": 1e999,\n  "text": "[a,b]\\u0020"\n}');
  });

  // FS-03.R138: a displayed image's menu leads with Copy image, which writes PNG.
  it("copies a displayed image as PNG from its context menu", async () => {
    const oldCreate = URL.createObjectURL;
    const oldRevoke = URL.revokeObjectURL;
    URL.createObjectURL = vi.fn(() => "blob:copy-image");
    URL.revokeObjectURL = vi.fn();
    const write = vi.fn(() => Promise.resolve());
    const items: Array<Record<string, Promise<Blob>>> = [];
    vi.stubGlobal("ClipboardItem", class { constructor(data: Record<string, Promise<Blob>>) { items.push(data); } });
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { write } });
    try {
      server.use(http.get("/api/sessions/:id/file", () => HttpResponse.json(fileBody({ path: "image.png", content: "", line_count: 0, image: { mime_type: "image/png", data: "aW1hZ2U=" } }))));
      render(<FileViewer agentId="a_1" link={{ path: "image.png" }} onClose={vi.fn()} />);
      fireEvent.contextMenu(await screen.findByRole("img", { name: "image.png" }), { clientX: 10, clientY: 10 });
      const labels = screen.getAllByRole("button").filter((button) => button.closest(".context-menu")).map((button) => button.textContent);
      expect(labels[0]).toBe("Copy image");
      expect(labels).toContain("Copy path");
      fireEvent.click(screen.getByRole("button", { name: "Copy image" }));
      await waitFor(() => expect(write).toHaveBeenCalledTimes(1));
      const png = await items[0]["image/png"];
      expect(png.type).toBe("image/png");
      expect(png.size).toBe("image".length);

      // Without image clipboard support the action reports inside the viewer, where a
      // modal reader or the phone can show it; no desktop toast is involved.
      const toastsBefore = useUiStore.getState().toasts.length;
      vi.stubGlobal("ClipboardItem", undefined);
      fireEvent.contextMenu(screen.getByRole("img", { name: "image.png" }), { clientX: 10, clientY: 10 });
      fireEvent.click(screen.getByRole("button", { name: "Copy image" }));
      const alert = await screen.findByRole("alert");
      expect(alert).toHaveTextContent("Copy failed");
      expect(alert.closest('[data-ui="file-viewer"]')).not.toBeNull();
      expect(useUiStore.getState().toasts).toHaveLength(toastsBefore);
      expect(write).toHaveBeenCalledTimes(1);
      fireEvent.click(screen.getByRole("button", { name: "Dismiss" }));
      expect(screen.queryByRole("alert")).toBeNull();
    } finally {
      cleanup();
      vi.unstubAllGlobals();
      Reflect.deleteProperty(navigator, "clipboard");
      URL.createObjectURL = oldCreate;
      URL.revokeObjectURL = oldRevoke;
    }
  });

  // FS-03.R138: the failure belongs to the open file's reader, so a write that rejects
  // after the view moved (Focus file back to chat) still shows in the new view.
  it("shows a Copy image failure that lands after the view is remounted", async () => {
    const oldCreate = URL.createObjectURL;
    const oldRevoke = URL.revokeObjectURL;
    URL.createObjectURL = vi.fn(() => "blob:copy-image");
    URL.revokeObjectURL = vi.fn();
    let reject: (error: Error) => void = () => {};
    const write = vi.fn(() => new Promise<void>((_resolve, fail) => { reject = fail; }));
    vi.stubGlobal("ClipboardItem", class { constructor(public data: Record<string, Promise<Blob>>) {} });
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { write } });
    server.use(http.get("/api/sessions/:id/file", () => HttpResponse.json(fileBody({ path: "image.png", content: "", line_count: 0, image: { mime_type: "image/png", data: "aW1hZ2U=" } }))));
    let move: () => void = () => {};
    function Moving() {
      const reader = useFileReader({ agentId: "a_1", link: { path: "image.png" } });
      const [place, setPlace] = React.useState<"focused" | "docked">("focused");
      move = () => setPlace("docked");
      return <FileViewerView key={place} variant={place} reader={reader} />;
    }
    try {
      render(<Moving />);
      fireEvent.contextMenu(await screen.findByRole("img", { name: "image.png" }), { clientX: 10, clientY: 10 });
      fireEvent.click(screen.getByRole("button", { name: "Copy image" }));
      await waitFor(() => expect(write).toHaveBeenCalledTimes(1));
      React.act(() => move());
      expect(document.querySelector('[data-variant="docked"]')).not.toBeNull();
      React.act(() => reject(new Error("Write blocked")));
      expect(await screen.findByRole("alert")).toHaveTextContent("Copy failed: Write blocked");
    } finally {
      cleanup();
      vi.unstubAllGlobals();
      Reflect.deleteProperty(navigator, "clipboard");
      URL.createObjectURL = oldCreate;
      URL.revokeObjectURL = oldRevoke;
    }
  });

  // FS-03.R138: a JPEG that cannot be drawn is a conversion failure, not a blank PNG.
  it("reports Copy failed and writes nothing when a JPEG cannot be drawn for conversion", async () => {
    const oldCreate = URL.createObjectURL;
    const oldRevoke = URL.revokeObjectURL;
    URL.createObjectURL = vi.fn(() => "blob:copy-image");
    URL.revokeObjectURL = vi.fn();
    const toBlob = vi.spyOn(HTMLCanvasElement.prototype, "toBlob");
    const getContext = vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue(null);
    const written: Blob[] = [];
    // The real clipboard awaits each item's data before replacing its contents.
    const write = vi.fn(async (items: Array<{ data: Record<string, Promise<Blob>> }>) => { written.push(await items[0].data["image/png"]); });
    vi.stubGlobal("ClipboardItem", class { constructor(public data: Record<string, Promise<Blob>>) {} });
    vi.stubGlobal("createImageBitmap", vi.fn(async () => ({ width: 4, height: 3, close: vi.fn() })));
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { write } });
    try {
      server.use(http.get("/api/sessions/:id/file", () => HttpResponse.json(fileBody({ path: "photo.jpg", content: "", line_count: 0, image: { mime_type: "image/jpeg", data: "aW1hZ2U=" } }))));
      render(<FileViewer agentId="a_1" link={{ path: "photo.jpg" }} onClose={vi.fn()} />);
      fireEvent.contextMenu(await screen.findByRole("img", { name: "photo.jpg" }), { clientX: 10, clientY: 10 });
      fireEvent.click(screen.getByRole("button", { name: "Copy image" }));
      expect(await screen.findByRole("alert")).toHaveTextContent("Copy failed: The image could not be converted.");
      expect(written).toEqual([]);
      expect(toBlob).not.toHaveBeenCalled();
    } finally {
      cleanup();
      getContext.mockRestore();
      toBlob.mockRestore();
      vi.unstubAllGlobals();
      Reflect.deleteProperty(navigator, "clipboard");
      URL.createObjectURL = oldCreate;
      URL.revokeObjectURL = oldRevoke;
    }
  });

  // FS-03.R119/R138: the loaded file's path is literal, so a `#` in its name is kept
  // by Copy path and by the reveal target, from the image menu and the path header.
  it("keeps a literal # in the loaded file's name for Copy path and Open in Finder", async () => {
    resetRevealSupportedForTest();
    const oldCreate = URL.createObjectURL;
    const oldRevoke = URL.revokeObjectURL;
    URL.createObjectURL = vi.fn(() => "blob:copy-image");
    URL.revokeObjectURL = vi.fn();
    const writeText = vi.fn(() => Promise.resolve());
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    const reveals: string[] = [];
    let capabilities = false;
    server.use(
      http.get("/api/capabilities", () => { capabilities = true; return HttpResponse.json({ reveal_in_finder: true }); }),
      http.post("/api/sessions/:id/file/reveal-in-finder", async ({ request }) => {
        reveals.push(((await request.json()) as { path: string }).path);
        return new HttpResponse(null, { status: 204 });
      }),
      http.get("/api/sessions/:id/file", () => HttpResponse.json(fileBody({ path: "design#final.png", content: "", line_count: 0, image: { mime_type: "image/png", data: "aW1hZ2U=" } }))),
    );
    try {
      render(<RevealInFinderProvider agentId="a_1"><FileViewer agentId="a_1" link={{ path: "design#final.png" }} onClose={vi.fn()} /></RevealInFinderProvider>);
      const image = await screen.findByRole("img", { name: "design#final.png" });
      await waitFor(() => expect(capabilities).toBe(true));
      await new Promise((resolve) => setTimeout(resolve, 0));
      fireEvent.contextMenu(image, { clientX: 10, clientY: 10 });
      fireEvent.click(screen.getByRole("button", { name: "Copy path" }));
      await waitFor(() => expect(writeText).toHaveBeenCalledWith("design#final.png"));
      fireEvent.contextMenu(screen.getByTitle("design#final.png"), { clientX: 10, clientY: 10 });
      fireEvent.click(screen.getByRole("button", { name: "Open in Finder" }));
      await waitFor(() => expect(reveals).toEqual(["design#final.png"]));
    } finally {
      cleanup();
      Reflect.deleteProperty(navigator, "clipboard");
      URL.createObjectURL = oldCreate;
      URL.revokeObjectURL = oldRevoke;
      resetRevealSupportedForTest();
    }
  });

  it("previews image snapshots, reports decode failures, and releases their object URLs", async () => {
    const create = vi.fn(() => "blob:reader-image");
    const revoke = vi.fn();
    const oldCreate = URL.createObjectURL;
    const oldRevoke = URL.revokeObjectURL;
    URL.createObjectURL = create;
    URL.revokeObjectURL = revoke;
    try {
      server.use(http.get("/api/sessions/:id/file", () => HttpResponse.json(fileBody({ path: "image.png", content: "", line_count: 0, image: { mime_type: "image/png", data: "aW1hZ2U=" } }))));
      const view = render(<FileViewer agentId="a_1" link={{ path: "image.png" }} onClose={vi.fn()} />);
      const image = await screen.findByRole("img", { name: "image.png" });
      await waitFor(() => expect(image).toHaveAttribute("src", "blob:reader-image"));
      expect(screen.getByText(/Image preview/)).toBeInTheDocument();
      expect(document.querySelector("[data-file-line]")).toBeNull();
      fireEvent.error(image);
      expect(screen.getByRole("alert")).toHaveTextContent("This image could not be displayed.");
      fireEvent.click(within(screen.getByRole("alert")).getByRole("button", { name: "Retry" }));
      await screen.findByRole("img");
      expect(revoke).toHaveBeenCalledWith("blob:reader-image");
      view.unmount();
      expect(revoke).toHaveBeenCalledTimes(2);
    } finally {
      URL.createObjectURL = oldCreate;
      URL.revokeObjectURL = oldRevoke;
    }
  });

  it("keeps large source exact, with a cited line and selection inside a grouped block", async () => {
    Element.prototype.scrollIntoView = vi.fn();
    const onSelectionMenu = vi.fn();
    const content = "a".repeat(524288) + "\nsecond\n" + "x\n".repeat(4096) + "last";
    server.use(http.get("/api/sessions/:id/file", () => HttpResponse.json(fileBody({
      path: "big.go", content, size: content.length, line_count: 4099,
    }))));
    render(<FileViewer agentId="a_1" link={{ path: "big.go", line: 4099 }} onClose={vi.fn()} onSelectionMenu={onSelectionMenu} />);
    const last = await screen.findByText("last");
    expect(last).toHaveAttribute("data-file-marked", "true");
    const code = document.querySelector(".file-viewer-body code")!;
    expect(code.textContent === content).toBe(true);
    expect(code.childElementCount).toBeLessThan(2100);
    const node = code.firstElementChild!.firstChild!;
    window.getSelection()!.setBaseAndExtent(node, 524296, node, 524289);
    fireEvent.contextMenu(code);
    expect(onSelectionMenu).toHaveBeenLastCalledWith(expect.objectContaining({
      text: "second\n",
      draft: expect.objectContaining({ start_line: 2, end_line: 2, excerpt: "second" }),
    }));
    window.getSelection()!.setBaseAndExtent(node, 524289, node, 524297);
    fireEvent.contextMenu(code);
    expect(onSelectionMenu).toHaveBeenLastCalledWith(expect.objectContaining({
      text: "second\nx",
      draft: expect.objectContaining({ start_line: 2, end_line: 3, excerpt: "second\nx" }),
    }));
  });

  it("opens a dense source at its citation and reaches the tail and start on the same read", async () => {
    Element.prototype.scrollIntoView = vi.fn();
    const content = "START\n" + "a\n".repeat(199_999) + "CITATION\n" + "b\n".repeat(199_999) + "END";
    const read = vi.fn(() => HttpResponse.json(fileBody({
      path: "dense.log", content, size: content.length, line_count: 400_001,
    })));
    server.use(http.get("/api/sessions/:id/file", read));
    render(<FileViewer agentId="a_1" link={{ path: "dense.log", line: 200_001 }} onClose={vi.fn()} />);
    expect(await screen.findByText("CITATION")).toHaveAttribute("data-file-marked", "true");
    const controls = screen.getByRole("group", { name: "Source pages" });
    expect(screen.queryByText("END")).toBeNull();
    fireEvent.click(within(controls).getByRole("button", { name: "Last" }));
    expect(screen.getByText("END")).toHaveAttribute("data-file-line", "400001");
    fireEvent.click(within(controls).getByRole("button", { name: "First" }));
    expect(document.querySelector(".file-plain-source code")?.textContent).toBe(content.slice(0, content.indexOf("CITATION")));
    expect(read).toHaveBeenCalledTimes(1);
  });

  it("does not annotate a selection spanning the CSV fallback notice and grouped source", async () => {
    const onSelectionMenu = vi.fn();
    const content = "field\n" + "x".repeat(524288);
    server.use(http.get("/api/sessions/:id/file", () => HttpResponse.json(fileBody({
      path: "partial.csv", content, size: content.length, line_count: 2, truncated: true,
    }))));
    const { container } = render(<FileViewer agentId="a_1" link={{ path: "partial.csv" }} onClose={vi.fn()} onSelectionMenu={onSelectionMenu} />);
    const notice = await screen.findByText(/cannot be shown as a table/);
    const source = container.querySelector(".file-plain-source [data-file-line]")!;
    const noticeText = notice.firstChild as Text;
    window.getSelection()!.setBaseAndExtent(noticeText, noticeText.length - 4, source.firstChild!, 5);
    fireEvent.contextMenu(source);
    expect(onSelectionMenu).not.toHaveBeenCalled();
  });

  // FS-03.A35 (R52) — the viewer's content, its line anchor, replace-on-open,
  // Reload, and the Markdown toggle.
  it("renders the file's text with line numbers and names the file it read", async () => {
    render(<FileViewer agentId="a_1" link={{ path: "internal/state/messages.go" }} onClose={vi.fn()} />);

    expect(await screen.findByText(/package/)).toBeInTheDocument();
    expect(screen.getByText("internal/state/messages.go")).toBeInTheDocument();
    // Line numbering is what makes a cited line findable at all.
    expect(document.querySelector('[data-file-line="1"]')).not.toBeNull();
    expect(document.querySelector('[data-file-line="3"]')).not.toBeNull();
    // The panel states when it read, because it deliberately does not watch the file.
    expect(screen.getByText(/read/)).toBeInTheDocument();
  });

  it("scrolls to and marks a cited line", async () => {
    const scrollIntoView = vi.fn();
    Element.prototype.scrollIntoView = scrollIntoView;
    render(<FileViewer agentId="a_1" link={{ path: "internal/state/messages.go", line: 2 }} onClose={vi.fn()} />);

    await waitFor(() => expect(document.querySelector('[data-file-marked="true"]')).not.toBeNull());
    expect(document.querySelectorAll('[data-file-marked="true"]')).toHaveLength(1);
    expect(document.querySelector('[data-file-marked="true"]')?.getAttribute("data-file-line")).toBe("2");
    expect(scrollIntoView).toHaveBeenCalled();
  });

  it("replaces the open file when another is opened, holding one file and no tabs", async () => {
    const view = render(<FileViewer agentId="a_1" link={{ path: "internal/state/messages.go" }} onClose={vi.fn()} />);
    await screen.findByText("internal/state/messages.go");

    view.rerender(<FileViewer agentId="a_1" link={{ path: "ui/src/routes.tsx" }} onClose={vi.fn()} />);
    await screen.findByText("ui/src/routes.tsx");

    expect(screen.queryByText("internal/state/messages.go")).not.toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "Close" })).toHaveLength(1);
    expect(reads).toEqual(["internal/state/messages.go", "ui/src/routes.tsx"]);
  });

  it("applies a cited line to the file it names, not the shorter file it replaces", async () => {
    const scrolled: string[] = [];
    Element.prototype.scrollIntoView = function (this: Element) { scrolled.push(this.getAttribute("data-file-line") ?? ""); };
    const load = async (path: string) => fileBody({ path, ...numbered(path === "a.txt" ? 2 : 100), language: "text" });
    const view = render(<FileViewer agentId="a_1" link={{ path: "a.txt" }} load={load} onClose={vi.fn()} />);
    await waitFor(() => expect(document.querySelectorAll("[data-file-line]")).toHaveLength(2));
    view.rerender(<FileViewer agentId="a_1" link={{ path: "b.txt", line: 80 }} load={load} onClose={vi.fn()} />);
    await waitFor(() => expect(document.querySelectorAll("[data-file-line]")).toHaveLength(100));
    expect(scrolled).toEqual(["80"]);
  });

  // A slow Reload retains the readable snapshot and its anchors (FS-03.R110).
  describe("keeps the reading place through a slow Reload", () => {
    afterEach(() => vi.restoreAllMocks());

    function readerAt(snapshots: Array<Record<string, unknown> | Error | "pending">) {
      let release: (() => void) | null = null;
      const load = vi.fn((path: string) => {
        const next = snapshots.shift();
        if (next === "pending") {
          const reply = snapshots.shift() as Record<string, unknown>;
          return new Promise<ReturnType<typeof fileBody>>((resolve) => { release = () => resolve(fileBody({ path, ...reply })); });
        }
        return next instanceof Error ? Promise.reject(next) : Promise.resolve(fileBody({ path, ...next }));
      });
      // Every source line and rendered block is 20px tall, laid out from the body's top.
      vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
        const body = this.closest<HTMLElement>(".file-viewer-body");
        const blocks = this.parentElement?.classList.contains("file-viewer-rendered") ? [...this.parentElement.children] : null;
        const index = this.dataset.fileLine ? Number(this.dataset.fileLine) - 1 : blocks ? blocks.indexOf(this) : -1;
        const top = index < 0 || !body ? 0 : index * 20 - body.scrollTop;
        return { x: 0, y: top, top, left: 0, right: 500, bottom: top + 20, width: 500, height: 20, toJSON() {} } as DOMRect;
      });
      vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockReturnValue(999);
      render(<FileViewer agentId="a_1" link={{ path: "notes.md" }} load={load} onClose={vi.fn()} />);
      return { release: () => release?.() };
    }
    const body = () => document.querySelector(".file-viewer-body") as HTMLElement;
    const scrollTo = (top: number) => { body().scrollTop = top; fireEvent.scroll(body()); };
    const reloadToPlaceholder = async () => {
      fireEvent.click(screen.getByRole("button", { name: "Reload" }));
      await screen.findByRole("img", { name: "File changing or updating" });
      expect(screen.queryByText("Reading…")).toBeNull();
      expect(body().scrollTop).toBe(400);
    };
    const markdown = (count: number) => ({ language: "markdown", content: Array.from({ length: count }, (_, i) => `Paragraph ${i + 1}`).join("\n\n") });

    it("in Source", async () => {
      const reader = readerAt([numbered(100), "pending", numbered(100)]);
      await waitFor(() => expect(document.querySelectorAll("[data-file-line]")).toHaveLength(100));
      scrollTo(400);
      await reloadToPlaceholder();
      reader.release();
      await waitFor(() => expect(document.querySelectorAll("[data-file-line]")).toHaveLength(100));
      expect(body().scrollTop).toBe(400);
    });

    // The placeholder is not Markdown, so it must not count as Source either.
    it("in Rendered, keeping Source's own place too", async () => {
      const reader = readerAt([markdown(100), "pending", markdown(100)]);
      await waitFor(() => expect(document.querySelectorAll(".file-viewer-rendered > p")).toHaveLength(100));
      fireEvent.click(screen.getByRole("button", { name: "Source" }));
      scrollTo(200);
      fireEvent.click(screen.getByRole("button", { name: "Rendered" }));
      scrollTo(400);
      await reloadToPlaceholder();
      reader.release();
      await waitFor(() => expect(document.querySelectorAll(".file-viewer-rendered > p")).toHaveLength(100));
      expect(body().scrollTop).toBe(400);
      fireEvent.click(screen.getByRole("button", { name: "Source" }));
      expect(body().scrollTop).toBe(200);
    });

    it("clamps to the end of a shortened snapshot", async () => {
      const reader = readerAt([numbered(100), "pending", numbered(5)]);
      await waitFor(() => expect(document.querySelectorAll("[data-file-line]")).toHaveLength(100));
      scrollTo(400);
      await reloadToPlaceholder();
      reader.release();
      await waitFor(() => expect(document.querySelectorAll("[data-file-line]")).toHaveLength(5));
      expect(body().scrollTop).toBe(999);
    });

    it("after a failed Reload and a retry", async () => {
      readerAt([numbered(100), new Error("That file could not be read."), numbered(100)]);
      await waitFor(() => expect(document.querySelectorAll("[data-file-line]")).toHaveLength(100));
      scrollTo(400);
      fireEvent.click(screen.getByRole("button", { name: "Reload" }));
      await screen.findByRole("alert");
      expect(body().scrollTop).toBe(400);
      // A failed read marks the snapshot stale; its Retry replaces the inline Reload (FS-03.R139).
      expect(screen.queryByRole("button", { name: "Reload" })).toBeNull();
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));
      await waitFor(() => expect(document.querySelectorAll("[data-file-line]")).toHaveLength(100));
      expect(body().scrollTop).toBe(400);
    });
  });

  it("keeps legacy snapshots without an observation revision on explicit Reload", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      render(<FileViewer agentId="a_1" link={{ path: "internal/state/messages.go" }} onClose={vi.fn()} />);
      await waitFor(() => expect(reads).toHaveLength(1));

      await vi.advanceTimersByTimeAsync(30_000);
      expect(reads).toHaveLength(1);

      fireEvent.click(screen.getByRole("button", { name: "Reload" }));
      await waitFor(() => expect(reads).toHaveLength(2));
    } finally {
      vi.useRealTimers();
    }
  });

  // FS-03.R119: a right-click on a local link in a rendered Markdown file opens one
  // menu, and its Open in Finder reveals the linked file, not the file being read.
  it("opens one menu for a rendered file link and reveals the linked file", async () => {
    resetRevealSupportedForTest();
    const reveals: string[] = [];
    let capabilities = false;
    server.use(
      http.get("/api/capabilities", () => { capabilities = true; return HttpResponse.json({ reveal_in_finder: true }); }),
      http.post("/api/sessions/:id/file/reveal-in-finder", async ({ request }) => {
        reveals.push(((await request.json()) as { path: string }).path);
        return new HttpResponse(null, { status: 204 });
      }),
    );
    render(<RevealInFinderProvider agentId="a_1"><FileViewer agentId="a_1" link={{ path: "docs/notes.md" }} onClose={vi.fn()} onOpenFile={vi.fn()} /></RevealInFinderProvider>);
    await screen.findByRole("heading", { name: "Title" });
    await waitFor(() => expect(capabilities).toBe(true));
    await new Promise((resolve) => setTimeout(resolve, 0));
    fireEvent.contextMenu(screen.getByRole("button", { name: "other" }), { clientX: 5, clientY: 6 });
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(document.querySelectorAll(".context-menu")).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "Open in Finder" }));
    await waitFor(() => expect(reveals).toEqual(["docs/other.go"]));
    resetRevealSupportedForTest();
  });

  it("offers Rendered/Source for Markdown only, with the rendered form going through the sanitized renderer", async () => {
    const onOpenFile = vi.fn();
    render(<FileViewer agentId="a_1" link={{ path: "docs/notes.md" }} onClose={vi.fn()} onOpenFile={onOpenFile} />);

    // Rendered is the default: the heading is a heading, not literal `# Title`.
    expect(await screen.findByRole("heading", { name: "Title" })).toBeInTheDocument();
    // The rendered form gains no capability beyond an assistant message: its own
    // file link is the same upgraded control, not a browser navigation, and it
    // resolves against the viewed file's directory.
    fireEvent.click(screen.getByRole("button", { name: "other" }));
    expect(onOpenFile).toHaveBeenCalledWith({ path: "docs/other.go" });

    fireEvent.click(screen.getByRole("button", { name: "Source" }));
    await waitFor(() => expect(screen.queryByRole("heading", { name: "Title" })).not.toBeInTheDocument());
    expect(document.querySelector('[data-file-line="1"]')).not.toBeNull();

    cleanup();
    render(<FileViewer agentId="a_1" link={{ path: "internal/state/messages.go" }} onClose={vi.fn()} />);
    await screen.findByText(/package/);
    expect(screen.queryByRole("button", { name: "Rendered" })).not.toBeInTheDocument();
  });

  it("reports source selections with file lines and rendered selections without them", async () => {
    const onSelectionMenu = vi.fn();
    const view = render(<FileViewer agentId="a_1" link={{ path: "docs/notes.md" }} onClose={vi.fn()} onSelectionMenu={onSelectionMenu} />);
    const heading = await screen.findByRole("heading", { name: "Title" });
    selectContents(heading);
    fireEvent.contextMenu(heading.closest(".file-viewer-body") as HTMLElement, { clientX: 8, clientY: 9 });
    expect(onSelectionMenu).toHaveBeenLastCalledWith(expect.objectContaining({
      text: "Title",
      draft: { anchor_kind: "file", path: "docs/notes.md", excerpt: "Title", instruction: "" },
    }));

    onSelectionMenu.mockClear();
    fireEvent.click(screen.getByRole("button", { name: "Source" }));
    await waitFor(() => expect(document.querySelector('[data-file-line="1"]')).not.toBeNull());
    const first = document.querySelector('[data-file-line="1"]') as HTMLElement;
    const third = document.querySelector('[data-file-line="3"]') as HTMLElement;
    selectBetween(first, third);
    fireEvent.contextMenu(view.container.querySelector(".file-viewer-body") as HTMLElement, { clientX: 10, clientY: 11 });
    expect(onSelectionMenu).toHaveBeenLastCalledWith(expect.objectContaining({
      draft: expect.objectContaining({ anchor_kind: "file", path: "docs/notes.md", start_line: 1, end_line: 3 }),
    }));
  });

  // FS-03.R64: dot-segment spellings are normalized by the server, and the viewer
  // publishes that spelling so header, address, reload, and annotation anchor agree.
  it.each([
    ["./docs/../notes.go", "notes.go"],
    ["/work/docs/../notes.go", "/work/notes.go"],
  ])("republishes the normalized path for %s", async (requested, normalized) => {
    server.use(http.get("/api/sessions/:id/file", ({ request }) => {
      reads.push(new URL(request.url).searchParams.get("path") ?? "");
      return HttpResponse.json(fileBody({ path: normalized }));
    }));
    const onSelectionMenu = vi.fn();
    let location = "";
    function Harness() {
      const [params, setParams] = useSearchParams();
      const link = readFileTarget(params, CONVERSATION_FILE_KEYS);
      location = params.toString();
      if (!link) return null;
      return <FileViewer agentId="a_1" link={link} onClose={vi.fn()} onSelectionMenu={onSelectionMenu}
        onPathResolved={(path) => setParams((current) => writeFileTarget(current, CONVERSATION_FILE_KEYS, { ...link, path }), { replace: true })} />;
    }
    const url = `/?${new URLSearchParams({ file: requested, fileLine: "2" })}`;
    const view = render(<MemoryRouter initialEntries={[url]}><Harness /></MemoryRouter>);

    await waitFor(() => expect(new URLSearchParams(location).get("file")).toBe(normalized));
    expect(new URLSearchParams(location).get("fileLine")).toBe("2");
    expect(screen.getByText(normalized, { selector: ".file-viewer-path bdi" })).toBeInTheDocument();
    expect(reads).toEqual([requested]);

    const first = document.querySelector('[data-file-line="1"]') as HTMLElement;
    selectBetween(first, first);
    fireEvent.contextMenu(view.container.querySelector(".file-viewer-body") as HTMLElement);
    expect(onSelectionMenu).toHaveBeenLastCalledWith(expect.objectContaining({
      draft: expect.objectContaining({ path: normalized }),
    }));

    // A reload of the page reads the address, which now holds the normalized path.
    fireEvent.click(screen.getByRole("button", { name: "Reload" }));
    await waitFor(() => expect(reads).toEqual([requested, normalized]));
  });

  // BR-6: a link inside a rendered Markdown file resolves against that file's own directory, so
  // `../archive/x.md` from `docs/features/notes.md` is not refused as outside the working
  // directory and a sibling link reads the sibling.
  it("resolves a rendered file's own links against that file's directory (BR-6)", async () => {
    server.use(http.get("/api/sessions/:id/file", ({ request }) => {
      const requested = new URL(request.url).searchParams.get("path") ?? "";
      return HttpResponse.json(fileBody({ path: requested, content: "See [up](../archive/x.md) and [side](sibling.md).\n", language: "markdown", line_count: 1 }));
    }));
    const onOpenFile = vi.fn();
    render(<FileViewer agentId="a_1" link={{ path: "docs/features/notes.md" }} onClose={vi.fn()} onOpenFile={onOpenFile} />);

    fireEvent.click(await screen.findByRole("button", { name: "up" }));
    expect(onOpenFile).toHaveBeenLastCalledWith({ path: "docs/archive/x.md" });
    fireEvent.click(screen.getByRole("button", { name: "side" }));
    expect(onOpenFile).toHaveBeenLastCalledWith({ path: "docs/features/sibling.md" });
  });

  it("closes without reading anything else", async () => {
    const onClose = vi.fn();
    render(<FileViewer agentId="a_1" link={{ path: "internal/state/messages.go" }} onClose={onClose} />);
    await screen.findByText(/package/);

    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalledOnce();
  });

  // FS-03.A37 (R55) — every refusal names its reason in the viewer's own surface,
  // leaving the transcript readable.
  it("states each containment refusal in its own surface", async () => {
    for (const [code, message] of [
      ["path_refused", "that path is outside this agent's working directory"],
      ["not_found", "that file no longer exists"],
      ["workspace_unavailable", "this agent's working directory is no longer available"],
      ["not_a_file", "that path names a directory, not a file"],
      ["not_text", "that file is not text"],
      ["file_unreadable", "that file could not be read"],
    ] as const) {
      refuse(code, message);
      render(<FileViewer agentId="a_1" link={{ path: "anything" }} onClose={vi.fn()} />);
      expect(await screen.findByRole("alert")).toHaveTextContent(message);
      cleanup();
      server.resetHandlers();
    }
  });

  it("labels a bounded partial read rather than implying the whole file", async () => {
    server.use(http.get("/api/sessions/:id/file", () =>
      HttpResponse.json(fileBody({ truncated: true, line_count: 2000, size: 9_000_000 }))));
    render(<FileViewer agentId="a_1" link={{ path: "build.log" }} onClose={vi.fn()} />);

    expect(await screen.findByText(/larger than the viewer reads/)).toBeInTheDocument();
  });

  it("ignores a slower earlier read landing after a newer one", async () => {
    // Opening another file while the first is still in flight must not be
    // overwritten when the first answer arrives (INV §1).
    let release: (() => void) | null = null;
    server.use(http.get("/api/sessions/:id/file", async ({ request }) => {
      const requested = new URL(request.url).searchParams.get("path") ?? "";
      if (requested === "slow.go") {
        await new Promise<void>((resolve) => { release = resolve; });
        return HttpResponse.json(fileBody({ path: "slow.go", content: "STALE\n" }));
      }
      return HttpResponse.json(fileBody({ path: requested, content: "FRESH\n" }));
    }));

    const view = render(<FileViewer agentId="a_1" link={{ path: "slow.go" }} onClose={vi.fn()} />);
    view.rerender(<FileViewer agentId="a_1" link={{ path: "fast.go" }} onClose={vi.fn()} />);
    await screen.findByText(/FRESH/);

    release?.();
    await new Promise((resolve) => setTimeout(resolve, 10));
    expect(screen.queryByText(/STALE/)).not.toBeInTheDocument();
    expect(screen.getByText(/FRESH/)).toBeInTheDocument();
  });
});

function selectContents(element: HTMLElement) {
  const selection = window.getSelection();
  const range = document.createRange();
  range.selectNodeContents(element);
  selection?.removeAllRanges();
  selection?.addRange(range);
}

function selectBetween(start: HTMLElement, end: HTMLElement) {
  const selection = window.getSelection();
  const range = document.createRange();
  range.setStart(start, 0);
  range.setEnd(end, end.childNodes.length);
  selection?.removeAllRanges();
  selection?.addRange(range);
}

// FS-03.A36 (R53, R54) — the address is the open-file state, and the two layout
// forms are one component in two CSS states.
describe("the open file as part of the address", () => {
  it("round-trips ?file= and ?fileLine= and clears both on Close", () => {
    expect(readFileTarget(new URLSearchParams("tab=files"), CONVERSATION_FILE_KEYS)).toBeNull();
    expect(readFileTarget(new URLSearchParams("file=main.go"), CONVERSATION_FILE_KEYS)).toEqual({ path: "main.go" });
    expect(readFileTarget(new URLSearchParams("file=main.go&fileLine=12"), CONVERSATION_FILE_KEYS)).toEqual({ path: "main.go", line: 12 });
    // A parameter that cannot be resolved opens the viewer rather than failing
    // silently; a nonsense line just drops the anchor (FS-03.R54).
    expect(readFileTarget(new URLSearchParams("file=main.go&fileLine=nope"), CONVERSATION_FILE_KEYS)).toEqual({ path: "main.go" });

    const opened = writeFileTarget(new URLSearchParams("tab=transcript"), CONVERSATION_FILE_KEYS, { path: "a/b.go", line: 4 });
    expect(opened.get("tab")).toBe("transcript");
    expect(opened.get("file")).toBe("a/b.go");
    expect(opened.get("fileLine")).toBe("4");

    const closed = writeFileTarget(opened, CONVERSATION_FILE_KEYS, null);
    expect(closed.get("tab")).toBe("transcript");
    expect(closed.get("file")).toBeNull();
    expect(closed.get("fileLine")).toBeNull();

    // The two keys are always written together, so a stale line cannot outlive
    // the file that cited it.
    expect(writeFileTarget(opened, CONVERSATION_FILE_KEYS, { path: "c.go" }).get("fileLine")).toBeNull();
  });

  // jsdom evaluates no CSS and knows nothing of container queries, so the
  // stylesheet is the only witness that the viewer docks in its own leading track
  // and that the page-spanning panel leaves room for it without measured width (INV §13).
  it("docks through the transcript region's own grid with no measured width", () => {
    const css = fs.readFileSync(path.resolve(__dirname, "../../styles/features/agent.css"), "utf8");

    expect(css).toMatch(/\.transcript-wrap \{[^}]*grid-template-columns: auto minmax\(0, 1fr\) auto/);
    expect(css).toMatch(/\.file-viewer \{[^}]*grid-column: 1/);
    expect(css).toMatch(/\.transcript-view \{[^}]*grid-column: 2/);
    // The tray keeps the trailing track, so a docked tray and an open file
    // coexist rather than compete (FS-03.R53).
    expect(css).toMatch(/\.annotation-tray \{[^}]*grid-column: 3/);
    // Narrow form: the column takes width from the transcript.
    expect(css).toMatch(/\.file-viewer \{[^}]*width: min\(46cqi, 520px\)/);
    expect(css).toMatch(/\.file-viewer-body \[data-file-marked="true"\]/);
    // Docked form: the page-spanning panel already has room for the leading track.
    const docked = css.match(/@container transcript \(min-width: 860px\) \{([\s\S]*?)\n\}/);
    expect(docked).not.toBeNull();
    expect(docked![1]).toMatch(/\.file-viewer \{[^}]*width: min\(38cqi, 640px\)/);
    expect(css).toMatch(/\.chat-panel \{[^}]*max-width: none/);
  });
});
