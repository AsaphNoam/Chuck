// FS-03.A63: owned image thumbnails, modal inspection and corrupt-image recovery.
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { LocalImage, MessageAttachments } from "./AttachmentView";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";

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
