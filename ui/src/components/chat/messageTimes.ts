import { useEffect, useState } from "react";
import type { TranscriptEvent } from "../../api/types";
import type { Turn } from "./turnActivity";
import { mailOf } from "./renderers/MailDetail";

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

const OUTPUT = new Set(["assistant_text", "assistant_image", "reasoning", "tool_call", "tool_result", "diff", "activity", "permission_request", "question_request", "turn_end"]);

// Prefer the recorded initiating input. A legacy received-mail notice with a
// waking message is evidence of a wake only when no stronger input is present.
function turnInput(events: TranscriptEvent[]): TranscriptEvent | undefined {
  let legacyMail: TranscriptEvent | undefined;
  for (const event of events) {
    const kind = kindOf(event);
    if (OUTPUT.has(kind)) break;
    if (kind === "user_text" && typeof event.seq === "number" && !event.steer_pending && !event.steered && !event.supplemental) return event;
    if (kind !== "notice" || event.origin !== "chuck_mail") continue;
    const mail = mailOf(event);
    if (mail?.direction !== "received") continue;
    if (mail.starts_turn === true) return event;
    if (mail.starts_turn === undefined && mail.messages.some((message) => message.wake)) legacyMail ??= event;
  }
  return legacyMail;
}

// A paired annotation card can precede its delivered prompt by an entire turn
// when the input was queued. Restore the prompt only to the timing stream, in
// its recorded position, while leaving the card in the reading path.
function* timingEvents(turns: Turn[]) {
  const prompts: TranscriptEvent[] = [];
  for (const turn of turns) {
    for (const part of turn.parts) {
      for (const event of part.events) {
        if (kindOf(event) === "annotation" && event.prompt_paired && !event.prompt_supplemental && typeof event.prompt_seq === "number") {
          prompts.push({ kind: "user_text", seq: event.prompt_seq, ts: typeof event.prompt_ts === "string" ? event.prompt_ts : undefined });
        }
      }
    }
  }
  prompts.sort((a, b) => Number(a.seq) - Number(b.seq));
  let index = 0;
  for (const turn of turns) {
    const events = turn.parts.flatMap((part) => part.events);
    const candidates: TranscriptEvent[] = [];
    for (const event of events) {
      while (index < prompts.length && typeof event.seq === "number" && Number(prompts[index].seq) < event.seq) {
        candidates.push(prompts[index++]);
      }
      candidates.push(event);
    }
    // A live annotation prompt may be the last durable event in the list.
    if (turn === turns[turns.length - 1]) candidates.push(...prompts.slice(index));
    yield { turn, events, input: turnInput(candidates) };
  }
}

/** messageTimes maps each root message's seq to the time its row shows. */
export function messageTimes(turns: Turn[]): Map<number, MessageTime> {
  const times = new Map<number, MessageTime>();
  for (const { turn, events, input } of timingEvents(turns)) {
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
    const start = timeOf(input);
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
  for (const { turn, events, input } of timingEvents(turns)) {
    const at = timeOf(input) ?? timeOf(events.find((event) => !UNSEEN.has(kindOf(event)) && timeOf(event) !== undefined));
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
