/// <reference lib="webworker" />

import { nextMessageRecency, nextUserMessage } from "../lib/messageRecency";

type WorkerMessage =
  | { kind: "open" }
  | { kind: "error" }
  | { kind: "event"; type: string; data: string };

type ClientMessage = { kind: "bye" };

const ports = new Set<MessagePort>();
let source: EventSource | null = null;
let opened = false;
// The hydration burst, retained so a joining tab can be caught up on its own
// port. One entry per agent id (rows overwrite, removals delete), so this stays
// the size of the live agent set rather than growing with stream traffic.
const snapshot = new Map<string, string>();
let hydratedRow: string | null = null;
// Message time and the person's last message arrive after the hydration marker,
// so a joining tab needs the current values for each agent too (FS-02.R45/R91).
const recency = new Map<string, { at: number; text?: string }>();

const eventTypes = [
  "state_update",
  "new_message",
  "message_recency",
  "input_recovery_changed",
  "question_actions",
  "runtime_activity",
  "notification",
  "pipeline_update",
  "pipeline_proposal_update",
  "task_update",
  "task_capacity_update",
  "schedule_update",
  "think_tank_update",
  "think_tank_activity",
  "config_source_update",
  "remote_update",
  "ping",
];

function broadcast(message: WorkerMessage) {
  for (const port of ports) port.postMessage(message);
}

function retain(data: string) {
  let envelope: { agent_id?: string | null; data?: { hydrated?: boolean; removed?: boolean; archived?: boolean; interface?: string } };
  try {
    envelope = JSON.parse(data);
  } catch {
    return;
  }
  if (envelope.data?.hydrated) {
    hydratedRow = data;
    return;
  }
  if (!envelope.agent_id) return;
  // An agent that leaves the visible chats loses its message time, as each tab's
  // store drops it; the server sends a fresh read when it returns.
  if (envelope.data?.removed || envelope.data?.archived || envelope.data?.interface !== "chat") recency.delete(envelope.agent_id);
  if (envelope.data?.removed) snapshot.delete(envelope.agent_id);
  else snapshot.set(envelope.agent_id, data);
}

function retainRecency(type: string, data: string) {
  let envelope: { agent_id?: string | null; data?: unknown; last_message_at?: number; last_user_message?: string };
  try {
    envelope = JSON.parse(data);
  } catch {
    return;
  }
  const id = envelope.agent_id;
  if (!id) return;
  const current = recency.get(id);
  const at = nextMessageRecency(type, envelope, current?.at);
  if (at !== undefined) recency.set(id, { at, text: nextUserMessage(type, envelope, current?.text) });
}

function connect() {
  if (source) source.close();
  opened = false;
  snapshot.clear();
  recency.clear();
  hydratedRow = null;
  source = new EventSource("/api/events");
  source.onopen = () => {
    // Every open is a new hydration generation on the wire; the retained
    // snapshot from the previous one is derived state and must not survive it.
    opened = true;
    snapshot.clear();
    recency.clear();
    hydratedRow = null;
    broadcast({ kind: "open" });
  };
  source.onerror = () => {
    opened = false;
    broadcast({ kind: "error" });
  };
  for (const type of eventTypes) {
    source!.addEventListener(type, (event) => {
      const data = (event as MessageEvent<string>).data;
      if (type === "state_update") retain(data);
      else if (type === "message_recency" || type === "new_message") retainRecency(type, data);
      broadcast({ kind: "event", type, data });
    });
  }
}

// Every port added at attach is removed here, on the client's explicit close and
// on unload, and the shared stream it feeds is torn down with the last one
// (INV §4).
function release(port: MessagePort) {
  if (!ports.delete(port)) return;
  port.close();
  if (ports.size > 0) return;
  source?.close();
  source = null;
  opened = false;
  snapshot.clear();
  recency.clear();
  hydratedRow = null;
}

declare const self: SharedWorkerGlobalScope;

self.onconnect = (event) => {
  const port = event.ports[0];
  ports.add(port);
  port.onmessage = (message: MessageEvent<ClientMessage>) => {
    if (message.data?.kind === "bye") release(port);
  };
  port.start();
  // A newcomer missed the hydration burst the live stream already delivered.
  // Replaying it on this port alone catches the newcomer up without restarting
  // the shared stream, which would cost every other tab a full re-hydration and
  // drop deltas for all of them (TS-03.R7). A stream that is gone — or that the
  // browser has stopped retrying — is reopened instead.
  if (!source || source.readyState === 2 /* CLOSED */) {
    connect();
    return;
  }
  if (!opened) return;
  port.postMessage({ kind: "open" });
  for (const row of snapshot.values()) port.postMessage({ kind: "event", type: "state_update", data: row });
  if (!hydratedRow) return;
  port.postMessage({ kind: "event", type: "state_update", data: hydratedRow });
  for (const [agent_id, { at: last_message_at, text: last_user_message }] of recency) {
    port.postMessage({ kind: "event", type: "message_recency", data: JSON.stringify({ type: "message_recency", agent_id, data: null, last_message_at, last_user_message }) });
  }
};

export {};
