import { AutoGrowTextarea } from "../../components/ui";
import { IncludeOtherProjects, useProjectFirst } from "../../components/ui/IncludeOtherProjects";
import { useState } from "react";
import { newCommandID, useThinkTankAnnotations, type RoomAnnotationWire } from "../../api/thinkTanks";
import type { AnnotationDraft } from "../../api/types";
import { useAgentStore } from "../../store/agentStore";
import { useAnnotationStore } from "../../store/annotationStore";
import { NewAgentModal } from "../launch/NewAgentModal";
import type { ThinkTankDetail } from "../../schemas/thinkTank";
import { roomAnnotationSource } from "./roomText";
import { useRoles } from "../../api/config";
import { personaIdentityLabel } from "../../lib/personas";
import { handleAnnotationShortcut } from "../../components/chat/annotationShortcut";

/** RoomAnnotationTray is the familiar tray with the room's three destinations:
 *  Room (shared input between turns), a selected agent, or New agent through the
 *  ordinary New Agent flow (FS-21.R30, FS-13.R27). Drafts stay in the bounded
 *  browser tray until a send succeeds. */
export function RoomAnnotationTray({ room }: { room: ThinkTankDetail }) {
  const { data: roles } = useRoles();
  const sourceId = roomAnnotationSource(room.room_id);
  const drafts = useAnnotationStore((state) => state.bySource[sourceId] ?? []);
  const overall = useAnnotationStore((state) => state.overallBySource[sourceId] ?? "");
  const updateInstruction = useAnnotationStore((state) => state.updateInstruction);
  const remove = useAnnotationStore((state) => state.remove);
  const discard = useAnnotationStore((state) => state.discard);
  const setOverall = useAnnotationStore((state) => state.setOverall);
  const collapsed = useAnnotationStore((state) => state.collapsedBySource[sourceId] ?? false);
  const setCollapsed = useAnnotationStore((state) => state.setCollapsed);
  const agents = useAgentStore((state) => state.agents);
  const ended = room.phase === "ended";
  const [target, setTarget] = useState<"room" | "agent" | "new">(ended ? "agent" : "room");
  const [recipientId, setRecipientId] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [showLaunch, setShowLaunch] = useState(false);
  const [commandID, setCommandID] = useState(newCommandID);
  const send = useThinkTankAnnotations(room.room_id);
  const recipients = Object.values(agents).filter((agent) => agent.running && agent.interface === "chat");
  const choices = useProjectFirst({ items: recipients, project: room.origin_project, selected: recipientId, clearSelected: () => setRecipientId(""), resetKey: JSON.stringify([room.room_id, drafts.length > 0]) });

  if (drafts.length === 0) return null;
  const effectiveTarget = ended && target === "room" ? "agent" : target;

  const deliver = (agentId?: string) => {
    setError(null);
    send.mutate({
      command_id: commandID,
      annotations: drafts.map(toWire),
      overall_instruction: overall || undefined,
      target: agentId ? { kind: "agent", agent_id: agentId } : { kind: "room" },
    }, {
      onSuccess: () => {
        discard(sourceId);
        setCommandID(newCommandID());
      },
      onError: (err) => setError(err instanceof Error ? err.message : "Sending annotations failed."),
    });
  };

  const submit = () => {
    const blank = drafts.find((draft) => !draft.instruction.trim());
    if (blank) {
      setError(`${roomAnchorLabel(blank)} needs an instruction.`);
      return;
    }
    if (effectiveTarget === "new") {
      setShowLaunch(true);
      return;
    }
    if (effectiveTarget === "agent") {
      if (!recipientId) {
        setError("Choose a running chat agent.");
        return;
      }
      deliver(recipientId);
      return;
    }
    deliver();
  };

  return (
    <aside className="annotation-tray" data-ui="annotation-tray" data-state={collapsed ? "collapsed" : "expanded"} aria-label="Pending room annotations">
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
          {!collapsed && <button type="button" className="annotation-tray-discard ad-button-danger" onClick={() => discard(sourceId)} disabled={send.isPending}>Discard all</button>}
        </div>
      </header>
      <div className="annotation-tray-body" hidden={collapsed} onKeyDown={(event) => handleAnnotationShortcut(event, send.isPending, submit)}>
        <ol className="annotation-drafts">
          {drafts.map((draft, index) => (
            <li className="annotation-draft" key={`${draft.room_anchor}-${draft.seq ?? draft.path}-${index}`}>
              <div className="annotation-draft-head">
                <h3 className="annotation-draft-anchor"><RoomAnchorCaption draft={draft} /></h3>
                <button type="button" className="ad-button-danger" onClick={() => remove(sourceId, index)} disabled={send.isPending}>Remove</button>
              </div>
              <blockquote className={draft.path && draft.start_line ? "annotation-source-excerpt" : undefined}>{draft.excerpt}</blockquote>
              <label>Instruction<AutoGrowTextarea autoFocus value={draft.instruction} maxLength={2000} onChange={(event) => updateInstruction(sourceId, index, event.target.value)} disabled={send.isPending} /></label>
            </li>
          ))}
        </ol>
        <label className="annotation-overall">
          Overall instruction (optional)
          <AutoGrowTextarea value={overall} maxLength={2000} onChange={(event) => setOverall(sourceId, event.target.value)} disabled={send.isPending} />
        </label>
      </div>
      {error && <p className="annotation-error" role="alert">{error}</p>}
      <footer className="annotation-tray-footer" hidden={collapsed}>
        <div className="annotation-targets">
          <label title={ended ? "The discussion has ended, so the room takes no new input." : "Shared with every participant between turns"}>
            <input type="radio" checked={effectiveTarget === "room"} disabled={ended || send.isPending} onChange={() => setTarget("room")} /> Room
          </label>
          <label><input type="radio" checked={effectiveTarget === "agent"} disabled={send.isPending} onChange={() => setTarget("agent")} /> An agent</label>
          <label><input type="radio" checked={effectiveTarget === "new"} disabled={send.isPending} onChange={() => setTarget("new")} /> New agent</label>
          {effectiveTarget === "agent" && <IncludeOtherProjects checked={choices.includeOthers} onChange={choices.setIncludeOthers} disabled={send.isPending} />}
          {effectiveTarget === "agent" && (
            <select value={recipientId} onChange={(event) => setRecipientId(event.target.value)} disabled={send.isPending} aria-label="Annotation recipient">
              <option value="">Choose an agent</option>
              {choices.visible.map((agent) => <option key={agent.agent_id} value={agent.agent_id}>{agent.name} ({personaIdentityLabel(agent.role, roles?.[agent.role])}@{agent.project})</option>)}
            </select>
          )}
        </div>
        <div className="annotation-tray-actions">
          <button type="button" className="annotation-send ad-button-primary" onClick={submit} disabled={send.isPending}>
            {send.isPending ? "Sending…" : effectiveTarget === "new" ? "Continue to launch" : effectiveTarget === "room" ? "Send to room" : "Send annotations"}
          </button>
        </div>
      </footer>
      <NewAgentModal
        open={showLaunch}
        groupPicker={false}
        onClose={() => setShowLaunch(false)}
        initialProject={room.origin_project}
        onLaunched={(agentId) => deliver(agentId)}
      />
    </aside>
  );
}

function toWire(draft: AnnotationDraft): RoomAnnotationWire {
  return {
    anchor: draft.room_anchor ?? "entry",
    seq: draft.seq,
    source_id: draft.source_id,
    path: draft.path,
    side: draft.side,
    start_line: draft.start_line,
    end_line: draft.end_line,
    excerpt: draft.excerpt,
    instruction: draft.instruction,
  };
}

function roomAnchorParts(draft: AnnotationDraft) {
  if (draft.room_anchor === "file") {
    const lines = draft.start_line ? `:${draft.start_line}${draft.end_line && draft.end_line !== draft.start_line ? `–${draft.end_line}` : ""}` : "";
    return { label: "File ", reference: `${draft.path}${lines}` };
  }
  if (draft.room_anchor === "activity") {
    if (draft.path) return { label: "", reference: draft.path, activity: String(draft.seq) };
    return { label: "Activity ", reference: String(draft.seq) };
  }
  return { label: "Room entry ", reference: String(draft.seq) };
}

function roomAnchorLabel(draft: AnnotationDraft): string {
  const { label, reference, activity } = roomAnchorParts(draft);
  return `${label}${reference}${activity === undefined ? "" : ` (activity ${activity})`}`;
}

function RoomAnchorCaption({ draft }: { draft: AnnotationDraft }) {
  const { label, reference, activity } = roomAnchorParts(draft);
  return <>{label}<code>{reference}</code>{activity !== undefined && <> (activity <code>{activity}</code>)</>}</>;
}
