import type { AgentState, RuntimeActivity, TranscriptEvent } from "../api/types";
import { openTurnKey } from "../components/chat/turnActivity";
import { useAnnotationStore } from "../store/annotationStore";
import { removeChatDraft } from "../components/chat/drafts";
import { discardAttachmentDraft } from "../components/chat/attachments";
import { useReasoningStore } from "../store/reasoningStore";
import { ownerKey } from "../features/fileTabs/model";
import { fileTabs } from "../features/fileTabs/store";
import { useConnection } from "./connectionStore";

type AgentSnapshot = Record<string, AgentState>;

interface PhoneEventEnvelope {
  agent_id?: string;
  data?: unknown;
  last_message_at?: number;
}

export function beginHydration() {
  // Live reasoning has no seq to recover. Wait until each open window has
  // re-read past what it may have missed (TS-08.R103).
  useReasoningStore.getState().clearAll();
  admitting = false;
}

export function publishSnapshot(agents: AgentSnapshot) {
  useConnection.setState((state) => {
    const transcriptRev = Object.fromEntries(Object.entries(state.transcriptRev).filter(([id]) => agents[id]));
    for (const id of openTranscripts.keys()) {
      transcriptRev[id] = (transcriptRev[id] ?? 0) + 1;
      fenceRev.set(id, transcriptRev[id]);
    }
    const heldRev = Object.fromEntries(Object.entries(state.heldRev).filter(([id]) => agents[id]));
    // A revision committed while disconnected replaces the active view as the
    // live revision event does (TS-03.R91): retained older pages are dropped.
    const revisionEpoch = { ...state.revisionEpoch };
    for (const [id, next] of Object.entries(agents)) {
      const prev = state.agents[id];
      if (prev && (prev.history_revision ?? 0) !== (next.history_revision ?? 0)) revisionEpoch[id] = (revisionEpoch[id] ?? 0) + 1;
    }
    return { agents, transcriptRev, heldRev, revisionEpoch };
  });
  admitting = true;
}

export function onAgentState(envelope: PhoneEventEnvelope | null, hydratingAgents: AgentSnapshot | null) {
  const agent = envelope?.data as AgentState | undefined;
  if (!agent?.agent_id) return;
  if (agent.removed) {
    removeChatDraft(agent.agent_id);
    void discardAttachmentDraft(agent.agent_id).catch(() => undefined);
    fileTabs.dropOwner(ownerKey("conversation", agent.agent_id));
  }
  if (hydratingAgents) {
    if (agent.removed) delete hydratingAgents[agent.agent_id];
    else hydratingAgents[agent.agent_id] = { ...agent, last_message_at: envelope?.last_message_at };
    return;
  }
  // A deleted agent can no longer be an annotation source (FS-13.R16).
  if (agent.removed) useAnnotationStore.getState().discard(agent.agent_id);
  useConnection.setState((state) => {
    const agents = { ...state.agents };
    if (agent.removed) delete agents[agent.agent_id];
    else agents[agent.agent_id] = {
      ...agent,
      last_message_at: agent.archived || agent.interface !== "chat"
        ? undefined
        : envelope?.last_message_at ?? state.agents[agent.agent_id]?.last_message_at,
    };
    if (!agent.removed) return { agents };
    const heldRev = { ...state.heldRev };
    delete heldRev[agent.agent_id];
    return { agents, heldRev };
  });
}

export function onMessageRecency(event: Event) {
  const message = parseEnvelope(event);
  const id = message?.agent_id;
  const at = message?.last_message_at;
  if (!id || at === undefined) return;
  useConnection.setState((state) => {
    const agent = state.agents[id];
    if (!agent || agent.archived || agent.interface !== "chat" || agent.last_message_at === at) return state;
    return { agents: { ...state.agents, [id]: { ...agent, last_message_at: at } } };
  });
}

export function onInputRecoveryChanged(event: Event) {
  const id = parseEnvelope(event)?.agent_id;
  if (!id || !useConnection.getState().agents[id]) return;
  useConnection.setState((state) => ({ heldRev: { ...state.heldRev, [id]: (state.heldRev[id] ?? 0) + 1 } }));
}

export function onNewMessage(event: Event) {
  const message = parseEnvelope(event);
  const id = message?.agent_id;
  if (!id) return;
  const revised = (message?.data as { type?: string } | undefined)?.type === "conversation_revision";
  const at = message?.last_message_at;
  if (revised || at !== undefined) {
    useConnection.setState((state) => {
      const agent = state.agents[id];
      if (!agent) return state;
      const next = revised ? at ?? 0 : Math.max(at ?? 0, agent.last_message_at ?? 0);
      return {
        agents: next === agent.last_message_at ? state.agents : { ...state.agents, [id]: { ...agent, last_message_at: next } },
        revisionEpoch: revised ? { ...state.revisionEpoch, [id]: (state.revisionEpoch[id] ?? 0) + 1 } : state.revisionEpoch,
      };
    });
  }
  if (revised) {
    return;
  }
  queueMessageRefresh(id);
}

// One refresh per agent per fixed window, even during continuous output (TS-13.R29).
let messageTimer: number | undefined;
const pendingMessages = new Set<string>();

export function clearMessageRefresh() {
  window.clearTimeout(messageTimer);
  messageTimer = undefined;
  pendingMessages.clear();
}

function queueMessageRefresh(id: string) {
  if (!useConnection.getState().agents[id]) return;
  pendingMessages.add(id);
  if (messageTimer !== undefined) return;
  messageTimer = window.setTimeout(() => {
    messageTimer = undefined;
    const ids = [...pendingMessages];
    pendingMessages.clear();
    useConnection.setState((state) => {
      const transcriptRev = { ...state.transcriptRev };
      for (const id of ids) {
        if (state.agents[id]) transcriptRev[id] = (transcriptRev[id] ?? 0) + 1;
      }
      return { transcriptRev };
    });
  }, 250);
}

// Open conversations admit live reasoning, as the desktop's open agents do
// (TS-08.R104). Each reads its current folded window on arrival.
// A read returns null unless it holds an exact (not placeholder) window read,
// with the revision that read answered. Leaving the conversation drops its
// thoughts and live choices with it (TS-08.R102).
export interface OpenTranscript {
  events: TranscriptEvent[];
  /** The leading turn's carried key (carryLeadKey). */
  lead: string;
  rev: number;
}

const openTranscripts = new Map<string, () => OpenTranscript | null>();
// The revision each open window must reach after the latest hydration.
const fenceRev = new Map<string, number>();
let admitting = false;

export function watchReasoning(agentId: string, read: () => OpenTranscript | null): () => void {
  openTranscripts.set(agentId, read);
  return () => {
    if (openTranscripts.get(agentId) !== read) return;
    openTranscripts.delete(agentId);
    fenceRev.delete(agentId);
    useReasoningStore.getState().discard(agentId);
  };
}

// The phone's window slides as the conversation grows, so a span anchors after
// the last seq the screen had seen rather than at a list position.
export function admitReasoning(event: Event) {
  const activity = parseEnvelope(event)?.data as RuntimeActivity | undefined;
  const read = activity?.agent_id ? openTranscripts.get(activity.agent_id) : undefined;
  const view = admitting ? read?.() : null;
  if (!activity || !view || view.rev < (fenceRev.get(activity.agent_id) ?? 0)) return;
  const last = [...view.events].reverse().find((item) => typeof item.seq === "number")?.seq ?? 0;
  useReasoningStore.getState().append(activity, Number(last), openTurnKey(view.events, view.lead));
}

export function parseEnvelope(event: Event): PhoneEventEnvelope | null {
  try {
    return JSON.parse((event as MessageEvent<string>).data);
  } catch {
    return null;
  }
}
