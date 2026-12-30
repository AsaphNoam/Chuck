import { useEffect, useId, useRef, useState, type KeyboardEvent, type MouseEvent } from "react";
import { AutoGrowTextarea } from "../ui";
import { useProjectFirst } from "../ui/IncludeOtherProjects";
import type { AnnotationDraft } from "../../api/types";
import { annotationAnchor } from "../../lib/annotations";
import { AnnotationSourceCaption } from "./AnnotationSourceCaption";
import { useAgentStore } from "../../store/agentStore";
import { useAnnotationStore } from "../../store/annotationStore";
import { OUTCOME_TOAST_MS, useUiStore } from "../../store/uiStore";
import { NewAgentModal } from "../../features/launch/NewAgentModal";
import { useProjects, useRoles } from "../../api/config";
import { projectTitle } from "../../lib/labels";
import { personaIdentityLabel } from "../../lib/personas";
import { useAnnotationDelivery, type AnnotationDelivery } from "./annotationDelivery";
import { handleAnnotationShortcut } from "./annotationShortcut";
import { AnnotationSideChat } from "../../features/sideChat/AnnotationSideChat";
import { eligibleSideChatParent } from "../../features/sideChat/placement";

export type { AnnotationDelivery } from "./annotationDelivery";

export function AnnotationTray({ sourceId, sourceActive }: { sourceId: string; sourceActive: boolean }) {
  return <AnnotationTrayView delivery={useDesktopAnnotationDelivery(sourceId, sourceActive)} />;
}

// The desktop's projection for the shared delivery state machine.
export function useDesktopAnnotationDelivery(sourceId: string, sourceActive: boolean) {
  const agents = useAgentStore((state) => state.agents);
  const recipients = Object.values(agents).filter((agent) => agent.agent_id !== sourceId && agent.running && agent.interface === "chat");
  const sideChats = Object.values(agents).filter((agent) => agent.side_chat?.active && agent.side_chat.parent_agent_id === sourceId && !agent.archived);
  return useAnnotationDelivery({ sourceId, sourceActive, source: agents[sourceId], recipients, sideChats, onNotice: (text) => useUiStore.getState().pushNotice(text, undefined, undefined, OUTCOME_TOAST_MS) });
}

/** Opens the pointer menu for a pending draft's source without consuming it. */
export type DraftMenuHandler = (point: { x: number; y: number }, draft: AnnotationDraft, returnFocus?: HTMLElement) => void;

export function AnnotationTrayView({ delivery, onDraftMenu }: { delivery: AnnotationDelivery; onDraftMenu?: DraftMenuHandler }) {
  const id = useId();
  const [editingOverall, setEditingOverall] = useState(false);
  const { sourceId, sourceActive, source, recipients, target, setTarget, recipientId, setRecipientId, recordSource, setRecordSource, sending, error, showLaunch, setShowLaunch, launchedAgentId, send, canSteer, steer, onLaunched } = delivery;
  const { data: roles } = useRoles();
  const { data: projects } = useProjects();
  const agents = useAgentStore((state) => state.agents);
  const drafts =useAnnotationStore((state) => state.bySource[sourceId] ?? []);
  const overall = useAnnotationStore((state) => state.overallBySource[sourceId] ?? "");
  const updateInstruction = useAnnotationStore((state) => state.updateInstruction);
  const remove = useAnnotationStore((state) => state.remove);
  const discard = useAnnotationStore((state) => state.discard);
  const setOverall = useAnnotationStore((state) => state.setOverall);
  const collapsed = useAnnotationStore((state) => state.collapsedBySource[sourceId] ?? false);
  const setCollapsed = useAnnotationStore((state) => state.setCollapsed);
  const choices = useProjectFirst({ items: recipients, project: source?.project, selected: target === "agent" ? recipientId : "", clearSelected: () => setRecipientId(""), resetKey: JSON.stringify([sourceId, drafts.length > 0]) });

  if (drafts.length === 0) return null;

  return (
    // Docked column or floating overlay is decided by the space around the
    // conversation, so this renders one tray in one shape either way. The collapse
    // control and the collapsed strip are likewise CSS states of that same markup:
    // the overlay hides the control, so narrowing the window can never strand a
    // person with a collapsed tray and no way to open it (FS-13.R20–R21).
    <aside className="annotation-tray annotation-redesign" data-ui="annotation-tray" data-state={collapsed ? "collapsed" : "expanded"} aria-label="Pending annotations">
      <header className="annotation-tray-header">
        <div className="annotation-heading"><span className="annotation-mark"><AnnotationGlyph name="note" /></span><div className="annotation-heading-copy"><strong className="annotation-tray-title">Annotations</strong><p>Review and send feedback</p></div></div>
        <div className="annotation-tray-actions-head">
          <button type="button" className="annotation-tray-discard annotation-icon ad-button-danger" aria-label="Discard all" title="Discard all" onClick={() => discard(sourceId)} disabled={sending}>
            <AnnotationGlyph name="trash" />
          </button>
          <button
            type="button"
            className="annotation-tray-collapse ad-button-icon"
            aria-expanded={!collapsed}
            aria-controls={`${id}-body`}
            aria-label={collapsed ? "Expand pending annotations" : "Collapse pending annotations"}
            onClick={() => setCollapsed(sourceId, !collapsed)}
          >
            <AnnotationGlyph name="panel" />
          </button>
          {/* Its own text beside the control, so the fixed-width icon button keeps
              its glyph and the strip still names the waiting drafts (FS-13.R21). */}
          {collapsed && <span className="annotation-collapsed-count">{drafts.length}/20</span>}
        </div>
      </header>
      <div id={`${id}-body`} className="annotation-tray-body" onKeyDown={(event) => handleAnnotationShortcut(event, sending, () => void send())}>
        <div className="annotation-draft-meta"><span className="annotation-count">{drafts.length} {drafts.length === 1 ? "draft" : "drafts"}</span><span>{drafts.length === 20 ? "Draft limit reached" : "Up to 20 per batch"}</span></div>
        <ol className="annotation-drafts">
          {drafts.map((draft, index) => <AnnotationDraftRow key={`${draft.seq}-${index}`} draft={draft} index={index} sourceId={sourceId} onRemove={remove} onUpdate={updateInstruction} onMenu={onDraftMenu} disabled={sending} />)}
        </ol>
        {editingOverall || overall ? <label className="annotation-overall">
          Overall instruction (optional)
          <AutoGrowTextarea autoFocus={editingOverall} placeholder="What should apply to all annotations?" value={overall} maxLength={2000} onChange={(event) => setOverall(sourceId, event.target.value)} disabled={sending} />
        </label> : <button type="button" className="annotation-add-overall ad-button-ghost" disabled={sending} onClick={() => setEditingOverall(true)}><AnnotationGlyph name="plus" /> Add an overall instruction</button>}
      </div>
      <footer className="annotation-tray-footer">
        <div className="annotation-tray-destinations">
        <fieldset className="annotation-recipient"><legend>Send to</legend><div className="annotation-targets">
          <label><input type="radio" name={`${id}-target`} checked={target === "self"} disabled={!sourceActive || sending} onChange={() => setTarget("self")} /><span>Current agent</span></label>
          <label><input type="radio" name={`${id}-target`} checked={target === "agent"} disabled={sending} onChange={() => setTarget("agent")} /><span>Another agent</span></label>
          <label><input type="radio" name={`${id}-target`} checked={target === "new"} disabled={!source || sending} onChange={() => setTarget("new")} /><span>New agent</span></label>
          {source && eligibleSideChatParent(source) && <label><input type="radio" name={`${id}-target`} checked={target === "side-chat"} disabled={sending} onChange={() => setTarget("side-chat")} /><span>Side Chat</span></label>}
        </div></fieldset>
          {target === "side-chat" && <AnnotationSideChat delivery={delivery} />}
          {target === "agent" && <div className="annotation-agent-heading"><span>Choose an agent</span><label className="annotation-switch"><span>Include other projects</span><input type="checkbox" checked={choices.includeOthers} onChange={(event) => choices.setIncludeOthers(event.target.checked)} disabled={sending} /><span className="annotation-switch-track" aria-hidden="true" /></label></div>}
          {target === "agent" && (
            <select value={recipientId} onChange={(event) => setRecipientId(event.target.value)} disabled={sending} aria-label="Annotation recipient">
              <option value="">Choose an agent</option>
              {choices.visible.map((agent) => <option key={agent.agent_id} value={agent.agent_id}>{agent.name} ({[personaIdentityLabel(agent.role, roles?.[agent.role]), projectTitle(projects, agent.project)].filter(Boolean).join(" · ")})</option>)}
            </select>
          )}
        {target !== "self" && <label className="annotation-switch annotation-transcript"><span>Include in current agent's transcript</span><input type="checkbox" checked={recordSource} disabled={sending} onChange={(event) => setRecordSource(event.target.checked)} /><span className="annotation-switch-track" aria-hidden="true" /></label>}
        </div>
        <div className="annotation-tray-actions">
        {error && <p className="annotation-error">{error}</p>}
        <button type="button" className="annotation-send ad-button-primary" onClick={() => void send()} disabled={sending}>{sending ? "Sending…" : target === "new" ? launchedAgentId ? agents[launchedAgentId]?.name?.trim() ? `Retry delivery to ${agents[launchedAgentId].name.trim()}` : "Retry delivery" : "Continue to launch" : "Send annotations"}</button>
        {canSteer && <button type="button" className="annotation-steer ad-button-secondary" onClick={() => void steer()} disabled={sending}>Steer</button>}
        </div>
      </footer>
      <NewAgentModal open={showLaunch} onClose={() => setShowLaunch(false)} initialRole={source?.role} initialProject={source?.project} onLaunched={onLaunched} />
    </aside>
  );
}

function AnnotationDraftRow({ draft, index, sourceId, onRemove, onUpdate, onMenu, disabled }: {
  draft: AnnotationDraft;
  index: number;
  sourceId: string;
  onRemove: (sourceId: string, index: number) => void;
  onUpdate: (sourceId: string, index: number, instruction: string) => void;
  onMenu?: DraftMenuHandler;
  disabled: boolean;
}) {
  const instructionRef = useRef<HTMLTextAreaElement>(null);
  // A docked stage may still apply its previous collapsed CSS state during the
  // commit that mounts this row. Retry after the stage reports the expansion;
  // this runs only for a new row, never while editing an existing one.
  useEffect(() => {
    const focusAtMount = document.activeElement;
    const frame = requestAnimationFrame(() => {
      if (document.activeElement === focusAtMount || document.activeElement === document.body) {
        instructionRef.current?.focus({ preventScroll: true });
        instructionRef.current?.scrollIntoView?.({ block: "nearest" });
      }
    });
    return () => cancelAnimationFrame(frame);
  }, []);
  const anchor = annotationAnchor(draft);
  // The excerpt opens the same pointer menu as its source. The keyboard
  // reaches it through focus with the context-menu key or Shift+F10, which
  // macOS browsers do not turn into a contextmenu event (FS-23.R2).
  const openMenu = onMenu ? (mouse: MouseEvent<HTMLElement>) => {
    mouse.preventDefault();
    onMenu({ x: mouse.clientX, y: mouse.clientY }, draft);
  } : undefined;
  const menuKey = onMenu ? (event: KeyboardEvent<HTMLElement>) => {
    if (event.key !== "ContextMenu" && !(event.shiftKey && event.key === "F10")) return;
    event.preventDefault();
    const box = event.currentTarget.getBoundingClientRect();
    onMenu({ x: box.left + 24, y: box.bottom }, draft, event.currentTarget);
  } : undefined;
  const captionKind = draft.anchor_kind === "file" ? "file" : draft.path ? undefined : "event";
  return (
    <li className="annotation-draft">
      {/* The anchor is what the reader scans for, so it is the row's heading
          rather than bold text sharing a line with a control (FS-13.R22). */}
      <div className="annotation-draft-head"><div><p className="annotation-source-kind">{draft.anchor_kind === "file" ? "File excerpt" : "Transcript excerpt"}</p><h3 className="annotation-draft-anchor"><AnnotationSourceCaption label={anchor} kind={captionKind} /></h3></div><button type="button" className="annotation-icon ad-button-icon" aria-label="Remove" title="Remove annotation" onClick={() => onRemove(sourceId, index)} disabled={disabled}><AnnotationGlyph name="close" /></button></div>
      <blockquote className={draft.path && draft.start_line ? "annotation-source-excerpt" : undefined} tabIndex={openMenu ? 0 : undefined} onContextMenu={openMenu} onKeyDown={menuKey}
        aria-description={openMenu ? "Open the context menu or press Shift+F10 for Follow-ups." : undefined}>{draft.excerpt}</blockquote>
      <label>Instruction<AutoGrowTextarea autoFocus ref={instructionRef} placeholder="What should the agent do with this?" value={draft.instruction} maxLength={2000} onChange={(event) => onUpdate(sourceId, index, event.target.value)} disabled={disabled} /></label>
    </li>
  );
}

const annotationGlyphs = {
  note: "M9 17l-5 4V5a1 1 0 0 1 1-1h14a1 1 0 0 1 1 1v11a1 1 0 0 1-1 1ZM9 9h6m-6 4h4",
  panel: "M4 5h16v14H4zM14 5v14m-6-9 2 2-2 2",
  trash: "M3 6h18M9 6V4h6v2M5 6l1 14h12l1-14M10 10v6m4-6v6",
  close: "m7 7 10 10M17 7 7 17",
  plus: "M12 5v14M5 12h14",
};

function AnnotationGlyph({ name }: { name: keyof typeof annotationGlyphs }) {
  return <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.65} strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d={annotationGlyphs[name]} /></svg>;
}
