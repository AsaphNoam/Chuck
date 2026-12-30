import { useEffect, useState } from "react";
import type { TranscriptEvent } from "../../api/types";
import type { Turn } from "./turnActivity";

// Message times and day dividers for the desktop chat (FS-03.R147, TS-08.R199).
// Everything derives from the recorded event times and the turn projection.

/** When a message was sent or its reply finished, and how long that turn took. */
export interface MessageTime {
  at: number;
  tookMs?: number;
}

function kindOf(event: TranscriptEvent) {
  return String(event.kind ?? event.type ?? "");
}

function timeOf(event: TranscriptEvent | undefined): number | undefined {
  const at = event?.ts ? Date.parse(event.ts) : NaN;
  return Number.isNaN(at) ? undefined : at;
}

const OUTPUT = new Set(["assistant_text", "assistant_image", "reasoning", "tool_call", "diff", "activity", "permission_request", "question_request", "turn_end"]);

// The input that began a turn: the last message before the agent's first
// output, or the last mail, task or annotation row when no message did. A
// window that opens mid-turn has none, so it claims no duration.
function turnInput(events: TranscriptEvent[]): TranscriptEvent | undefined {
  let message: TranscriptEvent | undefined;
  let other: TranscriptEvent | undefined;
  for (const event of events) {
    const kind = kindOf(event);
    if (OUTPUT.has(kind)) break;
    if (kind === "user_text") message = event;
    else if (kind === "notice" || kind === "annotation") other = event;
  }
  return message ?? other;
}

/** messageTimes maps each root message's seq to the time its row shows. */
export function messageTimes(turns: Turn[]): Map<number, MessageTime> {
  const times = new Map<number, MessageTime>();
  for (const turn of turns) {
    const events = turn.parts.flatMap((part) => part.events);
    let reply: number | undefined;
    for (const event of events) {
      const kind = kindOf(event);
      if ((kind !== "user_text" && kind !== "assistant_text") || typeof event.seq !== "number") continue;
      if (kind === "assistant_text") reply = event.seq;
      const at = timeOf(event);
      if (at !== undefined) times.set(event.seq, { at });
    }
    if (!turn.completed || reply === undefined) continue;
    const end = timeOf(events[events.length - 1]);
    if (end === undefined) continue;
    const start = timeOf(turnInput(events));
    times.set(reply, { at: end, ...(start !== undefined && end >= start ? { tookMs: end - start } : {}) });
  }
  return times;
}

const UNSEEN = new Set(["session_meta", "permission_resolved", "conversation_revision", "turn_end"]);

function startOfDay(at: number) {
  return new Date(at).setHours(0, 0, 0, 0);
}

/**
 * dayDividers names the day above each turn that starts on a later day than the
 * turn before it. A chat that begins today needs no label.
 */
export function dayDividers(turns: Turn[], today: number): Map<string, string> {
  const labels = new Map<string, string>();
  let day = today;
  let first = true;
  for (const turn of turns) {
    const events = turn.parts.flatMap((part) => part.events);
    const at = timeOf(turnInput(events)) ?? timeOf(events.find((event) => !UNSEEN.has(kindOf(event)) && timeOf(event) !== undefined));
    if (at === undefined) continue;
    const next = startOfDay(at);
    if (first ? next !== today : next > day) labels.set(turn.key, dayLabel(next, today));
    day = first ? next : Math.max(day, next);
    first = false;
  }
  return labels;
}

function dayLabel(day: number, today: number) {
  if (day === today) return "Today";
  // Midday avoids landing on the wrong date when a day is 23 or 25 hours long.
  if (day === startOfDay(today - 12 * 3_600_000)) return "Yesterday";
  const sameYear = new Date(day).getFullYear() === new Date(today).getFullYear();
  return new Date(day).toLocaleDateString(undefined, { weekday: "long", day: "numeric", month: "long", ...(sameYear ? {} : { year: "numeric" }) });
}

/** The start of the current day, following midnight and sleep while mounted. */
export function useToday(): number {
  const [today, setToday] = useState(() => startOfDay(Date.now()));
  useEffect(() => {
    const timer = window.setInterval(() => setToday(startOfDay(Date.now())), 60_000);
    return () => window.clearInterval(timer);
  }, []);
  return today;
}

export function formatTook(ms: number): string {
  const seconds = Math.max(1, Math.round(ms / 1000));
  if (seconds < 60) return `${seconds} sec`;
  const minutes = Math.round(ms / 60_000);
  if (minutes < 60) return `${minutes} min`;
  const rest = minutes % 60;
  return `${Math.floor(minutes / 60)} hr${rest ? ` ${rest} min` : ""}`;
}

export function formatClockTime(at: number): string {
  return new Date(at).toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
}

export function formatFullTime(at: number): string {
  return new Date(at).toLocaleString(undefined, { dateStyle: "full", timeStyle: "medium" });
}
