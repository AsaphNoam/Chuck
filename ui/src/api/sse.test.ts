import { QueryObserver } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const serverAgents = vi.hoisted(() => new Set<string>());
vi.mock("./client", () => ({
  getTranscript: vi.fn(async (id: string) => ({ agent_id: id, events: [] })),
  agentExists: vi.fn(async (id: string) => serverAgents.has(id)),
  QUEUED_FOR_ASSIGNMENT_NOTICE: "Queued",
}));

// A minimal fake EventSource that records instances and lets the test drive
// open/ping/close. Each construction is tracked so we can assert reconnects.
class FakeEventSource {
  static instances: FakeEventSource[] = [];
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  private listeners: Record<string, Array<(event: MessageEvent<string>) => void>> = {};
  closed = false;

  constructor(public url: string) {
    FakeEventSource.instances.push(this);
  }

  addEventListener(type: string, cb: (event: MessageEvent<string>) => void) {
    (this.listeners[type] ??= []).push(cb);
  }

  emit(type: string, data = "") {
    (this.listeners[type] ?? []).forEach((cb) => cb({ data } as MessageEvent<string>));
  }

  close() {
    this.closed = true;
  }
}

// A minimal fake SharedWorker + MessagePort pair. The real transport reaches
// the client only through port messages, so the fake needs nothing more than a
// port to post on and the `error` hook the worker fires when its script dies.
class FakeMessagePort {
  onmessage: ((event: MessageEvent<unknown>) => void) | null = null;
  started = false;
  closed = false;
  // Messages the client sent INTO the worker. Deliberately recorded even after
  // close(), so a test can prove the goodbye precedes the close.
  sent: unknown[] = [];
  start() {
    this.started = true;
  }
  close() {
    this.closed = true;
  }
  postMessage(message: unknown) {
    this.sent.push(message);
  }
  deliver(message: unknown) {
    this.onmessage?.({ data: message } as MessageEvent<unknown>);
  }
}

class FakeSharedWorker {
  static instances: FakeSharedWorker[] = [];
  onerror: (() => void) | null = null;
  port = new FakeMessagePort();
  constructor() {
    FakeSharedWorker.instances.push(this);
  }
}

describe("SseClient watchdog reconnect", () => {
  beforeEach(async () => {
    vi.useFakeTimers();
    FakeEventSource.instances = [];
    vi.stubGlobal("EventSource", FakeEventSource as unknown as typeof EventSource);
    // Finish loading here, not in the test body: a slow first transform then
    // fails this hook, and no timed-out test resumes after the module reset to
    // connect into the next test's fake streams (ARCH-POST025-3).
    await import("./sse");
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    vi.resetModules();
    localStorage.clear();
  });

  it("does not reap a freshly reconnected stream before its first ping", async () => {
    const { sseClient } = await import("./sse");
    sseClient.connect();

    expect(FakeEventSource.instances).toHaveLength(1);
    const first = FakeEventSource.instances[0];
    first.onopen?.();

    // No pings ever arrive on the first stream → watchdog should reap it once
    // the 25s liveness window lapses (it ticks every 5s).
    vi.advanceTimersByTime(30_000);
    expect(first.closed).toBe(true);
    expect(FakeEventSource.instances).toHaveLength(2);

    const second = FakeEventSource.instances[1];
    second.onopen?.();

    // The reconnected stream's first ping legitimately arrives ~10s after open.
    // The watchdog ticks at 5s; with the liveness timestamp reset on connect,
    // the fresh stream must survive that tick instead of being killed because
    // of the stale timestamp inherited from the dead stream.
    vi.advanceTimersByTime(6_000);
    expect(second.closed).toBe(false);
    expect(FakeEventSource.instances).toHaveLength(2);

    second.emit("ping");
    vi.advanceTimersByTime(6_000);
    expect(second.closed).toBe(false);
  });

  // FS-01.R61 — a conversation revision discards the view and reads the whole transcript again.
  it("discards and fully refetches an open agent's transcript on a conversation revision", async () => {
    const { sseClient } = await import("./sse");
    const client = await import("./client");
    const { useTranscriptStore } = await import("../store/transcriptStore");
    sseClient.connect();
    const es = FakeEventSource.instances[0];
    sseClient.registerOpenAgent("a_open");
    useTranscriptStore.getState().setTranscript("a_open", [{ kind: "user_text", seq: 1, text: "old" }]);
    (client.getTranscript as ReturnType<typeof vi.fn>).mockClear();
    (client.getTranscript as ReturnType<typeof vi.fn>).mockResolvedValueOnce({ agent_id: "a_open", events: [{ type: "user_text", seq: 5, ts: "t", data: { text: "new" } }] });
    es.emit("new_message", JSON.stringify({
      type: "new_message", agent_id: "a_open", ts: 1,
      data: { type: "conversation_revision", seq: 4, ts: "t", data: { request_id: "r", revision: 1, replaces_from_seq: 1, replaces_through_seq: 3 } },
    }));
    expect(useTranscriptStore.getState().byAgent["a_open"]).toBeUndefined();
    expect(client.getTranscript).toHaveBeenCalledTimes(1);
    expect(client.getTranscript).toHaveBeenCalledWith("a_open");
    await vi.waitFor(() => expect(useTranscriptStore.getState().revisionRead["a_open"]).toBe(1));
    expect(useTranscriptStore.getState().byAgent["a_open"]?.map((event) => event.text)).toEqual(["new"]);
  });

  it("keeps the edited prompt when the revision read still hides its delivery", async () => {
    const { sseClient } = await import("./sse");
    const { getTranscript } = await import("./client");
    const { useTranscriptStore } = await import("../store/transcriptStore");
    const agent = "a_first_edit";
    sseClient.connect();
    sseClient.registerOpenAgent(agent);
    await vi.waitFor(() => expect(useTranscriptStore.getState().settled[agent]).toBe(true));
    const first = { type: "user_text", seq: 1, ts: "t", data: { text: "First prompt" } };
    const revision = { type: "conversation_revision", seq: 9, ts: "t", data: { revision: 1 } };
    const prompt = { type: "user_text", seq: 10, ts: "t", data: { text: "Edited prompt", request_id: "edit" } };
    const reply = { type: "assistant_text", seq: 12, ts: "t", data: { delta: "Regenerated reply" } };
    const placeholder = (seq: number) => ({ type: "steer_resolution", seq, ts: "t", data: null });
    let finishRead!: () => void;
    vi.mocked(getTranscript).mockImplementationOnce(() => new Promise((resolve) => {
      finishRead = () => resolve({ agent_id: agent, history_revision: 1, events: [first, revision, placeholder(10), placeholder(11)] });
    }));
    const emit = (data: object) => FakeEventSource.instances[0].emit("new_message", JSON.stringify({ agent_id: agent, data }));
    emit(revision);
    emit(prompt);
    emit(placeholder(11));
    emit(reply);
    finishRead();
    await vi.waitFor(() => expect(useTranscriptStore.getState().revisionRead[agent]).toBe(1));
    expect(useTranscriptStore.getState().byAgent[agent].filter((event) => event.kind === "user_text").map((event) => event.text))
      .toEqual(["First prompt", "Edited prompt"]);
    expect(useTranscriptStore.getState().byAgent[agent].some((event) => event.delta === "Regenerated reply")).toBe(true);
  });

  it("reports a failed refetch after a conversation revision", async () => {
    const { sseClient } = await import("./sse");
    const client = await import("./client");
    const { useUiStore } = await import("../store/uiStore");
    const pushError = vi.fn();
    useUiStore.setState({ pushError } as never);
    sseClient.connect();
    const es = FakeEventSource.instances[0];
    sseClient.registerOpenAgent("a_open");
    (client.getTranscript as ReturnType<typeof vi.fn>).mockRejectedValueOnce(new Error("offline"));
    es.emit("new_message", JSON.stringify({ type: "new_message", agent_id: "a_open", ts: 1, data: { type: "conversation_revision", seq: 4, data: { revision: 1 } } }));
    await vi.waitFor(() => expect(pushError).toHaveBeenCalledWith("Could not reload the edited conversation", "offline"));
  });

  it.each([
    { name: "released chat", reopen: false, heldReader: false },
    { name: "reopened chat", reopen: true, heldReader: false },
    { name: "reopened chat with a held archive reader", reopen: true, heldReader: true },
  ])("fences an old conflict refresh for a $name", async ({ reopen, heldReader }) => {
    const { sseClient } = await import("./sse");
    const { getTranscript } = await import("./client");
    const { useTranscriptStore } = await import("../store/transcriptStore");
    const agent = "a_conflict";
    const store = useTranscriptStore.getState;
    const history = [1, 2].map((seq) => ({ seq, type: "user_text", ts: "t", data: { text: `Prompt ${seq}` } }));
    sseClient.connect();
    const close = sseClient.registerOpenAgent(agent);
    await vi.waitFor(() => expect(store().settled[agent]).toBe(true));
    close();
    const release = heldReader ? sseClient.holdTranscript(agent) : undefined;
    let finishRead = () => {};
    const held = new Promise<Awaited<ReturnType<typeof getTranscript>>>((resolve) => {
      finishRead = () => resolve({ agent_id: agent, events: history });
    });
    let reopening = false;
    await vi.mocked(getTranscript).withImplementation(
      async () => reopening ? { agent_id: agent, events: history } : held,
      async () => {
        const refresh = sseClient.refreshTranscript(agent);
        if (reopen) {
          reopening = true;
          sseClient.registerOpenAgent(agent);
          await vi.waitFor(() => expect(store().appliedSeq[agent]).toBe(2));
          FakeEventSource.instances[0].emit("new_message", JSON.stringify({
            type: "new_message", agent_id: agent,
            data: { seq: 3, type: "assistant_text", data: { delta: "Reply after reopening" } },
          }));
          expect(store().appliedSeq[agent]).toBe(3);
        }
        finishRead();
        await refresh;
      },
    );
    if (reopen) {
      expect(store().appliedSeq[agent]).toBe(3);
      expect(store().byAgent[agent].at(-1)?.delta).toBe("Reply after reopening");
    } else {
      expect(store().byAgent[agent]).toBeUndefined();
    }
    release?.();
  });

  // FS-03.A23 — a sequence gap for one pane refetches only that pane's transcript.
  it("only refetches on a seq gap for a registered agent", async () => {
    const { sseClient } = await import("./sse");
    const client = await import("./client");
    sseClient.connect();
    const es = FakeEventSource.instances[0];
    const msg = (agent: string, seq: number) =>
      JSON.stringify({ type: "new_message", seq, ts: 1, agent_id: agent, data: { kind: "assistant_text", seq, ts: "t", delta: "x" } });

    sseClient.registerOpenAgent("a_open");
    // Seed lastSeq=1 for both agents (no gap yet).
    es.emit("new_message", msg("a_open", 1));
    es.emit("new_message", msg("a_bg", 1));
    (client.getTranscript as ReturnType<typeof vi.fn>).mockClear();

    // Gap for the open agent → refetch.
    es.emit("new_message", msg("a_open", 5));
    expect(client.getTranscript).toHaveBeenCalledWith("a_open");
    // Gap for a background agent → no refetch.
    es.emit("new_message", msg("a_bg", 9));
    expect(client.getTranscript).toHaveBeenCalledTimes(1);
  });

  it("reconciles a written prompt behind the loaded transcript cursor once", async () => {
    const { sseClient } = await import("./sse");
    const { getTranscript } = await import("./client");
    const { useTranscriptStore } = await import("../store/transcriptStore");
    const agent = "a_written";
    const read = vi.mocked(getTranscript);
    const placeholder = { seq: 8, type: "steer_resolution", ts: "t" };
    read.mockResolvedValueOnce({ agent_id: agent, events: [placeholder] });
    sseClient.connect();
    sseClient.registerOpenAgent(agent);
    await vi.waitFor(() => expect(useTranscriptStore.getState().appliedSeq[agent]).toBe(8));
    read.mockClear();
    const prompt = { seq: 7, type: "user_text", ts: "t", data: { text: "now visible", request_id: "exact-send" } };
    read.mockResolvedValueOnce({ agent_id: agent, events: [prompt, placeholder] });
    const envelope = JSON.stringify({ type: "new_message", agent_id: agent, data: prompt });
    const es = FakeEventSource.instances[0];
    es.emit("new_message", envelope);
    await vi.waitFor(() => expect(useTranscriptStore.getState().byAgent[agent].some(event => event.request_id === "exact-send")).toBe(true));
    es.emit("new_message", envelope);
    expect(read).toHaveBeenCalledTimes(1);
  });

  // FS-03.R99 / TS-03.R73 — a permission notification whose request never
  // reached history re-reads the open transcript, and the unsaved request
  // renders as an approvable prompt; a request already loaded does not re-read.
  // FS-03.R48/R50 — a closed chat keeps no transcript, but its delivery still ends its notice.
  it("settles a queue notice from the delivery of a chat that is no longer open", async () => {
    const { sseClient } = await import("./sse");
    const { trackQueuedNotice } = await import("../lib/queuedNotice");
    const { useUiStore } = await import("../store/uiStore");
    sseClient.connect();
    const deliver = (agent_id: string, request_id: string) => FakeEventSource.instances[0].emit("new_message", JSON.stringify({
      type: "new_message", agent_id, ts: 1, data: { type: "user_text", seq: 5, ts: "t", data: { text: "go", request_id } },
    }));
    trackQueuedNotice("a_left", "req-1");
    vi.advanceTimersByTime(300);
    deliver("a_left", "req-2");
    deliver("a_other", "req-1");
    expect(useUiStore.getState().toasts).toHaveLength(1);
    deliver("a_left", "req-1");
    expect(useUiStore.getState().toasts).toHaveLength(0);
  });

  it("shows an unsaved permission request from a permission notification", async () => {
    const { sseClient } = await import("./sse");
    const client = await import("./client");
    const { useTranscriptStore } = await import("../store/transcriptStore");
    sseClient.connect();
    const es = FakeEventSource.instances[0];
    sseClient.registerOpenAgent("a_perm");
    await vi.waitFor(() => expect(useTranscriptStore.getState().settled["a_perm"]).toBe(true));
    const held = { agent_id: "a_perm", seq: 7, type: "permission_request", ts: "t", data: { tool_call_id: "tc_p", name: "Run ls" } };
    (client.getTranscript as ReturnType<typeof vi.fn>).mockClear();
    (client.getTranscript as ReturnType<typeof vi.fn>).mockResolvedValueOnce({ agent_id: "a_perm", events: [], unretained_permissions: [held] });
    const notify = JSON.stringify({ type: "notification", seq: 1, ts: 1, agent_id: "a_perm",
      data: { type: "notification", notification_type: "permission_required", agent_id: "a_perm", title: "Needs you", detail: { tool_call_id: "tc_p" }, ts: "t" } });

    es.emit("notification", notify);
    expect(client.getTranscript).toHaveBeenCalledWith("a_perm");
    await vi.waitFor(() => expect(useTranscriptStore.getState().byAgent["a_perm"]).toEqual([
      expect.objectContaining({ kind: "permission_request", tool_call_id: "tc_p" }),
    ]));

    es.emit("notification", notify);
    expect(client.getTranscript).toHaveBeenCalledTimes(1);
  });

  // FS-03.A39 — reasoning has no seq: it never triggers gap recovery, reaches
  // only an open agent's memory-only store, and a reconnect discards it.
  it("routes live reasoning without a seq and discards it on reconnect", async () => {
    const { sseClient } = await import("./sse");
    const client = await import("./client");
    const { useReasoningStore } = await import("../store/reasoningStore");
    sseClient.connect();
    const es = FakeEventSource.instances[0];
    const activity = (agent: string) =>
      JSON.stringify({ type: "runtime_activity", seq: 40, ts: 1, agent_id: agent, data: { agent_id: agent, generation: "g", span_id: "r1", kind: "reasoning_delta", delta: "hm" } });
    const { useTranscriptStore } = await import("../store/transcriptStore");
    sseClient.registerOpenAgent("a_think");
    await vi.waitFor(() => expect(useTranscriptStore.getState().byAgent.a_think).toBeDefined());
    (client.getTranscript as ReturnType<typeof vi.fn>).mockClear();
    es.emit("runtime_activity", activity("a_think"));
    es.emit("runtime_activity", activity("a_closed"));
    expect(useReasoningStore.getState().byAgent.a_think?.spans.map((span) => span.text)).toEqual(["hm"]);
    expect(useReasoningStore.getState().byAgent.a_closed).toBeUndefined();
    expect(client.getTranscript).not.toHaveBeenCalled();
    es.onopen?.();
    expect(useReasoningStore.getState().byAgent).toEqual({});
  });

  // TS-08.R103 — a thought arriving before the first transcript read lands has
  // no proven turn; once history is in, a thought joins the current turn, never
  // an earlier completed one. Leaving the source drops its thoughts.
  it("admits reasoning only against reconciled history and drops it on close", async () => {
    const { sseClient } = await import("./sse");
    const client = await import("./client");
    const { useReasoningStore } = await import("../store/reasoningStore");
    const { useTranscriptStore } = await import("../store/transcriptStore");
    const { nestActivities, withReasoning } = await import("../components/chat/runtimeActivity");
    const { projectTurns } = await import("../components/chat/turnActivity");
    const history = [
      { agent_id: "a_hist", seq: 1, type: "user_text", ts: "t", data: { text: "Old ask" } },
      { agent_id: "a_hist", seq: 2, type: "assistant_text", ts: "t", data: { delta: "Old answer" } },
      { agent_id: "a_hist", seq: 3, type: "turn_end", ts: "t", data: { stop_reason: "end_turn" } },
      { agent_id: "a_hist", seq: 4, type: "user_text", ts: "t", data: { text: "New ask" } },
    ];
    let resolve: (value: { agent_id: string; events: typeof history }) => void = () => undefined;
    (client.getTranscript as ReturnType<typeof vi.fn>).mockImplementationOnce(() => new Promise((r) => { resolve = r; }));
    sseClient.connect();
    const es = FakeEventSource.instances[0];
    const activity = (span: string, delta: string) => JSON.stringify({
      type: "runtime_activity", ts: 1, agent_id: "a_hist",
      data: { agent_id: "a_hist", generation: "g", span_id: span, kind: "reasoning_delta", delta },
    });
    const close = sseClient.registerOpenAgent("a_hist");
    es.emit("runtime_activity", activity("early", "unproven"));
    expect(useReasoningStore.getState().byAgent.a_hist).toBeUndefined();

    resolve({ agent_id: "a_hist", events: history });
    await vi.waitFor(() => expect(useTranscriptStore.getState().byAgent.a_hist).toHaveLength(4));
    es.emit("runtime_activity", activity("now", "current thought"));
    const events = useTranscriptStore.getState().byAgent.a_hist;
    const turns = projectTurns(nestActivities(withReasoning(events, useReasoningStore.getState().byAgent.a_hist?.spans)));
    const texts = (index: number) => turns[index].parts.flatMap((part) => part.events.map((event) => event.text));
    expect(texts(0)).not.toContain("current thought");
    expect(texts(1)).toContain("current thought");

    close();
    expect(useReasoningStore.getState().byAgent.a_hist).toBeUndefined();
    sseClient.registerOpenAgent("a_hist");
    await vi.waitFor(() => expect(useTranscriptStore.getState().byAgent.a_hist).toBeDefined());
    expect(useReasoningStore.getState().byAgent.a_hist).toBeUndefined();
  });

  it("contains a missing open transcript during reconnect hydration", async () => {
    const { sseClient } = await import("./sse");
    const client = await import("./client");
    (client.getTranscript as ReturnType<typeof vi.fn>).mockRejectedValueOnce(new Error("no such agent"));
    sseClient.registerOpenAgent("a_gone");
    sseClient.connect();

    FakeEventSource.instances[0].onopen?.();
    await vi.waitFor(() => expect(client.getTranscript).toHaveBeenCalledWith("a_gone"));
  });

  // FS-03.A23 — with two panes open, each agent's deltas append to that agent's
  // transcript and to no other.
  it("delivers each registered agent to its own transcript and teardown stops delivery", async () => {
    const { sseClient } = await import("./sse");
    const { useTranscriptStore } = await import("../store/transcriptStore");
    sseClient.connect();
    const es = FakeEventSource.instances[0];
    const closeA = sseClient.registerOpenAgent("a_one");
    sseClient.registerOpenAgent("a_two");
    const msg = (agent: string, seq: number, delta: string) => JSON.stringify({
      type: "new_message", seq, ts: 1, agent_id: agent,
      data: { kind: "assistant_text", seq, ts: "t", delta },
    });

    es.emit("new_message", msg("a_one", 1, "one"));
    es.emit("new_message", msg("a_two", 1, "two"));
    expect(useTranscriptStore.getState().byAgent.a_one[0].text ?? useTranscriptStore.getState().byAgent.a_one[0].delta).toBe("one");
    expect(useTranscriptStore.getState().byAgent.a_two[0].text ?? useTranscriptStore.getState().byAgent.a_two[0].delta).toBe("two");

    closeA();
    closeA();
    es.emit("new_message", msg("a_one", 2, " ignored"));
    expect(useTranscriptStore.getState().byAgent.a_one).toBeUndefined();
  });

  // FS-03.A23 — a stale response resolving after a newer one leaves the displayed
  // transcript carrying every delivered event.
  it("ignores a stale transcript response after a newer per-agent request", async () => {
    const { sseClient } = await import("./sse");
    const client = await import("./client");
    const { useTranscriptStore } = await import("../store/transcriptStore");
    let resolveFirst!: (value: unknown) => void;
    let resolveSecond!: (value: unknown) => void;
    (client.getTranscript as ReturnType<typeof vi.fn>)
      .mockImplementationOnce(() => new Promise((resolve) => { resolveFirst = resolve; }))
      .mockImplementationOnce(() => new Promise((resolve) => { resolveSecond = resolve; }));

    sseClient.registerOpenAgent("a_ordered");
    sseClient.connect();
    FakeEventSource.instances[0].onopen?.();
    resolveSecond({ agent_id: "a_ordered", events: [{ seq: 2, kind: "assistant_text", text: "new" }] });
    await vi.waitFor(() => expect(useTranscriptStore.getState().byAgent.a_ordered?.[0]?.text).toBe("new"));
    resolveFirst({ agent_id: "a_ordered", events: [{ seq: 1, kind: "assistant_text", text: "old" }] });
    await Promise.resolve();
    expect(useTranscriptStore.getState().byAgent.a_ordered[0].text).toBe("new");
  });

  // Regression (review fix, BLOCKING): a drop mid-hydration triggers the
  // browser's automatic EventSource reconnect, which fires onopen again on the
  // SAME object. Each onopen must reset the hydration generation; otherwise the
  // partial snapshot's stale IDs are unioned into the next hydrateComplete and a
  // server-deleted agent survives the reconnect indefinitely.
  it("resets the hydration generation on auto-reconnect so deleted agents are pruned", async () => {
    const { sseClient } = await import("./sse");
    const { useAgentStore } = await import("../store/agentStore");
    sseClient.connect();
    const es = FakeEventSource.instances[0];
    const upd = (id: string) =>
      JSON.stringify({ type: "state_update", seq: 1, ts: 1, agent_id: id, data: { agent_id: id } });
    const hydrated = JSON.stringify({ type: "state_update", seq: 2, ts: 2, agent_id: "", data: { hydrated: true } });

    // First (partial) hydration: two agents arrive, then the connection drops
    // BEFORE the `hydrated` marker (still hydrating).
    es.onopen?.();
    es.emit("state_update", upd("a_keep"));
    es.emit("state_update", upd("a_gone"));

    // Browser auto-reconnects on the same EventSource → onopen fires again. The
    // fresh full snapshot no longer contains a_gone (deleted server-side), then
    // the hydrated marker closes the generation.
    es.onopen?.();
    es.emit("state_update", upd("a_keep"));
    es.emit("state_update", hydrated);

    const agents = useAgentStore.getState().agents;
    expect(agents["a_keep"]).toBeDefined();
    expect(agents["a_gone"]).toBeUndefined();
  });

  // FS-02.R86/A67: the server may snapshot a reconnect before a launch it then
  // confirms, so a hydration that omits a confirmed agent does not make it
  // missing. Only the server's "no such agent" does, whichever reconnect asks.
  it("keeps a confirmed launch through a hydration that omits it until the server denies it", async () => {
    const { sseClient } = await import("./sse");
    const { useAgentStore } = await import("../store/agentStore");
    const { agentExists } = await import("./client");
    serverAgents.clear();
    serverAgents.add("a_new");
    sseClient.connect();
    const es = FakeEventSource.instances[0];
    const upd = (id: string) =>
      JSON.stringify({ type: "state_update", seq: 1, ts: 1, agent_id: id, data: { agent_id: id } });
    const hydrated = JSON.stringify({ type: "state_update", seq: 2, ts: 2, agent_id: "", data: { hydrated: true } });

    // Confirmed while a hydration runs that is then interrupted, and again
    // around a complete hydration whose snapshot predates the launch.
    es.onopen?.();
    useAgentStore.getState().expectAgent("a_new");
    useAgentStore.getState().expectAgent("a_gone");
    es.onopen?.();
    es.emit("state_update", hydrated);
    expect(agentExists).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(0);
    expect(useAgentStore.getState().expected).toEqual({ a_new: true });

    // Its live state then arrives after the marker and settles the wait.
    es.emit("state_update", upd("a_new"));
    expect(useAgentStore.getState().agents.a_new).toBeDefined();
    expect(useAgentStore.getState().expected).toEqual({});

    // A confirmed agent the server no longer has is settled by its denial.
    useAgentStore.getState().expectAgent("a_later");
    es.onopen?.();
    es.emit("state_update", hydrated);
    await vi.advanceTimersByTimeAsync(0);
    expect(useAgentStore.getState().expected).toEqual({});
  });

  // J4: a permission prompt raises one toast, and it leaves once the agent
  // stops waiting rather than outliving the answered prompt.
  it("shows one toast per permission prompt and drops it when the agent stops waiting", async () => {
    const { sseClient } = await import("./sse");
    const { useUiStore } = await import("../store/uiStore");
    useUiStore.setState({ toasts: [] });
    sseClient.connect();
    const es = FakeEventSource.instances[0];
    es.onopen?.();
    const note = (type: string, ts: string) => JSON.stringify({ type: "notification", seq: 1, ts: 1, agent_id: "a_p",
      data: { type: "notification", notification_type: type, agent_id: "a_p", title: type, ts } });
    const state = (st: string) => JSON.stringify({ type: "state_update", seq: 2, ts: 2, agent_id: "a_p", data: { agent_id: "a_p", state: st } });
    es.emit("state_update", state("waiting_input"));
    es.emit("notification", note("waiting_input", "1"));
    es.emit("notification", note("permission_required", "2"));
    expect(useUiStore.getState().toasts.map((toast) => toast.type)).toEqual(["permission_required"]);
    es.emit("notification", note("waiting_input", "3"));
    expect(useUiStore.getState().toasts).toHaveLength(1);
    es.emit("state_update", state("busy"));
    expect(useUiStore.getState().toasts).toEqual([]);
  });

  // CR-A7-3 (INV §16): only an active hydration collects snapshot ids, so a
  // long-lived dashboard retains the agent set, not its live traffic history.
  it("stops collecting hydration ids once the hydrated marker settles", async () => {
    const { sseClient } = await import("./sse");
    const { useAgentStore } = await import("../store/agentStore");
    sseClient.connect();
    const es = FakeEventSource.instances[0];
    const upd = (id: string) =>
      JSON.stringify({ type: "state_update", seq: 1, ts: 1, agent_id: id, data: { agent_id: id } });
    const hydrated = JSON.stringify({ type: "state_update", seq: 2, ts: 2, agent_id: "", data: { hydrated: true } });
    es.onopen?.();
    es.emit("state_update", upd("a_live"));
    es.emit("state_update", hydrated);
    for (let i = 0; i < 1_000; i++) es.emit("state_update", upd("a_live"));
    expect((sseClient as unknown as { hydrationIds: unknown }).hydrationIds).toBeNull();

    // The next generation still prunes against its own snapshot alone.
    es.emit("state_update", upd("a_later"));
    es.onopen?.();
    es.emit("state_update", upd("a_live"));
    es.emit("state_update", hydrated);
    expect(Object.keys(useAgentStore.getState().agents)).toEqual(["a_live"]);
  });

  // TS-03.R9 (CR-A7-1): the server ends a stream that dropped events, so every
  // reopen must refetch what an event could have changed, open run details included.
  it("refetches open pipeline run details on every reopen", async () => {
    const { sseClient } = await import("./sse");
    const { queryClient } = await import("./config");
    sseClient.connect();
    const es = FakeEventSource.instances[0];
    es.onopen?.();
    const runKey = ["pipelines", "run-detail", "pr_1"];
    const tasksKey = ["tasks"];
    queryClient.setQueryData(runKey, { run: { revision: 1 } });
    queryClient.setQueryData(tasksKey, []);
    es.onopen?.();
    expect(queryClient.getQueryState(runKey)?.isInvalidated).toBe(true);
    expect(queryClient.getQueryState(tasksKey)?.isInvalidated).toBe(true);
  });

  // TS-08.R168: a new view must not need a subscription in the stream client.
  it("refreshes a newly added server query family on reconnect", async () => {
    const { sseClient } = await import("./sse");
    const { queryClient } = await import("./config");
    const invalidate = vi.spyOn(queryClient, "invalidateQueries");
    let serverValue = "before disconnect";
    const observer = new QueryObserver(queryClient, {
      queryKey: ["new-server-query-family"],
      queryFn: async () => serverValue,
    });
    const unsubscribe = observer.subscribe(() => undefined);
    try {
      sseClient.connect();
      const es = FakeEventSource.instances[0];
      es.onopen?.();
      await vi.waitFor(() => expect(observer.getCurrentResult().data).toBe("before disconnect"));
      expect(invalidate.mock.calls).toEqual([[]]);

      es.onerror?.();
      invalidate.mockClear();
      serverValue = "changed while disconnected";
      es.onopen?.();
      await vi.waitFor(() => expect(observer.getCurrentResult().data).toBe(serverValue));
      expect(invalidate.mock.calls).toEqual([[]]);
    } finally {
      unsubscribe();
      invalidate.mockRestore();
    }
  });

  it("refreshes only the affected held view when a peer settles a recovery", async () => {
    const { sseClient } = await import("./sse");
    const { queryClient } = await import("./config");
    sseClient.connect();
    const stream = FakeEventSource.instances[0];
    stream.onopen?.();
    const before = { request_id: "released-source", text: "The unresolved offer" };
    let serverValue: typeof before | null = before;
    const observer = new QueryObserver(queryClient, {
      queryKey: ["held", "a_peer", "desktop"],
      queryFn: async () => serverValue,
    });
    const unsubscribe = observer.subscribe(() => undefined);
    try {
      await vi.waitFor(() => expect(observer.getCurrentResult().data).toEqual(before));
      const another = ["held", "another-agent"];
      queryClient.setQueryData(another, "another offer");
      serverValue = null;
      stream.emit("input_recovery_changed", JSON.stringify({
        type: "input_recovery_changed", agent_id: "a_peer", data: { request_id: "released-source" },
      }));
      await vi.waitFor(() => expect(observer.getCurrentResult().data).toBeNull());
      expect(queryClient.getQueryState(another)?.isInvalidated).toBe(false);
    } finally { unsubscribe(); }
  });

  // FS-13.R16 / FS-03.A19: deletion drops browser-local state keyed to the
  // agent and leaves other agents' state alone.
  it("drops a deleted agent's annotation tray and chat draft", async () => {
    const { sseClient } = await import("./sse");
    const { useAnnotationStore } = await import("../store/annotationStore");
    const { useTranscriptStore } = await import("../store/transcriptStore");
    const { getChatDraft, setChatDraft } = await import("../components/chat/drafts");
    useAnnotationStore.getState().add("a_gone", { seq: 3, excerpt: "line", instruction: "look" });
    useAnnotationStore.getState().add("a_keep", { seq: 4, excerpt: "line", instruction: "look" });
    setChatDraft("a_gone", "gone draft");
    setChatDraft("a_keep", "keep draft");
    useTranscriptStore.getState().appendMessage("a_gone", { seq: 1, kind: "assistant_text", text: "gone" });
    useTranscriptStore.getState().appendMessage("a_keep", { seq: 1, kind: "assistant_text", text: "keep" });
    sseClient.connect();
    const es = FakeEventSource.instances[0];
    es.onopen?.();

    es.emit("state_update", JSON.stringify({ type: "state_update", seq: 1, ts: 1, agent_id: "a_gone", data: { agent_id: "a_gone", removed: true } }));

    expect(useAnnotationStore.getState().bySource["a_gone"]).toBeUndefined();
    expect(useAnnotationStore.getState().bySource["a_keep"]).toHaveLength(1);
    expect(useTranscriptStore.getState().byAgent.a_gone).toBeUndefined();
    expect(useTranscriptStore.getState().byAgent.a_keep).toHaveLength(1);
    expect(getChatDraft("a_gone")).toBe("");
    expect(getChatDraft("a_keep")).toBe("keep draft");
  });

  it("removes a deleted room and its drafts while keeping participant state", async () => {
    const { sseClient } = await import("./sse");
    const { queryClient } = await import("./config");
    const { useAgentStore } = await import("../store/agentStore");
    const { useAnnotationStore } = await import("../store/annotationStore");
    const drafts = await import("../features/fileTabs/drafts");
    const purge = vi.spyOn(drafts, "purgeOwnerDrafts");
    const { fileTabs, useFileTabsStore } = await import("../features/fileTabs/store");
    const { useTranscriptStore } = await import("../store/transcriptStore");
    fileTabs.open("room:r1", { source: "source1", path: "notes.md" });
    fileTabs.open("conversation:a1", { path: "notes.md" });
    useAnnotationStore.getState().add("room:r1", { seq: 1, excerpt: "note", instruction: "read" });
    useTranscriptStore.getState().appendMessage("a1", { seq: 1, kind: "assistant_text", text: "participant reply" });
    sseClient.connect();
    const stream = FakeEventSource.instances[0];
    stream.onopen?.();
    stream.emit("state_update", JSON.stringify({ agent_id: "a1", data: { agent_id: "a1" } }));
    stream.emit("state_update", JSON.stringify({ data: { hydrated: true } }));
    const detail = ["think-tanks", "room", "r1", "entries"];
    const list = ["think-tanks", "list", "project"];
    const results = ["think-tanks", "results", "a1"];
    for (const key of [detail, list, results]) queryClient.setQueryData(key, []);

    stream.emit("think_tank_update", JSON.stringify({ data: { version: 1, room_id: "r1", deleted: true } }));

    expect(queryClient.getQueryState(detail)).toBeUndefined();
    expect(queryClient.getQueryState(list)?.isInvalidated).toBe(true);
    expect(queryClient.getQueryState(results)?.isInvalidated).toBe(true);
    expect(useAnnotationStore.getState().bySource["room:r1"]).toBeUndefined();
    expect(useFileTabsStore.getState().owners["room:r1"]).toBeUndefined();
    expect(useFileTabsStore.getState().owners["conversation:a1"]?.tabs).toHaveLength(1);
    await vi.waitFor(() => expect(purge.mock.calls).toEqual([["room:r1"]]));
    expect(useAgentStore.getState().agents.a1).toBeDefined();
    expect(useTranscriptStore.getState().byAgent.a1).toHaveLength(1);
  });

  it("invalidates config-source queries on a config_source_update event", async () => {
    const { sseClient } = await import("./sse");
    const { queryClient } = await import("./config");
    const spy = vi.spyOn(queryClient, "invalidateQueries");
    sseClient.connect();
    FakeEventSource.instances[0].onopen?.();

    FakeEventSource.instances[0].emit(
      "config_source_update",
      JSON.stringify({ backend_id: "claude", project_id: "app", generation: 3, health: "ok", changed: ["model"], stale: false }),
    );
    expect(spy).toHaveBeenCalledWith({ queryKey: ["config-sources"] });
  });

  it("uses pipeline revisions to invalidate stale run detail", async () => {
    const { sseClient } = await import("./sse");
    const { queryClient } = await import("./config");
    const spy = vi.spyOn(queryClient, "invalidateQueries");
    queryClient.setQueryData(["pipelines", "run-detail", "pr_1"], { run: { revision: 4 } });
    sseClient.connect();
    FakeEventSource.instances[0].onopen?.();
    spy.mockClear();
    const update = (revision: number) => JSON.stringify({
      type: "pipeline_update", seq: revision, ts: revision, agent_id: null,
      data: { run_id: "pr_1", display_name: "Run one", revision, state: "running", current_stage_id: "work", current_agent_id: "a_1", attention_reason: "", final_outcome: "" },
    });

    FakeEventSource.instances[0].emit("pipeline_update", update(4));
    expect(spy).not.toHaveBeenCalledWith({ queryKey: ["pipelines", "run-detail", "pr_1"] });

    FakeEventSource.instances[0].emit("pipeline_update", update(5));
    expect(spy).toHaveBeenCalledWith({ queryKey: ["pipelines", "run-detail", "pr_1"] });
    expect(spy).toHaveBeenCalledWith({ queryKey: ["pipelines", "run-list"] });
  });

  it("invalidates same-revision run detail when permission attention changes", async () => {
    const { sseClient } = await import("./sse");
    const { queryClient } = await import("./config");
    const spy = vi.spyOn(queryClient, "invalidateQueries");
    queryClient.setQueryData(["pipelines", "run-detail", "pr_1"], { run: { revision: 4, attention_reason: "" } });
    sseClient.connect();
    FakeEventSource.instances[0].onopen?.();
    spy.mockClear();
    const update = (attention_reason: string) => JSON.stringify({
      type: "pipeline_update", seq: 4, ts: 4, agent_id: null,
      data: { run_id: "pr_1", display_name: "Run one", revision: 4, state: "running", current_stage_id: "work", current_agent_id: "a_1", attention_reason, final_outcome: "" },
    });

    FakeEventSource.instances[0].emit("pipeline_update", update("awaiting permission approval"));
    expect(spy).toHaveBeenCalledWith({ queryKey: ["pipelines", "run-detail", "pr_1"] });

    // The invalidation refetches the detail in a real client; mirror that cache
    // transition before driving the clearing event.
    queryClient.setQueryData(["pipelines", "run-detail", "pr_1"], { run: { revision: 4, attention_reason: "awaiting permission approval" } });
    spy.mockClear();
    FakeEventSource.instances[0].emit("pipeline_update", update(""));
    expect(spy).toHaveBeenCalledWith({ queryKey: ["pipelines", "run-detail", "pr_1"] });
  });

  // A workspace removal elsewhere changes no run revision; the open Workspaces
  // list and detail must still refetch on the update and after a reconnect.
  it("refetches pipeline workspaces on same-revision updates and reconnect", async () => {
    const { sseClient } = await import("./sse");
    const { queryClient } = await import("./config");
    const spy = vi.spyOn(queryClient, "invalidateQueries");
    const workspacesKey = ["pipelines", "workspaces"];
    queryClient.setQueryData(["pipelines", "run-detail", "pr_1"], { run: { revision: 4, attention_reason: "" } });
    queryClient.setQueryData(workspacesKey, []);
    sseClient.connect();
    FakeEventSource.instances[0].onopen?.();
    expect(queryClient.getQueryState(workspacesKey)?.isInvalidated).toBe(true);
    spy.mockClear();

    FakeEventSource.instances[0].emit("pipeline_update", JSON.stringify({
      type: "pipeline_update", seq: 4, ts: 4, agent_id: null,
      data: { run_id: "pr_1", display_name: "Run one", revision: 4, state: "completed", current_stage_id: "", current_agent_id: "", attention_reason: "", final_outcome: "success" },
    }));
    expect(spy).not.toHaveBeenCalledWith({ queryKey: ["pipelines", "run-detail", "pr_1"] });
    expect(spy).toHaveBeenCalledWith({ queryKey: ["pipelines", "workspaces"] });
  });

  it("invalidates tasks before open run details and keeps run-list pagination", async () => {
    const { sseClient } = await import("./sse");
    const { queryClient } = await import("./config");
    const spy = vi.spyOn(queryClient, "invalidateQueries");
    sseClient.connect();
    FakeEventSource.instances[0].onopen?.();
    spy.mockClear();

    FakeEventSource.instances[0].emit("task_update", JSON.stringify({ type: "task_update", data: { task_id: "task_1" } }));

    expect(spy.mock.calls).toEqual([
      [{ queryKey: ["tasks"] }],
      [{ queryKey: ["pipelines", "run-detail"] }],
    ]);
  });

  it("refreshes task capacity on runtime liveness and budget changes", async () => {
    const { sseClient } = await import("./sse");
    const { queryClient } = await import("./config");
    const { TASK_QUERY_KEYS } = await import("./tasks");
    const spy = vi.spyOn(queryClient, "invalidateQueries");
    const taskQuery = { queryKey: TASK_QUERY_KEYS.all };
    sseClient.connect();
    const stream = FakeEventSource.instances[0];
    stream.onopen?.();
    stream.emit("state_update", JSON.stringify({ data: { hydrated: true } }));
    const state = (running: boolean) => JSON.stringify({ agent_id: "a_slot", data: { agent_id: "a_slot", running } });
    stream.emit("state_update", state(true));
    expect(spy).toHaveBeenCalledWith(taskQuery);
    spy.mockClear();
    stream.emit("state_update", state(true));
    expect(spy).not.toHaveBeenCalledWith(taskQuery);
    stream.emit("state_update", state(false));
    expect(spy).toHaveBeenCalledWith(taskQuery);
    spy.mockClear();
    stream.emit("task_capacity_update");
    expect(spy).toHaveBeenCalledWith(taskQuery);
  });

  it("drops muted notification types", async () => {
    const { sseClient } = await import("./sse");
    const { queryClient } = await import("./config");
    const { useUiStore } = await import("../store/uiStore");
    queryClient.setQueryData(["config"], {
      notifications: { desktop_enabled: true, muted: { done: true } },
    });
    sseClient.connect();
    const first = FakeEventSource.instances[0];
    first.emit("notification", JSON.stringify({
      type: "notification",
      seq: 1,
      ts: 1,
      agent_id: "a_1",
      data: { type: "notification", notification_type: "done", agent_id: "a_1", title: "Done", ts: "2026-06-29T00:00:00Z" },
    }));
    expect(useUiStore.getState().toasts).toEqual([]);
  });

  // TS-03.R97: muting permission notifications also mutes questions, and a
  // question replaces the agent's waiting_input toast as a permission does.
  it("mutes questions with permissions and merges them with waiting_input", async () => {
    const { sseClient } = await import("./sse");
    const { queryClient } = await import("./config");
    const { useUiStore } = await import("../store/uiStore");
    const send = (type: string, seq: number) => FakeEventSource.instances[0].emit("notification", JSON.stringify({
      type: "notification", seq, ts: seq, agent_id: "a_1",
      data: { type: "notification", notification_type: type, agent_id: "a_1", title: type, ts: `t${seq}` },
    }));
    queryClient.setQueryData(["config"], { notifications: { desktop_enabled: false, muted: { permission_required: true } } });
    sseClient.connect();
    send("question_required", 1);
    expect(useUiStore.getState().toasts).toEqual([]);

    queryClient.setQueryData(["config"], { notifications: { desktop_enabled: false, muted: {} } });
    send("waiting_input", 2);
    send("question_required", 3);
    send("waiting_input", 4);
    expect(useUiStore.getState().toasts.map((toast) => toast.type)).toEqual(["question_required"]);
  });

  // TS-03.R7 / FS-02.A27: the shared stream is the preferred transport, and the
  // events a tab renders must arrive over it unchanged.
  it("delivers shared-worker port messages as stream events", async () => {
    FakeSharedWorker.instances = [];
    vi.stubGlobal("SharedWorker", FakeSharedWorker as unknown as typeof SharedWorker);
    const { sseClient } = await import("./sse");
    const { useUiStore } = await import("../store/uiStore");
    sseClient.connect();

    expect(FakeSharedWorker.instances).toHaveLength(1);
    expect(FakeEventSource.instances).toHaveLength(0);
    const port = FakeSharedWorker.instances[0].port;
    expect(port.started).toBe(true);

    port.deliver({ kind: "open" });
    expect(useUiStore.getState().connection).toBe("open");

    // A ping arriving over the port must satisfy the same liveness window a
    // direct stream's ping does, or the watchdog reaps a healthy shared stream.
    vi.advanceTimersByTime(20_000);
    port.deliver({ kind: "event", type: "ping", data: "" });
    vi.advanceTimersByTime(20_000);
    expect(FakeEventSource.instances).toHaveLength(0);
  });

  // Regression (review fix, INV §4 / FS-02.A27): the watchdog closes the
  // transport and connect() mints a NEW port, so without a goodbye the worker
  // accumulates a dead port per reconnect for the life of the tab.
  it("says goodbye on the port before closing it", async () => {
    FakeSharedWorker.instances = [];
    vi.stubGlobal("SharedWorker", FakeSharedWorker as unknown as typeof SharedWorker);
    const { sseClient } = await import("./sse");
    sseClient.connect();
    const first = FakeSharedWorker.instances[0].port;
    first.deliver({ kind: "open" });

    // No pings → the watchdog reaps and reconnects onto a fresh port.
    vi.advanceTimersByTime(30_000);
    expect(first.sent).toEqual([{ kind: "bye" }]);
    expect(first.closed).toBe(true);
    expect(FakeSharedWorker.instances).toHaveLength(2);
  });

  // Regression (review fix, Must fix): SharedWorker EXISTING is not proof it
  // works. A browser that exposes it but refuses a module worker threw out of
  // connect(), so `es` was never assigned and the watchdog never even started:
  // the dashboard sat on "connecting" with no live data, no error, and no retry.
  it("falls back to the direct stream when the shared worker cannot be constructed", async () => {
    vi.stubGlobal("SharedWorker", function BrokenSharedWorker() {
      throw new Error("module workers are not supported");
    } as unknown as typeof SharedWorker);
    const { sseClient } = await import("./sse");
    const { useUiStore } = await import("../store/uiStore");

    expect(() => sseClient.connect()).not.toThrow();
    expect(FakeEventSource.instances).toHaveLength(1);

    // The direct stream is fully wired, watchdog included.
    FakeEventSource.instances[0].onopen?.();
    expect(useUiStore.getState().connection).toBe("open");
    vi.advanceTimersByTime(30_000);
    expect(FakeEventSource.instances).toHaveLength(2);
  });

  // Regression (review fix, Must fix): a worker script that 404s or fails to
  // evaluate fires `error` on the SharedWorker object, where nothing listened.
  // No port message could follow, so the tab never opened and never recovered.
  it("falls back to the direct stream when the shared worker script fails to load", async () => {
    FakeSharedWorker.instances = [];
    vi.stubGlobal("SharedWorker", FakeSharedWorker as unknown as typeof SharedWorker);
    const { sseClient } = await import("./sse");
    sseClient.connect();
    expect(FakeEventSource.instances).toHaveLength(0);

    FakeSharedWorker.instances[0].onerror?.();

    expect(FakeSharedWorker.instances[0].port.closed).toBe(true);
    expect(FakeEventSource.instances).toHaveLength(1);
    FakeEventSource.instances[0].onopen?.();
    expect(FakeEventSource.instances).toHaveLength(1);
  });

  // Regression (review fix, Must fix): a worker that constructs and loads but
  // never opens gave the watchdog nothing to distinguish from a dropped
  // connection, so it reconnected into the same dead worker every 25s forever.
  it("demotes a shared worker that never opens instead of reconnecting into it", async () => {
    FakeSharedWorker.instances = [];
    vi.stubGlobal("SharedWorker", FakeSharedWorker as unknown as typeof SharedWorker);
    const { sseClient } = await import("./sse");
    sseClient.connect();

    vi.advanceTimersByTime(30_000);
    expect(FakeSharedWorker.instances).toHaveLength(1);
    expect(FakeEventSource.instances).toHaveLength(1);

    // Once demoted the session stays on the direct stream: a later reap must
    // reconnect directly rather than retrying the worker.
    FakeEventSource.instances[0].onopen?.();
    vi.advanceTimersByTime(30_000);
    expect(FakeSharedWorker.instances).toHaveLength(1);
    expect(FakeEventSource.instances).toHaveLength(2);
  });

  // BR-7 regression / FS-02.A27 transport coverage: a live worker whose server
  // is down is not a dead worker. A restart longer than the liveness window
  // must keep tabs on one shared reconnect path so the six-tab browser check
  // (TS-06.R6) does not exhaust the HTTP/1.1 connection pool.
  it("keeps a live shared worker through a server outage instead of demoting", async () => {
    FakeSharedWorker.instances = [];
    vi.stubGlobal("SharedWorker", FakeSharedWorker as unknown as typeof SharedWorker);
    const { sseClient } = await import("./sse");
    sseClient.connect();
    const { useUiStore } = await import("../store/uiStore");
    const port = FakeSharedWorker.instances[0].port;
    port.deliver({ kind: "open" });

    // The server goes away: the worker's EventSource retries and reports each
    // failure to every port, including the one the watchdog reconnects onto.
    for (let elapsed = 0; elapsed < 90_000; elapsed += 3_000) {
      FakeSharedWorker.instances.at(-1)!.port.deliver({ kind: "error" });
      vi.advanceTimersByTime(3_000);
    }

    expect(FakeEventSource.instances).toHaveLength(0);
    FakeSharedWorker.instances.at(-1)!.port.deliver({ kind: "open" });
    expect(useUiStore.getState().connection).toBe("open");
  });

  it("keeps a live shared worker through an initial server outage before first open", async () => {
    FakeSharedWorker.instances = [];
    vi.stubGlobal("SharedWorker", FakeSharedWorker as unknown as typeof SharedWorker);
    const { sseClient } = await import("./sse");
    const { useUiStore } = await import("../store/uiStore");
    sseClient.connect();
    for (let elapsed = 0; elapsed < 90_000; elapsed += 3_000) {
      FakeSharedWorker.instances.at(-1)!.port.deliver({ kind: "error" });
      vi.advanceTimersByTime(3_000);
    }

    expect(FakeEventSource.instances).toHaveLength(0);
    expect(FakeSharedWorker.instances).toHaveLength(4);
    expect(FakeSharedWorker.instances.slice(0, -1).every((worker) => worker.port.closed)).toBe(true);
    FakeSharedWorker.instances.at(-1)!.port.deliver({ kind: "open" });
    expect(useUiStore.getState().connection).toBe("open");
  });

  it("uses Web Notification for hidden tabs when permission is granted", async () => {
    const calls: Array<{ title: string; body?: string; tag?: string }> = [];
    class FakeNotification {
      static permission = "granted";
      static requestPermission = vi.fn();
      constructor(title: string, opts?: NotificationOptions) {
        calls.push({ title, body: opts?.body, tag: opts?.tag });
      }
    }
    Object.defineProperty(document, "visibilityState", { value: "hidden", configurable: true });
    vi.stubGlobal("Notification", FakeNotification as unknown as typeof Notification);

    const { sseClient } = await import("./sse");
    const { queryClient } = await import("./config");
    const { useUiStore } = await import("../store/uiStore");
    queryClient.setQueryData(["config"], {
      notifications: { desktop_enabled: true, muted: { done: false } },
    });
    sseClient.connect();
    FakeEventSource.instances[0].emit("notification", JSON.stringify({
      type: "notification",
      seq: 1,
      ts: 1,
      agent_id: "a_1",
      data: { type: "notification", notification_type: "done", agent_id: "a_1", title: "Atlas finished", body: "done", ts: "2026-06-29T00:00:00Z" },
    }));
    expect(calls).toEqual([{ title: "Atlas finished", body: "done", tag: "a_1" }]);
    expect(useUiStore.getState().toasts).toEqual([]);
  });

  // FS-02.A46: a desktop notification click focuses the tab, opens the
  // agent's conversation through the router, and closes the notification.
  it("opens the agent's conversation when a desktop notification is clicked", async () => {
    const shown: FakeNotification[] = [];
    class FakeNotification {
      static permission = "granted";
      static requestPermission = vi.fn();
      onclick: (() => void) | null = null;
      close = vi.fn();
      constructor() {
        shown.push(this);
      }
    }
    Object.defineProperty(document, "visibilityState", { value: "hidden", configurable: true });
    vi.stubGlobal("Notification", FakeNotification as unknown as typeof Notification);
    const focus = vi.spyOn(window, "focus").mockImplementation(() => {});
    const navigate = vi.fn();

    const { sseClient } = await import("./sse");
    const { queryClient } = await import("./config");
    const { registerConversationNavigator } = await import("../lib/agentConversation");
    registerConversationNavigator(navigate);
    queryClient.setQueryData(["config"], { notifications: { desktop_enabled: true } });
    sseClient.connect();
    FakeEventSource.instances[0].emit("notification", JSON.stringify({
      type: "notification",
      seq: 1,
      ts: 1,
      agent_id: "a 1",
      data: { type: "notification", notification_type: "permission_required", agent_id: "a 1", title: "Needs you", ts: "t" },
    }));
    shown[0].onclick?.();

    expect(focus).toHaveBeenCalled();
    expect(navigate).toHaveBeenCalledWith("/agent/a%201");
    expect(shown[0].close).toHaveBeenCalled();
    registerConversationNavigator(null);
  });
});

// The shared worker is the thing that makes six tabs cost one connection, so
// its port bookkeeping is tested directly: the client only ever sees one port.
class FakeWorkerPort {
  onmessage: ((event: MessageEvent<unknown>) => void) | null = null;
  started = false;
  closed = false;
  // Broadcasts are NOT dropped when closed: a test asserting "no longer
  // receives broadcasts" must fail if the worker still holds the port.
  received: unknown[] = [];
  postMessage(message: unknown) {
    this.received.push(message);
  }
  start() {
    this.started = true;
  }
  close() {
    this.closed = true;
  }
  say(message: unknown) {
    this.onmessage?.({ data: message } as MessageEvent<unknown>);
  }
}

// TS-03.R7 / FS-02.A27: one shared stream, one hydration generation per tab,
// and no tab's arrival or departure disturbing the tabs already attached.
describe("SSE shared worker", () => {
  type ConnectEvent = { ports: FakeWorkerPort[] };
  let attach: (event: ConnectEvent) => void;

  const row = (id: string, extra: Record<string, unknown> = {}) =>
    JSON.stringify({ type: "state_update", seq: 1, ts: 1, agent_id: id, data: { agent_id: id, ...extra } });
  const hydrated = JSON.stringify({ type: "state_update", seq: 9, ts: 9, agent_id: "", data: { hydrated: true } });

  beforeEach(async () => {
    FakeEventSource.instances = [];
    vi.stubGlobal("EventSource", FakeEventSource as unknown as typeof EventSource);
    vi.resetModules();
    await import("./sse-shared-worker");
    attach = (self as unknown as { onconnect: (event: ConnectEvent) => void }).onconnect;
  });

  afterEach(() => {
    delete (self as unknown as { onconnect?: unknown }).onconnect;
    vi.unstubAllGlobals();
    vi.resetModules();
  });

  // Attach a port and drive the shared stream through a full hydration burst.
  function attachHydrated() {
    const port = new FakeWorkerPort();
    attach({ ports: [port] });
    const source = FakeEventSource.instances[0];
    source.onopen?.();
    source.emit("state_update", row("a_one"));
    source.emit("state_update", row("a_two"));
    source.emit("state_update", hydrated);
    return { port, source };
  }

  it("stops broadcasting to a port that says goodbye", () => {
    const first = new FakeWorkerPort();
    const second = new FakeWorkerPort();
    attach({ ports: [first] });
    attach({ ports: [second] });
    const source = FakeEventSource.instances[0];

    first.say({ kind: "bye" });
    expect(first.closed).toBe(true);
    first.received = [];
    second.received = [];
    source.emit("new_message", "{}");

    expect(first.received).toEqual([]);
    expect(second.received).toEqual([{ kind: "event", type: "new_message", data: "{}" }]);
  });

  it("drops the shared stream when the last port leaves and reopens for the next one", () => {
    const port = new FakeWorkerPort();
    attach({ ports: [port] });
    expect(FakeEventSource.instances).toHaveLength(1);

    port.say({ kind: "bye" });
    expect(FakeEventSource.instances[0].closed).toBe(true);

    attach({ ports: [new FakeWorkerPort()] });
    expect(FakeEventSource.instances).toHaveLength(2);
    expect(FakeEventSource.instances[1].closed).toBe(false);
  });

  it("leaves the live stream and the attached tabs untouched when a tab joins", () => {
    const { port: first, source } = attachHydrated();
    first.received = [];

    attach({ ports: [new FakeWorkerPort()] });

    // One stream, still open, and the sitting tab gets no second `open` — which
    // would restart its hydration and refetch every open transcript.
    expect(FakeEventSource.instances).toHaveLength(1);
    expect(source.closed).toBe(false);
    expect(first.received).toEqual([]);

    // Live deltas keep flowing to the tab that was already attached.
    source.emit("new_message", "{}");
    expect(first.received).toEqual([{ kind: "event", type: "new_message", data: "{}" }]);
  });

  it("replays the retained snapshot and hydrated boundary to the joining port alone", () => {
    const { source } = attachHydrated();
    // A later live update replaces the retained row for that agent rather than
    // appending: the snapshot is one row per agent, not a growing log.
    source.emit("state_update", row("a_one", { title: "renamed" }));
    source.emit("state_update", row("a_gone"));
    source.emit("state_update", row("a_gone", { removed: true }));

    const joining = new FakeWorkerPort();
    attach({ ports: [joining] });

    expect(joining.started).toBe(true);
    expect(joining.received).toEqual([
      { kind: "open" },
      { kind: "event", type: "state_update", data: row("a_one", { title: "renamed" }) },
      { kind: "event", type: "state_update", data: row("a_two") },
      { kind: "event", type: "state_update", data: hydrated },
    ]);
  });

  it("re-broadcasts a fresh generation and discards the stale snapshot when the stream reopens", () => {
    const { port: first, source } = attachHydrated();
    first.received = [];

    // The browser's automatic EventSource reconnect: every tab is told, and the
    // retained snapshot from the dead generation must not be replayed after it.
    source.onerror?.();
    source.onopen?.();
    expect(first.received).toEqual([{ kind: "error" }, { kind: "open" }]);

    const joining = new FakeWorkerPort();
    attach({ ports: [joining] });
    expect(joining.received).toEqual([{ kind: "open" }]);
  });
});
