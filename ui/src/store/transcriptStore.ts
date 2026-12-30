import { create } from "zustand";
import type { PermissionResolution, TranscriptEvent } from "../api/types";
import {
  appendRenderedEvent, decisionToResolved, foldTranscript, kindOf, markQuestionResolved, markResolved,
  normalizeEvent, reconcileUserMessage,
} from "../lib/conversation";

interface TranscriptStoreState {
  byAgent: Record<string, TranscriptEvent[]>;
  rawByAgent: Record<string, TranscriptEvent[]>;
  pending: Record<string, TranscriptEvent | null>;
  /** A full transcript read finished (or failed) for the agent: an absent
   *  event is no longer merely unloaded. */
  settled: Record<string, true>;
  /** Highest sequence already applied per agent, so a streamed event the
   *  transcript read already included is not applied twice (TS-01.R39). */
  appliedSeq: Record<string, number>;
  /** Latest conversation revision whose full transcript has been read back (FS-01.R61). */
  revisionRead: Record<string, number>;
  markRevisionRead: (agentId: string, revision: number) => void;
  settle:(agentId: string) => void;
  appendMessage: (agentId: string, event: TranscriptEvent) => void;
  beginReconciliation: (agentId: string) => void;
  endReconciliation: (agentId: string) => void;
  discardAgent: (agentId: string) => void;
  setTranscript: (agentId: string, events: TranscriptEvent[], liveQuestions?: string[]) => void;
  resolvePermission: (agentId: string, toolCallId: string, decision: "approve" | "deny") => void;
  /** Question ids the runtime still holds, from the last transcript read plus
   *  requests streamed since; absent until a read reports them (TS-03.R97). */
  liveQuestions: Record<string, string[] | undefined>;
  resolveQuestion: (agentId: string, questionId: string, outcome: string, answers?: Record<string, unknown>) => void;
}

export const useTranscriptStore = create<TranscriptStoreState>((set) => ({
  byAgent: {},
  rawByAgent: {},
  pending: {},
  settled: {},
  appliedSeq: {},
  revisionRead: {},
  liveQuestions: {},
  markRevisionRead: (agentId, revision) => set((state) => ({ revisionRead: { ...state.revisionRead, [agentId]: Math.max(revision, state.revisionRead[agentId] ?? 0) } })),
  settle: (agentId) => set((state) => (state.settled[agentId] ? state : { settled: { ...state.settled, [agentId]: true } })),
  appendMessage: (agentId, raw) =>
    set((state) => {
      const event = normalizeEvent(raw);
      const kind = kindOf(event);
      const seq = Number(event.seq ?? 0);
      if (seq > 0 && seq <= (state.appliedSeq[agentId] ?? 0)) return state;
      const appliedSeq = seq > 0 ? { ...state.appliedSeq, [agentId]: seq } : state.appliedSeq;
      // This is a short-lived reconciliation tail, not a second transcript.
      // Mutate its private array in place so a burst received during a fetch is
      // linear rather than copying the growing tail for every delta.
      const rawEvents = state.rawByAgent[agentId];

      // permission_resolved is not rendered on its own; it updates the matching
      // prior permission_request (covers replay of archived/resumed sessions).
      if (kind === "permission_resolved") {
        rawEvents?.push(event);
        const toolCallId = String(event.tool_call_id ?? "");
        const events = markResolved(state.byAgent[agentId] ?? [], toolCallId, decisionToResolved(event.decision));
        return {
          byAgent: { ...state.byAgent, [agentId]: events },
          pending: { ...state.pending, [agentId]: null },
          appliedSeq,
        };
      }

      if (kind === "question_resolved") {
        rawEvents?.push(event);
        const live = state.liveQuestions[agentId];
        return {
          byAgent: { ...state.byAgent, [agentId]: markQuestionResolved(state.byAgent[agentId] ?? [], String(event.question_id ?? ""), String(event.outcome ?? ""), event.answers) },
          liveQuestions: live ? { ...state.liveQuestions, [agentId]: live.filter((id) => id !== event.question_id) } : state.liveQuestions,
          appliedSeq,
        };
      }
      const liveQuestions = kind === "question_request" && state.liveQuestions[agentId]
        ? { ...state.liveQuestions, [agentId]: [...(state.liveQuestions[agentId] ?? []), String(event.question_id ?? "")] }
        : state.liveQuestions;

      const events = [...(state.byAgent[agentId] ?? [])];
      // Pair the composer bubble with its durable runtime event.
      if (reconcileUserMessage(events, event)) {
        if (rawEvents && !reconcileUserMessage(rawEvents, event) && event.seq != null) rawEvents.push(event);
        return { byAgent: { ...state.byAgent, [agentId]: events }, pending: state.pending, appliedSeq };
      }
      // Streamed assistant deltas carry no message_id; merge consecutive
      // assistant_text events into a single bubble on the shared replay/live path.
      appendRenderedEvent(events, event);
      rawEvents?.push(event);
      return {
        byAgent: { ...state.byAgent, [agentId]: events },
        pending: kind === "permission_request" ? { ...state.pending, [agentId]: event } : state.pending,
        appliedSeq,
        liveQuestions,
      };
    }),
  beginReconciliation: (agentId) =>
    set((state) => {
      if (state.rawByAgent[agentId]) return state;
      const optimistic = (state.byAgent[agentId] ?? []).filter((event) => event.seq == null);
      return { rawByAgent: { ...state.rawByAgent, [agentId]: optimistic } };
    }),
  endReconciliation: (agentId) =>
    set((state) => {
      if (!state.rawByAgent[agentId]) return state;
      const rawByAgent = { ...state.rawByAgent };
      delete rawByAgent[agentId];
      return { rawByAgent };
    }),
  discardAgent: (agentId) =>
    set((state) => {
      const byAgent = { ...state.byAgent };
      const rawByAgent = { ...state.rawByAgent };
      const pending = { ...state.pending };
      const settled = { ...state.settled };
      const appliedSeq = { ...state.appliedSeq };
      delete byAgent[agentId];
      delete rawByAgent[agentId];
      delete pending[agentId];
      delete settled[agentId];
      delete appliedSeq[agentId];
      return { byAgent, rawByAgent, pending, settled, appliedSeq };
    }),
  setTranscript: (agentId, events, liveQuestions) =>
    set((state) => {
      const responseMaxSeq = events.reduce((max, event) => Math.max(max, Number(event.seq ?? 0)), 0);
      const delivered = state.rawByAgent[agentId] ?? [];
      const newerDelivered = delivered.filter(
        (event) => event.seq == null || Number(event.seq) > responseMaxSeq,
      );
      // A read can capture a hidden prompt as a sequence placeholder and return
      // after the writing receipt has published that same prompt on the stream.
      const writtenPrompts = new Map(delivered
        .filter((event) => kindOf(event) === "user_text" && event.seq != null && event.request_id)
        .map((event) => [event.seq, event]));
      const snapshot = events.map((event) => (
        kindOf(event) === "steer_resolution" && event.data === null
          ? writtenPrompts.get(event.seq) ?? normalizeEvent(event)
          : normalizeEvent(event)
      ));
      const reconciledRaw = [...snapshot, ...newerDelivered.filter((event) => event.seq != null)];
      const loadedSeq = reconciledRaw.reduce((max, event) => Math.max(max, Number(event.seq ?? 0)), 0);
      let folded = foldTranscript(reconciledRaw);
      for (const echo of newerDelivered) {
        if (echo.seq == null && !reconcileUserMessage(folded, echo)) appendRenderedEvent(folded, echo);
      }
      for (const current of state.byAgent[agentId] ?? []) {
        if (!current.resolved) continue;
        if (kindOf(current) === "permission_request") {
          folded = markResolved(folded, String(current.tool_call_id ?? ""), current.resolved as PermissionResolution);
        } else if (kindOf(current) === "question_request") {
          folded = markQuestionResolved(folded, String(current.question_id ?? ""), String(current.resolved), current.answers);
        }
      }
      // The snapshot's liveness predates events streamed after it: a newer
      // request is live and a newer resolution is not (TS-03.R97, INV §1).
      let live = liveQuestions;
      if (live) {
        const ids = new Set(live);
        for (const event of newerDelivered) {
          if (event.seq == null) continue;
          if (kindOf(event) === "question_request") ids.add(String(event.question_id ?? ""));
          else if (kindOf(event) === "question_resolved") ids.delete(String(event.question_id ?? ""));
        }
        live = [...ids];
      }
      const rawByAgent = { ...state.rawByAgent };
      delete rawByAgent[agentId];
      return {
        byAgent: { ...state.byAgent, [agentId]: folded },
        rawByAgent,
        settled: { ...state.settled, [agentId]: true },
        appliedSeq: { ...state.appliedSeq, [agentId]: loadedSeq },
        liveQuestions: live ? { ...state.liveQuestions, [agentId]: live } : state.liveQuestions,
      };
    }),
  resolveQuestion: (agentId, questionId, outcome, answers) =>
    set((state) => ({
      byAgent: { ...state.byAgent, [agentId]: markQuestionResolved(state.byAgent[agentId] ?? [], questionId, outcome, answers) },
    })),
  resolvePermission: (agentId, toolCallId, decision) =>
    set((state) => {
      const raw = state.rawByAgent[agentId];
      return {
        byAgent: { ...state.byAgent, [agentId]: markResolved(state.byAgent[agentId] ?? [], toolCallId, decision) },
        rawByAgent: raw ? { ...state.rawByAgent, [agentId]: markResolved(raw, toolCallId, decision) } : state.rawByAgent,
        pending: { ...state.pending, [agentId]: null },
      };
    }),
}));
