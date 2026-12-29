import { AutoGrowTextarea, ConfirmDialog } from "../../components/ui";
import * as Dialog from "@radix-ui/react-dialog";
import { FileViewer } from "../../components/chat/FileViewer";
import { type FileLink } from "../../components/chat/renderers/filePath";
import { useMemo, useRef, useState } from "react";
import { Link } from "react-router-dom";
import {
  PipelineAPIError,
  useDeletePipelineRun,
  usePipelineControl,
  usePipelineRun,
  usePipelineRuns,
} from "../../api/pipelines";
import type { PipelineRunDetail } from "../../schemas/pipeline";
import { decisionOnlyLabel, evidenceVisits } from "../../lib/ownerDecision";
import { useAgentStore } from "../../store/agentStore";
import { useProjects } from "../../api/config";
import { projectTitle } from "../../lib/labels";
import { RunWorkspace } from "./RunWorkspace";
import { WorkspaceRemoveDialog } from "./WorkspaceRemoveDialog";
import { pipelineActionError as messageOf, pipelineAgentLabel, pipelineAttentionText, pipelineStageLabels } from "./pipelineLabels";

export function RunsLedger() {
  const query = usePipelineRuns();
  const pages = query.data?.pages ?? [];
  const runs = useMemo(() => {
    const byID = new Map(pages.flatMap((page) => page.runs).map((run) => [run.run_id, run]));
    return [...byID.values()].sort((a, b) => b.updated_at.localeCompare(a.updated_at));
  }, [pages]);
  const total = pages[0]?.total ?? runs.length;
  const projects = useProjects();

  if (query.isLoading) return <RunsSkeleton />;
  if (query.error) return <p className="form-error">{query.error.message}</p>;
  if (runs.length === 0) return <section className="pipeline-empty pipeline-empty-ledger"><strong>No runs yet</strong><p>Start a run to turn a reusable template into supervised work.</p></section>;

  return (
    <section className="pipeline-ledger-section">
      <div className="pipeline-ledger-caption"><span>{total} retained runs <span aria-hidden="true">·</span> Newest first</span><span className="pipeline-refresh-state" role="status">{query.isFetching ? "Updating ledger…" : "Ledger up to date"}</span></div>
      <div className={query.isFetching ? "pipeline-ledger pipeline-updating" : "pipeline-ledger"} data-ui="pipeline-run-list" data-slot="list">
      <div className="pipeline-ledger-head" aria-hidden="true"><span>Run</span><span>Current / final stage</span><span>Project</span><span>State / outcome</span><span>Updated</span><span /></div>
      {runs.map((run) => (
        <Link className="pipeline-ledger-row" key={run.run_id} to={`/pipelines/runs/${encodeURIComponent(run.run_id)}`} data-slot="item">
          <span className="pipeline-ledger-identity"><strong>{run.display_name || "Pipeline run"}</strong></span>
          <span className="pipeline-ledger-stage">{run.diagnostics.some(({ code }) => code === "frozen_stage_title_unavailable")
            ? "Stage unavailable"
            : run.current_stage_title || (run.current_stage_id ? "Untitled stage" : "Complete")}</span>
          <span className="pipeline-ledger-project">{projectTitle(projects.data, run.project)}</span>
          <span className="pipeline-ledger-status"><span className={`pipeline-state pipeline-state-${run.state}`}>{humanize(run.state)}</span>{run.final_outcome && <small className={`pipeline-outcome pipeline-state-${run.final_outcome}`}>{humanize(run.final_outcome)}</small>}</span>
          <time dateTime={run.updated_at}>{formatRelative(run.updated_at)}</time>
          <span className="pipeline-row-arrow" aria-hidden="true">→</span>
          {run.diagnostics.map((diagnostic) => <small className="form-error pipeline-ledger-diagnostic" key={diagnostic.code}>{diagnostic.message}</small>)}
        </Link>
      ))}
      <footer className="pipeline-ledger-footer">
        <span>{runs.length} of {total} retained runs</span>
        {query.hasNextPage
          ? <button type="button" disabled={query.isFetchingNextPage} onClick={() => void query.fetchNextPage()}>{query.isFetchingNextPage ? "Loading…" : "More runs"}</button>
          : <span className="pipeline-history-complete">Complete history loaded</span>}
      </footer>
      </div>
    </section>
  );
}

export function RunDetail({ runID, onDeleted }: { runID: string; onDeleted: () => void }) {
  const detail = usePipelineRun(runID);
  const continueRun = usePipelineControl("continue");
  const retryRun = usePipelineControl("retry");
  const replaceOwner = usePipelineControl("replace");
  const repairCleanup = usePipelineControl("repair-cleanup");
  const stopRun = usePipelineControl("stop");
  const deleteRun = useDeletePipelineRun();
  const projects = useProjects();
  const [continuation, setContinuation] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [removeOpen, setRemoveOpen] = useState(false);
  const [confirming, setConfirming] = useState<"stop" | "delete" | null>(null);

  if (detail.isLoading) return <RunDetailSkeleton />;
  const deleted = detail.error instanceof PipelineAPIError && detail.error.status === 404;
  if (deleted || !detail.data) {
    // FS-14.R43: a deleted run explains itself in product language; any other
    // read failure keeps its transport detail visible rather than claiming the
    // record is gone.
    return <section className="pipeline-missing">
      <p className="pipeline-eyebrow">Run unavailable</p>
      <h2>{deleted ? "This run is gone." : "This run could not be loaded."}</h2>
      <p>{deleted ? "It may have been deleted in another tab. Other runs still retain their frozen setup." : "The run record could not be read just now. Return to Runs and open it again."}</p>
      {!deleted && detail.error && <p className="form-error">{detail.error.message}</p>}
      <Link to="/pipelines/runs">Return to Runs</Link>
    </section>;
  }

  const data = detail.data;
  const run = data.run;
  const orchestratorRuntime = data.orchestrator ?? run.orchestrator;
  // The frozen template supplies both historical names and their positions.
  const stages = data.template.stages;
  const stageTitles = pipelineStageLabels(stages);
  const stageIndex = stages.findIndex((item) => item.id === run.current_stage_id);
  const stage = stageIndex >= 0 ? stages[stageIndex] : undefined;
  const currentTask = data.stage_tasks.find((item) => item.task_id === run.current_task_id) ?? data.stage_tasks.find((item) => item.stage_id === run.current_stage_id && item.state !== "completed");
  const paused = run.state === "paused";
  const canContinue = data.controls.continue.eligible;
  const canRetry = data.controls.retry.eligible;
  // Continue approves a checkpoint, answers the owner's question, or resumes a
  // paused run with a fresh recovery allowance (FS-14.R99).
  const continueMode = !canContinue ? "" : run.pending_action === "await_approval" ? "approve" : run.attention_reason === "needs_input" ? "answer" : "resume";
  const continuationRequired = continueMode === "answer";
  const continuationOffered = !data.controls.continue.requires_empty_input && (continueMode === "answer" || continueMode === "resume");
  // A pause whose stage agent is no longer assigned — its turn was interrupted by a
  // restart, an exit or repeated non-reporting, or (older records) its launch or resume
  // failed — is a pause no chat can resolve: the interrupted assignment refuses any
  // report from that agent's chat, so Open agent there is a dead end. Withhold it and
  // name the routes that work (FS-14.R48).
  const legacyRecovered = (run.attention_reason.startsWith("restart_") && !canContinue) || run.attention_reason === "launch_failed" || run.attention_reason === "resume_failed";
  const recovered = paused && !currentTask?.room && (currentTask?.state === "interrupted" || legacyRecovered);
  const recoveredCause = run.attention_reason.startsWith("restart_") ? "Chuck stopped the stage agent when it restarted"
    : run.attention_reason === "launch_failed" || run.attention_reason === "resume_failed" ? "The stage agent is not running after this failure"
    : "The stage agent is no longer working on this stage";
  const terminal = run.state === "completed" || run.state === "stopped";
  const owner = currentTask?.standing_owner;
  const cancelledBeforeOwnerStarted = run.final_outcome === "cancelled" && !owner?.agent_id && !owner?.name;
  const nextStage = !terminal && stage ? stages[stageIndex + 1] : undefined;
  const busy = continueRun.isPending || retryRun.isPending || replaceOwner.isPending || repairCleanup.isPending || stopRun.isPending || deleteRun.isPending;
  const attention = pipelineAttentionText(run.attention_reason, stageTitles);
  const roomAttention = currentTask?.attention_reason;
  const duplicateRoomAttention = roomAttention && (
    run.attention_reason === roomAttention || run.attention_reason.endsWith(`: ${roomAttention}`)
  );
  // The run projection owns the refusal reason and limit (FS-14.R86).
  const outputLimit = run.pending_action === "accept_room_output" && currentTask?.output_refusal?.code === "synthesis_too_large"
    ? currentTask.output_refusal.limit : undefined;
  const rationale = canContinue ? data.controls.continue.reason
    : canRetry ? data.controls.retry.reason
    : "";

  const control = (action: "continue" | "retry" | "stop") => {
    setError(null);
    const mutation = action === "continue" ? continueRun : action === "retry" ? retryRun : stopRun;
    mutation.mutate(
      { id: run.run_id, revision: run.revision, input: action === "continue" && continuationOffered ? continuation : "" },
      { onSuccess: () => setContinuation(""), onError: (reason) => setError(messageOf(reason)) },
    );
  };

  return (
    <article className={detail.isFetching ? "pipeline-run-page pipeline-updating" : "pipeline-run-page"} data-ui="pipeline-run">
      <Link className="pipeline-back-link" to="/pipelines/runs">← All runs</Link>
      <section className="pipeline-run-hero" data-slot="live">
        <div className="pipeline-run-title"><div><div className="pipeline-run-identity"><h2>{run.display_name || data.template.title}</h2><span className={`pipeline-state pipeline-state-${run.state}`}>{run.final_outcome || run.state}</span></div><p>{run.goal}</p><p className="pipeline-run-context">{projectTitle(projects.data, run.project)} · {data.template.title}</p></div><div className="pipeline-live-stage"><small>{terminal ? "Final position" : "Current stage"}</small><strong>{stageTitles.get(run.current_stage_id) ?? (run.current_stage_id ? "Stage unavailable" : "Complete")}</strong>{stage && <span>Stage {stageIndex + 1} of {stages.length}</span>}{nextStage && <span>Usual next: {stageTitles.get(nextStage.id)}</span>}{!terminal && <span>Automatic recovery {run.recovery_rounds_used} of {run.recovery_limit}</span>}</div></div>
        {data.workspace && <RunWorkspace workspace={data.workspace} terminal={terminal} onRemove={() => setRemoveOpen(true)} />}
        {removeOpen && data.workspace && <WorkspaceRemoveDialog workspaceID={data.workspace.workspace_id} onClose={() => setRemoveOpen(false)} />}
        {currentTask?.room && !duplicateRoomAttention && <div className="pipeline-owner-strip"><div><small>Think Tank stage</small><strong>{roomPhaseLabel(currentTask)}</strong><span>{roomAttention || "The judge's published synthesis becomes this stage's output."}</span></div></div>}
        {currentTask && !currentTask.room && <div className="pipeline-owner-strip"><div><small>Standing owner</small>{cancelledBeforeOwnerStarted
          ? <strong>No owner started this attempt</strong>
          : <><strong>{pipelineAgentLabel(currentTask.standing_owner, "Starting")}</strong><span>{humanize(currentTask.standing_owner.state || currentTask.state)}</span></>}</div>{currentTask.coordinator && <div><small>Stage coordinator</small><strong>{pipelineAgentLabel(currentTask.coordinator, "Starting")}</strong><span>{currentTask.coordinator.report_summary ? "Reports to standing owner" : humanize(currentTask.coordinator.state || "assigned")}</span></div>}</div>}
        <section className={run.attention_reason ? "pipeline-recovery" : "pipeline-run-controls"} aria-label={run.attention_reason ? "Run needs attention" : "Run controls"}>
        {run.attention_reason && <><p className="pipeline-recovery-label">Needs attention</p><h3>{outputLimit ? "Synthesis exceeds the output limit" : humanize(attention)}</h3>{outputLimit ? <p>The output for {stageTitles.get(run.current_stage_id) || "this stage"} has a {outputLimit.toLocaleString("en-US")}-character limit. {rationale}</p> : rationale && <p>{rationale}</p>}{run.pause_question && <p><strong>Question:</strong> {run.pause_question}</p>}{recovered && <p>{recoveredCause}, so its chat can no longer report against this run.</p>}</>}
        {continuationOffered && <label className="form-field pipeline-continuation"><span>{continuationRequired ? "Your answer" : "Instructions (optional)"}</span><AutoGrowTextarea rows={3} value={continuation} onChange={(event) => setContinuation(event.target.value)} /></label>}
        <div className="pipeline-run-actions" data-slot="actions">
          {canContinue && <div className="pipeline-action-choice"><button type="button" className="ad-button-primary" disabled={busy || (continuationRequired && !continuation.trim())} onClick={() => control("continue")}>{continueMode === "approve" ? "Approve" : continueMode === "answer" ? "Send answer" : "Resume run"}</button>{continuationRequired && !continuation.trim() ? <small>Write your answer to the run's question first.</small> : !run.attention_reason && <small>{data.controls.continue.reason}</small>}</div>}
          {canRetry && <div className="pipeline-action-choice"><button type="button" className={canContinue ? undefined : "ad-button-primary"} disabled={busy} onClick={() => control("retry")}>{currentTask?.room ? "Retry output acceptance" : "Retry stage"}</button>{(canContinue || !run.attention_reason) && <small>{data.controls.retry.reason}</small>}</div>}
          {data.controls.replace.eligible && <div className="pipeline-action-choice"><button type="button" disabled={busy || !orchestratorRuntime.backend || !orchestratorRuntime.model} onClick={() => replaceOwner.mutate({ id: run.run_id, revision: run.revision, orchestrator: orchestratorRuntime }, { onError: (reason) => setError(messageOf(reason)) })}>Replace standing owner</button><small>{data.controls.replace.reason || "Cancels the unfinished assignment and retains stage work for the replacement."}</small></div>}
          {data.controls.repair_cleanup.eligible && <div className="pipeline-action-choice"><button type="button" className={canContinue || canRetry ? undefined : "ad-button-primary"} disabled={busy} onClick={() => repairCleanup.mutate({ id: run.run_id, revision: run.revision }, { onError: (reason) => setError(messageOf(reason)) })}>Repair cleanup</button><small>{data.controls.repair_cleanup.reason || "Retries only the recorded cleanup work."}</small></div>}
          {currentTask?.room && <Link className="pipeline-link-button" to={`/think-tank/${currentTask.room.room_id}`}>Open Think Tank</Link>}
          {run.current_agent_id && !recovered && !currentTask?.room && <Link className="pipeline-link-button" to={`/agent/${run.current_agent_id}`}>Open agent</Link>}
          {!terminal && data.controls.stop.eligible && <button type="button" className="btn-danger" disabled={busy} onClick={() => setConfirming("stop")}>Stop run</button>}
          {terminal && <button type="button" className="btn-danger" disabled={busy} onClick={() => setConfirming("delete")}>Delete run record</button>}
        </div>
        {error && <p className="form-error">{error}</p>}
        </section>
        <ConfirmDialog open={confirming === "stop"} title="Stop this run?" confirmLabel="Stop run" destructive onCancel={() => setConfirming(null)} onConfirm={() => { setConfirming(null); control("stop"); }}>
          <p>Stopping cancels the current stage and all of its unfinished work, including delegated agents. Completed results stay on this page. A stopped run cannot be resumed.</p>
        </ConfirmDialog>
        <ConfirmDialog open={confirming === "delete"} title="Delete this run record?" confirmLabel="Delete run record" destructive onCancel={() => setConfirming(null)} onConfirm={() => { setConfirming(null); deleteRun.mutate(run.run_id, { onSuccess: onDeleted, onError: (reason) => setError(messageOf(reason)) }); }}>
          <p>The run's page, timeline and results are removed. Its agents, transcripts and tasks are kept.</p>
        </ConfirmDialog>
      </section>

      <section className="pipeline-timeline" data-slot="timeline">
        <div className="pipeline-timeline-heading"><div><p className="pipeline-eyebrow">Durable stage work</p><h3>{data.stage_tasks.length} task{data.stage_tasks.length === 1 ? "" : "s"}</h3></div><span>Oldest → newest</span></div>
        <ol>
          {data.stage_tasks.map((item) => <StageTask key={item.task_id} task={item} tasks={data.stage_tasks} titles={stageTitles} title={stageTitles.get(item.stage_id) || "Stage unavailable"} current={item.task_id === run.current_task_id} />)}
        </ol>
      </section>
    </article>
  );
}

/** roomPhaseLabel names a Think Tank stage's phase without reading a transcript
 *  (FS-14.A50, R86). */
function roomPhaseLabel(task: PipelineRunDetail["stage_tasks"][number]) {
  const room = task.room;
  if (!room) return "";
  if (task.result) return task.result.outcome === "success" ? "Judge synthesis accepted" : humanize(task.result.outcome);
  if (task.attention_reason === "Accepting judge output") return "Accepting judge output";
  if (task.state === "interrupted") return "Needs room recovery";
  if (task.state === "waiting") return "Paused";
  if (room.judge_status && room.judge_status !== "waiting" && room.phase === "ended") return "Judge synthesizing";
  return room.phase === "setup" ? "Setting up participants" : room.phase === "openings" ? "Independent openings" : "Discussion";
}

/** decisionLabel states the owner's recorded routing choice (FS-14.R103). */
function decisionLabel(decision: NonNullable<PipelineRunDetail["stage_tasks"][number]["decision"]>, titles: Map<string, string>) {
  if (decision.action === "complete") return "Completed the run";
  if (decision.action === "needs_input") return `Asked: ${decision.question}`;
  return `Next: ${titles.get(decision.stage_id) || "Untitled stage"}`;
}

/** manifestOutputPath reads a declared output as a manifest path only when the
 *  output's slug name is `manifest` or ends in `-manifest`, `-manifest-path` or
 *  `-manifest-file`, so `manifest-summary` stays prose. The value is the file's
 *  literal name: no URL, fragment, query or line-suffix parsing, because `#`,
 *  `?`, `[` and `:` are ordinary filename characters (FS-14.R38). Padded or
 *  multi-line values are prose. */
export function manifestOutputPath(name: string, value: string): FileLink | null {
  if (!/(^|-)manifest(-(path|file))?$/.test(name) || !value || value.trim() !== value || /[\r\n]/.test(value)) return null;
  return { path: value };
}

function StageTask({ task, tasks, titles, title, current }: { task: PipelineRunDetail["stage_tasks"][number]; tasks: PipelineRunDetail["stage_tasks"]; titles: Map<string, string>; title: string; current: boolean }) {
  const [file, setFile] = useState<FileLink | null>(null);
  const fileTrigger = useRef<HTMLButtonElement | null>(null);
  const outcome = task.result?.outcome || task.state;
  const room = task.room;
  const decisionOnly = decisionOnlyLabel(task, tasks);
  const evidence = evidenceVisits(task, tasks, titles);
  return <li id={`visit-${task.task_id}`} className={current ? "pipeline-timeline-item pipeline-timeline-current" : "pipeline-timeline-item"} data-slot="attempt">
    <span className="pipeline-timeline-line" aria-hidden="true" />
    <details open={current}>
      <summary><span className="pipeline-stage-number">{task.visit_sequence || task.stage_index + 1}</span><span className="pipeline-attempt-identity"><strong>{title}</strong><small>{room ? `Think Tank · ${roomPhaseLabel(task)}` : `${pipelineAgentLabel(task.standing_owner, "Standing owner")} · step ${task.stage_index + 1} · attempt ${task.attempt_number}`}</small></span><span className={`pipeline-state pipeline-state-${outcome}`}>{humanize(outcome)}</span><span className="pipeline-disclosure-chevron" aria-hidden="true">⌄</span></summary>
      <div className="pipeline-attempt-body">
        {room && <p className="pipeline-room-source"><Link to={`/think-tank/${room.room_id}`}>Open Think Tank room</Link>{room.source_entry_seq > 0 && <span> · Output is the judge's synthesis (room entry {room.source_entry_seq}). Completion means a synthesis was produced, not that participants agreed.</span>}</p>}
        {task.result?.summary ? <p className="pipeline-result-summary">{task.result.summary}</p> : <p className="pipeline-unreported">{room ? (task.attention_reason || "The room has not published a judge synthesis yet.") : current ? "The standing owner has not accepted a stage outcome yet." : "No stage outcome was recorded."}</p>}
        {decisionOnly && <p className="pipeline-unreported">{decisionOnly}</p>}
        {task.decision && !task.decision.implicit && <section><h4>Owner decision</h4><p>{decisionLabel(task.decision, titles)}{task.decision.reason ? ` — ${task.decision.reason}` : ""}</p>{evidence.length > 0 && <ul aria-label="Evidence visits">{evidence.map((item) => <li key={item.taskId}>{item.stepTitle} → <a href={`#visit-${item.taskId}`}>{item.label}</a></li>)}</ul>}</section>}
        {task.coordinator && <section><h4>Coordinator report to standing owner</h4><p>{task.coordinator.report_summary || "No coordinator report recorded."}</p></section>}
        {task.result?.details && <section><h4>Result details</h4><p className="pipeline-result-details">{task.result.details}</p></section>}
        {Object.entries(task.result?.outputs ?? {}).map(([name, value]) => {
          const link = manifestOutputPath(name, value);
          return <section key={name}><h4>Output · {name}</h4>{link && task.standing_owner.agent_id
            ? <button type="button" className="pipeline-manifest-link" onClick={(event) => { fileTrigger.current = event.currentTarget; setFile(link); }}>{value}</button>
            : <p className="pipeline-result-details">{value}</p>}</section>;
        })}
        <Dialog.Root open={Boolean(file)} onOpenChange={(open) => { if (!open) setFile(null); }}>
          <Dialog.Portal>
            <Dialog.Overlay className="dialog-overlay" data-ui="dialog" data-slot="overlay" />
            <Dialog.Content className="dialog-content file-focus" data-ui="dialog" data-slot="content" data-variant="default" aria-describedby={undefined} onCloseAutoFocus={(event) => { event.preventDefault(); fileTrigger.current?.focus(); }}>
              <Dialog.Title className="ad-visually-hidden">Output manifest</Dialog.Title>
              {file && <FileViewer agentId={task.standing_owner.agent_id} link={file} onClose={() => setFile(null)} onOpenFile={setFile} />}
            </Dialog.Content>
          </Dialog.Portal>
        </Dialog.Root>
        {(task.work.length > 0 || (!room && task.standing_owner.agent_id)) && <TaskWork task={task} />}
        {task.cleanup?.state && <p className="pipeline-unreported">Cleanup: {humanize(task.cleanup.state)}{task.cleanup.reason ? ` · ${humanize(task.cleanup.reason)}` : ""}</p>}
      </div>
    </details>
  </li>;
}

/** TaskWork shows the attempt's own stage agent, then one card per agent the
 *  stage agent assigned directly during that attempt. The stage agent comes from
 *  this attempt's record, so a replaced owner stays reachable from its own entry
 *  (FS-14.R39, A17). */
function TaskWork({ task }: { task: PipelineRunDetail["stage_tasks"][number] }) {
  const owner = task.standing_owner;
  const ownerCard = !task.room && owner.agent_id
    ? { task_id: task.task_id, display_name: pipelineAgentLabel(owner, "Stage agent"), state: owner.state || task.state, summary: task.result?.summary ?? "", agent_id: owner.agent_id, route: owner.route }
    : null;
  return <section className="pipeline-attempt-agents" data-slot="agents"><div className="pipeline-agent-heading"><h4>Stage work</h4></div><div className="pipeline-agent-grid">
    {ownerCard && <TaskWorkCard item={ownerCard} role="Stage agent" tone={task.state} />}
    {task.work.map((item) => <TaskWorkCard key={item.task_id} item={item} />)}
  </div></section>;
}

/** TaskWorkCard opens the task agent's live chat while it runs and its archived
 *  transcript once it stops; an agent with no known identity stays a non-linking
 *  card (FS-14.R39, A17, A23). The live store overrides the detail's route so a
 *  stop seen over the event stream re-routes the card in place. */
function TaskWorkCard({ item, role, tone }: { item: PipelineRunDetail["stage_tasks"][number]["work"][number]; role?: string; tone?: string }) {
  const live = useAgentStore((state) => (item.agent_id ? state.agents[item.agent_id] : undefined));
  const route = live ? (live.running ? "live" : "archive") : item.route;
  const href = !item.agent_id || route === "unavailable" ? null : route === "live" ? `/agent/${encodeURIComponent(item.agent_id)}` : `/archive/${encodeURIComponent(item.agent_id)}`;
  // A delegated card is named by its task; it also names the agent the task
  // was assigned to, following a live rename (FS-14.R39).
  const assignee = role ? "" : pipelineAgentLabel({ agent_id: item.agent_id, name: live?.name || item.agent_name, route }, "Unassigned");
  const content = <><span className="pipeline-agent-dot" aria-hidden="true" /><span><strong>{item.display_name}</strong><small>{role ? `${role} · ` : `assigned to ${assignee} · `}{humanize(item.state)}{item.outcome ? ` · ${humanize(item.outcome)}` : ""}</small><em>{item.summary || "No result summary"}</em></span><span aria-hidden="true">{href ? "↗" : "—"}</span></>;
  return href
    ? <Link className="pipeline-agent-card" data-task-state={tone ?? item.state} to={href}>{content}</Link>
    : <div className="pipeline-agent-card pipeline-agent-unavailable" data-task-state={tone ?? item.state}>{content}</div>;
}

function RunsSkeleton() { return <div className="pipeline-ledger pipeline-skeleton" aria-label="Loading runs"><span /><span /><span /><span /></div>; }
function RunDetailSkeleton() { return <div className="pipeline-run-page pipeline-skeleton" aria-label="Loading run"><span /><span /><span /><span /></div>; }
function humanize(value: string) { return value.replace(/_/g, " "); }
export function formatRelative(value: string) { const date = new Date(value); if (Number.isNaN(date.getTime())) return value; const delta = Date.now() - date.getTime(); if (delta < 60_000) return "just now"; if (delta < 3_600_000) return `${Math.floor(delta / 60_000)}m ago`; if (delta < 86_400_000) return `${Math.floor(delta / 3_600_000)}h ago`; return new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric" }).format(date); }

// Compatibility wrapper for older focused tests and embedders.
export function RunBrowser({ selectedID }: { selectedID: string | null; onSelect?: (id: string | null) => void }) {
  return selectedID ? <RunDetail runID={selectedID} onDeleted={() => undefined} /> : <RunsLedger />;
}
