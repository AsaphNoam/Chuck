import React from "react";
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { http, HttpResponse } from "msw";
import { setupServer } from "msw/node";
import { AgentScreen } from "./AgentScreen";
import { useConnection } from "./connection";
import { navigate } from "./router";
import type { AgentState } from "../api/types";
import { useAnnotationStore } from "../store/annotationStore";
import { useReasoningStore } from "../store/reasoningStore";
import { useTranscriptStore } from "../store/transcriptStore";
import { fileTabs as savedFileTabs, flushFileTabs, useFileTabsStore } from "../features/fileTabs/store";
import { clearAttachmentDraftCacheForTests } from "../components/chat/attachments";
import { checkRecoveryRefresh } from "../components/chat/recoveryRefresh.testing";

// jsdom has no layout for the diff library; a tap on its line number is what
// the shared DiffBlock listens for (FS-13.R17).
vi.mock("react-diff-viewer-continued", () => ({
  default: ({ onLineNumberClick }: { onLineNumberClick: (lineId: string) => void }) => (
    <button type="button" onClick={() => onLineNumberClick("L-2")}>Old line 2</button>
  ),
}));

const agent: AgentState = {
  agent_id: "a1", name: "", role: "implementer", project: "my-app", backend: "claude", model: "m", fast: false,
  fast_available: false, steering_available: true, interface: "chat", created_at: "", running: true,
  state: "waiting_input", detail: "Permission: Bash", context_pct: 0, updated_at: 0, archived: false,
};

let permissionStatus = 200;
let promptStatus = 200;
let annotationStatus = 202;
let resumeStatus = 200;
let identityStatus = 200;
let identityBodies: unknown[] = [];
const posts: string[] = [];
const events = [
  { agent_id: "a1", seq: 1, type: "user_text", ts: "", data: { text: "Clean the build" } },
  { agent_id: "a1", seq: 2, type: "assistant_text", ts: "", data: { text: "I will remove the dist folder." } },
  { agent_id: "a1", seq: 3, type: "permission_request", ts: "", data: { tool_call_id: "t1", name: "Bash", reason: "", args: { command: "rm -rf dist" } } },
  { agent_id: "a1", seq: 4, type: "diff", ts: "", data: { path: "main.go", old_text: "first\nsecond\nthird", new_text: "replacement" } },
];
const fullWindow = { agent_id: "a1", events, has_more: false, pending_permission: events[2], latest_assistant: "I will remove the dist folder." };
let live: Record<string, unknown> = fullWindow;
let earlierPage: Record<string, unknown> = {};
const reads: string[] = [];

const server = setupServer(
  http.get("/api/roles", () => HttpResponse.json({})),
  http.get("/api/sessions/a2/prompt", () => HttpResponse.json({ text: "" })),
  http.get("/api/sessions/a2/transcript", () => HttpResponse.json({ agent_id: "a2", events: [], has_more: false })),
  http.get("/api/sessions/a1/transcript", ({ request }) => {
    const url = new URL(request.url);
    reads.push(url.search);
    return HttpResponse.json(url.searchParams.has("before_seq") ? earlierPage : live);
  }),
  http.get("/api/sessions/a1/prompt", () => HttpResponse.json({ error: { code: "not_found", message: "none" } }, { status: 404 })),
  http.post("/api/sessions/a1/permission", async ({ request }) => {
    posts.push(`permission ${JSON.stringify(await request.json())}`);
    if (permissionStatus === 409) return HttpResponse.json({ error: { code: "conflict", message: "permission already resolved for that tool_call_id" } }, { status: 409 });
    return HttpResponse.json({ resolved: true });
  }),
  http.post("/api/sessions/a1/prompt", async ({ request }) => {
    posts.push(`prompt ${JSON.stringify(await request.json())}`);
    if (promptStatus === 409) return HttpResponse.json({ error: { code: "conflict", message: "agent is not running" } }, { status: 409 });
    return HttpResponse.json({ accepted: true, delivery: "held" });
  }),
  http.post("/api/sessions/a1/annotations", async ({ request }) => {
    posts.push(`annotations ${JSON.stringify(await request.json())}`);
    if (annotationStatus === 409) return HttpResponse.json({ error: { code: "conflict", message: "the recipient agent is not running" } }, { status: 409 });
    return HttpResponse.json({ accepted: true, seq: 5 }, { status: 202 });
  }),
  http.post("/api/sessions", async ({ request }) => {
    posts.push(`launch ${JSON.stringify(await request.json())}`);
    return HttpResponse.json({ agent: { agent_id: "a3", name: "fresh" } }, { status: 201 });
  }),
  http.post("/api/sessions/a1/steer", () => HttpResponse.json({ accepted: true, outcome: "steered" })),
  http.post("/api/sessions/a1/cancel", () => HttpResponse.json({})),
  http.post("/api/sessions/a1/stop", () => HttpResponse.json({})),
  http.post("/api/sessions/a1/resume", () => resumeStatus === 409
    ? HttpResponse.json({ error: { code: "conflict", message: "Resume refused for review" } }, { status: 409 })
    : HttpResponse.json({ resumed: true })),
  http.post("/api/sessions/a1/archive", () => HttpResponse.json({})),
  http.post("/api/sessions/a1/identity", async ({ request }) => {
    identityBodies.push(await request.json());
    return identityStatus === 409 ? HttpResponse.json({ error: { code: "conflict", message: "group update refused" } }, { status: 409 }) : HttpResponse.json({});
  }),
  http.get("/api/sessions/a1/files", () => HttpResponse.json({ agent_id: "a1", files: [] })),
  http.get("/api/remote/runtime-options", () => HttpResponse.json({ backends: [] })),
  http.get("/api/projects", () => HttpResponse.json({ "my-app": { title: "My app" } })),
);

beforeAll(() => {
  server.listen({ onUnhandledRequest: "error" });
  // jsdom has no native dialog methods; expose the same open/closed state so
  // accessible-role queries observe the reader only after it is shown.
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
  HTMLDialogElement.prototype.close = function () { this.open = false; };
});
beforeEach(() => {
  clearAttachmentDraftCacheForTests();
  localStorage.clear();
  permissionStatus = 200;
  promptStatus = 200;
  annotationStatus = 202;
  resumeStatus = 200;
  identityStatus = 200;
  identityBodies = [];
  posts.length = 0;
  reads.length = 0;
  live = fullWindow;
  useConnection.setState({ link: "connected", agents: { a1: agent }, transcriptRev: {}, revisionEpoch: {} });
  useAnnotationStore.setState({ bySource: {}, overallBySource: {}, editedAt: {}, collapsedBySource: {} });
  useFileTabsStore.setState({ owners: {}, notice: null });
  Object.defineProperty(window, "scrollY", { value: 300, writable: true, configurable: true });
  window.scrollTo = vi.fn();
});
afterEach(() => {
  cleanup();
  useReasoningStore.getState().clearAll();
  server.resetHandlers();
});
afterAll(() => server.close());

const questions = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, index) => ({
  agent_id: "a1", seq: from + index, type: "user_text", ts: "", data: { text: `Q ${from + index}` },
}));

// Serves `history` in windows of `size` events, independent of the requested limit.
function historyWindow(history: { seq: number }[], url: URL, size: number) {
  const before = Number(url.searchParams.get("before_seq"));
  const since = Number(url.searchParams.get("since_seq"));
  const eligible = history.filter((event) => (!before || event.seq < before) && event.seq > since);
  return { agent_id: "a1", events: eligible.slice(-size), has_more: eligible.length > size, pending_permission: null, latest_assistant: "" };
}

function serveHistory(history: { seq: number }[], size: number) {
  server.use(http.get("/api/sessions/a1/transcript", ({ request }) => {
    const url = new URL(request.url);
    reads.push(url.search);
    return HttpResponse.json(historyWindow(history, url, size));
  }));
}

function renderScreen(agentId = "a1", reactStrictMode = false) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <AgentScreen agentId={agentId} />
    </QueryClientProvider>, { reactStrictMode },
  );
  return client;
}

describe("AgentScreen", () => {
  it.each(["Files", "Manage"])("keeps a new reply unopened on %s until Chat is shown", async (tab) => {
    const opened: unknown[] = [];
    server.use(http.post("/api/sessions/a1/opened", async ({ request }) => {
      opened.push(await request.json());
      return new HttpResponse(null, { status: 204 });
    }));
    renderScreen();
    fireEvent.click(await screen.findByRole("tab", { name: tab }));
    act(() => useConnection.setState({ agents: { a1: { ...agent, new_reply_at: 42 } } }));
    await screen.findByRole("tab", { name: tab, selected: true });
    expect(opened).toEqual([]);
    fireEvent.click(screen.getByRole("tab", { name: "Chat" }));
    await waitFor(() => expect(opened).toEqual([{ replied_at: 42 }]));
  });
  it("reconciles recovery pages on phone stream invalidation (ARCH-POST029-3)", async () => {
    const agentId = "a_recovery";
    useConnection.setState({ agents: { [agentId]: { ...agent, agent_id: agentId } } });
    server.use(http.get(`/api/sessions/${agentId}/transcript`, () =>
      HttpResponse.json({ agent_id: agentId, events: [], has_more: false })));
    await checkRecoveryRefresh(server, agentId, () => renderScreen(agentId), async () => {
      act(() => useConnection.setState(state => ({ heldRev: { [agentId]: (state.heldRev[agentId] ?? 0) + 1 } })));
    });
  });

  it("preserves a reasoning-led run through history prepend and removes old details on generation reset", async () => {
    const history = [
      { seq: 1, kind: "assistant_text", text: "Older history" },
      { seq: 2, kind: "user_text", text: "Run two tools" },
      { seq: 3, kind: "tool_call", tool_call_id: "first", name: "Read" },
      { seq: 4, kind: "tool_call", tool_call_id: "second", name: "Edit" },
    ];
    live = { ...fullWindow, events: history.slice(1), pending_permission: null, latest_assistant: "" };
    renderScreen();
    await screen.findByText("Run two tools");
    const { append } = useReasoningStore.getState();
    const thought = (span_id: string, delta: string, anchor: number, generation = "first") =>
      append({ agent_id: "a1", span_id, generation, kind: "reasoning_delta", delta }, anchor);
    act(() => {
      thought("lead", "Leading thought", 2);
      thought("old-a", "Discard first thought", 3);
      thought("old-b", "Discard second thought", 3);
    });
    const toggle = screen.getByRole("button", { name: "Thinking · Ran 2 tools" });
    live = { ...live, events: history, history_revision: 2 };
    act(() => useConnection.setState({ transcriptRev: { a1: 1 } }));
    await screen.findByText("Older history");
    expect(screen.getByRole("button", { name: "Thinking · Ran 2 tools" })).toBe(toggle);
    expect(screen.getByText("Discard first thought")).toBeInTheDocument();
    expect(screen.getByText("Discard second thought")).toBeInTheDocument();

    // Keep the leading tool as the run's render key across this second reset.
    act(() => {
      thought("old-a", "Discard third thought", 3, "second");
      thought("old-b", "Discard fourth thought", 3, "second");
    });
    expect(screen.getByText("Discard third thought")).toBeInTheDocument();
    expect(screen.getByText("Discard fourth thought")).toBeInTheDocument();
    act(() => thought("new", "Fresh generation", 4, "third"));
    expect(screen.getByText("Fresh generation")).toBeInTheDocument();
    expect(screen.queryAllByText(/Discard .* thought/)).toEqual([]);
  });

  // FS-03.A64/A65: the phone composer uses the same three capability states.
  it.each([undefined, true, false])("honors image advertisement %s", async (image_input) => {
    const attachmentRequests: string[] = [];
    server.use(http.post("/api/sessions/a1/prompt", async ({ request }) => {
      attachmentRequests.push(request.headers.get("content-type") ?? "");
      return HttpResponse.json({ accepted: true }, { status: 202 });
    }));
    useConnection.setState({ agents: { a1: { ...agent, state: "idle", attachment_capabilities: { image_input, files: true, max_files: 10, max_file_bytes: 10485760, max_total_bytes: 26214400, max_pixels: 40000000 } } } });
    renderScreen();
    fireEvent.change(screen.getByLabelText("Choose files to attach"), { target: { files: [new File(["image"], "wake.png", { type: "image/png" })] } });
    const send = screen.getByRole("button", { name: "Send", exact: true });
    if (image_input === false) {
      expect(send).toBeDisabled();
      expect(screen.getByText(/This runtime does not accept image input/)).toBeInTheDocument();
      expect(screen.getByText("wake.png")).toBeInTheDocument();
      fireEvent.click(send);
      expect(attachmentRequests).toHaveLength(0);
    } else {
      await waitFor(() => expect(send).toBeEnabled());
      fireEvent.click(send);
      await waitFor(() => expect(attachmentRequests).toHaveLength(1));
      expect(attachmentRequests[0]).toContain("multipart/form-data; boundary=");
      await waitFor(() => expect(send).toBeEnabled());
    }
  });

  it("restores exact drafts after leaving and keeps agents separate", () => {
    useConnection.setState({ agents: { a1: { ...agent, state: "idle" } } });
    renderScreen();
    fireEvent.change(screen.getByRole("textbox", { name: "Message" }), { target: { value: "  draft\nnext line  " } });
    cleanup();
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    useConnection.setState({ agents: { a1: { ...agent, state: "idle" }, a2: { ...agent, agent_id: "a2", state: "idle" } } });
    render(<QueryClientProvider client={client}><AgentScreen agentId="a2" /></QueryClientProvider>);
    expect(screen.getByRole("textbox", { name: "Message" })).toHaveValue("");
    fireEvent.change(screen.getByRole("textbox", { name: "Message" }), { target: { value: "other draft" } });
    cleanup();
    renderScreen();
    expect(screen.getByRole("textbox", { name: "Message" })).toHaveValue("  draft\nnext line  ");
  });

  it("clears accepted text but preserves a newer draft during delivery", async () => {
    useConnection.setState({ agents: { a1: { ...agent, state: "idle" } } });
    renderScreen();
    fireEvent.change(screen.getByRole("textbox", { name: "Message" }), { target: { value: "first" } });
    fireEvent.click(screen.getByRole("button", { name: "Send", exact: true }));
    await waitFor(() => expect(screen.getByRole("textbox", { name: "Message" })).toHaveValue(""));
    cleanup();
    renderScreen();
    expect(screen.getByRole("textbox", { name: "Message" })).toHaveValue("");
    let release!: () => void;
    const blocked = new Promise<void>((resolve) => { release = resolve; });
    server.use(http.post("/api/sessions/a1/prompt", async () => { await blocked; return HttpResponse.json({ accepted: true }); }));
    fireEvent.change(screen.getByRole("textbox", { name: "Message" }), { target: { value: "submitted" } });
    fireEvent.click(screen.getByRole("button", { name: "Send", exact: true }));
    fireEvent.change(screen.getByRole("textbox", { name: "Message" }), { target: { value: "newer" } });
    release();
    await waitFor(() => expect(screen.getByRole("button", { name: "Send", exact: true })).toBeEnabled());
    cleanup();
    renderScreen();
    expect(screen.getByRole("textbox", { name: "Message" })).toHaveValue("newer");
  });

  it.each([
    ["Send", "prompt", "idle"],
    ["Steer", "steer", "busy"],
  ] as const)("clears a reopened %s composer after delayed acceptance", async (action, endpoint, state) => {
    useConnection.setState({ agents: { a1: { ...agent, state } } });
    let release!: () => void;
    let started!: () => void;
    const blocked = new Promise<void>((resolve) => { release = resolve; });
    const requestStarted = new Promise<void>((resolve) => { started = resolve; });
    server.use(
      endpoint === "prompt"
        ? http.post("/api/sessions/a1/prompt", async () => { started(); await blocked; return HttpResponse.json({ accepted: true }); })
        : http.post("/api/sessions/a1/steer", async () => { started(); await blocked; return HttpResponse.json({ accepted: true }); }),
    );
    renderScreen();
    const textbox = screen.getByRole("textbox");
    fireEvent.change(textbox, { target: { value: "submitted before navigation" } });
    await waitFor(() => expect(screen.getByRole("button", { name: action, exact: true })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: action, exact: true }));
    await requestStarted;

    cleanup();
    renderScreen();
    expect(screen.getByRole("textbox")).toHaveValue("submitted before navigation");
    release();
    await waitFor(() => expect(screen.getByRole("textbox")).toHaveValue(""));
  });

  it("discards an initial recovery read that finishes after successful phone Steer", async () => {
    useConnection.setState({ agents: { a1: { ...agent, state: "busy" } } });
    let release!: () => void;
    let started!: () => void;
    const blocked = new Promise<void>((resolve) => { release = resolve; });
    const reading = new Promise<void>((resolve) => { started = resolve; });
    let gets = 0;
    server.use(http.get("/api/sessions/a1/prompt", async () => {
      if (++gets === 1) {
        started(); await blocked;
        return HttpResponse.json({ text: "", recovery: { request_id: "steered", text: "current input", delivery: "unknown" } });
      }
      return HttpResponse.json({ text: "" });
    }));
    renderScreen();
    await reading;
    fireEvent.change(screen.getByRole("textbox", { name: "Message" }), { target: { value: "current input" } });
    fireEvent.click(screen.getByRole("button", { name: "Steer", exact: true }));
    // A successful Steer must start a fresh read even if the first query has no data yet.
    await waitFor(() => expect(gets).toBe(2));
    await act(async () => { release(); await blocked; });
    await waitFor(() => expect(screen.getByRole("textbox", { name: "Message" })).toHaveValue(""));
    expect(screen.queryByRole("button", { name: "Send recovered message" })).not.toBeInTheDocument();
  });

  it("reports when a phone Steer starts a new turn and waits for its sequenced prompt", async () => {
    useConnection.setState({ agents: { a1: { ...agent, state: "busy" } } });
    server.use(http.post("/api/sessions/a1/steer", () => HttpResponse.json({
      accepted: true, agent_id: "a1", request_id: "new-turn-steer", outcome: "new_turn", attachment_delivery: "submitted",
    }, { status: 202 })));
    renderScreen();
    fireEvent.change(screen.getByRole("textbox", { name: "Message" }), { target: { value: "take the new turn" } });
    fireEvent.click(screen.getByRole("button", { name: "Steer", exact: true }));
    expect(await screen.findByText("That turn had already ended — sent as a new turn.")).toBeInTheDocument();
    expect(within(screen.getByRole("list", { name: "Conversation" })).queryByText("take the new turn")).not.toBeInTheDocument();
  });

  it("clears matching phone recovery on Steer success even if the refresh fails", async () => {
    useConnection.setState({ agents: { a1: { ...agent, state: "busy" } } });
    let submitted = false;
    server.use(
      http.get("/api/sessions/a1/prompt", () => submitted
        ? HttpResponse.json({ error: "offline" }, { status: 503 })
        : HttpResponse.json({ text: "", recovery: { request_id: "steered", text: "current input", delivery: "unknown" } })),
      http.post("/api/sessions/a1/steer", () => {
        submitted = true;
        return HttpResponse.json({ accepted: true, request_id: "steered", outcome: "steered" });
      }),
    );
    renderScreen();
    await screen.findByRole("button", { name: "Send recovered message" });
    fireEvent.change(screen.getByRole("textbox", { name: "Message" }), { target: { value: "current input" } });
    fireEvent.click(screen.getByRole("button", { name: "Steer", exact: true }));
    await waitFor(() => expect(screen.getByRole("textbox", { name: "Message" })).toHaveValue(""));
    expect(screen.queryByRole("button", { name: "Send recovered message" })).not.toBeInTheDocument();
  });

  it("retains refused delivery across leaving and reopening", async () => {
    useConnection.setState({ agents: { a1: { ...agent, state: "idle" } } });
    promptStatus = 409;
    renderScreen();
    fireEvent.change(screen.getByRole("textbox", { name: "Message" }), { target: { value: "retry me" } });
    fireEvent.click(screen.getByRole("button", { name: "Send", exact: true }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Send", exact: true })).toBeEnabled());
    cleanup();
    renderScreen();
    expect(screen.getByRole("textbox", { name: "Message" })).toHaveValue("retry me");
  });

  it("keeps Back icon-only, separates Stop from tabs, and updates context usage", () => {
    useConnection.setState({ agents: { a1: { ...agent, context_pct: 0.22, context_used: 44000, context_size: 200000 } } });
    renderScreen();
    const back = screen.getByRole("button", { name: "Back to my-app" });
    expect(back.textContent).toBe("");
    const tabs = screen.getByRole("tablist", { name: "Agent views" });
    expect(within(tabs).getAllByRole("tab")).toHaveLength(3);
    expect(tabs).not.toContainElement(screen.getByRole("button", { name: "Stop", exact: true }));
    expect(screen.getByLabelText("44K / 200K tokens · 22% context used")).toBeInTheDocument();
    act(() => useConnection.setState({ agents: { a1: { ...agent, running: false, context_pct: 0.65, context_used: 130000, context_size: 200000 } } }));
    expect(screen.getByLabelText("130K / 200K tokens · 65% context used")).toBeInTheDocument();
    expect(tabs).not.toContainElement(screen.getByRole("button", { name: "Resume", exact: true }));
  });
  // FS-20.A16: live busy state, connection loss and inactive agents.
  it("shows live work and removes it when busy ends or the connection is lost", async () => {
    renderScreen();
    expect(screen.queryByText("Working…")).not.toBeInTheDocument();
    act(() => useConnection.setState({ agents: { a1: { ...agent, state: "busy" } } }));
    expect(screen.getByText("Working…")).toBeInTheDocument();
    act(() => useConnection.setState({ link: "unreachable" }));
    expect(screen.queryByText("Working…")).not.toBeInTheDocument();
    act(() => useConnection.setState({ link: "connected" }));
    expect(screen.getByText("Working…")).toBeInTheDocument();
    for (const state of ["idle", "waiting_input", "error"] as const) {
      act(() => useConnection.setState({ agents: { a1: { ...agent, state } } }));
      expect(screen.queryByText("Working…")).not.toBeInTheDocument();
    }
    for (const stopped of [{ ...agent, state: "busy" as const, running: false }, { ...agent, state: "busy" as const, interface: "terminal" as const }]) {
      act(() => useConnection.setState({ agents: { a1: stopped } }));
      expect(screen.queryByText("Working…")).not.toBeInTheDocument();
    }
    await screen.findByText("This is a terminal agent. Its terminal is on the Mac; the phone shows its status only.");
  });

  it("shows a permission with its command and latest message and approves it", async () => {
    renderScreen();
    const card = await screen.findByRole("region", { name: "Permission request" });
    expect(card).toHaveTextContent("implementer needs permission");
    expect(card).toHaveTextContent("rm -rf dist");
    expect(card).toHaveTextContent("I will remove the dist folder.");
    fireEvent.click(screen.getByRole("button", { name: "Approve" }));
    await waitFor(() => expect(posts).toContain('permission {"tool_call_id":"t1","decision":"approve"}'));
  });

  it("tells the later answer what already happened", async () => {
    permissionStatus = 409;
    renderScreen();
    fireEvent.click(await screen.findByRole("button", { name: "Deny" }));
    expect(await screen.findByText("Already answered on the Mac or another phone.")).toBeInTheDocument();
  });

  // FS-20.A35/TS-13.R33: the pending question is pinned with the agent and its
  // latest message, answers through the shared card, and a lost race shows
  // the recorded outcome without sending again.
  describe("agent questions", () => {
    const question = {
      question_id: "q_1", message: "Which store?", expires_at: new Date(Date.now() + 300_000).toISOString(),
      fields: [{ key: "store", kind: "single", title: "Store", required: true, secret: false, options: [{ value: "redis", title: "Redis" }, { value: "mem", title: "Memory" }] }],
    };
    const request = { agent_id: "a1", seq: 3, type: "question_request", ts: "", data: question };
    const resolved = { agent_id: "a1", seq: 4, type: "question_resolved", ts: "", data: { question_id: "q_1", outcome: "answered", answers: { store: "mem" } } };
    const pendingWindow = { agent_id: "a1", events: [events[0], events[1], request], has_more: false, pending_permission: null, pending_questions: [question], latest_assistant: "I will remove the dist folder." };
    let questionStatus = 200;
    beforeEach(() => {
      questionStatus = 200;
      useConnection.setState({ agents: { a1: { ...agent, detail: "Question" } } });
      server.use(http.post("/api/sessions/a1/question", async ({ request: req }) => {
        posts.push(`question ${JSON.stringify(await req.json())}`);
        if (questionStatus === 409) {
          live = { ...pendingWindow, events: [...pendingWindow.events, resolved], pending_questions: [] };
          return HttpResponse.json({ error: { code: "conflict", message: "question already resolved" } }, { status: 409 });
        }
        live = { ...pendingWindow, events: [...pendingWindow.events, { ...resolved, data: { ...resolved.data, answers: { store: "redis" } } }], pending_questions: [] };
        return HttpResponse.json({ question_id: "q_1", outcome: "answered" });
      }));
      live = pendingWindow;
    });

    it("pins the question and answers it", async () => {
      renderScreen();
      const card = await screen.findByRole("region", { name: "Agent question" });
      expect(card).toHaveTextContent("implementer has a question");
      expect(card).toHaveTextContent("Which store?");
      expect(card).toHaveTextContent("I will remove the dist folder.");
      // Pinned only once: the list does not draw the pending request again.
      expect(screen.getAllByText("Which store?")).toHaveLength(1);
      fireEvent.click(within(card).getByLabelText("Redis"));
      fireEvent.click(within(card).getByRole("button", { name: "Submit" }));
      await waitFor(() => expect(posts).toContain('question {"question_id":"q_1","action":"answer","answers":{"store":"redis"}}'));
      await waitFor(() => expect(screen.queryByRole("region", { name: "Agent question" })).not.toBeInTheDocument());
      expect(await screen.findByText("Answered")).toBeInTheDocument();
      expect(screen.getByText("Redis")).toBeInTheDocument();
    });

    it("preserves a phone answer and disables it when the async action read fails", async () => {
      const asyncQuestion = { ...question, expires_at: undefined, delivery: "async", answer_mode: "follow_up" };
      live = { ...pendingWindow, events: [...events.slice(0, 2), { ...request, data: asyncQuestion }], pending_questions: [asyncQuestion] };
      act(() => navigate("/agent/a1?question=q_1"));
      const client = renderScreen();
      const card = within(await screen.findByRole("region", { name: "Agent question" }));
      const choice = card.getByLabelText("Redis");
      const answer = card.getByRole("button", { name: "Answer and start follow-up" });
      fireEvent.click(choice);
      expect(answer).toBeEnabled();

      server.use(http.get("/api/sessions/a1/transcript", () => HttpResponse.json({}, { status: 500 })));
      await act(async () => { await client.invalidateQueries({ queryKey: ["transcript", "a1"] }); });

      await waitFor(() => expect(answer).toBeDisabled());
      expect(choice).toBeChecked();
      expect(card.getByRole("button", { name: "Skip" })).toBeDisabled();
      expect(posts.filter((post) => post.startsWith("question"))).toHaveLength(0);
    });

    it("shows one recorded answer when a phone link still targets the resolved card", async () => {
      const asyncQuestion = { ...question, expires_at: undefined, delivery: "async" };
      const resolution = { ...resolved.data, request_id: "answer_linked" };
      live = { ...pendingWindow, pending_questions: [], events: [
        ...events.slice(0, 2), { ...request, data: asyncQuestion },
        { ...resolved, type: "user_text", data: {
          question_id: "q_1", request_id: "answer_linked", text: "Answer to your questions: Memory",
        } },
        { ...resolved, seq: 5, data: resolution },
      ] };
      server.use(http.get("/api/sessions/a1/question", () => HttpResponse.json({ question: asyncQuestion, resolution })));
      act(() => navigate("/agent/a1?question=q_1"));
      renderScreen();
      const card = await screen.findByRole("region", { name: "Selected question" });
      expect(await within(card).findByText("Memory")).toBeInTheDocument();
      expect(screen.getAllByText("Memory")).toHaveLength(1);
      expect(screen.queryByText(/Answer to your questions:/)).not.toBeInTheDocument();
      cleanup();
      navigate("/agent/a1");
    });

    it("shows the desktop's answer after losing the race", async () => {
      questionStatus = 409;
      renderScreen();
      const card = await screen.findByRole("region", { name: "Agent question" });
      fireEvent.click(within(card).getByRole("button", { name: "Skip" }));
      await waitFor(() => expect(screen.queryByRole("region", { name: "Agent question" })).not.toBeInTheDocument());
      expect(await screen.findByText("Memory")).toBeInTheDocument();
      expect(posts.filter((p) => p.startsWith("question"))).toHaveLength(1);
    });

    it("keeps a lost race closed across tabs and retries only the bounded outcome read", async () => {
      questionStatus = 409;
      renderScreen();
      const card = await screen.findByRole("region", { name: "Agent question" });
      const outcomeReads: string[] = [];
      let readSucceeds = false;
      server.use(http.get("/api/sessions/a1/transcript", ({ request }) => {
        outcomeReads.push(new URL(request.url).search);
        return readSucceeds ? HttpResponse.json(live) : HttpResponse.json({}, { status: 500 });
      }));
      fireEvent.click(within(card).getByRole("button", { name: "Skip" }));
      expect(await within(card).findByRole("alert")).toHaveTextContent("Could not load the outcome");
      fireEvent.click(screen.getByRole("tab", { name: "Files" }));
      expect(card).not.toBeInTheDocument();
      fireEvent.click(screen.getByRole("tab", { name: "Chat" }));
      const reopened = within(await screen.findByRole("region", { name: "Agent question" }));
      expect(reopened.queryByRole("button", { name: "Skip" })).not.toBeInTheDocument();
      expect(reopened.queryByRole("button", { name: "Submit" })).not.toBeInTheDocument();
      expect(reopened.getByRole("alert")).toHaveTextContent("Could not load the outcome");
      readSucceeds = true;
      fireEvent.click(reopened.getByRole("button", { name: "Refresh outcome" }));
      expect(await screen.findByText("Memory")).toBeInTheDocument();
      expect(screen.getByText("Answered")).toBeInTheDocument();
      expect(outcomeReads).toHaveLength(2);
      for (const search of outcomeReads) expect(new URLSearchParams(search).get("limit")).toBe("500");
      expect(posts.filter((p) => p.startsWith("question"))).toHaveLength(1);
    });

    // ARCH-POST027-8: the request predates the returned tail; the resolution is in it.
    it("shows the desktop's answer after losing the race when the request is outside the window", async () => {
      questionStatus = 409;
      const tail = { ...pendingWindow, events: [events[1]], has_more: true };
      live = tail;
      server.use(http.post("/api/sessions/a1/question", async ({ request: req }) => {
        posts.push(`question ${JSON.stringify(await req.json())}`);
        live = { ...tail, events: [events[1], resolved], pending_questions: [] };
        return HttpResponse.json({ error: { code: "conflict", message: "question already resolved" } }, { status: 409 });
      }));
      renderScreen();
      const card = await screen.findByRole("region", { name: "Agent question" });
      fireEvent.click(within(card).getByLabelText("Redis"));
      fireEvent.click(within(card).getByRole("button", { name: "Submit" }));
      await waitFor(() => expect(screen.queryByRole("region", { name: "Agent question" })).not.toBeInTheDocument());
      expect(await screen.findByText("Answered")).toBeInTheDocument();
      expect(screen.getByText("Which store?")).toBeInTheDocument();
      expect(screen.getByText("Memory")).toBeInTheDocument();
      expect(posts.filter((p) => p.startsWith("question"))).toHaveLength(1);
    });

    // TS-08.R190: the phone settles a question from its own bounded window. The
    // desktop transcript store is never written, and unsaved input outlives a remount.
    it.each([[200, "Redis"], [409, "Memory"]])("handles a %i reply without the desktop's transcript", async (status, shown) => {
      questionStatus = status;
      const desktop = vi.fn();
      const stop = useTranscriptStore.subscribe(desktop);
      const fullRead = vi.fn(() => HttpResponse.json({ agent_id: "a1", events: [] }));
      server.use(http.get("/api/sessions/a1/transcript", ({ request: req }) => (new URL(req.url).searchParams.has("limit") ? undefined : fullRead())));
      renderScreen();
      fireEvent.click(within(await screen.findByRole("region", { name: "Agent question" })).getByLabelText("Redis"));
      cleanup();
      renderScreen();
      const card = await screen.findByRole("region", { name: "Agent question" });
      expect(within(card).getByLabelText("Redis")).toBeChecked();
      fireEvent.click(within(card).getByRole("button", { name: "Submit" }));
      await waitFor(() => expect(screen.queryByRole("region", { name: "Agent question" })).not.toBeInTheDocument());
      expect(await screen.findByText(shown)).toBeInTheDocument();
      expect(desktop).not.toHaveBeenCalled();
      expect(fullRead).not.toHaveBeenCalled();
      stop();
    });

    it("folds a request the runtime no longer holds as cancelled", async () => {
      live = { ...pendingWindow, pending_questions: [] };
      renderScreen();
      expect(await screen.findByText("Cancelled")).toBeInTheDocument();
      expect(screen.queryByRole("region", { name: "Agent question" })).not.toBeInTheDocument();
    });
  });

  it("holds a follow-up, offers Steer while busy, and keeps text when refused", async () => {
    useConnection.setState({ agents: { a1: { ...agent, state: "busy", detail: "" } } });
    renderScreen();
    const box = await screen.findByLabelText("Message");
    // The phone draft caps near 40% of the viewport and scrolls inside (FS-02.R66, TS-08.R88).
    expect(box).toHaveStyle({ maxHeight: "40vh", overflowY: "auto" });
    fireEvent.change(box, { target: { value: "also run tests" } });
    expect(screen.getByRole("button", { name: "Steer" })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(await screen.findByText(/Held — it will be sent/)).toBeInTheDocument();
    expect(box).toHaveValue("");

    promptStatus = 409;
    fireEvent.change(box, { target: { value: "keep me" } });
    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(await screen.findByText("agent is not running")).toBeInTheDocument();
    expect(box).toHaveValue("keep me");
    fireEvent.click(screen.getByRole("button", { name: "Cancel turn" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Stop" })).toBeEnabled());
    const stopOpener = screen.getByRole("button", { name: "Stop" });
    stopOpener.focus();
    fireEvent.click(stopOpener);
    const confirm = screen.getByRole("dialog", { name: "Stop this agent?" });
    act(() => useConnection.setState({ link: "unreachable" }));
    expect(within(confirm).getByRole("button", { name: "Stop" })).toBeDisabled();
    expect(within(confirm).getByRole("button", { name: "Stop and archive" })).toBeDisabled();
    // The reason sits inside the focus-trapped confirmation (FS-20.R23/R48).
    expect(within(confirm).getByRole("status")).toHaveTextContent("Reconnect to the Mac to stop this agent.");
    expect(confirm).toHaveAccessibleDescription(/Reconnect to the Mac/);
    act(() => useConnection.setState({ link: "connected" }));
    expect(within(confirm).queryByRole("status")).not.toBeInTheDocument();
    expect(within(confirm).getByRole("button", { name: "Stop" })).toBeEnabled();
    expect(within(confirm).getByRole("button", { name: "Stop and archive" })).toBeEnabled();
    fireEvent.click(within(confirm).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Stop this agent?" })).not.toBeInTheDocument());
    expect(document.activeElement).toBe(stopOpener);
    fireEvent.click(stopOpener);
    fireEvent.click(within(screen.getByRole("dialog", { name: "Stop this agent?" })).getByRole("button", { name: "Stop" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Stop this agent?" })).not.toBeInTheDocument());
  });

  it("keeps both folder refusals visible after admitting an overlapping phone drop", async () => {
    useConnection.setState({ agents: { a1: { ...agent, state: "busy", detail: "" } } });
    renderScreen();
    const box = await screen.findByLabelText("Message");
    const form = box.closest("form")!;
    fireEvent.change(box, { target: { value: "keep this" } });
    let failRead!: () => void;
    const invalid = new File([], "bad\x7f");
    const locked = new File([], "locked");
    fireEvent.drop(form, { dataTransfer: {
      files: [locked, invalid],
      items: [
        { kind: "file", webkitGetAsEntry: () => ({
          name: locked.name, isDirectory: true, createReader: () => ({
            readEntries: (_done: unknown, fail: () => void) => { failRead = fail; },
          }),
        }) },
        { kind: "file", webkitGetAsEntry: () => ({ name: invalid.name, isDirectory: true }) },
      ],
    } });
    await waitFor(() => expect(failRead).toBeTypeOf("function"));
    fireEvent.drop(form, { dataTransfer: { files: [new File(["ok"], "notes.txt")] } });
    expect(screen.getByRole("button", { name: "Send", exact: true })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Steer", exact: true })).toBeDisabled();
    failRead();
    expect(await screen.findByText("notes.txt")).toBeInTheDocument();
    expect(screen.getByText("locked: Folder could not be read.")).toBeInTheDocument();
    expect(screen.getByText(/bad : Folder contains an unsupported path\./)).toBeInTheDocument();
    expect(box).toHaveValue("keep this");
    await waitFor(() => expect(screen.getByRole("button", { name: "Steer", exact: true })).toBeEnabled());
  });

  it("posts archive directly from Stop and allows retry after a refusal (FS-20.A34)", async () => {
    const actions: string[] = [];
    window.history.replaceState(null, "", "/agent/a1");
    server.use(
      http.post("/api/sessions/a1/stop", () => {
        actions.push("stop");
        return HttpResponse.json({});
      }),
      http.post("/api/sessions/a1/archive", () => {
        actions.push("archive");
        return actions.length === 1
          ? HttpResponse.json({ error: { code: "conflict", message: "Agent is switching runtimes" } }, { status: 409 })
          : HttpResponse.json({ archived: true });
      }),
    );
    renderScreen();
    fireEvent.click(screen.getByRole("button", { name: "Stop", exact: true }));
    const dialog = screen.getByRole("dialog", { name: "Stop this agent?" });
    // Both outcomes are the dialog's accessible description (FS-12.R26).
    expect(dialog).toHaveAccessibleDescription(/Stop keeps the session available to resume\. Stop and archive removes it from phone lists\. You can restore it on the desktop\./);
    const archive = within(dialog).getByRole("button", { name: "Stop and archive" });
    fireEvent.click(archive);
    // Progress belongs to the chosen operation; the other choice stays labeled and disabled.
    expect(archive).toBeDisabled();
    expect(archive).toHaveTextContent("Working…");
    expect(within(dialog).getByRole("button", { name: "Stop" })).toBeDisabled();
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Agent is switching runtimes");
    expect(window.location.pathname).toBe("/agent/a1");
    expect(archive).toBeEnabled();
    fireEvent.click(archive);
    await waitFor(() => expect(window.location.pathname).toBe("/project/my-app"));
    expect(actions).toEqual(["archive", "archive"]);
  });

  it("keeps the phone where the user went when a Stop and archive reply arrives late (INV §1)", async () => {
    window.history.replaceState(null, "", "/agent/a1");
    let release!: () => void;
    const held = new Promise<void>((resolve) => { release = resolve; });
    server.use(http.post("/api/sessions/a1/archive", async () => {
      await held;
      return HttpResponse.json({ archived: true });
    }));
    renderScreen();
    fireEvent.click(screen.getByRole("button", { name: "Stop", exact: true }));
    fireEvent.click(within(screen.getByRole("dialog", { name: "Stop this agent?" })).getByRole("button", { name: "Stop and archive" }));
    act(() => navigate("/"));
    release();
    await waitFor(() => expect(screen.queryByRole("button", { name: "Stop and archive" })).not.toBeInTheDocument());
    expect(window.location.pathname).toBe("/");
  });

  it("shows queued assignment input from the prompt read, not as a transcript message, until the read drops it (GOAL-LED-11)", async () => {
    let queued = [{ request_id: "q1", text: "use opus for the fix", assignment_task_id: "task_1", attachments: [] }];
    server.use(http.get("/api/sessions/a1/prompt", () => HttpResponse.json({ agent_id: "a1", text: "", after_seq: 0, queued })));
    renderScreen();
    expect(await screen.findByText("Queued for the assignment’s next turn")).toBeInTheDocument();
    const entry = screen.getByText("use opus for the fix");
    expect(entry.closest(".message, .phone-message, [data-ui='transcript']")).toBeNull();
    queued = [];
    act(() => useConnection.setState({ transcriptRev: { a1: 1 } }));
    await waitFor(() => expect(screen.queryByText("use opus for the fix")).not.toBeInTheDocument());
  });

  // FS-03.R118 (QUEUED-TAIL-1): a prompt read that still lists the input does
  // not show it beside its own sent message.
  it("hides queued input whose sent message is already in the transcript", async () => {
    const sent = { agent_id: "a1", seq: 50, type: "user_text", text: "use opus for the fix", request_id: "q1", ts: "2026-05-11T00:00:00Z" };
    live = { ...fullWindow, events: [...events, sent] };
    server.use(http.get("/api/sessions/a1/prompt", () => HttpResponse.json({ agent_id: "a1", text: "", after_seq: 0,
      queued: [{ request_id: "q1", text: "use opus for the fix", assignment_task_id: "task_1", attachments: [] }] })));
    renderScreen();
    expect(await screen.findByText("use opus for the fix")).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText("Queued for the assignment’s next turn")).not.toBeInTheDocument());
    expect(screen.getAllByText("use opus for the fix")).toHaveLength(1);
  });

  // PHONE-ASSIGNMENT-NOTICE-1 (FS-03.R48/R118): the queued acknowledgment
  // belongs to its own request ID and settles with that request's delivery.
  describe("queued acknowledgment", () => {
    const queuedEntry = (id: string) => ({ request_id: id, text: "Status report?", assignment_task_id: "task_1", attachments: [] });
    const sendQueued = async (id: string, beforeResponse?: () => void) => {
      server.use(http.post("/api/sessions/a1/prompt", () => {
        beforeResponse?.();
        return HttpResponse.json({ accepted: true, agent_id: "a1", delivery: "queued", after_seq: 4, request_id: id });
      }));
      renderScreen();
      fireEvent.change(await screen.findByRole("textbox", { name: "Message" }), { target: { value: "Status report?" } });
      fireEvent.click(screen.getByRole("button", { name: "Send", exact: true }));
    };
    const delivered = (id: string) => ({ agent_id: "a1", seq: 50, type: "user_text", text: "Status report?", request_id: id, ts: "2026-12-11T00:00:00Z" });

    it("clears once the prompt read that listed the request drops it", async () => {
      let queued: ReturnType<typeof queuedEntry>[] = [];
      server.use(http.get("/api/sessions/a1/prompt", () => HttpResponse.json({ agent_id: "a1", text: "", after_seq: 0, queued })));
      await sendQueued("q1", () => { queued = [queuedEntry("q1")]; });
      expect(await screen.findByText(/^Queued — it will be delivered/)).toBeInTheDocument();
      expect(await screen.findByText("Queued for the assignment’s next turn")).toBeInTheDocument();
      queued = [];
      act(() => useConnection.setState({ transcriptRev: { a1: 1 } }));
      await waitFor(() => expect(screen.queryByText(/^Queued — it will be delivered/)).not.toBeInTheDocument());
    });

    it("clears when its delivery reached history before the queued response", async () => {
      server.use(http.get("/api/sessions/a1/prompt", () => HttpResponse.json({ agent_id: "a1", text: "", after_seq: 0, queued: [] })));
      await sendQueued("q1", () => { live = { ...fullWindow, events: [...events, delivered("q1")] }; });
      act(() => useConnection.setState({ transcriptRev: { a1: 1 } }));
      expect(await screen.findByText("Status report?")).toBeInTheDocument();
      await waitFor(() => expect(screen.queryByText(/^Queued — it will be delivered/)).not.toBeInTheDocument());
    });

    // ARCH-POST028-12 (TS-09.R69–R71): a release or transfer before the first
    // post-acceptance read never lists the request; that read still settles the
    // notice, while the read that answered from before the acceptance does not.
    const gatedReads = (after: () => ReturnType<typeof queuedEntry>[], more = false) => {
      let accepted = false;
      let open!: () => void;
      const gate = new Promise<void>((resolve) => { open = resolve; });
      server.use(http.get("/api/sessions/a1/prompt", async () => {
        if (accepted) await gate;
        return HttpResponse.json({ agent_id: "a1", text: "", after_seq: 0, queued: accepted ? after() : [], ...(accepted && more ? { queued_more: true } : {}) });
      }));
      return { accept: () => { accepted = true; }, open: () => open() };
    };

    it("clears when released before the first post-acceptance read, never from the earlier read", async () => {
      const reads = gatedReads(() => []);
      await sendQueued("q1", reads.accept);
      // Only the pre-acceptance snapshot, which never listed q1, has answered.
      expect(await screen.findByText(/^Queued — it will be delivered/)).toBeInTheDocument();
      reads.open();
      await waitFor(() => expect(screen.queryByText(/^Queued — it will be delivered/)).not.toBeInTheDocument());
    });

    it("stays when a post-acceptance read is truncated before the request", async () => {
      const reads = gatedReads(() => Array.from({ length: 16 }, (_, i) => queuedEntry(`older-${i}`)), true);
      await sendQueued("q17", reads.accept);
      expect(await screen.findByText(/^Queued — it will be delivered/)).toBeInTheDocument();
      reads.open();
      expect(await screen.findAllByText("Status report?")).not.toHaveLength(0);
      await new Promise((resolve) => setTimeout(resolve, 50));
      expect(screen.getByText(/^Queued — it will be delivered/)).toBeInTheDocument();
    });

    it("stays when the first post-acceptance read still lists the request", async () => {
      const reads = gatedReads(() => [queuedEntry("q1")]);
      await sendQueued("q1", reads.accept);
      expect(await screen.findByText(/^Queued — it will be delivered/)).toBeInTheDocument();
      reads.open();
      expect(await screen.findByText("Queued for the assignment’s next turn")).toBeInTheDocument();
      expect(screen.getByText(/^Queued — it will be delivered/)).toBeInTheDocument();
    });

    it("stays while a different request is delivered and its own is still queued", async () => {
      let queued: ReturnType<typeof queuedEntry>[] = [];
      server.use(http.get("/api/sessions/a1/prompt", () => HttpResponse.json({ agent_id: "a1", text: "", after_seq: 0, queued })));
      await sendQueued("q1", () => { queued = [queuedEntry("q1")]; });
      expect(await screen.findByText("Queued for the assignment’s next turn")).toBeInTheDocument();
      live = { ...fullWindow, events: [...events, delivered("other")] };
      act(() => useConnection.setState({ transcriptRev: { a1: 1 } }));
      await waitFor(() => expect(screen.getAllByText("Status report?").length).toBeGreaterThan(1));
      expect(screen.getByText(/^Queued — it will be delivered/)).toBeInTheDocument();
      expect(screen.getByText("Queued for the assignment’s next turn")).toBeInTheDocument();
    });
  });

  it("withdraw returns the held text to the message box (FS-03.A70)", async () => {
    let held = "rerun the linter";
    let recovery: { request_id: string; text: string; delivery: string } | undefined;
    let acknowledged = false;
    server.use(
      http.get("/api/sessions/a1/prompt", () => HttpResponse.json({ agent_id: "a1", text: held, held_id: "hold-1", after_seq: 0, recovery })),
      http.delete("/api/sessions/a1/prompt", ({ request }) => {
        if (new URL(request.url).searchParams.get("recovery_request_id") === "withdrawn-request") {
          expect(JSON.parse(localStorage.getItem("chuck-chat-drafts")!).drafts.a1.text).toBe("rerun the linter\n\ntyped since");
          recovery = undefined; acknowledged = true;
          return HttpResponse.json({ accepted: true });
        }
        held = "";
        recovery = { request_id: "withdrawn-request", text: "rerun the linter", delivery: "released" };
        return HttpResponse.json({ accepted: true, agent_id: "a1", withdrawn: true, message: { held_id: "hold-1", request_id: "withdrawn-request", text: "rerun the linter", attachments: [] } });
      }),
    );
    useConnection.setState({ agents: { a1: { ...agent, state: "busy", detail: "" } } });
    renderScreen();
    const box = await screen.findByLabelText("Message");
    fireEvent.change(box, { target: { value: "typed since" } });
    fireEvent.click(await screen.findByRole("button", { name: "Withdraw" }));
    await waitFor(() => expect(box).toHaveValue("rerun the linter\n\ntyped since"));
    await waitFor(() => expect(screen.queryByText("Held until the current turn ends")).not.toBeInTheDocument());
    expect(acknowledged).toBe(true);
    expect(screen.queryByRole("button", { name: "Send recovered message" })).not.toBeInTheDocument();
  });

  it("withdraw keeps text typed while browser storage refuses to save it (FS-03.A70)", async () => {
    let held = "rerun the linter";
    let recovery: { request_id: string; text: string; delivery: string } | undefined;
    server.use(
      http.get("/api/sessions/a1/prompt", () => HttpResponse.json({ agent_id: "a1", text: held, held_id: "hold-1", after_seq: 0, recovery })),
      http.delete("/api/sessions/a1/prompt", ({ request }) => {
        expect(new URL(request.url).searchParams.has("recovery_request_id")).toBe(false);
        held = "";
        recovery = { request_id: "withdrawn-request", text: "rerun the linter", delivery: "released" };
        return HttpResponse.json({ accepted: true, agent_id: "a1", withdrawn: true, message: { held_id: "hold-1", request_id: "withdrawn-request", text: "rerun the linter", attachments: [] } });
      }),
    );
    useConnection.setState({ agents: { a1: { ...agent, state: "busy", detail: "" } } });
    renderScreen();
    const box = await screen.findByLabelText("Message");
    const blocked = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new DOMException("full", "QuotaExceededError"); });
    fireEvent.change(box, { target: { value: "unsaved since" } });
    fireEvent.click(await screen.findByRole("button", { name: "Withdraw" }));
    await waitFor(() => expect(box).toHaveValue("rerun the linter\n\nunsaved since"));
    await screen.findByRole("button", { name: "Send recovered message" });
    blocked.mockRestore();
  });

  it("offers Cancel beside Attach only while a turn is active", async () => {
    useConnection.setState({ agents: { a1: { ...agent, state: "idle" } } });
    renderScreen();
    await screen.findByRole("button", { name: "Attach files" });
    expect(screen.queryByRole("button", { name: "Cancel turn" })).toBeNull();
    act(() => useConnection.setState({ agents: { a1: { ...agent, state: "busy" } } }));
    const cancel = await screen.findByRole("button", { name: "Cancel turn" });
    expect(cancel.closest("form")).toBe(screen.getByRole("button", { name: "Attach files" }).closest("form"));
  });

  it("disables every action while the Mac is unreachable", async () => {
    renderScreen();
    await screen.findByRole("region", { name: "Permission request" });
    act(() => useConnection.setState({ link: "unreachable" }));
    for (const name of ["Approve", "Deny", "Stop"]) expect(screen.getByRole("button", { name })).toBeDisabled();
  });

  it("shows a refused Resume on Files", async () => {
    resumeStatus = 409;
    useConnection.setState({ agents: { a1: { ...agent, running: false, state: "idle" } } });
    renderScreen();
    fireEvent.click(await screen.findByRole("tab", { name: "Files" }));
    fireEvent.click(screen.getByRole("button", { name: "Resume" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Resume refused for review");
  });

  it("puts Resume below the stopped chat and restores the composer after retrying", async () => {
    resumeStatus = 409;
    useConnection.setState({ agents: { a1: { ...agent, running: false, state: "idle" } } });
    renderScreen();
    const message = await screen.findByText("Clean the build");
    const resume = screen.getByRole("button", { name: "Resume", exact: true });
    expect(message.compareDocumentPosition(resume) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.queryByRole("textbox", { name: "Message" })).not.toBeInTheDocument();

    fireEvent.click(resume);
    expect(await within(resume.parentElement!).findByRole("alert")).toHaveTextContent("Resume refused for review");
    await waitFor(() => expect(resume).toBeEnabled());

    server.use(http.post("/api/sessions/a1/resume", () => {
      act(() => useConnection.setState({ agents: { a1: { ...agent, state: "idle" } } }));
      return HttpResponse.json({ resumed: true });
    }));
    fireEvent.click(resume);
    expect(await screen.findByRole("textbox", { name: "Message" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Resume", exact: true })).not.toBeInTheDocument();
  });

  it("shows a pending permission and latest reply that fall before the window", async () => {
    live = {
      agent_id: "a1",
      events: [
        { agent_id: "a1", seq: 900, type: "permission_resolved", ts: "", data: { tool_call_id: "t0", decision: "approve" } },
        { agent_id: "a1", seq: 901, type: "tool_call", ts: "", data: { tool_call_id: "c1", name: "Read" } },
      ],
      has_more: true,
      pending_permission: events[2],
      latest_assistant: "Reply from before the window",
    };
    renderScreen();
    const card = await screen.findByRole("region", { name: "Permission request" });
    expect(card).toHaveTextContent("rm -rf dist");
    expect(card).toHaveTextContent("Reply from before the window");
    expect(reads[0]).toContain("limit=500");
  });

  it("presents a peer Stop request with both agents and Approve once", async () => {
    const request = {
      agent_id: "a1", seq: 5, type: "permission_request", ts: "",
      data: {
        tool_call_id: "chuck_peer_stop_9", name: "Stop Nova", reason: "it is looping", origin: "chuck_peer_stop",
        args: { agent_id: "a_tgt", reason: "it is looping" },
        peer_stop: { requester: { agent_id: "a1", name: "Atlas", project: "my-app" }, target: { agent_id: "a_tgt", name: "Nova", project: "beta" } },
      },
    };
    live = { agent_id: "a1", events: [request], has_more: false, pending_permission: request, latest_assistant: "" };
    server.use(http.get("/api/projects", () => HttpResponse.json({ "my-app": { title: "My app" }, beta: { title: "Beta app" } })));
    renderScreen();
    const card = await screen.findByRole("region", { name: "Permission request" });
    expect(card).toHaveTextContent("Stop Nova");
    await waitFor(() => expect(card).toHaveTextContent("Atlas · My app"));
    expect(card).toHaveTextContent("Nova · Beta app");
    expect(card).not.toHaveTextContent(/a_tgt|\bbeta\b/);
    expect(card).toHaveTextContent("history is kept");
    expect(card).not.toHaveTextContent("\"agent_id\"");
    fireEvent.click(within(card).getByRole("button", { name: "Approve once" }));
    await waitFor(() => expect(posts).toContain(`permission ${JSON.stringify({ tool_call_id: "chuck_peer_stop_9", decision: "approve" })}`));
  });

  // FS-06.R41/FS-02.R69: a target sharing its name with another agent in its project keeps its
  // id; a removed project reads neutrally rather than as its id.
  it("disambiguates a same-name peer Stop target and names a removed project neutrally", async () => {
    const request = {
      agent_id: "a1", seq: 5, type: "permission_request", ts: "",
      data: {
        tool_call_id: "chuck_peer_stop_9", name: "Stop Nova", reason: "it is looping", origin: "chuck_peer_stop",
        peer_stop: { requester: { agent_id: "a1", name: "Atlas", project: "gone" }, target: { agent_id: "a_tgt", name: "Nova", project: "my-app" } },
      },
    };
    useConnection.setState({ agents: { a1: agent, a_twin: { ...agent, agent_id: "a_twin", name: "Nova", project: "my-app" } } });
    live = { agent_id: "a1", events: [request], has_more: false, pending_permission: request, latest_assistant: "" };
    renderScreen();
    const card = await screen.findByRole("region", { name: "Permission request" });
    await waitFor(() => expect(card).toHaveTextContent("Nova (a_tgt) · My app"));
    expect(card).toHaveTextContent("Atlas · Unavailable project");
    expect(card).not.toHaveTextContent(/\bgone\b/);
  });

  // FS-03.A84: the phone shows the same one-line summaries with no output body.
  it("folds tool results into their collapsed tool line", async () => {
    live = {
      agent_id: "a1",
      events: [
        { agent_id: "a1", seq: 10, type: "tool_call", ts: "", data: { tool_call_id: "c1", name: "Edit", title: "Edit /repo/main.go", args: { path: "main.go" } } },
        { agent_id: "a1", seq: 11, type: "tool_result", ts: "", data: { tool_call_id: "c1", content: { diff: "raw-result-json" } } },
        { agent_id: "a1", seq: 12, type: "tool_call", ts: "", data: { tool_call_id: "c2", name: "Bash", args: { command: "go test ./..." } } },
        { agent_id: "a1", seq: 13, type: "tool_result", ts: "", data: { tool_call_id: "c2", status: "failed", content: "second-result" } },
        { agent_id: "a1", seq: 14, type: "assistant_text", ts: "", data: { text: "Done." } },
      ],
      has_more: false,
      pending_permission: null,
      latest_assistant: "Done.",
    };
    renderScreen();
    const toggle = await screen.findByRole("button", { name: "Ran 2 tools" });
    expect(screen.getByRole("list", { name: "Conversation" })).not.toHaveTextContent("raw-result-json");
    expect(screen.queryByText(/second-result/)).toBeNull();
    fireEvent.click(toggle);
    await waitFor(() => expect(document.querySelectorAll("[data-ui='tool-call']")).toHaveLength(2));
    expect([...document.querySelectorAll("[data-ui='tool-call']")].map((line) => line.textContent)).toEqual(["Edit main.go", "Ran go · failed: second-result"]);
    expect(screen.getByRole("list", { name: "Conversation" })).not.toHaveTextContent("raw-result-json");
  });

  // TS-08.R147: a visible row splits a completed turn's activity, but the call still reads its result.
  it("folds a result separated from its call by a visible row", async () => {
    live = {
      agent_id: "a1",
      events: [
        { agent_id: "a1", seq: 9, type: "user_text", ts: "", data: { text: "Ask" } },
        { agent_id: "a1", seq: 10, type: "tool_call", ts: "", data: { tool_call_id: "c1", name: "Bash", args: { command: "npm test" } } },
        { agent_id: "a1", seq: 11, type: "notice", ts: "", data: { text: "Context compacted" } },
        { agent_id: "a1", seq: 12, type: "tool_result", ts: "", data: { tool_call_id: "c1", status: "failed", content: "3 tests failed" } },
        { agent_id: "a1", seq: 13, type: "assistant_text", ts: "", data: { text: "Done." } },
        { agent_id: "a1", seq: 14, type: "turn_end", ts: "", data: { stop_reason: "end_turn" } },
      ],
      has_more: false,
      pending_permission: null,
      latest_assistant: "Done.",
    };
    renderScreen();
    fireEvent.click(await screen.findByRole("button", { name: /Show activity/ }));
    screen.getAllByRole("button", { name: "Ran 1 tool" }).forEach((run) => fireEvent.click(run));
    expect([...document.querySelectorAll("[data-ui='tool-call']")].map((line) => line.textContent)).toEqual(["Ran npm · failed: 3 tests failed"]);
  });

  it("keeps an approved tool's result inside its collapsed tool line (FS-03.A11)", async () => {
    live = {
      agent_id: "a1",
      events: [
        { agent_id: "a1", seq: 39, type: "tool_call", ts: "", data: { tool_call_id: "c1", name: "edit", title: "edit", args: {} } },
        { agent_id: "a1", seq: 40, type: "tool_call_update", ts: "", data: { tool_call_id: "c1", name: "edit", title: "Edit HANDOFF.md", args: { file_path: "HANDOFF.md" } } },
        { agent_id: "a1", seq: 41, type: "permission_request", ts: "", data: { tool_call_id: "c1", name: "Edit HANDOFF.md" } },
        { agent_id: "a1", seq: 42, type: "permission_resolved", ts: "", data: { tool_call_id: "c1", decision: "approve" } },
        { agent_id: "a1", seq: 43, type: "tool_result", ts: "", data: { tool_call_id: "c1", content: "approved-result" } },
      ],
      has_more: false,
      pending_permission: null,
      latest_assistant: "",
    };
    renderScreen();
    const toggle = await screen.findByRole("button", { name: "Ran 1 tool" });
    expect(screen.getByRole("list", { name: "Conversation" })).not.toHaveTextContent("approved-result");
    expect(screen.queryByText(/Edit HANDOFF\.md/)).toBeNull();
    fireEvent.click(toggle);
    expect(await screen.findByText(/Edit HANDOFF\.md · approve/)).toBeInTheDocument();
    // TS-04.R98: the call line shows the streamed title, not "edit"; the result
    // folds into it without a body (FS-03.R108).
    const line = document.querySelector("[data-ui='tool-call']");
    expect(line?.textContent).toBe("Edit HANDOFF.md");
    expect(line).toHaveAttribute("data-state", "completed");
    expect(screen.queryByText(/approved-result/)).toBeNull();
  });

  // FS-13.R38, TS-08.R175: a desktop capture of a resolved permission status
  // jumps to the status the phone draws, which the phone itself does not offer
  // for capture.
  it("jumps from a desktop-created excerpt to a resolved permission status", async () => {
    live = {
      agent_id: "a1",
      events: [
        { agent_id: "a1", seq: 39, type: "tool_call", ts: "", data: { tool_call_id: "c1", name: "Edit HANDOFF.md", args: {} } },
        { agent_id: "a1", seq: 41, type: "permission_request", ts: "", data: { tool_call_id: "c1", name: "Edit HANDOFF.md" } },
        { agent_id: "a1", seq: 42, type: "permission_resolved", ts: "", data: { tool_call_id: "c1", decision: "approve" } },
        { agent_id: "a1", seq: 43, type: "tool_result", ts: "", data: { tool_call_id: "c1", content: "approved-result" } },
        { agent_id: "a1", seq: 44, type: "annotation", ts: "", data: { target: { kind: "self" }, annotations: [{ seq: 41, excerpt: "approve", instruction: "why?" }] } },
      ],
      has_more: false,
      pending_permission: null,
      latest_assistant: "",
    };
    renderScreen();
    const conversation = await screen.findByRole("list", { name: "Conversation" });
    await waitFor(() => expect(conversation.querySelector(".annotation-card")).not.toBeNull());
    const card = conversation.querySelector<HTMLElement>(".annotation-card")!;
    fireEvent.click(within(card).getByRole("button", { name: "Jump to source: approve" }));
    await waitFor(() => expect(document.activeElement?.textContent).toBe("Edit HANDOFF.md · approve"));
  });

  it("replays notices as compact rows in their original order (FS-03.A49)", async () => {
    live = {
      agent_id: "a1",
      events: [
        { agent_id: "a1", seq: 20, type: "assistant_text", ts: "", data: { text: "Before." } },
        { agent_id: "a1", seq: 21, type: "notice", ts: "", data: { severity: "warning", title: "Usage limit", description: "90% used." } },
        { agent_id: "a1", seq: 22, type: "notice", ts: "", data: { severity: "mystery", title: "Hook failed" } },
        { agent_id: "a1", seq: 23, type: "assistant_text", ts: "", data: { text: "After." } },
      ],
      has_more: false,
      pending_permission: null,
      latest_assistant: "After.",
    };
    renderScreen();
    const notes = await screen.findAllByRole("note");
    expect(notes.map((note) => note.textContent)).toEqual(["warningUsage limit90% used.", "infoHook failed"]);
    const conversation = screen.getByRole("list", { name: "Conversation" }).textContent ?? "";
    expect(conversation.indexOf("Before.")).toBeLessThan(conversation.indexOf("Usage limit"));
    expect(conversation.indexOf("Hook failed")).toBeLessThan(conversation.indexOf("After."));
  });

  it("shows a steer-backgrounded command as continuing in the background (FS-03.A48)", async () => {
    live = {
      agent_id: "a1",
      events: [
        { agent_id: "a1", seq: 30, type: "tool_call", ts: "", data: { tool_call_id: "tc_bg", name: "Bash", args: { command: "npm run build" } } },
        { agent_id: "a1", seq: 31, type: "background_task_state", ts: "", data: { task_id: "task_1", tool_call_id: "tc_bg", name: "npm run build", state: "running" } },
      ],
      has_more: false,
      pending_permission: null,
      latest_assistant: "",
    };
    renderScreen();
    fireEvent.click(await screen.findByRole("button", { name: "Ran 1 tool" }));
    expect(document.querySelector("[data-ui='tool-call']")).toHaveTextContent("Ran npm · Continues in background");
  });

  it("reads the next older window ahead and shows it on View more, keeping the viewport anchored", async () => {
    live = {
      agent_id: "a1",
      events: [{ agent_id: "a1", seq: 151, type: "user_text", ts: "", data: { text: "Newest question" } }],
      has_more: true,
      pending_permission: null,
      latest_assistant: "",
    };
    earlierPage = {
      agent_id: "a1",
      events: [{ agent_id: "a1", seq: 150, type: "user_text", ts: "", data: { text: "Older question" } }],
      has_more: false,
      pending_permission: null,
      latest_assistant: "",
    };
    renderScreen();
    await screen.findByText("Newest question");
    expect(screen.queryByRole("region", { name: "Permission request" })).toBeNull();
    // The older window is read ahead but stays unshown until asked for.
    await waitFor(() => expect(reads).toContain("?limit=1500&before_seq=151"));
    expect(screen.queryByText("Older question")).toBeNull();
    live = { ...live, has_more: false };
    window.scrollY = 100;
    fireEvent.scroll(window);
    expect(screen.queryByText("Older question")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "View more" }));
    // Banked: shown in the same interaction, with no loading state.
    expect(screen.getByText("Older question")).toBeInTheDocument();
    expect(screen.queryByText("Loading earlier messages…")).toBeNull();
    expect(reads.filter((read) => read.includes("before_seq"))).toHaveLength(1);
    await waitFor(() => expect(reads).toContain("?limit=500&since_seq=150"));
    // An exhausted history removes the control.
    expect(screen.queryByRole("button", { name: "View more" })).toBeNull();
    expect(window.scrollTo).toHaveBeenCalled();
    expect(screen.getByText("Newest question")).toBeInTheDocument();
  });

  it("keeps a failed read-ahead quiet and retries it with a loading status on View more", async () => {
    live = { agent_id: "a1", events: [{ agent_id: "a1", seq: 151, type: "user_text", ts: "", data: { text: "Newest question" } }], has_more: true, pending_permission: null, latest_assistant: "" };
    let release!: () => void;
    let attempt = 0;
    server.use(http.get("/api/sessions/a1/transcript", async ({ request }) => {
      const url = new URL(request.url);
      reads.push(url.search);
      if (!url.searchParams.has("before_seq")) return HttpResponse.json(live);
      if (++attempt === 1) return HttpResponse.json({ error: { code: "internal", message: "read-ahead failed" } }, { status: 500 });
      await new Promise<void>((resolve) => { release = resolve; });
      return HttpResponse.json({ agent_id: "a1", events: [{ agent_id: "a1", seq: 150, type: "user_text", ts: "", data: { text: "Older question" } }], has_more: false, pending_permission: null, latest_assistant: "" });
    }));
    renderScreen();
    await screen.findByText("Newest question");
    await waitFor(() => expect(attempt).toBe(1));
    // The unasked-for read neither reports nor retries on its own.
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(attempt).toBe(1);
    expect(screen.queryByText("read-ahead failed")).toBeNull();
    // A full live window slides past its edge without retrying it either.
    live = { ...live, events: [{ agent_id: "a1", seq: 152, type: "user_text", ts: "", data: { text: "Live follow-up" } }] };
    act(() => useConnection.setState({ transcriptRev: { a1: 152 } }));
    await screen.findByText("Live follow-up");
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(attempt).toBe(1);
    live = { ...live, has_more: false };
    fireEvent.click(screen.getByRole("button", { name: "View more" }));
    expect(await screen.findByText("Loading earlier messages…")).toBeInTheDocument();
    await waitFor(() => expect(attempt).toBe(2));
    release();
    expect(await screen.findByText("Older question")).toBeInTheDocument();
    expect(screen.queryByText("Loading earlier messages…")).toBeNull();
  });

  it("keeps requested earlier history when one live event arrives during pagination", async () => {
    // MOBILE-HISTORY-01: the anchor refetch currently drops all older pages
    // when one new event pushes the original full tail past its window limit.
    const history = Array.from({ length: 3000 }, (_, index) => ({
      agent_id: "a1", seq: index + 1, type: "user_text", ts: "",
      data: { text: `History question ${index + 1}` },
    }));
    server.use(http.get("/api/sessions/a1/transcript", ({ request }) => {
      const url = new URL(request.url);
      reads.push(url.search);
      const before = Number(url.searchParams.get("before_seq"));
      const since = Number(url.searchParams.get("since_seq"));
      const eligible = history.filter((event) => (!before || event.seq < before) && event.seq > since);
      const response = { agent_id: "a1", events: eligible.slice(-1500), has_more: eligible.length > 1500, pending_permission: null, latest_assistant: "" };
      if (before) history.push({ agent_id: "a1", seq: 3001, type: "user_text", ts: "", data: { text: "New live question" } });
      return HttpResponse.json(response);
    }));
    renderScreen();
    await screen.findByText("History question 1501");
    fireEvent.click(await screen.findByRole("button", { name: "View more" }));
    await screen.findByText("New live question", {}, { timeout: 20_000 });
    expect(screen.getByText("History question 1")).toBeInTheDocument();
    // Rendering 3,000 rows is slow in jsdom under a loaded run; the bound is liveness.
  }, 30_000);

  it("shows older windows on View more until the conversation's start without duplicate events", async () => {
    // Windows of two events stand in for full ones; the wire limits stay fixed.
    const history = questions(1, 9);
    serveHistory(history, 2);
    renderScreen();
    await screen.findByText("Q 9");
    for (const expected of ["Q 6", "Q 4", "Q 2", "Q 1"]) {
      fireEvent.click(await screen.findByRole("button", { name: "View more" }));
      await screen.findByText(expected);
    }
    expect(screen.queryByRole("button", { name: "View more" })).toBeNull();
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(reads.filter((read) => read.includes("before_seq"))).toEqual(["?limit=1500&before_seq=8", "?limit=1500&before_seq=6", "?limit=1500&before_seq=4", "?limit=1500&before_seq=2"]);
    for (let seq = 1; seq <= 9; seq++) expect(screen.getAllByText(`Q ${seq}`)).toHaveLength(1);
  });

  it("restarts read-ahead from the latest window after new activity exceeds retained history", async () => {
    const history = questions(1, 6);
    serveHistory(history, 2);
    renderScreen();
    fireEvent.click(await screen.findByRole("button", { name: "View more" }));
    await screen.findByText("Q 3");
    // The next window (Q 1–2) is read ahead against the shown history.
    await waitFor(() => expect(reads).toContain("?limit=1500&before_seq=3"));
    history.push(...questions(7, 20));
    act(() => useConnection.setState({ transcriptRev: { a1: 20 } }));
    await screen.findByText("There was too much new activity to catch up in place. The phone returned to the latest messages.");
    await screen.findByText("Q 20");
    // The abandoned read-ahead window is gone; the next one adjoins the latest edge.
    await waitFor(() => expect(reads.at(-1)).toBe("?limit=1500&before_seq=19"));
    fireEvent.click(screen.getByRole("button", { name: "View more" }));
    await screen.findByText("Q 17");
    expect(screen.queryByText("Q 1")).toBeNull();
    expect(screen.queryByText("Q 5")).toBeNull();
  });

  it("keeps a recovered live tail visible when the next older window is shown", async () => {
    const history = questions(1, 8);
    serveHistory(history, 2);
    renderScreen();
    fireEvent.click(await screen.findByRole("button", { name: "View more" }));
    await screen.findByText("Q 5");
    await waitFor(() => expect(reads).toContain("?limit=1500&before_seq=5"));
    history.push(...questions(9, 12));
    act(() => useConnection.setState({ transcriptRev: { a1: 12 } }));
    // The gap between the shown history and the new live window is recovered.
    await screen.findByText("Q 12");
    // Q 8 returns only once the bridge reaches the shown history.
    await waitFor(() => {
      expect(reads).toContain("?limit=1500&before_seq=9");
      expect(screen.getByText("Q 8")).toBeInTheDocument();
    });
    const settled = reads.length;
    fireEvent.click(screen.getByRole("button", { name: "View more" }));
    await screen.findByText("Q 3");
    await waitFor(() => expect(reads).toContain("?limit=1500&before_seq=3"));
    await new Promise((resolve) => setTimeout(resolve, 50));
    // Only the next read-ahead follows; the bridge is not read again.
    expect(reads.slice(settled)).toEqual(["?limit=1500&before_seq=3"]);
    for (let seq = 3; seq <= 12; seq++) expect(screen.getAllByText(`Q ${seq}`)).toHaveLength(1);
  });

  it("keeps one read-ahead in flight when a chat is reopened", async () => {
    const history = questions(1, 6);
    let hold = false;
    let open = 0;
    let peak = 0;
    const waiting: (() => void)[] = [];
    server.use(http.get("/api/sessions/a1/transcript", async ({ request }) => {
      const url = new URL(request.url);
      reads.push(url.search);
      if (url.searchParams.has("before_seq") && hold) {
        peak = Math.max(peak, ++open);
        await new Promise<void>((resolve) => waiting.push(resolve));
        open--;
      }
      return HttpResponse.json(historyWindow(history, url, 2));
    }));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const view = render(<QueryClientProvider client={client}><AgentScreen agentId="a1" /></QueryClientProvider>);
    await screen.findByText("Q 6");
    await waitFor(() => expect(reads).toContain("?limit=1500&before_seq=5"));
    view.unmount();
    hold = true;
    render(<QueryClientProvider client={client}><AgentScreen agentId="a1" /></QueryClientProvider>);
    await screen.findByText("Q 6");
    await waitFor(() => expect(peak).toBe(1));
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(peak).toBe(1);
    waiting.forEach((release) => release());
  });

  it("releases superseded live windows during sustained refreshes and on navigation", async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const payload = "x".repeat(1_950_000);
    const revisionHeader = "x-test-transcript-revision";
    let revision = 1;
    server.use(http.get("/api/sessions/a1/transcript", () => HttpResponse.json({
      ...fullWindow,
      pending_permission: null,
      events: [
        ...questions(revision, revision),
        { type: "tool_result", seq: revision + 10, data: { output: payload } },
      ],
    }, { headers: { [revisionHeader]: String(revision) } })));
    const delivered = new Set<string>();
    const recordResponse = ({ response }: { response: Response }) => {
      const servedRevision = response.headers.get(revisionHeader);
      if (servedRevision !== null) delivered.add(servedRevision);
    };
    server.events.on("response:mocked", recordResponse);
    try {
      useConnection.setState({ transcriptRev: { a1: revision } });
      const view = render(<QueryClientProvider client={client}><AgentScreen agentId="a1" /></QueryClientProvider>);
      for (; revision <= 7; revision++) {
        if (revision > 1) act(() => useConnection.setState({ transcriptRev: { a1: revision } }));
        // Wait for delivery and rendering before replacing the fixture. The deadline
        // bounds liveness while MSW and the client process a near-2 MiB window.
        await waitFor(() => {
          expect(delivered.has(String(revision))).toBe(true);
          expect(screen.getByText(`Q ${revision}`)).toBeInTheDocument();
        }, { timeout: 3_000 });
      }
      const retained = () => client.getQueriesData({ queryKey: ["transcript"] });
      await waitFor(() => expect(retained()).toHaveLength(1));
      expect(JSON.stringify(retained()).length).toBeLessThan(2 * 1024 * 1024);
      view.unmount();
      await waitFor(() => expect(retained()).toHaveLength(0));
    } finally {
      server.events.removeListener("response:mocked", recordResponse);
    }
  }, 25_000);

  it.each(["revision event", "live refresh"] as const)("cancels an older read when a %s reveals revised history", async (source) => {
    const active = new Set<number>();
    const aborted: number[] = [];
    let peak = 0;
    let revision = 0;
    server.use(http.get("/api/sessions/a1/transcript", async ({ request }) => {
      const url = new URL(request.url);
      const requestedRevision = revision;
      if (url.searchParams.has("before_seq")) {
        active.add(requestedRevision);
        peak = Math.max(peak, active.size);
        await new Promise<void>((resolve) => request.signal.addEventListener("abort", () => {
          active.delete(requestedRevision);
          aborted.push(requestedRevision);
          resolve();
        }, { once: true }));
      }
      return HttpResponse.json({
        ...historyWindow(questions(requestedRevision * 10 + 1, requestedRevision * 10 + 6), url, 2),
        history_revision: requestedRevision,
      });
    }));
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const view = render(<QueryClientProvider client={client}><AgentScreen agentId="a1" /></QueryClientProvider>);
    await screen.findByText("Q 6");
    await waitFor(() => expect([...active]).toEqual([0]));
    revision = 1;
    act(() => useConnection.setState(source === "revision event" ? { revisionEpoch: { a1: 1 } } : { transcriptRev: { a1: 1 } }));
    await screen.findByText("Q 16");
    await waitFor(() => expect([...active]).toEqual([1]));
    expect(aborted).toEqual([0]);
    expect(peak).toBe(1);
    view.unmount();
    expect(aborted).toEqual([0, 1]);
  });

  it("keeps every shown window however large the loaded history grows", async () => {
    // 17 MB of messages: well past any one window's byte bound (FS-20.R13).
    const big = "x".repeat(2_200_000);
    serveHistory(Array.from({ length: 8 }, (_, index) => ({
      agent_id: "a1", seq: index + 1, type: "user_text", ts: "", data: { text: `${index + 1}:${big}` },
    })), 2);
    renderScreen();
    await screen.findByText(/^8:/);
    for (const oldest of [5, 3, 1]) {
      fireEvent.click(await screen.findByRole("button", { name: "View more" }));
      await screen.findByText(new RegExp(`^${oldest}:`));
    }
    expect(screen.queryByRole("button", { name: "View more" })).toBeNull();
    for (let seq = 1; seq <= 8; seq++) expect(screen.getAllByText(new RegExp(`^${seq}:`))).toHaveLength(1);
  });

  // The server returns a streamed message as one event at its first sequence.
  it("keeps a reply whole when it opens the live window and grows after View more", async () => {
    const reply = { agent_id: "a1", seq: 5, type: "assistant_text", ts: "", data: { delta: "The build" } };
    const history = [...questions(1, 4), reply];
    serveHistory(history, 1);
    renderScreen();
    await screen.findByText("The build");
    fireEvent.click(await screen.findByRole("button", { name: "View more" }));
    await screen.findByText("Q 4");
    history[4] = { ...reply, data: { delta: "The build is green" } };
    act(() => useConnection.setState({ transcriptRev: { a1: 9 } }));
    expect(await screen.findByText("The build is green")).toBeInTheDocument();
    expect(screen.queryByText("The build")).toBeNull();
    expect(screen.getByText("Q 4")).toBeInTheDocument();
  });

  // FS-20.R13: each recovery reconnects the loaded history within three reads.
  it("recovers two successive live gaps without losing the loaded history", async () => {
    const history = questions(1, 6);
    const olderReads: number[] = [];
    let firstGapReadFailed = false;
    server.use(http.get("/api/sessions/a1/transcript", ({ request }) => {
      const url = new URL(request.url);
      const before = Number(url.searchParams.get("before_seq"));
      if (before) olderReads.push(before);
      if (before === 9 && !firstGapReadFailed) {
        firstGapReadFailed = true;
        return HttpResponse.json({ error: { code: "internal", message: "temporary history read failure" } }, { status: 500 });
      }
      return HttpResponse.json(historyWindow(history, url, 3));
    }));
    const client = renderScreen("a1", true);
    await screen.findByText("Q 6");
    fireEvent.click(await screen.findByRole("button", { name: "View more" }));
    await screen.findByText("Q 1");
    await waitFor(() => expect(client.getQueryData(["transcript", "a1", 0, 4, 0])).toBeDefined());
    // The second gap uses the whole recovery budget even with Q 11 retained.
    // StrictMode replay must preserve that edge.
    for (const end of [11, 22]) {
      history.push(...questions(history.length + 1, end));
      act(() => useConnection.setState({ transcriptRev: { a1: end } }));
      if (end === 11) {
        await screen.findByText("temporary history read failure");
        fireEvent.click(screen.getByRole("button", { name: "View more" }));
      }
      await screen.findByText(`Q ${end}`);
      expect(screen.queryByText(/returned to the latest messages/)).toBeNull();
      expect(screen.getAllByText(/^Q \d+$/).map((row) => row.textContent))
        .toEqual(history.map((event) => event.data.text));
    }
    expect(olderReads).toEqual([4, 9, 9, 20, 17, 14]);
  });

  it("refreshes the last contiguous reply when bridging a live gap", async () => {
    const reply = { agent_id: "a1", seq: 6, type: "assistant_text", ts: "", data: { delta: "The build" } };
    const history = [...questions(1, 5), reply];
    serveHistory(history, 3);
    const client = renderScreen();
    await screen.findByText("The build");
    fireEvent.click(screen.getByRole("button", { name: "View more" }));
    await screen.findByText("Q 1");
    await waitFor(() => expect(client.getQueryData(["transcript", "a1", 0, 4, 0])).toBeDefined());
    history[5] = { ...reply, data: { delta: "The build is green" } };
    history.push(...questions(7, 11));
    act(() => useConnection.setState({ transcriptRev: { a1: 11 } }));
    expect(await screen.findByText("The build is green")).toBeInTheDocument();
    expect(screen.queryByText("The build")).toBeNull();
    expect(screen.getByText("Q 1")).toBeInTheDocument();
    expect(screen.getByText("Q 11")).toBeInTheDocument();
  });

  // BUG-PHONE-JITTER-1: once View more is open and the turn after its anchor
  // outgrows the live window, every new event slides the window's
  // start, reopens the gap and hides the live tail until the bridge read lands.
  it("keeps the live tail on screen while a recovered gap keeps sliding (BUG-PHONE-JITTER-1)", async () => {
    const history = Array.from({ length: 3000 }, (_, index) => ({ agent_id: "a1", seq: index + 1, type: "user_text", ts: "", data: { text: `Slide question ${index + 1}` } }));
    server.use(http.get("/api/sessions/a1/transcript", ({ request }) => {
      const url = new URL(request.url);
      reads.push(url.search);
      const before = Number(url.searchParams.get("before_seq"));
      const since = Number(url.searchParams.get("since_seq"));
      const eligible = history.filter((event) => (!before || event.seq < before) && event.seq > since);
      return HttpResponse.json({ agent_id: "a1", events: eligible.slice(-1500), has_more: eligible.length > 1500, pending_permission: null, latest_assistant: "" });
    }));
    const grow = (end: number) => { for (let seq = history.length + 1; seq <= end; seq++) history.push({ agent_id: "a1", seq, type: "user_text", ts: "", data: { text: `Slide question ${seq}` } }); };
    renderScreen();
    await screen.findByText("Slide question 1501");
    fireEvent.click(await screen.findByRole("button", { name: "View more" }));
    await screen.findByText("Slide question 1");
    grow(3100);
    act(() => useConnection.setState({ transcriptRev: { a1: 3100 } }));
    await screen.findByText("Slide question 3100", {}, { timeout: 20_000 });
    let tailHidden = false;
    const observer = new MutationObserver(() => { if (!screen.queryByText("Slide question 3100")) tailHidden = true; });
    observer.observe(document.body, { childList: true, subtree: true, characterData: true });
    const bridgeReads = reads.filter((search) => search.includes("before_seq")).length;
    // More slides than the three-read recovery limit: each keeps the tail and
    // the bridge without reading the slid-over span again.
    for (let end = 3101; end <= 3105; end++) {
      grow(end);
      act(() => useConnection.setState({ transcriptRev: { a1: end } }));
      await screen.findByText(`Slide question ${end}`, {}, { timeout: 20_000 });
    }
    observer.disconnect();
    expect(tailHidden).toBe(false);
    expect(reads.filter((search) => search.includes("before_seq"))).toHaveLength(bridgeReads);
    expect(screen.getByText("Slide question 1")).toBeInTheDocument();
    expect(screen.getByText("Slide question 1502")).toBeInTheDocument();
    expect(screen.queryByText(/too much new activity/)).toBeNull();
  }, 60_000);

  it("keeps a recovered live tail and all shown history when large events slide out", async () => {
    const padding = "x".repeat(1_950_000);
    const history = questions(1, 13).map((event) => ({
      ...event,
      data: { ...event.data, padding: event.seq % 2 ? padding : "" },
    }));
    let end = 8;
    server.use(http.get("/api/sessions/a1/transcript", ({ request }) => {
      const url = new URL(request.url);
      reads.push(url.search);
      return HttpResponse.json(historyWindow(history.slice(0, end), url, 2));
    }));
    renderScreen();
    await screen.findByText("Q 8");
    for (const oldest of [5, 3, 2]) {
      fireEvent.click(screen.getByRole("button", { name: "View more" }));
      await screen.findByText(`Q ${oldest}`);
    }
    end = 11;
    act(() => useConnection.setState({ transcriptRev: { a1: end } }));
    await screen.findByText("Q 11");
    const olderReads = reads.filter((read) => read.includes("before_seq")).length;
    for (const next of [12, 13]) {
      end = next;
      act(() => useConnection.setState({ transcriptRev: { a1: end } }));
      await screen.findByText(`Q ${end}`);
    }
    expect(reads.filter((read) => read.includes("before_seq"))).toHaveLength(olderReads);
    expect(screen.getByText("Q 11")).toBeInTheDocument();
    for (let seq = 2; seq <= 13; seq++) expect(screen.getAllByText(`Q ${seq}`)).toHaveLength(1);
  });

  // A multi-page recovery ends its bridge where the first page started; a live
  // slide while a later page is read joins from the live run, not as a gap.
  it("keeps events the live window slid over during a multi-page recovery (BUG-PHONE-JITTER-1)", async () => {
    const history = questions(1, 6);
    let release!: () => void;
    const held = new Promise<void>((resolve) => { release = resolve; });
    let holding = false;
    server.use(http.get("/api/sessions/a1/transcript", async ({ request }) => {
      const url = new URL(request.url);
      const before = Number(url.searchParams.get("before_seq"));
      if (before === 9) { holding = true; await held; }
      return HttpResponse.json(historyWindow(history, url, 3));
    }));
    const client = renderScreen();
    await screen.findByText("Q 6");
    fireEvent.click(await screen.findByRole("button", { name: "View more" }));
    await screen.findByText("Q 1");
    await waitFor(() => expect(client.getQueryData(["transcript", "a1", 0, 4, 0])).toBeDefined());
    // Bridging the live window starting at Q 12 requires two pages to reach Q 6.
    history.push(...questions(7, 14));
    act(() => useConnection.setState({ transcriptRev: { a1: 14 } }));
    await waitFor(() => expect(holding).toBe(true));
    history.push(...questions(15, 16));
    act(() => useConnection.setState({ transcriptRev: { a1: 16 } }));
    await waitFor(() => expect(client.getQueryData(["transcript", "a1", 16, 4, 0])).toBeDefined());
    release();
    await screen.findByText("Q 16");
    expect(screen.getAllByText(/^Q \d+$/).map((row) => row.textContent))
      .toEqual(history.map((event) => event.data.text));
  });

  it("shows only status for a terminal agent", async () => {
    useConnection.setState({ agents: { a1: { ...agent, interface: "terminal", state: "busy" } } });
    renderScreen();
    expect(await screen.findByText(/terminal is on the Mac/)).toBeInTheDocument();
    expect(screen.queryByLabelText("Message")).toBeNull();
    // Terminal agents are not an annotation surface (FS-13.R13, FS-20.R32).
    expect(screen.queryByText("Tap line numbers to select a range.")).toBeNull();
    expect(screen.queryByRole("button", { name: /Annotate lines/ })).toBeNull();
  });

  it("confirms archive in a sheet and keeps refusal visible there", async () => {
    server.use(http.post("/api/sessions/a1/archive", () => HttpResponse.json({ error: { code: "conflict", message: "Archiving is unavailable right now." } }, { status: 409 })));
    renderScreen();
    fireEvent.click(screen.getByRole("tab", { name: "Manage" }));
    fireEvent.click(await screen.findByRole("button", { name: "Archive" }));
    const confirm = screen.getByRole("dialog", { name: "Archive this agent?" });
    expect(within(confirm).getByText("Restore is available on the desktop.")).toBeInTheDocument();
    fireEvent.click(within(confirm).getByRole("button", { name: "Archive agent" }));
    expect(await within(confirm).findByRole("alert")).toHaveTextContent("Archiving is unavailable right now.");
  });

  it("does not move the phone after Back when a Manage archive reply arrives late (INV §1)", async () => {
    window.history.replaceState(null, "", "/agent/a1");
    let release!: () => void;
    const held = new Promise<void>((resolve) => { release = resolve; });
    server.use(http.post("/api/sessions/a1/archive", async () => { await held; return HttpResponse.json({ archived: true }); }));
    renderScreen();
    fireEvent.click(screen.getByRole("tab", { name: "Manage" }));
    fireEvent.click(await screen.findByRole("button", { name: "Archive" }));
    const confirm = screen.getByRole("dialog", { name: "Archive this agent?" });
    fireEvent.click(within(confirm).getByRole("button", { name: "Archive agent" }));
    act(() => navigate("/"));
    release();
    await waitFor(() => expect(within(confirm).getByRole("button", { name: "Archive agent" })).toBeEnabled());
    expect(window.location.pathname).toBe("/");
  });

  // FS-20.R39 — archival from the desktop reaches an open phone screen.
  it("shows the archived state when the desktop archives the open agent", async () => {
    renderScreen();
    expect(await screen.findByText("Clean the build")).toBeInTheDocument();
    act(() => useConnection.setState({ agents: { a1: { ...agent, running: false, archived: true } } }));
    expect(await screen.findByText(/Archived on the Mac/)).toBeInTheDocument();
    expect(screen.queryByText("Clean the build")).toBeNull();
    expect(screen.queryByRole("tab", { name: "Manage" })).toBeNull();
    expect(screen.getByRole("button", { name: "Project" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Home" })).toBeInTheDocument();
  });

  // FS-20.R37 — Open diff shows exactly the requested diff, not another one.
  it("opens the selected file's diff from Files", async () => {
    const requested = { agent_id: "a1", seq: 40, type: "diff", ts: "", data: { path: "other.go", old_text: "a", new_text: "requested change" } };
    server.use(
      http.get("/api/sessions/a1/files", () => HttpResponse.json({ agent_id: "a1", files: [{ path: "other.go", edit_count: 1, last_ts: "2026-10-02T00:00:00Z", has_diff: true, diff_refs: [{ seq: 40, tool_call_id: "t9" }] }] })),
      http.get("/api/sessions/a1/transcript", ({ request }) => {
        const url = new URL(request.url);
        reads.push(url.search);
        return HttpResponse.json(url.searchParams.get("before_seq") === "41" ? { agent_id: "a1", events: [requested], has_more: true } : live);
      }),
    );
    renderScreen();
    fireEvent.click(screen.getByRole("tab", { name: "Files" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open diff" }));
    const card = await screen.findByRole("region", { name: "Requested diff" });
    await waitFor(() => expect(card.textContent).toContain("other.go"));
    expect(card.textContent).not.toContain("main.go");
    expect(reads).toContain("?limit=1&before_seq=41");
    expect(screen.getByRole("tab", { name: "Chat" })).toHaveAttribute("aria-selected", "true");
  });

  // FS-20.R36 — a model choice resets effort to that model's default, and the
  // draft follows a runtime change made elsewhere.
  it("switches runtime with the selected model's own effort", async () => {
    const switches: unknown[] = [];
    server.use(
      http.get("/api/remote/runtime-options", () => HttpResponse.json({ backends: [{ id: "claude", name: "Claude", default: true, default_model: "m", models: [
        { id: "m", name: "M", efforts: ["max"], default_effort: "max", fast: false },
        { id: "n", name: "N", efforts: ["low", "high"], default_effort: "low", fast: false },
      ] }] })),
      http.post("/api/sessions/a1/switch-runtime", async ({ request }) => {
        switches.push(await request.json());
        return HttpResponse.json({ history_handoff: "native_resume" });
      }),
    );
    useConnection.setState({ agents: { a1: { ...agent, state: "idle", effort: "max" } } });
    renderScreen();
    fireEvent.click(screen.getByRole("tab", { name: "Manage" }));
    const model = await screen.findByRole("combobox", { name: "Model" });
    await waitFor(() => expect(model.querySelectorAll("option")).toHaveLength(2));
    fireEvent.change(model, { target: { value: "n" } });
    fireEvent.click(screen.getByRole("button", { name: "Switch runtime" }));
    await waitFor(() => expect(switches).toEqual([{ backend: "claude", model: "n", effort: "low" }]));

    act(() => useConnection.setState({ agents: { a1: { ...agent, state: "idle", model: "n", effort: "high" } } }));
    await waitFor(() => expect(screen.getByRole("combobox", { name: "Model" })).toHaveValue("n"));
    // The live Effort control offers the live model's vocabulary.
    const efforts = screen.getAllByRole("combobox", { name: "Effort" });
    expect(efforts[efforts.length - 1]).toHaveValue("high");
    expect([...efforts[efforts.length - 1].querySelectorAll("option")].map((o) => o.getAttribute("value"))).toEqual(["", "low", "high"]);
  });

  it("switches the model from the button above the composer and closes the sheet", async () => {
    const switches: unknown[] = [];
    server.use(
      http.get("/api/remote/runtime-options", () => HttpResponse.json({ backends: [{ id: "claude", name: "Claude", default: true, default_model: "m", models: [
        { id: "m", name: "M", efforts: [], fast: false },
        { id: "n", name: "N", efforts: [], fast: false },
      ] }] })),
      http.post("/api/sessions/a1/switch-runtime", async ({ request }) => {
        switches.push(await request.json());
        return HttpResponse.json({ history_handoff: "native_resume" });
      }),
    );
    useConnection.setState({ agents: { a1: { ...agent, state: "idle", backend: "claude", model: "m" } } });
    renderScreen();
    const open = screen.getByRole("button", { name: "Switch model, current m" });
    expect(open.textContent).toBe("m");
    expect(open.closest("form")).toBeNull();
    fireEvent.click(open);
    const sheet = await screen.findByRole("dialog", { name: "Switch runtime" });
    const model = within(sheet).getByRole("combobox", { name: "Model" });
    await waitFor(() => expect(model.querySelectorAll("option")).toHaveLength(2));
    fireEvent.change(model, { target: { value: "n" } });
    fireEvent.click(within(sheet).getByRole("button", { name: "Switch runtime" }));
    await waitFor(() => expect(switches).toEqual([{ backend: "claude", model: "n", effort: "" }]));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Switch runtime" })).toBeNull());
  });

  it("cycles effort through the live model's efforts from the button beside the model", async () => {
    const configs: unknown[] = [];
    server.use(
      http.get("/api/remote/runtime-options", () => HttpResponse.json({ backends: [{ id: "claude", name: "Claude", default: true, default_model: "m", models: [
        { id: "m", name: "M", efforts: ["low", "medium", "high"], default_effort: "medium", fast: false },
      ] }] })),
      http.post("/api/sessions/a1/session-config", async ({ request }) => {
        configs.push(await request.json());
        return HttpResponse.json({});
      }),
    );
    // Model default counts as the model's default effort, so the next step is high.
    useConnection.setState({ agents: { a1: { ...agent, state: "idle", backend: "claude", model: "m", effort: "" } } });
    renderScreen();
    expect(screen.getByRole("button", { name: /^Switch model/ }).textContent).not.toContain("effort");
    fireEvent.click(await screen.findByRole("button", { name: "Effort medium; change to high" }));
    await waitFor(() => expect(configs).toEqual([{ effort: "high" }]));
    act(() => useConnection.setState({ agents: { a1: { ...agent, state: "idle", backend: "claude", model: "m", effort: "high" } } }));
    fireEvent.click(await screen.findByRole("button", { name: "Effort high; change to low" }));
    await waitFor(() => expect(configs).toEqual([{ effort: "high" }, { effort: "low" }]));
  });

  // FS-20.A36 — the quota line and its reset countdown sit between model and effort, and fall back to Weekly.
  it("shows the 5-hour share left as a hairline with its reset countdown between model and effort", async () => {
    server.use(
      http.get("/api/remote/runtime-options", () => HttpResponse.json({ backends: [{ id: "claude", name: "Claude", default: true, default_model: "m", models: [
        { id: "m", name: "M", efforts: ["low", "high"], default_effort: "low", fast: false },
      ] }] })),
    );
    const quota = (used?: number) => ({
      provider: "claude" as const, availability: "complete" as const,
      windows: { five_hour: { used_percent: used, reset_at: "2099-12-01T16:00:00Z" }, weekly: { used_percent: 10 } },
    });
    useConnection.setState({ agents: { a1: { ...agent, state: "idle", backend: "claude", model: "m", subscription_quota: quota(85) } } });
    renderScreen();
    const effort = await screen.findByRole("button", { name: /^Effort / });
    const bar = screen.getByRole("meter", { name: "5-hour quota 15% left" });
    expect(bar).toHaveAttribute("data-level", "low");
    expect(bar.textContent).toBe("");
    const group = bar.parentElement!;
    const order = Array.from(group.parentElement!.children);
    expect(order.indexOf(screen.getByRole("button", { name: /^Switch model/ }))).toBeLessThan(order.indexOf(group));
    expect(order.indexOf(group)).toBeLessThan(order.indexOf(effort));
    // The countdown follows the line; this reset is far ahead, so days and hours.
    expect(group.querySelector(".phone-quota-hp-reset")?.textContent).toMatch(/^Resets in \d+d \d+h$/);
    act(() => useConnection.setState({ agents: { a1: { ...agent, state: "idle", backend: "claude", model: "m", subscription_quota: quota(95) } } }));
    expect(screen.getByRole("meter", { name: "5-hour quota 5% left" })).toHaveAttribute("data-level", "critical");
    // An unknown 5-hour value falls back to the Weekly window (weekly 10% used here).
    act(() => useConnection.setState({ agents: { a1: { ...agent, state: "idle", backend: "claude", model: "m", subscription_quota: quota(undefined) } } }));
    expect(screen.queryByRole("meter", { name: /5-hour quota/ })).toBeNull();
    expect(screen.getByRole("meter", { name: "Weekly quota 90% left" })).toHaveAttribute("data-level", "ok");
    act(() => useConnection.setState({ agents: { a1: { ...agent, state: "idle", backend: "claude", model: "m", subscription_quota: { ...quota(undefined), windows: { five_hour: {}, weekly: {} } } } } }));
    expect(screen.queryByRole("meter", { name: /quota/ })).toBeNull();
    act(() => useConnection.setState({ agents: { a1: { ...agent, state: "idle", backend: "claude", model: "m", subscription_quota: undefined } } }));
    expect(screen.queryByRole("meter", { name: /5-hour quota/ })).toBeNull();
  });

  // FS-20.R64 with FS-09.R80/R83 — a retained value that is no longer current
  // stays visibly last observed until a later successful read replaces it.
  it("marks the bar not current after a failed read or a passed reset, until the next read", async () => {
    server.use(
      http.get("/api/remote/runtime-options", () => HttpResponse.json({ backends: [{ id: "claude", name: "Claude", default: true, default_model: "m", models: [
        { id: "m", name: "M", efforts: [], default_effort: "", fast: false },
      ] }] })),
    );
    const quota = (used: number, reset_at: string, reason_code?: "read_failed" | "read_timeout") => ({
      provider: "claude" as const, availability: "complete" as const, reason_code,
      windows: { five_hour: { used_percent: used, reset_at }, weekly: { used_percent: 10 } },
    });
    const show = (value: ReturnType<typeof quota>) => act(() => useConnection.setState({ agents: { a1: { ...agent, state: "idle", backend: "claude", model: "m", subscription_quota: value } } }));
    const later = "2099-12-01T16:00:00Z";
    useConnection.setState({ agents: { a1: { ...agent, state: "idle", backend: "claude", model: "m", subscription_quota: quota(38, later) } } });
    renderScreen();
    const current = await screen.findByRole("meter", { name: "5-hour quota 62% left" });
    expect(current).not.toHaveAttribute("data-stale");
    // Without an effort control the bar is the row's last item and takes the remaining width.
    expect(current.parentElement!.parentElement!.lastElementChild).toBe(current.parentElement);
    for (const reason of ["read_failed", "read_timeout"] as const) {
      show(quota(38, later, reason));
      expect(screen.getByRole("meter", { name: "5-hour quota 62% left at last check, not current" })).toHaveAttribute("data-stale", "true");
      show(quota(38, later));
      expect(screen.getByRole("meter", { name: "5-hour quota 62% left" })).not.toHaveAttribute("data-stale");
    }
    // The reset passes with no new read: the retained value turns stale on its own.
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
    try {
      const reset = new Date(Date.now() + 60_000).toISOString();
      show(quota(90, reset));
      const fresh = screen.getByRole("meter", { name: "5-hour quota 10% left" });
      expect(fresh).not.toHaveAttribute("data-stale");
      expect(fresh.parentElement!.querySelector(".phone-quota-hp-reset")?.textContent).toBe("Resets in 1m");
      act(() => vi.advanceTimersByTime(60_001));
      const stale = screen.getByRole("meter", { name: "5-hour quota 10% left at last check, not current" });
      expect(stale).toHaveAttribute("data-stale", "true");
      // A passed reset has no countdown.
      expect(stale.parentElement!.querySelector(".phone-quota-hp-reset")).toBeNull();
      show(quota(3, later));
      expect(screen.getByRole("meter", { name: "5-hour quota 97% left" })).not.toHaveAttribute("data-stale");
    } finally {
      vi.useRealTimers();
    }
  });
});

// FS-20.A11/A12 — agent management, Commands, and Open file send the desktop's
// requests and show its refusals.
describe("AgentScreen management and views", () => {
  const idle: AgentState = { ...agent, state: "idle", detail: "", fast_available: true, effort: "high", clone: { available: true, reason: "" } };
  const options = { backends: [{ id: "claude", name: "Claude", default: true, default_model: "m", models: [{ id: "m", name: "M", efforts: ["low", "high"], default_effort: "high", fast: true }] }] };
  let bodies: string[] = [];
  let refuse = false;
  const record = (name: string, reply: unknown) => async ({ request }: { request: Request }) => {
    bodies.push(`${name} ${await request.text()}`);
    if (refuse) return HttpResponse.json({ error: { code: "conflict", message: `${name} refused by the Mac` } }, { status: 409 });
    return HttpResponse.json(reply);
  };

  beforeEach(() => {
    bodies = [];
    refuse = false;
    window.history.replaceState(null, "", "/agent/a1");
    useConnection.setState({ agents: { a1: idle } });
    server.use(
      http.get("/api/remote/runtime-options", () => HttpResponse.json(options)),
      http.post("/api/sessions/a1/rename", record("rename", {})),
      http.post("/api/sessions/a1/session-config", record("config", { fast: true })),
      http.post("/api/sessions/a1/clone", record("clone", { agent: { agent_id: "a7" }, history_handoff: "native_fork", forked_from_agent_id: "a1", forked_from_seq: 4 })),
    );
  });

  function openManage() {
    renderScreen();
    fireEvent.click(screen.getByRole("tab", { name: "Manage" }));
  }

  it("renames the agent", async () => {
    openManage();
    fireEvent.change(screen.getByRole("textbox", { name: "Name" }), { target: { value: "builder" } });
    fireEvent.click(screen.getByRole("button", { name: "Rename" }));
    await waitFor(() => expect(bodies).toEqual(['rename {"name":"builder"}']));
    await waitFor(() => expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue(""));
  });

  it("shows the Mac's reason and keeps the draft when a rename is refused", async () => {
    refuse = true;
    openManage();
    fireEvent.change(screen.getByRole("textbox", { name: "Name" }), { target: { value: "builder" } });
    fireEvent.click(screen.getByRole("button", { name: "Rename" }));
    expect(await screen.findByText("rename refused by the Mac")).toBeInTheDocument();
    expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue("builder");
  });

  it("keeps running-chat effort in the conversation toolbar instead of duplicating it in Manage", async () => {
    openManage();
    fireEvent.click(screen.getByRole("checkbox", { name: "Fast mode" }));
    await waitFor(() => expect(bodies).toEqual(['config {"fast":true}']));
    const stagedEfforts = within(screen.getByRole("region", { name: "Agent management" })).getAllByRole("combobox", { name: "Effort" });
    expect(stagedEfforts).toHaveLength(1);
    expect(stagedEfforts[0].closest("form")).not.toBeNull();
  });

  it("clones an idle agent and opens the clone", async () => {
    openManage();
    fireEvent.click(screen.getByRole("button", { name: "Clone" }));
    await waitFor(() => expect(window.location.pathname).toBe("/agent/a7"));
    expect(bodies).toEqual(["clone "]);
  });

  it("shows why Clone is unavailable while a turn is active", () => {
    useConnection.setState({ agents: { a1: { ...idle, state: "busy", clone: { available: false, reason: "Wait for the current turn to finish." } } } });
    openManage();
    expect(screen.getByRole("button", { name: "Clone" })).toBeDisabled();
    expect(screen.getByText("Wait for the current turn to finish.")).toBeInTheDocument();
  });

  // FS-20.A14: the phone agent views are Chat, Files and Manage; Commands is gone.
  it("offers Chat, Files and Manage without Commands", () => {
    renderScreen();
    expect(screen.getAllByRole("tab").map((tab) => tab.textContent)).toEqual(["Chat", "Files", "Manage"]);
  });

  it("opens transcript file links in the phone reader with their requested line", async () => {
    const opened: unknown[] = [];
    server.use(http.post("/api/sessions/a1/opened", async ({ request }) => {
      opened.push(await request.json());
      return new HttpResponse(null, { status: 204 });
    }));
    live = {
      agent_id: "a1", has_more: false,
      events: [{ agent_id: "a1", seq: 1, type: "assistant_text", ts: "", data: { text: "Read [the guide](docs/guide.md:12)." } }],
    };
    const paths: string[] = [];
    server.use(http.get("/api/sessions/a1/file", ({ request }) => {
      const path = new URL(request.url).searchParams.get("path") ?? "";
      paths.push(path);
      return HttpResponse.json({ path, content: "# Linked guide\n\nFile opened from chat.", truncated: false, language: "markdown" });
    }));
    renderScreen();
    const link = await screen.findByRole("button", { name: "the guide" });
    fireEvent.click(link);
    const reader = await screen.findByRole("dialog", { name: "File content" });
    await within(reader).findByRole("heading", { name: "Linked guide" });
    act(() => useConnection.setState({ agents: { a1: { ...agent, new_reply_at: 42 } } }));
    // Let effects and their requests settle while the full-screen reader covers Chat.
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(opened).toEqual([]);
    expect(paths).toEqual(["docs/guide.md"]);
    expect(useFileTabsStore.getState().owners["conversation:a1"].tabs).toEqual([
      expect.objectContaining({ path: "docs/guide.md", line: 12 }),
    ]);
    fireEvent.click(within(reader).getByRole("button", { name: "Back to previous view" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "File content" })).not.toBeInTheDocument());
    expect(screen.getByRole("button", { name: "the guide" })).toBeVisible();
    expect(screen.getByRole("tab", { name: "Chat" })).toHaveAttribute("aria-selected", "true");
    await waitFor(() => expect(opened).toEqual([{ replied_at: 42 }]));
  });

  // The reader preserves saved tabs and the tracked-file link restriction.
  // FS-03.R138, FS-20.R56: the image menu mounts inside the modal reader, so it can be
  // clicked; its failure shows there; and Escape closes the menu before the reader.
  it("keeps the image menu and its Copy failed inside the phone reader, closing the menu first on Escape", async () => {
    const oldCreate = URL.createObjectURL;
    const oldRevoke = URL.revokeObjectURL;
    URL.createObjectURL = vi.fn(() => "blob:phone-image");
    URL.revokeObjectURL = vi.fn();
    vi.stubGlobal("ClipboardItem", undefined);
    server.use(
      http.get("/api/sessions/a1/files", () => HttpResponse.json({ agent_id: "a1", files: [{ path: "diagram.png", edit_count: 1, last_ts: "2026-10-02T00:00:00Z", has_diff: false, diff_refs: [] }] })),
      http.get("/api/sessions/a1/file", () => HttpResponse.json({ path: "diagram.png", content: "", line_count: 0, truncated: false, language: "", image: { mime_type: "image/png", data: "aW1hZ2U=" } })),
    );
    try {
      renderScreen();
      fireEvent.click(screen.getByRole("tab", { name: "Files" }));
      const row = (await screen.findByText("diagram.png")).closest("li")!;
      fireEvent.click(within(row).getByRole("button", { name: "Open file" }));
      const reader = await screen.findByRole("dialog", { name: "File content" });
      const image = await within(reader).findByRole("img", { name: "diagram.png" });

      fireEvent.contextMenu(image, { clientX: 10, clientY: 10 });
      const menu = document.querySelector(".context-menu")!;
      expect(reader).toContainElement(menu as HTMLElement);
      fireEvent.click(within(reader).getByRole("button", { name: "Copy image" }));
      expect(within(reader).getByRole("alert")).toHaveTextContent("Copy failed");

      fireEvent.contextMenu(image, { clientX: 10, clientY: 10 });
      const copy = within(reader).getByRole("button", { name: "Copy image" });
      const escape = fireEvent.keyDown(copy, { key: "Escape" });
      expect(escape).toBe(false);
      fireEvent(reader, new Event("cancel", { cancelable: true }));
      expect(document.querySelector(".context-menu")).toBeNull();
      expect(screen.getByRole("dialog", { name: "File content" })).toBe(reader);

      // With no menu open, Escape closes the reader as before.
      fireEvent.keyDown(within(reader).getByRole("img", { name: "diagram.png" }), { key: "Escape" });
      fireEvent(reader, new Event("cancel", { cancelable: true }));
      await waitFor(() => expect(screen.queryByRole("dialog", { name: "File content" })).not.toBeInTheDocument());
    } finally {
      cleanup();
      vi.unstubAllGlobals();
      URL.createObjectURL = oldCreate;
      URL.revokeObjectURL = oldRevoke;
    }
  });

  it("opens tracked files as saved tabs in the reader and refuses untracked links", async () => {
    const paths: string[] = [];
    server.use(
      http.get("/api/sessions/a1/files", () => HttpResponse.json({ agent_id: "a1", files: ["src/main.md", "src/other.go"].map((path) => ({ path, edit_count: 2, last_ts: "2026-10-02T00:00:00Z", has_diff: false, diff_refs: [] })) })),
      http.get("/api/sessions/a1/file", ({ request }) => {
        const path = new URL(request.url).searchParams.get("path") ?? "";
        paths.push(path);
        return path.endsWith(".md")
          ? HttpResponse.json({ path, content: "# Main\n\n[other](./other.go:12) [secret](../secret.md)\n", truncated: false, language: "markdown" })
          : HttpResponse.json({ path, content: `package main\n// ${path}`, truncated: false });
      }),
    );
    renderScreen();
    fireEvent.click(screen.getByRole("tab", { name: "Files" }));
    const firstRow = (await screen.findByText("src/main.md")).closest("li")!;
    const secondRow = screen.getByText("src/other.go").closest("li")!;
    fireEvent.click(within(firstRow).getByRole("button", { name: "Open file" }));
    const content = await screen.findByRole("dialog", { name: "File content" });
    await within(content).findByRole("heading", { name: "Main" });
    expect(firstRow).not.toContainElement(content);

    // A link to another tracked file opens a tab; one outside the list is refused, unread.
    fireEvent.click(within(content).getByRole("button", { name: "other" }));
    await waitFor(() => expect(content).toHaveTextContent("src/other.go"));
    const linkedTab = useFileTabsStore.getState().owners["conversation:a1"].tabs.find((tab) => tab.path === "src/other.go");
    expect(linkedTab?.line).toBe(12);
    fireEvent.click(within(content).getByLabelText("File options"));
    expect(within(content).getByRole("tab", { name: "other.go" })).toHaveAttribute("aria-selected", "true");
    fireEvent.click(within(content).getByRole("tab", { name: "main.md" }));
    fireEvent.click(within(content).getByRole("button", { name: "secret" }));
    expect(within(content).getByRole("alert")).toHaveTextContent("secret.md is not one of this agent's tracked files");
    expect(paths).toEqual(["src/main.md", "src/other.go"]);

    // Return to the list, select an existing tab, then leave and restore the set.
    fireEvent.click(within(content).getByRole("button", { name: "Back to previous view" }));
    await waitFor(() => expect(content).not.toHaveAttribute("open"));
    fireEvent.click(within(secondRow).getByRole("button", { name: "Open file" }));
    const reopened = await screen.findByRole("dialog", { name: "File content" });
    fireEvent.click(within(reopened).getByLabelText("File options"));
    expect(within(reopened).getByRole("tab", { name: "other.go" })).toHaveAttribute("aria-selected", "true");
    fireEvent.click(within(reopened).getByRole("button", { name: "Back to previous view" }));
    await waitFor(() => expect(reopened).not.toHaveAttribute("open"));
    fireEvent.click(screen.getByRole("tab", { name: "Chat" }));
    expect(screen.queryByRole("dialog", { name: "File content" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: /^Files/ }));
    const restored = await screen.findByRole("dialog", { name: "File content" });
    await waitFor(() => expect(restored).toHaveTextContent("package main"));
    fireEvent.click(within(restored).getByLabelText("File options"));
    expect(within(restored).getAllByRole("tab").map((tab) => tab.textContent)).toEqual(["main.md", "other.go"]);
    expect(paths).toEqual(["src/main.md", "src/other.go", "src/other.go"]);
    fireEvent.click(within(restored).getByRole("button", { name: "Close other.go" }));
    fireEvent.click(within(restored).getByRole("button", { name: "Close main.md" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "File content" })).not.toBeInTheDocument());
  });

  // PHONE-READER-RESTORE-1: entering Files after a reload shows the saved
  // active file in its saved mode, even when its tracked row is gone.
  it("restores the saved active file directly on entering Files, and Back shows the list", async () => {
    const paths: string[] = [];
    server.use(http.get("/api/sessions/a1/file", ({ request }) => {
      const path = new URL(request.url).searchParams.get("path") ?? "";
      paths.push(path);
      return HttpResponse.json({ path, content: `# ${path}\n\nBody.`, truncated: false, language: "markdown" });
    }));
    savedFileTabs.open("conversation:a1", { path: "docs/a.md" });
    const b = savedFileTabs.open("conversation:a1", { path: "docs/b.md" })!.tab;
    savedFileTabs.setView(b.id, { rendered: false, anchors: { rendered: null, formatted: null, source: { key: 2, offset: 0 } } });
    flushFileTabs();
    renderScreen();
    expect(screen.queryByRole("dialog", { name: "File content" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "Files" }));
    const reader = await screen.findByRole("dialog", { name: "File content" });
    await waitFor(() => expect(reader).toHaveTextContent("# docs/b.md"));
    fireEvent.click(within(reader).getByLabelText("File options"));
    expect(within(reader).getByRole("tab", { name: "b.md" })).toHaveAttribute("aria-selected", "true");
    expect(within(reader).getByRole("button", { name: "Show preview" })).toBeInTheDocument();
    expect(paths).toEqual(["docs/b.md"]);
    fireEvent.click(within(reader).getByRole("button", { name: "Back to previous view" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "File content" })).not.toBeInTheDocument());
    expect(screen.getByRole("heading", { name: "Files" })).toBeInTheDocument();
    expect(useFileTabsStore.getState().owners["conversation:a1"].tabs).toHaveLength(2);
  });

  // An open reader stays mounted while live output refetches the tracked list.
  it("keeps the open reader and its single read across a transcript revision", async () => {
    const paths: string[] = [];
    server.use(
      http.get("/api/sessions/a1/files", () => HttpResponse.json({ agent_id: "a1", files: [{ path: "docs/b.md", edit_count: 1, last_ts: "2026-10-02T00:00:00Z", has_diff: false, diff_refs: [] }] })),
      http.get("/api/sessions/a1/file", ({ request }) => {
        const path = new URL(request.url).searchParams.get("path") ?? "";
        paths.push(path);
        return HttpResponse.json({ path, content: "# B\n\nBody.", truncated: false, language: "markdown" });
      }),
    );
    savedFileTabs.open("conversation:a1", { path: "docs/b.md" });
    renderScreen();
    fireEvent.click(screen.getByRole("tab", { name: "Files" }));
    const reader = await screen.findByRole("dialog", { name: "File content" });
    await waitFor(() => expect(reader).toHaveTextContent("Body."));
    act(() => useConnection.setState({ transcriptRev: { a1: 1 } }));
    expect(reader).not.toHaveTextContent("Loading…");
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(screen.getByRole("dialog", { name: "File content" })).toBe(reader);
    expect(paths).toEqual(["docs/b.md"]);
  });

  // FS-20.A28: the remote filter accepts only the indexed spelling.
  it.each([".", "/work/agent-checkout"])("reads transcript and saved aliases under %s by the tracked spelling", async (prefix) => {
    live = {
      agent_id: "a1", has_more: false,
      events: [{ agent_id: "a1", seq: 1, type: "assistant_text", ts: "", data: { text: `See [a](${prefix}/docs/a.md:45).` } }],
    };
    const paths: string[] = [];
    const tracked = ["docs/a.md", "docs/b.md"];
    server.use(
      http.get("/api/sessions/a1/files", () => HttpResponse.json({ agent_id: "a1", workspace_root: "/work/agent-checkout", files: tracked.map((path) => ({ path, edit_count: 1, last_ts: "2026-10-02T00:00:00Z", has_diff: false, diff_refs: [] })) })),
      http.get("/api/sessions/a1/file", ({ request }) => {
        const path = new URL(request.url).searchParams.get("path") ?? "";
        paths.push(path);
        return tracked.includes(path)
          ? HttpResponse.json({ path, content: `line\n`.repeat(60), truncated: false })
          : HttpResponse.json({ error: { code: "remote_file_not_tracked", message: "not tracked" } }, { status: 404 });
      }),
    );
    Element.prototype.scrollIntoView ??= vi.fn();
    // A descriptor saved by the earlier defect keeps its identity and citation.
    const legacy = savedFileTabs.open("conversation:a1", { path: `${prefix}/docs/b.md`, line: 3 })!.tab;
    renderScreen();
    fireEvent.click(screen.getByRole("tab", { name: "Files" }));
    const restored = await screen.findByRole("dialog", { name: "File content" });
    await within(restored).findByRole("button", { name: "Reload" });
    expect(paths).toEqual(["docs/b.md"]);
    fireEvent.click(within(restored).getByRole("button", { name: "Back to previous view" }));
    await waitFor(() => expect(restored).not.toHaveAttribute("open"));
    fireEvent.click(screen.getByRole("tab", { name: "Chat" }));
    fireEvent.click(await screen.findByRole("button", { name: "a" }));
    const reader = await screen.findByRole("dialog", { name: "File content" });
    const reload = await within(reader).findByRole("button", { name: "Reload" });
    expect(paths).toEqual(["docs/b.md", "docs/a.md"]);
    fireEvent.click(reload);
    await waitFor(() => expect(paths).toEqual(["docs/b.md", "docs/a.md", "docs/a.md"]));
    const tabs = useFileTabsStore.getState().owners["conversation:a1"].tabs;
    expect(tabs).toEqual([{ id: legacy.id, path: "docs/b.md", line: 3 }, expect.objectContaining({ path: "docs/a.md", line: 45 })]);
    // The exact row selects the same tab and reads the same spelling.
    fireEvent.click(within(reader).getByRole("button", { name: "Back to previous view" }));
    fireEvent.click(screen.getByRole("tab", { name: /^Files/ }));
    const row = (await screen.findAllByText("docs/a.md")).find((node) => node.closest("li"))!.closest("li")!;
    fireEvent.click(within(row).getByRole("button", { name: "Open file" }));
    expect(useFileTabsStore.getState().owners["conversation:a1"].tabs).toHaveLength(2);
    expect(paths.every((path) => tracked.includes(path))).toBe(true);
  });

  // ARCH-POST027-5: the reader's scroll lock lives exactly as long as its modal,
  // and a held tracked list neither traps the reader nor outlives its view.
  describe("reader lifetime", () => {
    const trackedB = { agent_id: "a1", files: [{ path: "docs/b.md", edit_count: 1, last_ts: "2026-10-02T00:00:00Z", has_diff: false, diff_refs: [] }] };
    let releaseList: () => void = () => {};
    const holdList = () => {
      const gate = new Promise<void>((resolve) => { releaseList = resolve; });
      server.use(http.get("/api/sessions/a1/files", async () => { await gate; return HttpResponse.json(trackedB); }));
    };
    beforeEach(() => {
      document.body.style.overflow = "";
      server.use(
        http.get("/api/sessions/a1/files", () => HttpResponse.json(trackedB)),
        http.get("/api/sessions/a1/file", ({ request }) => {
          const path = new URL(request.url).searchParams.get("path") ?? "";
          return HttpResponse.json({ path, content: "# B\n\nBody.", truncated: false, language: "markdown" });
        }),
      );
    });
    afterEach(() => releaseList());

    it("releases scrolling when the agent is archived under the open reader and after restore", async () => {
      savedFileTabs.open("conversation:a1", { path: "docs/b.md" });
      renderScreen();
      fireEvent.click(screen.getByRole("tab", { name: "Files" }));
      const reader = await screen.findByRole("dialog", { name: "File content" });
      await waitFor(() => expect(reader).toHaveTextContent("Body."));
      expect(document.body.style.overflow).toBe("hidden");
      act(() => useConnection.setState({ agents: { a1: { ...idle, archived: true } } }));
      expect(screen.getByText(/Archived on the Mac/)).toBeInTheDocument();
      expect(document.body.style.overflow).not.toBe("hidden");
      await waitFor(() => expect(window.history.state?.phoneOverlay).toBeUndefined());
      act(() => useConnection.setState({ agents: { a1: idle } }));
      expect(screen.queryByRole("dialog", { name: "File content" })).not.toBeInTheDocument();
      expect(document.body.style.overflow).not.toBe("hidden");
      expect(useFileTabsStore.getState().owners["conversation:a1"].tabs).toHaveLength(1);
    });

    it("offers Back while the tracked list is loading and releases scrolling without it", async () => {
      holdList();
      savedFileTabs.open("conversation:a1", { path: "docs/b.md" });
      renderScreen();
      fireEvent.click(screen.getByRole("tab", { name: "Files" }));
      const reader = await screen.findByRole("dialog", { name: "File content" });
      expect(reader).toHaveTextContent("Loading…");
      expect(document.body.style.overflow).toBe("hidden");
      expect(within(reader).getByRole("button", { name: "Back to previous view" })).toBeInTheDocument();
      act(() => window.history.back());
      await waitFor(() => expect(screen.queryByRole("dialog", { name: "File content" })).not.toBeInTheDocument());
      expect(document.body.style.overflow).not.toBe("hidden");
      expect(screen.getByRole("heading", { name: "Files" })).toBeInTheDocument();
    });

    it("discards a transcript file link whose tracked list arrives after leaving Chat", async () => {
      live = {
        agent_id: "a1", has_more: false,
        events: [{ agent_id: "a1", seq: 1, type: "assistant_text", ts: "", data: { text: "See [b](./docs/b.md:3)." } }],
      };
      holdList();
      renderScreen();
      fireEvent.click(await screen.findByRole("button", { name: "b" }));
      fireEvent.click(screen.getByRole("tab", { name: "Manage" }));
      await act(async () => { releaseList(); await new Promise((resolve) => setTimeout(resolve, 50)); });
      expect(screen.getByRole("tab", { name: "Manage" })).toHaveAttribute("aria-selected", "true");
      expect(screen.queryByRole("dialog", { name: "File content" })).not.toBeInTheDocument();
      expect(document.body.style.overflow).not.toBe("hidden");
      expect(useFileTabsStore.getState().owners["conversation:a1"]?.tabs ?? []).toEqual([]);
    });
  });

  // PHONE-READER-CAP-1: a refused admission opens no reader and locks nothing.
  it.each([
    ["an empty owner at the browser limit", Object.fromEntries(Array.from({ length: 10 }, (_, o) => [`conversation:x${o}`, { tabs: Array.from({ length: 50 }, (_, i) => ({ id: `x${o}-${i}`, path: `f${i}.md` })), active: `x${o}-0` }]))],
    ["an owner already holding 50 files", { "conversation:a1": { tabs: Array.from({ length: 50 }, (_, i) => ({ id: `a-${i}`, path: `f${i}.md` })), active: "a-7" } }],
  ])("keeps the view usable when %s refuses a transcript link", async (_name, owners) => {
    live = {
      agent_id: "a1", has_more: false,
      events: [{ agent_id: "a1", seq: 1, type: "assistant_text", ts: "", data: { text: "See [new](docs/new.md)." } }],
    };
    useFileTabsStore.setState({ owners, notice: null });
    renderScreen();
    fireEvent.click(await screen.findByRole("button", { name: "new" }));
    const notice = await screen.findByText(/already (has 50 open files|keeps 500 file tabs)/);
    expect(screen.queryByRole("dialog", { name: "File content" })).not.toBeInTheDocument();
    expect(document.body.style.overflow).not.toBe("hidden");
    expect(useFileTabsStore.getState().owners).toEqual(owners);
    fireEvent.click(within(notice.closest("p")!).getByRole("button", { name: "Dismiss" }));
    expect(document.body.style.overflow).not.toBe("hidden");
  });
});

function selectRange(startNode: Node, startOffset: number, endNode: Node, endOffset: number) {
  const range = document.createRange();
  range.setStart(startNode, startOffset);
  range.setEnd(endNode, endOffset);
  const selection = window.getSelection()!;
  selection.removeAllRanges();
  selection.addRange(range);
}

function textNodeWith(text: string) {
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  for (let node = walker.nextNode(); node; node = walker.nextNode()) if (node.textContent?.includes(text)) return node;
  throw new Error(`no text node with ${text}`);
}

// FS-13.R28/R31, TS-08.R133/R136 — phone capture from conversation events and
// tracked files, and recorded annotation cards.
describe("AgentScreen annotation capture", () => {
  const idle = { ...agent, state: "idle" as const, detail: "" };
  afterEach(() => window.getSelection()?.removeAllRanges());

  it("offers a floating pencil only for one eligible event and holds the excerpt through the tap", async () => {
    useConnection.setState({ agents: { a1: idle } });
    renderScreen();
    const conversation = await screen.findByRole("list", { name: "Conversation" });
    await waitFor(() => expect(conversation).toHaveTextContent("I will remove the dist folder."));
    const user = textNodeWith("Clean the build");
    const reply = textNodeWith("I will remove the dist folder.");
    expect(screen.queryByRole("button", { name: "Annotate", exact: true })).toBeNull();
    const button = () => screen.queryByRole("button", { name: "Annotate selected text" });
    const selectionChanged = () => fireEvent(document, new Event("selectionchange"));
    expect(button()).toBeNull();
    selectRange(user, 0, reply, 5);
    selectionChanged();
    expect(button()).toBeNull();
    selectRange(reply, 7, reply, 22);
    selectionChanged();
    const pencil = await screen.findByRole("button", { name: "Annotate selected text" });
    fireEvent(pencil, new MouseEvent("pointerdown", { bubbles: true, button: 0 }));
    window.getSelection()?.removeAllRanges();
    selectionChanged();
    fireEvent(pencil, new MouseEvent("pointerup", { bubbles: true, button: 0 }));
    expect(useAnnotationStore.getState().bySource.a1).toEqual([{ seq: 2, excerpt: "remove the dist", instruction: "" }]);
    const tray = await screen.findByRole("dialog", { name: "Pending annotations · 1/20" });
    expect(button()).toBeNull();
    // The pencil left with the selection; closing returns focus to the captured message.
    fireEvent.click(within(tray).getByRole("button", { name: "Close dialog" }));
    await waitFor(() => expect(document.activeElement).toBe(reply.parentElement!.closest(".phone-annotatable")));
    // Keyboard activation (click with detail 0) returns to the message as well.
    selectRange(user, 0, user, 5);
    selectionChanged();
    const keyed = await screen.findByRole("button", { name: "Annotate selected text" });
    keyed.focus();
    fireEvent.click(keyed, { detail: 0 });
    fireEvent.click(within(await screen.findByRole("dialog", { name: "Pending annotations · 2/20" })).getByRole("button", { name: "Close dialog" }));
    const message = user.parentElement!.closest<HTMLElement>(".phone-annotatable")!;
    await waitFor(() => expect(document.activeElement).toBe(message));
    // Once focus moves on, a tap no longer focuses the message.
    screen.getByRole("tab", { name: "Chat" }).focus();
    expect(message).not.toHaveAttribute("tabindex");
  });

  it("renders recorded annotation cards live and hides their machine prompts", async () => {
    const recorded = (seq: number, overall: string) => ({
      agent_id: "a1", seq, type: "annotation", ts: "",
      data: {
        annotations: [
          { seq: 2, excerpt: "remove the dist", instruction: "keep dist" },
          { seq: 4, path: "main.go", side: "new", start_line: 1, end_line: 1, excerpt: "replacement", instruction: "rename" },
          { anchor_kind: "file", path: "docs/a.md", start_line: 3, end_line: 4, excerpt: "lines", instruction: "tighten" },
          { anchor_kind: "file", path: "docs/r.md", excerpt: "rendered words", instruction: "reword" },
        ],
        overall_instruction: overall,
        target: { kind: "self" },
      },
    });
    live = {
      agent_id: "a1", has_more: false,
      events: [
        events[0], events[1],
        recorded(5, "be brief"),
        { agent_id: "a1", seq: 6, type: "user_text", ts: "", data: { text: "[Chuck annotations]\nTranscript event 2\nmachine body" } },
      ],
    };
    useConnection.setState({ agents: { a1: idle } });
    renderScreen();
    const conversation = await screen.findByRole("list", { name: "Conversation" });
    await waitFor(() => expect(conversation.querySelectorAll(".annotation-card")).toHaveLength(1));
    const card = conversation.querySelector<HTMLElement>(".annotation-card")!;
    expect(card).toHaveTextContent("Event 2");
    expect(card).toHaveTextContent("main.go:1");
    expect(card).toHaveTextContent("File docs/a.md:3–4");
    expect(card).toHaveTextContent("File docs/r.md");
    expect(card).toHaveTextContent("Overall: be brief");
    expect(conversation).not.toHaveTextContent("machine body");
    expect(card.closest(".phone-message")!.querySelector(".phone-annotate-event")).toBeNull();
    expect(within(card).queryByRole("button", { name: /Jump to source: (replacement|lines|rendered words)/ })).toBeNull();
    fireEvent.click(within(card).getByRole("button", { name: "Jump to source: remove the dist" }));
    await waitFor(() => expect(document.activeElement?.closest("[role='list']")).toBe(conversation));
    expect(document.activeElement).toHaveTextContent("I will remove the dist folder.");
  });

  // SUBAGENT-CHAT-2 (FS-03.R137, FS-13.R38): a saved quote of a child tool
  // call, which chat no longer renders, keeps its text but offers no jump.
  it("offers no source jump for an annotation quoting a hidden child tool call", async () => {
    live = {
      agent_id: "a1", has_more: false,
      events: [
        events[0], events[1],
        { agent_id: "a1", seq: 3, type: "activity_started", ts: "", activity_id: "act_c", data: { name: "researcher" } },
        { agent_id: "a1", seq: 4, type: "tool_call", ts: "", activity_id: "act_c", data: { tool_call_id: "act_c/tc", name: "Bash", args: { command: "child probe" } } },
        { agent_id: "a1", seq: 5, type: "annotation", ts: "", data: { target: { kind: "self" }, annotations: [
          { seq: 2, excerpt: "remove the dist", instruction: "keep dist" },
          { seq: 4, excerpt: "child probe", instruction: "explain" },
        ] } },
      ],
    };
    useConnection.setState({ agents: { a1: idle } });
    renderScreen();
    const conversation = await screen.findByRole("list", { name: "Conversation" });
    await waitFor(() => expect(conversation.querySelectorAll(".annotation-card")).toHaveLength(1));
    const card = conversation.querySelector<HTMLElement>(".annotation-card")!;
    expect(card).toHaveTextContent("child probe");
    expect(within(card).queryByRole("button", { name: /Jump to source: child probe/ })).toBeNull();
    expect(within(card).getByRole("button", { name: "Jump to source: remove the dist" })).toBeInTheDocument();
  });

  it("captures rendered and source tracked-file selections and sends them with an event in one batch", async () => {
    const paths: string[] = [];
    server.use(
      http.get("/api/sessions/a1/files", () => HttpResponse.json({ agent_id: "a1", files: [{ path: "./docs/guide.md", edit_count: 1, last_ts: "2026-10-02T00:00:00Z", has_diff: false, diff_refs: [] }] })),
      http.get("/api/sessions/a1/file", ({ request }) => {
        paths.push(new URL(request.url).searchParams.get("path") ?? "");
        return HttpResponse.json({ agent_id: "a1", path: "docs/guide.md", size: 1, mod_time: "", line_count: 4, content: "# Title\n\nFirst line\nSecond line", truncated: false, language: "markdown" });
      }),
    );
    useConnection.setState({ agents: { a1: idle } });
    renderScreen();
    fireEvent.click(screen.getByRole("tab", { name: /^Files/ }));
    const row = (await screen.findByText("./docs/guide.md")).closest("li")!;
    fireEvent.click(within(row).getByRole("button", { name: "Open file" }));
    const preview = await screen.findByRole("dialog", { name: "File content" });
    fireEvent.click(within(preview).getByLabelText("File options"));
    // Nothing selected names what the action needs.
    const annotateFile = await within(preview).findByRole("button", { name: "Annotate selection" });
    fireEvent.click(annotateFile);
    expect(within(preview).getByText("Select text in the file to annotate it.")).toHaveAttribute("role", "status");
    // Rendered Markdown captures the normalized path only.
    const words = textNodeWith("First line");
    selectRange(words, 0, words, 10);
    fireEvent.pointerDown(annotateFile);
    fireEvent.click(annotateFile);
    let tray = await screen.findByRole("dialog", { name: "Pending annotations · 1/20" });
    fireEvent.change(within(tray).getByLabelText("Instruction"), { target: { value: "expand" } });
    fireEvent.click(within(tray).getByRole("button", { name: "Close dialog" }));
    // Source captures its line range.
    fireEvent.click(within(row).getByRole("button", { name: "Open file" }));
    if (!preview.querySelector("details")!.open) fireEvent.click(within(preview).getByLabelText("File options"));
    fireEvent.click(within(preview).getByRole("button", { name: "Show source" }));
    await waitFor(() => expect(preview.querySelector('[data-file-line="4"]')).not.toBeNull());
    const third = textNodeWith("First line");
    const fourth = textNodeWith("Second line");
    expect(third.parentElement!.closest("[data-file-line]")).toHaveAttribute("data-file-line", "3");
    selectRange(third, third.textContent!.indexOf("First"), fourth, fourth.textContent!.length);
    fireEvent.pointerDown(within(preview).getByRole("button", { name: "Annotate selection" }));
    fireEvent.click(within(preview).getByRole("button", { name: "Annotate selection" }));
    tray = await screen.findByRole("dialog", { name: "Pending annotations · 2/20" });
    expect(tray).toHaveTextContent("File docs/guide.md:3–4");
    const fields = within(tray).getAllByLabelText("Instruction");
    fireEvent.change(fields[1], { target: { value: "merge" } });
    fireEvent.click(within(tray).getByRole("button", { name: "Close dialog" }));
    // Reload asks for the exact tracked path, never the normalized one.
    fireEvent.click(within(row).getByRole("button", { name: "Open file" }));
    fireEvent.click(within(preview).getByRole("button", { name: "Reload" }));
    await waitFor(() => expect(paths).toEqual(["./docs/guide.md", "./docs/guide.md"]));
    // A conversation event joins the same batch.
    fireEvent.click(within(preview).getByRole("button", { name: "Back to previous view" }));
    await waitFor(() => expect(preview).not.toHaveAttribute("open"));
    fireEvent.click(screen.getByRole("tab", { name: "Chat" }));
    await screen.findByText("Clean the build");
    const user = textNodeWith("Clean the build");
    selectRange(user, 0, user, "Clean the build".length);
    fireEvent(document, new Event("selectionchange"));
    fireEvent.click(await screen.findByRole("button", { name: "Annotate selected text" }));
    tray = await screen.findByRole("dialog", { name: "Pending annotations · 3/20" });
    fireEvent.change(within(tray).getAllByLabelText("Instruction")[2], { target: { value: "explain" } });
    fireEvent.change(within(tray).getByLabelText("Overall instruction (optional)"), { target: { value: "one pass" } });
    fireEvent.click(within(tray).getByRole("button", { name: "Send annotations" }));
    await waitFor(() => expect(posts.some((post) => post.startsWith("annotations "))).toBe(true));
    const sent = posts.filter((post) => post.startsWith("annotations ")).map((post) => JSON.parse(post.slice("annotations ".length)));
    // jsdom's selection text includes the gutter's line number; browsers do not.
    expect(sent).toHaveLength(1);
    expect(sent[0]).toMatchObject({
      annotations: [
        { anchor_kind: "file", path: "docs/guide.md", excerpt: "First line", instruction: "expand" },
        { anchor_kind: "file", path: "docs/guide.md", excerpt: expect.stringMatching(/^First line\n\d*Second line$/), instruction: "merge", start_line: 3, end_line: 4 },
        { seq: 1, excerpt: "Clean the build", instruction: "explain" },
      ],
      overall_instruction: "one pass",
      target: { kind: "self" },
    });
    expect(sent[0].command_id).toEqual(expect.any(String));
  });
});

// FS-20.R32 — the phone's diff-line annotate-and-assign form over the shared
// FS-13 tray and batch request.
describe("AgentScreen diff annotations", () => {
  const idle = { ...agent, state: "idle" as const, detail: "" };
  const draft = { seq: 4, path: "main.go", side: "old", start_line: 2, end_line: 2, excerpt: "second" };

  // File changes stay out of the conversation; the diff opens from Files (FS-03.R87).
  async function annotateLine() {
    server.use(http.get("/api/sessions/a1/files", () => HttpResponse.json({ agent_id: "a1", files: [{ path: "main.go", edit_count: 1, last_ts: "2026-10-02T00:00:00Z", has_diff: true, diff_refs: [{ seq: 4, tool_call_id: "t1" }] }] })));
    earlierPage = { agent_id: "a1", events: [events[3]], has_more: true };
    renderScreen();
    const conversation = await screen.findByRole("list", { name: "Conversation" });
    await waitFor(() => expect(conversation.textContent).not.toBe(""));
    expect(conversation).not.toHaveTextContent("main.go");
    fireEvent.click(screen.getByRole("tab", { name: "Files" }));
    fireEvent.click(await screen.findByRole("button", { name: "Open diff" }));
    expect(await screen.findByText("Tap line numbers to select a range.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Old line 2" }));
    fireEvent.click(screen.getByRole("button", { name: "Annotate lines 2–2" }));
    const tray = await screen.findByRole("dialog", { name: "Pending annotations · 1/20" });
    expect(tray).toHaveTextContent("main.go:2");
    const instruction = within(tray).getByLabelText("Instruction");
    await waitFor(() => expect(instruction).toHaveFocus());
    fireEvent.change(instruction, { target: { value: "rename this" } });
    return instruction;
  }

  it("sends a selected range to this agent", async () => {
    useConnection.setState({ agents: { a1: idle } });
    await annotateLine();
    fireEvent.click(screen.getByRole("button", { name: "Send annotations" }));
    await waitFor(() => expect(posts.some((post) => post.startsWith("annotations "))).toBe(true));
    const delivery = posts.filter((post) => post.startsWith("annotations ")).map((post) => JSON.parse(post.slice("annotations ".length)));
    expect(delivery).toHaveLength(1);
    expect(delivery[0]).toMatchObject({ annotations: [{ ...draft, instruction: "rename this" }], target: { kind: "self" } });
    expect(delivery[0].command_id).toEqual(expect.any(String));
    expect(useAnnotationStore.getState().bySource.a1).toBeUndefined();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  // TS-08.R134: closing the sheet and switching tabs keeps drafts, overall
  // instruction and the chosen target; the count opens it from Chat and Files.
  it("keeps one tray across close and Chat/Files", async () => {
    const other: AgentState = { ...idle, agent_id: "a2", name: "reviewer-1", role: "reviewer" };
    useConnection.setState({ agents: { a1: idle, a2: other } });
    await annotateLine();
    fireEvent.change(screen.getByLabelText("Overall instruction (optional)"), { target: { value: "be brief" } });
    fireEvent.click(screen.getByRole("radio", { name: "Another agent" }));
    fireEvent.click(screen.getByRole("button", { name: "Close dialog" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    fireEvent.click(screen.getByRole("tab", { name: /^Files/ }));
    fireEvent.click(screen.getByRole("button", { name: /Pending annotations/ }));
    const tray = await screen.findByRole("dialog", { name: "Pending annotations · 1/20" });
    expect(within(tray).getByLabelText("Instruction")).toHaveValue("rename this");
    expect(within(tray).getByLabelText("Overall instruction (optional)")).toHaveValue("be brief");
    expect(within(tray).getByRole("radio", { name: "Another agent" })).toHaveAttribute("aria-checked", "true");
  });

  // FS-13.R29: disconnection disables delivery and keeps the batch.
  it("refuses to send while offline and keeps the drafts", async () => {
    useConnection.setState({ agents: { a1: idle } });
    await annotateLine();
    act(() => useConnection.setState({ link: "reconnecting" }));
    expect(screen.getByRole("button", { name: "Send annotations" })).toBeDisabled();
    expect(screen.getByText("Reconnect to send. Your annotations stay here.")).toBeInTheDocument();
    act(() => useConnection.setState({ link: "connected" }));
    expect(posts.filter((post) => post.startsWith("annotations"))).toHaveLength(0);
    expect(useAnnotationStore.getState().bySource.a1).toHaveLength(1);
  });

  it("keeps the draft and shows the Mac's reason when delivery fails", async () => {
    annotationStatus = 409;
    const other: AgentState = { ...idle, agent_id: "a2", name: "reviewer-1", role: "reviewer" };
    useConnection.setState({ agents: { a1: idle, a2: other } });
    const instruction = await annotateLine();
    fireEvent.click(screen.getByRole("radio", { name: "Another agent" }));
    fireEvent.change(screen.getByLabelText("Agent"), { target: { value: "a2" } });
    fireEvent.click(screen.getByRole("button", { name: "Send annotations" }));
    expect(await screen.findByText("the recipient agent is not running")).toBeInTheDocument();
    const delivery = posts.filter((post) => post.startsWith("annotations ")).map((post) => JSON.parse(post.slice("annotations ".length)));
    expect(delivery).toHaveLength(1);
    expect(delivery[0]).toMatchObject({ annotations: [{ ...draft, instruction: "rename this" }], target: { kind: "agent", agent_id: "a2" } });
    expect(delivery[0].command_id).toEqual(expect.any(String));
    expect(instruction).toHaveValue("rename this");
    expect(useAnnotationStore.getState().bySource.a1).toEqual([{ ...draft, instruction: "rename this" }]);
  });

  // FS-13.R30/A21: New task preflights, then opens the source-prefilled launch
  // form; cancel keeps the tray, and only acknowledged delivery opens the agent.
  describe("New task", () => {
    let validateStatus = 200;
    let launchStatus = 201;
    let deliveryFailures = 0;
    beforeEach(() => {
      validateStatus = 200;
      launchStatus = 201;
      deliveryFailures = 0;
      window.history.replaceState(null, "", "/agent/a1");
      server.use(
        http.get("/api/roles", () => HttpResponse.json({ implementer: { title: "Implementer" }, reviewer: { title: "Reviewer" } })),
        http.get("/api/config", () => HttpResponse.json({})),
        http.get("/api/projects", () => HttpResponse.json({ "my-app": { title: "My app" }, other: { title: "Other app" }, old: { title: "Old", archived: true } })),
        http.post("/api/sessions/a1/annotations/validate", async ({ request }) => {
          posts.push(`validate ${JSON.stringify(await request.json())}`);
          return validateStatus === 422
            ? HttpResponse.json({ error: { code: "validation", message: "annotation 1 needs an excerpt" } }, { status: 422 })
            : HttpResponse.json({ valid: true });
        }),
        http.post("/api/sessions", async ({ request }) => {
          posts.push(`launch ${JSON.stringify(await request.json())}`);
          return launchStatus === 400
            ? HttpResponse.json({ error: { code: "invalid_request", message: "unknown model" } }, { status: 400 })
            : HttpResponse.json({ agent: { agent_id: "a3", name: "fresh" } }, { status: 201 });
        }),
        http.post("/api/sessions/a1/annotations", async ({ request }) => {
          posts.push(`annotations ${JSON.stringify(await request.json())}`);
          if (deliveryFailures > 0) {
            deliveryFailures--;
            return HttpResponse.json({ error: { code: "internal", message: "mail unavailable" } }, { status: 500 });
          }
          return HttpResponse.json({ accepted: true, seq: 5 }, { status: 202 });
        }),
      );
    });

    it("refuses an invalid batch without opening launch", async () => {
      validateStatus = 422;
      useConnection.setState({ agents: { a1: idle } });
      await annotateLine();
      fireEvent.click(screen.getByRole("radio", { name: "New agent" }));
      fireEvent.click(screen.getByRole("button", { name: "Continue to launch" }));
      expect(await screen.findByText("annotation 1 needs an excerpt")).toBeInTheDocument();
      expect(screen.queryByRole("form", { name: "New agent" })).toBeNull();
      expect(posts.some((post) => post.startsWith("launch"))).toBe(false);
      expect(useAnnotationStore.getState().bySource.a1).toHaveLength(1);
    });

    it("prefills the source, survives cancel and launch refusal, retries delivery to the same agent, then opens it", async () => {
      useConnection.setState({ agents: { a1: idle } });
      await annotateLine();
      fireEvent.click(screen.getByRole("radio", { name: "New agent" }));
      fireEvent.click(screen.getByRole("button", { name: "Continue to launch" }));
      let form = await screen.findByRole("form", { name: "New agent" });
      await waitFor(() => expect(within(form).getByLabelText("Persona")).toHaveValue("implementer"));
      expect(within(form).getByLabelText("Project")).toHaveValue("my-app");
      expect(within(form).queryByRole("option", { name: /Old/ })).toBeNull();
      // Cancel returns to the intact tray.
      fireEvent.click(within(form).getByRole("button", { name: "Cancel" }));
      const tray = await screen.findByRole("dialog", { name: "Pending annotations · 1/20" });
      expect(within(tray).getByLabelText("Instruction")).toHaveValue("rename this");
      fireEvent.click(screen.getByRole("button", { name: "Continue to launch" }));
      form = await screen.findByRole("form", { name: "New agent" });
      await waitFor(() => expect(within(form).getByLabelText("Persona")).toHaveValue("implementer"));
      fireEvent.change(within(form).getByLabelText("Project"), { target: { value: "other" } });
      fireEvent.change(within(form).getByLabelText("Persona"), { target: { value: "reviewer" } });
      fireEvent.change(within(form).getByLabelText(/Name/), { target: { value: "Fixer" } });
      // A refused launch keeps the entered values and the batch.
      launchStatus = 400;
      fireEvent.click(within(form).getByRole("button", { name: "Launch and send" }));
      expect(await within(form).findByText("unknown model")).toBeInTheDocument();
      expect(within(form).getByLabelText("Project")).toHaveValue("other");
      expect(within(form).getByLabelText(/Name/)).toHaveValue("Fixer");
      // Launch succeeds; the first delivery fails and retry targets the same agent.
      launchStatus = 201;
      deliveryFailures = 1;
      fireEvent.click(within(form).getByRole("button", { name: "Launch and send" }));
      expect(await screen.findByText(/The new agent launched, but annotation delivery failed/)).toBeInTheDocument();
      expect(window.location.pathname).toBe("/agent/a1");
      expect(useAnnotationStore.getState().bySource.a1).toHaveLength(1);
      act(() => useConnection.setState({ agents: { a1: idle, a3: { ...idle, agent_id: "a3", name: "fresh" } } }));
      fireEvent.click(await screen.findByRole("button", { name: "Retry delivery to fresh" }));
      await waitFor(() => expect(window.location.pathname).toBe("/agent/a3"));
      const launches = posts.filter((post) => post.startsWith("launch"));
      expect(launches).toHaveLength(2);
      expect(launches[1]).toBe(`launch ${JSON.stringify({ project: "other", role: "reviewer", name: "Fixer", backend: "", model: "", effort: "", fast: false })}`);
      const deliveries = posts.filter((post) => post.startsWith("annotations"));
      expect(deliveries).toHaveLength(2);
      const payloads = deliveries.map((post) => JSON.parse(post.slice("annotations ".length)));
      expect(payloads[0]).toMatchObject({ annotations: [{ ...draft, instruction: "rename this" }], target: { kind: "agent", agent_id: "a3" } });
      expect(payloads[1]).toMatchObject({ annotations: [{ ...draft, instruction: "rename this" }], target: { kind: "agent", agent_id: "a3" } });
      expect(payloads[0].command_id).toEqual(expect.any(String));
      expect(payloads[1].command_id).toBe(payloads[0].command_id);
      expect(useAnnotationStore.getState().bySource.a1).toBeUndefined();
    });
  });

  // The server stores a streamed reply as one assistant_text delta per chunk; the phone must
  // fold them into one message as the desktop does (FS-20.R13, TS-08.R73).
  it("renders a streamed reply as one message, not one row per delta", async () => {
    const delta = (seq: number, text: string) => ({ agent_id: "a1", seq, type: "assistant_text", ts: "", data: { delta: text } });
    live = {
      agent_id: "a1",
      events: [{ agent_id: "a1", seq: 1, type: "user_text", ts: "", data: { text: "Status?" } }, delta(2, "All "), delta(3, "tests "), delta(4, "pass now.")],
      has_more: false,
    };
    renderScreen();
    const conversation = await screen.findByRole("list", { name: "Conversation" });
    await waitFor(() => expect(conversation).toHaveTextContent("All tests pass now."));
    expect(within(conversation).getAllByRole("listitem")).toHaveLength(2);
  });
});

describe("AgentScreen group management", () => {
  it("reflects a live membership update while Manage is mounted", async () => {
    useConnection.setState({ agents: { a1: { ...agent, group: "Alpha" } } });
    renderScreen();
    fireEvent.click(await screen.findByRole("tab", { name: "Manage" }));
    const picker = await screen.findByRole("combobox", { name: "Group" });
    expect(picker).toHaveValue("Alpha");
    act(() => useConnection.setState({ agents: { a1: { ...agent, group: "Beta" } } }));
    await waitFor(() => expect(picker).toHaveValue("Beta"));
  });

  it("saves only the group identity and keeps the draft after refusal", async () => {
    const current = { ...agent, group: "Alpha" };
    const other = { ...agent, agent_id: "a2", name: "other", group: "Beta" };
    useConnection.setState({ agents: { a1: current, a2: other } });
    renderScreen();
    fireEvent.click(await screen.findByRole("tab", { name: "Manage" }));
    const picker = await screen.findByRole("combobox", { name: "Group" });
    fireEvent.change(picker, { target: { value: "Beta" } });
    fireEvent.click(screen.getByRole("button", { name: "Beta" }));
    identityStatus = 409;
    fireEvent.click(screen.getByRole("button", { name: "Save group" }));
    expect(await screen.findByText("group update refused")).toBeInTheDocument();
    expect(picker).toHaveValue("Beta");
    expect(identityBodies).toEqual([{ group: "Beta" }]);
  });

  it("disables group reassignment while offline", async () => {
    useConnection.setState({ link: "unreachable", agents: { a1: { ...agent, group: "Alpha" } } });
    renderScreen();
    fireEvent.click(await screen.findByRole("tab", { name: "Manage" }));
    expect(screen.getByRole("combobox", { name: "Group" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Save group" })).toBeDisabled();
  });
});

// FS-20.R57–R58/A29–A30, TS-08.R176–R177: phone command suggestions.
describe("AgentScreen command suggestions", () => {
  let commandReads: string[] = [];
  let releaseCommands: (() => void) | null = null;
  const serveCommands = (status = 200, gate?: Promise<void>) => {
    commandReads = [];
    server.use(http.get("/api/sessions/:id/available-commands", async ({ params, request }) => {
      commandReads.push(`${params.id}${new URL(request.url).search}`);
      if (gate) await gate;
      if (status !== 200) return HttpResponse.json({ error: { code: "agent_not_running", message: "agent is not running" } }, { status });
      return HttpResponse.json({ agent_id: params.id, inline_names: true, commands: [
        { name: "$review", description: "Review code", input_hint: "branch" },
        { name: `$${params.id}-only`, description: "Agent specific" },
      ] });
    }));
  };
  const box = () => screen.getByRole("textbox", { name: "Message" }) as HTMLTextAreaElement;
  const typeAt = (value: string, caret = value.length) =>
    fireEvent.change(box(), { target: { value, selectionStart: caret, selectionEnd: caret } });
  const idle = () => useConnection.setState({ agents: { a1: { ...agent, state: "idle", session_id: "s1" } } });

  it("opens on each prefix, filters in memory and inserts a blue name beside other text and an attachment", async () => {
    idle();
    serveCommands();
    renderScreen();
    fireEvent.change(screen.getByLabelText("Choose files to attach"), { target: { files: [new File(["notes"], "notes.txt", { type: "text/plain" })] } });
    for (const prefix of ["/", "#", "@"]) {
      typeAt(`Fix ${prefix}`);
      expect(await screen.findByRole("option", { name: /^Review/ })).toBeInTheDocument();
    }
    typeAt("Fix $r");
    typeAt("Fix $re");
    typeAt("Fix $code");
    expect(await screen.findByRole("option", { name: /Review code/ })).toHaveTextContent("branch");
    expect(screen.queryByRole("option", { name: /A1 only/ })).toBeNull();
    typeAt("Fix $rev now", 8);
    fireEvent.mouseDown(await screen.findByRole("option", { name: /^Review/ }));
    expect([box().value, box().selectionStart, document.activeElement]).toEqual(["Fix review  now", 11, box()]);
    expect([...document.querySelectorAll(".composer-pick-name")].map((node) => node.textContent)).toEqual(["review"]);
    expect(screen.getByText("notes.txt")).toBeInTheDocument();
    expect(JSON.parse(localStorage.getItem("chuck-chat-drafts") ?? "{}").drafts.a1.text).toBe("Fix /$review  now");
    expect(screen.queryByRole("listbox")).toBeNull();
    // Each open token reads once with the composer projection.
    expect(commandReads.every((read) => read === "a1?purpose=composer")).toBe(true);
    expect(commandReads).toHaveLength(4);
    expect(posts.filter((post) => post.startsWith("prompt"))).toHaveLength(0);
  });

  it("delivers the invocation only through Send", async () => {
    idle();
    serveCommands();
    renderScreen();
    typeAt("$rev");
    fireEvent.mouseDown(await screen.findByRole("option", { name: /^Review/ }));
    typeAt("review please", 13);
    expect(posts).toHaveLength(0);
    fireEvent.click(screen.getByRole("button", { name: "Send", exact: true }));
    await waitFor(() => expect(posts.some((post) => post.startsWith("prompt"))).toBe(true));
    expect(JSON.parse(posts.find((post) => post.startsWith("prompt"))!.slice(7)).text).toBe("/$review please");
  });

  it("leaves email addresses plain, survives dismissal and an unavailable list", async () => {
    idle();
    serveCommands(409);
    renderScreen();
    typeAt("mail me@example.com");
    expect(screen.queryByRole("listbox")).toBeNull();
    typeAt("mail #x");
    expect(await screen.findByText("No matching commands")).toBeInTheDocument();
    fireEvent.keyDown(box(), { key: "Escape" });
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(box()).toHaveValue("mail #x");
    fireEvent.click(screen.getByRole("button", { name: "Send", exact: true }));
    await waitFor(() => expect(posts.some((post) => post.startsWith("prompt") && post.includes("mail #x"))).toBe(true));
  });

  it("never offers the previous chat's suggestions after switching while a read is pending", async () => {
    let release!: () => void;
    serveCommands(200, new Promise<void>((resolve) => { release = resolve; }));
    useConnection.setState({ agents: { a1: { ...agent, state: "idle", session_id: "s1" }, a2: { ...agent, agent_id: "a2", state: "idle", session_id: "s2" } } });
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const view = render(<QueryClientProvider client={client}><AgentScreen agentId="a1" /></QueryClientProvider>);
    typeAt("$");
    expect(await screen.findByText("Looking up commands…")).toBeInTheDocument();
    view.rerender(<QueryClientProvider client={client}><AgentScreen agentId="a2" /></QueryClientProvider>);
    release();
    typeAt("$");
    expect(await screen.findByRole("option", { name: /A2 only/ })).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: /A1 only/ })).toBeNull();
  });

  // ARCH-POST028-15: a field unmounted mid-composition never delivers compositionend.
  it("accepts picks after a composing field is replaced by a pane switch or Stop/Resume", async () => {
    idle();
    serveCommands();
    renderScreen();
    const pickAfter = async (replace: () => Promise<void>) => {
      typeAt("draft");
      fireEvent.compositionStart(box());
      await replace();
      typeAt("$rev");
      fireEvent.mouseDown(await screen.findByRole("option", { name: /^Review/ }));
      expect(box()).toHaveValue("review ");
      expect([...document.querySelectorAll(".composer-pick-name")].map((node) => node.textContent)).toEqual(["review"]);
    };
    await pickAfter(async () => {
      fireEvent.click(screen.getByRole("tab", { name: "Files" }));
      fireEvent.click(screen.getByRole("tab", { name: "Chat" }));
    });
    await pickAfter(async () => {
      act(() => useConnection.setState({ agents: { a1: { ...agent, state: "idle", session_id: "s1", running: false } } }));
      expect(screen.queryByRole("textbox", { name: "Message" })).toBeNull();
      act(() => idle());
    });
  });

  it("offers nothing while offline", () => {
    serveCommands();
    useConnection.setState({ link: "reconnecting", agents: { a1: { ...agent, state: "idle" } } });
    renderScreen();
    typeAt("$rev");
    expect(screen.queryByRole("listbox")).toBeNull();
    expect(commandReads).toHaveLength(0);
  });
});
