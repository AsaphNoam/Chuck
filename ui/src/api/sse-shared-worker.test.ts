import { afterEach, describe, expect, it, vi } from "vitest";

class WireEventSource {
  static last: WireEventSource | null = null;
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  readyState = 1;
  private listeners: Record<string, Array<(event: MessageEvent<string>) => void>> = {};
  constructor() { WireEventSource.last = this; }
  addEventListener(type: string, cb: (event: MessageEvent<string>) => void) { (this.listeners[type] ??= []).push(cb); }
  emit(type: string, body: unknown) {
    (this.listeners[type] ?? []).forEach((cb) => cb({ data: JSON.stringify(body) } as MessageEvent<string>));
  }
  close() {}
}

function port() {
  const received: Array<{ kind: string; type?: string; data?: string }> = [];
  return { received, onmessage: null, start() {}, close() {}, postMessage(message: { kind: string }) { received.push(message); } };
}

describe("shared stream worker", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.resetModules();
  });

  // STOPPED-RECENCY-1: message time follows the hydration marker, so a tab that joins
  // the shared stream later receives the current value for each agent too.
  it("replays current message recency to a joining tab", async () => {
    vi.stubGlobal("EventSource", WireEventSource as unknown as typeof EventSource);
    await import("./sse-shared-worker");
    const scope = self as unknown as { onconnect: (event: { ports: unknown[] }) => void };
    scope.onconnect({ ports: [port()] });
    const es = WireEventSource.last!;
    es.onopen?.();
    const row = (id: string) => ({ type: "state_update", agent_id: id, data: { agent_id: id, interface: "chat" } });
    es.emit("state_update", row("a_1"));
    es.emit("state_update", row("a_2"));
    es.emit("state_update", row("a_3"));
    es.emit("state_update", { type: "state_update", agent_id: "__hydrated__", data: { hydrated: true } });
    es.emit("message_recency", { type: "message_recency", agent_id: "a_1", data: null, last_message_at: 10, last_user_message: "Fix it" });
    es.emit("message_recency", { type: "message_recency", agent_id: "a_2", data: null, last_message_at: 40, last_user_message: "Old" });
    es.emit("new_message", { type: "new_message", agent_id: "a_1", data: { type: "assistant_text" }, last_message_at: 30 });
    es.emit("new_message", { type: "new_message", agent_id: "a_2", data: { type: "user_text" }, last_message_at: 45, last_user_message: "New" });
    es.emit("new_message", { type: "new_message", agent_id: "a_2", data: { type: "conversation_revision" } });
    es.emit("message_recency", { type: "message_recency", agent_id: "a_3", data: null, last_message_at: 5 });
    es.emit("state_update", { type: "state_update", agent_id: "a_3", data: { agent_id: "a_3", removed: true } });
    // An archived chat's time is dropped, so unarchiving waits for a fresh read.
    es.emit("state_update", row("a_4"));
    es.emit("message_recency", { type: "message_recency", agent_id: "a_4", data: null, last_message_at: 70 });
    es.emit("state_update", { type: "state_update", agent_id: "a_4", data: { agent_id: "a_4", interface: "chat", archived: true } });
    es.emit("state_update", row("a_4"));

    const joined = port();
    scope.onconnect({ ports: [joined] });
    const types = joined.received.map((message) => message.type ?? message.kind);
    const marker = joined.received.findIndex((message) => message.data?.includes('"hydrated":true'));
    const replay = joined.received.filter((message) => message.type === "message_recency")
      .map((message) => JSON.parse(message.data!) as { agent_id: string; last_message_at: number });
    expect(types[0]).toBe("open");
    expect(marker).toBeGreaterThan(0);
    expect(joined.received.findIndex((message) => message.type === "message_recency")).toBeGreaterThan(marker);
    expect(replay).toEqual([{ type: "message_recency", agent_id: "a_1", data: null, last_message_at: 30, last_user_message: "Fix it" }, { type: "message_recency", agent_id: "a_2", data: null, last_message_at: 0, last_user_message: "New" }]);
  });
});
