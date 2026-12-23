import { create } from "zustand";
import type { PermissionResolution, QuestionOutcome, QuestionRequest, TranscriptEvent } from "../api/types";
import { isAnnotationBlock } from "../lib/annotations";

interface TranscriptStoreState {
  byAgent: Record<string, TranscriptEvent[]>;
  rawByAgent: Record<string, TranscriptEvent[]>;
  pending: Record<string, TranscriptEvent | null>;
  previewByAgent: Record<string, string>;
  previewTrailingByAgent: Record<string, string>;
  previewKindByAgent: Record<string, string | undefined>;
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
  updatePreview: (agentId: string, event: TranscriptEvent) => void;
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

// normalizeEvent flattens the raw runtime wire shape ({type, data:{...}}) into the
// render-ready shape ({kind, ...payload}). Events authored locally (Composer's
// user message, unit tests) already use `kind` with fields at the top level and
// pass through unchanged — making this idempotent.
export function normalizeEvent(event: TranscriptEvent): TranscriptEvent {
  if (event.kind && event.type === undefined) return event;
  const type = (event.type ?? event.kind) as string | undefined;
  const data = event.data;
  if (data && typeof data === "object") {
    const scope = event.activity_id ? { activity_id: event.activity_id, parent_activity_id: event.parent_activity_id } : {};
    // A turn end's server-computed fork affordance and decoded outcome ride beside
    // its data (TS-03.R86, TS-01.R42).
    const fork = {
      ...(event.fork ? { fork: event.fork } : {}),
      ...(event.point ? { point: event.point } : {}),
      ...(event.fork_target ? { fork_target: event.fork_target } : {}),
      ...(event.outcome ? { outcome: event.outcome } : {}),
    };
    return { kind: type, seq: event.seq, ts: event.ts, ...scope, ...(data as Record<string, unknown>), ...fork };
  }
  const { type: _drop, ...rest } = event;
  return { ...rest, kind: type };
}

function kindOf(event: TranscriptEvent) {
  return event.kind ?? event.type;
}

function promptDeliveryEvent(event: TranscriptEvent): TranscriptEvent {
  if (kindOf(event) !== "annotation" || !event.prompt_paired) return event;
  return {
    kind: "user_text",
    seq: typeof event.prompt_seq === "number" ? event.prompt_seq : undefined,
    text: String(event.prompt_text ?? ""),
    request_id: typeof event.prompt_request_id === "string" ? event.prompt_request_id : undefined,
  };
}

// Queued assignment input leaves the tail once history holds the sequenced
// user_text carrying its own request ID, whichever of the prompt snapshot and
// that event arrived first (FS-03.R48/R118).
export function undeliveredQueued<T extends { request_id: string }>(queued: T[], events: TranscriptEvent[] | undefined): T[] {
  if (!queued.length || !events?.length) return queued;
  const sent = new Set<string>();
  for (const event of events) {
    const delivery = promptDeliveryEvent(event);
    if (kindOf(delivery) === "user_text" && !delivery.steer_pending && delivery.seq != null && delivery.request_id) sent.add(delivery.request_id);
  }
  return queued.some((item) => sent.has(item.request_id)) ? queued.filter((item) => !sent.has(item.request_id)) : queued;
}

function textOf(event: TranscriptEvent) {
  return event.text ?? event.delta ?? "";
}

// Reconcile the two possible arrival orders for a submitted user message. The
// composer and SSE stream both use appendMessage, so whichever arrives second
// finds its opposite form here: the durable event replaces an optimistic one,
// while an optimistic event is suppressed when the durable event already won.
// A completed turn only limits the legacy text match.
export function matchesPromptDelivery(
  event: TranscriptEvent, text: string, requestId: string | undefined, afterSeq = 0,
): boolean {
  const delivery = promptDeliveryEvent(event);
  return kindOf(delivery) === "user_text" && !delivery.steer_pending && delivery.seq != null &&
    (delivery.request_id ? delivery.request_id === requestId : delivery.seq > afterSeq && textOf(delivery) === text);
}

function reconcileUserMessage(events: TranscriptEvent[], event: TranscriptEvent) {
  if (kindOf(event) !== "user_text") return false;
  // A replayed acknowledgment repeats its request ID; one request is one echo,
  // live and on refetch, while identical text under another ID stays distinct.
  if (event.seq == null && event.message_id &&
      events.some((candidate) => candidate.seq == null && kindOf(candidate) === "user_text" && candidate.message_id === event.message_id)) {
    return true;
  }
  let withinTurn = true;
  let matchedIndex = -1;
  for (let i = events.length - 1; i >= 0; i--) {
    const candidate = events[i];
    if (kindOf(candidate) === "turn_end") withinTurn = false;
    if (kindOf(candidate) !== "user_text") continue;
    if ((candidate.seq == null) === (event.seq == null)) continue;
    const [delivery, echo] = event.seq != null ? [event, candidate] : [candidate, event];
    if (!delivery.request_id && (!withinTurn || matchedIndex !== -1)) continue;
    if (!matchesPromptDelivery(delivery, textOf(echo), echo.message_id, echo.echo_after_seq)) continue;
    matchedIndex = i;
    if (delivery.request_id || event.seq != null) break;
  }
  if (matchedIndex === -1) return false;
  if (event.seq != null) {
    events.splice(matchedIndex, 1);
    events.push(event);
  }
  return true;
}

// clipPreview keeps the last `n` Unicode code points of `s` — the same end and
// the same code-point-safe boundary as the server's lastAssistantPreview
// (internal/server/reconcile.go), so a card shows the same tail whether it
// arrived live or through a reload/reconcile sweep (INV §2). A plain
// `.slice(-n)` operates on UTF-16 code units and can split a surrogate pair at
// the boundary, rendering a replacement character.
function clipPreview(s: string, n: number): string {
  const codePoints = Array.from(s);
  if (codePoints.length <= n) return s;
  return codePoints.slice(-n).join("");
}

// markQuestionResolved folds a question_resolved into its request, keeping the
// submitted (already redacted) answers for the read-only card (FS-03.R126).
function markQuestionResolved(events: TranscriptEvent[], questionId: string, outcome: string, answers?: unknown) {
  const next = [...events];
  for (let i = next.length - 1; i >= 0; i--) {
    if (kindOf(next[i]) === "question_request" && String(next[i].question_id ?? "") === questionId) {
      next[i] = { ...next[i], resolved: outcome as QuestionOutcome, answers };
      break;
    }
  }
  return next;
}

// Preserve every user-visible outcome while grouping automatic approval with
// explicit approval. Unknown legacy values retain the conservative Denied state.
function decisionToResolved(decision: unknown): PermissionResolution {
  if (decision === "approve" || decision === "auto_approve") return "approve";
  if (decision === "cancelled") return "cancelled";
  if (decision === "timeout") return "timeout";
  return "deny";
}

function markResolved(
  events: TranscriptEvent[],
  toolCallId: string,
  resolved: PermissionResolution,
) {
  const next = [...events];
  for (let i = next.length - 1; i >= 0; i--) {
    const event = next[i];
    if (kindOf(event) === "permission_request" && String(event.tool_call_id ?? "") === toolCallId) {
      next[i] = { ...event, resolved };
      break;
    }
  }
  return next;
}

// A send to the current agent starts an ordinary prompt turn whose text is the
// machine annotation block, so the transcript would show the same excerpts and
// instructions twice: once as the annotation card, once as a wall of generated
// prose the person never typed. Drop that one duplicate (FS-13.R23).
//
// The `self` target keeps a message typed after assigning a batch to *another*
// agent visible. Matching the block's first line rather than its whole layout keeps
// this the only thing the client borrows from the Go writer.
//
// A batch queued behind a running turn or steered into it lands later than the
// next event (FS-13.R37), so the block pairs with the nearest earlier self
// annotation not yet paired; pairing marks that rendered card so each card
// quiets exactly one prompt.
function suppressedAnnotationPrompt(events: TranscriptEvent[], event: TranscriptEvent) {
  if (kindOf(event) !== "user_text" || !isAnnotationBlock(textOf(event))) return false;
  for (let i = events.length - 1; i >= 0; i--) {
    const candidate = events[i];
    if (kindOf(candidate) !== "annotation" || candidate.prompt_paired) continue;
    if ((candidate.target as { kind?: string } | undefined)?.kind !== "self") continue;
    // prompt_seq lets the held-message tail see a quieted delivery.
    events[i] = { ...candidate, prompt_paired: true, prompt_seq: event.seq, prompt_text: textOf(event), prompt_request_id: event.request_id };
    return true;
  }
  return false;
}

function appendRenderedEvent(events: TranscriptEvent[], event: TranscriptEvent) {
  if (kindOf(event) === "steer_resolution") {
    const index = events.findIndex((candidate) => candidate.seq === event.prompt_seq && candidate.steer_pending);
    if (index >= 0 && event.outcome === "retracted") {
      events.splice(index, 1);
      const previous = events[index - 1];
      const next = events[index];
      if (previous && next && kindOf(previous) === "assistant_text" && kindOf(next) === "assistant_text") {
        const replies = [previous];
        appendRenderedEvent(replies, next);
        events.splice(index - 1, 2, ...replies);
      }
    }
    if (index >= 0 && event.outcome === "accepted") events[index] = { ...events[index], steer_pending: false };
    return;
  }
  if (kindOf(event) === "assistant_text" && event.seq != null && !event.search_sources) {
    event = { ...event, search_sources: [{ seq: event.seq, start: 0, end: String(textOf(event)).length }] };
  }
  // Display-only: the caller still records the event in rawByAgent, the
  // endpoint still returns it, and the agent still received the block verbatim.
  // Because the decision is made here, on the seam replay and live append share,
  // transcripts recorded before this shipped are quieted the same way.
  if (suppressedAnnotationPrompt(events, event)) return;
  // A call's later input and title update its tool_call row; the update never
  // renders alone, and one without a loaded call is dropped (TS-04.R98).
  if (kindOf(event) === "tool_call_update") {
    const id = String(event.tool_call_id ?? "");
    for (let i = events.length - 1; i >= 0; i--) {
      if (kindOf(events[i]) !== "tool_call" || String(events[i].tool_call_id ?? "") !== id) continue;
      const args = event.args != null && typeof event.args === "object" && Object.keys(event.args).length > 0 ? event.args : events[i].args;
      events[i] = { ...events[i], args, title: event.title || events[i].title };
      break;
    }
    return;
  }
  const last = events[events.length - 1];
  // A native child's text is its own passage, never merged into the root's.
  if (kindOf(event) === "assistant_text" && last && kindOf(last) === "assistant_text" && last.activity_id === event.activity_id) {
    const previousSources = (last.search_sources ?? (last.seq == null ? [] : [{ seq: last.seq, start: 0, end: String(textOf(last)).length }])) as Array<{ seq: number; start: number; end: number }>;
    const nextSources = (event.search_sources ?? []) as Array<{ seq: number; start: number; end: number }>;
    events[events.length - 1] = {
      ...last,
      kind: "assistant_text",
      text: `${textOf(last)}${textOf(event)}`,
      ...(previousSources.length || nextSources.length ? { search_sources: [
        ...previousSources,
        ...nextSources.map((source) => ({ ...source, start: source.start + String(textOf(last)).length, end: source.end + String(textOf(last)).length })),
      ] } : {}),
    };
    return;
  }
  events.push(event);
}

// foldTranscript normalizes a full event list, coalesces consecutive assistant
// deltas, and folds each permission_resolved into its matching prior request.
// Live append folds incrementally; REST refetch/archive replay must preserve the
// same rendered message boundaries and resolved permission state.
//
// A bounded window can hold a resolution whose request fell before it. When the
// reader already showed that request as pending (`known`), the resolution keeps
// its outcome at its own position instead of being dropped (FS-20.R63).
export function foldTranscript(raw: TranscriptEvent[] | null | undefined, known?: ReadonlyMap<string, QuestionRequest>): TranscriptEvent[] {
  const out: TranscriptEvent[] = [];
  for (const r of raw ?? []) {
    const event = normalizeEvent(r);
    if (kindOf(event) === "question_resolved") {
      const id = String(event.question_id ?? "");
      const request = known?.get(id);
      if (request && !out.some((candidate) => kindOf(candidate) === "question_request" && String(candidate.question_id ?? "") === id)) {
        out.push({ ...request, kind: "question_request", seq: event.seq, ts: event.ts, resolved: event.outcome as QuestionOutcome, answers: event.answers });
        continue;
      }
      const folded = markQuestionResolved(out, id, String(event.outcome ?? ""), event.answers);
      out.splice(0, out.length, ...folded);
      continue;
    }
    if (kindOf(event) === "permission_resolved") {
      const toolCallId = String(event.tool_call_id ?? "");
      for (let i = out.length - 1; i >= 0; i--) {
        if (kindOf(out[i]) === "permission_request" && String(out[i].tool_call_id ?? "") === toolCallId) {
          out[i] = { ...out[i], resolved: decisionToResolved(event.decision) };
          break;
        }
      }
      continue;
    }
    appendRenderedEvent(out, event);
  }
  return out;
}

export const useTranscriptStore = create<TranscriptStoreState>((set) => ({
  byAgent: {},
  rawByAgent: {},
  pending: {},
  previewByAgent: {},
  previewTrailingByAgent: {},
  previewKindByAgent: {},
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
  updatePreview: (agentId, raw) =>
    set((state) => {
      const event = normalizeEvent(raw);
      // A native child's activity is not the agent's reply (FS-03.R58), matching
      // the server's lastAssistantPreview.
      if (event.activity_id) return state;
      const kind = kindOf(event);
      // A runtime notice is advisory, not a reply, and must not split one (FS-03.R68).
      if (kind === "notice" || kind === "steer_resolution") return state;
      const nextKinds = { ...state.previewKindByAgent, [agentId]: kind };
      if (kind !== "assistant_text") return { previewKindByAgent: nextKinds };
      const delta = String(textOf(event));
      const continuing = state.previewKindByAgent[agentId] === "assistant_text";
      const prior = continuing ? (state.previewByAgent[agentId] ?? "") + (state.previewTrailingByAgent[agentId] ?? "") : "";
      const joined = (prior + delta).trimStart();
      const trimmed = joined.trimEnd();
      const preview = !delta.trim() && continuing ? state.previewByAgent[agentId] ?? "" : clipPreview(trimmed, 120);
      return {
        previewByAgent: { ...state.previewByAgent, [agentId]: preview },
        previewTrailingByAgent: { ...state.previewTrailingByAgent, [agentId]: clipPreview(joined.slice(trimmed.length), 120) },
        previewKindByAgent: nextKinds,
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
      let preview = "";
      let trailing = "";
      // Notices never enter the preview, matching updatePreview (FS-03.R68).
      const replies = folded.filter((event) => kindOf(event) !== "notice");
      const lastReply = replies[replies.length - 1];
      for (let i = folded.length - 1; i >= 0; i--) {
        if (kindOf(folded[i]) === "assistant_text") {
          const reply = String(textOf(folded[i])).trimStart();
          const trimmed = reply.trimEnd();
          preview = clipPreview(trimmed, 120);
          trailing = clipPreview(reply.slice(trimmed.length), 120);
          break;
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
        previewByAgent: { ...state.previewByAgent, [agentId]: preview },
        previewTrailingByAgent: { ...state.previewTrailingByAgent, [agentId]: trailing },
        previewKindByAgent: { ...state.previewKindByAgent, [agentId]: kindOf(lastReply ?? {}) },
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
