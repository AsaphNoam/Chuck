import { agentExists, getTranscript } from "./client";
import { QUERY_KEYS, queryClient } from "./config";
import { REMOTE_QUERY_KEY } from "./remote";
import { PIPELINE_QUERY_KEYS } from "./pipelines";
import { TASK_QUERY_KEYS } from "./tasks";
import { SCHEDULE_QUERY_KEYS } from "./schedules";
import { THINK_TANK_KEYS, noteThinkTankActivity } from "./thinkTanks";
import { thinkTankUpdateSchema } from "../schemas/thinkTank";
import type { Config } from "../schemas/config";
import type { AgentState, BusEvent, NotificationPayload, RuntimeActivity, TranscriptEvent } from "./types";
import { notificationMuteKey } from "./types";
import { pipelineUpdateSchema, type PipelineRunDetail } from "../schemas/pipeline";
import { useAgentStore } from "../store/agentStore";
import { useAnnotationStore } from "../store/annotationStore";
import { useReasoningStore } from "../store/reasoningStore";
import { openTurnKey } from "../components/chat/turnActivity";
import { matchesPromptDelivery } from "../lib/conversation";
import { useTranscriptStore } from "../store/transcriptStore";
import { useUiStore } from "../store/uiStore";
import { removeChatDraft } from "../components/chat/drafts";
import { ownerKey } from "../features/fileTabs/model";
import { fileTabs } from "../features/fileTabs/store";
import { listDrafts, purgeOwnerDrafts, restoreDrafts } from "../features/fileTabs/drafts";
import { notificationAgentId, openAgentConversation } from "../lib/agentConversation";
import { refreshInputQueries } from "../lib/heldMessage";
import { observeQueuedDelivery } from "../lib/queuedNotice";
import { pipelineAttentionText } from "../features/pipelines/pipelineLabels";
import { nextMessageRecency, type RecencyEnvelope } from "../lib/messageRecency";

function parseBusData(raw: string): unknown {
  try {
    return (JSON.parse(raw) as BusEvent<unknown>).data;
  } catch {
    return undefined;
  }
}

class SseClient {
  private es: EventSourceLike | null = null;
  private watchdog: number | null = null;
  private lastPing = Date.now();
  private receivedSharedWorkerMessage = false;
  private opened = false;
  private sharedStreamUnavailable = false;
  /** Snapshot ids of the hydration in progress; null once its marker settles it (INV §16). */
  private hydrationIds: string[] | null = null;
  private openAgents = new Map<string, number>();
  private transcriptHolders = new Map<string, number>();
  private transcriptRequestToken: Record<string, symbol | undefined> = {};
  private lastAgentSeq: Record<string, number> = {};
  /** Open agents whose transcript read finished with no newer read pending. */
  private reconciled = new Set<string>();

  connect() {
    if (this.es) return;
    // Give each fresh connection the full liveness window before the watchdog
    // can reap it; otherwise a stale lastPing from a prior stream would close
    // the new stream before its first ping arrives, looping forever.
    this.lastPing = Date.now();
    this.opened = false;
    this.receivedSharedWorkerMessage = false;
    useUiStore.getState().setConnection("connecting");
    this.es = this.createTransport();
    this.es.onopen = () => {
      this.opened = true;
      useUiStore.getState().setConnection("open");
      // Every (re)open is a hydration/liveness boundary — including the browser's
      // automatic EventSource reconnect, which fires onopen again on the SAME
      // object without going through connect(). The server re-sends a full
      // snapshot + `hydrated` on every connection, so each onopen MUST start a
      // fresh generation and reset all connection-scoped state. Resetting only
      // when `!hydrating` left two bugs on a drop mid-hydration: stale IDs from
      // the partial snapshot were unioned into the next hydrateComplete (deleted
      // agents survived forever), and a stale lastPing let the watchdog reap the
      // freshly-reopened stream before its first ping.
      this.lastPing = Date.now();
      useAgentStore.getState().hydrateBegin();
      this.hydrationIds = [];
      this.lastAgentSeq = {};
      // Live-only reasoning has no seq to recover; a reconnect discards it (TS-03.R44).
      useReasoningStore.getState().clearAll();
      // The open route can outlive its agent. Missing transcripts are represented
      // by ChatPanel's recovery view, not an unhandled reconnect rejection.
      for (const agentId of this.openAgents.keys()) {
        void this.refetchTranscript(agentId).catch(() => undefined);
      }
      // The server also ends an overflowed stream to land here: anything that
      // stream dropped is recovered only by these refetches (TS-03.R9).
      void queryClient.invalidateQueries();
    };
    this.es.onerror = () => useUiStore.getState().setConnection("reconnecting");
    this.es.addEventListener("state_update", (event) => this.onStateUpdate(event as MessageEvent<string>));
    this.es.addEventListener("new_message", (event) => this.onNewMessage(event as MessageEvent<string>));
    this.es.addEventListener("message_recency", (event) => {
      try {
        this.applyRecency("message_recency", JSON.parse((event as MessageEvent<string>).data) as RecencyEnvelope);
      } catch { /* The next history read or message restores it. */ }
    });
    this.es.addEventListener("input_recovery_changed", (event) => {
      try {
        const { agent_id } = JSON.parse((event as MessageEvent<string>).data) as BusEvent<unknown>;
        if (agent_id) void refreshInputQueries(queryClient, agent_id);
      } catch { /* The next authoritative read reconciles the offer. */ }
    });
    this.es.addEventListener("runtime_activity", (event) => this.onRuntimeActivity(event as MessageEvent<string>));
    this.es.addEventListener("notification", (event) => this.onNotification(event as MessageEvent<string>));
    this.es.addEventListener("pipeline_update", (event) => this.onPipelineUpdate(event as MessageEvent<string>));
    this.es.addEventListener("pipeline_proposal_update", () => queryClient.invalidateQueries({ queryKey: PIPELINE_QUERY_KEYS.proposals }));
    // A task_update carries only enough to decide whether to refetch; detail
    // comes back over REST, and a reconnect rehydrates the same way (TS-03.R28).
    this.es.addEventListener("task_update", () => {
      queryClient.invalidateQueries({ queryKey: TASK_QUERY_KEYS.all });
      queryClient.invalidateQueries({ queryKey: PIPELINE_QUERY_KEYS.runDetails });
    });
    this.es.addEventListener("task_capacity_update", () => queryClient.invalidateQueries({ queryKey: TASK_QUERY_KEYS.all }));
    // schedule_update is the same refetch signal for schedules (TS-10.R60).
    this.es.addEventListener("schedule_update", () => queryClient.invalidateQueries({ queryKey: SCHEDULE_QUERY_KEYS.all }));
    // Room events are notifications only: committed room state comes back over
    // REST, and a reconnect refills it the same way (TS-14.R16).
    this.es.addEventListener("think_tank_update", (event) => this.onThinkTankUpdate(event as MessageEvent<string>));
    this.es.addEventListener("think_tank_activity", (event) => this.onThinkTankActivity(event as MessageEvent<string>));
    this.es.addEventListener("config_source_update", () => this.onConfigSourceUpdate());
    // Remote-control state is refetched, never trusted from the event (TS-13.R3).
    this.es.addEventListener("remote_update", () => queryClient.invalidateQueries({ queryKey: REMOTE_QUERY_KEY }));
    this.es.addEventListener("ping", () => {
      this.lastPing = Date.now();
    });
    this.startWatchdog();
  }

  private onThinkTankUpdate(event: MessageEvent<string>) {
    const parsed = thinkTankUpdateSchema.safeParse(parseBusData(event.data));
    queryClient.invalidateQueries({ queryKey: [...THINK_TANK_KEYS.all, "list"] });
    // A committed synthesis or a deleted room changes judge chats' results.
    queryClient.invalidateQueries({ queryKey: [...THINK_TANK_KEYS.all, "results"] });
    if (!parsed.success) {
      queryClient.invalidateQueries({ queryKey: THINK_TANK_KEYS.all });
      return;
    }
    if (parsed.data.deleted) {
      queryClient.removeQueries({ queryKey: THINK_TANK_KEYS.room(parsed.data.room_id) });
      // Room drafts are browser state with no other cleanup boundary (INV §1).
      useAnnotationStore.getState().discard(`room:${parsed.data.room_id}`);
      const owner = ownerKey("room", parsed.data.room_id);
      void restoreDrafts().then(async () => {
        const count = listDrafts(owner).length;
        if (count > 0 && window.location.pathname.includes(encodeURIComponent(parsed.data.room_id))) {
          useUiStore.getState().pushError("Think Tank deleted", `${count} unsaved file edit${count === 1 ? " was" : "s were"} removed with the room.`);
        }
        await purgeOwnerDrafts(owner);
      });
      fileTabs.dropOwner(owner);
      return;
    }
    queryClient.invalidateQueries({ queryKey: THINK_TANK_KEYS.room(parsed.data.room_id) });
  }

  private onThinkTankActivity(event: MessageEvent<string>) {
    const parsed = thinkTankUpdateSchema.safeParse(parseBusData(event.data));
    if (parsed.success) noteThinkTankActivity(queryClient, parsed.data.room_id);
  }

  registerOpenAgent(agentId: string) {
    const count = this.openAgents.get(agentId) ?? 0;
    this.openAgents.set(agentId, count + 1);
    if (count === 0) void this.refetchTranscript(agentId).catch(() => undefined);
    let active = true;
    return () => {
      if (!active) return;
      active = false;
      const next = (this.openAgents.get(agentId) ?? 1) - 1;
      if (next > 0) this.openAgents.set(agentId, next);
      else {
        this.openAgents.delete(agentId);
        this.reconciled.delete(agentId);
        this.releaseTranscript(agentId);
      }
    };
  }

  // A reader that loads its own history (the archive page) holds the agent's
  // transcript without joining live refetch; the last reader of either kind
  // releases it (INV §16).
  holdTranscript(agentId: string) {
    this.transcriptHolders.set(agentId, (this.transcriptHolders.get(agentId) ?? 0) + 1);
    let active = true;
    return () => {
      if (!active) return;
      active = false;
      const next = (this.transcriptHolders.get(agentId) ?? 1) - 1;
      if (next > 0) this.transcriptHolders.set(agentId, next);
      else {
        this.transcriptHolders.delete(agentId);
        this.releaseTranscript(agentId);
      }
    };
  }

  private releaseTranscript(agentId: string) {
    if (this.openAgents.has(agentId) || this.transcriptHolders.has(agentId)) return;
    delete this.transcriptRequestToken[agentId];
    useTranscriptStore.getState().discardAgent(agentId);
    useReasoningStore.getState().discard(agentId);
  }

  // The server snapshots and subscribes atomically, so an agent that exists but
  // was absent from this hydration's snapshot still has its state queued on the
  // stream. Only the server's "no such agent" settles a confirmed launch the
  // snapshot omitted (FS-02.R86).
  private confirmExpectedAgents() {
    const { expected, agents } = useAgentStore.getState();
    for (const id of Object.keys(expected)) {
      if (agents[id]) continue;
      void agentExists(id).then((exists) => {
        if (exists === false && !useAgentStore.getState().agents[id]) useAgentStore.getState().dropExpected(id);
      });
    }
  }

  private onStateUpdate(event: MessageEvent<string>) {
    const envelope = JSON.parse(event.data) as BusEvent<AgentState>;
    if (envelope.data.hydrated) {
      useAgentStore.getState().hydrateComplete(this.hydrationIds ?? []);
      this.hydrationIds = null;
      this.confirmExpectedAgents();
      return;
    }
    if (envelope.agent_id && this.hydrationIds === null) {
      const previous = useAgentStore.getState().agents[envelope.agent_id];
      const running = !envelope.data.removed && envelope.data.running === true;
      if (running !== (previous?.running === true)) {
        queryClient.invalidateQueries({ queryKey: TASK_QUERY_KEYS.all });
      }
    }
    if (envelope.data.removed && envelope.agent_id) {
      useAgentStore.getState().removeAgent(envelope.agent_id);
      // A deleted agent is gone as an annotation source too — the batch endpoint
      // 404s on it — so its pending tray is dropped with the rest of the state
      // derived from that agent (FS-13.R16). Nothing else ever clears it.
      useAnnotationStore.getState().discard(envelope.agent_id);
      fileTabs.dropOwner(ownerKey("conversation", envelope.agent_id));
      useTranscriptStore.getState().discardAgent(envelope.agent_id);
      useReasoningStore.getState().discard(envelope.agent_id);
      removeChatDraft(envelope.agent_id);
      return;
    }
    useAgentStore.getState().applyStateUpdate(envelope.data);
    // An answered prompt leaves no toast asking for it.
    if (envelope.agent_id && envelope.data.state && envelope.data.state !== "waiting_input") useUiStore.getState().dismissAttention(envelope.agent_id);
    if (envelope.agent_id && envelope.data.last_sent_at) {
      const sentAt = envelope.data.last_sent_at;
      window.setTimeout(() => useAgentStore.getState().clearLastSentAt(envelope.agent_id!, sentAt), 2_000);
    }
    if (envelope.agent_id) this.hydrationIds?.push(envelope.agent_id);
  }

  private onNewMessage(event: MessageEvent<string>) {
    const envelope = JSON.parse(event.data) as BusEvent<TranscriptEvent>;
    if (!envelope.agent_id) return;
    const agentId = envelope.agent_id;
    this.applyRecency("new_message", envelope);
    // An edit replaced active history: drop this view and read the whole
    // transcript again, never since a seq (FS-01.R61, TS-03.R91).
    if (envelope.data.type === "conversation_revision" || envelope.data.kind === "conversation_revision") {
      this.onConversationRevision(agentId, envelope.data);
      return;
    }
    const seq = (envelope.data as { seq?: number }).seq ?? 0;
    if (seq > 0) {
      const last = this.lastAgentSeq[agentId] ?? 0;
      this.lastAgentSeq[agentId] = Math.max(last, seq);
      if (this.openAgents.has(agentId)) {
        const store = useTranscriptStore.getState();
        const prompt = envelope.data.data ?? envelope.data;
        const requestId = (prompt as { request_id?: string }).request_id;
        // A JSON transcript read may have passed a hidden claimed prompt.
        // The writing event can then arrive behind that view's cursor.
        const latePrompt = (envelope.data.type ?? envelope.data.kind) === "user_text" && requestId && seq <= (store.appliedSeq[agentId] ?? 0)
          && !(store.byAgent[agentId] ?? []).some(item => item.request_id === requestId && matchesPromptDelivery(item, "", requestId));
        if (latePrompt || last > 0 && seq > last + 1) void this.refetchTranscript(agentId).catch(() => undefined);
      }
    }
    observeQueuedDelivery(agentId, envelope.data);
    useTranscriptStore.getState().updatePreview(agentId, envelope.data);
    if (this.openAgents.has(agentId)) {
      useTranscriptStore.getState().appendMessage(agentId, envelope.data);
    }
  }

  private applyRecency(type: string, envelope: RecencyEnvelope) {
    if (!envelope.agent_id) return;
    const store = useAgentStore.getState();
    const at = nextMessageRecency(type, envelope, store.agents[envelope.agent_id]?.last_message_at);
    if (at !== undefined) store.setMessageRecency(envelope.agent_id, at);
  }

  private onConversationRevision(agentId: string, event: TranscriptEvent) {
    const data = (event.data ?? event) as { revision?: number };
    delete this.lastAgentSeq[agentId];
    if (!this.openAgents.has(agentId)) return;
    useTranscriptStore.getState().discardAgent(agentId);
    void this.refetchTranscript(agentId)
      .then(() => useTranscriptStore.getState().markRevisionRead(agentId, Number(data.revision ?? 0)))
      .catch((err) => useUiStore.getState().pushError("Could not reload the edited conversation", err instanceof Error ? err.message : String(err)));
  }

  // Live-only reasoning streams into its own memory-only store, anchored at the
  // open transcript's current rendered length (FS-03.R57). Until the transcript
  // read settles, that length and its turn are unproven, so the delta is
  // dropped rather than guessed into history (TS-08.R103).
  private onRuntimeActivity(event: MessageEvent<string>) {
    const envelope = JSON.parse(event.data) as BusEvent<RuntimeActivity>;
    const activity = envelope.data;
    if (!activity?.agent_id || !this.reconciled.has(activity.agent_id)) return;
    const events = useTranscriptStore.getState().byAgent[activity.agent_id] ?? [];
    useReasoningStore.getState().append(activity, events.length, openTurnKey(events));
  }

  // A federation source changed on disk (or was refreshed/bound): invalidate the
  // project-scoped config-source queries so the Settings panel re-fetches the
  // effective view, health and inventory. Invalidating the prefix key covers
  // every project's query.
  private onConfigSourceUpdate() {
    queryClient.invalidateQueries({ queryKey: ["config-sources"] });
  }

  private onNotification(event: MessageEvent<string>) {
    const envelope = JSON.parse(event.data) as BusEvent<NotificationPayload>;
    const received = envelope.data;
    const notification = received.notification_type === "pipeline_needs_attention" && received.body
      ? { ...received, body: pipelineAttentionText(received.body) }
      : received;
    this.discoverUnsavedPermission(notification);
    const cfg = queryClient.getQueryData<Config>(QUERY_KEYS.config);
    if (cfg?.notifications?.muted?.[notificationMuteKey(notification.notification_type)]) return;

    const canDesktop =
      cfg?.notifications?.desktop_enabled !== false &&
      typeof document !== "undefined" &&
      document.visibilityState === "hidden" &&
      "Notification" in window &&
      Notification.permission === "granted";
    if (canDesktop) {
      const desktop = new Notification(notification.title, { body: notification.body, tag: notification.agent_id });
      const agentId = notificationAgentId(notification);
      if (agentId) {
        desktop.onclick = () => {
          window.focus();
          openAgentConversation(agentId);
          desktop.close();
        };
      }
      return;
    }
    useUiStore.getState().pushToast(notification);
  }

  // A permission notification with no loaded request means its record did not
  // commit; the transcript read carries it beside history, so an open
  // conversation re-reads to show its approval controls (FS-03.R99).
  private discoverUnsavedPermission(notification: NotificationPayload) {
    if (notification.notification_type !== "permission_required") return;
    const agentId = notification.agent_id;
    if (!agentId || !this.openAgents.has(agentId)) return;
    const toolCallId = String(notification.detail?.tool_call_id ?? "");
    const loaded = (useTranscriptStore.getState().byAgent[agentId] ?? []).some(
      (event) => (event.kind ?? event.type) === "permission_request" && String(event.tool_call_id ?? "") === toolCallId,
    );
    if (!loaded) void this.refetchTranscript(agentId).catch(() => undefined);
  }

  private onPipelineUpdate(event: MessageEvent<string>) {
    const envelope = JSON.parse(event.data) as BusEvent<unknown>;
    const update = pipelineUpdateSchema.parse(envelope.data);
    const key = PIPELINE_QUERY_KEYS.run(update.run_id);
    const cached = queryClient.getQueryData<PipelineRunDetail>(key);
    const attentionChanged = cached?.run.revision === update.revision
      && cached.run.attention_reason !== undefined
      && cached.run.attention_reason !== update.attention_reason;
    if (!cached || cached.run.revision < update.revision || attentionChanged) {
      queryClient.invalidateQueries({ queryKey: key });
    }
    queryClient.invalidateQueries({ queryKey: PIPELINE_QUERY_KEYS.runs });
    // Workspace state (removal, dirty/unknown) changes without a run revision,
    // so every pipeline update refetches the open workspace views (TS-09.R65).
    queryClient.invalidateQueries({ queryKey: PIPELINE_QUERY_KEYS.workspaces });
  }

  // The shared worker is preferred, but SharedWorker EXISTING is not proof that
  // it WORKS here: a browser can expose it and still refuse a module worker, and
  // a stale or missing worker asset fails asynchronously. Both must reach the
  // direct stream that already sits here, or the tab shows no live data at all
  // with nothing to explain it (INV §6/§8/§12).
  private createTransport(): EventSourceLike {
    if (this.sharedStreamUnavailable || typeof SharedWorker === "undefined") {
      return new EventSource("/api/events");
    }
    try {
      return new SharedWorkerEventSource(
        () => this.useDirectStream(),
        () => { this.receivedSharedWorkerMessage = true; },
      );
    } catch {
      this.sharedStreamUnavailable = true;
      return new EventSource("/api/events");
    }
  }

  // Demote the transport for the rest of the session and reconnect directly.
  // Idempotent: the load error and the never-opened watchdog can both fire.
  private useDirectStream() {
    if (this.sharedStreamUnavailable) return;
    this.sharedStreamUnavailable = true;
    this.es?.close();
    this.es = null;
    useUiStore.getState().setConnection("reconnecting");
    this.connect();
  }

  private startWatchdog() {
    if (this.watchdog) window.clearInterval(this.watchdog);
    this.watchdog = window.setInterval(() => {
      if (Date.now() - this.lastPing <= 25_000) return;
      // A worker that sends nothing before its stream opens is a broken
      // transport. A port message proves it is alive, even if its EventSource
      // is retrying through a server outage.
      if (!this.opened && !this.receivedSharedWorkerMessage && !this.sharedStreamUnavailable) {
        this.useDirectStream();
        return;
      }
      this.es?.close();
      this.es = null;
      useUiStore.getState().setConnection("down");
      this.connect();
    }, 5_000);
  }

  /** Read back a conflict only while a transcript reader owns this agent. */
  async refreshTranscript(agentId: string) {
    if (this.openAgents.has(agentId)) return this.refetchTranscript(agentId);
    if (!this.transcriptHolders.has(agentId)) return;
    const token = Symbol();
    this.transcriptRequestToken[agentId] = token;
    const transcript = await getTranscript(agentId);
    if (this.transcriptRequestToken[agentId] !== token || !this.transcriptHolders.has(agentId)) return;
    useTranscriptStore.getState().setTranscript(agentId, transcript.events, (transcript.pending_questions ?? []).map((question) => question.question_id));
  }

  private async refetchTranscript(agentId: string) {
    const token = Symbol();
    this.transcriptRequestToken[agentId] = token;
    this.reconciled.delete(agentId);
    useTranscriptStore.getState().beginReconciliation(agentId);
    try {
      const transcript = await getTranscript(agentId);
      if (this.transcriptRequestToken[agentId] !== token || !this.openAgents.has(agentId)) return;
      // An unsaved live request renders after history so its prompt stays
      // approvable; one whose record did land is not shown twice (TS-03.R73).
      const seqs = new Set(transcript.events.map((event) => event.seq));
      const held = (transcript.unretained_permissions ?? []).filter((event) => !seqs.has(event.seq));
      // A question the runtime no longer holds and that has no resolution folds
      // as Cancelled (TS-03.R97); the read reports which are still live.
      useTranscriptStore.getState().setTranscript(transcript.agent_id, [...transcript.events, ...held],
        (transcript.pending_questions ?? []).map((question) => question.question_id));
      this.reconciled.add(agentId);
    } catch (err) {
      if (this.transcriptRequestToken[agentId] === token && this.openAgents.has(agentId)) {
        useTranscriptStore.getState().settle(agentId);
      }
      throw err;
    } finally {
      if (this.transcriptRequestToken[agentId] === token) {
        useTranscriptStore.getState().endReconciliation(agentId);
      }
    }
  }
}

interface EventSourceLike {
  onopen: ((event: Event) => unknown) | null;
  onerror: ((event: Event) => unknown) | null;
  addEventListener(type: string, listener: (event: MessageEvent<string>) => void): void;
  close(): void;
}

type SharedWorkerMessage =
  | { kind: "open" }
  | { kind: "error" }
  | { kind: "event"; type: string; data: string };

class SharedWorkerEventSource implements EventSourceLike {
  onopen: ((event: Event) => unknown) | null = null;
  onerror: ((event: Event) => unknown) | null = null;
  private readonly listeners = new Map<string, Set<(event: MessageEvent<string>) => void>>();
  private readonly port: MessagePort;
  private closed = false;
  // A closed tab never reaches close(), and the worker cannot detect a dead
  // port, so the unload path is wired too. `persisted` restores keep the port:
  // that page is still live and the watchdog owns its recovery.
  private readonly onPageHide = (event: PageTransitionEvent) => {
    if (!event.persisted) this.close();
  };

  constructor(onTransportFailure: () => void, private readonly onMessage: () => void) {
    const worker = new SharedWorker(new URL("./sse-shared-worker.ts", import.meta.url), {
      name: "chuck-events",
      type: "module",
    });
    // An `error` on the SharedWorker itself means its script never loaded or
    // never evaluated. No port message can follow, so nothing else would ever
    // notice: neither onopen nor onerror on this object can fire.
    worker.onerror = () => onTransportFailure();
    this.port = worker.port;
    this.port.onmessage = (event: MessageEvent<SharedWorkerMessage>) => this.receive(event.data);
    this.port.start();
    window.addEventListener("pagehide", this.onPageHide);
  }

  addEventListener(type: string, callback: (event: MessageEvent<string>) => void) {
    let listeners = this.listeners.get(type);
    if (!listeners) this.listeners.set(type, (listeners = new Set()));
    listeners.add(callback);
  }

  // Every reconnect mints a new port (the watchdog closes this object and
  // connect() builds another), so the worker only stops accumulating ports —
  // and only ever drops the shared stream — if each one says goodbye on the way
  // out (INV §4).
  close() {
    if (this.closed) return;
    this.closed = true;
    window.removeEventListener("pagehide", this.onPageHide);
    this.port.postMessage({ kind: "bye" });
    this.port.close();
  }

  private receive(message: SharedWorkerMessage) {
    this.onMessage();
    if (message.kind === "open") {
      this.onopen?.(new Event("open"));
      return;
    }
    if (message.kind === "error") {
      this.onerror?.(new Event("error"));
      return;
    }
    const event = new MessageEvent(message.type, { data: message.data });
    for (const listener of this.listeners.get(message.type) ?? []) {
      listener(event);
    }
  }
}

export const sseClient = new SseClient();
