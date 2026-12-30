import { createContext, useContext, useRef, type ReactNode } from "react";
import type { AnnotationDraft, TranscriptEvent } from "../api/types";
import { ResolvedQuestion } from "../components/chat/renderers/QuestionCard";
import { AssistantText } from "../components/chat/renderers/AssistantText";
import { DiffBlock } from "../components/chat/renderers/DiffBlock";
import { AnnotationCard, annotationTargetId } from "../components/chat/renderers/AnnotationCard";
import { useAnnotationSource } from "../components/chat/annotationNavigation";
import type { FileLink } from "../components/chat/renderers/filePath";
import { canAnnotate, eventDraft, selectionWithin } from "../lib/annotations";
import { NoticeRow } from "../components/chat/renderers/NoticeRow";
import { ToolCall } from "../components/chat/renderers/ToolCall";
import { groupTranscriptRows, ToolRun, transcriptRowKey } from "../components/chat/toolRun";
import { type ChildNode } from "../components/chat/runtimeActivity";
import { ChildActivity } from "../components/chat/renderers/ChildActivity";
import { useConnection } from "./connection";
import { AssistantImageRow, MessageAttachments } from "../components/chat/AttachmentView";

// The question ids the runtime holds for the open agent; undefined until read.
export const LiveQuestionsContext = createContext<string[] | undefined>(undefined);

/** A question in the list: pinned while pending, inline once resolved, and
 *  Cancelled when the runtime no longer holds an unresolved one. */
function InlineQuestion({ event }: { event: TranscriptEvent }) {
  const live = useContext(LiveQuestionsContext);
  if (!event.resolved && (!live || live.includes(String(event.question_id ?? "")))) return null;
  return <ResolvedQuestion event={event} outcome={String(event.resolved ?? "cancelled")} />;
}

function PhoneAnnotationRow({ event }: { event: TranscriptEvent }) {
  const targetId = annotationTargetId(event);
  const recipientName = useConnection((state) => (targetId ? state.agents[targetId]?.name : undefined));
  return <AnnotationCard event={event} recipientName={recipientName} />;
}

export function EventRow({ agentId, event, result, onAnnotate, onOpenFile }: { agentId: string; event: TranscriptEvent; result?: TranscriptEvent; onAnnotate: (draft: AnnotationDraft) => void; onOpenFile: (link: FileLink) => void }) {
  switch (event.kind) {
    case "user_text":
      return (
        <div className="phone-user">
          {event.status_check ? "Check parent status" : String(event.text ?? "")}
          <MessageAttachments agentId={agentId} attachments={event.attachments ?? []} />
          {event.steer_pending ? <div><small>Steer delivery unconfirmed</small></div> : null}
        </div>
      );
    case "assistant_text":
      return <AssistantText event={event} agentId={agentId} onOpenFile={onOpenFile} />;
    case "assistant_image":
      return <div className="assistant-message"><AssistantImageRow agentId={agentId} attachment={event.attachment} path={typeof event.path === "string" ? event.path : undefined} name={typeof event.name === "string" ? event.name : undefined} error={typeof event.error === "string" ? event.error : undefined} /></div>;
    case "tool_call":
      return <ToolCall event={event} result={result} />;
    case "diff":
      return <DiffBlock event={event} onAnnotate={onAnnotate} onOpenFile={onOpenFile} selectHint="Tap line numbers to select a range." />;
    case "question_request":
      return <InlineQuestion event={event} />;
    case "permission_request":
      return event.resolved ? <p className="phone-meta">{String(event.name ?? "Permission")} · {String(event.resolved)}</p> : null;
    case "error":
      return <p className="phone-error">{String(event.message ?? event.text ?? "The turn failed.")}</p>;
    case "notice":
      return <NoticeRow event={event} />;
    case "reasoning":
      return <p className="thinking-text">{String(event.text ?? "")}</p>;
    case "annotation":
      return <PhoneAnnotationRow event={event} />;
    default:
      return null;
  }
}

// Rows the phone draws with text worth pointing at; recorded annotation cards
// and status-only rows are not capture sources (FS-13.R28, R31).
const annotatableKinds = new Set(["user_text", "assistant_text", "tool_call", "diff", "error", "notice", "reasoning"]);

function phoneAnnotationSource(event: TranscriptEvent) {
  return canAnnotate(event) && annotatableKinds.has(String(event.kind));
}

// A sent excerpt can point at a row captured on the desktop that the phone draws
// but does not offer for capture; the jump resolves against what is drawn here.
export function phoneDrawnSource(event: TranscriptEvent) {
  if (event.kind === "permission_request") return canAnnotate(event) && Boolean(event.resolved);
  return phoneAnnotationSource(event) || (canAnnotate(event) && event.kind === "assistant_image");
}

// AnnotatableEvent adds the quiet Annotate action: it takes the selection inside
// this event, read on press because a tap can collapse it before click, and
// otherwise the whole event (TS-08.R133). Native long-press selection, link taps
// and scrolling are left alone.
function AnnotatableEvent({ agentId, event, result, onAnnotate, onOpenFile }: { agentId: string; event: TranscriptEvent; result?: TranscriptEvent; onAnnotate: (draft: AnnotationDraft) => void; onOpenFile: (link: FileLink) => void }) {
  const host = useAnnotationSource(event.seq);
  const pressed = useRef<string | null | undefined>(undefined);
  const annotatable = phoneAnnotationSource(event);
  const inBubble = event.kind === "user_text" || event.kind === "assistant_text";
  const selected = () => (host.current ? selectionWithin(host.current) : null);
  const action = annotatable && !inBubble ? (
    <button
      type="button"
      className="phone-annotate-event"
      onPointerDown={() => { pressed.current = selected(); }}
      onPointerCancel={() => { pressed.current = undefined; }}
      onClick={(click) => {
        const text = pressed.current !== undefined ? pressed.current : selected();
        pressed.current = undefined;
        // A tap does not focus a button on phones; the tray returns focus here.
        click.currentTarget.focus({ preventScroll: true });
        onAnnotate(eventDraft(event, text));
      }}
    >
      Annotate
    </button>
  ) : null;
  const row = <EventRow agentId={agentId} event={event} result={result} onAnnotate={onAnnotate} onOpenFile={onOpenFile} />;
  if (!annotatable) return phoneDrawnSource(event) ? <div ref={host}>{row}</div> : row;
  return (
    <div ref={host} className="phone-annotatable" data-annotation-seq={event.seq}>
      {row}
      {action}
    </div>
  );
}

// renderRows is the phone's row renderer inside the shared turn list: tool runs,
// nested native children and ordinary rows, each one list item (FS-03.R77).
// results maps every tool result in the conversation, so a call reads a result
// recorded in another turn part (TS-08.R147).
export function renderRows(agentId: string, list: TranscriptEvent[], results: Map<string, TranscriptEvent>, onAnnotate: (draft: AnnotationDraft) => void, onOpenFile: (link: FileLink) => void, ancestry: string[], depth: number): ReactNode {
  const nested = (events: TranscriptEvent[], path: string[], level: number) => renderRows(agentId, events, results, onAnnotate, onOpenFile, path, level);
  return groupTranscriptRows(list, results).map((row, index) => {
    if (row.kind === "tool-run") {
      const first = row.events[0];
      const key = `run:${transcriptRowKey(first, index)}`;
      return (
        <div className="phone-message" role="listitem" key={key} data-place={`run:${first.seq ?? first.message_id ?? index}`}>
          <ToolRun events={row.events} results={row.results} boundary={row.boundary} renderEvent={(event, eventIndex, result) => <AnnotatableEvent key={transcriptRowKey(event, eventIndex)} agentId={agentId} event={event} result={result} onAnnotate={onAnnotate} onOpenFile={onOpenFile} />} />
        </div>
      );
    }
    const event = row.event;
    return (
      <div className="phone-message" role="listitem" key={`${event.seq ?? event.message_id ?? index}:${event.kind}`} data-place={`${event.seq ?? event.message_id ?? index}:${event.kind}`}>
        {event.kind === "activity" ? (
          <ChildActivity node={event.node as ChildNode} ancestry={ancestry} depth={depth} renderEvents={nested} />
        ) : (
          <AnnotatableEvent agentId={agentId} event={event} onAnnotate={onAnnotate} onOpenFile={onOpenFile} />
        )}
      </div>
    );
  });
}
