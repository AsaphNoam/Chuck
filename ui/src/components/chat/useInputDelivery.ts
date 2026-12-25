import { useEffect, useRef, useState } from "react";
import { QUEUED_FOR_ASSIGNMENT_NOTICE, dispatchPrompt, encodePrompt, getDraftAdmission, steerPrompt, type DraftAdmission, type PromptResult, type SteerResult } from "../../api/client";
import { activateQueueDraftStorage, chatDraftRevision, clearSentChatDraft, discardChatDraft, getChatDraft, republishChatDraft } from "./drafts";
import {
  attachmentErrorForStorage, chatDraftRequestId, clearPendingAttachmentSend,
  persistPendingAttachmentSend, removeAcceptedAttachments, restoreAttachments, restorePendingAttachmentSend,
  newRequestId, subscribePendingSendCleared, type DraftAttachment, type PendingAttachmentSend,
} from "./attachments";
import { renewDraftRequestId } from "./draftIndex";
import { OUTCOME_TOAST_MS, useUiStore } from "../../store/uiStore";
import { trackQueuedNotice } from "../../lib/queuedNotice";
import { interpretSubmissionError, interpretSubmissionReply, needsRecovery, type SubmissionReply } from "./submissionReply";
import { currentQueuedDraft, markQueuedDraft, refreshTrackedSends, reserveQueuedSend, subscribeTrackedSends, trackedSendText, type TrackedSend } from "./queueDraft";

function sameAttachmentSet(left: DraftAttachment[], right: DraftAttachment[]) {
  return left.length === right.length && left.every((file) => right.some((candidate) => candidate.id === file.id));
}

const HELD_NOTICE = "Held — it will be sent when the current turn ends.";

type Projection = {
  beforeSend?: () => number;
  acceptPrompt?: (result: PromptResult, pending: PendingAttachmentSend, beforeSeq: number) => void;
  acceptSteer: (result: SteerResult, heldId?: string) => Promise<void>;
  refreshRecovery: (heldId?: string) => void;
  settled?: () => void;
};

export function useInputDelivery(agentId: string, projection: Projection, view: {
  phone?: boolean;
  clearDraft: () => void;
  setError: (value: string | null) => void;
  setNotice: (value: string | null) => void;
  /** Takes the phone's queued acknowledgment, scoped to its request ID so delivery can settle it. */
  setQueuedNotice?: (requestId: string) => void;
  setAttachmentError: (value: string | null) => void;
}) {
  const [retryState, setRetryState] = useState<{ agentId: string; receipt: PendingAttachmentSend } | null>(null);
  const retry = retryState?.agentId === agentId ? retryState.receipt : null;
  const setRetry = (receipt: PendingAttachmentSend | null) => setRetryState(receipt ? { agentId, receipt } : null);
  const [inFlight, setInFlight] = useState<Record<string, true>>({});
  const active = useRef(new Set<string>());
  const currentAgent = useRef(agentId);
  currentAgent.current = agentId;
  const { setAttachmentError } = view;
  const [trackedSends, setTrackedSends] = useState<TrackedSend[]>([]);
  useEffect(() => subscribeTrackedSends(agentId, setTrackedSends), [agentId]);
  useEffect(() => {
    if (typeof indexedDB !== "undefined") activateQueueDraftStorage(agentId, reason =>
      setAttachmentError(reason instanceof Error ? reason.message : "The chat draft could not be opened."));
  }, [agentId, setAttachmentError]);
  useEffect(() => {
    let current = true;
    let cleared: string | undefined;
    const initialRevision = chatDraftRevision(agentId);
    const unsubscribe = subscribePendingSendCleared(agentId, (requestId) => {
      cleared = requestId;
      setRetryState((previous) => previous?.agentId === agentId && previous.receipt.requestId === requestId ? null : previous);
    });
    void restorePendingAttachmentSend(agentId).then(async (pending) => {
      if (!current || !pending) return;
      const files = await restoreAttachments(agentId);
      if (!current || cleared === pending.requestId || active.current.has(agentId)) return;
      const revision = chatDraftRevision(agentId);
      const sameDraft = getChatDraft(agentId) === pending.text && sameAttachmentSet(pending.files, files) &&
        (!pending.draftRequestId || pending.draftRequestId === chatDraftRequestId(agentId));
      setRetryState({ agentId, receipt: { ...pending, revision: revision === initialRevision && sameDraft ? revision : -1 } });
    }).catch(() => { if (current) setAttachmentError("A previous send could not be restored from browser storage."); });
    return () => { current = false; unsubscribe(); };
  }, [agentId, setAttachmentError]);

  const matchingRetry = (text: string, files: DraftAttachment[]) =>
    retry && retry.text === text && sameAttachmentSet(retry.files, files) &&
      (!retry.draftRequestId || retry.draftRequestId === chatDraftRequestId(agentId)) ? retry : null;

  // Every accepted Send acknowledges a waiting queue here, withdrawn text
  // included. Call it at acceptance: later storage cleanup can be slow.
  const acknowledgeWaiting = ({ disposition }: SubmissionReply, requestId: string) => {
    if (disposition === "queued" && !view.phone) trackQueuedNotice(agentId, requestId);
    if (!view.phone || currentAgent.current !== agentId) return;
    if (disposition === "queued") {
      if (view.setQueuedNotice) view.setQueuedNotice(requestId);
      else view.setNotice(QUEUED_FOR_ASSIGNMENT_NOTICE);
    } else if (disposition === "held") {
      view.setNotice(HELD_NOTICE);
    }
  };

  const deliver = async (text: string, files: DraftAttachment[], steer = false, options: {
    retry?: PendingAttachmentSend;
    held?: { id: string; requestId?: string; revision?: number };
  } = {}) => {
    if (active.current.has(agentId)) {
      view.setNotice("Wait for the current send to finish.");
      return;
    }
    const match = options.held ? null : matchingRetry(text, files);
    if ((options.retry ?? match)?.retryable === false) return;
    const draftRequestId = chatDraftRequestId(agentId);
    const retrying = options.retry ?? (!steer || view.phone ? match : null);
    const pending = retrying ?? {
      text, files, steer,
      requestId: options.held?.requestId || (!options.held && draftRequestId) || crypto.randomUUID(),
      draftRequestId,
      revision: chatDraftRevision(agentId),
    };
    const promoting = !!options.held;
    const hasFiles = pending.files.length > 0;
    const managed = currentQueuedDraft(agentId) && !pending.steer && !retrying;
    let persist = !managed && (hasFiles || !!retrying);
    const ownsView = () => currentAgent.current === agentId;
    const error = (message: string) => { if (ownsView()) view.setError(message); };
    const storageError = (message = attachmentErrorForStorage()) => { if (ownsView()) view.setAttachmentError(message); };
    const beforeSeq = projection.beforeSend?.() ?? 0;
    active.current.add(agentId);
    setInFlight((running) => ({ ...running, [agentId]: true }));
    view.setError(null);
    view.setNotice(null);
    let promptRequest: RequestInit | undefined;
    try {
      if (!pending.steer) promptRequest = encodePrompt(pending.text, pending.files, pending.requestId);
    } catch (reason) {
      error(reason instanceof Error ? reason.message : "The message exceeds the submission limits.");
      active.current.delete(agentId);
      setInFlight(({ [agentId]: _, ...running }) => running);
      return;
    }
    // Steer captures its draft before dispatch. A retry reuses the original
    // mark, since the current text may belong to a newer, identical draft.
    if (!managed && !promoting && !retrying && currentQueuedDraft(agentId)) {
      pending.draftMark = await markQueuedDraft(agentId, pending.text).catch(() => undefined);
    }
    if (!managed && !view.phone && !pending.steer && !persist) view.clearDraft();
    if (persist) {
      setRetry(pending);
      try { await persistPendingAttachmentSend(agentId, pending); } catch { storageError(); }
    }
    const restoreHiddenDraft = () => {
      if (!view.phone && !pending.steer && !persist) republishChatDraft(agentId, pending.text, pending.revision);
    };
    const retainForRecovery = async () => {
      if (!promoting) {
        const receipt = { ...pending, retryable: false };
        if (ownsView()) setRetry(receipt);
        try { await persistPendingAttachmentSend(agentId, receipt); } catch { if (hasFiles) storageError(); }
        restoreHiddenDraft();
      }
      projection.refreshRecovery(options.held?.id);
    };
    try {
      const requestFiles = pending.files.map(({ name, blob }) => ({ name, blob }));
      let prompt: PromptResult | undefined;
      let steered: SteerResult | undefined;
      if (pending.steer) {
        steered = await steerPrompt(agentId, promoting ? "" : pending.text, requestFiles, options.held ? options.held.requestId : pending.requestId, options.held?.id, options.held?.revision);
      } else if (managed) {
        const requestId = newRequestId();
        const prepared = await reserveQueuedSend(agentId, pending.text, pending.files, requestId, pending.requestId);
        if (!prepared) return;
        if (!prepared.request) {
          error("The draft changed. Review the composer before sending.");
          return;
        }
        if (prepared.send) {
          await dispatchTracked(prepared.send, prepared.request);
          return;
        }
        pending.text = prepared.text;
        pending.draftMark = prepared.mark;
        pending.revision = chatDraftRevision(agentId);
        if (hasFiles) {
          persist = true;
          setRetry(pending);
          try { await persistPendingAttachmentSend(agentId, pending); } catch { storageError(); }
        }
        prompt = await dispatchPrompt(agentId, prepared.request);
      } else {
        prompt = await dispatchPrompt(agentId, promptRequest!);
      }
      const reply = interpretSubmissionReply((prompt ?? steered)!, hasFiles);
      const { disposition } = reply;
      if (disposition === "released" || disposition === "unknown") {
        error(disposition === "released"
          ? "This message was released for recovery. Restore it from the conversation before sending again."
          : "Delivery could not be confirmed. Check the conversation for the recovered message.");
        await retainForRecovery();
        return;
      }
      const quotaPending = disposition === "quota_pending";
      if (disposition === "failed" || disposition === "unconfirmed") {
        restoreHiddenDraft();
        error("Delivery could not be confirmed. The draft remains available to retry.");
        return;
      }
      if (prompt && !quotaPending) projection.acceptPrompt?.(prompt, pending, beforeSeq);
      if (prompt && !quotaPending) acknowledgeWaiting(reply, prompt.request_id || pending.requestId);
      if (steered && promoting && disposition === "held") {
        // Refused before it claimed the entry: the message is still queued, so
        // nothing was steered and its pending row must stay.
        if (ownsView()) view.setNotice(HELD_NOTICE);
        projection.refreshRecovery();
        return;
      }
      if (steered) await projection.acceptSteer(steered, options.held?.id);
      // Hydration can change the tab-local revision before a restored retry.
      // Its saved mark still identifies the original submission.
      if (!promoting && (retrying?.draftMark || chatDraftRevision(agentId) === pending.revision)) {
        if (currentQueuedDraft(agentId)) {
          // The shared record decides inside its write whether this Send's
          // draft is still current; the composer follows what it publishes
          // (FS-03.R36/R133, TS-08.R186).
          // A failed cleanup keeps the draft: clearing it unfenced could erase
          // another tab's newer text.
          const cleared = await clearSentChatDraft(agentId, pending.text, pending.draftMark).catch(() => null);
          if (cleared === null) storageError("Message was sent, but the draft could not be cleared. Remove the sent text before sending again.");
        } else {
          discardChatDraft(agentId);
          if (ownsView()) view.clearDraft();
        }
      }
      if (hasFiles) {
        try { await removeAcceptedAttachments(agentId, pending.files.map((file) => file.id)); }
        catch { storageError("Message was accepted, but attachment cleanup could not be saved. Remove any sent files before sending again."); }
      }
      if (ownsView()) {
        if (persist) setRetry(null);
        // Desktop outcomes are brief toasts; the phone, which has no toast
        // surface, keeps its inline notice (FS-03.R50).
        const outcome = (text: string) => view.phone
          ? view.setNotice(text)
          : useUiStore.getState().pushNotice(text, undefined, undefined, OUTCOME_TOAST_MS);
        if (reply.turn) outcome(reply.turn === "steered"
          ? "Delivered into the running turn."
          : "That turn had already ended — sent as a new turn.");
      }
      if (disposition === "queued" || quotaPending) projection.refreshRecovery();
      if (persist) void clearPendingAttachmentSend(agentId, pending.requestId).catch(() =>
        storageError("Message was sent, but its retry receipt could not be cleared from browser storage."));
    } catch (reason) {
      const message = reason instanceof Error && reason.message ? reason.message : view.phone ? String(reason) : "the agent may have stopped";
      const code = (reason as { code?: string } | null)?.code;
      const failure = interpretSubmissionError(reason);
      if (failure === "uncertain") {
        await retainForRecovery();
        error(view.phone ? message : pending.steer
          ? "Steer delivery is uncertain — the message may have reached the agent. Do not retry Steer; use Send deliberately if needed."
          : "Send delivery is uncertain — the message may have reached the agent. Check recovery/history, then use Send deliberately if needed.");
      } else if (persist) {
        if (failure === "refused") {
          if (ownsView()) setRetry(null);
          try { await clearPendingAttachmentSend(agentId, pending.requestId); } catch { storageError(); }
          error(view.phone ? message : `Could not send — ${message}.`);
        } else {
          error(view.phone ? message : `Could not send — ${message}. Your message is still available to retry.`);
        }
      } else if (pending.steer) {
        if (code === "held_changed" && !view.phone) projection.refreshRecovery();
        // The server answered with a refusal, so it holds a failed receipt for
        // this ID; a retry of the unchanged draft must ask the adapter again.
        else if (!promoting && pending.requestId === draftRequestId && typeof (reason as { status?: unknown } | null)?.status === "number") {
          renewDraftRequestId(agentId);
        }
        error(view.phone ? message : `Could not steer — ${message}.`);
      } else if (view.phone || managed) {
        error(message);
      } else if (chatDraftRevision(agentId) === pending.revision) {
        restoreHiddenDraft();
        error(`Failed to send — ${message}. Your message was restored.`);
      }
    } finally {
      active.current.delete(agentId);
      setInFlight(({ [agentId]: _, ...running }) => running);
      projection.settled?.();
    }
  };

  async function dispatchTracked(send: TrackedSend, request = encodePrompt(trackedSendText(send), send.files, send.requestId, true)) {
    let decision: DraftAdmission = "unresolved";
    let message: string | null = null;
    try {
      const response = await dispatchPrompt(agentId, request);
      decision = "accepted";
      const reply = interpretSubmissionReply(response, send.files.length > 0);
      if (needsRecovery(reply)) {
        message = "This message is available in recovery. Check its delivery outcome there.";
      } else if (reply.disposition !== "quota_pending") {
        projection.acceptPrompt?.(response, { ...send, text: trackedSendText(send), steer: false }, projection.beforeSend?.() ?? 0);
        acknowledgeWaiting(reply, response.request_id || send.requestId);
      }
    } catch (reason) {
      decision = await getDraftAdmission(agentId, send.requestId).catch(() => "unresolved");
      if (decision !== "accepted") message = reason instanceof Error ? reason.message : "Could not confirm the previous Send.";
    } finally {
      if (currentAgent.current === agentId) view.setError(message);
      await checkTracked(new Map([[send.requestId, decision]]));
      projection.refreshRecovery();
    }
  }

  async function checkTracked(confirmed?: ReadonlyMap<string, DraftAdmission>) {
    try { await refreshTrackedSends(agentId, confirmed); }
    catch { if (currentAgent.current === agentId) view.setAttachmentError("The Send status could not be saved. Check it again before retrying."); }
  }

  async function retryTracked(send: TrackedSend) {
    if (active.current.has(agentId)) return;
    active.current.add(agentId);
    setInFlight(running => ({ ...running, [agentId]: true }));
    view.setError(null);
    view.setNotice(null);
    try {
      const decision: DraftAdmission = await getDraftAdmission(agentId, send.requestId).catch(() => "unresolved");
      if (decision === "unresolved") await dispatchTracked(send);
      else await checkTracked(new Map([[send.requestId, decision]]));
    }
    finally {
      active.current.delete(agentId);
      setInFlight(({ [agentId]: _, ...running }) => running);
    }
  }

  return { deliver, matchingRetry, retry, sending: agentId in inFlight, trackedSends, checkTracked, retryTracked };
}
