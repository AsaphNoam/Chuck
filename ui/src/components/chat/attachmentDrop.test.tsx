import React from "react";
import { describe, it, expect, beforeAll, afterAll, afterEach, vi } from "vitest";
import { render, screen, fireEvent, waitFor, cleanup } from "@testing-library/react";
import { setupServer } from "msw/node";
import { http, HttpResponse } from "msw";
import { Composer } from "./Composer";
import { addFiles, clearAttachmentDraftCacheForTests, readDroppedFiles } from "./attachments";
import { installBrowserDiagnostics, resetBrowserDiagnosticsForTests } from "../../lib/browserDiagnostics";
import { useHeldStore } from "../../store/heldStore";
import { useTranscriptStore } from "../../store/transcriptStore";

// FS-03.R83/R86, TS-03.R92, INV §22: folders become ZIPs; unreadable items
// never become draft tiles, valid siblings and text stay,
// and send failures report a typed, request-correlated browser diagnostic.

let diagnostics: Record<string, string>[] = [];
let promptRequests = 0;
let promptIds: string[] = [];
let promptFiles: string[][] = [];
let failPrompt = false;

const server = setupServer(
  http.post("/api/diagnostics/browser", async ({ request }) => {
    diagnostics.push(await request.json() as Record<string, string>);
    return new HttpResponse(null, { status: 204 });
  }),
  http.post("/api/sessions/:id/prompt", () => {
    promptRequests += 1;
    if (failPrompt) return HttpResponse.error();
    return HttpResponse.json({ accepted: true, agent_id: "a_1", delivery: "sent", after_seq: 0, attachment_delivery: "submitted", attachments: [] }, { status: 202 });
  }),
  http.get("/api/sessions/:id/available-commands", () => HttpResponse.json({ agent_id: "a_1", commands: [] })),
);

// Files with these names fail their byte check, as a folder or a file the
// browser lost access to does. FormData sends a copy under the same name.
const unreadableNames = new Set<string>();
const unreadableSlices = new WeakSet<Blob>();
// Reads of these files wait until the test releases them.
const slowNames = new Set<string>();
const slowSlices = new WeakSet<Blob>();
let releaseSlow: (() => void)[] = [];
function slowFile(name: string) {
  slowNames.add(name);
  return new File(["slow contents"], name, { type: "text/plain" });
}
function release() {
  const pending = releaseSlow;
  releaseSlow = [];
  pending.forEach((resolve) => resolve());
}
function unreadableFile(name: string, size = 1024) {
  unreadableNames.add(name);
  return new File(["x".repeat(size)], name);
}

beforeAll(() => {
  server.listen({ onUnhandledRequest: "bypass" });
  installBrowserDiagnostics();
  // Records what each prompt request carries, as the client sends it.
  const send = globalThis.fetch;
  vi.spyOn(globalThis, "fetch").mockImplementation((input, init) => {
    if (String(input).endsWith("/prompt") && init?.method === "POST") {
      const body = init.body;
      const message = body instanceof FormData ? String(body.get("message")) : String(body);
      promptIds.push((JSON.parse(message) as { request_id: string }).request_id);
      promptFiles.push(body instanceof FormData ? [...body.values()].filter((value): value is File => typeof value !== "string").map((file) => file.name) : []);
    }
    return send(input, init);
  });
  const slice = File.prototype.slice;
  vi.spyOn(File.prototype, "slice").mockImplementation(function (this: File, ...args: Parameters<Blob["slice"]>) {
    const part = slice.apply(this, args);
    if (unreadableNames.has(this.name)) unreadableSlices.add(part);
    if (slowNames.has(this.name)) slowSlices.add(part);
    return part;
  });
  const read = FileReader.prototype.readAsArrayBuffer;
  vi.spyOn(FileReader.prototype, "readAsArrayBuffer").mockImplementation(function (this: FileReader, blob: Blob) {
    // Released reads complete together in one task, as Chrome can finish them.
    if (slowSlices.has(blob)) { releaseSlow.push(() => this.onload?.(new ProgressEvent("load") as ProgressEvent<FileReader>)); return; }
    if (!unreadableSlices.has(blob)) return read.call(this, blob);
    setTimeout(() => this.onerror?.(new ProgressEvent("error") as ProgressEvent<FileReader>), 0);
  });
});
afterEach(() => {
  cleanup();
  server.resetHandlers();
  clearAttachmentDraftCacheForTests();
  resetBrowserDiagnosticsForTests();
  localStorage.clear();
  useHeldStore.setState({ byAgent: {}, queuedByAgent: {} });
  useTranscriptStore.setState({ byAgent: {}, rawByAgent: {}, pending: {}, appliedSeq: {} });
  diagnostics = [];
  unreadableNames.clear();
  slowNames.clear();
  releaseSlow = [];
  promptRequests = 0;
  promptIds = [];
  promptFiles = [];
  failPrompt = false;
});
afterAll(() => { server.close(); vi.restoreAllMocks(); });

type DropItem = { file: File; directory?: boolean };
function transfer(items: DropItem[]) {
  return {
    types: ["Files"],
    files: items.map((item) => item.file),
    items: items.map((item) => ({
      kind: "file",
      getAsFile: () => item.file,
      webkitGetAsEntry: () => ({ name: item.file.name, isDirectory: !!item.directory, isFile: !item.directory, createReader: () => ({ readEntries: (done: (entries: unknown[]) => void) => done([]) }) }),
    })),
  };
}

function typeDraft(value: string) {
  fireEvent.change(screen.getByRole("textbox"), { target: { value, selectionStart: value.length, selectionEnd: value.length } });
}

describe("dropped attachment admission", () => {
  it("refuses an unreadable folder as a whole and retains readable siblings", async () => {
    const ordinary = new File(["ok"], "ok.txt");
    const result = await readDroppedFiles({ items: [
      { kind: "file", webkitGetAsEntry: () => ({ name: "broken", isDirectory: true, createReader: () => ({ readEntries: (_done: unknown, fail: (error: Error) => void) => fail(new Error("Permission denied")) }) }) },
      { kind: "file", webkitGetAsEntry: () => null, getAsFile: () => ordinary },
    ] } as unknown as DataTransfer);
    expect(result.files).toEqual([ordinary]);
    expect(result.errors).toEqual(["broken: Permission denied"]);
  });
  it("prepares a folder archive and keeps the sibling file and typed text", async () => {
    render(<Composer agentId="a_1" busy={false} />);
    typeDraft("Add this skill to this project");
    const folder = new File(["x".repeat(1024)], "define-feature");
    fireEvent.drop(screen.getByRole("textbox").closest("form")!, { dataTransfer: transfer([{ file: folder, directory: true }, { file: new File(["notes"], "notes.txt", { type: "text/plain" }) }]) });

    expect(await screen.findByText("define-feature.zip")).toBeInTheDocument();
    expect(screen.getByText("notes.txt")).toBeInTheDocument();
    expect(screen.queryByText("define-feature")).not.toBeInTheDocument();
    expect(screen.getByRole("textbox")).toHaveValue("Add this skill to this project");
    expect(promptRequests).toBe(0);
    expect(diagnostics).toEqual([]);
    expect(JSON.stringify(diagnostics)).not.toContain("define-feature");
  });

  it("refuses an item whose bytes cannot be read and admits an ordinary file", async () => {
    render(<Composer agentId="a_1" busy={false} />);
    fireEvent.drop(screen.getByRole("textbox").closest("form")!, { dataTransfer: transfer([{ file: unreadableFile("locked.txt") }, { file: new File(["ok"], "ok.txt", { type: "text/plain" }) }]) });

    expect(await screen.findByText("locked.txt could not be read, so it was not attached.")).toBeInTheDocument();
    expect(screen.getByText("ok.txt")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(promptRequests).toBe(1));
    await waitFor(() => expect(diagnostics).toEqual([expect.objectContaining({ reason: "attachment_refused", failure: "unreadable" })]));
  });

  it("classifies folders while the browser still exposes drop entries", async () => {
    const result = readDroppedFiles(transfer([{ file: new File([""], "dir"), directory: true }]) as unknown as DataTransfer);
    const prepared = await result;
    expect(prepared.errors).toEqual([]);
    expect(prepared.files.map(file => file.name)).toEqual(["dir.zip"]);
  });
});

describe("drops still being read", () => {
  it("hold Send until the dropped file is admitted, then send it with the text", async () => {
    render(<Composer agentId="a_1" busy={false} />);
    typeDraft("read this file");
    fireEvent.drop(screen.getByRole("textbox").closest("form")!, { dataTransfer: transfer([{ file: slowFile("slow.txt") }]) });

    expect(await screen.findByText("Reading dropped files…")).toBeInTheDocument();
    const send = screen.getByRole("button", { name: "Send" });
    expect(send).toBeDisabled();
    fireEvent.submit(screen.getByRole("textbox").closest("form")!);
    expect(await screen.findByText("Reading dropped files… wait before sending.")).toBeInTheDocument();
    expect(promptRequests).toBe(0);

    release();
    expect(await screen.findByText("slow.txt")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(promptFiles).toEqual([["slow.txt"]]));
  });

  it("keeps every file from overlapping drops in drop order", async () => {
    render(<Composer agentId="a_1" busy={false} />);
    const form = screen.getByRole("textbox").closest("form")!;
    fireEvent.drop(form, { dataTransfer: transfer([{ file: slowFile("first.txt") }]) });
    fireEvent.drop(form, { dataTransfer: transfer([{ file: slowFile("second.txt") }]) });
    await waitFor(() => expect(releaseSlow).toHaveLength(2));
    release();

    expect(await screen.findByText("first.txt")).toBeInTheDocument();
    expect(screen.getByText("second.txt")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(promptFiles).toEqual([["first.txt", "second.txt"]]));
  });
});

describe("empty files", () => {
  it("are admitted as known-empty bytes rather than reopened at Send", () => {
    const empty = new File([], "empty.txt", { type: "text/plain" });
    const { files } = addFiles([], [empty], "drop");
    expect(files).toHaveLength(1);
    expect(files[0].blob).not.toBe(empty);
    expect(files[0]).toMatchObject({ name: "empty.txt", size: 0, type: "text/plain" });
    expect(files[0].blob.size).toBe(0);
  });
});

describe("send failure diagnostics", () => {
  it("reports a transport failure with its request ID and keeps the unconfirmed retry", async () => {
    failPrompt = true;
    render(<Composer agentId="a_1" busy={false} />);
    fireEvent.change(screen.getByLabelText("Choose files to attach"), { target: { files: [new File(["ok"], "ok.txt", { type: "text/plain" })] } });
    typeDraft("secret draft text");
    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    expect(await screen.findByText(/Could not send — .*Your message is still available to retry\./)).toBeInTheDocument();
    await waitFor(() => expect(diagnostics).toHaveLength(1));
    expect(diagnostics[0]).toMatchObject({ reason: "send_failed", failure: "transport", operation: "prompt" });
    expect(promptIds).toHaveLength(1);
    expect(diagnostics[0].request_id).toBe(promptIds[0]);
    expect(JSON.stringify(diagnostics)).not.toMatch(/secret draft text|ok\.txt/);
    expect(screen.getByRole("textbox")).toHaveValue("secret draft text");
  });

  it("names an attachment that became unreadable before its bytes were sent", async () => {
    failPrompt = true;
    render(<Composer agentId="a_1" busy={false} />);
    fireEvent.change(screen.getByLabelText("Choose files to attach"), { target: { files: [unreadableFile("define-feature", 96)] } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    expect(await screen.findByText(/an attached file could not be read\. Remove it and attach it again/)).toBeInTheDocument();
    await waitFor(() => expect(diagnostics).toHaveLength(1));
    expect(diagnostics[0]).toMatchObject({ reason: "send_failed", failure: "attachment_unreadable", operation: "prompt" });
    expect(diagnostics[0].request_id).toBe(promptIds[0]);
    expect(JSON.stringify(diagnostics)).not.toContain("define-feature");
  });
});
