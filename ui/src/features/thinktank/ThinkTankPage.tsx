import { useEffect, useLayoutEffect, useMemo, useRef, useState, type MouseEvent, type ReactNode } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import * as Dialog from "@radix-ui/react-dialog";
import {
  sourceFileURL,
  useDeleteThinkTank,
  useThinkTank,
  useThinkTankActivity,
  useThinkTankCommands,
  useThinkTankControl,
  useThinkTankEntries,
  useThinkTankFiles,
  useThinkTankRetry,
  type ThinkTankLaunch,
} from "../../api/thinkTanks";
import { useProjects } from "../../api/config";
import { projectTitle as projectTitleOf } from "../../lib/labels";
import { openSourceFileInBrowser, probeSourceFile, saveSourceFile } from "../../api/client";
import type { AnnotationDraft, FileContent, TranscriptEvent } from "../../api/types";
import { Button, ConfirmDialog } from "../../components/ui";
import { BackIcon, CommandIcon, FileIcon, PauseIcon, RoomIcon } from "../../components/ui/icons";
import { useAgentStore } from "../../store/agentStore";
import { AnnotationContextMenu, type AnnotationMenuState } from "../../components/chat/AnnotationContextMenu";
import { FileViewerView } from "../../components/chat/FileViewer";
import { FileTabsNotice, FileTabsReader } from "../fileTabs/FileTabs";
import { confirmDraftLeave, draftRecoveryAvailable, purgeOwnerDrafts, restoreDrafts, useDraftSummary } from "../fileTabs/drafts";
import { FileEditorLeaveGuard } from "../fileTabs/FileEditorLeaveGuard";
import { UnsavedEdits } from "../../components/chat/ReaderWorkspace";
import { ownerKey, type FileTab } from "../fileTabs/model";
import { ROOM_FILE_KEYS, useFileTabRoute } from "../fileTabs/useFileTabRoute";
import { useDiscussionAnchor } from "./useDiscussionAnchor";
import { SanitizedMarkdown } from "../../components/chat/renderers/SanitizedMarkdown";
import type { FileLink } from "../../components/chat/renderers/filePath";
import { eventRenderer } from "../../components/chat/TranscriptView";
import { RoomQuestionRefresh } from "../../components/chat/DesktopQuestion";
import { resultsByCall } from "../../components/chat/toolLine";
import { canAnnotate, eventDraft, selectionWithin } from "../../lib/annotations";
import { markBackgrounded, nestActivities } from "../../components/chat/runtimeActivity";
import { TurnList, useTurnChoices } from "../../components/chat/TurnList";
import { foldTranscript } from "../../lib/conversation";
import { useAnnotationStore } from "../../store/annotationStore";
import { useUiStore } from "../../store/uiStore";
import { clipAnnotationExcerpt } from "../../lib/annotations";
import { copyText } from "../../lib/copyText";
import { claimWebLink, webLinkActions } from "../../lib/linkActions";
import { MenuPortalContext, PointerContextMenu, type PointerMenuState } from "../../components/ui/PointerContextMenu";
import { agentConversationPath } from "../../lib/agentConversation";
import { NewAgentModal } from "../launch/NewAgentModal";
import type { ThinkTankActivity, ThinkTankDetail, ThinkTankEntry, ThinkTankMember } from "../../schemas/thinkTank";
import {
  entryAuthor,
  entryAddressees,
  entryLabel,
  judgeText,
  memberLabels,
  memberName,
  memberState,
  phaseLabel,
  roomAnnotationSource,
  roomStatus,
  roomTitle,
} from "./roomText";
import { RoomAnnotationTray } from "./RoomAnnotationTray";
import { canRaiseTurnLimit, TurnLimitEditor } from "./TurnLimitEditor";
import { RoomSaveSetup } from "./RoomSaveSetup";
import { RoomComposer } from "./RoomComposer";
import { speakerSlot } from "./speakerSlot";

const STATUS_SYMBOL = { active: "", waiting: "", attention: "!", paused: "Ⅱ", ended: "—" };

/** ThinkTankPage is the room's full conversation page (FS-21.R27) in the Figma
 *  think-tank composition (FS-12.R64, TS-08.R115): breadcrumb, header and
 *  context row, the goal card, then the attributed discussion, the current
 *  action and the composer, with participant cards beside it (TS-08.R87). */
export function ThinkTankPage() {
  const { id = "" } = useParams();
  const room = useThinkTank(id);
  if (room.isLoading) return <section className="project-route-state"><p>Loading Think Tank…</p></section>;
  if (room.isError || !room.data) {
    return (
      <section className="project-route-state">
        <h1>Think Tank unavailable</h1>
        <p>It may have been deleted.</p>
        <Link to="/">Back to projects</Link> · <Link to="/archive">Open Archive</Link>
      </section>
    );
  }
  // Keyed by room so drafts, menus and panels reset when the route changes (INV §1).
  return <Room key={id} room={room.data} />;
}

function Room({ room }: { room: ThinkTankDetail }) {
  const id = room.room_id;
  const navigate = useNavigate();
  const projects = useProjects();
  const entries = useThinkTankEntries(id);
  const activity = useThinkTankActivity(id);
  const [panel, setPanel] = useState<"" | "files" | "commands">("");
  const sourceFocusRef = useRef<HTMLElement | null>(null);
  const files = useThinkTankFiles(id, true);
  const commands = useThinkTankCommands(id, true);
  const agents = useAgentStore((state) => state.agents);
  const runtimeOf = (agentID: string) => {
    const agent = agents[agentID];
    return agent?.model ? [agent.model, agent.effort].filter(Boolean).join(" · ") : "";
  };
  const control = useThinkTankControl(id);
  const retry = useThinkTankRetry(id);
  const remove = useDeleteThinkTank(id);
  const [confirm, setConfirm] = useState<"" | "save" | "end" | "delete">("");
  const [roomActions, setRoomActions] = useState(false);
  const roomActionsTrigger = useRef<HTMLButtonElement>(null);
  const openRoomAction = (action: "save" | "end" | "delete") => {
    setRoomActions(false);
    setConfirm(action);
  };
  const [judgeRepair, setJudgeRepair] = useState(false);
  const [actionError, setActionError] = useState("");
  const [menu, setMenu] = useState<AnnotationMenuState | null>(null);
  const [fileLinkMenu, setFileLinkMenu] = useState<PointerMenuState | null>(null);
  const [fileMenuTarget, setFileMenuTarget] = useState<HTMLDivElement | null>(null);
  const addAnnotation = useAnnotationStore((state) => state.add);
  const discardDrafts = useAnnotationStore((state) => state.discard);
  const pushError = useUiStore((state) => state.pushError);
  const sourceKey = roomAnnotationSource(id);

  // The room's saved file tabs, each tied to the retained source it was opened
  // from; `?file=&source=&line=` name the active one (FS-21.R59, TS-08.R143).
  const fileTabs = useFileTabRoute(ownerKey("room", id), ROOM_FILE_KEYS);
  const draftSummary = useDraftSummary(fileTabs.owner);
  const [draftsReady, setDraftsReady] = useState(false);
  useEffect(() => { void restoreDrafts().finally(() => setDraftsReady(true)); }, []);
  const openFile = (link: FileLink, source: string) => fileTabs.open({ ...link, source });
  const discussionRef = useRef<HTMLOListElement>(null);
  const followLatest = useRef(true);
  const [sentInput, setSentInput] = useState("");
  const rememberDiscussion = useDiscussionAnchor(discussionRef, fileTabs.active?.id ?? "");
  const sentEntry = sentInput && entries.data?.entries.find((entry) => entry.input_id === sentInput);
  useEffect(() => {
    if (!sentEntry) return;
    const discussion = discussionRef.current;
    discussion?.querySelector(`[data-discussion-seq="${sentEntry.seq}"]`)?.scrollIntoView?.({ block: "nearest" });
    setSentInput("");
  }, [sentEntry]);

  // A participant's links open from that participant's retained workspace, so
  // equal relative paths in different workspaces never collide (FS-21.R26).
  const sources = files.data?.sources ?? [];
  const sourceFor = (attemptID: string) => sources.find((s) => s.attempt_ids.includes(attemptID))?.source_id;
  const browserFrom = (attemptID: string) => {
    const source = sourceFor(attemptID);
    return source ? (path: string) => openSourceFileInBrowser(id, source, path) : undefined;
  };
  const openFrom = (attemptID: string) => (link: FileLink | null) => {
    const source = sourceFor(attemptID);
    if (!source) { pushError("The retained workspace source is unavailable. Try again after the room finishes loading."); return; }
    if (link) openFile(link, source);
  };
  const sourceLabel = (tab: FileTab) => {
    const source = sources.find((s) => s.source_id === tab.source);
    return source ? `${source.agent_name} · ${projectTitleOf(projects.data, source.project)}` : "Unavailable workspace";
  };

  const act = (run: () => Promise<unknown>) => {
    setActionError("");
    run().catch((err: unknown) => setActionError(err instanceof Error ? err.message : "That action failed."));
  };

  const byAttempt = useMemo(() => groupActivity(activity.data?.activity ?? []), [activity.data]);
  // Attempt activity reads in the same quiet turns as chat, scoped per attempt;
  // canonical contributions and synthesis are room entries, never hidden here (FS-03.R77).
  const turnChoices = useTurnChoices(room.room_id);
  const status = roomStatus(room);
  const ended = room.phase === "ended";
  const originTitle = projectTitleOf(projects.data, room.origin_project);
  const participants = room.members.filter((m) => m.role === "participant");
  const judges = room.members.filter((m) => m.role === "judge");
  const failedTurn = room.failed.length > 0 && room.hold !== "";
  // Each failed opening is retried explicitly by its attempt (FS-21.R48).
  const failedOpenings = room.phase === "openings" ? room.failed.filter((a) => a.turn === "opening") : [];

  const annotateEntry = (mouse: MouseEvent<HTMLElement>, entry: ThinkTankEntry) => {
    if (entry.kind === "missing_opening" || entry.kind === "pass") return;
    const selected = selectionWithin(mouse.currentTarget);
    mouse.preventDefault();
    const draft: AnnotationDraft = {
      room_anchor: "entry",
      seq: entry.seq,
      excerpt: clipAnnotationExcerpt((selected ?? entry.body).trim()),
      instruction: "",
    };
    setMenu({
      x: mouse.clientX,
      y: mouse.clientY,
      label: selected ? "Annotate selection" : "Annotate whole entry",
      copy: selected ? () => copyText(selected, pushError) : undefined,
      annotate: () => addAnnotation(sourceKey, draft),
      link: claimWebLink(mouse),
      onOpenInBrowser: entry.attempt_id ? browserFrom(entry.attempt_id) : undefined,
    });
  };

  const renderActivity = (agentID: string, events: TranscriptEvent[], attemptID: string) => {
    const toRoomDraft = (draft: AnnotationDraft): AnnotationDraft => ({ ...draft, room_anchor: "activity" } as AnnotationDraft);
    // The room's inspection surface keeps child tool activity (FS-21.R39).
    const nested = nestActivities(markBackgrounded(foldTranscript(events)), { childDetail: true });
    const render = eventRenderer({
      agentId: agentID,
      results: resultsByCall(nested),
      onAnnotate: (draft) => addAnnotation(sourceKey, toRoomDraft(draft)),
      onContextMenu: (mouse, event) => {
        if (!canAnnotate(event)) return;
        const selected = selectionWithin(mouse.currentTarget);
        mouse.preventDefault();
        const draft = eventDraft(event, selected);
        setMenu({
          x: mouse.clientX,
          y: mouse.clientY,
          label: selected ? "Annotate selection" : "Annotate whole event",
          copy: selected ? () => copyText(selected, pushError) : undefined,
          annotate: () => addAnnotation(sourceKey, toRoomDraft(draft)),
          link: claimWebLink(mouse),
          onOpenInBrowser: browserFrom(attemptID),
        });
      },
      onOpenFile: openFrom(attemptID),
      onOpenInBrowser: browserFrom(attemptID),
    });
    return (
      <RoomQuestionRefresh.Provider value={async () => { await activity.refetch({ throwOnError: true }); }}>
        <TurnList agentId={agentID} events={nested} scope={`${attemptID}:`} choices={turnChoices} renderEvents={(list) => render(list, [], 1)} />
      </RoomQuestionRefresh.Provider>
    );
  };

  const shownEntries = entries.data?.entries ?? [];
  const latestSeq = shownEntries[shownEntries.length - 1]?.seq;
  useLayoutEffect(() => {
    const discussion = discussionRef.current;
    if (discussion && !ended && followLatest.current) discussion.scrollTop = discussion.scrollHeight;
  }, [ended, latestSeq]);
  const placed = new Set(shownEntries.map((e) => e.attempt_id).filter(Boolean));
  for (const row of activity.data?.activity ?? []) {
    if (row.published) placed.add(row.attempt_id);
  }
  const loose = [...byAttempt.keys()].filter((attempt) => !placed.has(attempt));
  // A loose attempt is no longer this agent's unfinished turn once the same
  // agent produced later work in another attempt, e.g. a retried turn (FS-21.R39).
  const supersededAttempt = (attempt: string) => {
    const rows = byAttempt.get(attempt)!;
    const agent = rows[0].agent_id;
    const last = Math.max(...rows.map((row) => Date.parse(row.created_at)));
    const later = (other: string, at: string) => other !== attempt && Date.parse(at) > last;
    return shownEntries.some((entry) => entry.agent_id === agent && entry.attempt_id && later(entry.attempt_id, entry.created_at))
      || (activity.data?.activity ?? []).some((row) => row.agent_id === agent && later(row.attempt_id, row.created_at));
  };
  const projectTitle = (project: string) => projectTitleOf(projects.data, project);
  const labels = memberLabels(room.members, (project) => projects.data?.[project]?.title?.trim() ?? "");
  const fileList = files.data?.files ?? [];
  const commandList = commands.data?.commands ?? [];
  const writing = room.active_attempts.map((a) => memberName(room, a.agent_id));
  // Ruled round labels introduce the first opening and the first discussion reply.
  const firstOpening = shownEntries.find((e) => e.kind === "opening" || e.kind === "missing_opening")?.seq;
  const firstReply = shownEntries.find((e) => e.kind === "reply" || e.kind === "pass")?.seq;

  return (
    <div
      className="think-tank-workspace"
      data-reader={fileTabs.active ? "open" : undefined}
      onClickCapture={(event) => rememberDiscussion(event.target)}
    >
    <section className="think-tank" data-ui="think-tank" data-state={room.phase}>
      <header className="think-tank-header" data-slot="header">
        <div className="think-tank-heading">
          <Link className="think-tank-project-link" to={`/project/${encodeURIComponent(room.origin_project)}`}><BackIcon />{originTitle || "Project"}</Link>
          <h1 className="think-tank-title">{roomTitle(room)}</h1>
        </div>
        <div className="think-tank-actions">
          <Button type="button" onClick={() => setPanel("files")}><FileIcon />Files <span className="think-tank-count">{files.isLoading ? "…" : files.isError ? "unavailable" : fileList.length}</span></Button>
          <Button type="button" onClick={() => setPanel("commands")}><CommandIcon />Commands <span className="think-tank-count">{commands.isLoading ? "…" : commands.isError ? "unavailable" : commandList.length}</span></Button>
          {!ended && room.control === "running" && <Button type="button" onClick={() => act(() => control.mutateAsync("pause"))} busy={control.isPending}><PauseIcon />Pause</Button>}
          {!ended && room.control === "pause_requested" && <Button type="button" onClick={() => act(() => control.mutateAsync("resume"))}>Keep going</Button>}
          {!ended && room.control === "paused" && <Button type="button" onClick={() => act(() => control.mutateAsync("resume"))} busy={control.isPending}>Resume</Button>}
          <RoomSaveSetup roomID={room.room_id} title={roomTitle(room)} open={confirm === "save"} onClose={() => setConfirm("")} returnFocus={roomActionsTrigger} />
          <div className="think-tank-action-menu"
            onBlur={(event) => { if (!event.currentTarget.contains(event.relatedTarget)) setRoomActions(false); }}
            onKeyDown={(event) => {
              if (event.key !== "Escape" || !roomActions) return;
              event.preventDefault();
              setRoomActions(false);
              roomActionsTrigger.current?.focus();
            }}>
            <button className="ad-button-secondary" type="button" ref={roomActionsTrigger}
              aria-expanded={roomActions} onClick={() => setRoomActions((open) => !open)}>Room actions</button>
            {roomActions && (
              <div className="think-tank-action-options">
                <Button type="button" onClick={() => openRoomAction("save")}>Save setup</Button>
                {!ended && room.control !== "end_requested" && <Button type="button" variant="danger" onClick={() => openRoomAction("end")}>End discussion</Button>}
                {room.deletable && <Button type="button" variant="danger" onClick={() => openRoomAction("delete")}>Delete</Button>}
              </div>
            )}
          </div>
          {room.pipeline && <Link className="think-tank-pipeline" to={`/pipelines/runs/${encodeURIComponent(room.pipeline.run_id)}`}>Pipeline run</Link>}
        </div>
      </header>
      <div className="think-tank-body" data-slot="body">
        <div className="think-tank-discussion" data-slot="discussion">
          <ol ref={discussionRef} className="think-tank-entries" aria-label="Discussion" onScroll={({ currentTarget }) => {
            followLatest.current = currentTarget.scrollHeight - currentTarget.scrollTop - currentTarget.clientHeight <= 2;
          }}>
            {shownEntries.length === 0 && !entries.isLoading && room.phase !== "openings" && (
              <li className="think-tank-empty">No contributions yet.</li>
            )}
            {entries.data?.clipped && <li className="think-tank-empty">Showing the newest part of a long discussion.</li>}
            {activity.data?.clipped && <li className="think-tank-empty">Showing the newest 5,000 activity records. Earlier activity remains in retained room history.</li>}
            {shownEntries.map((entry) => {
              const member = room.members.find((m) => m.agent_id === entry.agent_id);
              const event = entry.kind === "departure" || entry.kind === "missing_opening" || entry.kind === "pass";
              const intervention = !!entry.input_id;
              const human = intervention && (!entry.actor || entry.actor.kind === "human");
              const variant = human ? "user" : intervention && entry.kind === "user" ? "shared" : entry.kind;
              return (
                <li key={entry.seq} data-discussion-seq={entry.seq}>
                  {entry.seq === firstOpening && <RoundLabel label="Independent openings" note="revealed together" />}
                  {entry.seq === firstReply && <RoundLabel label="Discussion" />}
                  <article
                    className="think-tank-entry"
                    data-slot="entry"
                    data-variant={variant}
                    data-speaker-slot={intervention || event || entry.kind === "stage_context" ? undefined : speakerSlot(member)}
                    onContextMenu={(mouse) => annotateEntry(mouse, entry)}
                  >
                    {intervention && <span className="think-tank-avatar" aria-hidden="true">{human ? "Y" : initials(entryAuthor(entry))}</span>}
                    {!intervention && !event && member && <span className="think-tank-avatar" aria-hidden="true">{initials(member.name)}</span>}
                    {event && <span className="think-tank-event-symbol" aria-hidden="true">{entry.kind === "departure" ? "↗" : entry.kind === "pass" ? "–" : "○"}</span>}
                    <div className="think-tank-entry-main">
                      <header className="think-tank-entry-meta">
                        {entry.agent_id && member?.exists
                          ? <Link className="think-tank-author" to={agentConversationPath(entry.agent_id)}>{entryAuthor(entry)}</Link>
                          : <strong className="think-tank-author">{entryAuthor(entry)}</strong>}
                        {entry.project && <span>{projectTitle(entry.project)}</span>}
                        {entryLabel(entry) && <span className="think-tank-entry-kind">{entryLabel(entry)}</span>}
                        {entry.undiscussed && <span className="think-tank-entry-kind">Not discussed before the end</span>}
                        <time dateTime={entry.created_at}>{new Date(entry.created_at).toLocaleTimeString([], { hour: "numeric", minute: "2-digit" })}</time>
                      </header>
                      {entryAddressees(entry) && <p className="think-tank-addressed">Addressed to {entryAddressees(entry)} · shared with the room</p>}
                      {entry.body && (
                        <div className="think-tank-entry-body">
                          <SanitizedMarkdown text={entry.body} onOpenFile={entry.attempt_id ? openFrom(entry.attempt_id) : undefined} onOpenInBrowser={entry.attempt_id ? browserFrom(entry.attempt_id) : undefined} />
                        </div>
                      )}
                    </div>
                  </article>
                </li>
              );
            })}
            {room.phase === "openings" && (
              <li className="think-tank-hidden-openings">
                <span className="think-tank-symbol" aria-hidden="true"><RoomIcon /></span>
                <h3>Independent openings</h3>
              </li>
            )}
            {loose.map((attempt) => {
              const rows = byAttempt.get(attempt)!;
              const live = room.active_attempts.some((a) => a.attempt_id === attempt);
              return (
                <li key={attempt}>
                  <AttemptActivity
                    label={live ? `${rows[0].agent_name} is working` : supersededAttempt(attempt) ? `${rows[0].agent_name}'s earlier attempt, not published` : `${rows[0].agent_name}'s unfinished turn`}
                    live={live}
                    events={rows}
                    render={renderActivity}
                  />
                </li>
              );
            })}
          </ol>
          <div className="think-tank-status" data-slot="status" data-state={status.tone} role="status" aria-live="polite">
            <span className="think-tank-status-symbol" aria-hidden="true">
              {status.tone === "active" || status.tone === "waiting" ? <span className="think-tank-dots"><i /><i /><i /></span> : STATUS_SYMBOL[status.tone]}
            </span>
            <div className="think-tank-status-main">
            <p className="think-tank-status-text">{status.text}</p>
            {!ended && <p className="think-tank-pending">
              {room.pending.length > 0 && `${room.pending.length} queued · `}
              {room.phase === "openings"
                ? `Openings appear together. ${writing.length === 1 ? `Still writing: ${writing[0]}. ` : ""}Queued messages appear after openings.`
                : room.phase === "setup" ? "Messages are shared when discussion starts."
                  : room.active || room.pending.length > 0 ? "Queued messages are shared after the current turn." : "Messages are shared with everyone."}
            </p>}
            {!ended && room.pending.some(({ actor }) => actor?.kind === "agent") && (
              <p className="think-tank-pending">Queued from {[...new Set(room.pending.map(({ actor }) => actor?.name || "You"))].join(", ")}</p>
            )}
            <div className="think-tank-status-actions">
              {room.phase === "setup" && room.hold && <Button type="button" onClick={() => act(() => retry.mutateAsync({ target: "setup" }))}>Retry launch</Button>}
              {failedOpenings.map((a) => (
                <Button key={a.attempt_id} type="button" onClick={() => act(() => retry.mutateAsync({ target: "turn", attempt_id: a.attempt_id }))}>
                  Retry {memberName(room, a.agent_id)}&rsquo;s opening
                </Button>
              ))}
              {room.phase !== "setup" && room.hold && !ended && failedOpenings.length === 0 && (
                <Button type="button" onClick={() => act(() => retry.mutateAsync({ target: "turn" }))}>{failedTurn ? "Retry turn" : "Resume"}</Button>
              )}
              {ended && room.hold && <Button type="button" onClick={() => act(() => control.mutateAsync("resume"))}>Resume</Button>}
              {failedOpenings.length > 0 && room.control === "paused" && (
                <Button type="button" onClick={() => act(() => control.mutateAsync("resume"))}>Resume</Button>
              )}
              {room.judge_status === "failed" && (
                <>
                  <Button type="button" variant="primary" onClick={() => act(() => retry.mutateAsync({ target: "judge" }))}>Retry synthesis</Button>
                  <Button type="button" onClick={() => setJudgeRepair(true)}>Change judge settings</Button>
                </>
              )}
            </div>
            {actionError && <p className="form-error" role="alert">{actionError}</p>}
            </div>
          </div>
          <RoomComposer room={room} onSent={setSentInput} />
        </div>
        <aside className="think-tank-side" data-slot="participants" aria-label="Participants">
          <details className="think-tank-goal" data-slot="goal">
            <summary>
              <strong>Goal</strong><span className="think-tank-goal-chevron" aria-hidden="true">›</span>
              <span className="think-tank-goal-preview">{room.goal}</span>
            </summary>
            <p>{room.goal}</p>
            {room.actor && <p className="think-tank-goal-files">Created by {room.actor.kind === "human" ? "you" : room.actor.name}</p>}
            {room.attachments.length > 0 && <p className="think-tank-goal-files">Attached: {room.attachments.map((f) => f.name).join(", ")}</p>}
            {room.judge.instructions && <p className="think-tank-goal-files">Synthesis instructions{room.judge.brief_actor && ` from ${room.judge.brief_actor.name}`}: {room.judge.instructions}</p>}
          </details>
          {room.recent_controls.length > 0 && (
            <details className="think-tank-goal">
              <summary><strong>Recent controls</strong><span className="think-tank-goal-chevron" aria-hidden="true">›</span></summary>
              <ul className="think-tank-control-history">
                {room.recent_controls.map((record) => (
                  <li key={record.revision}>
                    <strong>{record.actor.name}</strong> · {record.action}
                  </li>
                ))}
              </ul>
            </details>
          )}
          <div className="think-tank-side-heading"><h2>Participants</h2><span>{participants.length}</span></div>
          <ul className="think-tank-members">
            {participants.map((m) => (
              <MemberCard key={m.agent_id} room={room} member={m} label={labels.get(m.agent_id) ?? m.name} project={projectTitle(m.project)} runtime={runtimeOf(m.agent_id)}>
                <span className="think-tank-member-turns">{m.completed} / {m.limit} turns</span>
              </MemberCard>
            ))}
          </ul>
          {room.judge.enabled && (
            <section className="think-tank-judge">
              <div className="think-tank-side-heading"><h3>Final synthesis</h3><span>{judges.length ? "Judge" : "On"}</span></div>
              {judges.length > 0 ? <ul className="think-tank-members">
                {judges.map((m) => (
                  <MemberCard key={m.agent_id} room={room} member={m} label={labels.get(m.agent_id) ?? m.name} project={projectTitle(m.project)} runtime={runtimeOf(m.agent_id)} />
                ))}
              </ul> : <p className="think-tank-side-note">{judgeText(room.judge_status, room.judge.error)}</p>}
            </section>
          )}
          <details className="think-tank-room-details">
            <summary>Room details</summary>
            <p>{originTitle} · {phaseLabel(room.phase)}</p>
            <p>Started {new Date(room.created_at).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" })}</p>
            <p>Independent openings {room.openings ? "on" : "off"} · Final synthesis {room.judge.enabled ? "on" : "off"}</p>
          </details>
        </aside>
      </div>
      <Dialog.Root open={panel !== ""} onOpenChange={(open) => { if (!open) { setPanel(""); setFileLinkMenu(null); } }}>
        <Dialog.Portal>
          <Dialog.Overlay className="dialog-overlay" data-ui="dialog" data-slot="overlay" />
          <Dialog.Content
            ref={setFileMenuTarget}
            onEscapeKeyDown={(event) => { if (fileLinkMenu) { event.preventDefault(); setFileLinkMenu(null); } }}
            className="dialog-content dialog-layout dialog-layout-wide think-tank-sources"
            data-ui="dialog"
            data-slot="content"
            data-variant="default"
            aria-describedby={undefined}
            onOpenAutoFocus={() => {
              sourceFocusRef.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
            }}
            onCloseAutoFocus={(event) => {
              event.preventDefault();
              sourceFocusRef.current?.focus();
              sourceFocusRef.current = null;
            }}
          >
            <Dialog.Title data-slot="title">{panel === "files" ? "Files" : "Commands"}</Dialog.Title>
            <div className="dialog-scroll-body" data-slot="body">
            {panel === "files" && (
              <section data-ui="think-tank" data-slot="files">
                <p className="think-tank-sources-note">Files changed in participant turns. Each file opens from its participant's retained workspace.</p>
                {files.data?.clipped && <p className="think-tank-sources-note">Files from the newest 10,000 activity records are shown. Earlier changes remain in retained room history.</p>}
                {files.isLoading && <p className="think-tank-sources-note">Loading files…</p>}
                {files.isError && <div className="think-tank-sources-note"><p role="alert">Files could not be loaded.</p><Button type="button" onClick={() => void files.refetch()}>Retry files</Button></div>}
                {!files.isLoading && !files.isError && fileList.length === 0 && <p className="think-tank-sources-note">No files changed in room turns.</p>}
                <ul className="think-tank-source-rows">
                  {fileList.map((f) => (
                    <li key={`${f.source_id}-${f.path}`} onContextMenu={(event) => {
                      event.preventDefault();
                      setFileLinkMenu({ x: event.clientX, y: event.clientY, actions: webLinkActions(f.path, pushError, (path) => openSourceFileInBrowser(id, f.source_id, path)) });
                    }}>
                      <FileIcon />
                      <div><code>{f.path}</code><span>{f.agent_name} · {projectTitle(f.project)}</span></div>
                      <Button type="button" aria-label={f.path} onClick={() => { setPanel(""); openFile({ path: f.path }, f.source_id); }}>Open file ↗</Button>
                    </li>
                  ))}
                </ul>
              </section>
            )}
            {panel === "commands" && (
              <section data-ui="think-tank" data-slot="commands">
                <p className="think-tank-sources-note">Commands from participant activity, not room-level tool calls.</p>
                {commands.data?.clipped && <p className="think-tank-sources-note">Commands from the newest 10,000 activity records are shown. Earlier commands remain in retained room history.</p>}
                {commands.isLoading && <p className="think-tank-sources-note">Loading commands…</p>}
                {commands.isError && <div className="think-tank-sources-note"><p role="alert">Commands could not be loaded.</p><Button type="button" onClick={() => void commands.refetch()}>Retry commands</Button></div>}
                {!commands.isLoading && !commands.isError && commandList.length === 0 && <p className="think-tank-sources-note">No commands ran in room turns.</p>}
                <ul className="think-tank-source-rows">
                  {commandList.map((c) => (
                    <li key={`${c.seq}`}>
                      <CommandIcon />
                      <div><code>{c.command}</code><span>{c.agent_name} · {projectTitle(c.project)} · {c.status || "running"}</span></div>
                    </li>
                  ))}
                </ul>
              </section>
            )}
            </div>
            <div className="form-actions" data-slot="actions">
              <Dialog.Close asChild><button type="button">Close</button></Dialog.Close>
            </div>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
      <FileEditorLeaveGuard />
      {draftSummary.drafts.some((draft) => !draftRecoveryAvailable(draft)) && <p className="file-tabs-notice" role="alert">Some unsaved edits are not confirmed recoverable. Leaving may lose those changes.</p>}
      {draftSummary.drafts.length > 0 && <UnsavedEdits drafts={draftSummary.drafts} labelFor={(draft) => {
        const source = sources.find((item) => item.source_id === draft.source);
        return source ? `${source.agent_name} · ${projectTitle(source.project)}` : draft.source;
      }} onOpen={(draft) => {
        fileTabs.open({ path: draft.path, source: draft.source ?? "" });
      }} />}
      {fileTabs.tabs.length === 0 && <FileTabsNotice />}
    </section>
      {fileTabs.tabs.length > 0 && (
        <div className="think-tank-reader" hidden={!fileTabs.active}>
        <FileTabsReader
          key={fileTabs.owner}
          tabs={fileTabs.tabs}
          active={fileTabs.active}
          jumps={fileTabs.jumps}
          onSelect={fileTabs.select}
          onClose={fileTabs.close}
          onMove={fileTabs.move}
          onResolved={fileTabs.resolved}
          owner={fileTabs.owner}
          // Saved data names a source; the read still goes through this room's
          // retained-source route for it (TS-14.R12).
          contextFor={(tab) => tab.source ?? ""}
          loadFor={(tab) => (path) => loadSourceFile(id, tab.source ?? "", path)}
          probeFor={(tab) => (path) => probeSourceFile(id, tab.source ?? "", path)}
          saveFor={(tab) => (path, baseRevision, content) => saveSourceFile(id, tab.source ?? "", path, baseRevision, content)}
          openBrowserFor={(tab, path) => openSourceFileInBrowser(id, tab.source ?? "", path)}
          sourceLabel={sourceLabel}
          renderView={(reader, strip, tab) => (
            <FileViewerView
              variant="docked"
              reader={reader}
              tabs={strip}
              onClose={() => fileTabs.close(tab.id)}
              onOpenFile={(link) => openFile(link, tab.source ?? "")}
              onOpenInBrowser={(path) => openSourceFileInBrowser(id, tab.source ?? "", path)}
              onSelectionMenu={({ x, y, text, draft, link }) => setMenu({
                x,
                y,
                label: "Annotate selection",
                copy: () => copyText(text, pushError),
                annotate: () => addAnnotation(sourceKey, { ...draft, room_anchor: "file", source_id: tab.source } as AnnotationDraft),
                link,
                onOpenInBrowser: (path) => openSourceFileInBrowser(id, tab.source ?? "", path),
              })}
            />
          )}
        />
        </div>
      )}
      <RoomAnnotationTray room={room} />
      <AnnotationContextMenu menu={menu} onClose={() => setMenu(null)} />
      <MenuPortalContext.Provider value={fileMenuTarget}>
        <PointerContextMenu menu={panel === "files" ? fileLinkMenu : null} onClose={() => setFileLinkMenu(null)} />
      </MenuPortalContext.Provider>
      <ConfirmDialog
        open={confirm === "end"}
        title="End this discussion?"
        confirmLabel="End discussion"
        layout="readable"
        returnFocus={roomActionsTrigger}
        onCancel={() => setConfirm("")}
        onConfirm={() => { setConfirm(""); act(() => control.mutateAsync("end")); }}
      >
        <p>{room.active_attempts.length > 1 ? "The running openings finish first. " : room.active || room.active_attempts.length > 0 ? "The current turn finishes first. " : "The discussion ends immediately. "}No further participant turn starts. {room.judge.enabled ? "The judge then writes the synthesis. " : "There is no final synthesis. "}Private work continues.</p>
      </ConfirmDialog>
      <ConfirmDialog
        open={confirm === "delete"}
        title="Delete this Think Tank?"
        confirmLabel="Delete room"
        destructive
        returnFocus={roomActionsTrigger}
        confirmDisabled={!draftsReady}
        onCancel={() => setConfirm("")}
        onConfirm={() => { void confirmDraftLeave().then((safe) => {
          if (!safe) return;
          setConfirm("");
          act(async () => {
            await remove.mutateAsync(undefined);
            discardDrafts(sourceKey);
            await purgeOwnerDrafts(fileTabs.owner);
            fileTabs.forget();
            navigate(`/project/${encodeURIComponent(room.origin_project)}`);
          });
        }); }}
      >
        <p>This deletes the room's discussion and retained activity. Participant agents and their own conversations stay.{!draftsReady ? " Checking for unsaved file edits…" : draftSummary.drafts.length > 0 ? ` It also permanently discards ${draftSummary.drafts.length} unsaved file edit${draftSummary.drafts.length === 1 ? "" : "s"} stored in this browser.` : ""}{room.judge.enabled && room.judge_status !== "completed" ? " The pending synthesis will not run." : ""}</p>
      </ConfirmDialog>
      <NewAgentModal
        open={judgeRepair}
        groupPicker={false}
        title="Judge settings"
        initialProject={room.origin_project}
        onClose={() => setJudgeRepair(false)}
        onConfigure={(params) => act(() => retry.mutateAsync({ target: "judge", judge: params as ThinkTankLaunch }))}
      />
    </div>
  );
}

function RoundLabel({ label, note }: { label: string; note?: string }) {
  return <p className="think-tank-round" aria-hidden="true"><span />{label}{note && <b>{note}</b>}<span /></p>;
}

/** One participant or judge card: the speaker tint on its leading edge, then
 *  name/project, the live runtime when known, turns, and its current state. */
function initials(name: string) {
  return name.trim().split(/\s+/).slice(0, 2).map((word) => Array.from(word)[0] ?? "").join("").toUpperCase() || "?";
}

function MemberCard({ room, member: m, label, project, runtime, children }: {
  room: ThinkTankDetail;
  member: ThinkTankMember;
  label: string;
  project: string;
  runtime: string;
  children?: ReactNode;
}) {
  const speaking = room.active_attempts.some((a) => a.agent_id === m.agent_id) || room.active?.agent_id === m.agent_id;
  const base = memberState(room, m);
  const state = base === "Judge" ? judgeText(room.judge_status, room.judge.error) || base : base || (room.phase === "ended" ? "Discussion ended" : "Waiting for next turn");
  const canRaise = canRaiseTurnLimit(room, m);
  return (
    <li className="think-tank-member" data-speaker-slot={speakerSlot(m)} data-state={speaking ? "speaking" : m.state}>
      <div className="think-tank-member-top">
        <span className="think-tank-avatar" aria-hidden="true">{initials(m.name)}</span>
        <div><strong>{label}</strong><span>{project}{runtime && ` · ${runtime}`}</span></div>
        {m.exists && <Link className="think-tank-private-link" to={agentConversationPath(m.agent_id)} aria-label={`Private chat with ${label}`}>Private chat ↗</Link>}
      </div>
      <div className="think-tank-member-meta">
        <p className="think-tank-member-state"><i aria-hidden="true" />{state}</p>
        {children}
        {!m.exists && <span>Agent deleted</span>}
        {m.exists && m.archived && <span>Archived</span>}
      </div>
      {m.setup_error && <p className="form-error">{m.setup_error}</p>}
      {(m.instructions || canRaise) && (
        <details className="think-tank-member-instructions">
          <summary>Actions for {label}</summary>
          {m.instructions && <p><strong>Instructions{m.brief_actor && ` from ${m.brief_actor.name}`}</strong><br />{m.instructions}</p>}
          {canRaise && <TurnLimitEditor room={room} member={m} />}
        </details>
      )}
    </li>
  );
}

function groupActivity(rows: ThinkTankActivity[]) {
  const out = new Map<string, ThinkTankActivity[]>();
  for (const row of rows) {
    const list = out.get(row.attempt_id) ?? [];
    list.push(row);
    out.set(row.attempt_id, list);
  }
  return out;
}

/** AttemptActivity shows one attempt's retained tools, diffs and approvals in a
 *  disclosure scoped to that attempt, so equal tool ids never merge across
 *  actors (TS-14.R15). Only the live attempt's controls are actionable. */
function AttemptActivity({ label, live, events, render }: {
  label: string;
  live: boolean;
  events: ThinkTankActivity[];
  render: (agentID: string, events: TranscriptEvent[], attemptID: string) => React.ReactNode;
}) {
  // A gate is held while its own request has no resolution: Q1's answer must
  // not hide Q2 in the same attempt (FS-03.R124/R128).
  const gateID = (row: ThinkTankActivity, key: string) => String((row.event?.data as Record<string, unknown> | undefined)?.[key] ?? "");
  const heldGate = (request: string, resolved: string, key: string) => {
    const settled = new Set(events.filter((row) => row.event?.type === resolved).map((row) => gateID(row, key)));
    return events.some((row) => row.event?.type === request && !settled.has(gateID(row, key)));
  };
  const pending = live && (heldGate("permission_request", "permission_resolved", "tool_call_id") || heldGate("question_request", "question_resolved", "question_id"));
  // A settled attempt's unanswered gate can no longer be answered; a recorded
  // resolution still folds over this default.
  const transcript: TranscriptEvent[] = events
    .filter((row) => row.event)
    .map((row) => ({ ...row.event, seq: row.seq, agent_id: row.agent_id,
      ...(!live && (row.event?.type === "permission_request" || row.event?.type === "question_request")
        ? { data: { ...(row.event.data as object), resolved: "cancelled" } } : {}),
    } as TranscriptEvent));
  const tools = events.filter((row) => row.event?.type === "tool_call").length;
  return (
    <details className="think-tank-activity" data-slot="activity" data-state={live ? "live" : "settled"} open={pending || undefined}>
      <summary>{label}{tools > 0 ? ` · ${tools} tool ${tools === 1 ? "call" : "calls"}` : ""}</summary>
      <fieldset className="think-tank-activity-body">
        {events.some((row) => row.truncated) && <p>Some activity details exceed the display limit. Their retained sequence anchors are preserved.</p>}
        {render(events[0].agent_id, transcript, events[0].attempt_id)}
      </fieldset>
    </details>
  );
}

async function loadSourceFile(roomID: string, sourceID: string, path: string): Promise<FileContent> {
  const url = sourceFileURL(roomID, sourceID, path);
  const response = await fetch(url);
  const body = await response.json().catch(() => ({}));
  if (!response.ok) throw new Error((body as { error?: { message?: string } }).error?.message ?? "That file could not be read.");
  return body as FileContent;
}
