import { AutoGrowTextarea, VisuallyHidden } from "../components/ui";
import { StopAgentDialog } from "./StopAgentDialog";
import { agentStatus } from "../lib/agentStatus";
import { Fragment, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode, type RefObject } from "react";
import { keepPreviousData, useQuery, useQueryClient } from "@tanstack/react-query";
import { cancelTurn, archiveAgent, decidePermission, getHeldPrompt, getTrackedFiles, QUEUED_FOR_ASSIGNMENT_NOTICE, probeFileContent, getTranscriptWindow, resumeAgent, setSessionConfig, stopAgent, type QueuedPrompt, type HeldPrompt, type TrackedFilesResult } from "../api/client";
import { QueuedInput } from "../components/chat/QueuedInput";
import { RunningTaskControls } from "../components/chat/RunningTasks";
import type { AgentState, AnnotationDraft, AttachmentDescriptor, QuestionRequest, TranscriptEvent } from "../api/types";
import { usePhoneHistory } from "./usePhoneHistory";
import { QuestionCard, type QuestionConflictRead, type QuestionOutcomeRead } from "../components/chat/renderers/QuestionCard";
import { QuestionLinks, QuestionTarget } from "../components/chat/QuestionNavigation";
import { agentConversationPath } from "../lib/agentConversation";
import { useAnnotationStore } from "../store/annotationStore";
import { useReasoningStore } from "../store/reasoningStore";
import { foldTranscript, normalizeEvent, undeliveredQueued } from "../lib/conversation";
import { WorkingIndicator } from "../components/chat/WorkingIndicator";
import { AnnotationJumpContext, AnnotationLinkContext, useAnnotationNavigation } from "../components/chat/annotationNavigation";
import { FileViewerView } from "../components/chat/FileViewer";
import { MenuPortalContext } from "../components/ui/PointerContextMenu";
import type { FileLink } from "../components/chat/renderers/filePath";
import { FileTabsNotice, FileTabsReader } from "../features/fileTabs/FileTabs";
import { ownerKey, pathKey } from "../features/fileTabs/model";
import { fileTabs as savedFileTabs, useFileTabsStore } from "../features/fileTabs/store";
import { useFileTabSet } from "../features/fileTabs/useFileTabSet";
import { eventDraft } from "../lib/annotations";
import { currentToolLabel, resultsByCall } from "../components/chat/toolLine";
import { hideFileChanges, markBackgrounded, nestActivities, withReasoning } from "../components/chat/runtimeActivity";
import { carryLeadKey, projectTurns } from "../components/chat/turnActivity";
import { RevealTaskContext, TurnList, useFocusReturn, useTurnChoices } from "../components/chat/TurnList";
import { PhoneAnnotationButton, PhoneAnnotations, usePhoneAnnotationDelivery } from "./AnnotationForm";
import { useConnection, watchReasoning, type OpenTranscript } from "./connection";
import { getRuntimeOptions } from "./api";
import { navigate, navigationFromHere, usePhoneOverlay } from "./router";
import { useMarkReplyOpened } from "../lib/useMarkReplyOpened";
import { sideChatPath } from "../features/sideChat/SideChatPicker";
import { SideChatControls } from "../features/sideChat/SideChatControls";
import { eligibleSideChatParent, linkedChildren } from "../features/sideChat/placement";
import { PhoneIcon } from "./PhoneIcon";
import { PhoneSheet } from "./PhoneSheet";
import { usePullUpRefresh } from "./pullUpRefresh";
import { useReadingPlace, type PrependFrom } from "./useReadingPlace";
import { InlinePickLayer } from "../components/chat/InlinePickLayer";
import { writePickClipboard } from "../components/chat/inlinePicks";
import { reconcileRecoverySettlement, refreshInputQueries, withdrawHeldMessage } from "../lib/heldMessage";
import { useInputDelivery } from "../components/chat/useInputDelivery";
import { RecoveryOffer } from "../components/chat/RecoveryOffer";
import { ChatQueue } from "../components/chat/ChatQueue";
import { DROP_READING_NOTICE, isPreviewImage } from "../components/chat/attachments";
import { useAttachmentDraft } from "../components/chat/useAttachmentDraft";
import { DraftAttachments, MessageAttachments } from "../components/chat/AttachmentView";
import { ContextBar } from "../components/grid/ContextBar";
import { SubscriptionQuotaDisclosure } from "../components/chat/SubscriptionQuotaDisclosure";
import { useProjects, useRoles } from "../api/config";
import { agentName } from "../lib/labels";
import { personaIdentityLabel } from "../lib/personas";
import type { RoleResponse } from "../schemas/role";
import { decodeQuotaState } from "../lib/quota";
import { QuotaBanner } from "../components/agent/QuotaBanner";
import { QuotaHpBar } from "./QuotaHpBar";
import { PEER_STOP_CONSEQUENCE, peerLabel, peerLabelPeers, peerStopRequest } from "../lib/peerStop";
import { hostNoun } from "../lib/host";
import { AgentManagement } from "./AgentManagement";
import { EventRow, LiveQuestionsContext, phoneDrawnSource, renderRows } from "./ConversationRows";
import { SelectionPencil } from "./SelectionPencil";
import { usePhoneComposer } from "./usePhoneComposer";

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));
const reloadPage = () => window.location.reload();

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
function PhoneQuestionCard({ agent, question, live, latest, disabled, onSettled, onConflict, conflictRead, targeted }: {
  agent: AgentState;
  question: QuestionRequest;
  live: string[];
  latest: string;
  disabled: boolean;
  onSettled: () => void;
  onConflict: () => Promise<void>;
  conflictRead: QuestionConflictRead;
  targeted: boolean;
}) {
  const { data: roles } = useRoles();
  const target = useRef<HTMLElement>(null);
  useEffect(() => {
    if (!targeted) return;
    target.current?.scrollIntoView?.({ block: "nearest" });
    target.current?.focus({ preventScroll: true });
  }, [question.question_id, targeted]);
  return (
    <section ref={target} tabIndex={targeted ? -1 : undefined} className="phone-card phone-decision phone-question" aria-label="Agent question">
      <p className="phone-card-kicker">{agentTitle(agent, roles?.[agent.role])} has a question</p>
      {latest && (
        <blockquote className="phone-quote">
          <span>Latest message</span>
          {clip(latest, 600)}
        </blockquote>
      )}
      <QuestionCard agentId={agent.agent_id} event={{ kind: "question_request", ...question } as TranscriptEvent} live={live} disabled={disabled}
        onResolved={onSettled} onConflict={onConflict} conflictRead={conflictRead} />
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
  useMarkReplyOpened(agent);
  const allAgents = useConnection((state) => state.agents);
  const screen = useRef<HTMLDivElement>(null);
  const parentName = useConnection((state) => state.agents[agent?.side_chat?.parent_agent_id ?? ""]?.name);
  const rev = useConnection((state) => state.transcriptRev[agentId] ?? 0);
  const epoch = useConnection((state) => state.revisionEpoch[agentId] ?? 0);
  const heldRev = useConnection((state) => state.heldRev[agentId] ?? 0);
  const link = useConnection((state) => state.link);
  const offline = link !== "connected";
  const client = useQueryClient();
  const {
    files: attachments, ready: attachmentsReady, error: attachmentError, setError: setAttachmentError, add: addAttachments,
    remove: removeAttachment, drop: dropPhoneFiles, readingDrops, dropErrors, clearDropErrors,
  } = useAttachmentDraft(agentId, agent?.attachment_capabilities);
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
  const [statusReveal, setStatusReveal] = useState<{ seq: number; before?: number }>();
  const [statusRevealError, setStatusRevealError] = useState("");
  const [questionId, setQuestionId] = useState(() => new URLSearchParams(window.location.search).get("question"));
  useEffect(() => {
    const read = () => {
      const id = new URLSearchParams(window.location.search).get("question");
      setQuestionId(id);
      if (id) setTab("chat");
    };
    window.addEventListener("popstate", read);
    return () => window.removeEventListener("popstate", read);
  }, []);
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
  const {
    text, draftText, picks: inlinePicks, autocomplete, composerRef, attachComposer, inputVersion: composerInputVersion,
    composing, pendingCaret, syncAfterEdit, writeDraft, replaceDraft, syncCommandTrigger,
  } = usePhoneComposer(agentId, agent, !offline && chat);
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

  // Older messages are added above the message being read: note where the page
  // was, and put it back once they are drawn.
  const prependFrom = useRef<PrependFrom | null>(null);
  const { transcript, events: recorded, olderEvents, hasOlder, loadingOlder, canShowEarlier, showEarlier, refresh } = usePhoneHistory({
    agentId, enabled: chat, rev, epoch,
    onError: setError,
    onPrepend: () => { prependFrom.current = { height: document.documentElement.scrollHeight, top: window.scrollY }; },
    onDrop: () => { prependFrom.current = null; },
  });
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
  const events = useMemo(() => foldTranscript(recorded, knownQuestions.current.byId), [recorded]);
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
  const atStart = !hasOlder;
  const lead = useMemo(() => {
    const carried = carryLeadKey(events, atStart, knownKeys.current);
    knownKeys.current = carried.known;
    return carried.lead;
  }, [events, atStart]);
  const viewRef = useRef<OpenTranscript | null>(null);
  viewRef.current = transcript.data && !transcript.isPlaceholderData ? { events, lead, rev } : null;
  useEffect(() => watchReasoning(agentId, () => viewRef.current), [agentId]);
  const choices = useTurnChoices(agentId);
  useEffect(() => {
    if (!statusReveal || tab !== "chat" || offline || archived || transcript.isPending || transcript.isPlaceholderData || loadingOlder) return;
    const seq = statusReveal.seq;
    const turn = projectTurns(nestActivities(events), "", lead).find((item) => item.seqs.has(seq));
    if (turn) {
      if (turn.completed) choices.setOpen(turn.key, true);
      setStatusReveal(undefined);
      requestAnimationFrame(() => {
        const row = screen.current?.querySelector<HTMLElement>(`[data-place^="${seq}:"]`);
        row?.scrollIntoView?.({ block: "center" });
      });
      return;
    }

    // Visit the existing bounded history windows until the answer is present.
    // An unchanged leading event after a read means it failed to advance.
    const before = recorded[0]?.seq;
    if (canShowEarlier && before && before > seq && statusReveal.before !== before) {
      setStatusReveal({ seq, before });
      showEarlier();
    } else {
      setStatusReveal(undefined);
      setStatusRevealError("The original Status answer could not be located in the available history.");
    }
  }, [statusReveal, tab, offline, archived, transcript.isPending, transcript.isPlaceholderData, loadingOlder, events, lead, canShowEarlier, recorded]);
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
  const pinnedQuestion = questionId
    ? pendingQuestions?.find((question) => question.question_id === questionId)
    : pendingQuestions?.find((question) => question.delivery !== "async");
  const showQuestionTarget = questionId && !pinnedQuestion && (offline || (transcript.data && !transcript.isPlaceholderData));
  const recordedTarget = showQuestionTarget
    ? events.find((event) => event.kind === "question_request" && event.question_id === questionId && event.resolved)
    : undefined;
  const questionActionsStale = transcript.isPlaceholderData || transcript.isError;
  // Chat tab contents remount. Keep a known-closed question read-only until a
  // current window removes it from the agent's pending set.
  const [conflictReads, setConflictReads] = useState<Record<string, QuestionOutcomeRead | undefined>>({});
  useEffect(() => {
    if (!transcript.data || transcript.isPlaceholderData) return;
    const entries = Object.entries(conflictReads);
    const pendingReads = entries.filter(([id]) => liveQuestions?.includes(id));
    if (pendingReads.length !== entries.length) setConflictReads(Object.fromEntries(pendingReads));
  }, [transcript.data, transcript.isPlaceholderData, conflictReads, liveQuestions]);
  const running = agent?.running;
  const awayFromLatest = useReadingPlace({
    agentId, listRef, prependFrom, rows, olderEvents, tab, ready: !!transcript.data && !transcript.isPlaceholderData, latest: transcript.data,
    running: !!running, stoppedError: !running && chat ? error : null,
  });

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
    <button type="button" className={resumeInChat ? "ad-button-primary" : "ad-button-secondary"} disabled={offline || busy || agent.question_dispatch === "recovery_required"} onClick={() => void act(() => resumeAgent(agentId))}>Resume</button>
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
    <div ref={screen} className="phone-agent">
      <header className="phone-agent-header">
        <div className="phone-agent-title">
          <button type="button" className="phone-agent-back ad-button-secondary" aria-label={`Back to ${agent.side_chat?.active ? "Side Chats" : agent.project}`} onClick={() => navigate(agent.side_chat?.active ? sideChatPath(agent.side_chat.parent_agent_id) : `/project/${encodeURIComponent(agent.project)}`)}>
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
        {eligibleSideChatParent(agent) && <button type="button" className="ad-button-secondary" onClick={() => navigate(sideChatPath(agentId))}>Side Chat</button>}
      </header>
      {agent.side_chat && <SideChatControls agent={agent} parentName={parentName} parentPath={(id) => `/agent/${encodeURIComponent(id)}`} offline={offline} reveal={(seq) => {
        setTab("chat");
        setStatusRevealError("");
        setStatusReveal({ seq });
      }} />}
      {statusReveal && <p role="status">Finding the original Status answer… <button type="button" className="ad-button-secondary" onClick={() => setStatusReveal(undefined)}>Cancel</button></p>}
      {statusRevealError && <p role="status">{statusRevealError}</p>}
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
      {agent.question_dispatch === "sending" && <p className="phone-meta" role="status">Checking answer delivery. New turns will wait.</p>}
      {agent.question_dispatch === "recovery_required" && <section className="phone-card">
        <p role="status">Chuck has yet to verify that the previous Codex session ended. Retry cleanup before resuming.</p>
        {!agent.running && <button type="button" className="ad-button-secondary" disabled={offline || busy} onClick={() => void act(() => stopAgent(agentId))}>Retry cleanup</button>}
      </section>}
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
            moveButtons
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
          <QuestionLinks questions={pendingQuestions} open={(qid) => navigate(agentConversationPath(agentId, qid))} />
          {loadingOlder ? (
            <p className="phone-meta" role="status">Loading earlier messages…</p>
          ) : canShowEarlier && (
            <button type="button" className="phone-view-more" onClick={showEarlier}>View more</button>
          )}
          <div className="phone-transcript phone-transcript-bubbles" role="list" aria-label="Conversation" ref={listRef} onFocus={trackFocus}>
            <LiveQuestionsContext.Provider value={liveQuestions}>
              <AnnotationLinkContext.Provider value={annotation.link}>
                <AnnotationJumpContext.Provider value={annotation.jump}>
                  <RevealTaskContext.Provider value={annotation.jump}>
                    <TurnList agentId={agentId} events={rows} lead={lead} choices={choices} renderEvents={(list) => renderRows(agentId,
                      recordedTarget ? list.filter((event) => event.kind !== "question_request" || event.question_id !== questionId) : list,
                      toolResults, annotate, openTranscriptFile, [], 1)} />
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
          {pinnedQuestion && liveQuestions && (
            <PhoneQuestionCard key={pinnedQuestion.question_id} agent={agent} question={pinnedQuestion} live={liveQuestions}
              latest={pending ? "" : latest} disabled={offline || (pinnedQuestion.delivery === "async" && questionActionsStale)} onSettled={refresh}
              targeted={questionId === pinnedQuestion.question_id}
              conflictRead={{
                status: conflictReads[pinnedQuestion.question_id],
                setStatus: (status) => setConflictReads((current) => ({ ...current, [pinnedQuestion.question_id]: status })),
              }}
              onConflict={async () => { await transcript.refetch({ throwOnError: true }); }} />
          )}
          {showQuestionTarget && (
            <QuestionTarget agentId={agentId} questionId={questionId} offline={offline} phone recorded={recordedTarget} />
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
              onDrop={(event) => { if (!event.dataTransfer.files.length) return; event.preventDefault(); setDraggingFiles(false); dropPhoneFiles(event.dataTransfer); }}
              onSubmit={(event) => {
                event.preventDefault();
                sendPhoneMessage(false);
              }}
            >
              <input ref={attachmentPicker} className="ad-visually-hidden" type="file" multiple aria-label="Choose files to attach" onChange={(event) => { if (event.target.files) addAttachments(event.target.files, "picker"); event.target.value = ""; }} />
              <DraftAttachments files={attachments} onRemove={removeAttachment} disabled={busy} />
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
                  if (images.length) { addAttachments(images, "paste"); if (!event.clipboardData.getData("text/plain")) event.preventDefault(); }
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
        archiveBlocked={linkedChildren(allAgents, agentId)}
        onOpenChild={(id) => navigate(`/agent/${encodeURIComponent(id)}`)}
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
