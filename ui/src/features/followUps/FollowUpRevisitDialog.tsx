import * as Dialog from "@radix-ui/react-dialog";
import { useQueryClient } from "@tanstack/react-query";
import { AutoGrowTextarea } from "../../components/ui/AutoGrowTextarea";
import { useMemo, useState } from "react";
import {
  collectionScope, discardFollowUpRevisit, FOLLOW_UP_QUERY_KEYS, newRequestId, sendFollowUpRevisit, useFollowUpRevisits, useFollowUps,
  type FollowUp, type FollowUpError, type FollowUpRevisit, type FollowUpRevisitLaunch, type FollowUpRevisitRequest,
} from "../../api/followUps";
import type { AgentState } from "../../api/types";
import { NewAgentModal } from "../launch/NewAgentModal";
import { useAgentStore } from "../../store/agentStore";
import { sourceLocation } from "./FollowUpsPanel";

// FS-23.R5 / TS-16.R10–R11: an annotation-style composer that sends the
// selected follow-ups to one explicitly chosen recipient in the same project.
// The server receipt owns the command: it reserves a New agent before launch,
// freezes the bounded payload, and is how a reopened composer recovers a send
// whose response was lost. Sending never changes an item's status or prose.

type Destination = "source" | "agent" | "new";

const live = (agent: AgentState) => agent.interface === "chat" && !agent.archived &&
  (agent.state === "idle" || agent.state === "busy" || agent.state === "waiting_input");

function readSaved<T>(key: string, fallback: T): T {
  try { return JSON.parse(localStorage.getItem(key) ?? "null") ?? fallback; } catch { return fallback; }
}

type SavedRevisit = FollowUpRevisitRequest & { selectedIds: string[] };

function savedRevisit(prefix: string, selectedIds: string[]): SavedRevisit | null {
  for (let index = 0; index < localStorage.length; index++) {
    const key = localStorage.key(index);
    if (!key?.startsWith(prefix)) continue;
    const saved = readSaved<SavedRevisit | null>(key, null);
    if (saved?.selectedIds.some((id) => selectedIds.includes(id))) return saved;
  }
  return null;
}

const STATE_TEXT: Record<FollowUpRevisit["state"], string> = {
  prepared: "has not been delivered yet",
  launching: "was launching a new agent when it stopped",
  launched: "launched its agent but has not delivered yet",
  sending: "was being delivered when it stopped",
  uncertain: "may already have reached the chat",
  delivered: "was delivered",
  discarded: "was discarded",
};

export function FollowUpRevisitDialog({ project, items: selection, onClose }: {
  /** The follow-up scope: a project slug or a retained collection scope. */
  project: string;
  items: FollowUp[];
  /** sent reports whether a delivery was accepted; cancelling keeps the selection. */
  onClose: (sent: boolean, receipt?: FollowUpRevisit) => void;
}) {
  const client = useQueryClient();
  // The reviewed versions. A revision conflict replaces them with the
  // server's current items, so Edit draft resends what the operator now sees
  // (TS-16.R11).
  const [items, setItems] = useState(selection);
  const agents = useAgentStore((state) => state.agents);
  const page = useFollowUps(project).data;
  const collection = page?.collection;
  const roster = page?.origin_agents;
  const projectSlug = collection?.project ?? project;
  const collectionId = items[0]?.collection_id ?? collection?.collection_id;
  const scopeKey = `follow-up-revisit:${collectionId ?? project}`;
  const commandPrefix = `${scopeKey}:request:`;
  const selectedIds = useMemo(() => items.map((item) => item.item_id).sort(), [items]);
  const draftKey = `${scopeKey}:draft:${selectedIds.join(",")}`;
  const [submitted, setSubmitted] = useState<SavedRevisit | null>(() => savedRevisit(commandPrefix, selectedIds));
  const revisits = useFollowUpRevisits(collectionId ? collectionScope(collectionId) : project, submitted?.request_id);
  // An unsettled earlier command for any selected item is reconciled first:
  // retried as recorded or discarded deliberately (FOLLOWUP-DESIGN-1).
  const pending = revisits.data?.revisits.find((r) => submitted || r.item_ids.some((id) => selectedIds.includes(id)));
  const origins = [...new Set(items.map((item) => item.origin_agent_id))];
  // Project-wide items have no origin chat; they count only in the summary's
  // project note and still rule out Source agent (TS-16.R10).
  const originChats = origins.filter(Boolean).length;
  const includesProject = origins.includes("");
  const sourceAgent = origins.length === 1 ? agents[origins[0]] : undefined;
  // As with the chat composer, stopped chat delivery asks the server to wake
  // the saved session; the server revalidates the session and project gates.
  const sourceEligible = Boolean(sourceAgent && sourceAgent.interface === "chat" && !sourceAgent.archived);
  const others = useMemo(() => Object.values(agents)
    .filter((agent) => agent.project === projectSlug && live(agent) && (!roster || roster.includes(agent.agent_id))
      && !(origins.length === 1 && agent.agent_id === origins[0]))
    .sort((a, b) => a.name.localeCompare(b.name)), [agents, projectSlug, origins, roster]);
  const [destination, setDestination] = useState<Destination | null>(sourceEligible ? "source" : null);
  const [recipientId, setRecipientId] = useState("");
  const [instructions, setInstructions] = useState<string>(() => readSaved(draftKey, ""));
  const [configuring, setConfiguring] = useState(false);
  const [sending, setSending] = useState(false);
  const [refused, setRefused] = useState(false);
  const [error, setError] = useState("");

  const refresh = () => client.invalidateQueries({ queryKey: FOLLOW_UP_QUERY_KEYS.all });
  const submit = async (body: FollowUpRevisitRequest, commandItems = selectedIds) => {
    setSending(true);
    setRefused(false);
    setError("");
    try {
      const save = () => {
        const earlier = savedRevisit(commandPrefix, commandItems);
        if (earlier && earlier.request_id !== body.request_id) return earlier;
        const saved = { ...body, selectedIds: commandItems };
        localStorage.setItem(commandPrefix + body.request_id, JSON.stringify(saved));
        return saved;
      };
      // Serialize submission ownership across tabs before crossing the network.
      const saved = navigator.locks ? await navigator.locks.request(scopeKey, save) : save();
      setSubmitted(saved);
      if (saved.request_id !== body.request_id) return;
      const receipt = await sendFollowUpRevisit(body);
      localStorage.removeItem(commandPrefix + body.request_id);
      localStorage.removeItem(draftKey);
      setSubmitted(null);
      void refresh();
      onClose(receipt.state === "delivered", receipt);
    } catch (err) {
      const e = err as FollowUpError;
      setError(e.message);
      const earlier = e.details?.code === "revisit_pending" ? e.details.revisit : undefined;
      if (e.details?.code === "revision_conflict" && e.details.items?.length) setItems(e.details.items);
      if (earlier) {
        const saved = { request_id: earlier.request_id, collection_id: earlier.collection_id, resume: true, selectedIds: earlier.item_ids };
        localStorage.setItem(commandPrefix + earlier.request_id, JSON.stringify(saved));
        localStorage.removeItem(commandPrefix + body.request_id);
        setSubmitted(saved);
      } else if (e.status && e.status >= 400 && e.status < 500) {
        setRefused(true);
      }
      void refresh();
    } finally {
      setSending(false);
    }
  };
  const send = (launch?: FollowUpRevisitLaunch) => {
    if (!ready || sending || (destination === "new" && !launch)) return;
    const target = destination === "source" ? { kind: "source" as const }
      : destination === "agent" ? { kind: "agent" as const, agent_id: recipientId }
      : { kind: "new" as const };
    void submit({
      request_id: newRequestId(), collection_id: collectionId,
      items: items.map((item) => ({ item_id: item.item_id, expected_revision: item.revision })),
      instructions, target, ...(launch ? { launch } : {}),
    });
  };
  const resetSubmission = () => {
    if (submitted) localStorage.removeItem(commandPrefix + submitted.request_id);
    setSubmitted(null);
    void refresh();
  };
  const acknowledge = () => {
    localStorage.removeItem(draftKey);
    setInstructions("");
    setError("");
    resetSubmission();
  };
  const primary = () => {
    if (destination === "new") setConfiguring(true);
    else send();
  };
  const discard = async (receipt: FollowUpRevisit) => {
    setSending(true);
    setError("");
    try {
      const settled = await discardFollowUpRevisit(receipt.collection_id, receipt.request_id);
      if (settled.state === "delivered") {
        acknowledge();
        onClose(true, settled);
      } else {
        resetSubmission();
      }
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setSending(false);
      void refresh();
    }
  };

  const recipientName = (receipt: FollowUpRevisit) => {
    const id = receipt.target_agent_id ?? "";
    const name = agents[id]?.name || receipt.target_name || id;
    if (receipt.target_kind === "new") return `new agent ${name}`;
    return name;
  };
  const ready = destination === "source" ? sourceEligible
    : destination === "agent" ? others.some((agent) => agent.agent_id === recipientId)
    : destination === "new";
  const checking = revisits.isLoading;
  const canEditRefusal = refused && !pending && revisits.isSuccess && !revisits.isFetching;
  return (
    <>
      <Dialog.Root open={!configuring} onOpenChange={(open) => { if (!open && !configuring) onClose(false); }}>
        <Dialog.Portal>
          <Dialog.Overlay className="dialog-overlay" data-ui="dialog" data-slot="overlay" />
          <Dialog.Content className="dialog-content follow-up-revisit follow-up-modal" data-ui="dialog" data-slot="content" data-variant="default" aria-describedby={undefined}>
            <header className="follow-up-dialog-header">
              <div>
                <p className="follow-up-dialog-eyebrow">Follow-ups <span aria-hidden="true">·</span> {items.length} {items.length === 1 ? "item" : "items"} selected</p>
                <Dialog.Title data-slot="title">Revisit {items.length === 1 ? "follow-up" : `${items.length} follow-ups`}</Dialog.Title>
              </div>
              <Dialog.Close className="ad-button-secondary">Close</Dialog.Close>
            </header>
            <div className="follow-up-revisit-body follow-up-modal-body" data-ui="follow-ups" data-slot="revisit">
              <section className="follow-up-revisit-summary" aria-label="Selected follow-ups">
              <div className="follow-up-revisit-section-label">Selected follow-ups <span>{[
                originChats > 0 && `${originChats} ${originChats === 1 ? "origin chat" : "origin chats"}`,
                includesProject && "project-wide",
              ].filter(Boolean).join(" · ")}</span></div>
              <ul className="follow-up-revisit-items">
                {items.map((item) => (
                  <li key={item.item_id}>
                    <div className="follow-up-revisit-item-top">
                      <strong>{item.title || "Untitled follow-up"}</strong>
                      <span className="follow-up-revisit-origin"><i aria-hidden="true" />{item.origin_name || item.origin_agent_id || "Project"}</span>
                    </div>
                    <div className="follow-up-revisit-source-list">
                    {(item.sources ?? []).map((source) => (
                      <div key={source.source_id} className="follow-up-revisit-source">{source.label || source.kind} — {sourceLocation(source)}</div>
                    ))}
                    </div>
                  </li>
                ))}
              </ul>
              </section>
              {pending ? (
                <div className="follow-up-revisit-pending" role="status">
                  <p>
                    An earlier revisit of {pending.item_ids.length === 1 ? "one follow-up" : `${pending.item_ids.length} follow-ups`} to{" "}
                    <strong>{recipientName(pending)}</strong> {STATE_TEXT[pending.state]}.
                    {pending.error ? ` ${pending.error}` : ""}
                  </p>
                  <p className="follow-up-revisit-hint">
                    {pending.state === "delivered" || pending.state === "discarded" ? "This command is finished. Compose a new revisit only if you intend another delivery." : pending.state === "uncertain"
                      ? pending.target_kind === "new"
                        ? "Check the reserved agent before discarding this revisit."
                        : "Check that chat’s history before discarding this revisit."
                      : "Retry sends this same revisit to the same recipient and never launches a second agent. Discard it to compose a new one."}
                  </p>
                </div>
              ) : submitted && refused ? (
                <p role="status">This revisit was not sent. Edit the draft to change the selection or instructions.</p>
              ) : submitted ? (
                <p role="status">A submitted revisit is being recovered. Retry keeps the original recipient and request identity.</p>
              ) : (
                <>
                  <label className="follow-up-revisit-instructions">Instructions (optional)
                    <AutoGrowTextarea rows={3} value={instructions} maxLength={2000} onChange={(event) => { setInstructions(event.target.value); localStorage.setItem(draftKey, JSON.stringify(event.target.value)); }}
                      placeholder="Add direction or questions for the agent revisiting these items…"
                      onKeyDown={(event) => { if (event.key === "Enter" && (event.metaKey || event.ctrlKey) && ready && !sending && !checking && !revisits.isError) { event.preventDefault(); primary(); } }} />
                  </label>
                  <fieldset className="follow-up-revisit-destination">
                    <legend>Send to</legend>
                    <div className="follow-up-recipient-cards">
                    <label className="follow-up-recipient-card" data-selected={destination === "source"} data-disabled={!sourceEligible}>
                      <input type="radio" name="revisit-destination" checked={destination === "source"} disabled={!sourceEligible} onChange={() => setDestination("source")} />
                      <div className="follow-up-recipient-content">
                        <div className="follow-up-recipient-title">Source agent{sourceAgent && <span className="follow-up-recipient-name">{sourceAgent.name}</span>}</div>
                        <p className="follow-up-revisit-hint">{!sourceEligible
                          ? includesProject ? "Project follow-ups have no source agent. Choose another agent or start a new agent."
                            : origins.length > 1 ? "Selected items come from several chats. Choose another agent or start a new agent." : "Unavailable; choose another or a new agent."
                          : `Return directly to ${sourceAgent?.name} with the saved evidence and context.`}</p>
                      </div>
                    </label>
                    <div className="follow-up-recipient-card follow-up-recipient-with-select" data-selected={destination === "agent"} data-disabled={others.length === 0}>
                    <label className="follow-up-recipient-head">
                      <input type="radio" name="revisit-destination" checked={destination === "agent"} disabled={others.length === 0} onChange={() => setDestination("agent")} />
                      <div className="follow-up-recipient-content"><div className="follow-up-recipient-title">Another agent</div><p className="follow-up-revisit-hint">Hand off the selected follow-ups to an active session.</p></div>
                    </label>
                    {destination === "agent" && (
                      <div className="follow-up-recipient-nested">
                      <select aria-label="Recipient" value={recipientId} onChange={(event) => setRecipientId(event.target.value)}>
                        <option value="">Choose an agent</option>
                        {others.map((agent) => <option key={agent.agent_id} value={agent.agent_id}>{agent.name}</option>)}
                      </select>
                      </div>
                    )}
                    </div>
                    <label className="follow-up-recipient-card" data-selected={destination === "new"}>
                      <input type="radio" name="revisit-destination" checked={destination === "new"} onChange={() => setDestination("new")} />
                      <div className="follow-up-recipient-content"><div className="follow-up-recipient-title">New agent</div><p className="follow-up-revisit-hint">Start a fresh agent session seeded with these follow-ups and their saved references.</p></div>
                    </label>
                    </div>
                  </fieldset>
                </>
              )}
              {error && <p className="follow-up-error" role="alert">{error}</p>}
            </div>
            <footer className="follow-up-revisit-actions follow-up-modal-footer" data-slot="actions">
              <button type="button" className="ad-button-secondary" onClick={() => onClose(false)}>Cancel</button>
              {pending?.state === "delivered" || pending?.state === "discarded" ? (
                <button type="button" className="ad-button-primary" onClick={acknowledge}>Compose new revisit</button>
              ) : pending ? (
                <>
                  <button type="button" className="ad-button-secondary" disabled={sending} onClick={() => void discard(pending)}>Discard revisit</button>
                  {pending.state !== "uncertain" && (
                    <button type="button" className="ad-button-primary" disabled={sending}
                      onClick={() => void submit({ request_id: pending.request_id, collection_id: pending.collection_id, resume: true }, pending.item_ids)}>
                      Retry revisit
                    </button>
                  )}
                </>
              ) : submitted && canEditRefusal ? (
                <button type="button" className="ad-button-primary" onClick={resetSubmission}>Edit draft</button>
              ) : submitted ? (
                <button type="button" className="ad-button-primary" disabled={sending || checking || revisits.isError}
                  onClick={() => {
                    const { selectedIds: commandItems, ...body } = submitted;
                    void submit(body, commandItems);
                  }}>Retry revisit</button>
              ) : (
                <button type="button" className="ad-button-primary" disabled={!ready || sending || checking || revisits.isError} onClick={primary}>
                  {destination === "new" ? "Launch and send" : "Send"}
                </button>
              )}
              {!submitted && !pending && !ready && <p className="follow-up-revisit-hint">Choose a recipient to continue.</p>}
              {revisits.isError && <p role="alert">Could not check the earlier revisit. Reopen to try again.</p>}
            </footer>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
      {configuring && (
        <NewAgentModal open fixedProject={projectSlug} initialProject={projectSlug} configureLabel="Launch and send"
          onClose={() => setConfiguring(false)}
          onConfigure={(params) => {
            const p = params as FollowUpRevisitLaunch;
            setConfiguring(false);
            send({ role: p.role, name: p.name, backend: p.backend, model: p.model, effort: p.effort, fast: p.fast, group: p.group });
          }} />
      )}
    </>
  );
}
