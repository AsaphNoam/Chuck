import { useEffect, useMemo, useRef, useState } from "react";
import { resumeAgent, sendAnnotations, validateAnnotations } from "../../api/client";
import type { AgentState, AnnotationBatch } from "../../api/types";
import { annotationAnchor, annotationBatch } from "../../lib/annotations";
import { useAnnotationStore } from "../../store/annotationStore";
import { readHeldRecovery } from "../../lib/heldMessage";
import type { Creation, CreationCommand } from "../../features/sideChat/api";

export type AnnotationTarget = "self" | "agent" | "new" | "side-chat";

export type AnnotationDelivery = ReturnType<typeof useAnnotationDelivery>;

// useAnnotationDelivery is the one validate/send/launch/retry state machine for a
// source's batch (TS-08.R135). Each entry supplies its own hydrated projection:
// the desktop reads the agent store, the phone its connection. Its transient
// state — target, recipient, pending request, error, launch progress — lives
// with whoever keeps it mounted, so moving the tray between presentations does
// not reset a send in flight or a launched recipient awaiting retry
// (TS-08.R129, R134). Drafts stay in annotationStore.
export function useAnnotationDelivery({ sourceId, sourceActive, source, recipients, sideChats = [], connected = true, onLaunchDelivered, onNotice, onSelfDelivered }: {
  sourceId: string;
  sourceActive: boolean;
  source: AgentState | undefined;
  /** Running chat agents other than the source. */
  recipients: AgentState[];
  sideChats?: AgentState[];
  /** False while the phone is disconnected: nothing new is sent (FS-13.R29). */
  connected?: boolean;
  /** Runs once a launched agent acknowledged delivery; the launch never navigates. */
  onLaunchDelivered?: (agentId: string) => void;
  /** Feedback belongs to the conversation, which survives the cleared tray. */
  onNotice?: (text: string) => void;
  onSelfDelivered?: () => void;
}) {
  const drafts = useAnnotationStore((state) => state.bySource[sourceId]);
  const overall = useAnnotationStore((state) => state.overallBySource[sourceId] ?? "");
  const discardSent = useAnnotationStore((state) => state.discardSent);
  const ensureCommand = useAnnotationStore((state) => state.ensureCommand);
  const resetCommand = useAnnotationStore((state) => state.resetCommand);
  const recordSource = useAnnotationStore((state) => state.recordSourceBySource[sourceId] ?? true);
  const setRecordSource = (record: boolean) => useAnnotationStore.getState().setRecordSource(sourceId, record);
  const storedTarget = useAnnotationStore((state) => state.targetBySource[sourceId] as AnnotationTarget | undefined);
  const storedRecipient = useAnnotationStore((state) => state.recipientBySource[sourceId] ?? "");
  const setDeliveryTarget = useAnnotationStore((state) => state.setDeliveryTarget);
  const [chosenTarget, setChosenTarget] = useState<AnnotationTarget>(() => storedTarget ?? "self");
  // An archived source cannot receive its own batch (FS-13.R15), so fall back
  // to an available target rather than leaving a disabled choice selected.
  const target = chosenTarget === "self" && !sourceActive
    ? (recipients.length > 0 || !source ? "agent" : "new")
    : chosenTarget;
  const [recipientId, setRecipientId] = useState(storedRecipient);
  const [sending, setSending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [showLaunch, setShowLaunch] = useState(false);
  const [sideBatch, setSideBatch] = useState<AnnotationBatch>();
  const launchBatch = useRef<AnnotationBatch | null>(null);
  const setLaunchBatch = useAnnotationStore((state) => state.setLaunchBatch);
  const launchedAgentId = useAnnotationStore((state) => state.launchedBySource[sourceId] ?? null);
  const setLaunchedAgent = useAnnotationStore((state) => state.setLaunched);
  const deliveredRef = useRef(onLaunchDelivered);
  deliveredRef.current = onLaunchDelivered;

  // A different source starts clean, and a reply for the previous source cannot
  // write into this one or navigate; unmounting the owner invalidates the same
  // way (INV §1). Each callback keeps the source token it was rendered with,
  // which stays live only while that source's owner is mounted.
  const token = useMemo(() => ({ sourceId }), [sourceId]);
  const live = useRef<object | null>(null);
  useEffect(() => {
    live.current = token;
    setChosenTarget(storedTarget ?? "self");
    setRecipientId(storedRecipient);
    setSending(false);
    setError(null);
    setShowLaunch(false);
    launchBatch.current = null;
    return () => { live.current = null; };
  }, [token]);
  const current = () => live.current === token;

  const batch = (agentId?: string) => annotationBatch(drafts ?? [], overall, agentId, ensureCommand(sourceId), !recordSource && (target !== "self" || !!agentId));
  // Steer is offered exactly where the composer offers it (FS-13.R37, FS-03.R50).
  const canSteer = target === "self" && !!source?.running && !!source.steering_available && source.state === "busy";
  // Send and Steer are different deliveries, so switching between them after a
  // failed attempt is a deliberate new command rather than a conflicting replay.
  const lastSteer = useRef(false);
  const chooseTarget = (next: AnnotationTarget) => {
    if (next !== chosenTarget) {
      resetCommand(sourceId);
      if (next === "side-chat" || chosenTarget === "side-chat") setRecordSource(next !== "side-chat");
    }
    setChosenTarget(next);
    setDeliveryTarget(sourceId, next, recipientId);
  };
  const chooseRecipient = (next: string) => {
    if (next !== recipientId) resetCommand(sourceId);
    setRecipientId(next);
    setDeliveryTarget(sourceId, chosenTarget, next);
  };

  // An acknowledged batch is cleared even after its owner went away, since it
  // was really sent; only UI state and navigation belong to the live owner.
  const deliver = async (agentId: string | undefined, launched: boolean, submitted = batch(agentId)) => {
    const sent = submitted.annotations;
    setSending(true);
    setError(null);
    try {
      const result = await sendAnnotations(sourceId, submitted);
      discardSent(sourceId, sent);
      // Rehydrate both runtime holds and assignment-owned input, including a
      // replay whose response omits delivery after its first response was lost.
      if (submitted.target.kind === "self") void readHeldRecovery(sourceId, () => true, true);
      if (!current()) return;
      if (submitted.target.kind === "self") onSelfDelivered?.();
      if (result.delivery === "steered") onNotice?.("Delivered into the running turn.");
      if (result.delivery === "new_turn") onNotice?.("That turn had already ended — sent as a new turn.");
      setLaunchedAgent(sourceId, null);
      if (launched) deliveredRef.current?.(agentId!);
    } catch (err) {
      if (!current()) return;
      const reason = err instanceof Error ? err.message : "Sending annotations failed.";
      setError(launched ? `The new agent launched, but annotation delivery failed. ${reason} Retry to send to this agent.` : reason);
    } finally {
      if (current()) setSending(false);
    }
  };

  const send = async (steer = false) => {
    setError(null);
    if (steer !== lastSteer.current) {
      resetCommand(sourceId);
      lastSteer.current = steer;
    }
    if (!connected) {
      setError("Reconnect to send annotations.");
      return;
    }
    // Name the draft and the missing field before any request (FS-13.R7).
    const blank = (drafts ?? []).find((draft) => !draft.instruction.trim());
    if (blank) {
      setError(`${annotationAnchor(blank)} needs an instruction.`);
      return;
    }
    if (target === "side-chat") {
      const state = useAnnotationStore.getState();
      const saved = state.launchBatchBySource[sourceId];
      if (saved?.target.link_version && saved.command_id === state.commandBySource[sourceId] &&
          saved.target.agent_id === recipientId) {
        await deliver(recipientId, false, saved);
        return;
      }
      const child = sideChats.find((item) => item.agent_id === recipientId);
      if (recipientId === "new") {
        setSideBatch(batch());
      } else if (!child?.side_chat) {
        setError("Choose a linked Side Chat.");
      } else if (!child.running) {
        setError(`Resume ${child.name} before sending.`);
      } else {
        const draft = batch(child.agent_id);
        const submitted = {
          ...draft, omit_source_record: !recordSource,
          target: { ...draft.target, link_version: child.side_chat.link_version },
        };
        try {
          setLaunchBatch(sourceId, submitted);
        } catch {
          setError("Chuck could not save the selected recipient and batch for recovery.");
          return;
        }
        await deliver(child.agent_id, false, submitted);
      }
      return;
    }
    if (target === "new") {
      if (launchedAgentId) {
        await deliver(launchedAgentId, true, useAnnotationStore.getState().launchBatchBySource[sourceId] ?? batch(launchedAgentId));
      } else if (!source) {
        setError("The source agent is no longer available for a prefilled launch.");
      } else {
        // An invalid batch never opens the launch step (FS-13.R9, R30).
        setSending(true);
        try {
          const submitted = batch();
          await validateAnnotations(sourceId, submitted);
          if (current()) {
            launchBatch.current = submitted;
            setShowLaunch(true);
          }
        } catch (err) {
          if (current()) setError(err instanceof Error ? err.message : "Could not validate annotations.");
        } finally {
          if (current()) setSending(false);
        }
      }
      return;
    }
    const agentId = target === "agent" ? recipientId : undefined;
    if (target === "agent" && !agentId) {
      setError("Choose a running chat agent.");
      return;
    }
    if (steer) {
      const submitted = batch();
      await deliver(undefined, false, { ...submitted, target: { kind: "self", steer: true } });
      return;
    }
    await deliver(agentId, false);
  };

  // The launched agent is recorded before delivery, so a failed send retries to
  // it without launching another (FS-13.R9, R30). A launch that finishes after
  // its source changed or its owner unmounted sends nothing: the drafts stay.
  const onLaunched = (agentId: string) => {
    setLaunchedAgent(sourceId, agentId);
    if (!current()) return;
    setShowLaunch(false);
    const submitted = launchBatch.current;
    launchBatch.current = null;
    const delivery = submitted ? { ...submitted, target: { kind: "agent" as const, agent_id: agentId } } : batch(agentId);
    // Save the exact command before any recipient effect. Later captures may
    // have invalidated the drafting command while preflight was pending.
    setLaunchBatch(sourceId, delivery);
    void deliver(agentId, true, delivery);
  };

  const dismissLaunch = (open: boolean) => {
    if (!open) launchBatch.current = null;
    setShowLaunch(open);
  };
  const onSideCreated = (result: Creation, command: CreationCommand) => {
    if (!command.annotation || result.input_pending) return;
    discardSent(sourceId, command.annotation.annotations);
    if (!current()) return;
    setSideBatch(undefined);
    deliveredRef.current?.(result.child_agent_id);
  };
  const resumeSideChat = async (id: string) => {
    if (!connected || !sideChats.some((child) => child.agent_id === id) || sending) return;
    setSending(true);
    setError(null);
    try { await resumeAgent(id); }
    catch (failure) { if (current()) setError(failure instanceof Error ? failure.message : "Could not resume the Side Chat."); }
    finally { if (current()) setSending(false); }
  };
  return { sourceId, sourceActive, source, recipients, connected, target, setTarget: chooseTarget, recipientId, setRecipientId: chooseRecipient, recordSource, setRecordSource, sending: sending || showLaunch, error, showLaunch, setShowLaunch: dismissLaunch, launchedAgentId, send, canSteer, steer: () => send(true), onLaunched, sideChats, sideBatch, onSideCreated, closeSideBatch: () => setSideBatch(undefined), resumeSideChat };
}
