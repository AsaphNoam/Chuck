import { useEffect, useId, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import type { AgentState, AnnotationBatch } from "../../api/types";
import { resumeAgent } from "../../api/client";
import { AutoGrowTextarea } from "../../components/ui";
import { SideChatIcon } from "../../components/ui/icons";
import { createSideChat, dismissCreation, readCreation, readPreflight, type Creation, type CreationCommand } from "./api";

type StartDraft = { text: string; command?: CreationCommand; publishedChild?: string };

const STATUS_QUESTION = "What’s the current status?";

function readDraft(key: string): StartDraft {
  try { return JSON.parse(localStorage.getItem(key) ?? "{}") as StartDraft; }
  catch { return { text: "" }; }
}

export function StartSideChat({ parent, annotation, onCreated, disabled, phone }: {
  parent: AgentState;
  annotation?: AnnotationBatch;
  onCreated: (result: Creation, command: CreationCommand) => void;
  disabled?: boolean;
  phone?: boolean;
}) {
  const id = parent.agent_id;
  const dismissWarningId = useId();
  const key = `chuck:side-chat-start:${id}:${annotation ? "annotation" : "chat"}`;
  const [draft, setDraft] = useState(() => readDraft(key));
  const [phase, setPhase] = useState<Creation["phase"] | undefined>(() => draft.publishedChild ? "published" : undefined);
  const [unknown, setUnknown] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const command = draft.command;
  const text = draft.text ?? "";
  const preflight = useQuery({ queryKey: ["side-chat-preflight", id], queryFn: () => readPreflight(id), enabled: !command && !disabled, retry: false, staleTime: 0, refetchOnMount: "always" });
  const plan = preflight.data;
  const save = (next: StartDraft) => {
    localStorage.setItem(key, JSON.stringify(next));
    setDraft(next);
  };
  const run = async (sent: CreationCommand, send: () => Promise<Creation>) => {
    if (busy) return;
    setBusy(true);
    setError("");
    setUnknown(false);
    try {
      const result = await send();
      setPhase(result.phase);
      if (result.phase === "published") {
        onCreated(result, sent);
        save(result.input_pending && sent.annotation ? { text, command: sent, publishedChild: result.child_agent_id } : { text: "" });
        if (result.input_pending && sent.annotation) setError(result.reason || "The side chat was created. Its annotations have not been delivered yet.");
      } else if (result.phase === "refused" || result.phase === "dismissed") {
        save({ text });
        if (result.phase === "refused") setError(result.reason || "The side chat could not start.");
        void preflight.refetch();
      } else {
        setError(result.reason ?? "");
      }
    } catch (failure) {
      const refusal = failure as Error & { status?: number; code?: string; details?: Record<string, unknown> };
      setError(failure instanceof Error ? failure.message : "Chuck could not check this side chat.");
      if ((refusal.details?.creation_not_accepted === true || refusal.code === "remote_body_too_large") && !draft.publishedChild) {
        save({ text });
        setPhase(undefined);
        void preflight.refetch();
      } else if (refusal.status === 404 && !draft.publishedChild) {
        setUnknown(true);
        setError("");
      }
    } finally {
      setBusy(false);
    }
  };
  const check = (saved: CreationCommand) => run(saved, () => readCreation(id, saved.command_id));

  // Look up a start left over from an earlier visit, and follow one still in
  // progress. Both only read; sending again stays the person's choice (FS-25.R2/R16).
  const checked = useRef(false);
  useEffect(() => {
    if (!command || disabled || busy || draft.publishedChild) return;
    if (!checked.current) {
      checked.current = true;
      void check(command);
      return;
    }
    if (phase !== "allocating" || error) return;
    const timer = window.setTimeout(() => void check(command), 2_000);
    return () => window.clearTimeout(timer);
  }, [command, disabled, busy, phase, error]); // eslint-disable-line react-hooks/exhaustive-deps

  const ready = Boolean(plan?.available) && !preflight.isFetching && !preflight.isError && !command && !busy && !disabled;
  const submit = (message: string) => {
    if (!ready || !plan || !(annotation || message.trim())) return;
    const next: CreationCommand = {
      command_id: crypto.randomUUID(), plan_id: plan.plan_id,
      ...(annotation ? { annotation: {
        annotations: annotation.annotations,
        overall_instruction: annotation.overall_instruction,
        omit_source_record: annotation.omit_source_record ?? false,
      } } : { message }),
    };
    if (new TextEncoder().encode(JSON.stringify(next)).length > 128 * 1024) {
      setError("The first message is too large.");
      return;
    }
    try { save({ text: message || text, command: next }); }
    catch { setError("Chuck could not save this message for recovery."); return; }
    checked.current = true;
    void run(next, () => createSideChat(id, next));
  };

  const details = plan && <p className="side-chat-fine">
    Uses {[plan.backend, plan.model].filter(Boolean).join(" ")}{plan.effort && ` at ${plan.effort} effort`}, same as {parent.name}. Works in <span title={plan.cwd}>the same folder</span>, can edit files and message other agents. {plan.skip_permissions ? "Runs without asking for permission." : `Asks for permission when ${parent.name} would.`}
  </p>;
  const problem = <>
    {preflight.isError && !command && <p className="form-error" role="alert">{preflight.error.message} <button type="button" className="ad-button-secondary" onClick={() => void preflight.refetch()}>Retry</button></p>}
    {plan && !plan.available && !command && <p className="form-error" role="alert">{plan.reason || "A side chat can't start from this agent right now."}</p>}
    {error && <p className="form-error" role="alert">{error}</p>}
  </>;

  if (command) {
    const uncertain = phase === "uncertain";
    const waiting = busy || (phase === "allocating" && !error);
    return <section className="side-chat-start side-chat-recovery" aria-label="New side chat">
      {command.message && <blockquote>{command.message}</blockquote>}
      <p role="status">{draft.publishedChild ? "The side chat started, but your annotations have not reached it."
        : waiting ? "Starting the side chat…"
        : uncertain ? "Chuck can't tell whether this side chat started."
        : unknown ? "This message didn't reach Chuck." : "Chuck hasn't confirmed this side chat yet."}</p>
      {uncertain && <p id={dismissWarningId}>If you dismiss it, a leftover provider session may remain. Starting again creates a separate side chat.</p>}
      {!waiting && <div className="side-chat-actions">
        {draft.publishedChild || unknown
          ? <button type="button" className="ad-button-primary" disabled={disabled} onClick={() => void run(command, () => createSideChat(id, command))}>Send again</button>
          : <button type="button" className="ad-button-secondary" disabled={disabled} onClick={() => void check(command)}>Check again</button>}
        {draft.publishedChild && <button type="button" className="ad-button-secondary" disabled={disabled} onClick={() => {
          setBusy(true);
          setError("");
          void resumeAgent(draft.publishedChild!).catch((failure: Error) => setError(failure.message)).finally(() => setBusy(false));
        }}>Resume side chat</button>}
        {uncertain && <button type="button" className="ad-button-danger" disabled={disabled} aria-describedby={dismissWarningId} onClick={() => void run(command, () => dismissCreation(id, command.command_id))}>Dismiss</button>}
      </div>}
      {problem}
    </section>;
  }

  if (annotation) {
    return <section className="side-chat-start" aria-label="New side chat">
      {problem}
      {details}
      <button type="button" className="ad-button-primary" disabled={!ready} onClick={() => submit("")}>Start and send annotations</button>
    </section>;
  }

  return <section className="side-chat-start" aria-label="New side chat">
    <div className="side-chat-hello">
      <SideChatIcon />
      <h2>Ask about this work without interrupting it</h2>
      <p>A side chat starts from what {parent.name} has done so far, then goes its own way. Nothing you say here appears in the main chat.</p>
      {!text.trim() && <button type="button" className="side-chat-suggestion" disabled={!ready} onClick={() => submit(STATUS_QUESTION)}>{STATUS_QUESTION}</button>}
    </div>
    <div className="side-chat-foot">
      {problem}
      <form className="side-chat-composer" onSubmit={(event) => { event.preventDefault(); submit(text); }}>
        <AutoGrowTextarea rows={2} maxHeight="40vh" autoFocus={!phone} aria-label="First message" placeholder="Ask a question or give it a task…" value={text} disabled={disabled}
          onChange={(event) => {
            const next = { text: event.target.value };
            try { save(next); }
            catch { setDraft(next); setError("This draft could not be saved in the browser."); }
          }}
          onKeyDown={(event) => {
            if (phone || event.key !== "Enter" || event.shiftKey || event.nativeEvent.isComposing) return;
            event.preventDefault();
            submit(text);
          }} />
        <button type="submit" className="ad-button-primary" disabled={!ready || !text.trim()}>Start</button>
      </form>
      {details}
    </div>
  </section>;
}
