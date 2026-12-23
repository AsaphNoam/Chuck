import React, { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { setupServer } from "msw/node";
import { http, HttpResponse } from "msw";
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { useAgentStore } from "../../store/agentStore";
import { useAnnotationStore } from "../../store/annotationStore";
import { useUiStore } from "../../store/uiStore";
import { AgentStage, type PanelSlots } from "./AgentStage";
import { TranscriptView } from "./TranscriptView";
import type { FileLink } from "./renderers/filePath";
import { MenuPortalContext, PointerContextMenu } from "../ui/PointerContextMenu";
import { ConversationTabsRoute } from "../../features/fileTabs/testing";
import { useFileTabsStore } from "../../features/fileTabs/store";

let reads: string[] = [];
let releaseSend: (() => void) | null = null;
let sends = 0;
const server = setupServer(
  http.get("/api/sessions/:id/file", ({ request }) => {
    const path = new URL(request.url).searchParams.get("path") ?? "";
    reads.push(path);
    return HttpResponse.json({
      agent_id: "a1", path, size: 20, mod_time: "2026-10-17T09:00:00Z", line_count: 3,
      content: path.endsWith(".md") ? "# Notes 原文\n\nSee [other](other.md).\n" : "package main\n\nfunc main() {}\n",
      truncated: false, language: path.endsWith(".md") ? "markdown" : "go",
    });
  }),
  http.post("/api/sessions/:id/annotations", async () => {
    sends += 1;
    await new Promise<void>((resolve) => { releaseSend = resolve; });
    return HttpResponse.json({ ok: true });
  }),
);
beforeAll(() => server.listen({ onUnhandledRequest: "bypass" }));
afterEach(() => {
  cleanup();
  reads = [];
  sends = 0;
  releaseSend = null;
  useAnnotationStore.setState({ bySource: {}, overallBySource: {}, editedAt: {}, collapsedBySource: {} });
  useAgentStore.setState({ agents: {} });
  useFileTabsStore.setState({ failure: null });
  server.resetHandlers();
});
afterAll(() => server.close());

const events = [{ kind: "assistant_text", seq: 7, text: "Reply" }];

// The full agent page's composition: the stage around a card holding the
// transcript, with the route's open file owned above both (FS-03.R54).
// `shown` false stands for another agent tab replacing the transcript.
function Page({ initial, agentId = "a1", shown = true }: { initial: FileLink | null; agentId?: string; shown?: boolean }) {
  const [slots, setSlots] = useState<PanelSlots | undefined>(undefined);
  const [client] = useState(() => new QueryClient({ defaultOptions: { queries: { retry: 0 } } }));
  return (
    <QueryClientProvider client={client}>
      <ConversationTabsRoute agentId={agentId} initial={initial}>
        {(tabs) => (
          <AgentStage source={agentId} onSlots={setSlots}>
            <div className="chat-card">
              {shown && <TranscriptView agentId={agentId} events={events} sourceActive annotationsEnabled fileTabs={tabs} onOpenFile={(link) => { if (link) tabs.open(link); }} panelSlots={slots} />}
            </div>
          </AgentStage>
        )}
      </ConversationTabsRoute>
    </QueryClientProvider>
  );
}

function seedDraft() {
  useAnnotationStore.setState({
    bySource: { a1: [{ seq: 7, excerpt: "Reply", instruction: "keep this" }] },
    overallBySource: {}, editedAt: { a1: Date.now() }, collapsedBySource: {},
  });
}

// FS-03.A73–A75, TS-08.R127/R129/R130.
describe("reader workspace", () => {
  it("moves the same read and tray into Focus file and back without reading again", async () => {
    seedDraft();
    render(<Page initial={{ path: "docs/notes.md" }} />);
    await screen.findByRole("heading", { name: /Notes/ });
    expect(screen.getByRole("separator", { name: "Resize file and conversation" })).toHaveAttribute("aria-valuenow");
    fireEvent.click(screen.getByRole("button", { name: "Source", exact: true } as never));

    fireEvent.click(screen.getByRole("button", { name: "Focus file" }));
    const dialog = await screen.findByRole("dialog", { name: "Focus file" });
    // Same snapshot, same display mode, same single tray with its instruction.
    expect(within(dialog).getByRole("button", { name: "Source" })).toHaveAttribute("aria-pressed", "true");
    expect(within(dialog).getByLabelText("Instruction")).toHaveValue("keep this");
    expect(document.querySelectorAll(".annotation-tray")).toHaveLength(1);
    expect(document.querySelectorAll(".file-viewer")).toHaveLength(1);
    expect(screen.queryByRole("separator")).toBeNull();
    expect(reads).toEqual(["docs/notes.md"]);

    fireEvent.click(within(dialog).getByRole("button", { name: "Return to chat" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.getByRole("button", { name: "Source" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByLabelText("Instruction")).toHaveValue("keep this");
    expect(reads).toEqual(["docs/notes.md"]);
  });

  it("opens a followed file as a tab inside focus, reloads only on request, and closes tabs there", async () => {
    render(<Page initial={{ path: "docs/notes.md" }} />);
    await screen.findByRole("heading", { name: /Notes/ });
    fireEvent.click(screen.getByRole("button", { name: "Focus file" }));
    const dialog = await screen.findByRole("dialog", { name: "Focus file" });
    fireEvent.click(within(dialog).getByRole("button", { name: "other" }));
    await waitFor(() => expect(reads).toEqual(["docs/notes.md", "docs/other.md"]));
    expect(within(dialog).getAllByRole("tab").map((tab) => tab.textContent)).toEqual(["notes.md", "other.md"]);
    fireEvent.click(within(dialog).getByRole("button", { name: "Reload" }));
    await waitFor(() => expect(reads).toHaveLength(3));

    // Closing one of two tabs keeps Focus file on the other, from memory (FS-03.R102);
    // the tab's own close control is Close file there (FS-03.R139).
    fireEvent.click(within(dialog).getByRole("button", { name: "Close other.md" }));
    expect(await within(dialog).findByRole("heading", { name: /Notes/ })).toBeInTheDocument();
    expect(within(dialog).getByRole("tab", { name: "notes.md" })).toHaveAttribute("aria-selected", "true");
    fireEvent.click(within(dialog).getByRole("button", { name: "Close notes.md" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.querySelector(".file-viewer")).toBeNull();
    expect(reads).toHaveLength(3);
  });

  // MODAL-TOAST-1 (FS-03.R138, INV §8): Focus file covers the desktop toast, so a
  // saved tab's menu failure shows inside the dialog, and the tab keeps its actions.
  it("shows a saved tab's Copy path failure inside Focus file, not as a hidden toast", async () => {
    const writeText = vi.fn(() => Promise.reject(new Error("Write blocked")));
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    try {
      render(<Page initial={{ path: "docs/notes.md" }} />);
      await screen.findByRole("heading", { name: /Notes/ });
      fireEvent.click(screen.getByRole("button", { name: "Focus file" }));
      const dialog = await screen.findByRole("dialog", { name: "Focus file" });
      const toastsBefore = useUiStore.getState().toasts.length;
      fireEvent.contextMenu(within(dialog).getByRole("tab", { name: "notes.md" }), { clientX: 10, clientY: 10 });
      fireEvent.click(await within(dialog).findByRole("button", { name: "Copy path" }));
      const alert = await within(dialog).findByRole("alert");
      expect(alert).toHaveTextContent("Copy failed: Write blocked");
      expect(writeText).toHaveBeenCalledWith("docs/notes.md");
      expect(useUiStore.getState().toasts).toHaveLength(toastsBefore);
      fireEvent.click(within(alert).getByRole("button", { name: "Dismiss" }));
      expect(within(dialog).queryByRole("alert")).toBeNull();
    } finally {
      Reflect.deleteProperty(navigator, "clipboard");
    }
  });

  // MODAL-TOAST-1 (INV §8): a tab-menu failure that lands after switching tabs still
  // shows in Focus file; it belongs to the open surface, not the tab it came from.
  it("shows a saved tab's late Copy path failure inside Focus file after a tab switch", async () => {
    let reject: (error: Error) => void = () => {};
    const writeText = vi.fn(() => new Promise<void>((_resolve, fail) => { reject = fail; }));
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    try {
      render(<Page initial={{ path: "docs/notes.md" }} />);
      await screen.findByRole("heading", { name: /Notes/ });
      fireEvent.click(screen.getByRole("button", { name: "Focus file" }));
      const dialog = await screen.findByRole("dialog", { name: "Focus file" });
      fireEvent.click(within(dialog).getByRole("button", { name: "other" }));
      await within(dialog).findByRole("tab", { name: "other.md" });
      fireEvent.contextMenu(within(dialog).getByRole("tab", { name: "other.md" }), { clientX: 10, clientY: 10 });
      fireEvent.click(await within(dialog).findByRole("button", { name: "Copy path" }));
      expect(writeText).toHaveBeenCalledWith("docs/other.md");
      fireEvent.click(within(dialog).getByRole("tab", { name: "notes.md" }));
      await waitFor(() => expect(within(dialog).getByRole("tab", { name: "notes.md" })).toHaveAttribute("aria-selected", "true"));
      const toastsBefore = useUiStore.getState().toasts.length;
      await act(async () => reject(new Error("Write blocked")));
      expect(await within(dialog).findByRole("alert")).toHaveTextContent("Copy failed: Write blocked");
      expect(useUiStore.getState().toasts).toHaveLength(toastsBefore);
    } finally {
      Reflect.deleteProperty(navigator, "clipboard");
    }
  });

  it("keeps a send in flight across focus and return", async () => {
    seedDraft();
    useAgentStore.setState({ agents: {} });
    render(<Page initial={{ path: "main.go" }} />);
    await screen.findByText(/package/);
    fireEvent.click(screen.getByRole("button", { name: "Send annotations" }));
    await waitFor(() => expect(sends).toBe(1));
    expect(screen.getByRole("button", { name: "Sending…" })).toBeDisabled();

    fireEvent.click(screen.getByRole("button", { name: "Focus file" }));
    const dialog = await screen.findByRole("dialog", { name: "Focus file" });
    expect(within(dialog).getByRole("button", { name: "Sending…" })).toBeDisabled();
    await act(async () => releaseSend?.());
    await waitFor(() => expect(useAnnotationStore.getState().bySource.a1 ?? []).toHaveLength(0));
    // The tray leaves with its last draft; the file stays open.
    expect(within(dialog).queryByRole("complementary", { name: "Pending annotations" })).toBeNull();
    expect(within(dialog).getByText(/package/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Return to chat" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(document.querySelector(".chat-side-end")).toBeEmptyDOMElement();
    expect(sends).toBe(1);
  });

  it("uses English reader controls and keeps the file's own text", async () => {
    render(<Page initial={{ path: "docs/notes.md" }} />);
    const heading = await screen.findByRole("heading", { name: /Notes/ });
    expect(heading).toHaveTextContent("Notes 原文");
    // A tabbed reader closes through its tab, not a header Close (FS-03.R139).
    expect(screen.queryByRole("button", { name: "Close" })).toBeNull();
    expect(screen.getByRole("button", { name: "Close notes.md" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Focus file" }));
    const dialog = await screen.findByRole("dialog", { name: "Focus file" });
    const labels = within(dialog).getAllByRole("button").map((button) => button.getAttribute("aria-label") ?? button.textContent ?? "");
    expect(labels).toEqual(expect.arrayContaining(["Rendered", "Source", "Return to chat"]));
    expect(labels).not.toContain("Close file");
    for (const label of labels) expect(label).not.toMatch(/[㐀-鿿]/);
  });
});

// jsdom has no layout: the stage reports `width` and each divider its 16px.
function stageWidth(width: () => number) {
  vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockImplementation(width);
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    const size = this.classList.contains("workspace-divider") ? 16 : 0;
    return { x: 0, y: 0, top: 0, left: 0, right: size, bottom: 0, width: size, height: 0, toJSON() {} } as DOMRect;
  });
}

// FS-03.R93/R96/A72, TS-08.R127/R128.
describe("reader workspace proportions", () => {
  afterEach(() => vi.restoreAllMocks());
  const stage = () => document.querySelector(".chat-stage") as HTMLElement;
  const sourceShown = () => waitFor(() => expect(document.querySelector("[data-file-line]")).not.toBeNull());

  // Docking adds the tray's own divider, so it docks only when the three
  // minimums (960px) fit beside both dividers: from a 992px stage.
  it("settles on one tray form around the docking threshold, opened there or resized through it", async () => {
    let width = 975;
    stageWidth(() => width);
    seedDraft();
    for (; width <= 993; width += 1) {
      const { unmount } = render(<Page initial={{ path: "main.go" }} />);
      await sourceShown();
      expect(stage()).toHaveAttribute("data-tray", width >= 992 ? "docked" : "overlay");
      unmount();
    }
    const { rerender } = render(<Page initial={{ path: "main.go" }} />);
    await sourceShown();
    for (width = 993; width >= 975; width -= 1) {
      rerender(<Page initial={{ path: "main.go" }} />);
      expect(stage()).toHaveAttribute("data-tray", width >= 992 ? "docked" : "overlay");
      expect(screen.getAllByRole("separator")).toHaveLength(width >= 992 ? 2 : 1);
    }
  });

  it("gives the space back when another tab replaces the transcript, and restores it on return", async () => {
    stageWidth(() => 1400);
    seedDraft();
    const { rerender } = render(<Page initial={{ path: "main.go" }} />);
    await sourceShown();
    expect(screen.getAllByRole("separator")).toHaveLength(2);
    rerender(<Page initial={{ path: "main.go" }} shown={false} />);
    expect(screen.queryAllByRole("separator")).toHaveLength(0);
    expect(stage()).not.toHaveAttribute("data-file");
    expect(stage()).not.toHaveAttribute("data-tray");
    rerender(<Page initial={{ path: "main.go" }} />);
    await sourceShown();
    expect(screen.getAllByRole("separator")).toHaveLength(2);
  });

  it("restores the initial split when the same page shows another agent", async () => {
    stageWidth(() => 1400);
    const { rerender } = render(<Page initial={{ path: "main.go" }} />);
    await sourceShown();
    const divider = () => screen.getByRole("separator", { name: "Resize file and conversation" });
    const initial = divider().getAttribute("aria-valuenow");
    fireEvent.keyDown(divider(), { key: "ArrowRight", shiftKey: true });
    const chosen = divider().getAttribute("aria-valuenow");
    expect(chosen).not.toBe(initial);
    rerender(<Page initial={{ path: "main.go" }} agentId="a2" />);
    await sourceShown();
    expect(divider()).toHaveAttribute("aria-valuenow", initial);
  });
});

describe("PointerContextMenu destination", () => {
  it("mounts inside a provided modal element and on the body otherwise", () => {
    const host = document.createElement("div");
    document.body.append(host);
    const menu = { x: 1, y: 2, actions: [{ label: "Copy", select: () => {} }] };
    const { unmount } = render(<MenuPortalContext.Provider value={host}><PointerContextMenu menu={menu} onClose={() => {}} /></MenuPortalContext.Provider>);
    expect(host.querySelector(".context-menu")).not.toBeNull();
    unmount();
    render(<PointerContextMenu menu={menu} onClose={() => {}} />);
    expect(document.body.querySelector(":scope > .context-menu")).not.toBeNull();
    host.remove();
  });
});

// FS-23.R2/A1, TS-16.R9 (FOLLOWUP-ACCEPTANCE-2): a pending annotation in the
// tray opens Follow-ups from its excerpt and is copied without being sent or
// consumed; its instruction stays separate from the selection.
describe("pending annotation follow-up", () => {
  it("captures a pending file annotation with its instruction and keeps the draft", async () => {
    const creates: Record<string, unknown>[] = [];
    server.use(
      http.get("/api/follow-ups", () => HttpResponse.json({ collection: { collection_id: "col-1", project: "proj", title: "Proj" }, items: [], open_counts: {}, open_total: 0 })),
      http.post("/api/follow-ups", async ({ request }) => {
        creates.push(await request.json() as Record<string, unknown>);
        return HttpResponse.json({ item_id: "fu-new" }, { status: 201 });
      }),
    );
    useAnnotationStore.setState({
      bySource: { a1: [{ anchor_kind: "file", path: "internal/cache.go", start_line: 3, end_line: 4, excerpt: "evict()", instruction: "measure first" }] },
      overallBySource: {}, editedAt: { a1: Date.now() }, collapsedBySource: {},
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(
      <QueryClientProvider client={client}>
        <TranscriptView agentId="a1" events={events} sourceActive annotationsEnabled
          followUpsList={{ open: false, setOpen: () => {}, count: 0, project: "proj", origin: { agent_id: "a1", name: "Agent" }, onOpenSource: () => {} }} />
      </QueryClientProvider>,
    );
    const excerpt = await screen.findByText("evict()", { selector: "blockquote" });
    fireEvent.contextMenu(excerpt, { clientX: 40, clientY: 50 });
    fireEvent.click(await screen.findByRole("button", { name: "Follow-ups…" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Annotation: measure first")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Create follow-up" }));
    await waitFor(() => expect(creates).toHaveLength(1));
    expect(creates[0]).toMatchObject({
      origin_agent_id: "a1", selection: "evict()", instruction: "measure first",
      sources: [{ kind: "file", label: "File annotation", excerpt: "evict()", agent_id: "a1", path: "internal/cache.go", line_from: 3, line_to: 4 }],
    });
    expect(useAnnotationStore.getState().bySource.a1).toHaveLength(1);
    expect(sends).toBe(0);
  });

  it("opens from the keyboard and keeps a transcript diff anchor", async () => {
    const creates: Record<string, unknown>[] = [];
    server.use(
      http.get("/api/follow-ups", () => HttpResponse.json({ collection: { collection_id: "col-1", project: "proj", title: "Proj" }, items: [], open_counts: {}, open_total: 0 })),
      http.post("/api/follow-ups", async ({ request }) => {
        creates.push(await request.json() as Record<string, unknown>);
        return HttpResponse.json({ item_id: "fu-new" }, { status: 201 });
      }),
    );
    useAnnotationStore.setState({
      bySource: { a1: [{ seq: 7, path: "main.go", side: "new", start_line: 2, end_line: 2, excerpt: "func main() {}", instruction: "" }] },
      overallBySource: { a1: "then summarize" }, editedAt: { a1: Date.now() }, collapsedBySource: {},
    });
    const client = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
    render(
      <QueryClientProvider client={client}>
        <TranscriptView agentId="a1" events={events} sourceActive annotationsEnabled
          followUpsList={{ open: false, setOpen: () => {}, count: 0, project: "proj", origin: { agent_id: "a1", name: "Agent" }, onOpenSource: () => {} }} />
      </QueryClientProvider>,
    );
    const excerpt = await screen.findByText("func main() {}", { selector: "blockquote" });
    excerpt.focus();
    fireEvent.keyDown(excerpt, { key: "F10", shiftKey: true });
    const item = await screen.findByRole("button", { name: "Follow-ups…" });
    await waitFor(() => expect(document.activeElement?.closest("[data-ui]")).toBe(item.closest("[data-ui]")));
    fireEvent.click(item);
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Create follow-up" }));
    await waitFor(() => expect(creates).toHaveLength(1));
    expect(creates[0]).toMatchObject({
      selection: "func main() {}", instruction: "then summarize",
      sources: [{ kind: "passage", label: "Transcript annotation", agent_id: "a1", seq_from: 7, seq_to: 7, path: "main.go", line_from: 2, line_to: 2 }],
    });
    expect(useAnnotationStore.getState().bySource.a1).toHaveLength(1);
  });
});
