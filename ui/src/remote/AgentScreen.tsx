import { AutoGrowTextarea, ConfirmDialog, VisuallyHidden } from "../components/ui";
import { StopAgentDialog } from "./StopAgentDialog";
import { agentStatus } from "../lib/agentStatus";
import { createContext, Fragment, useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode, type RefObject } from "react";
import { flushSync } from "react-dom";
import { keepPreviousData, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  cancelTurn,
  archiveAgent,
  cloneAgent,
  decidePermission,
  getHeldPrompt,
  getTrackedFiles,
  QUEUED_FOR_ASSIGNMENT_NOTICE,
  probeFileContent,
  renameAgent,
  getTranscriptWindow,
  resumeAgent,
  setSessionConfig,
  stopAgent,
  switchRuntime,
  updateAgentIdentity,
  type QueuedPrompt,
  type HeldPrompt,
  type TrackedFilesResult,
} from "../api/client";
import { QueuedInput } from "../components/chat/QueuedInput";
import { RunningTaskControls } from "../components/chat/RunningTasks";
import type { AgentState, AnnotationDraft, AttachmentDescriptor, QuestionRequest, TranscriptEvent } from "../api/types";
import type { TranscriptWindow } from "../api/client";
import { QuestionCard } from "../components/chat/renderers/QuestionCard";
import { useAnnotationStore } from "../store/annotationStore";
import { useReasoningStore } from "../store/reasoningStore";
import { foldTranscript, normalizeEvent, undeliveredQueued } from "../store/transcriptStore";
import { WorkingIndicator } from "../components/chat/WorkingIndicator";
import { AssistantText } from "../components/chat/renderers/AssistantText";
import { DiffBlock } from "../components/chat/renderers/DiffBlock";
import { AnnotationCard, annotationTargetId } from "../components/chat/renderers/AnnotationCard";
import { AnnotationJumpContext, AnnotationLinkContext, useAnnotationNavigation, useAnnotationSource } from "../components/chat/annotationNavigation";
import { FileViewerView } from "../components/chat/FileViewer";
import { MenuPortalContext } from "../components/ui/PointerContextMenu";
import type { FileLink } from "../components/chat/renderers/filePath";
import { FileTabsNotice, FileTabsReader } from "../features/fileTabs/FileTabs";
import { ownerKey, pathKey } from "../features/fileTabs/model";
import { fileTabs as savedFileTabs, useFileTabsStore } from "../features/fileTabs/store";
import { useFileTabSet } from "../features/fileTabs/useFileTabSet";
import { canAnnotate, eventDraft, selectionWithin } from "../lib/annotations";
import { NoticeRow } from "../components/chat/renderers/NoticeRow";
import { ToolCall } from "../components/chat/renderers/ToolCall";
import { currentToolLabel, resultsByCall } from "../components/chat/toolLine";
import { groupTranscriptRows, ToolRun, transcriptRowKey } from "../components/chat/toolRun";
import { hideFileChanges, markBackgrounded, nestActivities, withReasoning, type ChildNode } from "../components/chat/runtimeActivity";
import { carryLeadKey, projectTurns } from "../components/chat/turnActivity";
import { ChildActivity } from "../components/chat/renderers/ChildActivity";
import { RevealTaskContext, TurnList, useFocusReturn, useTurnChoices } from "../components/chat/TurnList";
import { PhoneAnnotationButton, PhoneAnnotations, usePhoneAnnotationDelivery } from "./AnnotationForm";
import { useConnection, watchReasoning, type OpenTranscript } from "./connection";
import { getRuntimeOptions } from "./api";
import { navigate, navigationFromHere, usePhoneOverlay } from "./router";
import { PhoneIcon } from "./PhoneIcon";
import { PhoneSheet } from "./PhoneSheet";
import { usePullUpRefresh } from "./pullUpRefresh";
import { recallPlace, rememberPlace } from "./scrollMemory";
import { bumpChatDraftRevision, getChatDraft, setChatDraft, subscribeChatDraft } from "../components/chat/drafts";
import { useAutocomplete } from "../components/chat/autocomplete";
import { InlinePickLayer } from "../components/chat/InlinePickLayer";
import { expandPicks, writePickClipboard, type InlinePick } from "../components/chat/inlinePicks";
import { useInlinePicks } from "../components/chat/useInlinePicks";
import { reconcileRecoverySettlement, refreshInputQueries, withdrawHeldMessage } from "../lib/heldMessage";
import { useInputDelivery } from "../components/chat/useInputDelivery";
import { RecoveryOffer } from "../components/chat/RecoveryOffer";
import { ChatQueue } from "../components/chat/ChatQueue";
import { addFiles, useDroppedFiles, ATTACHMENT_RESTORE_NOTICE, DROP_READING_NOTICE, attachmentErrorForStorage, hasPersistedAttachmentDraft, isPreviewImage, persistAttachments, restoreAttachments, subscribeAttachmentDraft, touchAttachmentDraft, type DraftAttachment } from "../components/chat/attachments";
import { AssistantImageRow, DraftAttachments, MessageAttachments } from "../components/chat/AttachmentView";
import { ContextBar } from "../components/grid/ContextBar";
import { SubscriptionQuotaDisclosure } from "../components/chat/SubscriptionQuotaDisclosure";
import { GroupPicker, groupNameError, projectGroupLabels } from "../components/ui/GroupPicker";
import { useProjects, useRoles } from "../api/config";
import { agentName } from "../lib/labels";
import { personaIdentityLabel } from "../lib/personas";
import type { RoleResponse } from "../schemas/role";
import { decodeQuotaState } from "../lib/quota";
import { QuotaBanner } from "../components/agent/QuotaBanner";
import { QuotaHpBar } from "./QuotaHpBar";
import { PEER_STOP_CONSEQUENCE, peerLabel, peerLabelPeers, peerStopRequest } from "../lib/peerStop";
import { hostNoun } from "../lib/host";

// The phone reads a bounded window, shows at most EARLIER_PAGES older ones on
// View more, and keeps the next older one read ahead but unshown (FS-20.R13).
const TRANSCRIPT_PAGE = 1500;
const EARLIER_PAGES = 3;
const EARLIER_EVENTS = TRANSCRIPT_PAGE * EARLIER_PAGES;
const EARLIER_BYTES = 6 * 1024 * 1024;
const LIVE_BYTES = 2 * 1024 * 1024;
const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));
const reloadPage = () => window.location.reload();
const isAtLatest = () => window.scrollY + window.innerHeight >= document.documentElement.scrollHeight - 48;

const eventEncoder = new TextEncoder();
const eventBytes = new WeakMap<TranscriptEvent, number>();

function encodedEventBytes(event: TranscriptEvent) {
  let size = eventBytes.get(event);
  if (size === undefined) {
    size = eventEncoder.encode(JSON.stringify(event)).byteLength;
    eventBytes.set(event, size);
  }
  return size;
}

function retainTail(events: TranscriptEvent[], maxEvents: number, maxBytes: number, keepNewest = false) {
  let bytes = 0;
  let start = events.length;
  while (start > 0 && events.length - start < maxEvents) {
    const size = encodedEventBytes(events[start - 1]);
    if (bytes + size > maxBytes && (start < events.length || !keepNewest)) break;
    bytes += size;
    start--;
  }
  return events.slice(start);
}

function retainEarlier(events: TranscriptEvent[]) {
  const unique = [...new Map(events.map((event) => [event.seq, event])).values()].sort((a, b) => (a.seq ?? 0) - (b.seq ?? 0));
  return retainTail(unique, EARLIER_EVENTS, EARLIER_BYTES, true);
}

export function agentTitle(agent: Pick<AgentState, "name" | "role" | "project">, role?: Partial<RoleResponse>) {
  return agent.name || personaIdentityLabel(agent.role, role);
}

/** requestSummary shows the command or the file a permission is for (FS-20.R12). */
function requestSummary(event: TranscriptEvent): string {
  const args = (event.args ?? {}) as Record<string, unknown>;
  const pick = (...keys: string[]) => keys.map((key) => args[key]).find((value) => typeof value === "string") as string | undefined;
  const command = pick("command", "cmd");
  if (command) return command;
  const path = pick("file_path", "path", "notebook_path");
  if (path) return `${String(event.name ?? "Edit")} ${path}`;
  const text = JSON.stringify(event.args ?? {});
  return text === "{}" ? "" : text;
}

const clip = (text: string, max: number) => (text.length > max ? `${text.slice(0, max)}…` : text);

function PermissionCard({ agent, event, latest, disabled, onSettled }: {
  agent: AgentState;
  event: TranscriptEvent;
  latest: string;
  disabled: boolean;
  onSettled: () => void;
}) {
  const { data: roles } = useRoles();
  const { data: projects } = useProjects();
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const decide = async (decision: "approve" | "deny") => {
    setBusy(true);
    setError(null);
    try {
      await decidePermission(agent.agent_id, String(event.tool_call_id), decision);
    } catch (err) {
      // The first decision wins; a later one learns what happened (FS-20.R24).
      setError(/already resolved/i.test(errorText(err)) ? `Already answered on the ${hostNoun()} or another phone.` : errorText(err));
    } finally {
      setBusy(false);
      onSettled();
    }
  };
  const agents = useConnection((state) => state.agents);
  const peerStop = peerStopRequest(event);
  const peers = peerStop ? peerLabelPeers(peerStop, agents) : [];
  const summary = peerStop ? "" : requestSummary(event);
  return (
    <section className="phone-card phone-decision" aria-label="Permission request">
      <p className="phone-card-kicker">{agentTitle(agent, roles?.[agent.role])} needs permission</p>
      <h2>{peerStop ? `Stop ${agentName(peerStop.target.name)}` : String(event.name ?? "Tool")}</h2>
      {peerStop && (
        <dl className="phone-peer-stop">
          <dt>Requested by</dt>
          <dd>{peerLabel(peerStop.requester, projects, peers)}</dd>
          <dt>Agent to stop</dt>
          <dd>{peerLabel(peerStop.target, projects, peers)}</dd>
        </dl>
      )}
      {summary && <pre className="phone-pre">{clip(summary, 1200)}</pre>}
      {event.reason ? <p>{String(event.reason)}</p> : null}
      {peerStop && <p className="phone-meta">{PEER_STOP_CONSEQUENCE}</p>}
      {latest && (
        <blockquote className="phone-quote">
          <span>Latest message</span>
          {clip(latest, 600)}
        </blockquote>
      )}
      {error && <p className="phone-error">{error}</p>}
      <div className="phone-actions phone-permission-actions">
        <button type="button" disabled={disabled || busy} onClick={() => void decide("deny")}>
          Deny
        </button>
        <button type="button" className="ad-button-primary" disabled={disabled || busy} onClick={() => void decide("approve")}>
          {peerStop ? "Approve once" : "Approve"}
        </button>
      </div>
    </section>
  );
}

/** PhoneQuestionCard pins the oldest pending question like a permission, with
 *  the agent and its latest message (FS-20.R63). The first answer from any
 *  device wins; a lost race refetches and shows the recorded outcome. */
function PhoneQuestionCard({ agent, question, live, latest, disabled, onSettled }: {
  agent: AgentState;
  question: QuestionRequest;
  live: string[];
  latest: string;
  disabled: boolean;
  onSettled: () => void;
}) {
  const { data: roles } = useRoles();
  return (
    <section className="phone-card phone-decision phone-question" aria-label="Agent question">
      <p className="phone-card-kicker">{agentTitle(agent, roles?.[agent.role])} has a question</p>
      {latest && (
        <blockquote className="phone-quote">
          <span>Latest message</span>
          {clip(latest, 600)}
        </blockquote>
      )}
      <QuestionCard agentId={agent.agent_id} event={{ kind: "question_request", ...question } as TranscriptEvent} live={live} disabled={disabled} onSettled={onSettled} />
    </section>
  );
}

/** The phone reader's modal is shown and scrolling is locked only while it is
 *  mounted open, so leaving the screen or archival releases both (INV §1). */
function ReaderModal({ open, dialogRef, onCancel, children }: {
  open: boolean;
  dialogRef: RefObject<HTMLDialogElement>;
  onCancel: () => void;
  children: ReactNode;
}) {
  const cancelRef = useRef(onCancel);
  cancelRef.current = onCancel;
  useEffect(() => {
    const dialog = dialogRef.current;
    if (!open || !dialog) return;
    dialog.showModal();
    const previous = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      dialog.close();
      document.body.style.overflow = previous;
    };
  }, [open, dialogRef]);
  // Menus mount inside the modal dialog, where they stay reachable; Escape then
  // closes the open menu before the reader (FS-20.R56, TS-08.R129). The flag lives
  // only for the Escape keydown that raised it, wherever focus is.
  const [content, setContent] = useState<HTMLDialogElement | null>(null);
  const menuAtEscape = useRef(false);
  const setRef = useCallback((element: HTMLDialogElement | null) => {
    (dialogRef as { current: HTMLDialogElement | null }).current = element;
    setContent(element);
  }, [dialogRef]);
  useEffect(() => {
    if (!open || !content) return;
    const keydown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      menuAtEscape.current = Boolean(content.querySelector(".context-menu"));
      if (!menuAtEscape.current) {
        // An HTML preview replays Escape pressed inside its frame; a replayed key
        // does not cancel a native dialog, so it closes the reader here (FS-03.R82).
        if (!event.isTrusted && event.target instanceof HTMLIFrameElement && content.contains(event.target)) cancelRef.current();
        return;
      }
      event.preventDefault();
      setTimeout(() => { menuAtEscape.current = false; });
    };
    document.addEventListener("keydown", keydown, true);
    return () => document.removeEventListener("keydown", keydown, true);
  }, [open, content]);
  return (
    <dialog ref={setRef} className="phone-file-preview" aria-label="File content"
      onCancel={(event) => {
        if (menuAtEscape.current) {
          event.preventDefault();
          return;
        }
        event.preventDefault();
        onCancel();
      }}>
      <MenuPortalContext.Provider value={content}>{children}</MenuPortalContext.Provider>
    </dialog>
  );
}

// The question ids the runtime holds for the open agent; undefined until read.
const LiveQuestionsContext = createContext<string[] | undefined>(undefined);

/** A question in the list: pinned while pending, inline once resolved, and
 *  Cancelled when the runtime no longer holds an unresolved one. */
function InlineQuestion({ agentId, event }: { agentId: string; event: TranscriptEvent }) {
  const live = useContext(LiveQuestionsContext);
  if (!event.resolved && (!live || live.includes(String(event.question_id ?? "")))) return null;
  return <QuestionCard agentId={agentId} event={event} live={live} />;
}

function PhoneAnnotationRow({ event }: { event: TranscriptEvent }) {
  const targetId = annotationTargetId(event);
  const recipientName = useConnection((state) => (targetId ? state.agents[targetId]?.name : undefined));
  return <AnnotationCard event={event} recipientName={recipientName} />;
}

function EventRow({ agentId, event, result, onAnnotate, onOpenFile }: { agentId: string; event: TranscriptEvent; result?: TranscriptEvent; onAnnotate: (draft: AnnotationDraft) => void; onOpenFile: (link: FileLink) => void }) {
  switch (event.kind) {
    case "user_text":
      return (
        <div className="phone-user">
          {String(event.text ?? "")}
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
      return <InlineQuestion agentId={agentId} event={event} />;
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
function phoneDrawnSource(event: TranscriptEvent) {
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

type SelectedAnnotation = { source: HTMLElement; text: string; seq: number };

// The pencil leaves with the selection, so the captured event holds focus for
// the tray to return to (TS-08.R134). It is focusable only until focus leaves it
// for somewhere other than a dialog, so ordinary taps never focus a message.
function holdReturnFocus(source: HTMLElement) {
  if (!source.hasAttribute("tabindex")) {
    source.tabIndex = -1;
    const release = (event: FocusEvent) => {
      if (event.relatedTarget instanceof Element && event.relatedTarget.closest("[role=dialog]")) return;
      source.removeAttribute("tabindex");
      source.removeEventListener("focusout", release);
    };
    source.addEventListener("focusout", release);
  }
  source.focus({ preventScroll: true });
}

function SelectionPencil({ listRef, onCapture }: { listRef: RefObject<HTMLDivElement | null>; onCapture: (selection: SelectedAnnotation) => void }) {
  const [selected, setSelected] = useState<SelectedAnnotation | null>(null);
  const pressed = useRef<SelectedAnnotation | null>(null);

  const readSelection = useCallback(() => {
    if (pressed.current) return;
    const selection = window.getSelection();
    const node = selection?.rangeCount && !selection.isCollapsed ? selection.getRangeAt(0).commonAncestorContainer : null;
    const element = node instanceof HTMLElement ? node : node?.parentElement;
    const source = element?.closest<HTMLElement>("[data-annotation-seq]");
    const text = source && listRef.current?.contains(source) ? selectionWithin(source) : null;
    setSelected(source && text ? { source, text, seq: Number(source.dataset.annotationSeq) } : null);
  }, [listRef]);

  useEffect(() => {
    document.addEventListener("selectionchange", readSelection);
    return () => document.removeEventListener("selectionchange", readSelection);
  }, [readSelection]);

  const clearPress = () => {
    pressed.current = null;
    readSelection();
  };

  if (!selected?.source.isConnected) return null;
  const capture = (selection: SelectedAnnotation) => {
    pressed.current = null;
    if (!listRef.current?.contains(selection.source)) return;
    window.getSelection()?.removeAllRanges();
    setSelected(null);
    holdReturnFocus(selection.source);
    onCapture(selection);
  };
  return (
    <button
      type="button"
      className="phone-selection-pencil"
      aria-label="Annotate selected text"
      onPointerDown={(event) => {
        if (event.button !== 0) return;
        // Touch can clear the browser's selection before click.
        pressed.current = selected;
        event.preventDefault();
      }}
      onPointerUp={(event) => {
        if (!pressed.current || event.button !== 0) return;
        const rect = event.currentTarget.getBoundingClientRect();
        if (event.clientX < rect.left || event.clientX > rect.right || event.clientY < rect.top || event.clientY > rect.bottom) {
          clearPress();
          return;
        }
        capture(pressed.current);
      }}
      onPointerCancel={clearPress}
      onPointerLeave={(event) => { if (event.pointerType === "mouse" && event.buttons) clearPress(); }}
      onClick={(event) => { if (event.detail === 0) capture(selected); }}
    >
      <PhoneIcon name="annotate" size={17} />
    </button>
  );
}

// renderRows is the phone's row renderer inside the shared turn list: tool runs,
// nested native children and ordinary rows, each one list item (FS-03.R77).
// results maps every tool result in the conversation, so a call reads a result
// recorded in another turn part (TS-08.R147).
function renderRows(agentId: string, list: TranscriptEvent[], results: Map<string, TranscriptEvent>, onAnnotate: (draft: AnnotationDraft) => void, onOpenFile: (link: FileLink) => void, ancestry: string[], depth: number): ReactNode {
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

// The phone stores a span's anchor as the last seq it had seen; place it before
// the first later row of the current window.
function slotAfter(events: TranscriptEvent[], seq: number) {
  const index = events.findIndex((event) => typeof event.seq === "number" && event.seq > seq);
  return index < 0 ? events.length : index;
}

function trackedSpelling(tracked: TrackedFilesResult | undefined, path: string) {
  if (!tracked) return undefined;
  const exact = tracked.files.find((file) => file.path === path);
  if (exact) return exact.path;
  const key = pathKey(path);
  const alias = tracked.files.find((file) => pathKey(file.path) === key);
  if (alias) return alias.path;
  if (!tracked.workspace_root) return undefined;
  const prefix = pathKey(tracked.workspace_root).replace(/\/$/, "") + "/";
  if (!key.startsWith(prefix)) return undefined;
  const relative = key.slice(prefix.length);
  return tracked.files.find((file) => pathKey(file.path) === relative)?.path;
}

// Saved descriptors from an alias spelling keep their identity, cited line and
// positions while taking the tracked spelling (FS-20.R56, TS-13.R22).
function respellSavedTabs(owner: string, tracked: TrackedFilesResult) {
  for (const tab of useFileTabsStore.getState().owners[owner]?.tabs ?? []) {
    const spelling = trackedSpelling(tracked, tab.path);
    if (spelling !== undefined && spelling !== tab.path) savedFileTabs.resolve(owner, tab.id, spelling);
  }
}

export function AgentScreen({ agentId }: { agentId: string }) {
  const { data: roles } = useRoles();
  const agent = useConnection((state) => state.agents[agentId]);
  const rev = useConnection((state) => state.transcriptRev[agentId] ?? 0);
  const epoch = useConnection((state) => state.revisionEpoch[agentId] ?? 0);
  const heldRev = useConnection((state) => state.heldRev[agentId] ?? 0);
  const link = useConnection((state) => state.link);
  const offline = link !== "connected";
  const client = useQueryClient();
  const [text, setText] = useState(() => getChatDraft(agentId));
  const [attachments, setAttachments] = useState<DraftAttachment[]>([]);
  const [attachmentsReady, setAttachmentsReady] = useState(() => !hasPersistedAttachmentDraft(agentId));
  const [attachmentError, setAttachmentError] = useState<string | null>(null);
  const [draggingFiles, setDraggingFiles] = useState(false);
  const attachmentPicker = useRef<HTMLInputElement>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  // The queued acknowledgment belongs to one send. It stays only until that
  // request's delivery reaches history or leaves the prompt read's queue
  // (FS-03.R48/R118). `after` is the last prompt read started before the
  // acceptance; any later read is authoritative even if it never listed the
  // request, so an immediate release or transfer settles it (ARCH-POST028-12).
  const heldReads = useRef(0);
  const [queuedNotice, setQueuedNoticeState] = useState<{ agentId: string; requestId: string; seen: boolean; after: number } | null>(null);
  const setQueuedNotice = useCallback((requestId: string) => setQueuedNoticeState({ agentId, requestId, seen: false, after: heldReads.current }), [agentId]);
  const [acting, setBusy] = useState(false);
  const [quotaCancelError, setQuotaCancelError] = useState<string | undefined>();
  const [stopOpen, setStopOpen] = useState(false);
  const [runtimeOpen, setRuntimeOpen] = useState(false);
  const runtimeOptions = useQuery({ queryKey: ["runtime-options"], queryFn: getRuntimeOptions });
  const [tab, setTab] = useState<"chat" | "files" | "manage">("chat");
  const readerHistory = usePhoneOverlay<"open">(`file:${agentId}`);
  const readerOpen = readerHistory.value === "open";
  const archived = !!agent?.archived;
  const [rename, setRename] = useState("");
  const [diffSeq, setDiffSeq] = useState<number | null>(null);
  const chat = agent?.interface !== "terminal";
  const pull = usePullUpRefresh(tab === "chat" && chat, reloadPage);
  const pullTravel = 1 - (1 - Math.min(pull.progress, 1)) ** 2;
  // This phone's saved file tabs for the agent. Each tab keeps its tracked
  // path as its read key, so Reload asks for exactly that path even when the
  // response names a normalized one (TS-13.R31, FS-20.R56).
  const fileTabs = useFileTabSet(ownerKey("conversation", agentId));
  // Reading the tracked list also respells saved tabs to the indexed path the
  // filtered read accepts, before any reader mounts with the old spelling.
  const trackedFiles = { queryKey: ["tracked-files", agentId, rev], queryFn: () => getTrackedFiles(agentId).then((result) => { respellSavedTabs(fileTabs.owner, result); return result; }) };
  // A transcript revision refetches the list behind the open reader without
  // unmounting it, so the reader neither rereads nor loses its place (FS-03.R52).
  const files = useQuery({ ...trackedFiles, enabled: tab === "files" || readerOpen, placeholderData: keepPreviousData });
  const readerDialog = useRef<HTMLDialogElement>(null);
  const readerReturn = useRef<HTMLElement | null>(null);
  const afterReaderClose = useRef<(() => void) | null>(null);
  const view = useRef(0);
  // The reader opens only over a file the saved set admitted; a refusal leaves
  // the current view, its scrolling and the selected file as they were (FS-03.R105).
  const showReader = readerOpen && !archived && fileTabs.tabs.length > 0;
  const openFile = (target: FileLink, from = document.activeElement as HTMLElement | null) => {
    setFileRefusal(null);
    if (!fileTabs.open(target)) return;
    if (!readerOpen) readerReturn.current = from;
    readerHistory.open("open");
  };
  // A transcript link may use a different spelling or an absolute workspace path;
  // the remote filter accepts only the indexed spelling (TS-13.R22).
  // A link waiting on the tracked list is dropped once its view is left (INV §1).
  const openTranscriptFile = async (link: FileLink) => {
    const from = document.activeElement as HTMLElement | null;
    let tracked = files.data;
    if (!tracked) {
      const origin = view.current;
      tracked = await client.fetchQuery(trackedFiles).catch(() => undefined);
      if (view.current !== origin) return;
    }
    openFile({ ...link, path: trackedSpelling(tracked, link.path) ?? link.path }, from);
  };
  // Entering Files shows the saved active file directly; Back leaves the list (FS-03.R104).
  const enterFiles = () => {
    if (tab === "files" || !fileTabs.active) return;
    readerReturn.current = document.activeElement as HTMLElement | null;
    readerHistory.open("open");
  };
  // The modal closes before focus returns, so the originating control is no
  // longer inert when it takes focus.
  const closeReader = readerHistory.close;
  useEffect(() => {
    if (!readerOpen) {
      readerReturn.current?.focus({ preventScroll: true });
      readerReturn.current = null;
      const action = afterReaderClose.current;
      afterReaderClose.current = null;
      action?.();
    }
  }, [readerOpen]);
  // Changing view, agent or archival leaves the view a pending file intent came
  // from. Archival also closes the reader, so a restore returns to the view
  // without a modal over it (FS-20.R39).
  useEffect(() => () => { view.current += 1; }, [tab, agentId, archived]);
  useEffect(() => { if (archived && readerOpen) closeReader(); }, [archived, readerOpen]);
  const [fileRefusal, setFileRefusal] = useState<string | null>(null);
  const filesHeading = useRef<HTMLHeadingElement>(null);
  // A link inside a tracked file opens only another tracked file; the server's
  // filtered read stays the authority for every read (TS-08.R143, TS-13.R22).
  const openLinkedFile = (link: FileLink) => {
    const tracked = trackedSpelling(files.data, link.path);
    if (tracked !== undefined) {
      setFileRefusal(null);
      fileTabs.open({ ...link, path: tracked });
    } else setFileRefusal(`${link.path} is not one of this agent's tracked files, so the phone cannot open it.`);
  };
  // Open diff reads exactly the requested event, wherever it falls (FS-20.R37).
  const focusedDiff = useQuery({
    queryKey: ["focused-diff", agentId, diffSeq],
    queryFn: async () => (await getTranscriptWindow(agentId, { limit: 1, beforeSeq: diffSeq! + 1 })).events.find((event) => event.seq === diffSeq) ?? null,
    enabled: diffSeq !== null,
  });
  const diffCard = useRef<HTMLElement | null>(null);
  const { deliver, matchingRetry, retry: retryPhoneSend, sending, trackedSends, checkTracked, retryTracked } = useInputDelivery(agentId, {
    acceptSteer: async (result, promotedId) => {
      await client.cancelQueries({ queryKey: ["held", agentId] });
      const requestId = result.request_id;
      client.setQueriesData<HeldPrompt | null>({ queryKey: ["held", agentId] }, (snapshot) => {
        if (!snapshot) return snapshot;
        let next = snapshot;
        if (requestId && snapshot.recovery?.request_id === requestId) next = { ...next, recovery: undefined };
        if (promotedId && snapshot.held_id === promotedId) {
          next = { ...next, held_id: undefined, request_id: undefined, text: "", attachments: [] };
        }
        return next;
      });
    },
    refreshRecovery: () => {
      void refreshInputQueries(client, agentId);
    },
    settled: () => {
      refresh();
      void client.invalidateQueries({ queryKey: ["held", agentId] });
    },
  }, { phone: true, clearDraft: () => replaceDraft(""), setError, setNotice, setQueuedNotice, setAttachmentError });
  const busy = acting || sending;

  // Command suggestions and inline picked names for the phone composer
  // (FS-20.R57–R58, TS-08.R176–R177/R180). Suggestions belong to this agent's
  // live runtime and stop while offline.
  const composerRef = useRef<HTMLTextAreaElement | null>(null);
  const [composerInputVersion, setComposerInputVersion] = useState(0);
  const composing = useRef(false);
  // The composition flag belongs to one textarea: a field replaced or unmounted
  // mid-composition (pane switch, Stop/Resume, Android remount) never delivers
  // its compositionend, so attaching or detaching a field clears it.
  const attachComposer = useCallback((el: HTMLTextAreaElement | null) => {
    composerRef.current = el;
    composing.current = false;
  }, []);
  const pendingCaret = useRef<number | null>(null);
  const inlinePicks = useInlinePicks();
  const writeDraft = (next: string, caret: number, added?: InlinePick, span?: { from: number; to: number }) => {
    const canonical = inlinePicks.edit(text, next, caret, added);
    setText(next);
    setChatDraft(agentId, canonical, next === canonical ? span : undefined);
  };
  const commandSource = !offline && agent?.running && chat ? agentId : "";
  const autocomplete = useAutocomplete({
    sourceId: commandSource,
    sourceKey: `${agent?.backend ?? ""}\u0000${agent?.session_id ?? ""}\u0000${agent?.started_at ?? ""}`,
    text,
    textareaRef: composerRef,
    composer: true,
    prefixes: "/#$@",
    commandsOnly: true,
    onReplace: (next, caret, pick) => {
      if (composing.current) return;
      pendingCaret.current = caret;
      if (pick && /Android/.test(navigator.userAgent)) {
        // Give the keyboard a fresh input connection with the new word boundary.
        // Commit and refocus within the acceptance gesture so typing can continue.
        flushSync(() => {
          setComposerInputVersion((version) => version + 1);
          writeDraft(next, caret, pick);
        });
      } else {
        writeDraft(next, caret, pick);
      }
    },
  });
  const { reset: resetAutocomplete } = autocomplete;
  const { clear: clearPicks } = inlinePicks;
  // Any draft written outside this composer replaces its text as plain text.
  const replaceDraft = useCallback((next: string) => {
    clearPicks();
    resetAutocomplete();
    setText(next);
  }, [clearPicks, resetAutocomplete]);
  // After a typed edit, detect the token at the committed caret; after an
  // accepted suggestion, restore focus and the caret (TS-08.R177).
  const syncAfterEdit = useRef(false);
  useLayoutEffect(() => {
    const caret = pendingCaret.current;
    const el = composerRef.current;
    if (!el) return;
    if (caret !== null) {
      pendingCaret.current = null;
      el.setSelectionRange(caret, caret);
      el.focus({ preventScroll: true });
    } else if (syncAfterEdit.current && !composing.current) autocomplete.syncTrigger(el);
    syncAfterEdit.current = false;
  }, [text, composerInputVersion]); // eslint-disable-line react-hooks/exhaustive-deps
  // Size the suggestion list to the space above the field that remains
  // visible with the software keyboard open (TS-08.R177).
  const pickerOpen = autocomplete.picker !== null;
  useEffect(() => {
    const el = composerRef.current;
    const list = el?.closest(".phone-composer-field")?.querySelector<HTMLElement>(".composer-picker");
    if (!pickerOpen || !el || !list) return;
    const viewport = window.visualViewport;
    const fit = () => {
      const top = el.getBoundingClientRect().top - (viewport?.offsetTop ?? 0);
      list.style.maxHeight = `min(14rem, ${Math.max(88, Math.floor(top - 8))}px)`;
    };
    fit();
    viewport?.addEventListener("resize", fit);
    viewport?.addEventListener("scroll", fit);
    return () => {
      viewport?.removeEventListener("resize", fit);
      viewport?.removeEventListener("scroll", fit);
      list.style.maxHeight = "";
    };
  }, [pickerOpen]);
  const draftText = expandPicks(text, inlinePicks.picks);
  const syncCommandTrigger = (el: HTMLTextAreaElement) => { if (!composing.current) autocomplete.syncTrigger(el); };

  useEffect(() => {
    if (tab === "chat" && focusedDiff.data) diffCard.current?.scrollIntoView?.({ block: "start" });
  }, [tab, focusedDiff.data]);
  const addAnnotation = useAnnotationStore((state) => state.add);
  // One tray owner above the Chat/Files branches (TS-08.R134).
  const delivery = usePhoneAnnotationDelivery(agentId, agent, {
    onNotice: setNotice,
    onSelfDelivered: () => { void client.invalidateQueries({ queryKey: ["held", agentId] }); },
  });
  const [trayOpen, setTrayOpen] = useState(false);
  const [focusNewest, setFocusNewest] = useState(0);
  // The control that takes focus back from the tray keeps its viewport position
  // through capture, although the first pending-count button appears above the
  // transcript (TS-08.R134).
  const captureAnchor = useRef<{ element: HTMLElement; top: number } | null>(null);
  useLayoutEffect(() => {
    const anchor = captureAnchor.current;
    captureAnchor.current = null;
    if (!anchor?.element.isConnected) return;
    const shift = anchor.element.getBoundingClientRect().top - anchor.top;
    if (Math.abs(shift) >= 1) window.scrollBy(0, shift);
  }, [focusNewest]);

  useEffect(() => {
    let current = true;
    replaceDraft(getChatDraft(agentId));
    setAttachments([]);
    const needsAttachmentRestore = hasPersistedAttachmentDraft(agentId);
    setAttachmentsReady(!needsAttachmentRestore);
    setAttachmentError(null);
    if (needsAttachmentRestore) {
      void restoreAttachments(agentId).then((restored) => { if (current) { setAttachments(restored); setAttachmentsReady(true); } }).catch(() => { if (current) setAttachmentError("Saved attachments could not be restored. Reload before sending to avoid losing them."); });
    }
    return () => { current = false; };
  }, [agentId]);

  useEffect(() => subscribeChatDraft(agentId, replaceDraft), [agentId, replaceDraft]);
  useEffect(() => subscribeAttachmentDraft(agentId, setAttachments), [agentId]);

  const saveAttachments = (next: DraftAttachment[]) => {
    setAttachments(next);
    setAttachmentError(null);
    if (!touchAttachmentDraft(agentId, next, text !== "")) setAttachmentError(attachmentErrorForStorage());
    bumpChatDraftRevision(agentId);
    void persistAttachments(agentId, next).catch(() => setAttachmentError(attachmentErrorForStorage()));
  };
  // Admissions can follow each other before a render, so each one joins the
  // set the previous one produced.
  const attachmentsRef = useRef(attachments);
  attachmentsRef.current = attachments;
  const canAttach = () => {
    if (!attachmentsReady) setAttachmentError((error) => error ?? ATTACHMENT_RESTORE_NOTICE);
    return attachmentsReady;
  };
  const acceptPhoneFiles = (files: FileList | File[], source: "picker" | "paste" | "drop") => {
    if (!canAttach()) return [];
    const current = attachmentsRef.current;
    const result = addFiles(current, files, source, agent?.attachment_capabilities);
    if (result.files.length !== current.length) {
      attachmentsRef.current = result.files;
      saveAttachments(result.files);
    }
    if (source !== "drop") {
      clearDropErrors();
      setAttachmentError(result.errors[0] ?? null);
    }
    return result.errors;
  };
  const { drop: dropPhoneFiles, reading: readingDrops, errors: dropErrors, clearErrors: clearDropErrors } =
    useDroppedFiles(agentId, () => attachmentsRef.current.length, agent?.attachment_capabilities?.max_files, (file) => acceptPhoneFiles([file], "drop"));

  // Older windows cover seqs before `anchor`; while they are shown, the live
  // window reads from the anchor so the two stay contiguous.
  // `revision` is the conversation revision the older pages were read under.
  const [earlier, setEarlier] = useState<{ anchor: number; revision: number; events: TranscriptEvent[]; pages: number; hasMore: boolean; recoveredLiveStart?: number; recoveryPages?: number; bridgeEnd?: number } | null>(null);
  // The next older window, read ahead and not shown until View more. `before` is
  // the seq it adjoins; `anchor`/`edge` seed the first older window (TS-13.R18).
  const [bank, setBank] = useState<{ before: number; anchor: number; edge: TranscriptEvent[]; revision: number; page: Pick<TranscriptWindow, "events" | "has_more"> } | null>(null);
  // View more was selected while the next window was still unread.
  const [wantEarlier, setWantEarlier] = useState(false);
  const wantEarlierRef = useRef(false);
  wantEarlierRef.current = wantEarlier;
  const [loadingEarlier, setLoadingEarlier] = useState(false);
  const [bankSettled, setBankSettled] = useState(0);
  const [gapRetry, setGapRetry] = useState(0);
  const earlierRead = useRef<{ controller: AbortController; revision: number } | null>(null);
  // A background read that failed waits for the next View more, even when new
  // live events move the window's edge meanwhile.
  const bankFailed = useRef(false);
  const scrollAnchor = useRef<{ height: number; top: number } | null>(null);
  useLayoutEffect(() => () => {
    earlierRead.current?.controller.abort();
    earlierRead.current = null;
  }, []);
  // A revised conversation drops older windows and any read still in flight,
  // then reads from the latest (TS-03.R91).
  const dropEarlier = () => {
    earlierRead.current?.controller.abort();
    earlierRead.current = null;
    setEarlier(null);
    setBank(null);
    setWantEarlier(false);
    bankFailed.current = false;
    setGapRetry(0);
    setLoadingEarlier(false);
    scrollAnchor.current = null;
  };
  // Reset another agent's history before starting any reads for this agent.
  const historyAgent = useRef(agentId);
  if (historyAgent.current !== agentId) {
    historyAgent.current = agentId;
    dropEarlier();
  }

  const transcript = useQuery({
    queryKey: ["transcript", agentId, rev, earlier?.anchor, epoch],
    queryFn: ({ signal }) => getTranscriptWindow(agentId, { limit: TRANSCRIPT_PAGE, sinceSeq: earlier?.anchor }, signal),
    // The observer can keep one placeholder during a refresh. Unobserved
    // live ticks do not keep their windows in the query cache.
    gcTime: 0,
    enabled: chat,
    // An edited history never keeps its replaced window as a placeholder.
    placeholderData: (prev, previousQuery) => prev?.agent_id === agentId && previousQuery?.queryKey[4] === epoch ? prev : undefined,
  });
  const liveStart = transcript.data?.events[0]?.seq;
  // Older pages read under another revision never join the authoritative window.
  const revision = transcript.data?.history_revision ?? 0;
  const staleEarlier = !!transcript.data && !transcript.isPlaceholderData &&
    [earlier?.revision, bank?.revision, earlierRead.current?.revision].some((previous) => previous !== undefined && previous !== revision);
  const gap = !!earlier && !staleEarlier && !transcript.isPlaceholderData && !!transcript.data?.has_more && earlier.recoveredLiveStart !== liveStart;
  const earlierEvents = earlier?.events;
  const earlierBytes = useMemo(() => earlierEvents?.reduce((total, event) => total + encodedEventBytes(event), 0) ?? 0, [earlierEvents]);
  // The contiguous run of live events read under this anchor and revision. When a
  // recovered live window slides, the span it slid over joins the bridge from
  // this run, so the tail stays on screen and nothing is read again
  // (FS-20.R13, BUG-PHONE-JITTER-1). Windows that no longer overlap restart it.
  const liveRun = useRef<{ key: string; events: TranscriptEvent[] } | null>(null);
  if (!earlier || staleEarlier) liveRun.current = null;
  if (earlier && !staleEarlier && transcript.data && !transcript.isPlaceholderData && liveStart !== undefined) {
    const key = `${agentId}:${earlier.anchor}:${transcript.data.history_revision ?? 0}`;
    const run = liveRun.current?.key === key ? liveRun.current.events : [];
    const runEnd = run[run.length - 1]?.seq;
    const overlaps = runEnd !== undefined && (run[0]?.seq ?? Infinity) <= liveStart && liveStart <= runEnd;
    // The live window shares its events with the run. Charge anything that
    // slid out of it to the remaining older-history budget while recovering.
    const floor = Math.max(earlier.anchor + 1, earlier.recoveredLiveStart ?? 0);
    const slid = overlaps ? run.filter((event) => (event.seq ?? 0) >= floor && (event.seq ?? 0) < liveStart) : [];
    const bridge = retainTail(slid, Math.min(TRANSCRIPT_PAGE, EARLIER_EVENTS - earlier.events.length), Math.min(LIVE_BYTES, EARLIER_BYTES - earlierBytes));
    liveRun.current = { key, events: [...bridge, ...transcript.data.events] };
    const recovered = earlier.recoveredLiveStart;
    const from = slid[0]?.seq;
    if (gap && recovered !== undefined && recovered < liveStart && from !== undefined && from <= recovered) {
      const events = retainEarlier([...earlier.events, ...slid]);
      setEarlier({ ...earlier, events, hasMore: earlier.hasMore || events[0]?.seq !== earlier.events[0]?.seq, recoveredLiveStart: liveStart, bridgeEnd: liveStart });
    }
  }
  const held = useQuery({
    queryKey: ["held", agentId],
    queryFn: async ({ signal }) => {
      const read = ++heldReads.current;
      const snapshot = await getHeldPrompt(agentId, undefined, signal);
      if (!signal.aborted) void reconcileRecoverySettlement(agentId, snapshot.recovery?.request_id);
      return { ...snapshot, read };
    },
    enabled: chat && !!agent && !offline,
  });
  useEffect(() => {
    if (chat && agent && !offline) void client.invalidateQueries({ queryKey: ["held", agentId] });
  }, [agentId, agent?.state, agent?.quota?.continuation_state, chat, client, heldRev, offline, rev]);

  // Questions this screen has pinned as pending. A refetch after a lost answer
  // race may return a window that starts after the request; its resolution then
  // still shows the outcome on that question (FS-20.R63, TS-08.R183).
  const knownQuestions = useRef({ agentId, byId: new Map<string, QuestionRequest>() });
  if (knownQuestions.current.agentId !== agentId) knownQuestions.current = { agentId, byId: new Map() };
  for (const question of transcript.data?.pending_questions ?? []) knownQuestions.current.byId.set(question.question_id, question);
  // Fold the joined windows as the desktop does, so streamed deltas coalesce
  // into one message even across a window edge (TS-08.R73).
  const events = useMemo(() => {
    const joined = [...(staleEarlier ? [] : earlier?.events ?? []), ...(gap ? [] : (transcript.data?.events ?? []))];
    return foldTranscript([...new Map(joined.map((event) => [event.seq, event])).values()].sort((a, b) => (a.seq ?? 0) - (b.seq ?? 0)), knownQuestions.current.byId);
  }, [earlier, staleEarlier, gap, transcript.data]);
  // Settle the queued acknowledgment from the same projection as the queued
  // tail: its sequenced delivery in history, or its absence from a prompt read
  // that has already listed it or started after the acceptance. A read that
  // started before the queue admitted it, even one answering later, does not
  // settle it.
  const queuedNoticeId = queuedNotice?.agentId === agentId ? queuedNotice.requestId : undefined;
  useEffect(() => {
    if (!queuedNoticeId) return;
    if (!undeliveredQueued([{ request_id: queuedNoticeId }], events).length) {
      setQueuedNoticeState(null);
      return;
    }
    if (!held.data) return;
    const listed = (held.data.queued ?? []).some((item) => item.request_id === queuedNoticeId);
    setQueuedNoticeState((current) => {
      if (current?.requestId !== queuedNoticeId) return current;
      if (listed) return current.seen ? current : { ...current, seen: true };
      // A truncated queue read cannot show absence (ARCH-POST028-12).
      if (held.data?.queued_more) return current;
      return current.seen || (held.data?.read ?? 0) > current.after ? null : current;
    });
  }, [queuedNoticeId, events, held.data]);
  // Live reasoning arrives on the same authenticated stream as the desktop's and
  // shares its bounded store (TS-08.R104). The phone's window slides as the
  // conversation grows, so a span anchors after the last seq it saw rather than
  // at a list position. Only an exact window read owns a thought: none before the
  // first read, nor while a newer read replaces placeholder data (TS-08.R103).
  // The leading turn keeps its identity as the window slides (TS-08.R102).
  const reasoning = useReasoningStore((state) => state.byAgent[agentId]?.spans);
  const knownKeys = useRef(new Map<number, string>());
  const atStart = earlier ? !earlier.hasMore : !transcript.data?.has_more;
  const lead = useMemo(() => {
    const carried = carryLeadKey(events, atStart, knownKeys.current);
    knownKeys.current = carried.known;
    return carried.lead;
  }, [events, atStart]);
  const viewRef = useRef<OpenTranscript | null>(null);
  viewRef.current = transcript.data && !transcript.isPlaceholderData ? { events, lead, rev } : null;
  useEffect(() => watchReasoning(agentId, () => viewRef.current), [agentId]);
  const choices = useTurnChoices(agentId);
  const annotation = useAnnotationNavigation(events, agentId, (seq) => {
    const turn = projectTurns(nestActivities(events), "", lead).find((item) => item.seqs.has(seq));
    if (turn?.completed) choices.setOpen(turn.key, true);
  }, undefined, phoneDrawnSource);
  const annotationSeq = annotation.jump?.seq;
  const rows = useMemo(() => {
    const spans = reasoning?.map((span) => ({ ...span, anchor: slotAfter(events, span.anchor) }));
    return nestActivities(hideFileChanges(withReasoning(markBackgrounded(events), spans, lead), annotationSeq));
  }, [events, reasoning, lead, annotationSeq]);
  const toolResults = useMemo(() => resultsByCall(rows), [rows]);
  const listRef = useRef<HTMLDivElement>(null);
  const trackFocus = useFocusReturn(listRef);
  // The server derives both from the whole session, so they hold when the
  // request or the reply falls before the window.
  const pendingEvent = transcript.data?.pending_permission;
  const pending = pendingEvent ? normalizeEvent(pendingEvent) : undefined;
  const latest = transcript.data?.latest_assistant ?? "";
  const pendingQuestions = transcript.data?.pending_questions;
  const liveQuestions = useMemo(() => pendingQuestions?.map((question) => question.question_id), [pendingQuestions]);
  const refresh = () => void client.invalidateQueries({ queryKey: ["transcript", agentId] });
  const olderAvailable = earlier ? earlier.hasMore : !!transcript.data?.has_more;

  const shownPages = earlier?.pages ?? 0;
  const canShowEarlier = olderAvailable && shownPages < EARLIER_PAGES;
  // Where the next older window must end: before the oldest shown event.
  const nextBefore = earlier?.events[0]?.seq ?? liveStart;

  // Read the next older window into the bank. One older read runs at a time.
  const readEarlier = async () => {
    const anchor = earlier?.anchor ?? liveStart;
    const before = nextBefore;
    if (!anchor || !before || !transcript.data) return;
    const edge = earlier ? [] : transcript.data.events.slice(0, 1);
    const revision = earlier?.revision ?? transcript.data.history_revision ?? 0;
    const request = new AbortController();
    earlierRead.current = { controller: request, revision };
    setLoadingEarlier(true);
    let failed = false;
    try {
      const page = await getTranscriptWindow(agentId, { limit: TRANSCRIPT_PAGE, beforeSeq: before }, request.signal);
      if (request.signal.aborted) return;
      if ((page.history_revision ?? 0) !== revision) {
        dropEarlier();
        refresh();
        return;
      }
      bankFailed.current = false;
      setBank({ before, anchor, edge, revision, page: { events: page.events, has_more: page.has_more } });
    } catch (err) {
      if (request.signal.aborted) return;
      failed = true;
      bankFailed.current = true;
      // Only a read the person asked for reports its failure.
      if (wantEarlierRef.current) setError(errorText(err));
      setWantEarlier(false);
    } finally {
      if (!request.signal.aborted) {
        earlierRead.current = null;
        setLoadingEarlier(false);
        if (failed) setBankSettled((value) => value + 1);
      }
    }
  };

  // Keep the next older window read ahead while another can still be shown.
  useEffect(() => {
    if (!chat || !transcript.data || transcript.isPlaceholderData || staleEarlier || gap || bank || earlierRead.current || !canShowEarlier) return;
    if (!wantEarlier && bankFailed.current) return;
    void readEarlier();
  });

  // Show the banked window as soon as it is wanted and still adjoins the shown
  // history. Before any older window is shown it adjoins its own anchor, and the
  // live window rereads from there.
  useLayoutEffect(() => {
    if (staleEarlier || !wantEarlier || !bank) return;
    if (earlier && bank.before !== earlier.events[0]?.seq) {
      setBank(null);
      return;
    }
    scrollAnchor.current = { height: document.documentElement.scrollHeight, top: window.scrollY };
    // A recovered bridge to the live window stays recovered (FS-20.R13).
    setEarlier((prev) => {
      const events = retainEarlier([...bank.page.events, ...(prev?.events ?? []), ...(prev ? [] : bank.edge)]);
      // A window that retention trims away entirely reaches the retained limit
      // instead of being read again.
      const pageEnd = bank.page.events[bank.page.events.length - 1]?.seq;
      const trimmed = pageEnd !== undefined && (events[0]?.seq ?? Infinity) > pageEnd;
      return {
        ...prev,
        anchor: prev?.anchor ?? bank.anchor,
        revision: bank.revision,
        events,
        pages: trimmed ? EARLIER_PAGES : (prev?.pages ?? 0) + 1,
        hasMore: trimmed || bank.page.has_more,
      };
    });
    setBank(null);
    setWantEarlier(false);
    setError(null);
  }, [wantEarlier, bank, earlier, staleEarlier]);

  const showEarlier = () => {
    if (gap) {
      setGapRetry((value) => value + 1);
      return;
    }
    if (canShowEarlier) setWantEarlier(true);
  };

  useLayoutEffect(() => {
    if (!scrollAnchor.current) return;
    const { height, top } = scrollAnchor.current;
    scrollAnchor.current = null;
    window.scrollTo(0, top + document.documentElement.scrollHeight - height);
  }, [earlier?.events]);

  // Reopening a chat returns to the message that was at the top of the screen, or
  // to the newest message when it was left there or is new (FS-20.R54).
  const placePath = `/agent/${agentId}`;
  const initialPlace = useRef(recallPlace(placePath));
  const placeRestored = useRef(false);
  const running = agent?.running;
  const stoppedChatError = !running && chat ? error : null;
  useLayoutEffect(() => {
    if (placeRestored.current || !transcript.data || transcript.isPlaceholderData || !listRef.current) return;
    placeRestored.current = true;
    const place = initialPlace.current;
    const top = document.querySelector(".phone-header")?.getBoundingClientRect().bottom ?? 0;
    if (place && "row" in place) {
      const row = listRef.current.querySelector(`[data-place="${CSS.escape(place.row)}"]`) ?? listRef.current;
      window.scrollTo(0, window.scrollY + row.getBoundingClientRect().top - (row === listRef.current ? top : place.offset));
    } else {
      window.scrollTo(0, document.documentElement.scrollHeight);
    }
  }, [rows, tab, transcript.data, transcript.isPlaceholderData]);

  // A refreshed window (new messages, a recovered connection) keeps the message
  // the person was reading where it was on screen (FS-20.R52, TS-13.R29).
  useLayoutEffect(() => {
    const place = recallPlace(placePath);
    if (!placeRestored.current || !listRef.current || !place || !("row" in place)) return;
    const row = listRef.current.querySelector(`[data-place="${CSS.escape(place.row)}"]`);
    const shift = row ? row.getBoundingClientRect().top - place.offset : 0;
    if (shift) window.scrollTo(0, window.scrollY + shift);
  }, [rows, placePath]);

  // A refusal or the returning composer can grow the chat tail without changing
  // the transcript. Keep that tail visible when the reader was at the newest.
  useLayoutEffect(() => {
    if (!listRef.current || !placeRestored.current || (!running && !stoppedChatError)) return;
    const place = recallPlace(placePath);
    if (!place || "newest" in place) window.scrollTo(0, document.documentElement.scrollHeight);
  }, [placePath, running, stoppedChatError]);

  const [awayFromLatest, setAwayFromLatest] = useState(false);
  // A live reply can push the newest message off screen without a scroll event.
  useEffect(() => { setAwayFromLatest(!isAtLatest()); }, [rows]);
  useEffect(() => {
    let frame = 0;
    const save = () => {
      frame = 0;
      const atLatest = isAtLatest();
      setAwayFromLatest(!atLatest);
      const list = listRef.current;
      if (!placeRestored.current || !list) return;
      if (atLatest) return rememberPlace(placePath, { newest: true });
      const top = document.querySelector(".phone-header")?.getBoundingClientRect().bottom ?? 0;
      const row = [...list.querySelectorAll<HTMLElement>("[data-place]")].find((item) => item.getBoundingClientRect().bottom > top);
      if (row) rememberPlace(placePath, { row: row.dataset.place!, offset: row.getBoundingClientRect().top });
    };
    const onScroll = () => { if (!frame) frame = requestAnimationFrame(save); };
    window.addEventListener("scroll", onScroll, { passive: true });
    return () => { cancelAnimationFrame(frame); window.removeEventListener("scroll", onScroll); };
  }, [placePath]);

  useEffect(() => {
    if (!chat || !gap || earlierRead.current || !earlier || !liveStart) return;
    if (earlier.recoveredLiveStart && earlier.recoveredLiveStart !== liveStart) {
      setEarlier({ ...earlier, events: earlier.events.filter((event) => (event.seq ?? 0) <= earlier.anchor), recoveredLiveStart: undefined, recoveryPages: 0, bridgeEnd: undefined });
      return;
    }
    if ((earlier.recoveryPages ?? 0) >= EARLIER_PAGES) {
      // The read-ahead window adjoined the dropped history; the next one starts
      // from the latest window's edge.
      dropEarlier();
      setError("New activity exceeded the phone's retained history. The phone returned to the latest messages.");
      return;
    }
    const recover = async () => {
      const request = new AbortController();
      earlierRead.current = { controller: request, revision: earlier.revision };
      setLoadingEarlier(true);
      try {
        const bridge = earlier.events.filter((event) => (event.seq ?? 0) > earlier.anchor);
        const beforeSeq = bridge[0]?.seq ?? liveStart;
        // The bridge ends where its first page started, even when the live
        // window slides while later pages are read; the slid span then joins
        // from the live run (FS-20.R13).
        const bridgeEnd = bridge.length ? earlier.bridgeEnd ?? liveStart : beforeSeq;
        const page = await getTranscriptWindow(agentId, { limit: TRANSCRIPT_PAGE, beforeSeq }, request.signal);
        if (request.signal.aborted) return;
        if ((page.history_revision ?? 0) !== earlier.revision) {
          dropEarlier();
          refresh();
          return;
        }
        setEarlier((prev) => prev && ({
          ...prev,
          events: retainEarlier([...prev.events, ...page.events.filter((event) => (event.seq ?? 0) >= prev.anchor)]),
          recoveryPages: (prev.recoveryPages ?? 0) + 1,
          bridgeEnd,
          recoveredLiveStart: (page.events[0]?.seq ?? 0) <= prev.anchor ? bridgeEnd : prev.recoveredLiveStart,
        }));
        setError(null);
      } catch (err) {
        if (request.signal.aborted) return;
        setError(errorText(err));
      } finally {
        if (!request.signal.aborted) {
          earlierRead.current = null;
          setLoadingEarlier(false);
        }
      }
    };
    void recover();
  }, [agentId, chat, gap, gapRetry, earlier, liveStart, bankSettled, bank]);

  // An edit revised this conversation: drop older windows and read from the start.
  const seenEpoch = useRef(epoch);
  useEffect(() => {
    if (seenEpoch.current === epoch) return;
    seenEpoch.current = epoch;
    dropEarlier();
  }, [epoch]);

  // A window read under a newer revision than the retained pages replaces them,
  // even when the revision event itself was missed.
  useEffect(() => {
    if (staleEarlier) dropEarlier();
  }, [staleEarlier]);

  useEffect(() => {
    setError(null);
    setTrayOpen(false);
    setFocusNewest(0);
  }, [agentId]);

  if (!agent) return <p className="phone-empty">This agent is not on the {hostNoun()} any more. <button type="button" className="phone-link ad-button-secondary" onClick={() => navigate("/")}>Home</button></p>;
  // Archived from either device: the screen stops offering work (FS-20.R39).
  if (agent.archived) {
    return (
      <div className="phone-agent">
        <header className="phone-agent-header"><h1>{agentTitle(agent, roles?.[agent.role])}</h1></header>
        <p className="phone-empty">Archived on the {hostNoun()}. Restore is available on the desktop.</p>
        <div className="phone-actions">
          <button type="button" onClick={() => navigate(`/project/${encodeURIComponent(agent.project)}`)}>Project</button>
          <button type="button" onClick={() => navigate("/")}>Home</button>
        </div>
      </div>
    );
  }

  // Every refused action shows the desktop's reason and keeps the typed text
  // (FS-20.R27); only a delivered message clears the composer.
  const act = async (fn: () => Promise<unknown>, after?: (result: unknown) => void | Promise<void>) => {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const result = await fn();
      await after?.(result);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
      refresh();
      void client.invalidateQueries({ queryKey: ["held", agentId] });
    }
  };
  const sendPhoneMessage = (steer: boolean, retry?: typeof retryPhoneSend) => {
    const message = retry?.text ?? draftText;
    const selected = retry?.files ?? attachments;
    if (!attachmentsReady) { setAttachmentError("Restoring attachments… wait before sending."); return; }
    if (readingDrops) { setAttachmentError(DROP_READING_NOTICE); return; }
    if (!message.trim() && !selected.length) return;
    const unsupportedImage = selected.some((file) => isPreviewImage(file) && agent?.attachment_capabilities?.image_input === false);
    const unsupportedFile = selected.some((file) => !isPreviewImage(file) && agent?.attachment_capabilities?.files === false);
    if (unsupportedImage || unsupportedFile) {
      setError(unsupportedImage
        ? "This runtime does not accept image input. Remove the image or choose a runtime that supports it."
        : "This runtime cannot read uploaded files. Remove the file or choose a runtime that supports it.");
      return;
    }
    clearDropErrors();
    void deliver(message, selected, steer, retry ? { retry } : {});
  };
  const isBusy = agent.state === "busy" || agent.state === "waiting_input";
  const quota = decodeQuotaState(agent.quota);
  const cancelQuotaContinuation = async () => {
    if (!quota || busy || offline) return;
    setBusy(true);
    setQuotaCancelError(undefined);
    try {
      await cancelTurn(agentId, {
        target: "quota_continuation",
        episode_id: quota.episode_id,
        revision: quota.revision,
      });
    } catch (err) {
      setQuotaCancelError(errorText(err));
    } finally {
      setBusy(false);
      refresh();
    }
  };
  // A capture opens the tray at its new instruction.
  const annotate = (draft: AnnotationDraft) => {
    if (!addAnnotation(agentId, draft)) {
      setError("At most 20 annotations can wait at once. Send or discard them first.");
      return;
    }
    const focused = document.activeElement;
    captureAnchor.current = focused instanceof HTMLElement && focused !== document.body ? { element: focused, top: focused.getBoundingClientRect().top } : null;
    setTrayOpen(true);
    setFocusNewest((value) => value + 1);
  };
  const closeTray = () => { setTrayOpen(false); setFocusNewest(0); };
  const heldText = held.data && typeof held.data === "object" && "text" in held.data ? String((held.data as { text?: string }).text ?? "") : "";
  const queuedInput = undeliveredQueued(held.data && typeof held.data === "object" && Array.isArray((held.data as { queued?: unknown }).queued) ? (held.data as { queued: QueuedPrompt[] }).queued : [], events);
  const heldId = held.data && typeof held.data === "object" && "held_id" in held.data ? String((held.data as { held_id?: string }).held_id ?? "") : undefined;
  const heldRequestId = held.data && typeof held.data === "object" && "request_id" in held.data ? String((held.data as { request_id?: string }).request_id ?? "") : "";
  const heldAttachments = held.data && typeof held.data === "object" && Array.isArray((held.data as { attachments?: unknown }).attachments) ? (held.data as { attachments: AttachmentDescriptor[] }).attachments : [];
  const recovery = held.data && typeof held.data === "object" && "recovery" in held.data ? (held.data as { recovery?: { text: string; request_id: string; attachments?: AttachmentDescriptor[]; delivery?: string } }).recovery : undefined;
  const releaseBlocked = matchingRetry(draftText, attachments)?.retryable === false;
  const status = agentStatus(agent);
  const resumeInChat = !agent.running && chat && tab === "chat";
  const resumeButton = (
    <button type="button" className={resumeInChat ? "ad-button-primary" : "ad-button-secondary"} disabled={offline || busy} onClick={() => void act(() => resumeAgent(agentId))}>Resume</button>
  );
  // The effort button steps through the live model's efforts in order and wraps;
  // "model default" counts as the model's default effort.
  const liveModel = runtimeOptions.data?.backends?.find((item) => item.id === agent.backend)?.models.find((item) => item.id === agent.model);
  const efforts = agent.interface === "chat" ? liveModel?.efforts ?? [] : [];
  const currentEffort = agent.effort || liveModel?.default_effort || "";
  const nextEffort = efforts[(efforts.indexOf(currentEffort) + 1) % Math.max(efforts.length, 1)] ?? "";
  const roleLabel = personaIdentityLabel(agent.role, roles?.[agent.role]);
  const roleBackend = [roleLabel, agent.backend].filter(Boolean).join(" · ");

  return (
    <div className="phone-agent">
      <header className="phone-agent-header">
        <div className="phone-agent-title">
          <button type="button" className="phone-agent-back ad-button-secondary" aria-label={`Back to ${agent.project}`} onClick={() => navigate(`/project/${encodeURIComponent(agent.project)}`)}>
            <PhoneIcon name="back" size={19} />
          </button>
          <span className="phone-eyebrow">{roleBackend}</span>
        </div>
        <div className="phone-agent-identity">
          <h1>{agentTitle(agent, roles?.[agent.role])}</h1>
          <span className="phone-status" data-tone={status.state}>
            {status.label}
          </span>
        </div>
        <p className="phone-agent-runtime">{agent.model}{agent.effort ? ` · ${agent.effort} effort` : ""}</p>
      </header>
      <ContextBar detailed value={agent.context_pct} used={agent.context_used} size={agent.context_size} />
      <SubscriptionQuotaDisclosure value={agent.subscription_quota} variant="rows" />
      <QuotaBanner value={quota} cancelPending={busy} cancelDisabled={offline} cancelError={quotaCancelError} onCancel={() => void cancelQuotaContinuation()} />
      <div className="phone-agent-tabs">
        <div className="phone-actions phone-tabs" role="tablist" aria-label="Agent views">
          {(["chat", "files", "manage"] as const).map((name) => <button key={name} type="button" role="tab" aria-selected={tab === name} className={tab === name ? "active" : undefined} onClick={() => { if (name === "files") enterFiles(); setTab(name); }}>{name[0].toUpperCase() + name.slice(1)}{name === "files" && files.data?.files.length ? <span className="phone-tab-count">{files.data.files.length}</span> : null}</button>)}
        </div>
        {agent.running ? (
          <button type="button" className="ad-button-danger" disabled={offline || busy} onClick={() => setStopOpen(true)}>Stop</button>
        ) : !resumeInChat && resumeButton}
      </div>
      {chat && tab !== "manage" && <PhoneAnnotationButton sourceId={agentId} onOpen={() => setTrayOpen(true)} />}
      <PhoneAnnotations delivery={delivery} open={trayOpen} focusNewest={focusNewest} onClose={closeTray} />
      {epoch > 0 && transcript.isError && <p className="phone-error" role="alert">Could not reload the edited conversation: {errorText(transcript.error)}</p>}
      {!agent.running && !resumeInChat && tab !== "manage" && error && <p className="phone-error" role="alert">{error}</p>}
      {!showReader && <FileTabsNotice />}
      {(tab === "files" || showReader) && <section className="phone-section phone-files" aria-label="Files">
        <h2 ref={filesHeading} tabIndex={-1}>Files</h2>
        {fileTabs.tabs.length > 0 && <ReaderModal open={showReader} dialogRef={readerDialog} onCancel={closeReader}>
          {fileRefusal && <p className="phone-error" role="alert">{fileRefusal}</p>}
          {showReader && <FileTabsNotice />}
          {files.data === undefined && !files.isError ? (
            // Back stays reachable while the tracked list is read (FS-20.R56).
            <aside className="file-viewer" data-ui="file-viewer" data-state="loading" aria-label="Open file">
              <header className="file-viewer-header" data-slot="header">
                <button type="button" onClick={closeReader} aria-label="Back to previous view">‹ Back</button>
              </header>
              <p className="phone-meta">Loading…</p>
            </aside>
          ) : <FileTabsReader
            key={fileTabs.owner}
            hideNotice
            tabs={fileTabs.tabs}
            active={fileTabs.active}
            jumps={fileTabs.jumps}
            onSelect={fileTabs.select}
            onClose={fileTabs.close}
            onMove={fileTabs.move}
            probeFor={() => (path) => probeFileContent(agentId, path)}
            contextFor={() => agentId}
            onEmptied={closeReader}
            renderView={(reader, strip) => (
              <FileViewerView mobile reader={reader} tabs={strip} onClose={closeReader} closeLabel="Back to previous view" onOpenFile={openLinkedFile}
                onAnnotateSelection={chat && reader.view.status === "loaded" && reader.view.file.edit_refusal !== "project_read_only"
                  ? (draft) => { afterReaderClose.current = () => annotate(draft); closeReader(); }
                  : undefined} />
            )}
          />}
        </ReaderModal>}
        {!showReader && fileRefusal && <p className="phone-error" role="alert">{fileRefusal}</p>}
        {files.isError ? <p className="phone-error">{errorText(files.error)}</p> : <ul className="phone-list">
          {(files.data?.files ?? []).map((tracked) => <li key={tracked.path}>
            <div className="phone-row">
              <span className="phone-row-title">{tracked.path}</span>
              <span className="phone-row-meta">{tracked.edit_count} edits · {new Date(tracked.last_ts).toLocaleString()}</span>
              <div className="phone-actions phone-file-actions">
                {tracked.has_diff && tracked.diff_refs[0] && <button type="button" onClick={() => { setDiffSeq(tracked.diff_refs[0].seq); setTab("chat"); }}>Open diff</button>}
                <button type="button" onClick={() => { setFileRefusal(null); openFile({ path: tracked.path }); }}>Open file</button>
              </div>
            </div>
          </li>)}
        </ul>}
      </section>}
      {tab === "manage" && <AgentManagement agent={agent} offline={offline} busy={busy} act={act} rename={rename} setRename={setRename} error={error} />}
      {tab === "chat" && <div className="phone-conversation">
      {diffSeq !== null && (
        <section ref={diffCard} className="phone-card" aria-label="Requested diff">
          <div className="phone-actions">
            <strong>Diff</strong>
            <button type="button" onClick={() => setDiffSeq(null)}>Close</button>
          </div>
          {focusedDiff.isError ? <p className="phone-error">{errorText(focusedDiff.error)}</p> : focusedDiff.data ? <EventRow agentId={agentId} event={normalizeEvent(focusedDiff.data)} onAnnotate={annotate} onOpenFile={openTranscriptFile} /> : focusedDiff.data === null ? <p className="phone-meta">This diff is no longer in the conversation.</p> : <p className="phone-meta">Loading…</p>}
        </section>
      )}
      {!chat ? (
        <p className="phone-empty">This is a terminal agent. Its terminal is on the {hostNoun()}; the phone shows its status only.</p>
      ) : (
        <>
          {wantEarlier || (gap && loadingEarlier) ? (
            <p className="phone-meta" role="status">Loading earlier messages…</p>
          ) : (gap || canShowEarlier) && (
            <button type="button" className="phone-view-more" onClick={showEarlier}>View more</button>
          )}
          {olderAvailable && shownPages >= EARLIER_PAGES && (
            <p className="phone-meta">Earlier messages are outside the phone's retained history.</p>
          )}
          <div className="phone-transcript phone-transcript-bubbles" role="list" aria-label="Conversation" ref={listRef} onFocus={trackFocus}>
            <LiveQuestionsContext.Provider value={liveQuestions}>
              <AnnotationLinkContext.Provider value={annotation.link}>
                <AnnotationJumpContext.Provider value={annotation.jump}>
                  <RevealTaskContext.Provider value={annotation.jump}>
                    <TurnList agentId={agentId} events={rows} lead={lead} choices={choices} renderEvents={(list) => renderRows(agentId, list, toolResults, annotate, openTranscriptFile, [], 1)} />
                  </RevealTaskContext.Provider>
                </AnnotationJumpContext.Provider>
              </AnnotationLinkContext.Provider>
            </LiveQuestionsContext.Provider>
            {!offline && agent.running && agent.state === "busy" && <WorkingIndicator tool={currentToolLabel(events)} />}
          </div>
          {!trayOpen && !showReader && <SelectionPencil key={agentId} listRef={listRef} onCapture={({ seq, text }) => {
            const event = events.find((entry) => entry.seq === seq);
            if (event) annotate(eventDraft(event, text));
          }} />}
          {pending && <PermissionCard agent={agent} event={pending} latest={latest} disabled={offline} onSettled={refresh} />}
          {pendingQuestions?.[0] && liveQuestions && (
            <PhoneQuestionCard key={pendingQuestions[0].question_id} agent={agent} question={pendingQuestions[0]} live={liveQuestions}
              latest={pending ? "" : latest} disabled={offline} onSettled={refresh} />
          )}
          <QueuedInput agentId={agentId} queued={queuedInput} phone />
          {agent.runtime_capabilities?.antigravity_history && <RunningTaskControls key={agent.generation} agent={agent} events={events} offline={offline} phone />}
          {held.data?.chat_queue ? <ChatQueue key={`queue:${agentId}`} agentId={agentId} snapshot={held.data} phone offline={offline} busy={isBusy}
            quotaBlocked={agent.running && !!agent.quota && agent.quota.continuation_state !== "cancelled"} steerable={agent.steering_available} /> : (heldText || heldAttachments.length > 0) && (
            <div className="phone-card">
              <p className="phone-card-kicker">Held until the current turn ends</p>
              {heldText && <p>{heldText}</p>}
              <MessageAttachments agentId={agentId} attachments={heldAttachments} />
              <div className="phone-actions">
                {agent.steering_available && isBusy && (
                  <button type="button" disabled={offline || busy || !heldId} onClick={() => {
                    if (heldId) void deliver("", [], true, { held: { id: heldId, requestId: heldRequestId } });
                  }}>
                    Send now
                  </button>
                )}
                <button type="button" disabled={offline || busy} onClick={() => void act(() => withdrawHeldMessage(agentId, {
                  heldId,
                  refresh: () => client.cancelQueries({ queryKey: ["held", agentId] }),
                }))}>
                  Withdraw
                </button>
              </div>
            </div>
          )}
          {!held.data?.recoveries && recovery && <RecoveryOffer key={recovery.request_id} agentId={agentId} recovery={recovery} phone offline={offline} />}
          {pull.state !== "idle" && (
            <div className="phone-pull-refresh" data-ui="phone-pull-refresh" data-state={pull.state} role="status" style={{ "--ad-phone-pull-travel": pullTravel } as CSSProperties}>
              <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <g transform={`rotate(${pull.progress * 360} 12 12)`}>
                  <path d="M20 11a8 8 0 1 0-2.3 6.7M20 4v7h-7" />
                </g>
              </svg>
              <VisuallyHidden>{pull.state === "refreshing" ? "Refreshing…" : pull.state === "armed" ? "Release to refresh" : "Pull up to refresh"}</VisuallyHidden>
            </div>
          )}
          {awayFromLatest && <button type="button" className="phone-jump-latest ad-button-secondary" onClick={() => window.scrollTo(0, document.documentElement.scrollHeight)}>Jump to latest</button>}
          {agent.running && (
            <div className="phone-runtime-controls">
              <button type="button" className="phone-model-switch" aria-label={`Switch model, current ${agent.model}`} disabled={offline || busy} onClick={() => setRuntimeOpen(true)}>
                {agent.model}
                <PhoneIcon name="down" size={12} />
              </button>
              <QuotaHpBar value={agent.subscription_quota} />
              {efforts.length > 0 && (
                <button type="button" className="phone-model-switch phone-effort-cycle" aria-label={`Effort ${currentEffort || "model default"}; change to ${nextEffort}`} disabled={offline || busy} onClick={() => void act(() => setSessionConfig(agentId, { effort: nextEffort }))}>
                  {currentEffort || "default"} effort
                </button>
              )}
            </div>
          )}
          {runtimeOpen && (
            <PhoneSheet title="Switch runtime" onClose={() => setRuntimeOpen(false)}>
              <AgentManagement agent={agent} offline={offline} busy={busy} act={(fn, after) => void act(fn, (result) => { after?.(result); setRuntimeOpen(false); })} rename={rename} setRename={setRename} error={error} action="runtime" />
            </PhoneSheet>
          )}
          {agent.running ? (
            <form
              className={`phone-composer phone-composer-box${draggingFiles ? " is-file-drop-target" : ""}`}
              onDragEnter={(event) => { if ([...event.dataTransfer.types].includes("Files")) { event.preventDefault(); setDraggingFiles(true); } }}
              onDragOver={(event) => { if ([...event.dataTransfer.types].includes("Files")) event.preventDefault(); }}
              onDragLeave={(event) => { if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDraggingFiles(false); }}
              onDrop={(event) => { if (!event.dataTransfer.files.length) return; event.preventDefault(); setDraggingFiles(false); if (canAttach()) dropPhoneFiles(event.dataTransfer); }}
              onSubmit={(event) => {
                event.preventDefault();
                sendPhoneMessage(false);
              }}
            >
              <input ref={attachmentPicker} className="ad-visually-hidden" type="file" multiple aria-label="Choose files to attach" onChange={(event) => { if (event.target.files) acceptPhoneFiles(event.target.files, "picker"); event.target.value = ""; }} />
              <DraftAttachments files={attachments} onRemove={(id) => saveAttachments(attachments.filter((file) => file.id !== id))} disabled={busy} />
              {!!trackedSends.length && <div className="chat-queue-send-status phone-actions" role="status">
                <span>A previous Send needs confirmation. You can keep editing unrelated text.</span>
                <button type="button" disabled={busy || offline} onClick={() => void checkTracked()}>Check Send status</button>
                {trackedSends.map((attempt, index) => <button key={attempt.requestId} type="button" disabled={busy || offline} onClick={() => void retryTracked(attempt)}>
                  {trackedSends.length > 1 ? `Retry Send ${index + 1}` : "Retry exact Send"}
                </button>)}
              </div>}
              <div className="phone-composer-field">
              <Fragment key={composerInputVersion}>
              <label className="phone-field">
                <VisuallyHidden>{agent.state === "waiting_input" && !pending ? "Reply" : "Message"}</VisuallyHidden>
                <AutoGrowTextarea ref={attachComposer} rows={3} maxHeight="40vh" value={text} placeholder={offline ? "Reconnect to send a message" : "Ask for changes…"}
                  onChange={(event) => {
                    syncAfterEdit.current = true;
                    const next = event.target.value;
                    const caret = event.target.selectionEnd;
                    const data = (event.nativeEvent as InputEvent).data;
                    const from = data ? Math.max(0, caret - data.length) : caret;
                    writeDraft(next, caret, undefined, { from, to: text.length - (next.length - caret) });
                  }}
                  onKeyDown={(event) => { if (!composing.current) autocomplete.onKeyDown(event); }}
                  onKeyUp={(event) => syncCommandTrigger(event.currentTarget)}
                  onClick={(event) => syncCommandTrigger(event.currentTarget)}
                  onCompositionStart={() => { composing.current = true; autocomplete.clearTrigger(); }}
                  onCompositionEnd={(event) => { composing.current = false; autocomplete.syncTrigger(event.currentTarget); }}
                  onCopy={(event) => { writePickClipboard(event, text, inlinePicks.current()); }}
                  onCut={(event) => {
                    const range = writePickClipboard(event, text, inlinePicks.current());
                    if (range) { pendingCaret.current = range.from; writeDraft(text.slice(0, range.from) + text.slice(range.to), range.from); }
                  }}
                  onBlur={() => autocomplete.clearTrigger()}
                  onPaste={(event) => {
                  const images = [...event.clipboardData.items].filter((item) => item.kind === "file" && item.type.startsWith("image/")).map((item) => item.getAsFile()).filter((file): file is File => !!file);
                  if (images.length) { acceptPhoneFiles(images, "paste"); if (!event.clipboardData.getData("text/plain")) event.preventDefault(); }
                }} />
              </label>
              <InlinePickLayer textareaRef={composerRef} text={text} picks={inlinePicks.picks} />
              </Fragment>
              {autocomplete.picker}
              </div>
              {error && <p className="phone-error">{error}</p>}
              {notice && <p className="phone-meta">{notice}</p>}
              {queuedNoticeId && <p className="phone-meta">{QUEUED_FOR_ASSIGNMENT_NOTICE}</p>}
              {attachmentError && <p className="phone-error" role="alert">{attachmentError}</p>}
              {dropErrors.length > 0 && <div className="phone-error" role="alert">{dropErrors.map((error) => <div key={error}>{error}</div>)}</div>}
                {!attachmentsReady && !attachmentError && <p className="phone-meta" role="status">Restoring attachments…</p>}
                {readingDrops && <p className="phone-meta" role="status">Reading dropped files…</p>}
                {retryPhoneSend && <p className="phone-meta" role="status">Previous message was not confirmed. {retryPhoneSend.retryable === false ? "Use the recovered message above to decide whether to send it again." : <button type="button" disabled={!attachmentsReady || busy || offline} onClick={() => sendPhoneMessage(retryPhoneSend.steer, retryPhoneSend)}>Retry previous send</button>}</p>}
                {attachments.some((file) => isPreviewImage(file) && agent.attachment_capabilities?.image_input === false) && <p className="phone-error">This runtime does not accept image input. Remove the image or switch runtime.</p>}
                {attachments.some((file) => !isPreviewImage(file) && agent.attachment_capabilities?.files === false) && <p className="phone-error">This runtime cannot read uploaded files. Remove the file or switch runtime.</p>}
              <div className="phone-actions phone-composer-actions">
                <button type="button" className="ad-button-icon" aria-label="Attach files" title="Attach files" disabled={offline || busy} onClick={() => attachmentPicker.current?.click()}><PhoneIcon name="paperclip" size={18} /></button>
                {isBusy && <button type="button" aria-label="Cancel turn" disabled={offline || busy} onClick={() => void act(() => cancelTurn(agentId, { target: "turn" }))}>Cancel</button>}
                {agent.steering_available && isBusy && (!queuedInput.length || draftText.trim() || attachments.length > 0) && (
                  <button type="button" disabled={!attachmentsReady || readingDrops || offline || busy || releaseBlocked || (!draftText.trim() && attachments.length === 0) || attachments.some((file) => isPreviewImage(file) ? agent.attachment_capabilities?.image_input === false : agent.attachment_capabilities?.files === false)} onClick={() => sendPhoneMessage(true)}>
                    Steer
                  </button>
                )}
                <button type="submit" className="phone-send-icon ad-button-icon-primary" aria-label="Send" title="Send" disabled={!attachmentsReady || readingDrops || offline || busy || releaseBlocked || (!draftText.trim() && attachments.length === 0) || attachments.some((file) => isPreviewImage(file) ? agent.attachment_capabilities?.image_input === false : agent.attachment_capabilities?.files === false)}>
                  <PhoneIcon name="up" size={14} />
                </button>
              </div>
            </form>
          ) : (
            <div className="phone-chat-resume">
              {error && <p className="phone-error" role="alert">{error}</p>}
              {resumeButton}
            </div>
          )}
        </>
      )}
      </div>}
      <StopAgentDialog
        open={stopOpen}
        busy={busy}
        offline={offline}
        error={error}
        onCancel={() => setStopOpen(false)}
        onStop={() => void act(() => stopAgent(agentId), () => setStopOpen(false))}
        onArchive={() => {
          const go = navigationFromHere();
          void act(() => archiveAgent(agentId), () => {
            setStopOpen(false);
            go(`/project/${encodeURIComponent(agent.project)}`);
          });
        }}
      />
    </div>
  );
}

export function AgentManagement({ agent, offline, busy, act, rename, setRename, error, action }: { agent: AgentState; offline: boolean; busy: boolean; act: (fn: () => Promise<unknown>, after?: (result: unknown) => void) => void; rename: string; setRename: (value: string) => void; error: string | null; action?: "rename" | "group" | "runtime" }) {
  const { data: roles } = useRoles();
  const options = useQuery({ queryKey: ["runtime-options"], queryFn: getRuntimeOptions });
  const [runtime, setRuntime] = useState({ backend: agent.backend, model: agent.model, effort: agent.effort ?? "" });
  const allAgents = useConnection((state) => state.agents);
  const groups = useMemo(() => projectGroupLabels(allAgents, agent.project), [allAgents, agent.project]);
  const [group, setGroup] = useState(agent.group ?? "");
  const groupInvalid = !!groupNameError(group);
  const [archiveConfirm, setArchiveConfirm] = useState(false);
  // A runtime change from either device restarts the switch draft from the
  // agent's live runtime (FS-20.R17).
  useEffect(() => setRuntime({ backend: agent.backend, model: agent.model, effort: agent.effort ?? "" }), [agent.backend, agent.model, agent.effort]);
  useEffect(() => setGroup(agent.group ?? ""), [agent.agent_id, agent.group]);
  const findModel = (backendID: string, modelID: string) => options.data?.backends.find((item) => item.id === backendID)?.models.find((item) => item.id === modelID);
  const backend = options.data?.backends.find((item) => item.id === runtime.backend);
  const model = findModel(runtime.backend, runtime.model);
  const disable = offline || busy || !agent.running || agent.interface !== "chat";
  // Choosing a model always starts from that model's default effort.
  const selectModel = (backendID: string, modelID: string) => setRuntime({ backend: backendID, model: modelID, effort: findModel(backendID, modelID)?.default_effort ?? "" });
  const selectBackend = (backendID: string) => {
    const next = options.data?.backends.find((item) => item.id === backendID);
    selectModel(backendID, (next?.models.find((item) => item.id === next.default_model) ?? next?.models[0])?.id ?? "");
  };
  return (
    <section className="phone-section phone-manage" aria-label="Agent management">
      {(!action || action === "rename") && <form className="phone-card phone-form phone-manage-rename" onSubmit={(event) => { event.preventDefault(); if (rename.trim()) act(() => renameAgent(agent.agent_id, rename.trim()), () => setRename("")); }}>
        <label className="phone-field">Name<input value={rename} placeholder={agent.name || personaIdentityLabel(agent.role, roles?.[agent.role])} onChange={(event) => setRename(event.target.value)} /></label>
        <button type="submit" disabled={offline || busy || !rename.trim()}>Rename</button>
      </form>}
      {(!action || action === "group") && <form className="phone-card phone-form phone-manage-group" onSubmit={(event) => { event.preventDefault(); if (groupInvalid) return; act(() => updateAgentIdentity(agent.agent_id, { group: group.trim() }), () => setGroup(group.trim())); }}>
        <label className="phone-field">Group<GroupPicker id="phone-manage-group" value={group} groups={groups} onChange={setGroup} disabled={offline || busy} /></label>
        <button type="submit" disabled={offline || busy || groupInvalid}>Save group</button>
      </form>}
      {(!action || action === "runtime") && agent.running && agent.interface === "chat" && (
        <form className="phone-card phone-form" onSubmit={(event) => { event.preventDefault(); act(() => switchRuntime(agent.agent_id, runtime)); }}>
          <p className="phone-card-kicker">Runtime</p>
          <label className="phone-field">Backend<select value={runtime.backend} onChange={(event) => selectBackend(event.target.value)}><option value="">Choose…</option>{(options.data?.backends ?? []).map((item) => <option key={item.id} value={item.id}>{item.name || item.id}</option>)}</select></label>
          <label className="phone-field">Model<select value={runtime.model} onChange={(event) => selectModel(runtime.backend, event.target.value)}>{(backend?.models ?? []).map((item) => <option key={item.id} value={item.id}>{item.name || item.id}</option>)}</select></label>
          {(model?.efforts.length ?? 0) > 0 && <label className="phone-field">Effort<select value={runtime.effort} onChange={(event) => setRuntime({ ...runtime, effort: event.target.value })}><option value="">Model default</option>{model!.efforts.map((effort) => <option key={effort} value={effort}>{effort}</option>)}</select></label>}
          <button type="submit" disabled={disable || !runtime.backend || !runtime.model}>Switch runtime</button>
        </form>
      )}
      {!action && <>
      {agent.fast_available && <label className="phone-card phone-check"><input type="checkbox" checked={agent.fast} disabled={disable} onChange={(event) => act(() => setSessionConfig(agent.agent_id, { fast: event.target.checked }))} /> Fast mode</label>}
      <div className="phone-card phone-manage-lifecycle">
        <button type="button" disabled={offline || busy || !agent.clone?.available} title={agent.clone?.reason} onClick={() => { const go = navigationFromHere(); act(() => cloneAgent(agent.agent_id), (result) => go(`/agent/${encodeURIComponent((result as { agent: { agent_id: string } }).agent.agent_id)}`)); }}>Clone</button>
        {agent.clone && !agent.clone.available && <p className="phone-meta">{agent.clone.reason}</p>}
        <button type="button" className="ad-button-danger" disabled={offline || busy} onClick={() => setArchiveConfirm(true)}>Archive</button>
      </div>
      </>}
      {!archiveConfirm && error && <p className="phone-error" role="alert">{error}</p>}
      <ConfirmDialog
        open={archiveConfirm}
        title="Archive this agent?"
        confirmLabel="Archive agent"
        destructive
        pending={busy}
        confirmDisabled={offline}
        confirmDisabledReason={`Reconnect to the ${hostNoun()} to archive this agent.`}
        onCancel={() => setArchiveConfirm(false)}
        onConfirm={() => { const go = navigationFromHere(); act(() => archiveAgent(agent.agent_id), () => go(`/project/${encodeURIComponent(agent.project)}`)); }}
      >
        <p>Restore is available on the desktop.</p>
        {error && <p className="phone-error" role="alert">{error}</p>}
      </ConfirmDialog>
    </section>
  );
}
