import { useContext, useEffect, useLayoutEffect, useRef, useState, type MouseEvent, type ReactNode } from "react";
import type { SearchReveal } from "../../features/dashboard/searchReference";
import { eventSourceSeqs, SearchEventContext, SearchPassageContext, utf8Offset } from "./searchPassage";
import type { AnnotationDraft, AttachmentDescriptor, TranscriptEvent } from "../../api/types";
import { canAnnotate, eventDraft, selectionWithin } from "../../lib/annotations";
import { copyRecordedSelection } from "../../lib/recordedText";
import { SharedRootContext, UserMessageText } from "./SharedFileMentions";
import { copyText } from "../../lib/copyText";
import { claimWebLink } from "../../lib/linkActions";
import { openFileInBrowser } from "../../api/client";
import { ErrorBoundary } from "../ErrorBoundary";
import { Button } from "../ui";
import { editActionFor, messageActionsFor, type ForkAction } from "./forkActions";
import { EditRecoveryNotice, MessageEditContext, MessageEditor } from "./MessageEditor";
import { MessageActionRow } from "./MessageActionRow";
import { ForkConfirmDialog } from "./ForkConfirmDialog";
import { AssistantText } from "./renderers/AssistantText";
import { AssistantImageRow, MessageAttachments } from "./AttachmentView";
import { DiffBlock } from "./renderers/DiffBlock";
import { PermissionPrompt } from "./renderers/PermissionPrompt";
import { DesktopQuestion } from "./DesktopQuestion";
import { ToolCall } from "./renderers/ToolCall";
import { groupTranscriptRows, kindOf, ToolRun, transcriptRowKey } from "./toolRun";
import { currentToolLabel, resultsByCall } from "./toolLine";
import { TurnError } from "./renderers/TurnError";
import { AnnotationCard, annotationTargetId } from "./renderers/AnnotationCard";
import { AnnotationJumpContext, AnnotationLinkContext, useAnnotationNavigation, useAnnotationSource } from "./annotationNavigation";
import { NoticeRow } from "./renderers/NoticeRow";
import { ChildActivity } from "./renderers/ChildActivity";
import { hideFileChanges, markBackgrounded, nestActivities, withReasoning, type ChildNode } from "./runtimeActivity";
import { useReasoningStore } from "../../store/reasoningStore";
import { undeliveredQueued } from "../../lib/conversation";
import { useTranscriptStore } from "../../store/transcriptStore";
import { dayDividers, messageTimes, useToday } from "./messageTimes";
import { projectTurns } from "./turnActivity";
import { RevealTaskContext, TurnList, useFocusReturn, useTurnChoices } from "./TurnList";
import { AnnotationContextMenu, type AnnotationMenuState } from "./AnnotationContextMenu";
import { ReaderWorkspace, type FilesList, type FollowUpsList } from "./ReaderWorkspace";
import { FollowUpCaptureDialog, followUpCaptureRefusal, type FollowUpCaptureRequest } from "../../features/followUps/FollowUpCaptureDialog";
import type { FileTabRoute } from "../../features/fileTabs/useFileTabRoute";
import type { PanelSlots } from "./AgentStage";
import { mergeThinkTankResults, THINK_TANK_RESULT_KIND, ThinkTankResultRow } from "./thinkTankResults";
import { useThinkTankResults } from "../../api/thinkTanks";
import type { FileLink } from "./renderers/filePath";
import { useAnnotationStore } from "../../store/annotationStore";
import { useAgentStore } from "../../store/agentStore";
import { useHeldStore } from "../../store/heldStore";
import { readWithdrawnRecovery, withdrawHeldMessage } from "../../lib/heldMessage";
import { WorkingIndicator } from "./WorkingIndicator";
import { useUiStore } from "../../store/uiStore";
import { RecoveryOffer } from "./RecoveryOffer";
import { ChatQueue } from "./ChatQueue";
import { QueuedInput } from "./QueuedInput";

const NO_QUEUED: never[] = [];

// fileTabs/onOpenFile are per-surface, exactly as annotationsEnabled already is
// (TS-08.R57). The agent and archived-agent screens pass their route's saved file
// tabs and a handler that opens a tab there; the dashboard chat pane
// passes no tabs and a handler that navigates to the agent screen instead,
// which is that pane's existing route to the full surface (FS-03.R53).
// The desktop composer owns background-task control; transcripts stay read-only.
// reveal names an event the caller is about to scroll to; a fresh object per request.
export function TranscriptView({ agentId, events, sourceActive = false, annotationsEnabled = true, forkActionsEnabled = false, busy = false, fileTabs, onOpenFile, reveal = null, searchReveal = null, readingSearch = false, inlineDiffs = false, panelSlots, filesList, followUpsList, sharedRoot = "" }: { agentId: string; events: TranscriptEvent[]; sharedRoot?: string; sourceActive?: boolean; annotationsEnabled?: boolean; forkActionsEnabled?: boolean; busy?: boolean; fileTabs?: FileTabRoute; onOpenFile?: (link: FileLink | null) => void; taskControl?: boolean; reveal?: { seq: number } | null; searchReveal?: SearchReveal | null; readingSearch?: boolean; inlineDiffs?: boolean; panelSlots?: PanelSlots; filesList?: FilesList; followUpsList?: FollowUpsList }) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const contentRef = useRef<HTMLDivElement>(null);
  const atBottomRef = useRef(!readingSearch);
  const readingRef = useRef(readingSearch);
  const readingIdentity = `${agentId}:${searchReveal?.key ?? (readingSearch ? "pending" : "")}`;
  const previousReading = useRef(readingIdentity);
  const wasReading = useRef(readingSearch);
  if (previousReading.current !== readingIdentity) {
    previousReading.current = readingIdentity;
    readingRef.current = readingSearch;
    if (readingSearch) atBottomRef.current = false;
  }
  useLayoutEffect(() => {
    if (wasReading.current && !readingSearch) {
      readingRef.current = false;
      atBottomRef.current = true;
      setAtBottom(true);
      if (scrollRef.current) scrollRef.current.scrollTop = scrollRef.current.scrollHeight;
    }
    wasReading.current = readingSearch;
  }, [readingIdentity, readingSearch]);
  const lastTopRef = useRef(0);
  const [atBottom, setAtBottom] = useState(!readingSearch);
  const [menu, setMenu] = useState<AnnotationMenuState | null>(null);
  const [capture, setCapture] = useState<FollowUpCaptureRequest | null>(null);
  const addAnnotation = useAnnotationStore((state) => state.add);
  const pushError = useUiStore((state) => state.pushError);
  // The queued follow-up renders beside the event list, never inside it: the
  // server sends no event for a message it has not delivered (TS-08.R56).
  const held = useHeldStore((state) => state.byAgent[agentId]);
  const heldAttachments = useHeldStore((state) => state.attachmentsByAgent[agentId] ?? []);
  const queuedInput = undeliveredQueued(useHeldStore((state) => state.queuedByAgent[agentId]) ?? NO_QUEUED, events);
  const recovery = useHeldStore((state) => state.recoveryByAgent[agentId]);
  const queue = useHeldStore((state) => state.queueSnapshotByAgent[agentId]);
  const agent = useAgentStore(state => state.agents[agentId]);
  const connection = useUiStore(state => state.connection);
  const recoveryUnread = useHeldStore((state) => state.recoveryUnreadByAgent[agentId]);
  const reasoning = useReasoningStore((state) => state.byAgent[agentId]?.spans);

  // Annotating is a right-click action on the event under the pointer: it captures the
  // highlighted text when there is a selection inside that event, otherwise the whole event.
  const openMenu = (mouse: MouseEvent<HTMLDivElement>, event: TranscriptEvent) => {
    const annotatable = annotationsEnabled && canAnnotate(event);
    // Message actions belong to the desktop chat only; the menu and the hover
    // row share one descriptor (FS-01.R60, TS-08.R171).
    const actions = forkActionsEnabled ? messageActionsFor(events, event, cloneAffordance, editAgent) : null;
    const followUp = followUpsList && canFollowUp(event) ? followUpsList : undefined;
    if (!annotatable && !actions && !followUp) return;
    const selected = selectionWithin(mouse.currentTarget);
    mouse.preventDefault();
    const draft = eventDraft(event, selected);
    setMenu({
      x: mouse.clientX,
      y: mouse.clientY,
      label: selected ? "Annotate selection" : "Annotate whole event",
      copy: selected ? () => copyText(selected, pushError) : undefined,
      annotate: annotatable ? () => addAnnotation(agentId, draft) : undefined,
      followUp: followUp ? () => setCapture(followUpCapture(followUp.project, agentId, event, selected)) : undefined,
      link: claimWebLink(mouse),
      onOpenInBrowser: (path) => openFileInBrowser(agentId, path),
      fork: actions ? [
        { label: "Copy message", select: () => { void copyText(actions.copy, pushError); } },
        ...[actions.fork].filter((item): item is ForkAction => item !== null).map((item) => ({
          label: item.label,
          disabled: !item.available,
          description: item.available ? undefined : item.reason,
          select: () => { if (item.available) setForkConfirm(item); },
        })),
        ...(actions.edit ? [{
          label: "Edit",
          disabled: !actions.edit.available,
          description: actions.edit.available ? undefined : actions.edit.reason,
          select: () => { if (actions.edit?.available) openEdit(actions.edit.seq); },
        }] : []),
      ] : undefined,
    });
  };
  const [forkConfirm, setForkConfirm] = useState<ForkAction | null>(null);
  const cloneAffordance = useAgentStore((state) => state.agents[agentId]?.clone);
  const editAgent = useAgentStore((state) => state.agents[agentId]);
  // The message open for Edit (FS-01.R61); it closes when its row is replaced.
  const [editingSeq, setEditingSeq] = useState<number | null>(null);
  const openEdit = (seq: number) => {
    atBottomRef.current = false;
    setAtBottom(false);
    setEditingSeq(seq);
  };
  const closeEdit = () => {
    const seq = editingSeq;
    setEditingSeq(null);
    if (seq === null) return;
    requestAnimationFrame(() => scrollRef.current?.querySelector<HTMLElement>(`[data-seq="${seq}"] button[aria-label="Edit"]`)?.focus());
  };
  useEffect(() => {
    if (editingSeq !== null && !events.some((event) => event.seq === editingSeq && !event.activity_id)) setEditingSeq(null);
  }, [events, editingSeq]);
  // An edit that did not apply, offered back from the snapshot (FS-01.R61).
  const editRecovery = forkActionsEnabled ? editAgent?.edit_recovery : undefined;
  const editRecoveryEvent = editRecovery ? events.find((event) => event.seq === editRecovery.message_seq && !event.activity_id) : undefined;
  const editRecoveryAction = editRecoveryEvent ? editActionFor(events, editRecoveryEvent, editAgent) : null;
  const renderActions = forkActionsEnabled ? (event: TranscriptEvent) => {
    const actions = messageActionsFor(events, event, cloneAffordance, editAgent);
    if (!actions || (actions.edit && actions.edit.seq === editingSeq)) return null;
    return <MessageActionRow actions={actions} time={times.get(event.seq as number)} onFork={setForkConfirm} onEdit={(edit) => openEdit(edit.seq)} />;
  } : undefined;

  // Only a move toward older content leaves the bottom. A row whose height
  // settles after render (a diagram, an image) grows the list, and the browser's
  // compensating scroll is not the reader scrolling away (FS-03.R3).
  const onScroll = () => {
    const el = scrollRef.current;
    if (!el) return;
    if (readingRef.current) { atBottomRef.current = false; setAtBottom(false); return; }
    const stuck = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
    const pinned = stuck || (atBottomRef.current && el.scrollTop >= lastTopRef.current);
    lastTopRef.current = el.scrollTop;
    atBottomRef.current = pinned;
    setAtBottom(pinned);
    if (pinned && !stuck) el.scrollTop = el.scrollHeight;
  };

  useEffect(() => {
    const el = scrollRef.current;
    if (el && atBottomRef.current) el.scrollTop = el.scrollHeight;
  }, [events, busy, reasoning]);

  // Late-settling rows change no event, so follow the content's own size.
  useEffect(() => {
    const el = scrollRef.current;
    const content = contentRef.current;
    if (!el || !content || typeof ResizeObserver === "undefined") return undefined;
    const observer = new ResizeObserver(() => {
      if (atBottomRef.current) el.scrollTop = el.scrollHeight;
    });
    observer.observe(content);
    return () => observer.disconnect();
  }, []);

  const results = useThinkTankResults(agentId);
  const settled = useTranscriptStore((state) => Boolean(state.settled[agentId]));
  const merged = withReasoning(markBackgrounded(mergeThinkTankResults(events, results.data, settled)), reasoning);
  const choices = useTurnChoices(agentId);
  const [taskReveal, setTaskReveal] = useState<{ seq: number }>();
  const annotation = useAnnotationNavigation(events, agentId, (seq) => {
    atBottomRef.current = false;
    setAtBottom(false);
    const turn = projectTurns(nestActivities(merged)).find((item) => item.seqs.has(seq));
    if (turn?.completed) choices.setOpen(turn.key, true);
    setTaskReveal({ seq });
  }, scrollRef);
  // A view without a Files tab keeps diffs inline (FS-03.R87).
  const nested = nestActivities(inlineDiffs ? merged : hideFileChanges(merged, reveal?.seq, annotation.jump?.seq));
  const turns = projectTurns(nested);
  const times = messageTimes(turns);
  const days = dayDividers(turns, useToday());
  const renderEvents = eventRenderer({
    agentId,
    results: resultsByCall(nested),
    onAnnotate: (draft) => addAnnotation(agentId, draft),
    onContextMenu: openMenu,
    onOpenFile,
    onOpenInBrowser: (path) => openFileInBrowser(agentId, path),
    renderActions,
  });
  useEffect(() => {
    const revealTask = (event: Event) => {
      const detail = (event as CustomEvent<{ agentId: string; seq: number }>).detail;
      if (detail.agentId !== agentId) return;
      setTaskReveal({ seq: detail.seq });
      const turn = projectTurns(nested).find((item) => item.seqs.has(detail.seq));
      if (turn) choices.setOpen(turn.key, true);
      requestAnimationFrame(() => requestAnimationFrame(() => {
        const target = contentRef.current?.querySelector<HTMLElement>(`[data-seq="${detail.seq}"]`);
        if (!target) return;
        target.tabIndex = -1;
        target.scrollIntoView({ block: "center" });
        target.focus({ preventScroll: true });
      }));
    };
    window.addEventListener("chuck-reveal-task", revealTask);
    return () => window.removeEventListener("chuck-reveal-task", revealTask);
  }, [agentId, nested, choices.setOpen]);
  const trackFocus = useFocusReturn(scrollRef);
  // A Files-tab Diff reveal opens the completed turn hiding that row before the
  // caller scrolls to it.
  const { setOpen } = choices;
  useLayoutEffect(() => {
    if (!reveal) return;
    const turn = projectTurns(nested).find((item) => item.completed && item.seqs.has(reveal.seq));
    if (turn) setOpen(turn.key, true);
    // Only a new reveal request reopens; later updates must not undo a close.
  }, [reveal]);

  const revealedSearch = useRef("");
  useLayoutEffect(() => {
    if (!searchReveal) { revealedSearch.current = ""; return; }
    const identity = `${agentId}:${searchReveal.key}`;
    if (revealedSearch.current === identity) return;
    const source = merged.find((event) => eventSourceSeqs(event).some((seq) => searchReveal.ranges.some((range) => range.seq === seq)));
    if (!source) return;
    revealedSearch.current = identity;
    readingRef.current = true;
    atBottomRef.current = false;
    setAtBottom(false);
    setTaskReveal({ seq: Number(source.seq) });
    const turn = projectTurns(nested).find((item) => item.seqs.has(Number(source.seq)));
    if (turn) setOpen(turn.key, true);
    const frame = requestAnimationFrame(() => requestAnimationFrame(() => {
      const target = contentRef.current?.querySelector<HTMLElement>("[data-search-passage]") ?? contentRef.current?.querySelector<HTMLElement>("[data-search-event]");
      if (!target) return;
      // Nested native activity has its own existing disclosure.
      for (const detail of Array.from(contentRef.current?.querySelectorAll("details") ?? [])) {
        if (detail.contains(target)) detail.open = true;
      }
      target.tabIndex = -1;
      target.scrollIntoView({ block: "center" });
      target.focus({ preventScroll: true });
    }));
    return () => cancelAnimationFrame(frame);
  }, [agentId, searchReveal]);

  const jumpToLatest = () => {
    readingRef.current = false;
    atBottomRef.current = true;
    setAtBottom(true);
    const el = scrollRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  };

  return (
    <SearchPassageContext.Provider value={searchReveal}><SharedRootContext.Provider value={sharedRoot}><MessageEditContext.Provider value={{ seq: editingSeq, close: closeEdit }}><div className="transcript-wrap" data-ui="transcript">
      <div className="transcript-view" data-slot="list" ref={scrollRef} tabIndex={-1} onScroll={onScroll} onFocus={trackFocus}>
        <div ref={contentRef}>
          <AnnotationLinkContext.Provider value={annotation.link}>
            <AnnotationJumpContext.Provider value={annotation.jump}>
              <RevealTaskContext.Provider value={taskReveal}>
                <TurnList agentId={agentId} events={nested} days={days} choices={choices} renderEvents={(list) => renderEvents(list, [], 1)} />
              </RevealTaskContext.Provider>
            </AnnotationJumpContext.Provider>
          </AnnotationLinkContext.Provider>
          {results.isError && (
            <p className="form-error" role="status" data-ui="think-tank" data-slot="results-error">
              Think Tank synthesis could not be loaded.{" "}
              <Button type="button" variant="secondary" onClick={() => void results.refetch()}>Retry</Button>
            </p>
          )}
          {busy && <WorkingIndicator tool={currentToolLabel(events)} />}
          {queue?.chat_queue ? <ChatQueue key={agentId} agentId={agentId} snapshot={queue} busy={busy}
            offline={connection === "down" || connection === "reconnecting"}
            quotaBlocked={!!agent?.running && !!agent.quota && agent.quota.continuation_state !== "cancelled"} />
            : held !== undefined && <HeldMessage agentId={agentId} text={held} attachments={heldAttachments} />}
          <QueuedInput agentId={agentId} queued={queuedInput} />
          {forkActionsEnabled && editingSeq === null && (editAgent?.edit_operation?.phase === "rewinding" ||
            editAgent?.edit_operation?.phase === "preparing" && editAgent.edit_operation.reason) && (
            <div className="transcript-held" data-ui="transcript" data-variant="held" role="status">
              <p className="transcript-held-label">Editing in progress</p>
              <p className="transcript-held-text">{editAgent.edit_operation.reason || "Chuck is confirming the conversation with the provider."}</p>
            </div>
          )}
          {editRecovery && editingSeq === null && (
            <EditRecoveryNotice
              key={editRecovery.request_id}
              agentId={agentId}
              recovery={editRecovery}
              canEdit={editRecoveryAction?.available === true}
              onEdit={() => openEdit(editRecovery.message_seq)}
            />
          )}
          {!queue?.recoveries && recovery && <RecoveryOffer key={recovery.request_id} agentId={agentId} recovery={recovery} />}
          {!recovery && recoveryUnread && (
            <div className="transcript-held" data-ui="transcript" data-variant="held">
              <p className="transcript-held-error" role="alert">{recoveryUnread > 1 ? "Still could not load the withdrawn message — try again shortly." : "Withdrawn, but the message and its attachments could not be loaded."}</p>
              <div className="transcript-held-actions"><button type="button" className="ad-button-secondary" onClick={() => void readWithdrawnRecovery(agentId)}>Load withdrawn message</button></div>
            </div>
          )}
        </div>
      </div>
      {!atBottom && editingSeq === null && (
        <button type="button" className="jump-to-latest ad-button-secondary" onClick={jumpToLatest}>
          Jump to latest
        </button>
      )}
      <ReaderWorkspace
        key={agentId}
        agentId={agentId}
        tabs={fileTabs}
        annotationsEnabled={annotationsEnabled}
        sourceActive={sourceActive}
        panelSlots={panelSlots}
        filesList={filesList}
        followUpsList={followUpsList}
        onReturnFocus={() => scrollRef.current?.focus()}
      />
      <AnnotationContextMenu menu={menu} onClose={() => setMenu(null)} />
      {capture && <FollowUpCaptureDialog request={capture} onClose={() => setCapture(null)} />}
      {forkActionsEnabled && <ForkConfirmDialog agentId={agentId} action={forkConfirm} onClose={() => setForkConfirm(null)} />}
    </div></MessageEditContext.Provider></SharedRootContext.Provider></SearchPassageContext.Provider>
  );
}


// A follow-up may park any recorded message or passage, including an assigned
// annotation batch, whose instructions are copied without consuming it (FS-23.R2).
function canFollowUp(event: TranscriptEvent) {
  const kind = String(event.kind ?? event.type ?? "");
  return event.seq != null && !["session_meta", "permission_resolved", "turn_end"].includes(kind);
}

export function followUpCapture(project: string, agentId: string, event: TranscriptEvent, selected: string | null): FollowUpCaptureRequest {
  const seq = Number(event.seq);
  const kind = String(event.kind ?? event.type ?? "");
  const raw = event.text ?? event.delta ?? event.new_text ?? event.content ?? JSON.stringify(event, null, 2);
  const exactSelection = selected ?? (typeof raw === "string" ? raw : JSON.stringify(raw, null, 2));
  if (kind === "annotation") {
    const annotations = Array.isArray(event.annotations) ? event.annotations as Array<Record<string, unknown>> : [];
    const excerpt = selected ?? annotations.map((annotation) => String(annotation.excerpt ?? "")).filter(Boolean).join("\n\n");
    const instruction = [...annotations.map((annotation) => String(annotation.instruction ?? "").trim()), String(event.overall_instruction ?? "").trim()]
      .filter(Boolean).join("\n");
    return {
      project, originAgentId: agentId, selection: excerpt, annotationInstruction: instruction || undefined,
      source: { kind: "annotation", label: "Annotation", excerpt, agent_id: agentId, seq_from: seq, seq_to: seq },
      refusal: followUpCaptureRefusal(excerpt),
    };
  }
  const excerpt = exactSelection;
  return {
    project, originAgentId: agentId, selection: excerpt,
    source: { kind: "passage", label: selected ? "Selected passage" : "Message", excerpt, agent_id: agentId, seq_from: seq, seq_to: seq },
    refusal: followUpCaptureRefusal(excerpt),
  };
}

// eventRenderer is the one row renderer for the root list and every nested
// child (TS-08.R59). A Think Tank room reuses it for each attempt's retained
// activity, scoped to that attempt's source agent (TS-14.R15).
export function eventRenderer({ agentId, results, onAnnotate, onContextMenu, onOpenFile, onOpenInBrowser, renderActions }: {
  agentId: string;
  // Every tool result in the rendered transcript (resultsByCall), so a call in
  // one turn part reads a result recorded in another (TS-08.R147).
  results: Map<string, TranscriptEvent>;
  onAnnotate: (draft: AnnotationDraft) => void;
  onContextMenu: (mouse: MouseEvent<HTMLDivElement>, event: TranscriptEvent) => void;
  onOpenFile?: (link: FileLink | null) => void;
  onOpenInBrowser?: (path: string) => Promise<unknown>;
  // The desktop chat's message action row for a row's event (FS-01.R60).
  renderActions?: (event: TranscriptEvent) => ReactNode;
}) {
  const renderEvents =(list: TranscriptEvent[], ancestry: string[], depth: number): ReactNode =>
    groupTranscriptRows(list, results).map((row, index) => {
      if (row.kind === "tool-run") {
        return (
          <ToolRun
            key={`run-${transcriptRowKey(row.events[0], index)}`}
            events={row.events}
            results={row.results}
            boundary={row.boundary}
            renderEvent={(event, eventIndex, result) => (
              <TranscriptEventFrame
                agentId={agentId}
                event={event}
                result={result}
                key={transcriptRowKey(event, eventIndex)}
                onAnnotate={onAnnotate}
                onContextMenu={onContextMenu}
                onOpenFile={onOpenFile}
                onOpenInBrowser={onOpenInBrowser}
                className="tool-run-event"
              />
            )}
          />
        );
      }
      if (kindOf(row.event) === "activity") {
        return <ChildActivity key={transcriptRowKey(row.event, index)} node={row.event.node as ChildNode} ancestry={ancestry} depth={depth} renderEvents={renderEvents} />;
      }
      return (
        <TranscriptEventFrame
          agentId={agentId}
          event={row.event}
          key={transcriptRowKey(row.event, index)}
          onAnnotate={onAnnotate}
          onContextMenu={onContextMenu}
          onOpenFile={onOpenFile}
          onOpenInBrowser={onOpenInBrowser}
          actions={renderActions?.(row.event)}
        />
      );
    });
  return renderEvents;
}

// HeldMessage is the pending tail: the message the person submitted while the
// agent was working, which is not yet sent and not yet seen by the agent. It must
// read that way rather than as a sent message awaiting a reply — the failure mode
// is believing the agent already has it — and it carries its own withdraw
// affordance (FS-03.R48, TS-08.R56, INV §8).
function HeldMessage({ agentId, text, attachments }: { agentId: string; text: string; attachments: AttachmentDescriptor[] }) {
  const [error, setError] = useState<string | null>(null);
  return (
    <div className="transcript-held" data-ui="transcript" data-variant="held">
      <p className="transcript-held-label">Queued — sends when this turn ends</p>
      <p className="transcript-held-text">{text}</p>
      <MessageAttachments agentId={agentId} attachments={attachments} />
      <button
        type="button"
        className="transcript-held-withdraw ad-button-secondary"
        onClick={() => {
          setError(null);
          withdrawHeldMessage(agentId).catch(() => setError("Could not withdraw — it may already have been sent."));
        }}
      >
        Withdraw
      </button>
      {error && <p className="transcript-held-error" role="alert">{error}</p>}
    </div>
  );
}

function TranscriptEventFrame({ agentId, event, result, onAnnotate, onContextMenu, onOpenFile, onOpenInBrowser, actions, className = "transcript-item" }: {
  agentId: string;
  actions?: ReactNode;
  event: TranscriptEvent;
  result?: TranscriptEvent;
  onAnnotate: (draft: AnnotationDraft) => void;
  onContextMenu: (mouse: MouseEvent<HTMLDivElement>, event: TranscriptEvent) => void;
  onOpenFile?: (link: FileLink | null) => void;
  onOpenInBrowser?: (path: string) => Promise<unknown>;
  className?: string;
}) {
  const annotationSource = useAnnotationSource(event.seq);
  const search = useContext(SearchPassageContext);
  const matched = eventSourceSeqs(event).some((seq) => search?.ranges.some((range) => range.seq === seq));
  const suppressedText = String(event.prompt_text ?? "");
  const suppressedMatches = (search?.ranges ?? []).filter((range) => range.seq === event.prompt_seq).flatMap((range) => {
    const start = utf8Offset(suppressedText,range.start_byte),end=utf8Offset(suppressedText,range.end_byte);
    return start === null || end === null ? [] : [suppressedText.slice(start,end)];
  });
  return (
    // data-seq lets the Files tab's "Diff" action scroll to this event
    // (present only when the event carries a runtime seq).
    <div
      ref={annotationSource}
      className={className}
      data-slot="event"
      data-variant={variantOf(event)}
      data-seq={event.seq ?? undefined}
      data-search-event={matched ? "true" : undefined}
      data-actions={actions ? "true" : undefined}
      onContextMenu={(mouse) => onContextMenu(mouse, event)}
    >
      <SearchEventContext.Provider value={event}><ErrorBoundary
        label="message"
        fallback={<pre className="tool-block tool-result-error">Failed to render this event.</pre>}
      >
        <TranscriptItem agentId={agentId} event={event} result={result} onAnnotate={onAnnotate} onOpenFile={onOpenFile} onOpenInBrowser={onOpenInBrowser} />
        {suppressedMatches.map((text,index) => <p key={index} data-search-passage="true" data-search-excerpt="true">Matched source: {text}</p>)}
      </ErrorBoundary></SearchEventContext.Provider>
      {actions}
    </div>
  );
}

type TranscriptVariant = "assistant" | "user" | "tool-call" | "diff" | "permission" | "error" | "turn" | "backend-switch" | "fork-boundary" | "annotation" | "notice" | "thinking" | "unknown";


function variantOf(event: TranscriptEvent): TranscriptVariant {
  const kind = String(event.kind ?? event.type ?? "");
  if (kind === "assistant_text") return "assistant";
  if (kind === "user_text") return "user";
  if (kind === "tool_call") return "tool-call";
  if (kind === "diff") return "diff";
  if (kind === "permission_request" || kind === "permission_resolved" || kind === "question_request" || kind === "question_resolved") return "permission";
  if (kind === "error") return "error";
  if (kind === "turn_end") return "turn";
  if (kind === "backend_switch") return "backend-switch";
  if (kind === "fork_boundary") return "fork-boundary";
  if (kind === "annotation") return "annotation";
  if (kind === "notice") return "notice";
  if (kind === "reasoning") return "thinking";
  return "unknown";
}

function AnnotationRow({ event }: { event: TranscriptEvent }) {
  const targetId = annotationTargetId(event);
  const recipientName = useAgentStore((state) => (targetId ? state.agents[targetId]?.name : undefined));
  return <AnnotationCard event={event} recipientName={recipientName} />;
}

function TranscriptItem({ agentId, event, result, onAnnotate, onOpenFile, onOpenInBrowser }: { agentId: string; event: TranscriptEvent; result?: TranscriptEvent; onAnnotate: (draft: AnnotationDraft) => void; onOpenFile?: (link: FileLink | null) => void; onOpenInBrowser?: (path: string) => Promise<unknown> }) {
  const kind = String(event.kind ?? event.type ?? "");
  const edit = useContext(MessageEditContext);
  if (kind === "user_text" && edit.seq !== null && edit.seq === event.seq && !event.activity_id) return <MessageEditor agentId={agentId} event={event} />;
  if (kind === "assistant_text") return <AssistantText event={event} onOpenFile={onOpenFile} agentId={agentId} onOpenInBrowser={onOpenInBrowser} />;
  if (kind === "user_text")
    return (
      <article className="message user-message" data-ui="transcript" data-variant="user" onCopy={copyRecordedSelection}>
        {event.status_check ? <span>Check parent status</span> : <UserMessageText text={String(event.text ?? "")} onOpenFile={onOpenFile} />}
        <MessageAttachments agentId={agentId} attachments={event.attachments ?? []} />
        {event.steer_pending ? <div><small>Steer delivery unconfirmed</small></div> : null}
      </article>
    );
  if (kind === "assistant_image") return <article className="message assistant-message" data-ui="transcript" data-variant="assistant"><AssistantImageRow agentId={agentId} attachment={event.attachment} path={typeof event.path === "string" ? event.path : undefined} name={typeof event.name === "string" ? event.name : undefined} error={typeof event.error === "string" ? event.error : undefined} /></article>;
  if (kind === "permission_request") return <PermissionPrompt agentId={agentId} event={event} />;
  if (kind === "question_request") return <DesktopQuestion agentId={agentId} event={event} />;
  if (kind === "diff") return <DiffBlock event={event} onAnnotate={onAnnotate} onOpenFile={onOpenFile} />;
  if (kind === "tool_call") return <ToolCall event={event} result={result} />;
  if (kind === "error") return <TurnError event={event} />;
  if (kind === "annotation") return <AnnotationRow event={event} />;
  if (kind === "notice") return <NoticeRow event={event} />;
  if (kind === "reasoning") return <p className="thinking-text">{String(event.text ?? "")}</p>;
  if (kind === "turn_end") return <hr className="turn-end" />;
  if (kind === THINK_TANK_RESULT_KIND) return <ThinkTankResultRow event={event} />;
  if (kind === "backend_switch") {
    const from = String(event.from ?? "");
    const to = String(event.to ?? "");
    return <div className="backend-switch-divider">{from} {"->"} {to}</div>;
  }
  if (kind === "fork_boundary") return <ForkBoundary sourceId={String(event.forked_from_agent_id ?? "")} />;
  // permission_resolved is folded into its prompt by the store; nothing to render.
  // A conversation revision is metadata; its readers refetch active history (TS-03.R91).
  if (kind === "permission_resolved" || kind === "question_resolved" || kind === "session_meta" || kind === "conversation_revision") return null;
  return <pre className="tool-block">{JSON.stringify(event, null, 2)}</pre>;
}

// ForkBoundary marks where a clone's copied history ends (FS-01.R36).
function ForkBoundary({ sourceId }: { sourceId: string }) {
  const source = useAgentStore((state) => state.agents[sourceId]?.name);
  return <div className="backend-switch-divider">Cloned from {source || "another agent"}</div>;
}

