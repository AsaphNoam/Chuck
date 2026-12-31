import { useEffect, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { AgentState } from "../../api/types";
import { ConfirmDialog } from "../../components/ui";
import { PulseIcon } from "../../components/ui/icons";
import { changeSideChat, readSideChat, type SideChatLink } from "./api";

const clock = (at: string) => {
  const date = new Date(at);
  return new Intl.DateTimeFormat(undefined, {
    ...(date.toDateString() === new Date().toDateString() ? {} : { month: "short", day: "numeric" }),
    hour: "numeric", minute: "2-digit",
  }).format(date);
};

// What the child has received from its parent, in a few words (FS-25.R11).
function coverage(link: SideChatLink, following: boolean, refreshFailed: boolean, checking: boolean) {
  if (refreshFailed) return "Status unavailable";
  if (checking) return "Checking…";
  if (link.follow_state === "unavailable") return "History unavailable";
  const at = link.context?.observed_at ? clock(link.context.observed_at) : "";
  if (!following) return at ? `Paused at ${at}` : link.covered_seq ? `Paused at event ${link.covered_seq}` : "Paused";
  if (link.context_pending) return "Updating…";
  if (link.newer_activity) return at ? `New activity since ${at}` : "New activity";
  return at ? `Up to date, ${at}` : link.covered_seq ? "Up to date" : "Updates come with your next message";
}

export function SideChatControls({ agent, parentName, parentPath, offline, promotion, onPromoted }: {
  agent: AgentState;
  parentName?: string;
  parentPath: (id: string) => string;
  offline?: boolean;
  /** The side chat panel names the parent and offers Promote in its own menu. */
  promotion?: { linkVersion?: number; onClose: () => void };
  onPromoted?: () => void;
}) {
  const client = useQueryClient();
  const key = ["side-chat-link", agent.agent_id];
  const read = useQuery({
    queryKey: key,
    queryFn: ({ signal }) => readSideChat(agent.agent_id, signal),
    enabled: Boolean(agent.side_chat) && !offline,
    retry: false,
    refetchInterval: !offline && agent.side_chat?.active ? 4_000 : false,
  });
  const link = read.data && read.data.link_version >= (agent.side_chat?.link_version ?? 0) ? read.data : agent.side_chat;
  const [decision, setDecision] = useState<{ action: "revision" | "promote"; version: number; agentId: string; archived: boolean }>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const saved = useRef<{ key: string; id: string }>();
  const live = link?.active && !agent.archived;
  const version = link?.link_version;
  const requestedPromotion = promotion?.linkVersion;
  const closePromotion = promotion?.onClose;
  const promotionValid = live && requestedPromotion === version && requestedPromotion !== undefined && !offline && !read.isError;
  const decisionValid = link?.active && decision && decision.version === version && decision.agentId === agent.agent_id
    && decision.archived === Boolean(agent.archived) && !offline && !read.isError;
  useEffect(() => {
    if (requestedPromotion !== undefined && !promotionValid) closePromotion?.();
    if (decision && !decisionValid) setDecision(undefined);
  }, [requestedPromotion, promotionValid, closePromotion, decision, decisionValid]);
  if (!link) return null;
  const parent = parentName || link.parent_agent_id;
  const disabled = busy || offline || read.isError;
  const ask = (action: "revision" | "promote") => setDecision({ action, version: link.link_version, agentId: agent.agent_id, archived: Boolean(agent.archived) });
  const shown = promotionValid ? "promote" : decisionValid ? decision?.action : undefined;
  const close = () => {
    setDecision(undefined);
    promotion?.onClose();
  };
  const run = async (action: "follow" | "accept-revision" | "promote", fields = {}) => {
    if (disabled) return;
    setBusy(true);
    setError("");
    close();
    try {
      // A retry of the same change reuses its command id, so it applies once.
      const identity = JSON.stringify([agent.agent_id, link.link_version, action, fields]);
      if (saved.current?.key !== identity) saved.current = { key: identity, id: crypto.randomUUID() };
      const next = await changeSideChat(link, action, saved.current.id, fields);
      saved.current = undefined;
      client.setQueryData(key, next);
      void client.invalidateQueries({ queryKey: ["side-chats", link.parent_agent_id] });
      if (action === "promote") onPromoted?.();
    } catch (failure) {
      setError(failure instanceof Error ? failure.message : "The side chat could not be changed.");
    } finally {
      setBusy(false);
      void read.refetch();
    }
  };
  const suspended = link.follow_state === "revision_changed";
  const following = link.follow_enabled && !suspended;
  const evidence = link.context;
  const text = coverage(link, following, read.isError, read.isPending && !offline);
  const lastReliable = link.covered_seq ? ` Last reliable point: event ${link.covered_seq}.` : "";
  const unavailableReason = link.reason || `${parent}'s recent activity can't be read right now.`;
  return <section className="side-chat-controls" aria-label="Parent context">
    {(live || !promotion) && <div className="side-chat-follow">
      {!promotion && <a href={parentPath(link.parent_agent_id)}>{link.active ? "Side chat for" : "Started as a side chat for"} {parent}</a>}
      {live && <>
        <label className="side-chat-switch" title={`Include what ${parent} did since your last message`}>
          <PulseIcon />
          Follow Parent
          <input type="checkbox" role="switch" checked={following} disabled={disabled || suspended} onChange={(event) => void run("follow", { enabled: event.target.checked })} />
          <span aria-hidden="true" />
        </label>
        <span className="side-chat-coverage" title={text}>{text}</span>
      </>}
      {!promotion && link.active && <button type="button" className="ad-button-secondary" disabled={disabled} onClick={() => ask("promote")}>Promote to agent</button>}
    </div>}
    {live && <>
      {(link.continuity_changed || link.follow_state === "continuity_changed") && <p role="status">{link.continuity_reason || link.reason}</p>}
      {evidence?.gap_from ? <p>Some of {parent}'s activity is missing here (events {evidence.gap_from} to {evidence.gap_through}).</p> : null}
      {link.follow_state === "unavailable" && !read.isError && <p role="status">{unavailableReason}{unavailableReason.includes(`event ${link.covered_seq}`) ? "" : lastReliable} <button type="button" className="ad-button-secondary" onClick={() => void read.refetch()}>Check again</button></p>}
      {suspended && <div role="status">
        <p>{parent}'s conversation was rewound, so following is paused. What this side chat already received stays.</p>
        <div className="side-chat-actions">
          <button type="button" className="ad-button-secondary" disabled={disabled} onClick={() => ask("revision")}>Follow the current version</button>
          <button type="button" className="ad-button-secondary" disabled={disabled} onClick={() => void run("follow", { enabled: false })}>Stop following</button>
        </div>
      </div>}
    </>}
    {read.isError && <p role="alert">Following could not be checked.{lastReliable} <button type="button" className="ad-button-secondary" onClick={() => void read.refetch()}>Retry</button></p>}
    {error && <p role="alert" className="form-error">{error}</p>}
    <ConfirmDialog open={Boolean(shown)} title={shown === "promote" ? `Promote ${agent.name}?` : "Follow the current version?"}
      confirmLabel={shown === "promote" ? "Promote to agent" : "Follow"} onCancel={close}
      onConfirm={() => { if (shown) void run(shown === "promote" ? "promote" : "accept-revision"); }}>
      <p>{shown === "promote" ? `${agent.name} becomes a separate agent in ${parent}'s current group. Its conversation, draft and running work stay with it. It stops following ${parent} for good.` : `Following continues from ${parent}'s conversation as it is now. Earlier context stays in this side chat.`}</p>
    </ConfirmDialog>
  </section>;
}
