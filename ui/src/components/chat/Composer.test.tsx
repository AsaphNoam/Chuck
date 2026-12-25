import React from "react";
import { describe, it, expect, beforeAll, afterAll, beforeEach, afterEach, vi } from "vitest";
import { render, screen, fireEvent, waitFor, cleanup, act } from "@testing-library/react";
import { setupServer } from "msw/node";
import { http, HttpResponse } from "msw";
import { Composer } from "./Composer";
import { getChatDraft, subscribeChatDraft } from "./drafts";
import { useAgentStore } from "../../store/agentStore";
import { useHeldStore } from "../../store/heldStore";
import { readHeldRecovery, withdrawHeldMessage } from "../../lib/heldMessage";
import { clearQueuedNoticesForTests } from "../../lib/queuedNotice";
import type { AgentState, AttachmentDescriptor } from "../../api/types";
import { useTranscriptStore } from "../../store/transcriptStore";
import * as attachments from "./attachments";
import { OUTCOME_TOAST_MS, useUiStore } from "../../store/uiStore";

// Desktop Send/Steer outcomes are 3s toasts, not composer lines (FS-03.R50).
const outcomeToasts = () => useUiStore.getState().toasts
  .filter((toast) => toast.durationMs === OUTCOME_TOAST_MS).map((toast) => toast.title);

// Files returned by the mock file-search, narrowed by the q param so the test can
// assert query filtering (FS-03.R30/A15).
const filesFor = (q: string) => {
  const all = ["src/app.ts", "src/util.ts", "README.md"];
  return q ? all.filter((f) => f.toLowerCase().includes(q.toLowerCase())) : all;
};

let promptBodies: string[] = [];
let attachmentRequests: string[] = [];
let failFileSearch = false;
let resolvePrompt: ((response: Response) => void) | null = null;

const server = setupServer(
  http.get("/api/sessions/:id/file-search", ({ request }) => {
    if (failFileSearch) return new HttpResponse(null, { status: 409 });
    const q = new URL(request.url).searchParams.get("q") ?? "";
    return HttpResponse.json({ agent_id: "a_1", files: filesFor(q) });
  }),
  http.get("/api/sessions/:id/available-commands", () =>
    HttpResponse.json({
      agent_id: "a_1",
      commands: [
        { name: "review", description: "Review code", input_hint: "branch" },
        { name: "$plan", description: "Plan work" },
      ],
    }),
  ),
  http.post("/api/sessions/:id/prompt", async ({ request }) => {
    if (request.headers.get("content-type")?.includes("multipart/form-data")) {
      attachmentRequests.push(request.headers.get("content-type") ?? "");
    } else promptBodies.push(await request.text());
    return HttpResponse.json({}, { status: 202 });
  }),
);

beforeAll(() => server.listen({ onUnhandledRequest: "bypass" }));
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  clearQueuedNoticesForTests();
  useUiStore.setState({ toasts: [] });
  localStorage.clear();
  attachments.clearAttachmentDraftCacheForTests();
  useHeldStore.setState({ byAgent: {}, afterSeqByAgent: {}, attachmentsByAgent: {}, recoveryByAgent: {}, recoveryUnreadByAgent: {}, heldIdByAgent: {}, requestIdByAgent: {}, holdRevisionByAgent: {}, queuedByAgent: {} });
  useTranscriptStore.setState({ byAgent: {}, rawByAgent: {}, pending: {}, appliedSeq: {} });
  server.resetHandlers();
  promptBodies = [];
  attachmentRequests = [];
  failFileSearch = false;
  resolvePrompt = null;
  vi.restoreAllMocks();
});
afterAll(() => server.close());

// type sets the textarea value and caret (jsdom moves the caret to the end on a
// value set, but we pass it explicitly so detectTrigger reads the real cursor).
function type(el: HTMLTextAreaElement, value: string) {
  fireEvent.change(el, { target: { value, selectionStart: value.length, selectionEnd: value.length } });
}

describe("Composer autocomplete", () => {
  // FS-03.A64/A65: legacy unknown input reaches wake; a real refusal keeps the draft.
  it.each([undefined, true, false])("honors image advertisement %s without inventing a refusal", async (image_input) => {
    render(<Composer agentId="a_1" busy={false} attachmentCapabilities={{ image_input, files: true, max_files: 10, max_file_bytes: 10485760, max_total_bytes: 26214400, max_pixels: 40000000 }} />);
    fireEvent.change(screen.getByLabelText("Choose files to attach"), { target: { files: [new File(["image"], "wake.png", { type: "image/png" })] } });
    const send = screen.getByRole("button", { name: "Send" });
    if (image_input === false) {
      expect(send).toBeDisabled();
      expect(screen.getByText(/This runtime does not accept image input/)).toBeInTheDocument();
      expect(screen.getByText("wake.png")).toBeInTheDocument();
      fireEvent.click(send);
      expect(attachmentRequests).toHaveLength(0);
    } else {
      expect(send).toBeEnabled();
      fireEvent.click(send);
      await waitFor(() => expect(attachmentRequests).toHaveLength(1));
    }
  });

  it("sends selected files and text together in declared order, including attachment-only sends", async () => {
    render(<Composer agentId="a_1" busy={false} />);
    const picker = screen.getByLabelText("Choose files to attach");
    fireEvent.change(picker, { target: { files: [new File(["first"], "one.png", { type: "image/png" }), new File(["second"], "two.txt", { type: "text/plain" })] } });
    type(screen.getByRole("textbox") as HTMLTextAreaElement, "look at these");
    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    await waitFor(() => expect(attachmentRequests).toHaveLength(1));
    expect(attachmentRequests[0]).toContain("multipart/form-data; boundary=");
  });

  it("allows an image-only attachment message", async () => {
    render(<Composer agentId="a_1" busy={false} />);
    fireEvent.change(screen.getByLabelText("Choose files to attach"), { target: { files: [new File(["image"], "image.png", { type: "image/png" })] } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(attachmentRequests).toHaveLength(1));
    expect(attachmentRequests[0]).toContain("multipart/form-data; boundary=");
  });

  it("keeps one live user bubble when an attached send replies before acceptance returns", async () => {
    server.use(http.post("/api/sessions/:id/prompt", () => {
      const store = useTranscriptStore.getState();
      store.appendMessage("a_1", { agent_id: "a_1", seq: 7, type: "user_text", ts: "t7", data: { text: "read this", request_id: "file-1" } });
      store.appendMessage("a_1", { agent_id: "a_1", seq: 8, type: "assistant_text", ts: "t8", data: { delta: "Done." } });
      store.appendMessage("a_1", { agent_id: "a_1", seq: 9, type: "turn_end", ts: "t9", data: { stop_reason: "end_turn" } });
      return HttpResponse.json({ accepted: true, agent_id: "a_1", delivery: "sent", after_seq: 0,
        request_id: "file-1", attachment_delivery: "submitted", attachments: [] }, { status: 202 });
    }));
    render(<Composer agentId="a_1" busy={false} />);
    fireEvent.change(screen.getByLabelText("Choose files to attach"), { target: { files: [new File(["file"], "one.txt", { type: "text/plain" })] } });
    type(screen.getByRole("textbox") as HTMLTextAreaElement, "read this");
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    await waitFor(() => expect(useTranscriptStore.getState().byAgent.a_1?.some((event) => event.kind === "turn_end")).toBe(true));
    await waitFor(() => expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toBe(""));
    expect(useTranscriptStore.getState().byAgent.a_1.filter((event) => event.kind === "user_text"))
      .toEqual([expect.objectContaining({ seq: 7, text: "read this" })]);
  });

  // TS-03.R99 admits the Send at the claim. TS-01.R54 hides the prompt
  // until the writing boundary can publish the canonical event.
  it("clears the admitted draft and waits for canonical visibility", async () => {
    server.use(http.post("/api/sessions/:id/prompt", () =>
      HttpResponse.json({ accepted: true, agent_id: "a_1", delivery: "sent", after_seq: 0,
        request_id: "file-claimed", attachment_delivery: "claimed", attachments: [] }, { status: 202 })));
    render(<Composer agentId="a_1" busy={false} />);
    fireEvent.change(screen.getByLabelText("Choose files to attach"), { target: { files: [new File(["file"], "one.txt", { type: "text/plain" })] } });
    type(screen.getByRole("textbox") as HTMLTextAreaElement, "claimed message");
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    await waitFor(() => expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toBe(""));
    expect(screen.queryByText(/could not be confirmed/)).not.toBeInTheDocument();
    expect((useTranscriptStore.getState().byAgent.a_1 ?? []).filter((event) => event.kind === "user_text")).toEqual([]);
  });

  // FS-03.A64: a definite refusal consumed nothing, so it keeps the draft and
  // error but must not claim an unconfirmed send; an unknown outcome still does.
  it("offers no unconfirmed-send Retry after a definite image refusal", async () => {
    let status = 422;
    let posts = 0;
    server.use(http.post("/api/sessions/:id/prompt", () => {
      posts++;
      return HttpResponse.json({ error: { code: "validation", message: "this runtime does not accept image input" } }, { status });
    }));
    render(<Composer agentId="a_1" busy={false} />);
    fireEvent.change(screen.getByLabelText("Choose files to attach"), { target: { files: [new File(["image"], "image.png", { type: "image/png" })] } });
    type(screen.getByRole("textbox") as HTMLTextAreaElement, "see this");
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Send" }));

    expect(await screen.findByText(/this runtime does not accept image input/)).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
    expect(screen.queryByText("Previous message was not confirmed.")).not.toBeInTheDocument();
    expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toBe("see this");
    expect(screen.getByText("image.png")).toBeInTheDocument();
    cleanup();

    render(<Composer agentId="a_1" busy={false} />);
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeEnabled());
    expect(screen.queryByText("Previous message was not confirmed.")).not.toBeInTheDocument();

    status = 503;
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(await screen.findByRole("button", { name: "Retry previous send" })).toBeInTheDocument();
    expect(posts).toBe(2);
  });

  // FS-03.A19: browser-local drafts follow the selected chat through navigation
  // and remounts, but never cross to another agent.
  it("restores distinct drafts for their matching chat after navigation and remount", async () => {
    const view = render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "first draft");

    view.rerender(<Composer agentId="a_2" busy={false} />);
    await waitFor(() => expect(ta.value).toBe(""));
    type(ta, "second draft");

    view.rerender(<Composer agentId="a_1" busy={false} />);
    await waitFor(() => expect(ta.value).toBe("first draft"));
    view.unmount();

    render(<Composer agentId="a_2" busy={false} />);
    expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toBe("second draft");
  });

  it("clears the stored draft only after an accepted prompt or manual emptying", async () => {
    const view = render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "send this");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(promptBodies).toHaveLength(1));
    view.unmount();

    render(<Composer agentId="a_1" busy={false} />);
    expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toBe("");
    type(screen.getByRole("textbox") as HTMLTextAreaElement, "remove this");
    type(screen.getByRole("textbox") as HTMLTextAreaElement, "");
    cleanup();

    render(<Composer agentId="a_1" busy={false} />);
    expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toBe("");
  });

  it("keeps the live composer usable when browser storage is unavailable", async () => {
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("storage unavailable"); });
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "send without storage");
    fireEvent.keyDown(ta, { key: "Enter" });

    await waitFor(() => expect(promptBodies).toHaveLength(1));
    expect(JSON.parse(promptBodies[0]).text).toBe("send without storage");
  });

  it("opens the file picker on `@` at a word boundary but not inside a word", async () => {
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;

    type(ta, "look at @src");
    expect(await screen.findByText("src/app.ts")).toBeInTheDocument();
    expect(screen.getByText("src/util.ts")).toBeInTheDocument();

    // `@` inside a word (email) must not open the picker.
    type(ta, "mail user@example.com");
    await waitFor(() => expect(screen.queryByRole("listbox")).not.toBeInTheDocument());
  });

  it("filters, navigates with arrows, and accepts a file inserting `@<path> `", async () => {
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;

    type(ta, "@app");
    expect(await screen.findByText("src/app.ts")).toBeInTheDocument();
    expect(screen.queryByText("src/util.ts")).not.toBeInTheDocument();

    type(ta, "@src");
    await screen.findByText("src/util.ts");
    // Highlight starts at 0 (app.ts); ArrowDown moves to util.ts, Enter accepts it.
    fireEvent.keyDown(ta, { key: "ArrowDown" });
    fireEvent.keyDown(ta, { key: "Enter" });

    await waitFor(() => expect(ta.value).toBe("@src/util.ts "));
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  });

  it("dismisses the picker on Escape", async () => {
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "@src");
    await screen.findByText("src/app.ts");
    fireEvent.keyDown(ta, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("listbox")).not.toBeInTheDocument());
  });

  it("submits the unchanged prompt when the picker is closed", async () => {
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "hello there");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(promptBodies.length).toBe(1));
    expect(JSON.parse(promptBodies[0]).text).toBe("hello there");
    expect(ta.value).toBe("");
  });

  it.each(["#", "/", "@"])("opens commands on %s and inserts `/<name> ` including `/$skill`", async (trigger) => {
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;

    type(ta, trigger);
    expect(await screen.findByText("Review")).toBeInTheDocument();
    expect(screen.getByText("Plan")).toBeInTheDocument();

    // Filter to the codex-style skill and accept it.
    type(ta, `${trigger}plan`);
    await screen.findByText("Plan");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(ta.value).toBe("/$plan "));
  });

  it("keeps commands available when @ file search fails", async () => {
    failFileSearch = true;
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "@plan");
    fireEvent.mouseDown(await screen.findByText("Plan"));
    expect(ta.value).toBe("/$plan ");
  });

  it("undoes pointer autocomplete with the original backward selection and redoes the same text", async () => {
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "Use #rev and leave this");
    ta.setSelectionRange(8, 12, "backward");
    fireEvent.click(ta);
    fireEvent.mouseDown(await screen.findByRole("option", { name: /^Review/ }));
    expect(ta.value).toBe("Use /review  and leave this");
    fireEvent.keyDown(ta, { key: "z", metaKey: true });
    expect([ta.value, ta.selectionStart, ta.selectionEnd, ta.selectionDirection])
      .toEqual(["Use #rev and leave this", 8, 12, "backward"]);
    const redo = new InputEvent("beforeinput", { inputType: "historyRedo", bubbles: true, cancelable: true });
    fireEvent(ta, redo);
    expect(redo.defaultPrevented).toBe(true);
    expect([ta.value, ta.selectionStart, ta.selectionEnd, getChatDraft("a_1")])
      .toEqual(["Use /review  and leave this", 12, 12, "Use /review  and leave this"]);
    expect(promptBodies).toHaveLength(0);
  });

  // FS-03.R33: each @ source is selectable as soon as it answers, before the other settles.
  it.each([
    ["file search", "/api/sessions/:id/file-search", "Plan", "/$plan "],
    ["command lookup", "/api/sessions/:id/available-commands", "src/app.ts", "@src/app.ts "],
  ])("offers the answered @ source while %s is still pending", async (_name, path, option, inserted) => {
    let release: () => void = () => {};
    const gate = new Promise<void>((resolve) => { release = resolve; });
    server.use(http.get(path, async () => {
      await gate;
      return HttpResponse.json({ agent_id: "a_1", files: [], commands: [] });
    }));
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, option === "Plan" ? "@plan" : "@app");
    fireEvent.mouseDown(await screen.findByText(option));
    expect(ta.value).toBe(inserted);
    release();
  });

  it("keeps @ file paths with slashes searchable and ignores slashes inside words", async () => {
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "@src/app");
    fireEvent.mouseDown(await screen.findByText("src/app.ts"));
    expect(ta.value).toBe("@src/app.ts ");
    type(ta, "https://example.com/review");
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  });

  it("submits selected file and command text exactly as displayed, keeping the trailing space", async () => {
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;

    // Accept a file: inserts `@src/app.ts ` (with trailing space).
    type(ta, "@app");
    await screen.findByText("src/app.ts");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(ta.value).toBe("@src/app.ts "));

    // Continue and accept a command: inserts `/$plan ` (with trailing space).
    type(ta, "@src/app.ts #plan");
    await screen.findByText("Plan");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(ta.value).toBe("@src/app.ts /$plan "));

    // The picker is closed after accepting, so Enter submits. The request body must
    // retain the inserted trailing space (FS-03.R31/R33, INV §1).
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(promptBodies.length).toBe(1));
    expect(JSON.parse(promptBodies[0]).text).toBe("@src/app.ts /$plan ");
  });

  // FS-03.R35/A18 — the composer of a stopped chat agent is the wake surface: it
  // submits the ordinary prompt request, and a rejected wake shows the server's
  // own error while keeping the draft.
  it("submits the ordinary prompt request for a stopped agent", async () => {
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "wake up");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(promptBodies.length).toBe(1));
    expect(JSON.parse(promptBodies[0]).text).toBe("wake up");
    expect(ta.value).toBe("");
  });

  it("shows the server error and restores the draft when the wake is rejected", async () => {
    server.use(
      http.post("/api/sessions/:id/prompt", () =>
        HttpResponse.json(
          { error: { code: "agent_archived", message: "agent is archived; restore it before resuming" } },
          { status: 409 },
        ),
      ),
    );
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "wake up");
    fireEvent.keyDown(ta, { key: "Enter" });

    expect(await screen.findByText(/agent is archived; restore it before resuming/)).toBeInTheDocument();
    await waitFor(() => expect(ta.value).toBe("wake up"));
    cleanup();

    render(<Composer agentId="a_1" busy={false} />);
    expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toBe("wake up");
  });

  it.each(["agent_archived", "delivery_uncertain"])("restores %s only to the submitted chat after navigation", async (code) => {
    server.use(
      http.post("/api/sessions/:id/prompt", () => new Promise<Response>((resolve) => { resolvePrompt = resolve; })),
      http.get("/api/sessions/:id/prompt", () => HttpResponse.json({ agent_id: "a_1", text: "", after_seq: 0 })),
    );
    const view = render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "first draft");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(resolvePrompt).not.toBeNull());
    expect(ta.value).toBe("");
    const restored = vi.fn();
    const unsubscribe = subscribeChatDraft("a_1", restored);

    view.rerender(<Composer agentId="a_2" busy={false} />);
    await waitFor(() => expect(ta.value).toBe(""));
    type(ta, "second draft");
    resolvePrompt?.(HttpResponse.json({ error: { code, message: code } }, { status: 409 }));

    try {
      await waitFor(() => expect(restored).toHaveBeenCalledWith("first draft"));
      expect(ta.value).toBe("second draft");
    } finally { unsubscribe(); }
    view.unmount();
    render(<Composer agentId="a_1" busy={false} />);
    expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toBe("first draft");
  });

  // INV §1/§5 — a delayed send's completion is scoped to the draft generation it
  // submitted, so a newer same-agent draft typed while the request is in flight
  // is never discarded on success nor overwritten on failure.
  it("keeps a newer same-agent draft typed while a successful send is in flight", async () => {
    server.use(
      http.post("/api/sessions/:id/prompt", () => new Promise<Response>((resolve) => { resolvePrompt = resolve; })),
    );
    const view = render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "message A");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(resolvePrompt).not.toBeNull());
    expect(ta.value).toBe("");

    // The person starts a new draft for the same chat before A's send resolves.
    type(ta, "message B");
    type(ta, "message B revised");
    resolvePrompt?.(HttpResponse.json({}, { status: 202 }));
    await waitFor(() => expect(useTranscriptStore.getState().byAgent.a_1)
      .toEqual([expect.objectContaining({ text: "message A" })]));

    expect(ta.value).toBe("message B revised");
    fireEvent.keyDown(ta, { key: "z", ctrlKey: true });
    expect(ta.value).toBe("message B");
    view.unmount();
    render(<Composer agentId="a_1" busy={false} />);
    const restored = screen.getByRole("textbox") as HTMLTextAreaElement;
    fireEvent.keyDown(restored, { key: "z", ctrlKey: true });
    expect(restored.value).toBe("message B");
  });

  it("keeps a newer same-agent draft typed while a rejected send is in flight", async () => {
    server.use(
      http.post("/api/sessions/:id/prompt", () => new Promise<Response>((resolve) => { resolvePrompt = resolve; })),
    );
    const view = render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "message A");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(ta.value).toBe(""));

    type(ta, "message B");
    resolvePrompt?.(HttpResponse.json({ error: { code: "agent_archived", message: "agent is archived" } }, { status: 409 }));
    await new Promise((resolve) => setTimeout(resolve, 0));

    // A's rejection must not overwrite the newer draft B with the sent text.
    expect(ta.value).toBe("message B");
    view.unmount();
    render(<Composer agentId="a_1" busy={false} />);
    expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toBe("message B");
  });

  it("stays usable when the file source is unavailable", async () => {
    failFileSearch = true;
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;

    type(ta, "@src");
    // Empty/unavailable state renders and never blocks submission.
    expect(await screen.findByText("No matching files or commands")).toBeInTheDocument();

    type(ta, "send this");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(promptBodies.length).toBe(1));
    expect(JSON.parse(promptBodies[0]).text).toBe("send this");
  });
});

// FS-03.A31/A32/A33 — the composer half of the two deliberate actions on a busy
// agent: Send queues and is withdrawable, Steer delivers into the running turn
// and only where the live session advertises it, and a lost agent returns the
// held text without ever overwriting text typed since.
describe("Composer queued follow-up and steering", () => {
  it("holds a message sent to a busy agent instead of echoing it into the transcript", async () => {
    server.use(http.post("/api/sessions/:id/prompt", async ({ request }) => {
      promptBodies.push(await request.text());
      return HttpResponse.json({ accepted: true, agent_id: "a_1", delivery: "held" }, { status: 202 });
    }));
    render(<Composer agentId="a_1" busy />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;

    type(ta, "also check the tests");
    fireEvent.keyDown(ta, { key: "Enter" });

    await waitFor(() => expect(useHeldStore.getState().byAgent.a_1).toBe("also check the tests"));
    expect(ta.value).toBe("");
    // Send stays present on a busy agent; Cancel is still offered beside it.
    expect(screen.getByRole("button", { name: "Send" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Cancel" })).toBeInTheDocument();
    // FS-02.A49 — each carries the icon and a tooltip repeating the name; on the full
    // agent page Send also shows its text (FS-12.R61) while Cancel and Attach files stay icons.
    for (const name of ["Send", "Cancel", "Attach files"]) {
      const button = screen.getByRole("button", { name });
      expect(button).toHaveAttribute("title", name);
      expect(button.querySelector("svg")).not.toBeNull();
      expect(button.textContent).toBe(name === "Send" ? "Send" : "");
    }
  });

  it("keeps the dashboard composer's Send icon-only and without insert buttons", () => {
    render(<Composer agentId="a_dash" busy={false} variant="dashboard" />);
    expect(screen.getByRole("button", { name: "Send" }).textContent).toBe("");
    expect(screen.queryByRole("button", { name: "Reference a file" })).toBeNull();
    expect(screen.getByRole("textbox")).not.toHaveAttribute("placeholder");
  });

  // FS-12.R61 — @ and # type the existing trigger at the caret and open the
  // shared picker; a word right before the caret gets a separating space.
  it("inserts the picker trigger from the toolbar", async () => {
    render(<Composer agentId="a_insert" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "see");
    ta.setSelectionRange(3, 3);
    fireEvent.click(screen.getByRole("button", { name: "Reference a file" }));
    await waitFor(() => expect(ta.value).toBe("see @"));
    await waitFor(() => expect(document.activeElement).toBe(ta));
    expect(ta.selectionStart).toBe(5);
    fireEvent.click(screen.getByRole("button", { name: "Insert a command" }));
    await waitFor(() => expect(ta.value).toBe("see @ #"));
  });

  it("does not echo a message when an idle-looking submit is held by the server", async () => {
    server.use(http.post("/api/sessions/:id/prompt", () =>
      HttpResponse.json({ accepted: true, agent_id: "a_1", delivery: "held", after_seq: 8, held_id: "hold-authoritative" }, { status: 202 })));
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;

    type(ta, "raced with another turn");
    fireEvent.keyDown(ta, { key: "Enter" });

    await waitFor(() => expect(useHeldStore.getState().byAgent.a_1).toBe("raced with another turn"));
    expect(useHeldStore.getState().heldIdByAgent.a_1).toBe("hold-authoritative");
    expect(useTranscriptStore.getState().byAgent.a_1 ?? []).toHaveLength(0);
  });

  describe("queued for a waiting assignment (FS-03.R48/R50)", () => {
    const NOTICE = "Queued — it will be delivered when the agent's assignment continues.";
    const entry = { request_id: "req-q", text: "use opus for the fix", assignment_task_id: "task_1", attachments: [] };
    let snapshot: { queued: unknown[]; queued_more?: boolean };
    const deliver = (request_id: string) => act(() => useTranscriptStore.getState().appendMessage("a_1", {
      kind: "user_text", seq: request_id === "req-q" ? 43 : 42, request_id, text: entry.text,
    }));
    const advance = (ms: number) => act(() => { vi.advanceTimersByTime(ms); });
    // Only the notice clock is controlled; requests settle on real I/O.
    const until = async (done: () => boolean) => {
      for (let i = 0; i < 500 && !done(); i++) await act(async () => { await new Promise((resolve) => setImmediate(resolve)); });
      expect(done()).toBe(true);
    };
    const queueRead = () => useHeldStore.getState().queuedByAgent.a_1;
    const send = async (leave?: (view: ReturnType<typeof render>) => void, { file, accepted = () => !!queueRead() }: { file?: File; accepted?: () => boolean } = {}) => {
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
      server.use(
        http.post("/api/sessions/:id/prompt", () => HttpResponse.json({ accepted: true, agent_id: "a_1", delivery: "queued", attachment_delivery: "queued", after_seq: 0, request_id: "req-q" }, { status: 202 })),
        http.get("/api/sessions/:id/prompt", () => HttpResponse.json({ agent_id: "a_1", text: "", after_seq: 0, ...snapshot })));
      const view = render(<Composer agentId="a_1" busy={false} />);
      const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
      type(ta, entry.text);
      if (file) fireEvent.change(screen.getByLabelText("Choose files to attach"), { target: { files: [file] } });
      fireEvent.keyDown(ta, { key: "Enter" });
      leave?.(view);
      await until(accepted);
      if (!leave) expect(ta.value).toBe("");
      return view;
    };
    beforeEach(() => { snapshot = { queued: [entry] }; });

    it.each(["pending", "delivered", "removed", "truncated"])("waits 300 ms before the notice (%s)", async (state) => {
      if (state === "removed" || state === "truncated") snapshot = { queued: [], queued_more: state === "truncated" };
      await send();
      deliver(state === "delivered" ? "req-q" : "other");
      advance(299);
      expect(outcomeToasts()).toEqual([]);
      advance(1);
      expect(outcomeToasts()).toEqual(state === "removed" || state === "delivered" ? [] : [NOTICE]);
      expect(useHeldStore.getState().byAgent.a_1).toBeUndefined();
      expect(useTranscriptStore.getState().byAgent.a_1).toHaveLength(1);
    });

    it.each([
      ["another chat", false], ["another chat", true], ["unmounted", false],
    ] as const)("keeps the notice with its own chat after leaving it (%s, before acceptance: %s)", async (destination, early) => {
      useAgentStore.setState({ agents: { a_1: { agent_id: "a_1", name: "Sender" } as AgentState } });
      const leave = (view: ReturnType<typeof render>) => destination === "unmounted"
        ? view.unmount() : view.rerender(<Composer agentId="a_2" busy={false} />);
      const view = await send(early ? leave : undefined);
      if (!early) leave(view);
      advance(300);
      expect(outcomeToasts()).toEqual([NOTICE]);
      expect(useUiStore.getState().toasts[0]).toMatchObject({ agentId: "a_1", body: "Sender" });
      useAgentStore.setState({ agents: {} });
    });

    it.each(["delivery", "queue read"])("removes a shown notice on its own %s and never shows it again", async (evidence) => {
      await send();
      advance(300);
      deliver("other");
      snapshot = { queued: [], queued_more: true };
      await act(() => readHeldRecovery("a_1"));
      expect(outcomeToasts()).toEqual([NOTICE]);

      if (evidence === "delivery") deliver("req-q");
      else {
        snapshot = { queued: [] };
        await act(() => readHeldRecovery("a_1"));
      }
      expect(outcomeToasts()).toEqual([]);
      snapshot = { queued: [entry] };
      await act(() => readHeldRecovery("a_1"));
      advance(OUTCOME_TOAST_MS);
      expect(outcomeToasts()).toEqual([]);
    });

    it.each(["still queued", "left the queue"])("starts at acceptance while attachment cleanup is pending (%s)", async (state) => {
      let finishCleanup = () => {};
      const cleanup = vi.spyOn(attachments, "removeAcceptedAttachments").mockImplementation(() => new Promise<void>((resolve) => { finishCleanup = resolve; }));
      await send(undefined, { file: new File(["notes"], "notes.txt", { type: "text/plain" }), accepted: () => cleanup.mock.calls.length > 0 });
      if (state === "left the queue") {
        snapshot = { queued: [] };
        await act(() => readHeldRecovery("a_1"));
      }
      const expected = state === "still queued" ? [NOTICE] : [];
      advance(299);
      expect(outcomeToasts()).toEqual([]);
      advance(1);
      expect(outcomeToasts()).toEqual(expected);

      // The read after cleanup is cut short, so it proves nothing new.
      snapshot = { queued: [], queued_more: true };
      const before = queueRead();
      finishCleanup();
      await until(() => queueRead() !== before);
      advance(300);
      expect(outcomeToasts()).toEqual(expected);
    });

    it("removes an unsettled notice after three seconds", async () => {
      await send();
      advance(300 + OUTCOME_TOAST_MS - 1);
      expect(outcomeToasts()).toEqual([NOTICE]);
      advance(1);
      expect(outcomeToasts()).toEqual([]);
    });
  });

  it("keeps queued assignment input from the prompt read, out of the transcript and the composer, until the read drops it (GOAL-LED-11)", async () => {
    let queued: unknown[] = [];
    server.use(
      http.post("/api/sessions/:id/prompt", () => HttpResponse.json({ accepted: true, agent_id: "a_1", delivery: "queued", after_seq: 0, request_id: "req-q" }, { status: 202 })),
      http.get("/api/sessions/:id/prompt", () => HttpResponse.json({ agent_id: "a_1", text: "", after_seq: 0, queued })));
    render(<Composer agentId="a_1" busy steerable />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    queued = [{ request_id: "req-q", text: "use opus for the fix", assignment_task_id: "task_1", attachments: [] }];
    type(ta, "use opus for the fix");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(useHeldStore.getState().queuedByAgent.a_1).toHaveLength(1));
    // The transcript's end shows it (FS-03.R48); the composer does not.
    await waitFor(() => expect(screen.queryByRole("button", { name: "Steer" })).toBeNull());
    expect(screen.queryByText("Queued for the assignment’s next turn")).toBeNull();
    type(ta, "a new correction");
    expect(screen.getByRole("button", { name: "Steer" })).toBeInTheDocument();
    expect(useTranscriptStore.getState().byAgent.a_1 ?? []).toHaveLength(0);
    queued = [];
    await readHeldRecovery("a_1");
    await waitFor(() => expect(useHeldStore.getState().queuedByAgent.a_1).toHaveLength(0));
  });

  it("sends ordinary text with the stable draft request ID and uses the accepted ID in history", async () => {
    let body: { text?: string; request_id?: string } = {};
    server.use(http.post("/api/sessions/:id/prompt", async ({ request }) => {
      body = await request.json() as typeof body;
      return HttpResponse.json({ accepted: true, agent_id: "a_1", delivery: "sent", after_seq: 0, request_id: "accepted-id" }, { status: 202 });
    }));
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "send once");
    const expectedRequestId = JSON.parse(localStorage.getItem("chuck-chat-draft-index") ?? "{}").a_1.requestId;
    fireEvent.keyDown(ta, { key: "Enter" });

    await waitFor(() => expect(body.text).toBe("send once"));
    expect(body.request_id).toBe(expectedRequestId);
    expect(useTranscriptStore.getState().byAgent.a_1).toEqual([expect.objectContaining({ text: "send once", message_id: "accepted-id" })]);
  });

  it.each([true, false])("renders identical sends once each when delivery precedes acknowledgment: %s", async (deliveryFirst) => {
    let count = 0;
    let deliverLast: (() => void) | undefined;
    server.use(http.post("/api/sessions/:id/prompt", async ({ request }) => {
      const { text, request_id } = await request.json() as { text: string; request_id: string };
      const seq = ++count;
      const deliver = () => useTranscriptStore.getState().appendMessage("a_1", {
        type: "user_text", seq, data: { text, request_id },
      });
      if (seq === 1 || deliveryFirst) deliver();
      else deliverLast = deliver;
      return HttpResponse.json({ accepted: true, agent_id: "a_1", delivery: "sent", after_seq: seq - 1, request_id }, { status: 202 });
    }));
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    const send = screen.getByRole("button", { name: "Send" });
    const events = () => useTranscriptStore.getState().byAgent.a_1;
    const submit = async () => {
      type(ta, "repeat");
      fireEvent.click(send);
      await waitFor(() => expect(getChatDraft("a_1")).toBe(""));
    };

    await submit();
    await waitFor(() => expect(events()).toHaveLength(1));
    await submit();
    await waitFor(() => expect(events()).toHaveLength(2));
    if (!deliveryFirst) {
      expect(events()[1].seq).toBeUndefined();
      deliverLast?.();
    }
    expect(events().map((event) => event.seq)).toEqual([1, 2]);
    expect(new Set(events().map((event) => event.request_id)).size).toBe(2);
  });

  it("keeps ordinary Send recoverable when delivery is uncertain", async () => {
    server.use(
      http.post("/api/sessions/:id/prompt", () => HttpResponse.json({ error: { code: "delivery_uncertain", message: "This message may already have reached the agent." } }, { status: 409 })),
      http.get("/api/sessions/:id/prompt", () => HttpResponse.json({
        agent_id: "a_1", text: "", after_seq: 0,
        recovery: { text: "send uncertain", request_id: "send-1", attachments: [] },
      })),
    );
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "send uncertain");
    fireEvent.keyDown(ta, { key: "Enter" });

    expect(await screen.findByText(/Send delivery is uncertain/)).toBeInTheDocument();
    await waitFor(() => expect(ta.value).toBe("send uncertain"));
    await waitFor(() => expect(useHeldStore.getState().recoveryByAgent.a_1?.text).toBe("send uncertain"));
    expect(screen.queryByRole("button", { name: "Retry previous send" })).not.toBeInTheDocument();
  });

  // The server's sequenced event can win the race with the prompt response; the
  // durable event must remain the single rendered user message.
  it("keeps one user message when its sequenced event arrives before the prompt response", async () => {
    server.use(http.post("/api/sessions/:id/prompt", async ({ request }) => {
      const text = String((await request.json() as { text: string }).text);
      useTranscriptStore.getState().appendMessage("a_1", {
        agent_id: "a_1", seq: 7, type: "user_text", ts: "t7", data: { text },
      });
      return HttpResponse.json({ accepted: true, agent_id: "a_1", delivery: "sent", after_seq: 7 }, { status: 202 });
    }));
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;

    type(ta, "wait before answering");
    fireEvent.keyDown(ta, { key: "Enter" });

    await waitFor(() => {
      const events = useTranscriptStore.getState().byAgent.a_1;
      expect(events).toHaveLength(1);
      expect(events[0]).toMatchObject({ kind: "user_text", seq: 7, text: "wait before answering" });
    });
  });

  it("keeps one live user bubble when the reply ends before the prompt response", async () => {
    server.use(http.post("/api/sessions/:id/prompt", async ({ request }) => {
      const text = String((await request.json() as { text: string }).text);
      const store = useTranscriptStore.getState();
      store.appendMessage("a_1", { agent_id: "a_1", seq: 7, type: "user_text", ts: "t7", data: { text } });
      store.appendMessage("a_1", { agent_id: "a_1", seq: 8, type: "assistant_text", ts: "t8", data: { delta: "Done." } });
      store.appendMessage("a_1", { agent_id: "a_1", seq: 9, type: "turn_end", ts: "t9", data: { stop_reason: "end_turn" } });
      return HttpResponse.json({ accepted: true, agent_id: "a_1", delivery: "sent", after_seq: 0 }, { status: 202 });
    }));
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;

    type(ta, "finish before acknowledgement");
    fireEvent.keyDown(ta, { key: "Enter" });

    await waitFor(() => expect(ta.value).toBe(""));
    expect(useTranscriptStore.getState().byAgent.a_1.filter((event) => event.kind === "user_text"))
      .toEqual([expect.objectContaining({ seq: 7, text: "finish before acknowledgement" })]);
  });

  it("keeps a second identical prompt when it starts after the first turn", async () => {
    let turn = 0;
    server.use(http.post("/api/sessions/:id/prompt", async ({ request }) => {
      const text = String((await request.json() as { text: string }).text);
      const seq = 7 + turn++ * 3;
      const store = useTranscriptStore.getState();
      store.appendMessage("a_1", { agent_id: "a_1", seq, type: "user_text", ts: `t${seq}`, data: { text } });
      store.appendMessage("a_1", { agent_id: "a_1", seq: seq + 1, type: "assistant_text", ts: `t${seq + 1}`, data: { delta: "Done." } });
      store.appendMessage("a_1", { agent_id: "a_1", seq: seq + 2, type: "turn_end", ts: `t${seq + 2}`, data: { stop_reason: "end_turn" } });
      return HttpResponse.json({ accepted: true, agent_id: "a_1", delivery: "sent", after_seq: 0 }, { status: 202 });
    }));
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "repeat");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(useTranscriptStore.getState().byAgent.a_1?.filter((event) => event.kind === "turn_end")).toHaveLength(1));
    await waitFor(() => expect(screen.getByRole("button", { name: "Send" })).toBeDisabled());
    type(ta, "repeat");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(useTranscriptStore.getState().byAgent.a_1?.filter((event) => event.kind === "turn_end")).toHaveLength(2));
    expect(useTranscriptStore.getState().byAgent.a_1.filter((event) => event.kind === "user_text").map((event) => event.seq)).toEqual([7, 10]);
  });

  it("withdraws the held message through the prompt resource", async () => {
    let withdrawn = 0;
    server.use(
      http.post("/api/sessions/:id/prompt", () =>
        HttpResponse.json({ accepted: true, agent_id: "a_1", delivery: "held" }, { status: 202 })),
      http.delete("/api/sessions/:id/prompt", () => {
        withdrawn++;
        return HttpResponse.json({ accepted: true, agent_id: "a_1", delivery: "withdrawn", withdrawn: true, message: { held_id: "hold-1", text: "never mind", attachments: [] } });
      }),
    );
    render(<Composer agentId="a_1" busy />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "never mind");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(useHeldStore.getState().byAgent.a_1).toBe("never mind"));

    fireEvent.click(screen.getByRole("button", { name: "Withdraw queued" }));
    await waitFor(() => expect(useHeldStore.getState().byAgent.a_1).toBeUndefined());
    expect(withdrawn).toBe(1);
    // FS-03.A70 — the withdrawn text comes back for editing.
    await waitFor(() => expect(ta.value).toBe("never mind"));
  });

  it("puts the withdrawn text ahead of a draft typed since", async () => {
    server.use(
      http.post("/api/sessions/:id/prompt", () =>
        HttpResponse.json({ accepted: true, agent_id: "a_1", delivery: "held" }, { status: 202 })),
      http.delete("/api/sessions/:id/prompt", () => HttpResponse.json({ accepted: true, agent_id: "a_1", withdrawn: true, message: { held_id: "hold-1", text: "first thought", attachments: [] } })),
    );
    render(<Composer agentId="a_1" busy />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "first thought");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(useHeldStore.getState().byAgent.a_1).toBe("first thought"));
    type(ta, "second thought");

    fireEvent.click(screen.getByRole("button", { name: "Withdraw queued" }));
    await waitFor(() => expect(ta.value).toBe("first thought\n\nsecond thought"));
  });

  it("turns a withdrawn attachment hold into the recovery offer instead of a draft", async () => {
    const attachment: AttachmentDescriptor = { id: "att_1", name: "shot.png", kind: "image", mime_type: "image/png", size: 4, sha256: "abcd" };
    const recovery = { text: "see image", request_id: "req_1", attachments: [attachment] };
    server.use(
      http.delete("/api/sessions/:id/prompt", () => HttpResponse.json({ accepted: true, agent_id: "a_1", withdrawn: true, message: { held_id: "hold-1", text: "see image", attachments: [attachment] } })),
      http.get("/api/sessions/:id/prompt", () => HttpResponse.json({ agent_id: "a_1", text: "", after_seq: 0, recovery })),
    );
    useHeldStore.getState().hold("a_1", "see image", 0, [attachment]);
    render(<Composer agentId="a_1" busy />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;

    fireEvent.click(screen.getByRole("button", { name: "Withdraw queued" }));
    await waitFor(() => expect(useHeldStore.getState().recoveryByAgent.a_1).toEqual(recovery));
    expect(ta.value).toBe("");
  });

  it("keeps newer typed text when browser storage refuses to save it", async () => {
    server.use(
      http.post("/api/sessions/:id/prompt", () =>
        HttpResponse.json({ accepted: true, agent_id: "a_1", delivery: "held" }, { status: 202 })),
      http.delete("/api/sessions/:id/prompt", () => HttpResponse.json({ accepted: true, agent_id: "a_1", withdrawn: true, message: { held_id: "hold-1", text: "first thought", attachments: [] } })),
    );
    render(<Composer agentId="a_1" busy />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "first thought");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(useHeldStore.getState().byAgent.a_1).toBe("first thought"));
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new DOMException("full", "QuotaExceededError"); });
    type(ta, "unsaved thought");

    fireEvent.click(screen.getByRole("button", { name: "Withdraw queued" }));
    await waitFor(() => expect(ta.value).toBe("first thought\n\nunsaved thought"));
  });

  it("reports a recovery read that fails after the withdrawal succeeded", async () => {
    const attachment: AttachmentDescriptor = { id: "att_1", name: "shot.png", kind: "image", mime_type: "image/png", size: 4, sha256: "abcd" };
    server.use(
      http.delete("/api/sessions/:id/prompt", () => HttpResponse.json({ accepted: true, agent_id: "a_1", withdrawn: true, message: { held_id: "hold-1", text: "see image", attachments: [attachment] } })),
      http.get("/api/sessions/:id/prompt", () => HttpResponse.json({ error: "down" }, { status: 503 })),
    );
    useHeldStore.getState().hold("a_1", "see image", 0, [attachment]);
    render(<Composer agentId="a_1" busy />);

    fireEvent.click(screen.getByRole("button", { name: "Withdraw queued" }));
    await waitFor(() => expect(useHeldStore.getState().recoveryUnreadByAgent.a_1).toBe(1));
    expect(useHeldStore.getState().byAgent.a_1).toBeUndefined();
    expect(screen.queryByText(/Could not withdraw/)).toBeNull();
  });

  it("does not restore stale local content when the server reports no hold", async () => {
    server.use(
      http.delete("/api/sessions/:id/prompt", () => HttpResponse.json({ accepted: true, agent_id: "a_1", withdrawn: false })),
    );
    useHeldStore.getState().hold("a_1", "already delivered");
    render(<Composer agentId="a_1" busy />);
    fireEvent.click(screen.getByRole("button", { name: "Withdraw queued" }));
    await waitFor(() => expect(useHeldStore.getState().byAgent.a_1).toBeUndefined());
    expect(screen.getByRole("textbox")).toHaveValue("");
  });

  it("restores the held text once when withdrawals overlap across both controls", async () => {
    let withdrawn = 0;
    let finish: (() => void) | null = null;
    server.use(http.delete("/api/sessions/:id/prompt", async () => {
      withdrawn++;
      await new Promise<void>((resolve) => { finish = resolve; });
      return HttpResponse.json({ accepted: true, agent_id: "a_1", withdrawn: true, message: { held_id: "hold-1", text: "held text", attachments: [] } });
    }));
    useHeldStore.getState().hold("a_1", "held text");
    render(<Composer agentId="a_1" busy />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;

    fireEvent.click(screen.getByRole("button", { name: "Withdraw queued" }));
    fireEvent.click(screen.getByRole("button", { name: "Withdraw queued" }));
    // The pending tail's Withdraw uses the same helper.
    const second = withdrawHeldMessage("a_1");
    await waitFor(() => expect(finish).not.toBeNull());
    finish!();
    await second;
    await waitFor(() => expect(ta.value).toBe("held text"));
    expect(withdrawn).toBe(1);
  });

  it("leaves the composer unchanged when the withdrawal is refused", async () => {
    server.use(
      http.post("/api/sessions/:id/prompt", () =>
        HttpResponse.json({ accepted: true, agent_id: "a_1", delivery: "held" }, { status: 202 })),
      http.delete("/api/sessions/:id/prompt", () => HttpResponse.json({ error: "gone" }, { status: 409 })),
    );
    render(<Composer agentId="a_1" busy />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "keep queued");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(useHeldStore.getState().byAgent.a_1).toBe("keep queued"));

    fireEvent.click(screen.getByRole("button", { name: "Withdraw queued" }));
    expect(await screen.findByText(/Could not withdraw/)).toBeInTheDocument();
    expect(ta.value).toBe("");
    expect(useHeldStore.getState().byAgent.a_1).toBe("keep queued");
  });

  it("offers Steer only where the live session advertises it", () => {
    const view = render(<Composer agentId="a_1" busy steerable={false} />);
    expect(screen.queryByRole("button", { name: "Steer" })).not.toBeInTheDocument();
    view.unmount();

    render(<Composer agentId="a_1" busy steerable />);
    expect(screen.getByRole("button", { name: "Steer" })).toBeInTheDocument();
  });

  it("reports which of the two things the adapter did with a steered message", async () => {
    let outcome = "steered";
    server.use(http.post("/api/sessions/:id/steer", () =>
      HttpResponse.json({ accepted: true, agent_id: "a_1", outcome }, { status: 202 })));

    const view = render(<Composer agentId="a_1" busy steerable />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "use the other file");
    fireEvent.click(screen.getByRole("button", { name: "Steer" }));
    await waitFor(() => expect(outcomeToasts()).toContain("Delivered into the running turn."));
    expect(ta.value).toBe("");
    view.unmount();

    outcome = "new_turn";
    server.use(http.post("/api/sessions/:id/steer", () =>
      HttpResponse.json({ accepted: true, agent_id: "a_1", outcome, attachment_delivery: "submitted" }, { status: 202 })));
    render(<Composer agentId="a_1" busy steerable />);
    type(screen.getByRole("textbox") as HTMLTextAreaElement, "too late");
    fireEvent.change(screen.getByLabelText("Choose files to attach"), { target: { files: [new File(["notes"], "notes.txt", { type: "text/plain" })] } });
    fireEvent.click(screen.getByRole("button", { name: "Steer" }));
    await waitFor(() => expect(outcomeToasts()).toContain("That turn had already ended — sent as a new turn."));
  });

  it("submits one steer while the first request is still in flight", async () => {
    let steerRequests = 0;
    let finishSteer: (() => void) | undefined;
    server.use(http.post("/api/sessions/:id/steer", async () => {
      steerRequests++;
      await new Promise<void>((resolve) => { finishSteer = resolve; });
      return HttpResponse.json({ accepted: true, agent_id: "a_1", outcome: "steered" }, { status: 202 });
    }));

    render(<Composer agentId="a_1" busy steerable />);
    type(screen.getByRole("textbox") as HTMLTextAreaElement, "use the other file");
    const steerButton = screen.getByRole("button", { name: "Steer" });
    fireEvent.click(steerButton);
    fireEvent.click(steerButton);

    await waitFor(() => expect(steerRequests).toBe(1));
    expect(steerButton).toBeDisabled();
    finishSteer?.();
    await waitFor(() => expect(steerButton).toBeEnabled());
  });

  it("lets the person type while Send is pending and enables Steer when it finishes", async () => {
    server.use(http.post("/api/sessions/:id/prompt", () => new Promise<Response>((resolve) => { resolvePrompt = resolve; })));
    render(<Composer agentId="a_1" busy steerable />);
    const textarea = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(textarea, "hold this");
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => expect(resolvePrompt).not.toBeNull());
    type(textarea, "new direction");
    const steer = screen.getByRole("button", { name: "Steer" });
    expect(steer).toBeDisabled();
    expect(steer).toHaveAttribute("title", "Wait for the current send to finish.");
    resolvePrompt?.(HttpResponse.json({ accepted: true, delivery: "held", held_id: "hold-first", after_seq: 1 }, { status: 202 }));
    await waitFor(() => expect(steer).toBeEnabled());
    expect(textarea.value).toBe("new direction");
  });

  it("keeps a newer draft when a delayed Steer succeeds", async () => {
    let finishSteer: (() => void) | undefined;
    server.use(http.post("/api/sessions/:id/steer", async () => {
      await new Promise<void>((resolve) => { finishSteer = resolve; });
      return HttpResponse.json({ accepted: true, agent_id: "a_1", outcome: "steered" }, { status: 202 });
    }));

    render(<Composer agentId="a_1" busy steerable />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "first direction");
    fireEvent.click(screen.getByRole("button", { name: "Steer" }));
    await waitFor(() => expect(finishSteer).toBeDefined());

    type(ta, "newer direction");
    finishSteer?.();

    await waitFor(() => expect(outcomeToasts()).toContain("Delivered into the running turn."));
    expect(ta.value).toBe("newer direction");
    expect(getChatDraft("a_1")).toBe("newer direction");
  });

  it("does not let a delayed Steer response change the composer after navigation", async () => {
    let finishSteer: (() => void) | undefined;
    server.use(http.post("/api/sessions/:id/steer", async () => {
      await new Promise<void>((resolve) => { finishSteer = resolve; });
      return HttpResponse.json({ accepted: true, agent_id: "a_1", outcome: "steered" }, { status: 202 });
    }));

    const view = render(<Composer agentId="a_1" busy steerable />);
    const oldTextarea = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(oldTextarea, "old agent direction");
    fireEvent.click(screen.getByRole("button", { name: "Steer" }));
    await waitFor(() => expect(finishSteer).toBeDefined());

    view.rerender(<Composer agentId="a_2" busy steerable />);
    const currentTextarea = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(currentTextarea, "current agent draft");
    finishSteer?.();

    await waitFor(() => expect(currentTextarea.value).toBe("current agent draft"));
    expect(outcomeToasts()).not.toContain("Delivered into the running turn.");
    expect(getChatDraft("a_2")).toBe("current agent draft");
  });

  it("keeps uncertain text for recovery without retrying Steer", async () => {
    let requestBody: { text?: string; request_id?: string } = {};
    server.use(
      http.post("/api/sessions/:id/steer", async ({ request }) => {
        requestBody = await request.json() as typeof requestBody;
        return HttpResponse.json({ error: { code: "delivery_uncertain", message: "This message may already have reached the agent." } }, { status: 409 });
      }),
      http.get("/api/sessions/:id/prompt", () => HttpResponse.json({
        agent_id: "a_1", text: "", after_seq: 0,
        recovery: { text: "uncertain direction", request_id: "steer-1", attachments: [] },
      })),
    );
    useHeldStore.getState().hold("a_1", "promoted mirror");

    render(<Composer agentId="a_1" busy steerable />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "uncertain direction");
    const expectedRequestId = JSON.parse(localStorage.getItem("chuck-chat-draft-index") ?? "{}").a_1.requestId;
    fireEvent.click(screen.getByRole("button", { name: "Steer" }));

    expect(await screen.findByText(/Steer delivery is uncertain/)).toBeInTheDocument();
    expect(ta.value).toBe("uncertain direction");
    expect(requestBody).toEqual({ text: "uncertain direction", request_id: expectedRequestId });
    await waitFor(() => expect(useHeldStore.getState().byAgent.a_1).toBeUndefined());
    await waitFor(() => expect(useHeldStore.getState().recoveryByAgent.a_1?.text).toBe("uncertain direction"));
    expect(screen.queryByRole("button", { name: "Retry previous send" })).not.toBeInTheDocument();
  });

  it("steers the held message when the composer is empty, and keeps typed text on a refusal", async () => {
    let steerBodies: string[] = [];
    server.use(
      http.post("/api/sessions/:id/prompt", () =>
        HttpResponse.json({ accepted: true, agent_id: "a_1", delivery: "held", held_id: "hold-first" }, { status: 202 })),
      http.post("/api/sessions/:id/steer", async ({ request }) => {
        const body = await request.text();
        steerBodies.push(body);
        if (JSON.parse(body).text !== "") {
          return HttpResponse.json({
            error: { code: "internal", message: "The agent refused this steered message; nothing was delivered. The model cannot accept that." },
          }, { status: 500 });
        }
        return HttpResponse.json({ accepted: true, agent_id: "a_1", outcome: "steered" }, { status: 202 });
      }),
    );
    render(<Composer agentId="a_1" busy steerable />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;

    type(ta, "queued first");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(useHeldStore.getState().byAgent.a_1).toBe("queued first"));

    // Empty composer + a held message: Steer delivers the held one.
    fireEvent.click(screen.getByRole("button", { name: "Steer" }));
    await waitFor(() => expect(useHeldStore.getState().byAgent.a_1).toBeUndefined());
    expect(JSON.parse(steerBodies[0]).text).toBe("");
    expect(JSON.parse(steerBodies[0]).held_id).toBe("hold-first");
    await waitFor(() => expect(screen.getByRole("button", { name: "Steer" })).toBeEnabled());

    // A refused steer leaves the composer's text exactly where it was.
    type(ta, "not acceptable");
    fireEvent.click(screen.getByRole("button", { name: "Steer" }));
    await waitFor(() => expect(screen.getByText(/Could not steer/)).toBeInTheDocument());
    expect(ta.value).toBe("not acceptable");

    // The server settled that request ID as refused; retrying the unchanged
    // draft must carry a new one so the adapter is asked again (FS-03.R50).
    await waitFor(() => expect(screen.getByRole("button", { name: "Steer" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Steer" }));
    await waitFor(() => expect(steerBodies).toHaveLength(3));
    expect(JSON.parse(steerBodies[2]).text).toBe("not acceptable");
    expect(JSON.parse(steerBodies[2]).request_id).not.toBe(JSON.parse(steerBodies[1]).request_id);
  });

  it("returns a legacy hold to an empty composer when the agent stops and preserves newer typed text", async () => {
    useHeldStore.getState().hold("a_1", "held text");
    const view = render(<Composer agentId="a_1" busy running />);

    view.rerender(<Composer agentId="a_1" busy={false} running={false} />);
    await waitFor(() => expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toBe("held text"));
    expect(useHeldStore.getState().byAgent.a_1).toBeUndefined();
    expect(getChatDraft("a_1")).toBe("held text");
    view.unmount();

    // Same stop, but the person has since typed: their text wins and the held
    // message is discarded rather than overwriting it.
    useHeldStore.getState().hold("a_2", "queue me");
    const second = render(<Composer agentId="a_2" busy running />);
    const ta2 = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta2, "typed since");

    second.rerender(<Composer agentId="a_2" busy={false} running={false} />);
    await waitFor(() => expect(useHeldStore.getState().byAgent.a_2).toBeUndefined());
    expect((screen.getByRole("textbox") as HTMLTextAreaElement).value).toBe("typed since");
    expect(getChatDraft("a_2")).toBe("typed since");
  });

  it("leaves a stopped receipt-bearing hold to the recovery offer", () => {
    useHeldStore.getState().hold("a_1", "held text", 3, [], "hold-1", "request-1");
    const view = render(<Composer agentId="a_1" busy running />);
    view.rerender(<Composer agentId="a_1" busy={false} running={false} />);
    expect(screen.getByRole("textbox")).toHaveValue("");
    expect(useHeldStore.getState().byAgent.a_1).toBeUndefined();
    expect(getChatDraft("a_1")).toBe("");
  });
});

// J11: while the event stream reconnects, Send says why it is unavailable, and
// the outage's send error leaves once the connection returns.
describe("Composer across a reconnect", () => {
  afterEach(() => useUiStore.setState({ connection: "connecting" }));

  it("blocks Send with a reason while reconnecting and clears the outage error after", async () => {
    server.use(http.post("/api/sessions/:id/prompt", () => HttpResponse.error()));
    useUiStore.setState({ connection: "open" });
    render(<Composer agentId="a_1" busy={false} />);
    type(screen.getByRole("textbox") as HTMLTextAreaElement, "hello");
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    const error = await waitFor(() => {
      const line = document.querySelector(".composer-error");
      expect(line).not.toBeNull();
      return line!;
    });

    act(() => useUiStore.setState({ connection: "reconnecting" }));
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();
    expect(screen.getByText(/Reconnecting to Chuck/)).toBeInTheDocument();

    act(() => useUiStore.setState({ connection: "open" }));
    expect(error).not.toBeInTheDocument();
    expect(screen.queryByText(/Reconnecting to Chuck/)).not.toBeInTheDocument();
  });
});

// FS-03.R121–R122/A96, TS-08.R180: the agent composer requests the composer
// projection and shows accepted inline names in blue while saving and sending
// the exact invocation.
describe("Composer inline skill names", () => {
  let purposes: (string | null)[] = [];
  const useCodexSkills = () => {
    purposes = [];
    server.use(http.get("/api/sessions/:id/available-commands", ({ request }) => {
      purposes.push(new URL(request.url).searchParams.get("purpose"));
      return HttpResponse.json({ agent_id: "a_1", inline_names: true, commands: [{ name: "$review", description: "Review code" }] });
    }));
  };
  const pickedNames = () => [...document.querySelectorAll(".composer-pick-name")].map((node) => node.textContent);

  async function pickReview(ta: HTMLTextAreaElement, before = "Please ") {
    type(ta, `${before}#rev`);
    expect((await screen.findByRole("option")).querySelector(".composer-picker-label")).toHaveTextContent(/^Review$/);
    fireEvent.mouseDown(await screen.findByRole("option", { name: /^Review/ }));
  }

  it("shows the blue name, saves the invocation and delivers it with surrounding text", async () => {
    useCodexSkills();
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    await pickReview(ta);
    expect(purposes).toEqual(["composer"]);
    expect(screen.queryByText("/$review")).toBeNull();
    expect([ta.value, ta.selectionStart]).toEqual(["Please review ", 14]);
    expect(pickedNames()).toEqual(["review"]);
    expect(document.querySelector(".composer-pick-layer")).toHaveAttribute("aria-hidden", "true");
    expect(ta).toHaveClass("has-inline-picks");
    expect(getChatDraft("a_1")).toBe("Please /$review ");

    type(ta, "Please review now");
    expect(getChatDraft("a_1")).toBe("Please /$review now");
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(promptBodies).toHaveLength(1));
    expect(JSON.parse(promptBodies[0]).text).toBe("Please /$review now");
  });

  // SKILL-NAMES-1 / TS-08.R180: a reflow without a React commit (window, pane
  // or viewport resizing) must move the layer with the textarea.
  it("keeps the name layer on the textarea's geometry after a resize without an edit", async () => {
    const observed = new Map<Element, () => void>();
    vi.stubGlobal("ResizeObserver", class {
      constructor(private callback: () => void) {}
      observe(target: Element) { observed.set(target, this.callback); }
      disconnect() {}
    });
    try {
      useCodexSkills();
      render(<Composer agentId="a_1" busy={false} />);
      const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
      await pickReview(ta);
      const layer = document.querySelector(".composer-pick-layer") as HTMLElement;
      const box = { width: 600, height: 40, scrollTop: 0 };
      Object.defineProperty(ta, "offsetWidth", { configurable: true, get: () => box.width });
      Object.defineProperty(ta, "offsetHeight", { configurable: true, get: () => box.height });
      Object.defineProperty(ta, "scrollTop", { configurable: true, get: () => box.scrollTop });

      box.width = 300;
      box.height = 80;
      act(() => observed.get(ta)?.());
      expect([layer.style.width, layer.style.height]).toEqual(["300px", "80px"]);

      box.width = 280;
      act(() => { window.dispatchEvent(new Event("resize")); });
      expect(layer.style.width).toBe("280px");

      // The relayout keeps the visible text colour, not the hidden textarea's.
      const sheet = document.createElement("style");
      sheet.textContent = "textarea { color: rgb(1, 2, 3); } textarea.has-inline-picks { color: transparent; }";
      document.head.append(sheet);
      try {
        act(() => { window.dispatchEvent(new Event("resize")); });
        expect(ta).toHaveClass("has-inline-picks");
        expect(layer.style.color).toBe("rgb(1, 2, 3)");
      } finally {
        sheet.remove();
      }
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("turns an edited name into ordinary text", async () => {
    useCodexSkills();
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    await pickReview(ta);
    fireEvent.change(ta, { target: { value: "Please reviw ", selectionStart: 12, selectionEnd: 12 } });
    expect(pickedNames()).toEqual([]);
    expect(ta).not.toHaveClass("has-inline-picks");
    expect(getChatDraft("a_1")).toBe("Please reviw ");
  });

  it("copies a whole pick as its invocation and a partial pick as visible text", async () => {
    useCodexSkills();
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    await pickReview(ta);
    const setData = vi.fn();
    ta.setSelectionRange(0, ta.value.length);
    fireEvent.copy(ta, { clipboardData: { setData } });
    expect(setData).toHaveBeenCalledWith("text/plain", "Please /$review ");
    setData.mockClear();
    ta.setSelectionRange(8, 12);
    fireEvent.copy(ta, { clipboardData: { setData } });
    expect(setData).not.toHaveBeenCalled();
    ta.setSelectionRange(7, 14);
    fireEvent.cut(ta, { clipboardData: { setData } });
    expect(setData).toHaveBeenCalledWith("text/plain", "/$review ");
    expect([ta.value, getChatDraft("a_1")]).toEqual(["Please ", "Please "]);
  });

  it("undoes and redoes an accepted pick with its name", async () => {
    useCodexSkills();
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    await pickReview(ta);
    fireEvent.keyDown(ta, { key: "z", metaKey: true });
    expect([ta.value, getChatDraft("a_1"), pickedNames()]).toEqual(["Please #rev", "Please #rev", []]);
    fireEvent.keyDown(ta, { key: "z", metaKey: true, shiftKey: true });
    expect([ta.value, getChatDraft("a_1"), pickedNames()]).toEqual(["Please review ", "Please /$review ", ["review"]]);
  });

  it("reopens a saved draft with the invocation as ordinary text", async () => {
    useCodexSkills();
    render(<Composer agentId="a_1" busy={false} />);
    await pickReview(screen.getByRole("textbox") as HTMLTextAreaElement);
    cleanup();
    render(<Composer agentId="a_1" busy={false} />);
    expect(screen.getByRole("textbox")).toHaveValue("Please /$review ");
    expect(pickedNames()).toEqual([]);
  });

  it("keeps plain insertion when the projection reports no inline names", async () => {
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, "#rev");
    fireEvent.mouseDown(await screen.findByRole("option", { name: /^Review/ }));
    expect([ta.value, pickedNames()]).toEqual(["/review ", []]);
  });
});

// FS-03.R123 / A97, TS-08.R182: the project's shared files follow checkout
// files on `@`; accepting one shows its name and sends the absolute mention.
describe("Composer shared-file mentions", () => {
  const shared = [
    { path: "/home/u/.chuck/project-resources/p1/notes/plan.md", rel: "notes/plan.md" },
    { path: "/home/u/.chuck/project-resources/p1/Plan-old.md", rel: "Plan-old.md" },
    { path: "/home/u/.chuck/project-resources/p1/notes/review plan.md", rel: "notes/review plan.md" },
  ];
  const useShared = () => server.use(http.get("/api/sessions/:id/file-search", ({ request }) => {
    const q = (new URL(request.url).searchParams.get("q") ?? "").toLowerCase();
    return HttpResponse.json({ agent_id: "a_1", files: filesFor(q), shared_files: shared.filter((f) => f.rel.toLowerCase().includes(q)) });
  }));
  const groups = () => [...document.querySelectorAll(".composer-picker-group")].map((node) => node.textContent);
  const labels = () => [...document.querySelectorAll(".composer-picker-label")].map((node) => node.textContent);

  it("lists Shared files between checkout files and commands", async () => {
    useShared();
    render(<Composer agentId="a_1" busy={false} />);
    type(screen.getByRole("textbox") as HTMLTextAreaElement, "@");
    await waitFor(() => expect(groups()).toEqual(["Files", "Shared files", "Commands"]));
    expect(labels().slice(3, 5)).toEqual(["notes/plan.md", "Plan-old.md"]);
  });

  it.each([
    ["notes/plan.md", "plan.md", `@${shared[0].path}`],
    ["notes/review plan.md", "review plan.md", `@"${shared[2].path}"`],
  ])("shows %s by name in blue and sends its absolute path", async (relative, name, invocation) => {
    useShared();
    render(<Composer agentId="a_1" busy={false} />);
    const ta = screen.getByRole("textbox") as HTMLTextAreaElement;
    type(ta, `Read @${relative.split(" ")[0]}`);
    fireEvent.mouseDown(await screen.findByRole("option", { name: relative }));
    expect(ta.value).toBe(`Read ${name} `);
    expect([...document.querySelectorAll(".composer-pick-name")].map((node) => node.textContent)).toEqual([name]);
    expect(getChatDraft("a_1")).toBe(`Read ${invocation} `);
    const setData = vi.fn();
    ta.setSelectionRange(0, ta.value.length);
    fireEvent.copy(ta, { clipboardData: { setData } });
    expect(setData).toHaveBeenCalledWith("text/plain", `Read ${invocation} `);
    fireEvent.keyDown(ta, { key: "Enter" });
    await waitFor(() => expect(promptBodies).toHaveLength(1));
    expect(JSON.parse(promptBodies[0]).text).toBe(`Read ${invocation} `);
  });

  it("treats a missing shared_files field as empty", async () => {
    render(<Composer agentId="a_1" busy={false} />);
    type(screen.getByRole("textbox") as HTMLTextAreaElement, "@");
    await waitFor(() => expect(groups()).toEqual(["Files", "Commands"]));
  });
});
