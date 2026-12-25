import { QUEUED_FOR_ASSIGNMENT_NOTICE } from "../api/client";
import type { TranscriptEvent } from "../api/types";
import { useAgentStore } from "../store/agentStore";
import { useHeldStore } from "../store/heldStore";
import { normalizeEvent, undeliveredQueued } from "./conversation";
import { useTranscriptStore } from "../store/transcriptStore";
import { OUTCOME_TOAST_MS, useUiStore } from "../store/uiStore";
import { invalidateHeldReads } from "./heldMessage";

/** Time a fast handoff has to settle before the desktop notice shows (FS-03.R50). */
export const QUEUED_NOTICE_GRACE_MS = 300;

type Notice = { agentId: string; requestId: string; settle: () => void };

// Desktop queue acknowledgments, keyed by the agent and request that earned
// them. They live outside the composer so leaving the chat neither loses one
// nor lets it outlast its own message (FS-03.R48/R50, INV §8).
const notices = new Map<string, Notice>();

function settleIfDelivered(notice: Notice, events: TranscriptEvent[] | undefined) {
  if (!undeliveredQueued([{ request_id: notice.requestId }], events).length) notice.settle();
}

/** Call once the server accepts the request, before starting the queue read that follows. */
export function trackQueuedNotice(agentId: string, requestId: string) {
  const key = `${agentId}/${requestId}`;
  if (notices.has(key)) return;
  const toastId = `queued-${key}`;
  // Every queue read published from here on started after the acceptance.
  invalidateHeldReads(agentId);
  let queue = useHeldStore.getState().queuedByAgent[agentId];
  let timer = window.setTimeout(() => {
    useUiStore.getState().pushNotice(
      QUEUED_FOR_ASSIGNMENT_NOTICE, useAgentStore.getState().agents[agentId]?.name, agentId, OUTCOME_TOAST_MS, toastId);
    timer = window.setTimeout(() => notice.settle(), OUTCOME_TOAST_MS);
  }, QUEUED_NOTICE_GRACE_MS);
  const stopQueue = useHeldStore.subscribe((state) => {
    const next = state.queuedByAgent[agentId];
    if (!next || next === queue) return;
    queue = next;
    // A list that was cut short cannot show the request left.
    if (!state.queuedMoreByAgent[agentId] && !next.some((item) => item.request_id === requestId)) notice.settle();
  });
  const stopTranscript = useTranscriptStore.subscribe((state, previous) => {
    if (state.byAgent[agentId] !== previous.byAgent[agentId]) settleIfDelivered(notice, state.byAgent[agentId]);
  });
  const notice: Notice = {
    agentId,
    requestId,
    settle: () => {
      window.clearTimeout(timer);
      stopQueue();
      stopTranscript();
      notices.delete(key);
      useUiStore.getState().dismissToast(toastId);
    },
  };
  notices.set(key, notice);
  // The delivery can reach the transcript before the acceptance returns.
  settleIfDelivered(notice, useTranscriptStore.getState().byAgent[agentId]);
}

/** Streamed events also settle notices for chats whose transcript is no longer open. */
export function observeQueuedDelivery(agentId: string, event: TranscriptEvent) {
  for (const notice of notices.values()) {
    if (notice.agentId === agentId) settleIfDelivered(notice, [normalizeEvent(event)]);
  }
}

export function clearQueuedNoticesForTests() {
  for (const notice of notices.values()) notice.settle();
}
