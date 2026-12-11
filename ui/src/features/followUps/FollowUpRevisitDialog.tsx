import * as Dialog from "@radix-ui/react-dialog";
import { useQueryClient } from "@tanstack/react-query";
import { AutoGrowTextarea } from "../../components/ui/AutoGrowTextarea";
import { useMemo, useState } from "react";
import {
  discardFollowUpRevisit, FOLLOW_UP_QUERY_KEYS, newRequestId, sendFollowUpRevisit, useFollowUpRevisits, useFollowUps,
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

const STATE_TEXT: Record<FollowUpRevisit["state"], string> = {
  prepared: "has not been delivered yet",
  launching: "was launching a new agent when it stopped",
  launched: "launched its agent but has not delivered yet",
  sending: "was being delivered when it stopped",
  uncertain: "may already have reached the chat",
  delivered: "was delivered",
  discarded: "was discarded",
};

export function FollowUpRevisitDialog({ project, items, onClose }: {
  /** The follow-up scope: a project slug or a retained collection scope. */
  project: string;
  items: FollowUp[];
  /** sent reports whether a delivery was accepted; cancelling keeps the selection. */
  onClose: (sent: boolean) => void;
}) {
  const client = useQueryClient();
  const agents = useAgentStore((state) => state.agents);
  const projectSlug = useFollowUps(project).data?.collection.project ?? project;
  const revisits = useFollowUpRevisits(project);
  const selectedIds = useMemo(() => new Set(items.map((item) => item.item_id)), [items]);
  // An unsettled earlier command for any selected item is reconciled first:
  // retried as recorded or discarded deliberately (FOLLOWUP-DESIGN-1).
  const pending = revisits.data?.revisits.find((r) => r.item_ids.some((id) => selectedIds.has(id)));
  const origins = [...new Set(items.map((item) => item.origin_agent_id))];
  const sourceAgent = origins.length === 1 ? agents[origins[0]] : undefined;
  const sourceEligible = Boolean(sourceAgent && live(sourceAgent));
  const others = useMemo(() => Object.values(agents)
    .filter((agent) => agent.project === projectSlug && live(agent) && !(origins.length === 1 && agent.agent_id === origins[0]))
    .sort((a, b) => a.name.localeCompare(b.name)), [agents, projectSlug, origins]);
  const [destination, setDestination] = useState<Destination>(sourceEligible ? "source" : others.length ? "agent" : "new");
  const [recipientId, setRecipientId] = useState(others[0]?.agent_id ?? "");
  const [instructions, setInstructions] = useState("");
  const [configuring, setConfiguring] = useState(false);
  const [sending, setSending] = useState(false);
  const [error, setError] = useState("");

  const refresh = () => client.invalidateQueries({ queryKey: FOLLOW_UP_QUERY_KEYS.project(project) });
  const submit = async (body: FollowUpRevisitRequest) => {
    setSending(true);
    setError("");
    try {
      await sendFollowUpRevisit(body);
      void refresh();
      onClose(true);
    } catch (err) {
      const e = err as FollowUpError;
      setError(e.message);
      // A receipt may now exist (or be uncertain); the list shows it.
      void refresh();
    } finally {
      setSending(false);
    }
  };
  const send = (launch?: FollowUpRevisitLaunch) => {
    const target = destination === "source" ? { kind: "source" as const }
      : destination === "agent" ? { kind: "agent" as const, agent_id: recipientId }
      : { kind: "new" as const };
    void submit({
      request_id: newRequestId(),
      items: items.map((item) => ({ item_id: item.item_id, expected_revision: item.revision })),
      instructions, target, ...(launch ? { launch } : {}),
    });
  };
  const primary = () => {
    if (destination === "new") setConfiguring(true);
    else send();
  };
  const discard = async (receipt: FollowUpRevisit) => {
    setSending(true);
    setError("");
    try {
      await discardFollowUpRevisit(receipt.collection_id, receipt.request_id);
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
  const ready = destination === "source" ? sourceEligible : destination === "agent" ? Boolean(recipientId) : true;
  const checking = revisits.isLoading;
  return (
    <>
      <Dialog.Root open={!configuring} onOpenChange={(open) => { if (!open && !configuring) onClose(false); }}>
        <Dialog.Portal>
          <Dialog.Overlay className="dialog-overlay" data-ui="dialog" data-slot="overlay" />
          <Dialog.Content className="dialog-content follow-up-revisit" data-ui="dialog" data-slot="content" data-variant="default" aria-describedby={undefined}>
            <header>
              <Dialog.Title data-slot="title">Revisit {items.length === 1 ? "follow-up" : `${items.length} follow-ups`}</Dialog.Title>
            </header>
            <div className="follow-up-revisit-body" data-ui="follow-ups" data-slot="revisit">
              <ul className="follow-up-revisit-items">
                {items.map((item) => (
                  <li key={item.item_id}>
                    <strong>{item.title || "Untitled follow-up"}</strong>
                    <span className="follow-up-revisit-origin"> · {item.origin_name || item.origin_agent_id}</span>
                    {(item.sources ?? []).map((source) => (
                      <div key={source.source_id} className="follow-up-revisit-source">{source.label || source.kind} — {sourceLocation(source)}</div>
                    ))}
                  </li>
                ))}
              </ul>
              {pending ? (
                <div className="follow-up-revisit-pending" role="status">
                  <p>
                    An earlier revisit of {pending.item_ids.length === 1 ? "this follow-up" : `${pending.item_ids.length} follow-ups`} to{" "}
                    <strong>{recipientName(pending)}</strong> {STATE_TEXT[pending.state]}.
                    {pending.error ? ` ${pending.error}` : ""}
                  </p>
                  <p className="follow-up-revisit-hint">
                    {pending.state === "uncertain"
                      ? "Check that chat’s history. Discard this revisit once you know whether it arrived; Chuck will not send it again on its own."
                      : "Retry sends this same revisit to the same recipient and never launches a second agent. Discard it to compose a new one."}
                  </p>
                </div>
              ) : (
                <>
                  <label className="follow-up-revisit-instructions">Instructions (optional)
                    <AutoGrowTextarea rows={3} value={instructions} maxLength={2000} onChange={(event) => setInstructions(event.target.value)}
                      onKeyDown={(event) => { if (event.key === "Enter" && (event.metaKey || event.ctrlKey) && ready && !sending && !checking) { event.preventDefault(); primary(); } }} />
                  </label>
                  <fieldset className="follow-up-revisit-destination">
                    <legend>Send to</legend>
                    <label>
                      <input type="radio" name="revisit-destination" checked={destination === "source"} disabled={!sourceEligible} onChange={() => setDestination("source")} />
                      Source agent{sourceAgent ? ` (${sourceAgent.name})` : ""}
                      {!sourceEligible && <span className="follow-up-revisit-hint">
                        {origins.length > 1 ? " — items come from several chats; choose one recipient" : " — not running; choose another or a new agent"}
                      </span>}
                    </label>
                    <label>
                      <input type="radio" name="revisit-destination" checked={destination === "agent"} disabled={others.length === 0} onChange={() => setDestination("agent")} />
                      Another agent
                    </label>
                    {destination === "agent" && (
                      <select aria-label="Recipient" value={recipientId} onChange={(event) => setRecipientId(event.target.value)}>
                        {others.map((agent) => <option key={agent.agent_id} value={agent.agent_id}>{agent.name}</option>)}
                      </select>
                    )}
                    <label>
                      <input type="radio" name="revisit-destination" checked={destination === "new"} onChange={() => setDestination("new")} />
                      New agent
                    </label>
                  </fieldset>
                </>
              )}
              {error && <p className="follow-up-error" role="alert">{error}</p>}
            </div>
            <footer className="follow-up-revisit-actions" data-slot="actions">
              <button type="button" className="ad-button-secondary" onClick={() => onClose(false)}>Cancel</button>
              {pending ? (
                <>
                  <button type="button" className="ad-button-secondary" disabled={sending} onClick={() => void discard(pending)}>Discard revisit</button>
                  {pending.state !== "uncertain" && (
                    <button type="button" className="ad-button-primary" disabled={sending}
                      onClick={() => void submit({ request_id: pending.request_id, collection_id: pending.collection_id, resume: true })}>
                      Retry revisit
                    </button>
                  )}
                </>
              ) : (
                <button type="button" className="ad-button-primary" disabled={!ready || sending || checking} onClick={primary}>
                  {destination === "new" ? "Launch and send" : "Send"}
                </button>
              )}
            </footer>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
      {configuring && (
        <NewAgentModal open fixedProject={projectSlug} initialProject={projectSlug} configureLabel="Launch and send"
          onClose={() => setConfiguring(false)}
          onConfigure={(params) => {
            const p = params as FollowUpRevisitLaunch;
            send({ role: p.role, name: p.name, backend: p.backend, model: p.model, effort: p.effort, fast: p.fast, group: p.group });
          }} />
      )}
    </>
  );
}
