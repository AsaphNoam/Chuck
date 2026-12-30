import React from "react";
import { act, cleanup, render, screen, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { TranscriptEvent } from "../../api/types";
import { dayDividers, formatClockTime, formatTook, messageTimes } from "./messageTimes";
import { TranscriptView } from "./TranscriptView";
import { projectTurns } from "./turnActivity";

// Local times, so the day rules hold in whatever zone the suite runs.
const at = (day: number, hour: number, minute = 0, second = 0) => new Date(2026, 11, day, hour, minute, second);
const row = (seq: number, kind: string, when: Date, extra: Partial<TranscriptEvent> = {}): TranscriptEvent => ({ kind, seq, ts: when.toISOString(), text: `${kind} ${seq}`, ...extra });
const today = at(30, 0).getTime();

const chat = [
  row(1, "user_text", at(29, 17, 48)),
  row(2, "assistant_text", at(29, 17, 49)),
  row(3, "tool_call", at(29, 17, 50), { tool_call_id: "t", title: "Read" }),
  row(4, "assistant_text", at(29, 17, 51)),
  row(5, "turn_end", at(29, 17, 52), { outcome: "completed" }),
  row(6, "user_text", at(30, 9, 14)),
  row(7, "assistant_text", at(30, 9, 20)),
];

beforeEach(() => { vi.useFakeTimers({ now: at(30, 12) }); });
afterEach(() => { cleanup(); vi.useRealTimers(); });

it("times a turn's last reply by its end and measures from the message that began it", () => {
  const times = messageTimes(projectTurns(chat));
  expect(times.get(1)).toEqual({ at: at(29, 17, 48).getTime() });
  expect(times.get(2)).toEqual({ at: at(29, 17, 49).getTime() });
  expect(times.get(4)).toEqual({ at: at(29, 17, 52).getTime(), tookMs: 4 * 60_000 });
  // An unfinished turn claims no duration.
  expect(times.get(7)).toEqual({ at: at(30, 9, 20).getTime() });
});

it("measures only from an input it can see", () => {
  const cut = messageTimes(projectTurns([row(3, "assistant_text", at(30, 9)), row(4, "user_text", at(30, 10)), row(5, "turn_end", at(30, 11))]));
  expect(cut.get(3)).toEqual({ at: at(30, 11).getTime() });
  const woken = messageTimes(projectTurns([row(1, "notice", at(30, 9)), row(2, "assistant_text", at(30, 9, 1)), row(3, "turn_end", at(30, 9, 2))]));
  expect(woken.get(2)?.tookMs).toBe(2 * 60_000);
  // A notice left over from yesterday does not start today's message.
  const late = messageTimes(projectTurns([row(1, "notice", at(29, 9)), row(2, "user_text", at(30, 9)), row(3, "assistant_text", at(30, 9, 1)), row(4, "turn_end", at(30, 9, 3))]));
  expect(late.get(3)?.tookMs).toBe(3 * 60_000);
  expect(messageTimes(projectTurns([{ kind: "user_text", seq: 1 }, { kind: "assistant_text", seq: 2, ts: "bad" }, { kind: "turn_end", seq: 3 }])).size).toBe(0);
});

it("labels each new day and leaves a chat that began today unlabelled", () => {
  expect([...dayDividers(projectTurns(chat), today).values()]).toEqual(["Yesterday", "Today"]);
  expect(dayDividers(projectTurns(chat.slice(5)), today).size).toBe(0);
  const old = [row(1, "user_text", new Date(2025, 0, 3, 9)), row(2, "turn_end", new Date(2025, 0, 3, 10)), row(3, "user_text", at(21, 9))];
  const labels = [...dayDividers(projectTurns(old), today).values()];
  expect(labels[0]).toContain("2025");
  expect(labels[1]).toContain("21");
  expect(labels[1]).not.toContain("2026");
});

it("formats durations without rolling over to 60", () => {
  expect([300, 18_000, 59_700, 240_000, 3_590_000, 3_900_000, 7_200_000].map(formatTook)).toEqual(["1 sec", "18 sec", "1 min", "4 min", "1 hr", "1 hr 5 min", "2 hr"]);
});

function show(forkActionsEnabled: boolean) {
  return render(<QueryClientProvider client={new QueryClient()}><MemoryRouter><TranscriptView agentId="a" events={chat} forkActionsEnabled={forkActionsEnabled} /></MemoryRouter></QueryClientProvider>);
}

it("shows times beside the message actions and moves the day labels at midnight", () => {
  const { container } = show(true);
  const message = (seq: number) => within(container.querySelector<HTMLElement>(`[data-seq="${seq}"] .message-actions`)!);
  expect(message(1).getByText(formatClockTime(at(29, 17, 48).getTime())).tagName).toBe("TIME");
  expect(message(1).queryByText(/Took/)).toBeNull();
  expect(message(4).getByText(/Took 4 min/).textContent).toContain(formatClockTime(at(29, 17, 52).getTime()));
  expect(screen.getAllByRole("separator", { name: /day/i }).map((el) => el.textContent)).toEqual(["Yesterday", "Today"]);
  vi.setSystemTime(at(31, 0, 1));
  act(() => { vi.advanceTimersByTime(60_000); });
  expect(screen.getByRole("separator", { name: "Yesterday" }).nextElementSibling?.querySelector('[data-seq="6"]')).not.toBeNull();
  expect(screen.queryByRole("separator", { name: "Today" })).toBeNull();
});

it("keeps day labels but no message times without message actions", () => {
  const { container } = show(false);
  expect(container.querySelector("time")).toBeNull();
  expect(screen.getByRole("separator", { name: "Yesterday" })).toBeTruthy();
});
