import { useEffect, useRef, useState, type ReactNode } from "react";
import { Link, useLocation, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { confirmDraftLeave, draftPersistenceUnsafe } from "../../features/fileTabs/drafts";
import * as Tabs from "@radix-ui/react-tabs";
import { RevealInFinderProvider } from "../../lib/revealInFinder";
import { cancelTurn, resumeAgent, setSessionConfig, stopAgent, switchRuntime } from "../../api/client";
import { useBackends, useProjects, useRoles } from "../../api/config";
import { antigravityTerminalReason } from "../../schemas/backends";
import { displayLabels, effortLabel, projectTitle as projectTitleFor } from "../../lib/labels";
import { personaIdentityLabel } from "../../lib/personas";
import { sseClient } from "../../api/sse";
import { useAgentStore } from "../../store/agentStore";
import { useAnnotationStore } from "../../store/annotationStore";
import { useTranscriptStore } from "../../store/transcriptStore";
import { useHeldProjection } from "./useHeldProjection";
import { useMarkReplyOpened } from "../../lib/useMarkReplyOpened";
import { useUiStore } from "../../store/uiStore";
import { ContextBar } from "../grid/ContextBar";
import { SubscriptionQuotaDisclosure } from "./SubscriptionQuotaDisclosure";
import { StateBadge, restartHint, stoppedOnError } from "../grid/StateBadge";
import { Badge, ConfirmDialog } from "../ui";
import { BackIcon, FileIcon, SideChatIcon } from "../ui/icons";
import { PointerContextMenu, type PointerMenuState } from "../ui/PointerContextMenu";
import { Composer } from "./Composer";
import { TranscriptView } from "./TranscriptView";
import { QuestionLinks, QuestionTarget } from "./QuestionNavigation";
import { useQuestionActions } from "./useQuestionActions";
import { AgentStage, type PanelSlots } from "./AgentStage";
import { FilesTab, type FilesPlace } from "./FilesTab";
import { PermissionModeToggle } from "./PermissionModeToggle";
import { RuntimeSlider } from "./RuntimeSlider";
import { TerminalTab } from "./TerminalTab";
import { resetRuntimeForBackend, type RuntimeSelection } from "../../lib/runtimeSelection";
import { ownerKey } from "../../features/fileTabs/model";
import { CONVERSATION_FILE_KEYS, useFileTabRoute } from "../../features/fileTabs/useFileTabRoute";
import { copyText } from "../../lib/copyText";
import { RoomCue, ThinkTankTab } from "../../features/thinktank/RoomTurnNotice";
import { useAgentThinkTanks } from "../../api/thinkTanks";
import type { FileLink } from "./renderers/filePath";
import { decodeQuotaState } from "../../lib/quota";
import { QuotaBanner } from "../agent/QuotaBanner";
import { OverflowMenu } from "../shell/OverflowMenu";
import { capVisible } from "../../lib/navCap";
import { deriveAgentSiblings, sameSiblings, type AgentSibling } from "../../lib/agentSiblings";
import { agentConversationPath } from "../../lib/agentConversation";
import { useSearchReference } from "../../features/dashboard/searchReference";
import { useFollowUps, type FollowUp, type FollowUpSource } from "../../api/followUps";
import { sourceConversationPath } from "../../features/followUps/FollowUpsPanel";
import { useFollowUpSource } from "../../features/followUps/useFollowUpSource";
import { cardStatus } from "../../lib/cardStatus";
import { SideChatPanel } from "../../features/sideChat/SideChatPanel";
import { SideChatControls } from "../../features/sideChat/SideChatControls";
import { eligibleSideChatParent, linkedChildren, sideChatDesktopPath } from "../../features/sideChat/placement";
import { DashboardChatPane } from "../grid/DashboardChatPane";

type PinnedView = "files" | "follow-ups";

// What Switch sends. Effort is a live setting with its own state (TS-08.R55).
type StagedRuntime = Pick<RuntimeSelection, "backend" | "model">;

/** Catalog entries by name, keeping a current value the catalog no longer lists. */
function runtimeChoices(entries: Record<string, { name: string }> | undefined, current: string) {
  const listed = displayLabels(Object.entries(entries ?? {}).map(([id, entry]) => [id, entry.name])).map(([id, name]) => ({ id, name }));
  return entries?.[current] || !current ? listed : [{ id: current, name: current }, ...listed];
}

function runtimeSelection({ backend, model }: StagedRuntime): StagedRuntime {
  return { backend, model };
}

function runtimeErrorMessage(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

// initialTab picks the tab a chat panel opens on. An explicit ?tab= wins; then a
// terminal-interface agent defaults to its Terminal tab so a WS attaches right
// after launch and the user sees the live session (the server-side always-on PTY
// drain already prevents a stall, but a transcript-first default would hide the
// terminal until the user clicked over). Everything else defaults to transcript.
// The retired Commands tab maps to Transcript so old links never open empty (FS-03.R80).
export function initialTab(tabParam: string | null, agentInterface?: string): string {
  if (tabParam === "terminal") return "terminal";
  // Commands and Files are no longer tabs; old links land on the transcript.
  if (tabParam === "commands" || tabParam === "files") return "transcript";
  if (tabParam) return tabParam;
  if (agentInterface === "terminal") return "terminal";
  return "transcript";
}

// tabAvailable says whether a tab has content to show for this agent now.
export function tabAvailable(tab: string, inRooms: boolean, agentInterface?: string): boolean {
  if (tab === "think-tank") return inRooms;
  if (tab === "terminal") return agentInterface === "terminal";
  return tab === "transcript";
}

// A sibling link keeps the same route, so remount per agent: tab, staged
// runtime and other panel state belong to one agent (FS-03.R98, INV §1).
export function ChatPanel() {
  const { id = "" } = useParams();
  const [params, setParams] = useSearchParams();
  const agents = useAgentStore((state) => state.agents);
  const offline = useUiStore((state) => state.connection !== "open");
  const agent = agents[id];
  const navigate = useNavigate();
  const sideOpen = agent && eligibleSideChatParent(agent) && params.has("sideChat");
  const closeSide = () => {
    setParams((current) => {
      const next = new URLSearchParams(current);
      next.delete("sideChat");
      return next;
    }, { replace: true });
    document.querySelector<HTMLButtonElement>(".side-chat-open")?.focus({ preventScroll: true });
  };
  const side = sideOpen && <SideChatPanel key={id} parent={agent} agents={agents} initialChild={params.get("sideChat") || undefined} offline={offline}
    openChat={(child) => navigate(`/agent/${encodeURIComponent(child)}`)} onClose={closeSide}
    renderChat={(child) => <DashboardChatPane key={child.agent_id} agent={child} sideChat />} />;
  return <RevealInFinderProvider agentId={id}><AgentPanel key={id} id={id} side={side} /></RevealInFinderProvider>;
}

function AgentPanel({ id, side }: { id: string; side: ReactNode }) {
  const [params, setParams] = useSearchParams();
  const { state: routeState, key: routeKey } = useLocation();
  const archiveSearch = typeof routeState?.archiveSearch === "string" ? routeState.archiveSearch : undefined;
  const agent = useAgentStore((state) => state.agents[id]);
  const parentName = useAgentStore((state) => state.agents[agent?.side_chat?.parent_agent_id ?? ""]?.name);
  const sideChats = useAgentStore((state) => linkedChildren(state.agents, id).length);
  const sideChatsNeedYou = useAgentStore((state) => linkedChildren(state.agents, id).filter((child) => cardStatus(child).kind === "needs").length);
  const waitingSideChat = useAgentStore((state) => linkedChildren(state.agents, id).find((child) => cardStatus(child).kind === "needs")?.agent_id);
  const agentsHydrated = useAgentStore((state) => state.hydrated);
  const agentExpected = useAgentStore((state) => id in state.expected);
  // Keep the previous list while id/name/state are unchanged so other agents'
  // streaming does not re-render the page (TS-08.R137).
  const siblingsRef = useRef<AgentSibling[]>([]);
  const { data: projects } = useProjects();
  const groupOrder = projects?.[agent?.project ?? ""]?.group_order;
  const siblings = useAgentStore((state) => {
    const next = deriveAgentSiblings(state.agents, id, state.order, groupOrder);
    if (!sameSiblings(siblingsRef.current, next)) siblingsRef.current = next;
    return siblingsRef.current;
  });
  const pendingAnnotations = useAnnotationStore((state) => state.bySource[id]?.length ?? 0);
  const discardAnnotations = useAnnotationStore((state) => state.discard);
  const events = useTranscriptStore((state) => state.byAgent[id] ?? []);
  const transcriptSettled = useTranscriptStore((state) => Boolean(state.settled[id]));
  const pendingQuestionIDs = useTranscriptStore((state) => state.liveQuestions[id]);
  const offline = useUiStore((state) => state.connection !== "open");
  const questions = useQuestionActions(id, Boolean(pendingQuestionIDs?.length && agent?.running) && !offline);
  const selectedQuestion = params.get("question");
  const questionSeq = selectedQuestion ? events.find((event) => event.question_id === selectedQuestion && (event.kind ?? event.type) === "question_request")?.seq : undefined;
  const workspace = useRef<HTMLElement>(null);
  const search = useSearchReference(id, agentsHydrated && transcriptSettled, agent?.archived);
  const followUpSource = useFollowUpSource(events, agentsHydrated && transcriptSettled);
  const pushError = useUiStore((state) => state.pushError);
  const { data: backends } = useBackends();
  const { data: roles } = useRoles();
  // The Think Tank tab appears for any room membership, idle or ended (FS-03.R71).
  const memberships = useAgentThinkTanks(id);
  const inRooms = (memberships.data?.rooms ?? []).length > 0;
  // An explicit file URL opens on the transcript, where its reader lives (FS-03.R103).
  const fileAddress = Boolean(params.get(CONVERSATION_FILE_KEYS.file));
  const [tab, setTab] = useState(() => search.requested || followUpSource.requested || fileAddress ? "transcript" : initialTab(params.get("tab"), agent?.interface));
  // The selected tab never outlives its content: an unavailable Think Tank or
  // Terminal shows the transcript (FS-03.R71, INV §1).
  const shownTab = tabAvailable(tab, inRooms, agent?.interface) ? tab : "transcript";
  // Once membership is known to be gone, keep the fallback so a later room does not reselect it.
  useEffect(() => {
    if (tab === "think-tank" && memberships.isSuccess && !inRooms) setTab("transcript");
  }, [tab, memberships.isSuccess, inRooms]);
  // The Files list is the reader's pinned first tab, opened from the header (FS-05.R20).
  const legacyFiles = params.get("tab") === "files";
  const legacyListAddress = legacyFiles && !params.get(CONVERSATION_FILE_KEYS.file);
  // The reader's pinned views: the Files list and Follow-ups (FS-23.R1); one shows at a time.
  const [pinnedView, setPinnedView] = useState<PinnedView | null>(legacyListAddress ? "files" : null);
  const filesList = pinnedView === "files";
  // The list unmounts while a file shows; its folder, filter and scroll wait here (FS-05.R56).
  const filesPlace = useRef<FilesPlace>({ folder: "", filter: "", scroll: 0 });
  const setFilesList = (open: boolean) => setPinnedView((view) => open ? "files" : view === "files" ? null : view);
  const setFollowUpsOpen = (open: boolean) => setPinnedView((view) => open ? "follow-ups" : view === "follow-ups" ? null : view);
  const wasLegacyFiles = useRef(legacyFiles);
  useEffect(() => {
    if (legacyFiles || wasLegacyFiles.current) setFilesList(legacyListAddress);
    if (legacyListAddress) setTab("transcript");
    wasLegacyFiles.current = legacyFiles;
  }, [legacyFiles, legacyListAddress]);
  useEffect(() => { if (search.requested) setTab("transcript"); }, [search.requested, search.reveal?.key]);
  useEffect(() => {
    if (!selectedQuestion) return;
    setTab("transcript");
    if (typeof questionSeq !== "number") return;
    setReveal({ seq: questionSeq });
    let inner = 0;
    const frame = requestAnimationFrame(() => {
      inner = requestAnimationFrame(() => {
        const row = workspace.current?.querySelector<HTMLElement>(`[data-seq="${questionSeq}"]`);
        if (!row) return;
        row.tabIndex = -1;
        row.scrollIntoView?.({ block: "center" });
        row.focus({ preventScroll: true });
      });
    });
    return () => {
      cancelAnimationFrame(frame);
      cancelAnimationFrame(inner);
    };
  }, [id, questionSeq, routeKey, selectedQuestion]);
  useEffect(() => { if (followUpSource.requested) { setTab("transcript"); setPinnedView(null); } }, [followUpSource.requested, followUpSource.reveal]);
  const [reveal, setReveal] = useState<{ seq: number } | null>(null);
  const [runtime, setRuntime] = useState<StagedRuntime>(() => agent ? runtimeSelection(agent) : { backend: "", model: "" });
  // One header slider is open at a time, and each chat starts with all folded (FS-03.R140).
  const [openSlider, setOpenSlider] = useState<string | null>(null);
  useEffect(() => setOpenSlider(null), [id]);
  const slider = (name: string) => ({ open: openSlider === name, onOpenChange: (open: boolean) => setOpenSlider(open ? name : null) });
  const [switchError, setSwitchError] = useState<string | null>(null);
  const [switching, setSwitching] = useState(false);
  const [applyingSetting, setApplyingSetting] = useState<"effort" | "fast" | null>(null);
  const [liveEffort, setLiveEffort] = useState(agent?.effort ?? "");
  const [liveFast, setLiveFast] = useState(agent?.fast ?? false);
  const [headerMenu, setHeaderMenu] = useState<Pick<PointerMenuState, "x" | "y"> | null>(null);
  const [stopGeneration, setStopGeneration] = useState<string | null>(null);
  const [stopping, setStopping] = useState(false);
  const [stopError, setStopError] = useState("");
  const [panelSlots, setPanelSlots] = useState<PanelSlots | undefined>(undefined);
  const [quotaCancelPending, setQuotaCancelPending] = useState(false);
  const [quotaCancelError, setQuotaCancelError] = useState<string | undefined>();
  const [resuming, setResuming] = useState(false);
  const [resumeError, setResumeError] = useState<string | undefined>();
  useEffect(() => setResumeError(undefined), [id]);

  // The agent often isn't in the store yet at mount (it hydrates over SSE), so
  // the useState initializer above can't see its interface. Once it loads, apply
  // the terminal default exactly once — and never over an explicit ?tab= or a
  // manual switch the user already made.
  const appliedDefault = useRef(false);
  useEffect(() => {
    if (search.requested || appliedDefault.current || params.get("tab") || fileAddress) return;
    if (agent?.interface === "terminal") {
      appliedDefault.current = true;
      setTab("terminal");
    }
  }, [agent?.interface, params, search.requested, fileAddress]);

  // A reply can arrive after a newer agent record. Settlement compares with the
  // record on screen now, not the one the request started from.
  const latestAgent = useRef(agent);
  latestAgent.current = agent;

  // A successful switch is published as an updated agent record. Re-seed from
  // that authoritative identity instead of keeping the former pending choice.
  useEffect(() => {
    if (!agent) return;
    setRuntime(runtimeSelection(agent));
  }, [agent?.backend, agent?.model]);
  // A live setting changing must not discard a staged backend or model.
  useEffect(() => {
    if (!agent) return;
    setLiveEffort(agent.effort ?? "");
    setLiveFast(agent.fast ?? false);
    setSwitchError(null);
  }, [agent?.backend, agent?.model, agent?.effort, agent?.fast]);

  useEffect(() => {
    return sseClient.registerOpenAgent(id);
  }, [id]);

  useHeldProjection(id, agent);
  useMarkReplyOpened(shownTab === "transcript" ? agent : undefined);

  // The conversation's saved file tabs; ?file=/?fileLine= name the active one,
  // so a file URL opens it and Back hides the reader (FS-03.R101–R106). Opening
  // a file selects its tab over the Files list, on the transcript where the reader lives.
  const fileTabs = useFileTabRoute(ownerKey("conversation", id), CONVERSATION_FILE_KEYS, { hideSavedOnEntry: legacyListAddress, onOpen: () => { setTab("transcript"); setPinnedView(null); } });
  const togglePinned = async (view: PinnedView) => {
    if (pinnedView !== view && shownTab === "transcript" && draftPersistenceUnsafe() && !(await confirmDraftLeave())) return;
    setTab("transcript");
    setPinnedView((open) => open === view ? null : view);
  };
  const followUps = useFollowUps(agent?.project);
  const followUpCount = followUps.data?.open_counts[id] ?? 0;
  const openFileInViewer = (link: FileLink | null) => { if (link) fileTabs.open(link); };
  const navigate = useNavigate();

  // Reveal a transcript event from the Files list's "Diff" action: switch to the
  // transcript tab (its content is unmounted while another tab is active), then
  // scroll to the [data-seq] node once it has mounted.
  // A follow-up source opens here when it belongs to this chat, else in its own chat (FS-23.R4).
  const openFollowUpSource = (item: FollowUp, source: FollowUpSource) => {
    if (source.path && (!source.agent_id || source.agent_id === id) && item.origin_agent_id === id) openFileInViewer({ path: source.path, line: source.line_from });
    else navigate(sourceConversationPath(item, source));
  };
  const revealInTranscript = (seq: number) => {
    setTab("transcript");
    setReveal({ seq });
    requestAnimationFrame(() =>
      requestAnimationFrame(() => {
        const el = workspace.current?.querySelector(`[data-seq="${seq}"]`);
        if (el) el.scrollIntoView({ behavior: "smooth", block: "center" });
      }),
    );
  };

  // A deep link or hard reload renders before the first agent hydration lands, so
  // an absent agent is not yet evidence the source is gone (FS-13.R16). Claiming
  // it early would offer a destructive discard for drafts whose live source is
  // still arriving, so the missing-source recovery waits for hydration. A launch
  // or clone this client just confirmed waits likewise for its state (FS-02.R86).
  if (!agent && (!agentsHydrated || agentExpected)) {
    return (
      <section className="placeholder-view">
        <h1>Loading agent…</h1>
        <Link to="/">Back</Link>
      </section>
    );
  }

  if (!agent) {
    return (
      <section className="placeholder-view">
        <h1>Agent not found</h1>
        {pendingAnnotations > 0 && (
          <div>
            <p>{pendingAnnotations} pending annotation{pendingAnnotations === 1 ? "" : "s"} cannot be sent because the source agent no longer exists.</p>
            <button type="button" className="ad-button-secondary" onClick={() => discardAnnotations(id)}>Discard pending annotations</button>
          </div>
        )}
        <Link to="/">Back</Link>
      </section>
    );
  }

  // Back targets the agent's project dashboard only when that project is a current,
  // non-archived catalog member; otherwise it falls back to the projects home so a
  // removed/archived project never strands the user on a dead-end route (FS-03.R27).
  const projectActive = !!agent.project && !!projects?.[agent.project] && !projects[agent.project].archived;
  const backTarget = archiveSearch !== undefined ? `/archive${archiveSearch}` : projectActive ? `/project/${agent.project}` : "/";
  const selectedBackend = backends?.backends[runtime.backend];
  const selectedModel = selectedBackend?.models[runtime.model];
  const currentRuntime = runtimeSelection(agent);
  const runtimeChanged = runtime.backend !== currentRuntime.backend || runtime.model !== currentRuntime.model;
  const runtimeListed = !!selectedBackend && !!selectedModel;
  const editableRuntime = agent.running && agent.interface === "chat";
  const terminalResumeReason = agent.interface === "terminal" ? antigravityTerminalReason(backends, agent.backend, "resume", agent.model, agent.terminal_driver) : undefined;
  const currentModel = backends?.backends[agent.backend]?.models[agent.model];
  const stagedRuntime = runtime.backend !== agent.backend || runtime.model !== agent.model;
  // The server gives a switched model its default effort, so a staged model
  // shows that value; the live effort returns with the running model.
  const shownEffort = stagedRuntime ? selectedModel?.default_effort ?? "" : liveEffort;
  const quota = decodeQuotaState(agent.quota);
  const cancelQuotaContinuation = async () => {
    if (!quota || quotaCancelPending) return;
    setQuotaCancelPending(true);
    setQuotaCancelError(undefined);
    try {
      await cancelTurn(agent.agent_id, {
        target: "quota_continuation",
        episode_id: quota.episode_id,
        revision: quota.revision,
      });
    } catch (error) {
      setQuotaCancelError(error instanceof Error ? error.message : String(error));
    } finally {
      setQuotaCancelPending(false);
    }
  };

  const applySetting = async (body: { effort?: string; fast?: boolean }, kind: "effort" | "fast") => {
    if (applyingSetting) return;
    setApplyingSetting(kind);
    setSwitchError(null);
    try {
      const applied = await setSessionConfig(agent.agent_id, body);
      const now = latestAgent.current;
      const superseded = !now || now.backend !== agent.backend || now.model !== agent.model || now.effort !== agent.effort || now.fast !== agent.fast;
      if (superseded) return;
      if (kind === "effort" && applied.effort !== undefined) setLiveEffort(applied.effort);
      if (kind === "fast") setLiveFast(applied.fast);
    } catch (error) {
      // Nothing was shown as applied, so the confirmed values already stand.
      setSwitchError(runtimeErrorMessage(error));
    } finally {
      setApplyingSetting(null);
    }
  };

  const submitRuntimeSwitch = async () => {
    if (!runtimeChanged || !runtimeListed || switching) return;
    setSwitching(true);
    setSwitchError(null);
    try {
      await switchRuntime(agent.agent_id, runtime);
    } catch (error) {
      setRuntime(runtimeSelection(latestAgent.current ?? agent));
      setSwitchError(runtimeErrorMessage(error));
    } finally {
      setSwitching(false);
    }
  };

  const projectTitle = projectTitleFor(projects, agent.project);
  const efforts = selectedModel?.efforts ?? [];
  const sessionSettings = efforts.length > 0 || !!currentModel?.fast;
  const failed = stoppedOnError(agent);
  // Resume reuses the card menu's endpoint and failure toast (FS-02.R27/R28);
  // the page also keeps the refusal beside Resume until the next attempt.
  const resume = async () => {
    if (resuming || terminalResumeReason) return;
    setResuming(true);
    setResumeError(undefined);
    try {
      await resumeAgent(agent.agent_id);
    } catch (error) {
      setResumeError(runtimeErrorMessage(error));
      pushError("Resume failed", runtimeErrorMessage(error));
    } finally {
      setResuming(false);
    }
  };
  const composer = agent.interface === "terminal" ? (
    <p className="terminal-readonly chat-composer" data-slot="composer">
      {agent.running ? "Terminal agents receive input in the terminal tab." : agent.terminal_recovery?.reason || terminalResumeReason || "This terminal agent is stopped. Resume to restart it."}
    </p>
  ) : (
    <div className="chat-composer" data-slot="composer">
      <Composer
        agentId={id}
        busy={agent.state === "busy" || agent.state === "waiting_input"}
        running={agent.running}
        steerable={agent.steering_available}
        attachmentCapabilities={agent.attachment_capabilities}
      />
    </div>
  );

  const currentGeneration = agent.running ? agent.generation : undefined;
  const questionRecovery = agent.question_dispatch === "recovery_required";
  // A stopped agent can still owe cleanup for its previous generation.
  const recovery = agent.running ? undefined : agent.terminal_recovery ?? (questionRecovery
    ? { reason: "Chuck still needs to verify that the previous Codex session ended." } : undefined);
  const stopUnavailable = recovery ? undefined : !agent.running ? "The agent is stopped." : !currentGeneration ? "The current execution is unavailable." : undefined;
  const staleStop = stopGeneration !== null && (stopGeneration === "" ? !recovery : stopGeneration !== currentGeneration);
  const headerActions: PointerMenuState["actions"] = [{
    label: "Copy thread identity",
    select: () => copyText(agent.agent_id, pushError),
  }, {
    label: "Stop agent",
    disabled: !!stopUnavailable,
    description: stopUnavailable,
    select: () => {
      if (!currentGeneration && !recovery) return;
      setStopError("");
      setStopGeneration(recovery ? "" : currentGeneration ?? null);
    },
  }];

  return (
    // data-file-open relaxes the panel's bounded content width in CSS while a file
    // is open. .chat-panel's max-width is set outside the transcript container, so
    // a container query cannot reach it; this is a state attribute of the kind the
    // annotation tray already carries, not a measurement (FS-03.R53, TS-08.R57).
    <section ref={workspace} className="chat-panel" data-ui="agent-workspace" data-state="active" data-file-open={fileTabs.shown ? "true" : undefined} data-variant={agent.interface === "terminal" ? "terminal" : "chat"}>
      <AgentBreadcrumb backTarget={backTarget} backState={archiveSearch !== undefined ? { archiveReturnKey: routeState?.archiveReturnKey } : undefined} backLabel={archiveSearch !== undefined ? "Back to Archive" : projectActive ? "Back to project" : "Back"} project={projectTitle} name={agent.name} agentId={agent.agent_id} siblings={siblings} />
      <div className="side-chat-split" data-open={side ? "true" : undefined}>
      <AgentStage source={agent.agent_id} onSlots={setPanelSlots}>
      <div className="chat-card">
      <header
        className="chat-header"
        data-slot="header"
        onContextMenu={(event) => {
          event.preventDefault();
          setHeaderMenu({ x: event.clientX, y: event.clientY });
        }}
      >
        <AgentIdentity
          name={agent.name}
          state={agent.running || failed ? agent.state : "stopped"}
          status={agent.running ? <StateBadge state={agent.state} /> : failed ? <Badge variant="danger">Error</Badge> : <Badge>Stopped</Badge>}
          details={[personaIdentityLabel(agent.role, roles?.[agent.role]), projectTitle, ...(editableRuntime ? [] : [agent.backend, agent.model, agent.effort]), agent.fast ? "Fast mode" : "Normal speed"]}
        />
        <div className="chat-header-tools">
        <div data-slot="context"><ContextBar detailed value={agent.context_pct} used={agent.context_used} size={agent.context_size} /><SubscriptionQuotaDisclosure value={agent.subscription_quota} /></div>
        <button type="button" className="ad-button-secondary chat-files-button" aria-pressed={filesList && shownTab === "transcript"} title={filesList && shownTab === "transcript" ? "Hide files" : "Show files this agent touched"} onClick={() => void togglePinned("files")}><FileIcon />Files</button>
        {agent.project && <button type="button" className="ad-button-secondary chat-files-button" aria-pressed={pinnedView === "follow-ups" && shownTab === "transcript"} title="Follow-ups parked from this chat" onClick={() => void togglePinned("follow-ups")}>
          Follow-ups <span className="follow-ups-badge" aria-label={`${followUpCount} open`}>{followUpCount}</span>
        </button>}
        {eligibleSideChatParent(agent) && <button type="button" className="ad-button-secondary side-chat-open" aria-expanded={Boolean(side)} title={side ? "Close the side chat. It keeps working." : "Ask about this work without interrupting it"} onClick={() => setParams((current) => {
          const next = new URLSearchParams(current);
          if (next.has("sideChat")) next.delete("sideChat");
          else next.set("sideChat", waitingSideChat ?? "");
          return next;
        }, { replace: true })}>
          <SideChatIcon /><span>Side chat</span>
          {sideChats > 0 && <span className="side-chat-count" data-attention={sideChatsNeedYou > 0 || undefined} aria-label={`${sideChats} open${sideChatsNeedYou ? `, ${sideChatsNeedYou} ${sideChatsNeedYou === 1 ? "needs" : "need"} you` : ""}`}>{sideChats}</span>}
        </button>}
        </div>
        {!agent.running && (
          <button type="button" className="resume-btn ad-button-primary" disabled={resuming || questionRecovery || !!terminalResumeReason} title={terminalResumeReason} onClick={() => void resume()}>
            {resuming ? "Resuming…" : "Resume"}
          </button>
        )}
      </header>
      {agent.side_chat && <SideChatControls key={id} agent={agent} parentName={parentName} parentPath={sideChatDesktopPath} offline={offline} />}
      {agent.question_dispatch === "sending" && <p className="form-info" role="status">Checking answer delivery. New turns will wait.</p>}
      {questionRecovery && <div className="archive-error" role="status">
        <p>Chuck has yet to verify that the previous Codex session ended. Retry cleanup before resuming.</p>
        {!agent.running && <button className="ad-button-secondary" type="button" onClick={() => { setStopError(""); setStopGeneration(""); }}>Retry cleanup</button>}
      </div>}
      {!agent.running && resumeError && (
        <p className="archive-error" role="alert">Resume failed: {resumeError}</p>
      )}
      {failed && (
        <p className="archive-error" role="status">
          Stopped on error{agent.detail ? `: ${agent.detail}` : ""}. {restartHint(agent.interface)}
        </p>
      )}
      <QuotaBanner value={quota} cancelPending={quotaCancelPending} cancelError={quotaCancelError} onCancel={() => void cancelQuotaContinuation()} />
      {editableRuntime && (
        // Two honest groups (FS-03.R47): backend/model stage a change behind
        // Switch, effort and speed apply on selection (FS-12.R61).
        <div className="chat-runtime-picker">
          <div className="chat-runtime-row">
            <div className="chat-runtime-group" role="group" aria-label="Runtime">
              <RuntimeSlider label="Backend" value={runtime.backend} options={runtimeChoices(backends?.backends, runtime.backend)} locked={!backends || switching} {...slider("backend")} onSelect={(backend) => setRuntime(runtimeSelection(resetRuntimeForBackend(backends, backend)))} />
              <RuntimeSlider label="Model" value={runtime.model} options={runtimeChoices(selectedBackend?.models, runtime.model)} locked={!selectedBackend || switching} {...slider("model")} onSelect={(model) => setRuntime({ backend: runtime.backend, model })} />
            </div>
            {sessionSettings && (
              <div className="chat-runtime-group" role="group" aria-label="Session settings">
                {efforts.length > 0 && (
                  <RuntimeSlider
                    label="Effort"
                    value={shownEffort}
                    options={[...(efforts.includes(shownEffort) ? [] : [shownEffort]), ...efforts].map((effort) => ({ id: effort, name: effortLabel(effort) || "Not set" }))}
                    busy={applyingSetting === "effort"}
                    locked={switching || !!applyingSetting || stagedRuntime}
                    hint={stagedRuntime ? "Switch first, then change effort" : undefined}
                    {...slider("effort")}
                    onSelect={(effort) => void applySetting({ effort }, "effort")}
                  />
                )}
                {currentModel?.fast && (
                  // The catalog says this model can go fast, but only the live
                  // session knows whether it really offers the speed tier — a
                  // launch that asked for it and did not get it is a case the
                  // feature deliberately allows (FS-09.R55). Showing an ordinary
                  // enabled off toggle there would let the person flip a control
                  // that silently springs back, so the unavailable case names its
                  // reason and disables the control instead (FS-03.R46, INV §8).
                  agent.fast_available ? (
                    <label className="chat-fast-toggle" title="Fast mode — higher provider usage">
                      <input type="checkbox" aria-label="Fast mode — higher provider usage" checked={liveFast} disabled={switching || !!applyingSetting || stagedRuntime} onChange={(event) => void applySetting({ fast: event.target.checked }, "fast")} /> <span className="chat-fast-name">{applyingSetting === "fast" ? "Applying…" : "Fast"}</span>
                    </label>
                  ) : (
                    <label className="chat-fast-toggle">
                      <input type="checkbox" checked={false} disabled /> Fast mode — this model does not offer it
                    </label>
                  )
                )}
              </div>
            )}
            <PermissionModeToggle
              key={`${agent.agent_id}:${agent.generation ?? ""}`}
              agentId={agent.agent_id}
              generation={agent.generation}
              agentState={agent.state}
              {...slider("permissions")}
            />
            {runtimeChanged ? (
              <div className="chat-runtime-pending">
                <span>Unapplied changes</span>
                <button className="chat-runtime-switch ad-button-primary" type="button" disabled={!runtimeListed || switching} onClick={() => void submitRuntimeSwitch()}>{switching ? "Switching…" : "Switch"}</button>
                <button className="ad-button-secondary" type="button" disabled={switching} onClick={() => setRuntime(currentRuntime)}>Discard</button>
              </div>
            ) : sessionSettings && !openSlider && (
              <span className="chat-runtime-hint">Effort and speed apply to the next turn</span>
            )}
            {switchError && <p className="form-error" role="alert">{switchError}</p>}
          </div>
        </div>
      )}
      <RoomCue agentId={id} />
      <PointerContextMenu menu={headerMenu && { ...headerMenu, actions: headerActions }} onClose={() => setHeaderMenu(null)} />
      <ConfirmDialog
        open={stopGeneration !== null}
        title={`Stop ${agent.name}?`}
        confirmLabel="Stop agent"
        destructive
        pending={stopping}
        confirmDisabled={staleStop}
        confirmDisabledReason="The confirmed execution has ended. Open Stop agent again to stop the current execution."
        onCancel={() => { if (!stopping) setStopGeneration(null); }}
        onConfirm={() => {
          if (stopping || stopGeneration === null || staleStop) return;
          setStopping(true);
          setStopError("");
          void stopAgent(id, stopGeneration || undefined).then(() => setStopGeneration(null)).catch((error: unknown) => {
            const message = runtimeErrorMessage(error);
            setStopError(message);
            pushError("Stop failed", message);
          }).finally(() => setStopping(false));
        }}
      >
        {stopGeneration === "" && recovery
          ? <p>{recovery.reason} Stop retries the cleanup without starting the agent.</p>
          : <p>This stops the running agent. Its session remains available to resume later.</p>}
        {stopError && <p className="form-error" role="alert">{stopError}</p>}
      </ConfirmDialog>
      <Tabs.Root value={shownTab} onValueChange={setTab} className="chat-tabs" data-slot="tabs">
        {/* Only a Think Tank or Terminal view needs a tab bar; otherwise the transcript stands alone. */}
        {(inRooms || agent.interface === "terminal") && (
          <Tabs.List className="chat-tabs-list" data-slot="tabs">
            <Tabs.Trigger value="transcript">Transcript</Tabs.Trigger>
            {inRooms && <Tabs.Trigger value="think-tank">Think Tank</Tabs.Trigger>}
            {agent.interface === "terminal" && <Tabs.Trigger value="terminal">Terminal</Tabs.Trigger>}
          </Tabs.List>
        )}
        <Tabs.Content value="transcript" className="chat-tab-content" data-slot="content">
          {search.notice}
          {followUpSource.notice}
          {agent.running && <QuestionLinks questions={questions.data?.pending_questions.filter((question) => pendingQuestionIDs?.includes(question.question_id))} open={(qid) => navigate(agentConversationPath(id, qid))} />}
          {selectedQuestion && transcriptSettled && questionSeq === undefined &&
            <QuestionTarget agentId={id} questionId={selectedQuestion} offline={offline} />}
          <TranscriptView agentId={id} events={events} sharedRoot={projects?.[agent.project]?.resource_dir ?? ""} sourceActive={!agent.archived} annotationsEnabled={agent.interface === "chat"} forkActionsEnabled={agent.interface === "chat" && !agent.archived} busy={agent.state === "busy"} fileTabs={fileTabs} onOpenFile={openFileInViewer} taskControl={agent.running && Boolean(agent.runtime_capabilities?.background_task_stop)} reveal={followUpSource.reveal ?? reveal} searchReveal={search.reveal} readingSearch={search.requested} panelSlots={panelSlots}
            filesList={{ open: filesList, setOpen: setFilesList, content: <FilesTab agentId={id} place={filesPlace} sharedRoot={projects?.[agent.project]?.resource_dir ?? ""} onReveal={revealInTranscript} onOpenFile={openFileInViewer} /> }}
            followUpsList={agent.project ? { open: pinnedView === "follow-ups", setOpen: setFollowUpsOpen, count: followUpCount, project: agent.project, origin: { agent_id: id, name: agent.name }, onOpenSource: openFollowUpSource } : undefined} />
        </Tabs.Content>
        {inRooms && (
          <Tabs.Content value="think-tank" className="chat-tab-content" data-slot="content">
            <ThinkTankTab agentId={id} />
          </Tabs.Content>
        )}
        {agent.interface === "terminal" && (
          <Tabs.Content value="terminal" className="chat-tab-content" data-slot="content">
            {/* A stopped agent has no PTY bridge to attach to (FS-07.R21), so the
                socket opens only while running and reattaches after Resume (FS-07.R24). */}
            {agent.running ? <TerminalTab agentId={id} /> : <p className="terminal-readonly">The terminal session ended when the agent stopped.</p>}
          </Tabs.Content>
        )}
      </Tabs.Root>
      {composer}
      </div>
      </AgentStage>
      {side}
      </div>
    </section>
  );
}

// The quiet row above the agent card: Back first, then where the agent lives
// (FS-12.R61). The archived page shares it.
// A live page with running siblings swaps the path text for one-click mini
// agent cards (FS-03.R98, FS-12.R70); the archived page passes none.
export function AgentBreadcrumb({ backTarget, backLabel, backState, project, name, agentId, siblings }: { backTarget: string; backLabel: string; backState?: { archiveReturnKey?: string }; project?: string; name: string; agentId: string; siblings?: AgentSibling[] }) {
  const { visible, overflow } = capVisible(siblings ?? [], (entry) => entry.id === agentId);
  return (
    <nav className="chat-breadcrumb" aria-label="Agent location">
      <Link to={backTarget} state={backState}><BackIcon />{backLabel}</Link>
      {visible.length > 0 ? (
        <div className="chat-breadcrumb-siblings">
          {project && <span className="chat-breadcrumb-project" title={project}>{project}</span>}
          {visible.map((entry) => <AgentMiniCard key={entry.id} entry={entry} current={entry.id === agentId} />)}
          {overflow.length > 0 && (
            <OverflowMenu
              count={overflow.length}
              label={`${overflow.length} more running ${overflow.length === 1 ? "agent" : "agents"}`}
              closeKey={agentId}
              className="chat-breadcrumb-overflow"
              menuClassName="chat-breadcrumb-menu"
            >
              {overflow.map((entry) => <AgentMiniCard key={entry.id} entry={entry} menu />)}
            </OverflowMenu>
          )}
        </div>
      ) : (
        <span className="chat-breadcrumb-path">
          {project && <>{project}<span className="chat-breadcrumb-slash" aria-hidden="true">/</span></>}
          {name}
        </span>
      )}
    </nav>
  );
}

function AgentMiniCard({ entry, current = false, menu = false }: { entry: AgentSibling; current?: boolean; menu?: boolean }) {
  const content = <><AgentMonogram name={entry.name} state={entry.state} /><span className="agent-mini-card-name">{entry.name}</span></>;
  if (current) {
    return <span className={`agent-mini-card ${entry.state}`} aria-current="page" title={entry.name}>{content}</span>;
  }
  return (
    <Link className={`agent-mini-card ${entry.state}`} to={agentConversationPath(entry.id)} title={entry.name} role={menu ? "menuitem" : undefined}>
      {content}
    </Link>
  );
}

function AgentMonogram({ name, state }: { name: string; state: string }) {
  return (
    <span className={`agent-monogram ${state}`} aria-hidden="true">
      {(name.match(/[\p{L}\p{N}]/u)?.[0] ?? "·").toUpperCase()}
      <span className="agent-monogram-dot" />
    </span>
  );
}

// Monogram tile, name with its state label, and a "role · project · …" line.
export function AgentIdentity({ name, state, status, details }: { name: string; state: string; status: ReactNode; details: Array<string | false | undefined> }) {
  const parts = details.filter((part): part is string => !!part);
  return (
    <div data-slot="identity">
      <AgentMonogram name={name} state={state} />
      <div className="agent-heading">
        <div className="agent-heading-line">
          <h1>{name}</h1>
          {status}
        </div>
        {parts.length > 0 && (
          <p className="agent-heading-details">
            {parts.map((part, index) => (
              <span key={index}>{index > 0 && <span className="agent-heading-sep"> · </span>}{part}</span>
            ))}
          </p>
        )}
      </div>
    </div>
  );
}
