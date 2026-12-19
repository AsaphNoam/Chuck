import React from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import * as client from "../../api/client";
import type { TranscriptEvent } from "../../api/types";
import { useAgentStore } from "../../store/agentStore";
import { useUiStore } from "../../store/uiStore";
import { clearChatDraftCacheForTests } from "./drafts";
import { editActionFor, forkThroughTurn } from "./forkActions";
import { TranscriptView } from "./TranscriptView";

const initialUi = useUiStore.getState();

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  useUiStore.setState(initialUi, true);
  useAgentStore.setState({ agents: {} });
  clearChatDraftCacheForTests();
});

const ok = { available: true };
const target = { plain: ok, cursor: ok };
// Three completed turns; the server marks each root turn end (TS-03.R86, R91).
const events: TranscriptEvent[] = [
  { kind: "user_text", seq: 1, text: "first" },
  { kind: "assistant_text", seq: 2, text: "reply one" },
  { kind: "turn_end", seq: 3, stop_reason: "end_turn", fork: { available: false, reason: "No fork point." }, fork_target: target },
  { kind: "user_text", seq: 4, text: "second" },
  { kind: "tool_call", seq: 5, name: "Read" },
  { kind: "assistant_text", seq: 6, text: "reply two" },
  { kind: "turn_end", seq: 7, stop_reason: "end_turn", fork: ok, fork_target: target },
  { kind: "user_text", seq: 8, text: "third" },
  { kind: "assistant_text", seq: 9, text: "reply three" },
  { kind: "turn_end", seq: 10, stop_reason: "end_turn", fork: ok, fork_target: target },
];

it("uses the first-message Edit decision independently of rewind support", () => {
  const unavailable = { available: false, reason: "Fresh setup is unavailable." };
  const agent = { edit: ok, runtime_capabilities: {
    subagents: false, background_tasks: false, background_task_stop: false, file_change_reports: false,
    antigravity_history: { head_fork: false, historical_fork: false, first_edit: false, later_edit: true },
  } };
  const transcript = [...events.slice(0, 2), { ...events[2], point: { fork: ok, rewind: ok, first_edit: unavailable } }];
  expect(editActionFor(transcript, transcript[0], agent)).toEqual({ seq: 1, ...unavailable });
  transcript[2] = { ...events[2], point: { fork: unavailable, rewind: unavailable, first_edit: ok } };
  agent.runtime_capabilities.antigravity_history.first_edit = true;
  expect(editActionFor(transcript, transcript[0], agent)).toEqual({ seq: 1, available: true });
});

it("offers an earlier Antigravity fork when Clone at the head is unavailable", () => {
  const history = events.map((event) => event.seq === 7 ? { ...event, point: { fork: ok, rewind: ok } } : event);
  const clone = { available: false, reason: "Head qualification required.", historical: ok };
  expect(forkThroughTurn(history, history[1], clone)).toMatchObject({ available: true, throughSeq: 3 });
  expect(forkThroughTurn(history, history[8], clone)).toMatchObject({ available: false, reason: clone.reason });
});

function renderChat(forkActionsEnabled = true, transcript = events) {
  useAgentStore.setState({ agents: { a1: { agent_id: "a1", clone: ok } as never } });
  const queries = new QueryClient({ defaultOptions: { queries: { retry: 0 } } });
  return render(
    <QueryClientProvider client={queries}>
      <MemoryRouter initialEntries={["/agent/a1"]}>
        <Routes>
          <Route path="/agent/a1" element={<TranscriptView agentId="a1" events={transcript} forkActionsEnabled={forkActionsEnabled} />} />
          <Route path="/agent/:id" element={<p>opened new agent</p>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function rightClick(container: HTMLElement, seq: number) {
  fireEvent.contextMenu(container.querySelector(`[data-seq="${seq}"]`) as HTMLElement, { clientX: 10, clientY: 10 });
}

describe("Fork from here in the desktop transcript (TS-08.R162)", () => {
  it("cancelling Fork from here sends nothing", () => {
    const clone = vi.spyOn(client, "cloneAgentAt");
    const { container } = renderChat();
    rightClick(container, 9);
    fireEvent.click(within(screen.getByRole("menu")).getByRole("button", { name: "Fork from here" }));
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(clone).not.toHaveBeenCalled();
  });

  it("offers neither action where the surface does not enable them", () => {
    const { container } = renderChat(false);
    rightClick(container, 9);
    expect(screen.queryByRole("button", { name: "Fork from here" })).toBeNull();
    expect(container.querySelector(".message-actions")).toBeNull();
  });
});

function row(container: HTMLElement, seq: number) {
  return within(container.querySelector(`[data-seq="${seq}"] .message-actions`) as HTMLElement);
}

describe("message hover actions (FS-01.R60, R62, TS-08.R171)", () => {
  it("offers Copy and Fork on every root text message and nowhere else", () => {
    const { container } = renderChat();
    for (const seq of [1, 2, 4, 6, 8, 9]) {
      expect(row(container, seq).getByRole("button", { name: "Copy" })).toBeInTheDocument();
      expect(row(container, seq).getByRole("button", { name: "Fork from here" })).toBeInTheDocument();
      if (seq !== 8) expect(row(container, seq).queryByRole("button", { name: "Edit" })).toBeNull();
    }
    for (const seq of [3, 5, 7]) expect(container.querySelector(`[data-seq="${seq}"] .message-actions`)).toBeNull();
  });

  it("forks a person's message through its own completed turn, sharing the menu's descriptor", async () => {
    const clone = vi.spyOn(client, "cloneAgentAt").mockResolvedValue({ agent: { agent_id: "a2" }, forked_from_seq: 7 });
    const { container } = renderChat();
    const opener = row(container, 4).getByRole("button", { name: "Fork from here" });
    opener.focus();
    fireEvent.click(opener);
    fireEvent.click(screen.getByRole("button", { name: "Create agent" }));
    await waitFor(() => expect(screen.getByText("opened new agent")).toBeInTheDocument());
    expect(clone).toHaveBeenCalledWith("a1", { through_seq: 7 });
    expect(forkThroughTurn(events, events[3], ok)).toEqual(forkThroughTurn(events, events[5], ok));
  });

  it("carries Clone's unknown-fork reason to Fork from here instead of a turn's own marker (INV §2)", () => {
    const reason = "This agent's runtime has not reported whether it can fork. Resume the agent so Chuck can check, then clone it.";
    expect(forkThroughTurn(events, events[5], { available: false, reason })).toEqual({ label: "Fork from here", available: false, throughSeq: 7, reason });
  });

  it("returns focus to the opener after dismissing Fork", async () => {
    const { container } = renderChat();
    const opener = row(container, 6).getByRole("button", { name: "Fork from here" });
    opener.focus();
    fireEvent.click(opener);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(opener).toHaveFocus());
  });

  it("explains an unavailable Fork on pointer and keyboard without opening confirmation", () => {
    const clone = vi.spyOn(client, "cloneAgentAt");
    const running: TranscriptEvent[] = [...events.slice(0, 7), { kind: "user_text", seq: 8, text: "third" }, { kind: "assistant_text", seq: 9, text: "partial" }];
    const { container } = renderChat(true, running);
    for (const [seq, reason] of [[2, "No fork point."], [9, "This turn is still running; Fork is available once it completes."]] as const) {
      const fork = row(container, seq).getByRole("button", { name: "Fork from here" });
      expect(fork).toHaveAttribute("aria-disabled", "true");
      expect(fork).not.toBeDisabled();
      expect(fork).toHaveAccessibleDescription(`Fork from here unavailable: ${reason}`);
      fireEvent.click(fork);
    }
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(clone).not.toHaveBeenCalled();
  });

  it("copies the complete Markdown source and announces it, even where Fork is unavailable", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    const markdown = "## Plan\n\n- one\n- `two`\n";
    const { container } = renderChat(true, [{ kind: "assistant_text", seq: 1, text: markdown }]);
    fireEvent.click(row(container, 1).getByRole("button", { name: "Copy" }));
    await waitFor(() => expect(row(container, 1).getByRole("button", { name: "Copied" })).toBeInTheDocument());
    expect(writeText).toHaveBeenCalledWith(markdown);
    expect(screen.getByText("Copied to clipboard")).toBeInTheDocument();
  });

  it("reports a denied clipboard instead of showing copied", async () => {
    const pushError = vi.fn();
    useUiStore.setState({ pushError } as never);
    Object.defineProperty(navigator, "clipboard", { value: { writeText: vi.fn().mockRejectedValue(new Error("denied")) }, configurable: true });
    const { container } = renderChat();
    fireEvent.click(row(container, 1).getByRole("button", { name: "Copy" }));
    await waitFor(() => expect(pushError).toHaveBeenCalledWith("Copy failed", "denied"));
    expect(row(container, 1).getByRole("button", { name: "Copy" })).toBeInTheDocument();
  });
});

it("keeps a wire turn end's fork affordance through normalization", async () => {
  const { normalizeEvent } = await import("../../store/transcriptStore");
  const event = normalizeEvent({ type: "turn_end", seq: 3, data: { stop_reason: "end_turn" }, fork: { available: false, reason: "No fork point." } });
  expect(event).toMatchObject({ kind: "turn_end", stop_reason: "end_turn", fork: { available: false, reason: "No fork point." } });
});

describe("Fork from here at provider points (FS-01.R64)", () => {
  const noCursor = "The provider did not record a conversation point after this turn, for example because it was sent before Chuck recorded them. Fork from the latest turn instead.";
  const at = (list: TranscriptEvent[], seq: number) => forkThroughTurn(list, list.find((event) => event.seq === seq)!, ok);

  it("forks the latest turn plainly, whatever its own marker says", () => {
    const list = events.map((event) => event.seq === 10 ? { ...event, fork: { available: false, reason: "unverified" } } : event);
    expect(at(list, 9)).toEqual({ label: "Fork from here", available: true, throughSeq: 10 });
  });

  it("forks an earlier turn at the next turn's provider point", () => {
    const list = events.map((event) => event.seq === 7 ? { ...event, point: { fork: ok, rewind: ok } } : event);
    expect(at(list, 2)).toEqual({ label: "Fork from here", available: true, throughSeq: 3 });
  });

  it("falls back to the turn's recorded fork point, then explains the missing point", () => {
    const missing = { fork: { available: false, reason: noCursor }, rewind: { available: false, reason: "x" } };
    const list = events.map((event) => event.kind === "turn_end" ? { ...event, point: missing } : event);
    expect(at(list, 6)).toEqual({ label: "Fork from here", available: true, throughSeq: 7 });
    expect(at(list, 2)).toEqual({ label: "Fork from here", available: false, throughSeq: 3, reason: noCursor });
  });

  // NATIVE-REWIND-4: the turn's own server target gate decides before any
  // following point, exactly as clone admission does (TS-03.R91).
  const notCompleted = "Forking needs a completed turn.";
  const noProof = "This turn's final reply has no provider message identity, so Chuck cannot prove where a fork would end. Fork from the latest turn instead.";
  const withPoint = (list: TranscriptEvent[]) => list.map((event) => event.seq === 7 ? { ...event, point: { fork: ok, rewind: ok } } : event);

  it("refuses a cancelled or failed turn even when the next turn has a point", () => {
    for (const stop_reason of ["cancelled", "failed"]) {
      const list = withPoint(events).map((event) => event.seq === 3
        ? { ...event, stop_reason, fork: { available: false, reason: notCompleted }, fork_target: { plain: { available: false, reason: notCompleted }, cursor: { available: false, reason: notCompleted } } }
        : event);
      expect(at(list, 2)).toEqual({ label: "Fork from here", available: false, throughSeq: 3, reason: notCompleted });
    }
  });

  it("refuses a turn with no reply proof at the next turn's point", () => {
    const list = withPoint(events).map((event) => event.seq === 3 ? { ...event, fork_target: { plain: ok, cursor: { available: false, reason: noProof } } } : event);
    expect(at(list, 2)).toEqual({ label: "Fork from here", available: false, throughSeq: 3, reason: noProof });
  });

  it("forks an eligible turn at the point of a following failed turn", () => {
    const failed = { plain: { available: false, reason: notCompleted }, cursor: { available: false, reason: notCompleted } };
    const list = withPoint(events).map((event) => event.seq === 7 ? { ...event, stop_reason: "failed", fork_target: failed } : event);
    expect(at(list, 2)).toEqual({ label: "Fork from here", available: true, throughSeq: 3 });
    expect(at(list, 6)).toEqual({ label: "Fork from here", available: false, throughSeq: 7, reason: notCompleted });
  });

  it("forks the latest completed turn plainly without reply proof, but not a cancelled latest turn", () => {
    const noProofLatest = events.map((event) => event.seq === 10 ? { ...event, fork_target: { plain: ok, cursor: { available: false, reason: noProof } } } : event);
    expect(at(noProofLatest, 9)).toEqual({ label: "Fork from here", available: true, throughSeq: 10 });
    const cancelled = events.map((event) => event.seq === 10 ? { ...event, fork_target: { plain: { available: false, reason: notCompleted }, cursor: { available: false, reason: notCompleted } } } : event);
    expect(at(cancelled, 9)).toEqual({ label: "Fork from here", available: false, throughSeq: 10, reason: notCompleted });
  });
});

it("keeps a wire turn end's provider point and fork target through normalization", async () => {
  const { normalizeEvent } = await import("../../store/transcriptStore");
  const point = { fork: { available: true }, rewind: { available: false, reason: "No point." } };
  const fork_target = { plain: { available: true }, cursor: { available: false, reason: "No proof." } };
  expect(normalizeEvent({ type: "turn_end", seq: 3, data: { stop_reason: "end_turn" }, point, fork_target })).toMatchObject({ kind: "turn_end", point, fork_target });
});
