import { useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { AgentState } from "../../api/types";
import { ConfirmDialog } from "../../components/ui";
import { changeSideChat, readSideChat, type SideChatContext, type SideChatStatus } from "./api";

type Decision = "resume" | "revision" | "promote";

export function SideChatControls({ agent, parentName, parentPath, offline, reveal, onPromoted }: {
  agent: AgentState;
  parentName?: string;
  parentPath: (id: string) => string;
  offline?: boolean;
  reveal: (seq: number) => void;
  onPromoted?: () => void;
}) {
  const client = useQueryClient();
  const key = ["side-chat-link", agent.agent_id];
  const read = useQuery({
    queryKey: key,
    queryFn: ({ signal }) => readSideChat(agent.agent_id, signal),
    enabled: Boolean(agent.side_chat) && !offline,
    retry: false,
    refetchInterval: (query) => !offline && (agent.side_chat?.active || query.state.data?.status?.phase === "running") ? 4_000 : false,
  });
  const link: SideChatContext | undefined = read.data && read.data.link_version >= (agent.side_chat?.link_version ?? 0) ? read.data : agent.side_chat;
  const [decision, setDecision] = useState<Decision>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [outcome, setOutcome] = useState<SideChatStatus>();
  const saved = useRef<{ key: string; id: string }>();
  if (!link) return null;
  const parent = parentName || link.parent_agent_id;
  const disabled = busy || offline || read.isError;
  const act = async <T,>(action: string, fields = {}) => {
    const identity = JSON.stringify([link.link_version, action, fields]);
    if (saved.current?.key !== identity) saved.current = { key: identity, id: crypto.randomUUID() };
    const result = await changeSideChat<T>(link, action, saved.current.id, fields);
    saved.current = undefined;
    return result;
  };
  const run = async (action: string, options?: { enabled?: boolean; check?: boolean }) => {
    if (disabled) return;
    setBusy(true);
    setError("");
    setDecision(undefined);
    try {
      if (action !== "status" && action !== "cancel-status") {
        const next = await act<typeof link>(action, options?.enabled === undefined ? {} : { enabled: options.enabled });
        client.setQueryData(key, next);
        setOutcome(undefined);
        if (action === "promote") onPromoted?.();
        void client.invalidateQueries({ queryKey: ["side-chats", link.parent_agent_id] });
        if (options?.check) {
          setOutcome(await changeSideChat<SideChatStatus>(next, "status", crypto.randomUUID()));
        }
      } else {
        const result = await act<SideChatStatus>(action, action === "cancel-status" ? { request_id: status?.request_id } : {});
        setOutcome(result);
        if (result.answer_seq) reveal(result.answer_seq);
      }
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : "The Side Chat action failed.");
    } finally {
      setBusy(false);
      void read.refetch();
    }
  };
  const pending = link.pending_status_request_id;
  const status: SideChatStatus | undefined = pending
    ? { phase: "pending", request_id: pending }
    : outcome?.answer_seq && outcome.request_id === link.status?.request_id
      ? outcome : link.status ?? outcome;
  const suspended = link.follow_state === "revision_changed";
  const unavailable = link.follow_state === "unavailable";
  const continuityChanged = link.continuity_changed || link.follow_state === "continuity_changed";
  const checked = link.follow_enabled && !suspended;
  const evidence = link.context;
  return <section className="side-chat-controls" aria-label="Parent context">
    <a href={parentPath(link.parent_agent_id)}>{link.active ? "Side Chat for" : "Started as a Side Chat for"} {parent}</a>
    {link.active && !agent.archived && <>
      <div className="side-chat-actions side-chat-follow">
        <label className="side-chat-switch">
          <svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true" fill="none" stroke="currentColor"><path d="M1 8h3l2-4 3 8 2-4h4" /></svg>
          Follow Parent
          <input type="checkbox" role="switch" checked={checked} disabled={disabled || suspended} onChange={(event) => void run("follow", { enabled: event.target.checked })} />
          <span aria-hidden="true" />
        </label>
        <button type="button" className="ad-button-secondary" disabled={disabled || suspended || unavailable || Boolean(pending)} onClick={() => checked ? void run("status") : setDecision("resume")}>Status</button>
      </div>
      <p>{evidence?.observed_at ? `Parent evidence checked ${new Date(evidence.observed_at).toLocaleString()}` : link.covered_seq ? `Parent evidence through event ${link.covered_seq}` : "No verified parent evidence delivered yet."}{link.newer_activity && " · Newer activity available"}</p>
      {continuityChanged && <p role="status">{link.continuity_reason || link.reason}</p>}
      {link.context_pending && <p role="status">Parent context is pending. Coverage updates when the turn completes successfully.</p>}
      {evidence?.gap_from && <p>Parent evidence has a gap from event {evidence.gap_from} through {evidence.gap_through}.</p>}
      {unavailable && <p role="status">Current parent evidence is unavailable. <button type="button" className="ad-button-secondary" onClick={() => void read.refetch()}>Check again</button></p>}
      {suspended && <div>
        <p>Parent context needs review. Previously received history stays in this conversation.</p>
        <div className="side-chat-actions">
          <button type="button" className="ad-button-secondary" disabled={disabled} onClick={() => setDecision("revision")}>Accept current context</button>
          <button type="button" className="ad-button-secondary" disabled={disabled} onClick={() => void run("follow", { enabled: false })}>Keep following off</button>
        </div>
      </div>}
    </>}
    {status && ((link.active && !agent.archived) || ["cancelled", "running", "completed"].includes(status.phase)) &&
      <div className="side-chat-actions" role="status">
        <span>{status.reason || (pending ? "Status check pending" : status.phase === "reused" ? "Previous Status reused" : `Status check ${status.phase}`)}{status.evidence_at && ` · Evidence ${new Date(status.evidence_at).toLocaleString()}`}</span>
        {status.answer_seq && <button type="button" className="ad-button-secondary" onClick={() => reveal(status.answer_seq!)}>Show answer{status.answered_at && ` from ${new Date(status.answered_at).toLocaleString()}`}</button>}
        {pending && status.request_id && <button type="button" className="ad-button-secondary" disabled={disabled} onClick={() => void run("cancel-status")}>Cancel Status</button>}
      </div>}
    {link.active && <button type="button" className="ad-button-secondary" disabled={disabled} onClick={() => setDecision("promote")}>Promote to agent</button>}
    {read.isError && <p role="alert">Parent context could not be refreshed. <button type="button" className="ad-button-secondary" onClick={() => void read.refetch()}>Retry</button></p>}
    {error && <p role="alert" className="form-error">{error}</p>}
    <ConfirmDialog open={Boolean(decision)} title={decision === "promote" ? "Promote to agent" : decision === "revision" ? "Accept current parent context" : "Resume following and check Status"}
      confirmLabel={decision === "promote" ? "Promote" : decision === "revision" ? "Accept current context" : "Resume and check"}
      onCancel={() => setDecision(undefined)}
      onConfirm={() => void (decision === "promote" ? run("promote") : decision === "revision" ? run("accept-revision") : run("follow", { enabled: true, check: true }))}>
      <p>{decision === "promote" ? `${agent.name} will become an independent agent in ${parent}'s current group. The conversation, draft and running work stay with it. Automatic parent updates end permanently.` : decision === "revision" ? "Following resumes from the available current parent history. Earlier inherited context stays in this conversation." : "Following will resume. Status checks the parent without using your composer draft."}</p>
    </ConfirmDialog>
  </section>;
}
