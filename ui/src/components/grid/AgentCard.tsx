import { CSS } from "@dnd-kit/utilities";
import { useSortable } from "@dnd-kit/sortable";
import { Link, useNavigate } from "react-router-dom";
import type { CSSProperties, MouseEvent, ReactNode } from "react";
import type { AgentState } from "../../api/types";
import { ContextBar } from "./ContextBar";
import { StateBadge, restartHint, stoppedOnError } from "./StateBadge";
import { useUiStore } from "../../store/uiStore";
import { IconButton } from "../ui";
import { CollapseIcon, ExpandIcon, GripIcon } from "../ui/icons";
import { QuotaBanner } from "../agent/QuotaBanner";
import { agentStatus } from "../../lib/agentStatus";
import { sideChatDesktopPath } from "../../features/sideChat/SideChatPicker";
import { eligibleSideChatParent } from "../../features/sideChat/placement";

// The Figma session-card composition (FS-12.R65, TS-08.R116): one head region carrying
// state, identity, runtime, context, preview and footer, with the chat pane below it
// once expanded. The head is the expanded card's activation target (FS-02.R52).
export function AgentCard({ agent, lastLine, projectTitle, roleLabel = agent.role, showProject = true, expanded = false, onToggle, onUse, children, sideChats = [] }: { agent: AgentState; lastLine?: string; projectTitle?: string; roleLabel?: string; showProject?: boolean; expanded?: boolean; onToggle?: () => void; onUse?: () => void; children?: ReactNode; sideChats?: AgentState[] }) {
  const navigate = useNavigate();
  const openContextMenu = useUiStore((state) => state.openContextMenu);
  const { attributes, listeners, setNodeRef, transform, transition, isDragging } = useSortable({ id: agent.agent_id, disabled: expanded });
  const style: CSSProperties = { transform: CSS.Transform.toString(transform), transition };
  const preview = agent.detail || lastLine || "";
  const projectLabel = showProject ? projectTitle?.trim() : "";
  const expandable = agent.interface === "chat" && Boolean(onToggle);
  const menu = (event: MouseEvent) => {
    event.preventDefault();
    const opener = event.currentTarget.querySelector<HTMLElement>(".agent-card-name-link") ?? undefined;
    openContextMenu(agent.agent_id, event.clientX, event.clientY, opener);
  };
  const stop = (event: MouseEvent) => event.stopPropagation();
  const failed = stoppedOnError(agent);
  const status = agentStatus(agent);

  return (
    <article
      ref={setNodeRef}
      className={`agent-card ${agent.running ? "" : "stopped"} ${isDragging ? "dragging" : ""}`}
      data-ui="agent-card"
      data-state={agent.running || failed ? agent.state : "stopped"}
      data-variant={expanded ? "expanded" : isDragging ? "dragging" : "default"}
      style={style}
      onClick={expanded ? undefined : () => expandable ? onToggle?.() : navigate(`/agent/${agent.agent_id}`)}
      onContextMenu={expanded ? undefined : menu}
      onFocusCapture={expanded ? onUse : undefined}
      onPointerDownCapture={expanded ? onUse : undefined}
    >
      <div className="agent-card-head" data-slot="header" onClick={expanded ? onToggle : undefined} onContextMenu={expanded ? menu : undefined}>
        <div className="agent-card-topline">
          {agent.running ? <StateBadge state={agent.state} /> : <span className="stopped-label">{status.label}</span>}
          {!expanded && <button
            type="button"
            className="drag-handle"
            // A stopped card keeps its recency place; its grip only moves it between groups (FS-02.R45/R74).
            aria-label={agent.running ? `Reorder ${agent.name}` : `Move ${agent.name} to another group`}
            title={agent.running ? "Drag to reorder" : "Drag to another group"}
            onClick={stop}
            onPointerDown={(event) => event.stopPropagation()}
            {...attributes}
            {...listeners}
          >
            <GripIcon />
          </button>}
        </div>
        <QuotaBanner value={agent.quota} />
        <div className="agent-card-title-row">
          <Link className="agent-card-name-link" data-slot="identity" to={`/agent/${agent.agent_id}`} onClick={stop}>
            {agent.name}
          </Link>
          {expandable && <IconButton
            className="agent-card-toggle"
            data-slot="collapse-control"
            type="button"
            aria-expanded={expanded}
            aria-label={expanded ? "Collapse" : "Expand"}
            title={expanded ? "Collapse" : "Expand"}
            onClick={(event) => {
              event.stopPropagation();
              onToggle?.();
            }}
          >
            {expanded ? <CollapseIcon /> : <ExpandIcon />}
          </IconButton>}
        </div>
        {/* Backend, model and resolved effort, omitting only an empty effort (FS-02.R63). */}
        <div className="agent-card-runtime" data-slot="metadata">
          {agent.backend && <span>{agent.backend}</span>}
          {agent.model && <strong>{agent.model}</strong>}
          {agent.effort && <span className="agent-card-effort">{agent.effort}</span>}
        </div>
        <div className="agent-card-context" data-slot="context"><ContextBar value={agent.context_pct} used={agent.context_used} size={agent.context_size} /></div>
        {preview && <p className="agent-preview" data-slot="preview">{preview}</p>}
        {failed && <p className="agent-card-hint">{restartHint(agent.interface)}</p>}
        <div className="agent-card-footer">
          <span className="agent-subtitle">{projectLabel ? `${roleLabel} · ${projectLabel}` : roleLabel}</span>
          {agent.pipeline && (
            <Link className="pipeline-association" to={`/pipelines/runs/${encodeURIComponent(agent.pipeline.run_id)}`} onClick={stop}>
              {agent.pipeline.run_name} · {agent.pipeline.stage_id} · attempt {agent.pipeline.attempt_no}
            </Link>
          )}
          {agent.interface === "terminal" && <span className="terminal-pill">terminal{agent.driver ? ` · ${agent.driver}` : ""}</span>}
          <span className="message-indicators" data-slot="indicators" aria-label="Indicators">
            {/* Live background-command count; opening the chat reaches its list (FS-02.R83). */}
            {agent.running && agent.background_running ? <span className="running-badge">{agent.background_running} running</span> : null}
            {agent.unread_messages ? <span className="mail-badge">Mail {agent.unread_messages}</span> : null}
            {agent.last_sent_at ? <span className="sent-pulse">Sent</span> : null}
          </span>
        </div>
        {eligibleSideChatParent(agent) && <Link className="side-chat-card-link" to={sideChatDesktopPath(agent.agent_id)} onClick={stop}>Side Chat</Link>}
        {sideChats.length > 0 && <ul className="side-chat-child-list" aria-label="Linked Side Chats">
          {sideChats.map((child) => <li key={child.agent_id}>
            <Link to={`/agent/${encodeURIComponent(child.agent_id)}`} onClick={stop} onContextMenu={(event) => {
              event.preventDefault();
              event.stopPropagation();
              openContextMenu(child.agent_id, event.clientX, event.clientY, event.currentTarget);
            }}>{child.name}</Link>
            <span>{agentStatus(child).label}{child.unread_messages ? ` · Mail ${child.unread_messages}` : ""}</span>
          </li>)}
        </ul>}
      </div>
      {expanded && children}
    </article>
  );
}
