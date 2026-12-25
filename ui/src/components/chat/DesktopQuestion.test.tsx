import React from "react";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { sseClient } from "../../api/sse";
import type { TranscriptEvent } from "../../api/types";
import { useTranscriptStore } from "../../store/transcriptStore";
import { strictServer } from "../../test/strictServer";
import { DesktopQuestion } from "./DesktopQuestion";

// TS-08.R190: the desktop side of the shared card, over the real client, store
// and reconciliation.
const server = strictServer();
const id = "a_desk";
const request = (seq = 1, question_id = "q_1") => ({ agent_id: id, seq, type: "question_request", ts: "t", data: {
  question_id, message: "Which store?", expires_at: new Date(Date.now() + 300_000).toISOString(),
  fields: [{ key: "store", kind: "single", title: "Store", required: true, secret: false, options: [{ value: "redis", title: "Redis" }, { value: "mem", title: "Memory" }] }],
} });
const resolved = (outcome: string, seq = 2) => ({ agent_id: id, seq, type: "question_resolved", ts: "t", data: { question_id: "q_1", outcome, ...(outcome === "answered" ? { answers: { store: "mem" } } : {}) } });
const conflict = () => HttpResponse.json({ error: { code: "conflict", message: "question already resolved" } }, { status: 409 });

function Shown() {
  const events = useTranscriptStore((state) => state.byAgent[id]) ?? [];
  return <>{events.map((event) => event.kind === "question_request"
    ? <DesktopQuestion key={event.seq} agentId={id} event={event} />
    : <p key={event.seq ?? event.message_id}>{String(event.text ?? event.delta ?? "")}</p>)}</>;
}

const store = () => useTranscriptStore.getState();
let history: unknown[];
let reads: number;
beforeEach(() => {
  useTranscriptStore.setState({ byAgent: {}, rawByAgent: {}, pending: {}, settled: {}, appliedSeq: {}, liveQuestions: {} });
  reads = 0;
  history = [request()];
  server.use(http.get(`/api/sessions/${id}/transcript`, () => {
    reads++;
    return HttpResponse.json({ agent_id: id, events: history, pending_questions: history.length === 1 ? [request().data] : [] });
  }));
});

let close = () => {};
afterEach(() => { close(); close = () => {}; });
async function open() {
  close = sseClient.registerOpenAgent(id);
  render(<Shown />);
  await screen.findByText("Which store?");
}

it("resolves its own transcript at once, without reading history again", async () => {
  server.use(http.post(`/api/sessions/${id}/question`, () => HttpResponse.json({ question_id: "q_1", outcome: "answered" })));
  await open();
  fireEvent.click(screen.getByLabelText("Redis"));
  fireEvent.click(screen.getByRole("button", { name: "Submit" }));
  expect(await screen.findByText("Answered")).toBeInTheDocument();
  expect(store().byAgent[id][0]).toMatchObject({ resolved: "answered", answers: { store: "redis" } });
  expect(reads).toBe(1);
});

// FS-03.A99: the server's timer won. Events streamed while the conflict read is
// outstanding stay on screen.
it("shows the recorded timeout after a late answer and keeps events streamed meanwhile", async () => {
  server.use(http.post(`/api/sessions/${id}/question`, conflict));
  await open();
  let respond = () => {};
  const held = new Promise<void>((resolve) => { respond = resolve; });
  server.use(http.get(`/api/sessions/${id}/transcript`, async () => {
    reads++;
    await held;
    return HttpResponse.json({ agent_id: id, events: [request(), resolved("timed_out")], pending_questions: [] });
  }));
  fireEvent.click(screen.getByLabelText("Redis"));
  fireEvent.click(screen.getByRole("button", { name: "Submit" }));
  await waitFor(() => expect(reads).toBe(2));
  act(() => {
    store().appendMessage(id, resolved("timed_out") as TranscriptEvent);
    store().appendMessage(id, { agent_id: id, seq: 3, type: "assistant_text", ts: "t", data: { delta: "Moving on." } } as TranscriptEvent);
  });
  await act(async () => { respond(); await vi.waitFor(() => expect(store().rawByAgent[id]).toBeUndefined()); });
  expect(screen.getByText("Skipped — no answer in 5 minutes")).toBeInTheDocument();
  expect(screen.getByText("Moving on.")).toBeInTheDocument();
});

it("says so when the lost race cannot be read back, and keeps the card", async () => {
  server.use(http.post(`/api/sessions/${id}/question`, conflict));
  await open();
  server.use(http.get(`/api/sessions/${id}/transcript`, () => HttpResponse.json({}, { status: 500 })));
  fireEvent.click(screen.getByRole("button", { name: "Skip" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("no longer waiting for an answer");
  expect(store().byAgent[id]).toHaveLength(1);
});

// A room attempt's agent has no open chat; its card still settles.
it("reads the outcome back for an agent whose chat is not open", async () => {
  server.use(http.post(`/api/sessions/${id}/question`, conflict));
  store().setTranscript(id, [request()] as TranscriptEvent[], ["q_1"]);
  render(<Shown />);
  history = [request(), resolved("answered")];
  fireEvent.click(screen.getByRole("button", { name: "Skip" }));
  expect(await screen.findByText("Answered")).toBeInTheDocument();
  expect(screen.getByText("Memory")).toBeInTheDocument();
});
