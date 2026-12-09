import { useEffect, useRef } from "react";
import { AutoGrowTextarea } from "../ui";
import { IncludeOtherProjects, useProjectFirst } from "../ui/IncludeOtherProjects";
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

export type { AnnotationDelivery } from "./annotationDelivery";

export function AnnotationTray({ sourceId, sourceActive }: { sourceId: string; sourceActive: boolean }) {
  return <AnnotationTrayView delivery={useDesktopAnnotationDelivery(sourceId, sourceActive)} />;
}

// The desktop's projection for the shared delivery state machine.
export function useDesktopAnnotationDelivery(sourceId: string, sourceActive: boolean) {
  const agents = useAgentStore((state) => state.agents);
  const recipients = Object.values(agents).filter((agent) => agent.agent_id !== sourceId && agent.running && agent.interface === "chat");
  return useAnnotationDelivery({ sourceId, sourceActive, source: agents[sourceId], recipients, onNotice: (text) => useUiStore.getState().pushNotice(text, undefined, undefined, OUTCOME_TOAST_MS) });
}

export function AnnotationTrayView({ delivery }: { delivery: AnnotationDelivery }) {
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
  const choices = useProjectFirst({ items: recipients, project: source?.project, selected: recipientId, clearSelected: () => setRecipientId(""), resetKey: JSON.stringify([sourceId, drafts.length > 0]) });

  if (drafts.length === 0) return null;

  return (
    // Docked column or floating overlay is decided by the space around the
    // conversation, so this renders one tray in one shape either way. The collapse
    // control and the collapsed strip are likewise CSS states of that same markup:
    // the overlay hides the control, so narrowing the window can never strand a
    // person with a collapsed tray and no way to open it (FS-13.R20–R21).
    <aside className="annotation-tray" data-ui="annotation-tray" data-state={collapsed ? "collapsed" : "expanded"} aria-label="Pending annotations">
      <header className="annotation-tray-header">
        <div><strong className="annotation-tray-title">Pending annotations</strong><span>{drafts.length}/20</span></div>
        <div>
          <button
            type="button"
            className="annotation-tray-collapse ad-button-icon"
            aria-expanded={!collapsed}
            aria-label={collapsed ? "Expand pending annotations" : "Collapse pending annotations"}
            onClick={() => setCollapsed(sourceId, !collapsed)}
          >
            {collapsed ? "‹" : "›"}
          </button>
          <button type="button" className="annotation-tray-discard ad-button-danger" onClick={() => discard(sourceId)} disabled={sending}>Discard all</button>
        </div>
      </header>
      <div className="annotation-tray-body" onKeyDown={(event) => handleAnnotationShortcut(event, sending, () => void send())}>
        <ol className="annotation-drafts">
          {drafts.map((draft, index) => <AnnotationDraftRow key={`${draft.seq}-${index}`} draft={draft} index={index} sourceId={sourceId} onRemove={remove} onUpdate={updateInstruction} disabled={sending} />)}
        </ol>
        <label className="annotation-overall">
          Overall instruction (optional)
          <AutoGrowTextarea value={overall} maxLength={2000} onChange={(event) => setOverall(sourceId, event.target.value)} disabled={sending} />
        </label>
      </div>
      <footer className="annotation-tray-footer">
        <div className="annotation-targets">
          <label><input type="radio" checked={target === "self"} disabled={!sourceActive || sending} onChange={() => setTarget("self")} /> Current agent</label>
          <label><input type="radio" checked={target === "agent"} disabled={sending} onChange={() => setTarget("agent")} /> Another agent</label>
          <label><input type="radio" checked={target === "new"} disabled={!source || sending} onChange={() => setTarget("new")} /> New agent</label>
          {target === "agent" && <IncludeOtherProjects checked={choices.includeOthers} onChange={choices.setIncludeOthers} disabled={sending} />}
          {target === "agent" && (
            <select value={recipientId} onChange={(event) => setRecipientId(event.target.value)} disabled={sending} aria-label="Annotation recipient">
              <option value="">Choose an agent</option>
              {choices.visible.map((agent) => <option key={agent.agent_id} value={agent.agent_id}>{agent.name} ({[personaIdentityLabel(agent.role, roles?.[agent.role]), projectTitle(projects, agent.project)].filter(Boolean).join(" · ")})</option>)}
            </select>
          )}
        </div>
        {target !== "self" && <label><input type="checkbox" checked={recordSource} disabled={sending} onChange={(event) => setRecordSource(event.target.checked)} /> Include in current agent's transcript</label>}
        {error && <p className="annotation-error">{error}</p>}
        <button type="button" className="annotation-send ad-button-primary" onClick={() => void send()} disabled={sending}>{sending ? "Sending…" : target === "new" ? launchedAgentId ? agents[launchedAgentId]?.name?.trim() ? `Retry delivery to ${agents[launchedAgentId].name.trim()}` : "Retry delivery" : "Continue to launch" : "Send annotations"}</button>
        {canSteer && <button type="button" className="annotation-steer ad-button-secondary" onClick={() => void steer()} disabled={sending}>Steer</button>}
      </footer>
      <NewAgentModal open={showLaunch} onClose={() => setShowLaunch(false)} initialRole={source?.role} initialProject={source?.project} onLaunched={onLaunched} />
    </aside>
  );
}

function AnnotationDraftRow({ draft, index, sourceId, onRemove, onUpdate, disabled }: {
  draft: AnnotationDraft;
  index: number;
  sourceId: string;
  onRemove: (sourceId: string, index: number) => void;
  onUpdate: (sourceId: string, index: number, instruction: string) => void;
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
        instructionRef.current?.focus();
      }
    });
    return () => cancelAnimationFrame(frame);
  }, []);
  const anchor = annotationAnchor(draft);
  const captionKind = draft.anchor_kind === "file" ? "file" : draft.path ? undefined : "event";
  return (
    <li className="annotation-draft">
      {/* The anchor is what the reader scans for, so it is the row's heading
          rather than bold text sharing a line with a control (FS-13.R22). */}
      <div className="annotation-draft-head"><h3 className="annotation-draft-anchor"><AnnotationSourceCaption label={anchor} kind={captionKind} /></h3><button type="button" className="ad-button-danger" onClick={() => onRemove(sourceId, index)} disabled={disabled}>Remove</button></div>
      <blockquote className={draft.path && draft.start_line ? "annotation-source-excerpt" : undefined}>{draft.excerpt}</blockquote>
      <label>Instruction<AutoGrowTextarea autoFocus ref={instructionRef} value={draft.instruction} maxLength={2000} onChange={(event) => onUpdate(sourceId, index, event.target.value)} disabled={disabled} /></label>
    </li>
  );
}
