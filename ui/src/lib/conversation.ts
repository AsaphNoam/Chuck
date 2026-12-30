import type { PermissionResolution, QuestionOutcome, QuestionRequest, TranscriptEvent } from "../api/types";

// The one projection from recorded events to rendered conversation, shared by
// desktop and phone (TS-08.R190). It stays pure: nothing here or in its imports
// may reach React, a shell store, the network or the DOM
// (`src/test/importBoundaries.test.ts`). Desktop keeps buffered pushes and
// snapshot reconciliation in its store; the phone keeps window joining.

// The first line of the machine annotation block `runtime.FormatAnnotationBlock`
// writes (`internal/runtime/event.go`). It is the only part of that format the
// client borrows: this module recognizes a self-targeted send's prompt
// by this prefix (FS-13.R23) instead of respelling the block's layout, which
// would drift the moment either side changed. `internal/server` pins the pair by
// reading this constant and asserting the emitted block still starts with it.
export const annotationBlockSentinel = "[Chuck annotations]";

function isAnnotationBlock(text: string) {
  return text.startsWith(annotationBlockSentinel);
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
      ...(event.status_request_id ? { status_request_id: event.status_request_id } : {}),
    };
    return { kind: type, seq: event.seq, ts: event.ts, ...scope, ...(data as Record<string, unknown>), ...fork };
  }
  const { type: _drop, ...rest } = event;
  return { ...rest, kind: type };
}

export function kindOf(event: TranscriptEvent) {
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

export function textOf(event: TranscriptEvent) {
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
  return kindOf(delivery) === "user_text" && !delivery.question_id && !delivery.steer_pending && delivery.seq != null &&
    (delivery.request_id ? delivery.request_id === requestId : delivery.seq > afterSeq && textOf(delivery) === text);
}

export function reconcileUserMessage(events: TranscriptEvent[], event: TranscriptEvent) {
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

// markQuestionResolved folds a question_resolved into its request, keeping the
// submitted (already redacted) answers for the read-only card (FS-03.R126).
export function markQuestionResolved(events: TranscriptEvent[], questionId: string, outcome: string, answers?: unknown) {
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
export function decisionToResolved(decision: unknown): PermissionResolution {
  if (decision === "approve" || decision === "auto_approve") return "approve";
  if (decision === "cancelled") return "cancelled";
  if (decision === "timeout") return "timeout";
  return "deny";
}

export function markResolved(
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
    events[i] = {
      ...candidate, prompt_paired: true, prompt_seq: event.seq, prompt_ts: event.ts,
      prompt_text: textOf(event), prompt_request_id: event.request_id,
      prompt_supplemental: Boolean(event.steered || event.steer_pending || event.supplemental),
    };
    return true;
  }
  return false;
}

export function appendRenderedEvent(events: TranscriptEvent[], event: TranscriptEvent) {
  // Idle answers have one visible home, the question card. The provider
  // prompt carries its exact receipt and question even on a separate page.
  if (kindOf(event) === "user_text" && event.request_id && event.question_id) return;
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
    if (index >= 0 && event.outcome === "accepted") events[index] = { ...events[index], steer_pending: false, steered: true };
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
  if (kindOf(event) === "assistant_text" && last && kindOf(last) === "assistant_text" && last.activity_id === event.activity_id && last.status_request_id === event.status_request_id) {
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
