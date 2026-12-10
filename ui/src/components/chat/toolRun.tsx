import { useContext, useEffect, useState, type ReactNode } from "react";
import { RevealTaskContext, useThoughtScope } from "./TurnList";
import type { TranscriptEvent } from "../../api/types";
import { resultsByCall } from "./toolLine";
import { isOutgoingMail, mailOf } from "./renderers/MailDetail";
import { InlineThinkingContext } from "./renderers/ThinkingDisclosure";
import { thoughtScope, useReasoningStore } from "../../store/reasoningStore";

// Consecutive thoughts, tool calls and their results share one disclosure
// (FS-03.R136). The desktop transcript and the phone conversation share this
// grouping. A result never renders a row: each call's line folds it in by
// tool_call_id (FS-20.R13, FS-03.R108, INV §2).

// A run's results come from the whole transcript, so a call whose result lands
// after an unanswered permission or another row — even in a later turn part —
// still reads its outcome. Callers rendering a slice pass the transcript's map.
export type TranscriptRow = { kind: "event"; event: TranscriptEvent } | { kind: "tool-run"; events: TranscriptEvent[]; results: Map<string, TranscriptEvent> };

export function groupTranscriptRows(events: TranscriptEvent[], results = resultsByCall(events)): TranscriptRow[] {
  const rows: TranscriptRow[] = [];
  for (let index = 0; index < events.length;) {
    const event = events[index];
    if (!isRunEvent(event)) {
      rows.push({ kind: "event", event });
      index++;
      continue;
    }
    const run: TranscriptEvent[] = [];
    while (index < events.length && (isRunEvent(events[index]) || isResolvedPermissionFor(run, events[index]))) run.push(events[index++]);
    const attached = attachMail(run);
    if (attached.some((item) => kindOf(item) === "tool_call" || kindOf(item) === "notice") || attached.filter((item) => kindOf(item) === "reasoning").length > 1) rows.push({ kind: "tool-run", events: attached, results });
    else attached.filter((item) => kindOf(item) !== "tool_result").forEach((item) => rows.push({ kind: "event", event: item }));
  }
  return rows;
}

// A record carries no call id, so it attaches only when its call is provable
// from the run's order (TS-08.R161): Chuck appends the record while the call
// runs, so its call is still unanswered at the record and starts before the
// first of those unanswered calls is answered. A call answered earlier (a
// denied or finished one) or started later cannot own it. Two or more such
// calls are ambiguous, so the record stays its own line.
function attachMail(run: TranscriptEvent[]): TranscriptEvent[] {
  const out = [...run];
  const answered = new Map<string, number>();
  run.forEach((item, at) => {
    const id = String(item.tool_call_id ?? "");
    if (kindOf(item) === "tool_result" && id && !answered.has(id)) answered.set(id, at);
  });
  const answeredAt = (call: TranscriptEvent) => answered.get(String(call.tool_call_id ?? "")) ?? Infinity;
  const taken = new Set<number>();
  const gone = new Set<number>();
  run.forEach((notice, at) => {
    if (!isOutgoingMail(notice)) return;
    const mail = mailOf(notice)!;
    const tool = mail.direction === "sent" ? "send_message" : "check_messages";
    const open = out.flatMap((item, index) => (kindOf(item) === "tool_call" && !taken.has(index) && messagingTool(item) === tool && answeredAt(item) > at ? [index] : []));
    const firstAnswer = Math.min(...open.map((index) => answeredAt(out[index])));
    const owners = open.filter((index) => index < firstAnswer);
    if (owners.length !== 1) return;
    taken.add(owners[0]);
    out[owners[0]] = { ...out[owners[0]], mail };
    gone.add(at);
  });
  return out.filter((_, at) => !gone.has(at));
}

const MESSAGING_SERVERS = new Set(["chuck", "chuck-messaging"]);

// The tool name of a call from the Chuck messaging server: the suffix of an
// `mcp__<server>__<tool>` or `mcp.<server>.<tool>` title or name, or Codex's
// `args.tool` with a messaging `args.server`. Anything else is "".
function messagingTool(call: TranscriptEvent) {
  const args = (call.args != null && typeof call.args === "object" ? call.args : {}) as Record<string, unknown>;
  for (const text of [call.name, call.title]) {
    const match = /^mcp(?:__([^_].*?)__|\.([^.]+)\.)([A-Za-z0-9_]+)$/.exec(String(text ?? "").trim());
    if (match && MESSAGING_SERVERS.has(match[1] ?? match[2])) return match[3];
  }
  if (typeof args.tool === "string" && MESSAGING_SERVERS.has(String(args.server))) return args.tool;
  return "";
}

export function ToolRun({ events, results, renderEvent }: { events: TranscriptEvent[]; results: Map<string, TranscriptEvent>; renderEvent: (event: TranscriptEvent, index: number, result?: TranscriptEvent) => ReactNode }) {
  const scope = useThoughtScope();
  const thought = events.find((event) => kindOf(event) === "reasoning");
  const liveThought = Boolean(scope?.live && thought);
  const choice = scope && thought ? thoughtScope(scope.turnKey, thought.activity_id, thought.message_id) : "";
  const collapsed = useReasoningStore((state) => scope ? state.byAgent[scope.agentId]?.collapsed.includes(choice) : false);
  const setCollapsed = useReasoningStore((state) => state.setCollapsed);
  const [local, setLocal] = useState<boolean | undefined>();
  const open = local ?? (liveThought && !collapsed);
  const setOpen = (value: boolean) => {
    if (liveThought && scope) setCollapsed(scope.agentId, choice, !value);
    else setLocal(value);
  };
  // When thoughts first join a tool run, transfer any explicit tool choice to
  // the existing ephemeral store. Reconnect then clears live choices as usual.
  useEffect(() => {
    if (liveThought && scope && local !== undefined) {
      setCollapsed(scope.agentId, choice, !local);
      setLocal(undefined);
    }
  }, [liveThought, scope?.agentId, choice, local, setCollapsed]);
  const reveal = useContext(RevealTaskContext);
  useEffect(() => { if (reveal !== undefined && events.some((event) => event.seq === reveal.seq)) setOpen(true); }, [reveal]);
  const count = events.filter((event) => kindOf(event) === "tool_call").length;
  // A run holding only unmatched mail records has no calls to count.
  const tools = count === 0 ? "Chuck mail" : `Ran ${count} tool${count === 1 ? "" : "s"}`;
  const label = thought ? (count === 0 && !events.some(isOutgoingMail) ? "Thinking" : `Thinking · ${tools}`) : tools;
  return (
    <section className="tool-run" data-ui="tool-run" data-state={open ? "expanded" : "collapsed"}>
      <button type="button" className="tool-toggle" data-slot="trigger" aria-label={label} aria-expanded={open} onClick={() => setOpen(!open)}>
        {open ? "▾" : "▸"} {label}
      </button>
      {open && (
        <div className="tool-run-content" data-slot="content">
          <InlineThinkingContext.Provider value={true}>
            {events.filter((event) => kindOf(event) !== "tool_result").map((event, index) => renderEvent(event, index, results.get(String(event.tool_call_id ?? ""))))}
          </InlineThinkingContext.Provider>
        </div>
      )}
    </section>
  );
}

export function kindOf(event: TranscriptEvent) {
  return String(event.kind ?? event.type ?? "");
}

function isToolEvent(event: TranscriptEvent) {
  const kind = kindOf(event);
  return kind === "tool_call" || kind === "tool_result";
}

function isRunEvent(event: TranscriptEvent) {
  return isToolEvent(event) || kindOf(event) === "reasoning" || isOutgoingMail(event);
}

// A permission-gated call records its request between the call and its result.
// Once answered, the request belongs to that call's run instead of ending it; an
// unanswered request stays outside as the actionable prompt (FS-03.R26).
function isResolvedPermissionFor(run: TranscriptEvent[], event: TranscriptEvent) {
  if (kindOf(event) !== "permission_request" || !event.resolved) return false;
  const id = String(event.tool_call_id ?? "");
  return id !== "" && run.some((item) => kindOf(item) === "tool_call" && String(item.tool_call_id ?? "") === id);
}
