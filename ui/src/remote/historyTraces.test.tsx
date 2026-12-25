import fs from "node:fs";
import path from "node:path";
import React from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { TranscriptWindow } from "../api/client";
import type { AgentState } from "../api/types";
import { AgentScreen } from "./AgentScreen";
import { useConnection } from "./connection";

// TS-08.R191: what the phone shows and reads under fixed orders of new events,
// View more, replies, failures, edits and agent changes. The expected traces
// were recorded before the history extraction, then corrected where a
// placeholder exposed a disconnected tail (FS-20.R13).
//
// CHUCK_RECORD_TRACES=<file> writes the traces instead of comparing them, and
// CHUCK_TRACE_SEEDS=<n> widens the generated set; use both to compare two
// checkouts over more orders than the recorded file holds.
type Read = { agent: string; before?: number; since?: number; signal?: AbortSignal; resolve: (page: TranscriptWindow) => void; reject: (error: Error) => void; page: TranscriptWindow; done: boolean };
const wire = vi.hoisted(() => ({ read: undefined as unknown as (agent: string, window: { beforeSeq?: number; sinceSeq?: number }, signal?: AbortSignal) => Promise<unknown> }));
vi.mock("../api/client", async (original) => ({
  ...await original<object>(),
  getTranscriptWindow: (agent: string, window: { beforeSeq?: number; sinceSeq?: number }, signal?: AbortSignal) => wire.read(agent, window, signal),
  getHeldPrompt: async () => ({ text: "" }),
}));

const LIVE = 3, OLDER = 3;
const base: AgentState = {
  agent_id: "a1", name: "", role: "implementer", project: "p", backend: "claude", model: "m", fast: false, fast_available: false, steering_available: true,
  interface: "chat", created_at: "", running: true, state: "idle", detail: "", context_pct: 0, updated_at: 0, archived: false,
};

type Step =
  | ["add", number] | ["grow"] | ["refresh"] | ["more"] | ["reply", number] | ["reply-late", number] | ["fail", number]
  | ["reply-cancelled"] | ["fail-cancelled"] | ["edit", "event" | "missed"] | ["switch"] | ["settle"];

class Phone {
  histories: Record<string, { revision: number; texts: string[] }> = { a1: { revision: 0, texts: [] }, a2: { revision: 0, texts: [] } };
  agent = "a1";
  reads: Read[] = [];
  reported = 0;
  aborted = new Set<Read>();
  rev = 0;
  epoch = 0;
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  view!: ReturnType<typeof render>;

  constructor(size: number) {
    this.add("a1", size);
    this.add("a2", 5);
    wire.read = (agent, window, signal) => new Promise((resolve, reject) => {
      this.reads.push({ agent, before: window.beforeSeq, since: window.sinceSeq, signal, resolve, reject, done: false, page: this.window(agent, window.beforeSeq, window.sinceSeq) });
    });
  }

  add(agent: string, count: number) {
    const { texts, revision } = this.histories[agent];
    for (let i = 0; i < count; i++) texts.push(`${agent === "a1" ? "" : "B"}${revision ? `r${revision}.` : ""}${texts.length + 1}`);
  }

  window(agent: string, before = Infinity, since = 0): TranscriptWindow {
    const { texts, revision } = this.histories[agent];
    const eligible = texts.map((text, index) => ({ agent_id: agent, seq: index + 1, type: "user_text", ts: "", data: { text } })).filter((event) => event.seq < before && event.seq > since);
    const size = before === Infinity ? LIVE : OLDER;
    return { agent_id: agent, events: eligible.slice(-size), has_more: eligible.length > size, history_revision: revision, pending_permission: null, latest_assistant: "" } as unknown as TranscriptWindow;
  }

  screen() {
    return <QueryClientProvider client={this.client}><AgentScreen agentId={this.agent} /></QueryClientProvider>;
  }

  async flush() {
    // Query notifies on a zero timer; several rounds let effects start reads
    // and those reads' state settle.
    await act(async () => { for (let i = 0; i < 6; i++) await new Promise((resolve) => setTimeout(resolve, 0)); });
  }

  open() { return this.reads.filter((read) => !read.done && !read.signal?.aborted); }

  async start() {
    this.view = render(this.screen());
    await this.flush();
    return `open: ${this.describe()}`;
  }

  async run(step: Step) {
    const connection = useConnection.getState();
    const bump = () => act(() => useConnection.setState({ transcriptRev: { ...connection.transcriptRev, [this.agent]: ++this.rev } }));
    switch (step[0]) {
      case "add": this.add(this.agent, step[1]); bump(); break;
      case "grow": { const { texts } = this.histories[this.agent]; texts[texts.length - 1] += "+"; bump(); break; }
      case "refresh": bump(); break;
      case "more": { const button = screen.queryByRole("button", { name: "View more" }); if (button) fireEvent.click(button); break; }
      case "reply": case "reply-late": case "fail": {
        const pending = this.open();
        const read = pending[step[1] % Math.max(pending.length, 1)];
        if (!read) break;
        read.done = true;
        await act(async () => {
          if (step[0] === "fail") read.reject(new Error("read failed"));
          else read.resolve(step[0] === "reply-late" ? this.window(read.agent, read.before, read.since) : read.page);
        });
        break;
      }
      // An answer can already be on its way when its read is cancelled.
      case "reply-cancelled": case "fail-cancelled": {
        const late = this.reads.filter((read) => !read.done && read.signal?.aborted);
        await act(async () => late.forEach((read) => {
          read.done = true;
          if (step[0] === "reply-cancelled") read.resolve(read.page);
          else read.reject(new Error("read failed"));
        }));
        break;
      }
      case "edit": {
        const history = this.histories[this.agent];
        history.revision++;
        history.texts = [];
        this.add(this.agent, 7);
        if (step[1] === "event") act(() => useConnection.setState({ revisionEpoch: { ...connection.revisionEpoch, [this.agent]: ++this.epoch } }));
        else bump();
        break;
      }
      case "switch":
        this.agent = this.agent === "a1" ? "a2" : "a1";
        this.view.rerender(this.screen());
        break;
      case "settle":
        for (let i = 0; i < 30 && this.open().length; i++) {
          for (const read of this.open()) { read.done = true; await act(async () => read.resolve(read.page)); }
          await this.flush();
        }
    }
    await this.flush();
    return `${step.join(" ")}: ${this.describe()}`;
  }

  describe() {
    const rows = [...document.querySelectorAll(".phone-user")].map((row) => row.textContent ?? "");
    const sequences = rows.map((row) => Number(row.match(/\d+(?=\+*$)/)?.[0]));
    if (sequences.length) {
      expect(sequences, `visible rows: ${rows.join(" ")}`).toEqual(rows.map((_, index) => sequences[0] + index));
    }
    expect(this.open().filter((read) => read.before).length).toBeLessThanOrEqual(1);
    const fresh = this.reads.slice(this.reported).map((read) => `${read.agent}${read.before ? `<${read.before}` : read.since !== undefined ? `>${read.since}` : ""}`);
    this.reported = this.reads.length;
    const cancelled = this.reads.filter((read) => read.signal?.aborted && !read.done && !this.aborted.has(read));
    cancelled.forEach((read) => this.aborted.add(read));
    return [
      rows.join(" "),
      fresh.length ? `reads ${fresh.join(" ")}` : "",
      cancelled.length ? `cancelled ${cancelled.length}` : "",
      screen.queryByText("Loading earlier messages…") ? "loading" : screen.queryByRole("button", { name: "View more" }) ? "more" : "",
      screen.queryByText(/read failed/) ? "failed" : screen.queryByText(/too much new activity/) ? "fell back" : "",
      `y${Math.round(window.scrollY)}`,
    ].filter(Boolean).join(" | ");
  }
}

const named: Record<string, [number, Step[]]> = {
  "pages back to the start": [9, [["reply", 0], ["reply", 0], ["more"], ["settle"], ["more"], ["settle"], ["more"], ["settle"]]],
  "a message that opens the live window grows after View more": [6, [["settle"], ["more"], ["settle"], ["grow"], ["settle"], ["add", 1], ["grow"], ["settle"]]],
  "an edit arrives while an older read is open": [9, [["reply", 0], ["edit", "event"], ["reply", 0], ["settle"], ["more"], ["settle"]]],
  "an older read answers under a newer revision": [9, [["reply", 0], ["more"], ["edit", "missed"], ["reply-late", 0], ["settle"]]],
  "a missed edit drops shown history": [9, [["settle"], ["more"], ["settle"], ["edit", "missed"], ["reply", 0], ["settle"], ["more"], ["settle"]]],
  "a refresh keeps compatible pages and the open read": [12, [["settle"], ["more"], ["reply", 1], ["refresh"], ["refresh"], ["reply", 0], ["settle"], ["more"], ["settle"]]],
  "a read-ahead fails, then View more retries it": [9, [["reply", 0], ["fail", 0], ["add", 1], ["settle"], ["more"], ["reply", 0], ["settle"]]],
  "a requested read fails": [9, [["reply", 0], ["more"], ["fail", 0], ["more"], ["settle"]]],
  "a gap closes in one read": [9, [["settle"], ["more"], ["settle"], ["add", 5], ["reply", 0], ["settle"], ["more"], ["settle"]]],
  "a gap closes on the last allowed read": [9, [["settle"], ["more"], ["settle"], ["add", 11], ["reply", 0], ["reply", 0], ["reply", 0], ["reply", 0], ["settle"]]],
  "a gap is too large and falls back": [9, [["settle"], ["more"], ["settle"], ["add", 25], ["settle"], ["more"], ["settle"]]],
  "a gap read fails, then View more retries it": [9, [["settle"], ["more"], ["settle"], ["add", 6], ["reply", 0], ["fail", 0], ["more"], ["settle"]]],
  "the live window slides during a gap read": [9, [["settle"], ["more"], ["settle"], ["add", 8], ["reply", 0], ["add", 2], ["reply", 1], ["reply", 0], ["add", 1], ["settle"]]],
  "View more is asked for during a gap": [12, [["settle"], ["more"], ["settle"], ["add", 6], ["reply", 0], ["more"], ["more"], ["settle"], ["more"], ["settle"]]],
  "a cancelled read answers while its replacement is open": [12, [["reply", 0], ["more"], ["edit", "event"], ["reply", 0], ["reply-cancelled"], ["more"], ["refresh"], ["settle"]]],
  "a cancelled read fails while its replacement is open": [12, [["reply", 0], ["more"], ["switch"], ["reply", 0], ["more"], ["fail-cancelled"], ["refresh"], ["refresh"], ["settle"]]],
  "a cancelled gap read answers after an edit": [9, [["settle"], ["more"], ["settle"], ["add", 6], ["reply", 0], ["edit", "event"], ["reply", 0], ["reply-cancelled"], ["more"], ["settle"]]],
  "another agent opens while a read is open": [9, [["reply", 0], ["more"], ["switch"], ["settle"], ["more"], ["settle"], ["switch"], ["settle"]]],
};

/** A fixed pseudo-random order: the same seed always yields the same steps. */
function generated(seed: number): [number, Step[]] {
  let state = seed * 2654435761 % 4294967296;
  const next = (bound: number) => {
    state = (Math.imul(state ^ (state >>> 15), 2246822507) + 0x9e3779b9) >>> 0;
    return (state >>> 8) % bound;
  };
  const steps: Step[] = [["reply", 0]];
  for (let i = 0; i < 22; i++) {
    const pick = next(100);
    steps.push(pick < 20 ? ["more"] : pick < 50 ? ["reply", next(3)] : pick < 56 ? ["reply-late", next(3)] : pick < 62 ? ["fail", next(3)]
      : pick < 78 ? ["add", 1 + next(3)] : pick < 82 ? ["add", 4 + next(9)] : pick < 85 ? ["grow"] : pick < 87 ? ["refresh"]
        : pick < 88 ? ["reply-cancelled"] : pick < 92 ? ["edit", next(2) ? "event" : "missed"] : pick < 94 ? ["switch"] : ["settle"]);
  }
  steps.push(["settle"]);
  return [4 + next(14), steps];
}

const record = process.env.CHUCK_RECORD_TRACES;
const seeds = Number(process.env.CHUCK_TRACE_SEEDS ?? 16);
const cases = [...Object.entries(named), ...Array.from({ length: seeds }, (_, index) => [`order ${index + 1}`, generated(index + 1)] as const)];
const file = path.resolve(process.cwd(), "src/remote/testdata/history-traces.json");
const expected: Record<string, string[]> = record ? {} : JSON.parse(fs.readFileSync(file, "utf8"));
const written: Record<string, string[]> = {};
let heightGetter: PropertyDescriptor | undefined;

beforeEach(() => {
  localStorage.clear();
  useConnection.setState({ link: "connected", agents: { a1: base, a2: { ...base, agent_id: "a2" } }, transcriptRev: {}, revisionEpoch: {} });
  // One hundred pixels per message, so a kept reading position is a number.
  heightGetter = Object.getOwnPropertyDescriptor(document.documentElement, "scrollHeight");
  Object.defineProperty(document.documentElement, "scrollHeight", { configurable: true, get: () => document.querySelectorAll(".phone-user").length * 100 });
  Object.defineProperty(window, "scrollY", { value: 0, writable: true, configurable: true });
  window.scrollTo = ((_x: number, y: number) => { window.scrollY = y; }) as typeof window.scrollTo;
  vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } }));
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  if (heightGetter) Object.defineProperty(document.documentElement, "scrollHeight", heightGetter);
  else delete (document.documentElement as unknown as Record<string, unknown>).scrollHeight;
});
afterAll(() => { if (record) fs.writeFileSync(record, `${JSON.stringify(written, null, 1)}\n`); });

describe("phone history traces", () => {
  it.each(cases)("%s", async (name, [size, steps]) => {
    const phone = new Phone(size);
    const trace = [await phone.start()];
    for (const step of steps) trace.push(await phone.run(step));
    if (record) written[name] = trace;
    else expect(trace).toEqual(expected[name]);
  });
});
