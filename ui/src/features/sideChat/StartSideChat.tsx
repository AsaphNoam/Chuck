import { useId, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import type { AgentState, AnnotationBatch } from "../../api/types";
import { resumeAgent } from "../../api/client";
import { AutoGrowTextarea } from "../../components/ui";
import { createSideChat, dismissCreation, readCreation, readPreflight, type Creation, type CreationCommand, type StartRoute } from "./api";

type StartDraft = { text: string; command?: CreationCommand; publishedChild?: string };

function readDraft(key: string): StartDraft {
  try { return JSON.parse(localStorage.getItem(key) ?? "{}") as StartDraft; }
  catch { return { text: "" }; }
}

export function StartSideChat({ parent, annotation, onCreated, disabled }: {
  parent: AgentState;
  annotation?: AnnotationBatch;
  onCreated: (result: Creation, command: CreationCommand) => void;
  disabled?: boolean;
}) {
  const id = parent.agent_id;
  const dismissWarningId = useId();
  const key = `chuck:side-chat-start:${id}:${annotation ? "annotation" : "chat"}`;
  const [draft, setDraft] = useState(() => readDraft(key));
  const [route, setRoute] = useState<StartRoute | null | undefined>();
  const [startsWithStatus, setStartsWithStatus] = useState(Boolean(draft.command?.start_with_status));
  const [phase, setPhase] = useState<Creation["phase"] | undefined>(() => draft.publishedChild ? "published" : undefined);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const preflight = useQuery({ queryKey: ["side-chat-preflight", id], queryFn: () => readPreflight(id), enabled: !draft.command && !disabled, retry: false });
  const plan = preflight.data;
  const chosenRoute = route === undefined ? (plan?.native.available ? "native_fork" : null) : route;
  const save = (next: StartDraft) => {
    localStorage.setItem(key, JSON.stringify(next));
    setDraft(next);
  };
  const run = async (command: CreationCommand, send: () => Promise<Creation>) => {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      const result = await send();
      setPhase(result.phase);
      if (result.phase === "published") {
        onCreated(result, command);
        save(result.input_pending && command.annotation
          ? { text: draft.text ?? "", command, publishedChild: result.child_agent_id }
          : { text: "" });
        if (result.input_pending && command.annotation) setError(result.reason || "The Side Chat was created. Its annotation delivery is pending.");
      } else if (result.phase === "refused" || result.phase === "dismissed") {
        save({ text: draft.text ?? "" });
        setRoute(null);
        if (result.phase === "refused") setError(result.reason || "Creation was refused. Review the refreshed launch options.");
        void preflight.refetch();
      } else {
        setError(result.reason ?? "");
      }
    } catch (failure) {
      const requestError = failure as Error & { code?: string; details?: Record<string, unknown> };
      setError(failure instanceof Error ? failure.message : "The creation result could not be read.");
      if ((requestError.details?.creation_not_accepted === true || requestError.code === "remote_body_too_large") && !draft.publishedChild) {
        save({ text: draft.text ?? "" });
        setPhase(undefined);
        setRoute(null);
        void preflight.refetch();
      }
    } finally {
      setBusy(false);
    }
  };
  const submit = () => {
    if (!plan || !chosenRoute || busy || preflight.isFetching || preflight.isError || draft.command || disabled) return;
    const planId = chosenRoute === "native_fork" ? plan.native_plan_id : plan.plan_id;
    if (!planId) return;
    const command: CreationCommand = {
      command_id: crypto.randomUUID(), plan_id: planId, route: chosenRoute,
      ...(!startsWithStatus && !annotation ? { message: draft.text ?? "" } : {}),
      ...(startsWithStatus ? { start_with_status: true } : {}),
      ...(annotation ? { annotation: {
        annotations: annotation.annotations,
        overall_instruction: annotation.overall_instruction,
        omit_source_record: annotation.omit_source_record ?? false,
      } } : {}),
    };
    if (new TextEncoder().encode(JSON.stringify(command)).length > 128 * 1024) {
      setError("The first Side Chat input is too large.");
      return;
    }
    try { save({ ...draft, command }); }
    catch { setError("Chuck could not save the creation command for recovery."); return; }
    void run(command, () => createSideChat(id, command));
  };

  const command = draft.command;
  return <section className="side-chat-start" aria-label="New Side Chat">
    <strong>New Side Chat for {parent.name}</strong>
    {command ? <>
      <p role="status">{draft.publishedChild ? `Annotations are pending for ${draft.publishedChild}.` : phase === "allocating" || busy ? "Creation is pending." : phase === "uncertain" ? "Creation outcome is uncertain." : "Check the outcome of the saved creation command."}</p>
      <div className="side-chat-actions">
        <button type="button" className="ad-button-secondary" disabled={busy || disabled} onClick={() => void run(command, () => readCreation(id, command.command_id))}>Check creation</button>
        {(!phase || draft.publishedChild) && <button type="button" className="ad-button-secondary" disabled={busy || disabled} onClick={() => void run(command, () => createSideChat(id, command))}>{draft.publishedChild ? "Retry annotation delivery" : "Retry saved command"}</button>}
        {draft.publishedChild && <button type="button" className="ad-button-secondary" disabled={busy || disabled} onClick={() => {
          setBusy(true);
          setError("");
          void resumeAgent(draft.publishedChild!).catch((failure: Error) => setError(failure.message)).finally(() => setBusy(false));
        }}>Resume recipient</button>}
        {phase === "uncertain" && <button type="button" className="ad-button-danger" disabled={busy || disabled} aria-describedby={dismissWarningId} onClick={() => void run(command, () => dismissCreation(id, command.command_id))}>Dismiss uncertain creation</button>}
      </div>
      {phase === "uncertain" && <p id={dismissWarningId}>A provider session may remain after dismissal. Starting again creates a separate Side Chat.</p>}
    </> : <>
      {preflight.isPending && !disabled && <p role="status">Checking launch options…</p>}
      {preflight.isError && <p role="alert">{preflight.error.message} <button type="button" className="ad-button-secondary" onClick={() => void preflight.refetch()}>Retry</button></p>}
      {plan && <>
        <p>{plan.project} · {plan.backend} / {plan.model}{plan.effort && ` · ${plan.effort}`}</p>
        <p>Shared checkout <code>{plan.cwd}</code></p>
        <p>{plan.skip_permissions === undefined ? "Inherits the parent's permission policy." : plan.skip_permissions ? "Runs with permission prompts skipped." : "Uses the provider's normal permission prompts."} This agent can edit the same files and contact peers. Its conversation stays separate from the parent's by default.</p>
        <fieldset className="side-chat-start">
          <legend>Starting context</legend>
          <label><input type="radio" checked={chosenRoute === "native_fork"} disabled={!plan.native.available || busy || disabled} onChange={() => setRoute("native_fork")} /> Start from verified completed point</label>
          {plan.native.reason && <small>{plan.native.reason}</small>}
          <label><input type="radio" checked={chosenRoute === "transcript"} disabled={!plan.transcript.available || busy || disabled} onChange={() => setRoute("transcript")} /> Start from transcript</label>
          <small>{plan.transcript.reason || "Uses bounded available history. Native context may be missing."}</small>
        </fieldset>
        {!annotation && <label><input type="checkbox" checked={startsWithStatus} disabled={disabled || busy} onChange={(event) => setStartsWithStatus(event.target.checked)} /> Start with current status</label>}
        {!annotation && !startsWithStatus && <label className="side-chat-start">Question or task
          <AutoGrowTextarea rows={3} value={draft.text ?? ""} disabled={disabled || busy} onChange={(event) => {
            try { save({ text: event.target.value }); }
            catch { setDraft({ text: event.target.value }); setError("This draft could not be saved in the browser."); }
          }} />
        </label>}
        <button type="button" className="ad-button-primary" disabled={disabled || busy || preflight.isFetching || preflight.isError || !chosenRoute || !(chosenRoute === "native_fork" ? plan.native.available : plan.transcript.available) || !(annotation || startsWithStatus || draft.text?.trim())} onClick={submit}>{annotation ? "Create and send annotations" : "Create Side Chat"}</button>
      </>}
    </>}
    {error && <p className="form-error" role="alert">{error}</p>}
  </section>;
}
