// FS-03.A63: owned image thumbnails, modal inspection and corrupt-image recovery.
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { LocalImage, MessageAttachments } from "./AttachmentView";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RevealInFinderScope } from "../../lib/revealInFinder";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("owned attachment previews", () => {
  it("opens a sent file's retained bytes in the read-only viewer and restores focus", async () => {
    const fetchMock = vi.fn().mockImplementation(() => Promise.resolve(new Response("Shared file contents", { status: 200 })));
    vi.stubGlobal("fetch", fetchMock);
    render(<QueryClientProvider client={new QueryClient()}><MessageAttachments agentId="agent/one" attachments={[{ id: "att-1", name: "report.txt", mime_type: "text/plain", size: 20, sha256: "hash", kind: "file" }]} /></QueryClientProvider>);
    expect(fetchMock).not.toHaveBeenCalled();
    const opener = screen.getByRole("button", { name: "Open file report.txt" });
    fireEvent.click(opener);
    const dialog = await screen.findByRole("dialog", { name: "report.txt" });
    expect(await within(dialog).findByText("Shared file contents")).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledWith("/api/sessions/agent%2Fone/attachments/att-1", expect.objectContaining({ signal: expect.any(AbortSignal) }));
    expect(within(dialog).queryByRole("textbox")).not.toBeInTheDocument();
    expect(within(dialog).queryByRole("button", { name: "Reload" })).not.toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Close", exact: true })).toHaveTextContent("×");
    fireEvent.keyDown(dialog, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(opener).toHaveFocus();
  });

  it("keeps missing-file errors in the viewer and retries by closing and reopening", async () => {
    const fetchMock = vi.fn().mockResolvedValueOnce(new Response(null, { status: 404, statusText: "Not Found" }))
      .mockImplementation(() => Promise.resolve(new Response("Recovered file", { status: 200 })));
    vi.stubGlobal("fetch", fetchMock);
    render(<QueryClientProvider client={new QueryClient()}><MessageAttachments agentId="a" attachments={[{ id: "f", name: "report.txt", mime_type: "text/plain", size: 14, sha256: "hash", kind: "file" }]} /></QueryClientProvider>);
    fireEvent.click(screen.getByRole("button", { name: "Open file report.txt" }));
    expect(await screen.findByText(/404 Not Found/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Close", exact: true }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "Open file report.txt" }));
    expect(await screen.findByText("Recovered file")).toBeInTheDocument();
  });

  // SHARED-FILE-1: an upload's name is a display label, never a workspace path.
  it("offers no workspace path actions for an uploaded file or the local links inside it", async () => {
    const reveal = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("fetch", vi.fn().mockImplementation(() => Promise.resolve(new Response("[Local](./src/app.ts) and [Web](https://example.com/docs)", { status: 200 }))));
    render(<QueryClientProvider client={new QueryClient()}><RevealInFinderScope reveal={reveal}>
      <MessageAttachments agentId="a" attachments={[{ id: "f", name: "notes.md", mime_type: "text/markdown", size: 50, sha256: "hash", kind: "file" }]} />
    </RevealInFinderScope></QueryClientProvider>);
    fireEvent.click(screen.getByRole("button", { name: "Open file notes.md" }));
    const dialog = await screen.findByRole("dialog", { name: "notes.md" });
    const local = await within(dialog).findByText("Local");
    expect(local.closest(".file-link,button")).toBeNull();
    fireEvent.contextMenu(local);
    fireEvent.contextMenu(within(dialog).getByText("notes.md", { selector: "bdi" }));
    await Promise.resolve();
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
    fireEvent.contextMenu(within(dialog).getByRole("link", { name: "Web" }));
    const menu = await within(dialog).findByRole("menu");
    expect(within(menu).getAllByRole("button").map((item) => item.textContent)).toEqual(["Open in new tab", "Copy link"]);
    expect(reveal).not.toHaveBeenCalled();
    // MODAL-TOAST-1: a link action's failure shows inside the reader, not behind it.
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText: vi.fn().mockRejectedValue(new Error("Write blocked")) } });
    fireEvent.click(within(menu).getByRole("button", { name: "Copy link" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(/Write blocked/);
  });

  it("offers no workspace path actions from an uploaded HTML file's name", async () => {
    const reveal = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("fetch", vi.fn().mockImplementation(() => Promise.resolve(new Response("<p>Hello</p>", { status: 200 }))));
    render(<QueryClientProvider client={new QueryClient()}><RevealInFinderScope reveal={reveal}>
      <MessageAttachments agentId="a" attachments={[{ id: "f", name: "page.html", mime_type: "text/html", size: 12, sha256: "hash", kind: "file" }]} />
    </RevealInFinderScope></QueryClientProvider>);
    fireEvent.click(screen.getByRole("button", { name: "Open file page.html" }));
    const dialog = await screen.findByRole("dialog", { name: "page.html" });
    await within(dialog).findByTitle("HTML preview: page.html");
    fireEvent.contextMenu(within(dialog).getByText("page.html", { selector: "bdi" }));
    expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  });

  // SHARED-FILE-2: keys pressed inside the sandboxed preview reach Chuck only through its bridge.
  it("dismisses an uploaded HTML preview on Escape pressed inside the frame and restores focus", async () => {
    vi.stubGlobal("fetch", vi.fn().mockImplementation(() => Promise.resolve(new Response("<p>Hello</p>", { status: 200 }))));
    render(<QueryClientProvider client={new QueryClient()}><MessageAttachments agentId="a" attachments={[{ id: "f", name: "page.html", mime_type: "text/html", size: 12, sha256: "hash", kind: "file" }]} /></QueryClientProvider>);
    const opener = screen.getByRole("button", { name: "Open file page.html" });
    fireEvent.click(opener);
    const dialog = await screen.findByRole("dialog", { name: "page.html" });
    const frame = await within(dialog).findByTitle("HTML preview: page.html") as HTMLIFrameElement;
    expect(frame).toHaveAttribute("sandbox", "allow-scripts");
    const srcDoc = frame.getAttribute("srcdoc") ?? "";
    expect(srcDoc.indexOf("Content-Security-Policy")).toBeLessThan(srcDoc.indexOf("chuck-html-escape"));
    // Another window's message is not the preview's Escape.
    window.dispatchEvent(new MessageEvent("message", { data: { type: "chuck-html-escape" }, source: window }));
    await Promise.resolve();
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    window.dispatchEvent(new MessageEvent("message", { data: { type: "chuck-html-escape" }, source: frame.contentWindow }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(opener).toHaveFocus();
  });

  // SHARED-FILE-3: the × uses the shared icon button, which is 44px on touch.
  it("renders the uploaded reader's Close as the shared icon button, also after a read error", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(null, { status: 404, statusText: "Not Found" })));
    render(<QueryClientProvider client={new QueryClient()}><MessageAttachments agentId="a" attachments={[{ id: "f", name: "report.md", mime_type: "text/markdown", size: 14, sha256: "hash", kind: "file" }]} /></QueryClientProvider>);
    const opener = screen.getByRole("button", { name: "Open file report.md" });
    fireEvent.click(opener);
    expect(await screen.findByText(/404 Not Found/)).toBeInTheDocument();
    const close = screen.getByRole("button", { name: "Close", exact: true });
    expect(close).toHaveClass("ad-button-icon");
    expect(close).not.toHaveClass("ad-button-secondary");
    fireEvent.click(close);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(opener).toHaveFocus();
  });

  it("loads an owned image into an inline thumbnail and reuses its object URL in the dialog", async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(new Blob(["png"], { type: "image/png" }), { status: 200, headers: { "Content-Type": "image/png" } }));
    vi.stubGlobal("fetch", fetchMock);
    vi.stubGlobal("URL", { ...URL, createObjectURL: vi.fn(() => "blob:owned-preview"), revokeObjectURL: vi.fn() });
    render(<MessageAttachments agentId="agent/one" attachments={[{ id: "att-1", name: "photo.png", mime_type: "image/png", size: 3, sha256: "hash", kind: "image" }]} />);

    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1));
    const preview = await screen.findByRole("img", { name: "photo.png" });
    expect(preview).toHaveAttribute("src", "blob:owned-preview");
    const opener = screen.getByRole("button", { name: "Open image photo.png" });
    fireEvent.click(opener);
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
    expect(within(screen.getByRole("dialog")).getByRole("img", { name: "photo.png" })).toHaveAttribute("src", "blob:owned-preview");
    expect(fetchMock).toHaveBeenCalledWith("/api/sessions/agent%2Fone/attachments/att-1", expect.objectContaining({ signal: expect.any(AbortSignal) }));
    fireEvent.keyDown(screen.getByRole("dialog"), { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    await waitFor(() => expect(opener).toHaveFocus());
  });

  it("keeps a failed owned image labeled with the server error and retry action", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(null, { status: 404, statusText: "Not Found" })));
    render(<MessageAttachments agentId="agent-1" attachments={[{ id: "att-1", name: "missing.png", mime_type: "image/png", size: 3, sha256: "hash", kind: "image" }]} />);
    expect(await screen.findByText(/Image unavailable: 404 Not Found/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Retry image" })).toBeInTheDocument();
  });
});

// TS-05.R26: Escape releases the local-image request and object URL like Close.
describe("local image dialog teardown", () => {
  const openLocalImage = async () => {
    render(<LocalImage agentId="agent-1" path="shot.png" alt="shot" />);
    fireEvent.click(screen.getByRole("button", { name: /Open local image/ }));
    return screen.findByRole("dialog");
  };

  it("revokes a loaded image's object URL on Escape", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(new Blob(["png"], { type: "image/png" }), { status: 200, headers: { "Content-Type": "image/png" } })));
    const revokeObjectURL = vi.fn();
    vi.stubGlobal("URL", { ...URL, createObjectURL: vi.fn(() => "blob:local-shot"), revokeObjectURL });
    const dialog = await openLocalImage();
    await within(dialog).findByRole("img", { name: "shot" });
    fireEvent.keyDown(dialog, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(revokeObjectURL).toHaveBeenCalledWith("blob:local-shot");
  });

  it("aborts an in-flight read on Escape and never creates its object URL", async () => {
    let resolve!: (response: Response) => void;
    const fetchMock = vi.fn(() => new Promise<Response>((done) => { resolve = done; }));
    vi.stubGlobal("fetch", fetchMock);
    const createObjectURL = vi.fn(() => "blob:late");
    vi.stubGlobal("URL", { ...URL, createObjectURL, revokeObjectURL: vi.fn() });
    const dialog = await openLocalImage();
    fireEvent.keyDown(dialog, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    const signal = (fetchMock.mock.calls[0] as unknown as [string, RequestInit])[1].signal;
    expect(signal?.aborted).toBe(true);
    resolve(new Response(new Blob(["png"], { type: "image/png" }), { status: 200, headers: { "Content-Type": "image/png" } }));
    await new Promise((done) => setTimeout(done, 0));
    expect(createObjectURL).not.toHaveBeenCalled();
  });
});
import React from "react";
