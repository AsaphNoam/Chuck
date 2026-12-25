import { beforeEach, describe, expect, it } from "vitest";
import type { TranscriptEvent } from "../api/types";
import { useTranscriptStore } from "../store/transcriptStore";
import { foldTranscript } from "./conversation";

// TS-08.R190: one projection, three ways to reach it. A recorded trace must
// render the same whether it streamed in, was replayed whole, or was read back
// while part of it was still arriving.
const agent = "a";
beforeEach(() => useTranscriptStore.setState({ byAgent: {}, rawByAgent: {}, pending: {}, settled: {}, appliedSeq: {}, liveQuestions: {} }));

const at = (seq: number, type: string, data: Record<string, unknown> | null = {}): TranscriptEvent => ({ agent_id: agent, seq, type, ts: `t${seq}`, data }) as TranscriptEvent;
const echo = (message_id: string, text: string, echo_after_seq = 0): TranscriptEvent => ({ kind: "user_text", text, message_id, echo_after_seq }) as TranscriptEvent;
const recorded = (events: TranscriptEvent[]) => events.filter((event) => event.seq != null);
const shown = () => useTranscriptStore.getState().byAgent[agent] ?? [];
const reset = () => useTranscriptStore.setState({ byAgent: {}, rawByAgent: {}, appliedSeq: {}, pending: {} });

function live(trace: TranscriptEvent[]) {
  reset();
  for (const event of trace) useTranscriptStore.getState().appendMessage(agent, event);
  return shown();
}

/** The read starts after `start` events arrived and returns the history as of
 *  `end`; everything from `start` on streams in while it is outstanding. */
function buffered(trace: TranscriptEvent[], start: number, end: number) {
  reset();
  const store = useTranscriptStore.getState();
  for (const event of trace.slice(0, start)) store.appendMessage(agent, event);
  store.beginReconciliation(agent);
  for (const event of trace.slice(start)) store.appendMessage(agent, event);
  store.setTranscript(agent, recorded(trace.slice(0, end)));
  store.endReconciliation(agent);
  return shown();
}

const traces: Record<string, TranscriptEvent[]> = {
  "repeated text under different IDs, echo first": [
    echo("r1", "again"), at(1, "user_text", { text: "again", request_id: "r1" }), at(2, "assistant_text", { delta: "One" }),
    echo("r2", "again", 2), at(3, "user_text", { text: "again", request_id: "r2" }), at(4, "assistant_text", { delta: "Two" }), at(5, "turn_end", { stop_reason: "end_turn" }),
  ],
  "repeated text under different IDs, recorded event first": [
    at(1, "user_text", { text: "again", request_id: "r1" }), echo("r1", "again"), at(2, "assistant_text", { delta: "One" }),
    at(3, "user_text", { text: "again", request_id: "r2" }), echo("r2", "again", 2), at(4, "turn_end", { stop_reason: "end_turn" }),
  ],
  "text without request IDs in both echo orders": [
    echo("local-1", "old wire"), at(1, "user_text", { text: "old wire" }), at(2, "turn_end", { stop_reason: "end_turn" }),
    at(3, "user_text", { text: "second" }), echo("local-2", "second", 2), at(4, "assistant_text", { delta: "ok" }),
  ],
  "a tool result and title that arrive after later events": [
    at(1, "tool_call", { tool_call_id: "t1", name: "Read", args: {} }), at(2, "assistant_text", { delta: "Mean" }), at(3, "assistant_text", { delta: "while" }),
    at(4, "tool_call_update", { tool_call_id: "t1", title: "Read a.go", args: { path: "a.go" } }), at(5, "tool_result", { tool_call_id: "t1", output: "done" }),
  ],
  "a Steer that stays pending and is then taken back": [
    at(1, "assistant_text", { delta: "still " }), at(2, "user_text", { text: "redirect", request_id: "s1", steer_pending: true }),
    at(3, "assistant_text", { delta: "working" }), at(4, "steer_resolution", { prompt_seq: 2, outcome: "retracted" }),
  ],
  "a Steer that is confirmed": [
    at(1, "user_text", { text: "redirect", request_id: "s1", steer_pending: true }), at(2, "assistant_text", { delta: "ok" }),
    at(3, "steer_resolution", { prompt_seq: 1, outcome: "accepted" }),
  ],
  "requests and their resolutions": [
    at(1, "permission_request", { tool_call_id: "p1", name: "Bash" }), at(2, "question_request", { question_id: "q1", message: "Pick", fields: [], expires_at: "t" }),
    at(3, "permission_resolved", { tool_call_id: "p1", decision: "timeout" }), at(4, "question_resolved", { question_id: "q1", outcome: "answered", answers: { a: "x" } }),
  ],
  "an annotation batch and the prompt it quiets": [
    at(1, "annotation", { target: { kind: "self" }, annotations: [] }), at(2, "assistant_text", { delta: "busy" }),
    at(3, "user_text", { text: "[Chuck annotations]\n\n1. …", request_id: "n1" }), at(4, "assistant_text", { delta: "done" }),
  ],
};

describe("live, replayed and buffered history render alike", () => {
  it.each(Object.entries(traces))("%s", (_name, trace) => {
    const replayed = foldTranscript(recorded(trace));
    expect(live(trace)).toEqual(replayed);
    for (let start = 0; start <= trace.length; start++) {
      for (let end = 0; end <= trace.length; end++) {
        // A read that ends before events already on screen is not possible: the
        // server captures history after the request starts.
        if (end < start) continue;
        expect(buffered(trace, start, end), `read from ${start} returning ${end}`).toEqual(replayed);
      }
    }
  });

  // A read can pass a prompt whose write is still pending and return its place
  // as an empty marker after the stream has already published the prompt.
  it("keeps a prompt written while the read held only its place", () => {
    const prompt = at(1, "user_text", { text: "go", request_id: "r1" });
    const reply = at(2, "assistant_text", { delta: "on it" });
    const store = useTranscriptStore.getState();
    store.appendMessage(agent, echo("r1", "go"));
    store.beginReconciliation(agent);
    store.appendMessage(agent, prompt);
    store.appendMessage(agent, reply);
    store.setTranscript(agent, [at(1, "steer_resolution", null), reply]);
    expect(shown()).toEqual(foldTranscript([prompt, reply]));
  });

  it("leaves an unsent echo last until its own event is recorded", () => {
    const trace = [at(1, "user_text", { text: "again", request_id: "r1" }), echo("r2", "again", 1)];
    expect(live(trace).map((event) => event.message_id ?? event.request_id)).toEqual(["r1", "r2"]);
    expect(buffered(trace, 0, 1).map((event) => event.message_id ?? event.request_id)).toEqual(["r1", "r2"]);
  });

  it("shows a follow-up answer only on its card and keeps an identical ordinary message", () => {
    const text = 'Answer to your questions:\n[{"question":"Which files?","note":"Only docs"}]';
    const prompt = at(2, "user_text", { request_id: "answer_1", question_id: "q1", text });
    const ordinary = at(4, "user_text", { request_id: "answer_other", text });
    const trace = [
      at(1, "question_request", { question_id: "q1", delivery: "async", message: "Which files?", fields: [] }),
      prompt,
      at(3, "question_resolved", { question_id: "q1", request_id: "answer_1", outcome: "answered", answers: { note: "Only docs" } }),
      ordinary,
    ];
    for (const events of [live(trace), foldTranscript(trace), buffered(trace, 1, 2)]) {
      expect(events.map((event) => event.seq)).toEqual([1, 4]);
      expect(events[0]).toMatchObject({ resolved: "answered", answers: { note: "Only docs" } });
      expect(events[1]).toMatchObject({ request_id: "answer_other", text });
    }
    expect(foldTranscript([prompt, ordinary]).map((event) => event.seq)).toEqual([4]);
  });
});
