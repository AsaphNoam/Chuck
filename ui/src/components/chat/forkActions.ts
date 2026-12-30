import type { AgentState, TranscriptEvent } from "../../api/types";

/** The server's turn-end fork affordance (TS-03.R86). */
export type ForkAffordance = { available: boolean; reason?: string; historical?: { available: boolean; reason?: string } };

/** The server's provider point before a root turn (TS-04.R126): a fork there
 * ends at the previous turn; a rewind there replaces the turn's message. */
export type PointAffordance = { fork: ForkAffordance; rewind: ForkAffordance; first_edit?: ForkAffordance };

/** The server's own eligibility of a root turn as a fork's end (TS-03.R91):
 * plain for the latest turn, cursor for a fork at the following turn's point. */
export type ForkTarget = { plain: ForkAffordance; cursor: ForkAffordance };

/** Fork from here: clones the conversation at a completed turn. */
export type ForkAction = {
  label: "Fork from here";
  available: boolean;
  reason?: string;
  throughSeq?: number;
};

/** Edit of the latest sent message in this conversation (FS-01.R61). */
export type EditAction = { seq: number; available: boolean; reason?: string };

/** The agent fields Edit availability reads; the server decides the live gate. */
export type EditAgent = Pick<AgentState, "edit" | "runtime_capabilities">;

const INJECTED_MESSAGE = "This message was sent while the agent was working; edit the message that began that turn.";
const LATER_TURN = "The agent took another turn after this message, so editing it would hide that turn.";
const UNFINISHED_TURN ="This turn is still running; Fork is available once it completes.";
const NO_REWIND = "This agent's runtime cannot rewind its conversation; update the adapter to edit later messages. Fork from here on the previous reply instead.";
const SLASH_MESSAGE = "The provider marks no rewind point for a message that starts with /. Fork from here on the previous reply instead.";
const NO_FORK_INFO = "This turn has no fork information yet.";
const NO_POINT_INFO = "This turn has no conversation point information yet.";

function isRoot(event: TranscriptEvent) {
  return !event.activity_id;
}

function kind(event: TranscriptEvent) {
  return event.kind ?? event.type;
}

function isRootKind(event: TranscriptEvent, type: string) {
  return isRoot(event) && kind(event) === type && typeof event.seq === "number";
}

/**
 * editActionFor offers Edit only on the latest root person message (FS-01.R61).
 * Structure is located here; live availability comes from the agent's server
 * `edit` gate and, for a later message, its own turn's rewind point
 * (FS-01.R63).
 */
export function editActionFor(events: TranscriptEvent[], event: TranscriptEvent, agent?: EditAgent): EditAction | null {
  if (!isRootKind(event, "user_text")) return null;
  const seq = event.seq as number;
  const latest = [...events].reverse().find((item) => isRootKind(item, "user_text"));
  if (!latest || latest.seq !== seq) return null;
  const no = (reason?: string): EditAction => ({ seq, available: false, reason: reason || "Edit is not available right now." });
  if (!agent?.edit?.available) return no(agent?.edit?.reason);
  const previous = [...events].reverse().find((item) => isRootKind(item, "turn_end") && (item.seq as number) < seq);
  const floor = (previous?.seq as number | undefined) ?? 0;
  if (events.some((item) => isRootKind(item, "user_text") && (item.seq as number) > floor && (item.seq as number) < seq)) return no(INJECTED_MESSAGE);
  const endsAfter = events.filter((item) => isRootKind(item, "turn_end") && (item.seq as number) > seq);
  if (endsAfter.length === 0) return no("Wait for this turn to finish.");
  if (endsAfter.length > 1) return no(LATER_TURN);
  const point = endsAfter[0].point as PointAffordance | undefined;
  const history = agent.runtime_capabilities?.antigravity_history;
  if (history) {
    const route = previous ? point?.rewind : point?.first_edit;
    if (!route?.available) return no(route?.reason ?? NO_POINT_INFO);
    if (previous ? !history.later_edit : !history.first_edit) return no("Antigravity support changed. Reload this conversation to check Edit again.");
    return { seq, available: true };
  }
  if (events.some((item) => isRootKind(item, "user_text") && (item.seq as number) < seq)) {
    if (agent.runtime_capabilities?.session_rewind !== true) return no(NO_REWIND);
    if (!point) return no(NO_POINT_INFO);
    if (!point.rewind.available) {
      return no(String(event.text ?? "").trimStart().startsWith("/") ? SLASH_MESSAGE : point.rewind.reason);
    }
  }
  return { seq, available: true };
}

/**
 * forkThroughTurn resolves Fork from here for any root text message: the
 * clone ends at the completed root turn containing it (FS-01.R60). The
 * latest turn forks plainly; an earlier one at the next turn's provider
 * point, or else at its own recorded fork point (FS-01.R64). The server's
 * markers — the turn's own `fork_target`, the next turn's `point` and the
 * turn's `fork` — and the agent's clone affordance decide availability in the
 * order clone admission applies them (TS-03.R86/R91); the client only locates
 * the turns.
 */
export function forkThroughTurn(events: TranscriptEvent[], event: TranscriptEvent, clone?: ForkAffordance): ForkAction | null {
  if (!isRoot(event) || typeof event.seq !== "number") return null;
  const seq = event.seq;
  const turnEnd = events.find((item) => isRootKind(item, "turn_end") && (item.seq as number) > seq);
  const action: ForkAction = { label: "Fork from here", available: false, throughSeq: turnEnd?.seq as number | undefined };
  if (!turnEnd) return { ...action, reason: UNFINISHED_TURN };
  const target = turnEnd.fork_target as ForkTarget | undefined;
  if (clone?.historical) {
    const nextEnd = events.find((item) => isRootKind(item, "turn_end") && (item.seq as number) > (turnEnd.seq as number));
    const gate = nextEnd ? clone.historical : clone;
    if (!gate.available) return { ...action, reason: gate.reason };
    const end = nextEnd ? target?.cursor : target?.plain;
    if (!end?.available) return { ...action, reason: end?.reason ?? NO_FORK_INFO };
    const point = nextEnd?.point as PointAffordance | undefined;
    if (nextEnd && !point?.fork.available) return { ...action, reason: point?.fork.reason ?? NO_POINT_INFO };
    return { ...action, available: true };
  }
  if (clone && !clone.available) return { ...action, reason: clone.reason };
  if (!target) return { ...action, reason: NO_FORK_INFO };
  if (!target.plain.available) return { ...action, reason: target.plain.reason };
  const boundary = turnEnd.seq as number;
  const next = events.find((item) => isRootKind(item, "user_text") && (item.seq as number) > boundary);
  if (!next) return { ...action, available: true };
  const nextEnd = events.find((item) => isRootKind(item, "turn_end") && (item.seq as number) > (next.seq as number));
  const point = nextEnd?.point as PointAffordance | undefined;
  if (point?.fork.available) {
    return target.cursor.available ? { ...action, available: true } : { ...action, reason: target.cursor.reason };
  }
  const fork = turnEnd.fork as ForkAffordance | undefined;
  if (fork?.available) return { ...action, available: true };
  return { ...action, reason: point?.fork.reason ?? fork?.reason ?? NO_FORK_INFO };
}

/** One shared message action, driving both the hover row and the context menu (TS-08.R171). */
export type MessageActions = { copy: string; fork: ForkAction | null; edit: EditAction | null };

/**
 * messageActionsFor gives a root person or assistant text message its Copy
 * and Fork from here actions (FS-01.R60, R62); the latest person message also
 * gets Edit (FS-01.R61).
 */
export function messageActionsFor(events: TranscriptEvent[], event: TranscriptEvent, clone?: ForkAffordance, agent?: EditAgent): MessageActions | null {
  if (event.status_check) return null;
  const k = kind(event);
  if (!isRoot(event) || typeof event.seq !== "number" || (k !== "user_text" && k !== "assistant_text")) return null;
  return {
    copy: String(event.text ?? event.delta ?? ""),
    fork: forkThroughTurn(events, event, clone),
    edit: k === "user_text" ? editActionFor(events, event, agent) : null,
  };
}
