import type { ThinkTankDetail, ThinkTankEntry, ThinkTankMember, ThinkTankSummary } from "../../schemas/thinkTank";
import { z } from "zod";

const addresseeContext = z.object({ addressees: z.array(z.object({ agent_id: z.string(), name: z.string(), project: z.string() })).max(32) });

/** Use the immutable wire snapshot, including retained/deleted identities. */
export function entryAddressees(entry: ThinkTankEntry): string {
  const parsed = addresseeContext.safeParse(entry.context);
  if (!parsed.success) return "";
  return [...new Map(parsed.data.addressees.map((a) => [a.agent_id, a.name])).values()].join(", ");
}

/** Plain-language room vocabulary shared by the room page and room lists
 *  (FS-21.R9, TS-08.R87). Every state names its reason in words. */

export function thinkTankPath(roomID: string) {
  return `/think-tank/${encodeURIComponent(roomID)}`;
}

/** roomTitle is the short room name; the server backfills a goal-derived
 *  fallback, and the goal covers a pre-title payload (FS-21.R43). */
export function roomTitle(room: Pick<ThinkTankSummary, "title" | "goal">): string {
  return room.title || room.goal;
}

export const roomAnnotationSource = (roomID: string) => `room:${roomID}`;

export function phaseLabel(phase: ThinkTankSummary["phase"]): string {
  switch (phase) {
    case "setup": return "Setting up";
    case "openings": return "Independent openings";
    case "discussion": return "Discussion";
    case "closing": return "Closing message";
    case "ended": return "Discussion ended";
  }
}

export function endReasonText(reason: string, actor?: ThinkTankSummary["end_actor"]): string {
  switch (reason) {
    case "operator": return actor?.kind === "agent" ? `${actor.name} ended the discussion.` : "You ended the discussion.";
    case "participants_left": return "Participants left the discussion.";
    case "allowance_exhausted": return "Participants reached their turn limits.";
    case "left_and_exhausted": return "Participants left or reached their turn limits.";
    case "nothing_further": return "Participants had nothing further to add.";
    default: return "";
  }
}

export function judgeText(status: string, error = ""): string {
  switch (status) {
    case "waiting": return "Synthesis runs after the discussion ends.";
    case "ready":
    case "launching":
    case "starting": return "Starting the judge for a final synthesis.";
    case "running": return "The judge is writing the synthesis.";
    case "failed": return `Synthesis failed${error ? `: ${error}` : "."}`;
    case "completed": return "Synthesis complete.";
    default: return "";
  }
}

const TURN_WORDS: Record<string, string> = {
  opening: "opening",
  discussion: "turn",
  closing: "closing message",
  judge: "synthesis",
};

export function memberName(room: ThinkTankDetail, agentID: string): string {
  return room.members.find((m) => m.agent_id === agentID)?.name ?? "A participant";
}

export function memberLabels(members: readonly ThinkTankMember[], projectTitle: (project: string) => string) {
  const labels = members.map((member) => {
    if (!members.some((other) => other.agent_id !== member.agent_id && other.name === member.name)) return member.name;
    const title = projectTitle(member.project);
    return title ? `${member.name} (${title})` : member.name;
  });
  return new Map(members.map((member, index) => [
    member.agent_id,
    (labels[index] === member.name && members.some((other) => other.agent_id !== member.agent_id && other.name === member.name))
      || labels.indexOf(labels[index]) !== labels.lastIndexOf(labels[index])
      ? `${labels[index]} [${member.agent_id}]`
      : labels[index],
  ]));
}

export type RoomStatus = { tone: "active" | "waiting" | "attention" | "paused" | "ended"; text: string };

/** The shared status line for room cards and agent membership navigation. */
export function summaryStatus(room: ThinkTankSummary): RoomStatus {
  const name = (id: string) => room.roster.find((m) => m.agent_id === id)?.name ?? "A participant";
  if (room.phase === "ended") {
    if (room.hold) return { tone: "attention", text: room.hold };
    return { tone: room.judge_status === "failed" ? "attention" : "ended", text: endReasonText(room.end_reason, room.end_actor) || "Discussion ended." };
  }
  if (room.hold) return { tone: "attention", text: room.hold };
  if (room.control === "paused") return { tone: "paused", text: "Paused." };
  if (room.active_attempts.length > 1) return { tone: "active", text: `Writing openings: ${room.active_attempts.map((a) => name(a.agent_id)).join(", ")}` };
  if (room.active_attempts.length === 1) return { tone: "active", text: `${name(room.active_attempts[0].agent_id)} is speaking.` };
  if (room.control === "end_requested") return { tone: "waiting", text: "Ending." };
  return { tone: "waiting", text: phaseLabel(room.phase) };
}

/** roomStatus is the single "current action" line: who holds the floor, what
 *  the room waits for, or why it stopped (FS-21.R9, R18–R20, R28). */
export function roomStatus(room: ThinkTankDetail): RoomStatus {
  const running = room.active_attempts;
  if (running.length > 1 && room.phase !== "ended") {
    const names = running.map((a) => memberName(room, a.agent_id)).join(", ");
    if (room.control === "end_requested") return { tone: "waiting", text: `Ending after the running openings finish (${names}).` };
    if (room.control === "pause_requested") return { tone: "waiting", text: `Pausing after the running openings finish (${names}).` };
    if (room.hold) return { tone: "attention", text: `${room.hold} Still writing: ${names}.` };
    return { tone: "active", text: `${running.length} openings are being written: ${names}.` };
  }
  const active = room.active ? memberName(room, room.active.agent_id) : "";
  const turn = room.active ? TURN_WORDS[room.active.turn] ?? "turn" : "";
  if (room.phase === "ended") {
    if (room.hold) return { tone: "attention", text: room.hold };
    const parts = [endReasonText(room.end_reason, room.end_actor), judgeText(room.judge_status, room.judge.error)].filter(Boolean);
    if (room.active) parts.push(`${active} is writing the ${turn}.`);
    return { tone: room.judge_status === "failed" ? "attention" : "ended", text: parts.join(" ") || "Discussion ended." };
  }
  if (room.hold) return { tone: "attention", text: room.hold };
  if (room.control === "end_requested") return { tone: "waiting", text: `Ending after ${active}'s ${turn} finishes.` };
  if (room.control === "pause_requested") return { tone: "waiting", text: `Pausing after ${active}'s ${turn} finishes.` };
  if (room.control === "paused") return { tone: "paused", text: "Paused. No new turn starts until you resume." };
  if (room.active) return { tone: "active", text: `${active} is taking a ${turn}.` };
  if (room.phase === "setup") return { tone: "waiting", text: "Starting new participants." };
  if (room.next?.waiting) return { tone: "waiting", text: `${room.next.waiting}. The room keeps this speaker.` };
  if (room.next) return { tone: "active", text: `Starting ${memberName(room, room.next.agent_id)}'s ${TURN_WORDS[room.next.turn] ?? "turn"}.` };
  return { tone: "waiting", text: phaseLabel(room.phase) };
}

export function memberState(room: ThinkTankDetail, m: ThinkTankMember): string {
  if (m.setup_state === "failed") return "Launch failed";
  if (m.setup_state === "pending" || m.setup_state === "launching") return "Launching";
  if (m.setup_state === "abandoned") return "Launch skipped";
  if (room.active?.agent_id === m.agent_id) return m.role === "judge" ? "Writing synthesis" : "Speaking";
  if (room.active_attempts.some((a) => a.agent_id === m.agent_id)) return "Writing opening";
  if (room.failed.some((a) => a.agent_id === m.agent_id && a.turn === "opening")) return "Opening failed";
  if (m.role === "judge") return "Judge";
  if (m.state === "departed") return "Left";
  if (m.state === "exhausted" || m.completed >= m.limit) return "Limit reached";
  if (room.next?.agent_id === m.agent_id && room.next.waiting) return "Busy — next up";
  if (room.next?.agent_id === m.agent_id) return "Next";
  return "";
}

export function entryLabel(entry: ThinkTankEntry): string {
  switch (entry.kind) {
    case "opening": return "Opening";
    case "departure": return entry.body ? "Left with a final message" : "Left the discussion";
    case "closing": return "Closing message";
    case "annotation": return "Annotations";
    case "synthesis": return "Synthesis";
    case "missing_opening": return "No opening submitted";
    case "pass": return "Passed — nothing to add";
    case "stage_context": return "Pipeline stage context";
    default: return "";
  }
}

export function entryAuthor(entry: ThinkTankEntry): string {
  if (entry.input_id) return entry.actor?.name || "You";
  return entry.agent_name || "A participant";
}
