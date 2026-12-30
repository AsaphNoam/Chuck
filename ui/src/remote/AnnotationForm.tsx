import { AutoGrowTextarea } from "../components/ui";
import { IncludeOtherProjects, useProjectFirst } from "../components/ui/IncludeOtherProjects";
import { useRef, useState } from "react";
import type { AgentState, AnnotationDraft } from "../api/types";
import { annotationAnchor } from "../lib/annotations";
import { AnnotationSourceCaption } from "../components/chat/AnnotationSourceCaption";
import { useAnnotationStore } from "../store/annotationStore";
import { useAnnotationDelivery, type AnnotationDelivery } from "../components/chat/annotationDelivery";
import { useConnection } from "./connection";
import { useProjects, useRoles } from "../api/config";
import { projectTitle } from "../lib/labels";
import { personaIdentityLabel } from "../lib/personas";
import { navigate } from "./router";
import { PhoneSheet } from "./PhoneSheet";
import { NewAgentForm } from "./NewAgentForm";
import { AnnotationSideChat } from "../features/sideChat/AnnotationSideChat";
import { eligibleSideChatParent } from "../features/sideChat/placement";

const noDrafts: AnnotationDraft[] = [];

/** The phone's projection for the shared delivery state machine (TS-08.R135).
 *  A batch sent to a newly launched agent opens that agent only after its
 *  delivery is acknowledged (FS-13.R30). */
export function usePhoneAnnotationDelivery(sourceId: string, agent: AgentState | undefined, feedback?: { onNotice: (text: string) => void; onSelfDelivered: () => void }) {
  const agents = useConnection((state) => state.agents);
  const connected = useConnection((state) => state.link === "connected");
  const recipients = Object.values(agents).filter(
    (other) => other.agent_id !== sourceId && other.running && other.interface === "chat" && !other.archived,
  );
  const sideChats = Object.values(agents).filter((other) => other.side_chat?.active && other.side_chat.parent_agent_id === sourceId && !other.archived);
  return useAnnotationDelivery({
    sourceId,
    sourceActive: !!agent && !agent.archived,
    source: agent,
    recipients,
    sideChats,
    connected,
    ...feedback,
    onLaunchDelivered: (agentId) => navigate(`/agent/${encodeURIComponent(agentId)}`),
  });
}

/** The pending-count control shown in Chat and Files (TS-08.R134). */
export function PhoneAnnotationButton({ sourceId, onOpen }: { sourceId: string; onOpen: () => void }) {
  const count = useAnnotationStore((state) => state.bySource[sourceId]?.length ?? 0);
  if (count === 0) return null;
  return (
    <button type="button" className="phone-annotate-open" aria-haspopup="dialog" onClick={onOpen}>
      Pending annotations <span className="phone-annotate-count">{count}</span>
    </button>
  );
}

/** The one tray sheet and its New agent launch step. The owner keeps `delivery`
 *  above the Chat/Files tabs, so closing the sheet or switching tabs keeps the
 *  target, a launched recipient and any send in flight (TS-08.R134). */
export function PhoneAnnotations({ delivery, open, focusNewest, onClose }: {
  delivery: AnnotationDelivery;
  open: boolean;
  /** Set by a capture: the newest instruction receives focus. */
  focusNewest: number;
  onClose: () => void;
}) {
  const { sourceId, source, showLaunch, setShowLaunch, onLaunched } = delivery;
  const { data: roles } = useRoles();
  const count = useAnnotationStore((state) => state.bySource[sourceId]?.length ?? 0);
  // A pending launch keeps its form open: dismissing it would return to a tray
  // that could launch the same batch again (FS-13.R30).
  const [launching, setLaunching] = useState(false);
  const dismissLaunch = () => { if (!launching) setShowLaunch(false); };
  if (showLaunch && source) {
    return (
      <PhoneSheet title="New agent" centered onClose={dismissLaunch}>
        <NewAgentForm
          project={source.project}
          initialRole={source.role}
          chooseProject
          onClose={dismissLaunch}
          onLaunched={onLaunched}
          onBusyChange={setLaunching}
          summary={`Launches a chat agent, then sends these annotations from ${source.name || personaIdentityLabel(source.role, roles?.[source.role])} to it.`}
        />
      </PhoneSheet>
    );
  }
  if (!open || count === 0) return null;
  return <PhoneAnnotationSheet delivery={delivery} focusNewest={focusNewest} onClose={onClose} />;
}

function PhoneAnnotationSheet({ delivery, focusNewest, onClose }: { delivery: AnnotationDelivery; focusNewest: number; onClose: () => void }) {
  const { data: roles } = useRoles();
  const { data: projects } = useProjects();
  const { sourceId, sourceActive, source, recipients, connected, target, setTarget, recipientId, setRecipientId, recordSource, setRecordSource, sending, error, launchedAgentId, send, canSteer, steer } = delivery;
  const drafts = useAnnotationStore((state) => state.bySource[sourceId]) ?? noDrafts;
  const overall = useAnnotationStore((state) => state.overallBySource[sourceId] ?? "");
  const updateInstruction = useAnnotationStore((state) => state.updateInstruction);
  const setOverall = useAnnotationStore((state) => state.setOverall);
  const remove = useAnnotationStore((state) => state.remove);
  const discard = useAnnotationStore((state) => state.discard);
  const list = useRef<HTMLOListElement>(null);
  // The sheet mounts on each opening, so reopening resets the choice (FS-13.R34).
  const choices = useProjectFirst({ items: recipients, project: source?.project, selected: target === "agent" ? recipientId : "", clearSelected: () => setRecipientId(""), resetKey: sourceId });

  // A new capture opens the sheet at its instruction, never on Discard.
  const newestField = () => {
    if (!focusNewest) return null;
    const fields = list.current?.querySelectorAll("textarea");
    return fields?.[fields.length - 1];
  };

  const launched = launchedAgentId ? recipients.find((agent) => agent.agent_id === launchedAgentId)?.name?.trim() : undefined;
  const sendLabel = sending ? "Sending…" : target === "new" ? launchedAgentId ? launched ? `Retry delivery to ${launched}` : "Retry delivery" : "Continue to launch" : "Send annotations";

  return (
    <PhoneSheet
      title={`Pending annotations · ${drafts.length}/20`}
      className="phone-annotate-sheet"
      onClose={onClose}
      initialFocus={newestField}
      actions={<button type="button" className="phone-annotate-discard ad-button-danger" disabled={sending} onClick={() => discard(sourceId)}>Discard</button>}
    >
      <div className="phone-annotate-body">
        <ol ref={list} className="phone-annotate-drafts">
          {drafts.map((draft, index) => (
            <li key={`${draft.seq}-${draft.path ?? ""}-${index}`} className="phone-annotate-draft">
              <div className="phone-annotate-head">
                <h3 className="annotation-draft-anchor"><AnnotationSourceCaption label={annotationAnchor(draft)} kind={draft.anchor_kind === "file" ? "file" : draft.path ? undefined : "event"} /></h3>
                <button type="button" className="phone-link ad-button-danger" disabled={sending} onClick={() => remove(sourceId, index)}>
                  Remove
                </button>
              </div>
              {draft.path && draft.start_line
                ? <pre className="phone-pre">{draft.excerpt}</pre>
                : <blockquote className="phone-annotate-excerpt">{draft.excerpt}</blockquote>}
              <label className="phone-field">
                Instruction
                <AutoGrowTextarea rows={2} maxHeight="30vh" maxLength={2000} value={draft.instruction} disabled={sending} onChange={(event) => updateInstruction(sourceId, index, event.target.value)} />
              </label>
            </li>
          ))}
        </ol>
        <label className="phone-field">
          Overall instruction (optional)
          <AutoGrowTextarea rows={2} maxHeight="30vh" maxLength={2000} value={overall} disabled={sending} onChange={(event) => setOverall(sourceId, event.target.value)} />
        </label>
      </div>
      <div className="phone-annotate-footer">
        <div className="phone-actions" role="radiogroup" aria-label="Send to">
          {(
            [
              ["self", "This agent"],
              ["agent", "Another agent"],
              ["new", "New agent"],
              ["side-chat", "Side Chat"],
            ] as const
          ).filter(([value]) => value !== "side-chat" || (source && eligibleSideChatParent(source))).map(([value, label]) => (
            <button
              key={value}
              type="button"
              role="radio"
              aria-checked={target === value}
              className={target === value ? "phone-target-selected" : undefined}
              disabled={sending || (value === "self" && !sourceActive) || (value === "new" && !source)}
              onClick={() => setTarget(value)}
            >
              {label}
            </button>
          ))}
        </div>
        {target === "side-chat" && <AnnotationSideChat delivery={delivery} />}
        {!sourceActive && <p className="phone-meta">This agent is archived, so it cannot receive its own annotations.</p>}
        {target === "agent" && <IncludeOtherProjects className="phone-check" checked={choices.includeOthers} onChange={choices.setIncludeOthers} disabled={sending} />}
        {target === "agent" &&
          (choices.visible.length > 0 ? (
            <label className="phone-field">
              Agent
              <select value={recipientId} disabled={sending} onChange={(event) => setRecipientId(event.target.value)}>
                <option value="">Choose a running chat agent</option>
                {choices.visible.map((other) => (
                  <option key={other.agent_id} value={other.agent_id}>
                    {`${other.name || personaIdentityLabel(other.role, roles?.[other.role])}${(other.project !== source?.project || !other.name) && projectTitle(projects, other.project) ? ` · ${projectTitle(projects, other.project)}` : ""}`}
                  </option>
                ))}
              </select>
            </label>
          ) : (
            <p className="phone-empty">{choices.includeOthers ? "No other chat agent is running." : "No other chat agent is running in this project."}</p>
          ))}
        {target !== "self" && <label className="phone-check"><input type="checkbox" checked={recordSource} disabled={sending} onChange={(event) => setRecordSource(event.target.checked)} /> Include in current agent's transcript</label>}
        {target === "new" && !launched && <p className="phone-meta">Checks the batch, then lets you review the new agent before it launches.</p>}
        {!connected && <p className="phone-meta" role="status">Reconnect to send. Your annotations stay here.</p>}
        {error && <p className="phone-error" role="alert">{error}</p>}
        <button type="button" className="ad-button-primary phone-annotate-send" disabled={sending || !connected} onClick={() => void send()}>
          {sendLabel}
        </button>
        {canSteer && (
          <button type="button" className="ad-button-secondary phone-annotate-steer" disabled={sending || !connected} onClick={() => void steer()}>
            Steer
          </button>
        )}
      </div>
    </PhoneSheet>
  );
}
