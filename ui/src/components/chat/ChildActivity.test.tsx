import React from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import type { TranscriptEvent } from "../../api/types";
import { foldTranscript } from "../../lib/conversation";
import { useTranscriptStore } from "../../store/transcriptStore";
import { TranscriptView } from "./TranscriptView";

afterEach(() => {
  cleanup();
  useTranscriptStore.setState({ byAgent: {}, rawByAgent: {}, pending: {}, previewByAgent: {}, previewKindByAgent: {}, appliedSeq: {} });
});

// Raw wire events as the server stores and streams them (TS-01.R35).
const wire = (seq: number, type: string, data: Record<string, unknown>, activity_id?: string, parent_activity_id?: string): TranscriptEvent =>
  ({ agent_id: "a1", seq, type, ts: "t", data, ...(activity_id ? { activity_id } : {}), ...(parent_activity_id ? { parent_activity_id } : {}) });

const history = [
  wire(1, "user_text", { text: "Delegate" }),
  wire(2, "assistant_text", { delta: "Root before. " }),
  wire(3, "activity_started", { name: "researcher", task: "Find the bug" }, "act_c"),
  wire(4, "assistant_text", { delta: "Child says" }, "act_c"),
  wire(5, "assistant_text", { delta: "Root interleaved." }),
  wire(6, "activity_started", { name: "helper" }, "act_g", "act_c"),
  wire(7, "assistant_text", { delta: "Grandchild says" }, "act_g"),
  wire(8, "activity_state", { state: "stopped" }, "act_g", "act_c"),
  wire(9, "activity_state", { state: "completed" }, "act_c"),
  wire(10, "turn_end", { stop_reason: "end_turn" }),
];

function renderTranscript(events: TranscriptEvent[]) {
  return render(
    <QueryClientProvider client={new QueryClient()}>
      <TranscriptView agentId="a1" events={events} />
    </QueryClientProvider>,
  );
}

describe("native child activity (FS-03.A40)", () => {
  it("nests each child at its causal position without merging its text into the root", () => {
    renderTranscript(foldTranscript(history));
    // The completed turn keeps only its response visible (FS-03.R74).
    expect(screen.getByText("Root interleaved.")).toBeInTheDocument();
    expect(screen.queryByText("Root before.")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /Show activity/ }));
    const child = screen.getByRole("button", { name: /researcher · Completed/ });
    expect(child).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByText("Child says")).toBeNull();
    expect(screen.getByText("Root before.")).toBeInTheDocument();

    fireEvent.click(child);
    const section = child.closest("[data-slot='child']") as HTMLElement;
    expect(section).toHaveAttribute("data-state", "completed");
    expect(within(section).getByText("Find the bug")).toBeInTheDocument();
    expect(within(section).getByText("Child says")).toBeInTheDocument();
    fireEvent.click(within(section).getByRole("button", { name: /researcher › helper · Stopped/ }));
    expect(within(section).getByText("Grandchild says")).toBeInTheDocument();
  });

  // FS-03.A105: status and responses survive; execution details never appear,
  // even after manually reopening a finished child or replaying its records.
  it.each(["completed", "failed", "stopped", "disconnected"])("keeps tools hidden when the child is %s", (state) => {
    const live = [
      wire(1, "user_text", { text: "Delegate" }),
      wire(2, "activity_started", { name: "researcher" }, "act_c"),
      wire(3, "tool_call", { tool_call_id: "act_c/tc_1", name: "Read", args: { path: "a.go" } }, "act_c"),
      wire(4, "tool_result", { tool_call_id: "act_c/tc_1", content: "Child tool output" }, "act_c"),
      wire(5, "assistant_text", { delta: "Child response" }, "act_c"),
    ];
    const before = JSON.stringify(live);
    const view = renderTranscript(foldTranscript(live));
    const child = screen.getByRole("button", { name: /researcher · Running/ });
    expect(child).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText("Child response")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Ran .*tool/ })).toBeNull();
    expect(screen.queryByText("Child tool output")).toBeNull();

    view.rerender(
      <QueryClientProvider client={new QueryClient()}>
        <TranscriptView agentId="a1" events={foldTranscript([...live, wire(6, "activity_state", { state }, "act_c")])} />
      </QueryClientProvider>,
    );
    const ended = screen.getByRole("button", { name: /researcher · / });
    expect(ended).toHaveAttribute("aria-expanded", "false");
    expect(document.querySelector("[data-ui='tool-call']")).toBeNull();

    fireEvent.click(ended);
    expect(ended).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText("Child response")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Ran .*tool/ })).toBeNull();
    expect(screen.queryByText("Child tool output")).toBeNull();
    expect(JSON.stringify(live)).toBe(before);
  });

  it("renders the same nesting live as on replay", () => {
    const store = useTranscriptStore.getState();
    for (const event of history) store.appendMessage("a1", event);
    const live = useTranscriptStore.getState().byAgent.a1;
    expect(live).toEqual(foldTranscript(history));
  });

  it("keeps a child with a pending permission open and a lost child reads as outcome unknown", () => {
    renderTranscript(foldTranscript([
      wire(1, "activity_started", { name: "researcher" }, "act_c"),
      wire(2, "permission_request", { tool_call_id: "act_c/tc_1", name: "Child rm", options: [] }, "act_c"),
      wire(3, "turn_end", { stop_reason: "end_turn" }),
    ]));
    const toggle = screen.getByRole("button", { name: /researcher · Outcome unknown/ });
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    expect(toggle.closest("[data-slot='child']")).toHaveAttribute("data-state", "disconnected");
    expect(screen.getByText("Child rm")).toBeInTheDocument();
  });

  // A pending question must reach the person even under a manually collapsed
  // child; their collapse choice returns once it resolves (FS-03.R124, TS-08.R183).
  describe.each([
    ["a child", [wire(1, "activity_started", { name: "researcher" }, "act_c")], "act_c", /researcher · Running/],
    ["a nested child", [
      wire(1, "activity_started", { name: "researcher" }, "act_c"),
      wire(2, "activity_started", { name: "helper" }, "act_g", "act_c"),
    ], "act_g", /researcher › helper · Running/],
  ] as const)("pending question under %s", (_label, base, owner, innerName) => {
    const request = wire(5, "question_request", { question_id: "q_1", message: "Which database?", fields: [] }, owner);
    const resolve = wire(6, "question_resolved", { question_id: "q_1", outcome: "skipped" }, owner);
    const rerender = (view: ReturnType<typeof renderTranscript>, events: TranscriptEvent[]) => view.rerender(
      <QueryClientProvider client={new QueryClient()}>
        <TranscriptView agentId="a1" events={foldTranscript(events)} />
      </QueryClientProvider>,
    );

    it("shows the card despite a manual collapse and restores the collapse after resolution", () => {
      const view = renderTranscript(foldTranscript(base));
      const outer = screen.getByRole("button", { name: /researcher · Running/ });
      if (owner === "act_g") fireEvent.click(screen.getByRole("button", { name: innerName }));
      fireEvent.click(outer);
      expect(outer).toHaveAttribute("aria-expanded", "false");

      rerender(view, [...base, request]);
      expect(screen.getByText("Which database?")).toBeInTheDocument();
      expect(document.querySelector("[data-ui='question-card']")).toHaveAttribute("data-state", "pending");

      rerender(view, [...base, request, resolve]);
      expect(screen.getByRole("button", { name: /researcher · Running/ })).toHaveAttribute("aria-expanded", "false");
      expect(screen.queryByText("Which database?")).toBeNull();
    });
  });

  it("does not let child text become the agent's card preview", () => {
    const store = useTranscriptStore.getState();
    store.updatePreview("a1", wire(1, "assistant_text", { delta: "Root reply" }));
    store.updatePreview("a1", wire(2, "assistant_text", { delta: " child noise" }, "act_c"));
    expect(useTranscriptStore.getState().previewByAgent.a1).toBe("Root reply");
  });
});
