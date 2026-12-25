import { useEffect, useId, useRef, useState, type FormEvent, type KeyboardEvent, type MouseEvent } from "react";
import { answerQuestion } from "../../../api/questions";
import type { QuestionField, QuestionRequest, TranscriptEvent } from "../../../api/types";
import { answerText, buildAnswers, initialValues, outcomeLabel, remainingText, type QuestionValue, type QuestionValues } from "../../../lib/questionForm";

// One question card for desktop and phone (TS-08.R183). Unsaved input lives in
// memory keyed by question id, survives a remount and is dropped on resolution;
// it never reaches drafts or storage.
const unsaved = new Map<string, QuestionValues>();

const INPUT_TYPES: Record<string, string> = { email: "email", uri: "url", date: "date", "date-time": "datetime-local" };

export type QuestionOutcomeRead = "reading" | "failed" | "read";
export type QuestionConflictRead = {
  status: QuestionOutcomeRead | undefined;
  setStatus: (status: QuestionOutcomeRead) => void;
};

/** Each shell supplies its own conversation state (TS-08.R190): this card reads
 *  no store and no transcript. */
export function QuestionCard({ agentId, event, live, disabled, onResolved, onConflict, conflictRead }: {
  agentId: string;
  event: TranscriptEvent;
  /** Question ids the runtime still holds; undefined while that is unknown,
   *  which leaves an unresolved question pending. */
  live: string[] | undefined;
  disabled: boolean;
  /** This device's answer or skip was accepted. */
  onResolved: (questionId: string, outcome: string, answers?: Record<string, unknown>) => void;
  /** Another device or the timer settled it first: read what happened. */
  onConflict: () => void | Promise<void>;
  /** A shell can retain the outcome read across card remounts. */
  conflictRead?: QuestionConflictRead;
}) {
  const question = event as unknown as QuestionRequest & { resolved?: string; answers?: Record<string, unknown> };
  const id = question.question_id;
  const fields = questionFields(question);
  // This device's own answer shows at once, before any refetch lands. It names
  // its question, so a late reply never settles another one shown here.
  const [ownResult, setOwnResult] = useState<{ id: string; outcome: string; answers?: Record<string, unknown> }>();
  const settled = ownResult?.id === id ? ownResult : undefined;
  // A request the runtime no longer holds, with no recorded end, was cancelled
  // by a restart or stop (TS-03.R97).
  const resolved = question.resolved ?? settled?.outcome ?? (live && !live.includes(id) ? "cancelled" : undefined);
  if (resolved) return <ResolvedQuestion event={event} outcome={resolved} answers={question.answers ?? settled?.answers} />;
  return <PendingQuestion key={id} agentId={agentId} question={question} fields={fields} offline={disabled} onConflict={onConflict} conflictRead={conflictRead}
    onResolved={(outcome, answers) => {
      setOwnResult({ id, outcome, answers });
      onResolved(id, outcome, answers);
    }} />;
}

/** The read-only card, which needs no answer path. Drawing it drops the unsaved
 *  input for its question. */
export function ResolvedQuestion({ event, outcome, answers: recorded }: { event: TranscriptEvent; outcome: string; answers?: Record<string, unknown> }) {
  const question = event as unknown as QuestionRequest & { answers?: Record<string, unknown> };
  unsaved.delete(question.question_id);
  const answers = recorded ?? question.answers ?? {};
  const fields = questionFields(question);
  const shown = fields.filter((field) => answers[field.key] !== undefined);
  return (
    <article className="question-card resolved" data-ui="question-card" data-state={outcome === "answered" ? "answered" : outcome === "skipped" ? "skipped" : outcome === "timed_out" ? "timed-out" : outcome === "withdrawn" ? "withdrawn" : "cancelled"}>
      <p data-slot="message">{question.message}</p>
      <span className="permission-chip" data-slot="resolution">{outcomeLabel(outcome)}</span>
      {outcome === "answered" && shown.length > 0 && (
        <dl data-slot="answers">
          {shown.map((field) => (
            <div key={field.key}>
              <dt>{field.title || field.key}</dt>
              <dd>{answerText(field, answers[field.key])}</dd>
            </div>
          ))}
        </dl>
      )}
    </article>
  );
}

function PendingQuestion({ agentId, question, fields, onResolved, onConflict, offline, conflictRead }: {
  agentId: string;
  question: QuestionRequest;
  fields: QuestionField[];
  offline: boolean;
  onResolved: (outcome: string, answers?: Record<string, unknown>) => void;
  onConflict: () => void | Promise<void>;
  conflictRead?: QuestionConflictRead;
}) {
  const id = question.question_id;
  const asynchronous = question.delivery === "async";
  const mode = question.answer_mode;
  const ready = !asynchronous || Boolean(mode);
  const [values, setValues] = useState<QuestionValues>(() => unsaved.get(id) ?? initialValues(fields));
  const [touched, setTouched] = useState<Record<string, boolean>>({});
  const [serverErrors, setServerErrors] = useState<Record<string, string>>({});
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [localOutcomeRead, setLocalOutcomeRead] = useState<QuestionOutcomeRead>();
  const outcomeRead = conflictRead ? conflictRead.status : localOutcomeRead;
  const setOutcomeRead = conflictRead?.setStatus ?? setLocalOutcomeRead;
  const remaining = useRemaining(asynchronous ? undefined : question.expires_at);
  const { answers, errors, valid } = buildAnswers(fields, values, asynchronous);
  const formId = useId();
  const pressedSubmit = useRef<HTMLButtonElement | null>(null);

  const update = (key: string, value: QuestionValue) => {
    const next = { ...values, [key]: value };
    unsaved.set(id, next);
    setValues(next);
    setTouched((current) => ({ ...current, [key]: true }));
    setServerErrors(({ [key]: _drop, ...rest }) => rest);
  };

  const readOutcome = async () => {
    setOutcomeRead("reading");
    try {
      await onConflict();
      setOutcomeRead("read");
    } catch {
      setOutcomeRead("failed");
    }
  };

  const send = async (action: "answer" | "skip") => {
    if (busy || offline || question.claimed || outcomeRead || (action === "answer" && (!ready || !valid))) return;
    setBusy(true);
    setError(null);
    try {
      const result = await answerQuestion(agentId, action === "answer" ? { question_id: id, action, answers, answer_mode: mode } : { question_id: id, action });
      unsaved.delete(id);
      onResolved(result.outcome, action === "answer" ? recordedAnswers(fields, answers) : undefined);
    } catch (err) {
      const failure = err as Error & { status?: number; details?: { field?: string; outcome?: string } };
      if (failure.status === 422 && failure.details?.field) {
        const field = failure.details.field;
        if (fields.some((item) => item.key === field)) {
          setServerErrors((current) => ({ ...current, [field]: failure.message.replace(`${field}: `, "") }));
          setTouched((current) => ({ ...current, [field]: true }));
        } else {
          setError(failure.message);
        }
      } else if (asynchronous) {
        if (failure.details?.outcome) {
          unsaved.delete(id);
          onResolved(failure.details.outcome);
        } else {
          setError(failure.status === 409 ? failure.message : "Check the question before trying again. Chuck could not confirm this submission.");
        }
        try {
          await onConflict();
        } catch {
          setError("Could not refresh this question. Check the connection and reload the chat.");
        }
      } else if (failure.status === 409) {
        unsaved.delete(id);
        await readOutcome();
      } else {
        setError("Your answer was not sent. Check the connection, then try again.");
      }
    } finally {
      setBusy(false);
    }
  };

  const submit = (event: FormEvent) => {
    event.preventDefault();
    void send("answer");
  };
  const guardSubmitClick = (event: MouseEvent<HTMLButtonElement>) => {
    const pressed = pressedSubmit.current;
    pressedSubmit.current = null;
    const native = event.nativeEvent;
    const pointerClick = event.detail > 0 || ("pointerType" in native && Boolean(native.pointerType));
    // A touch release can synthesize a click on the replacement button.
    // Require that this button received the press before letting it submit.
    if (asynchronous && pointerClick && pressed !== event.currentTarget) event.preventDefault();
  };
  const onKeyDown = (event: KeyboardEvent<HTMLFormElement>) => {
    if (asynchronous && event.key === "Enter" && event.repeat) {
      event.preventDefault();
      return;
    }
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
      event.preventDefault();
      void send("answer");
    }
  };

  if (outcomeRead) {
    return (
      <article className="question-card" data-ui="question-card" data-state={outcomeRead === "failed" ? "error" : "closed"}>
        <p data-slot="message">{question.message}</p>
        {outcomeRead === "failed"
          ? <p className="permission-error" data-slot="error" role="alert">This question is no longer waiting for an answer. Could not load the outcome.</p>
          : <p role="status">{outcomeRead === "reading" ? "Loading the outcome…" : "This question is no longer waiting for an answer."}</p>}
        <div data-slot="actions">
          <button type="button" className="ad-button-secondary" disabled={offline || outcomeRead === "reading"} onClick={() => void readOutcome()}>Refresh outcome</button>
        </div>
      </article>
    );
  }

  return (
    <article className="question-card" data-ui="question-card" data-state={error ? "error" : busy ? "submitting" : "pending"} aria-labelledby={`${formId}-message`}>
      <span className="permission-symbol" aria-hidden="true">?</span>
      <strong data-slot="title">Question</strong>
      <p data-slot="message" id={`${formId}-message`}>{question.message}</p>
      {!asynchronous ? <p data-slot="timer">
        {remaining > 0 ? <>Skips in <time>{remainingText(remaining)}</time> if unanswered</> : "Skipping…"}
        <span className="ad-visually-hidden" aria-live="polite">{remaining > 0 && remaining <= 60_000 ? "One minute left to answer." : ""}</span>
      </p> : <>
        {mode === "steer" && <p data-slot="timer">Agent keeps working</p>}
        {!mode && <p data-slot="timer" role="status">{question.claimed ? "Checking answer delivery…" : "Checking answer availability…"}</p>}
        <p data-slot="timer">Sending closes this card and leaves unanswered items out.</p>
      </>}
      <form data-slot="fields" onSubmit={submit} onKeyDown={onKeyDown} noValidate>
        {fields.map((field) => (
          <QuestionFieldInput
            key={field.key}
            field={field}
            value={values[field.key]}
            error={serverErrors[field.key] ?? (touched[field.key] ? errors[field.key] : undefined)}
            disabled={busy}
            onChange={(value) => update(field.key, value)}
            formId={formId}
          />
        ))}
        {error && <p className="permission-error" data-slot="error" role="alert">{error}</p>}
        {/* The primary Submit sits last, after the safer Skip (FS-12.R61). */}
        <div data-slot="actions">
          <button type="button" className="ad-button-secondary" disabled={busy || offline || question.claimed} onClick={() => void send("skip")}>Skip</button>
          {/* A mode change replaces the activation target while preserving the form. */}
          <button key={mode ?? "submit"} type="submit" className="ad-button-primary" disabled={busy || offline || !ready || !valid}
            onPointerDown={(event) => { if (event.isPrimary !== false) pressedSubmit.current = event.currentTarget; }}
            onPointerCancel={() => { pressedSubmit.current = null; }}
            onClick={guardSubmitClick}>
            {mode === "follow_up" ? "Answer and start follow-up" : asynchronous ? "Send answer" : "Submit"}
          </button>
        </div>
      </form>
    </article>
  );
}

function QuestionFieldInput({ field, value, error, disabled, onChange, formId }: {
  field: QuestionField; value: QuestionValue | undefined; error?: string; disabled: boolean; onChange: (value: QuestionValue) => void; formId: string;
}) {
  const inputId = `${formId}-${field.key}`;
  const hintId = `${inputId}-hint`;
  const errorId = `${inputId}-error`;
  const describedBy = [field.description ? hintId : "", error ? errorId : ""].filter(Boolean).join(" ") || undefined;
  const label = field.title || field.key;
  const legend = (
    <legend>
      {label}
      {field.required && <span data-slot="required"> (required)</span>}
    </legend>
  );
  let control;
  if (field.kind === "single" || field.kind === "multi") {
    const picks = Array.isArray(value) ? value : [];
    control = (field.options ?? []).map((option) => {
      const checked = field.kind === "single" ? value === option.value : picks.includes(option.value);
      return (
        <label key={option.value} data-slot="option">
          <input
            type={field.kind === "single" ? "radio" : "checkbox"}
            name={inputId}
            value={option.value}
            checked={checked}
            disabled={disabled}
            aria-describedby={describedBy}
            onChange={() => onChange(field.kind === "single" ? option.value : checked ? picks.filter((v) => v !== option.value) : [...picks, option.value])}
          />
          <span>
            <span data-slot="option-title">{option.title}</span>
            {option.description && <span data-slot="option-description">{option.description}</span>}
          </span>
        </label>
      );
    });
  } else if (field.kind === "boolean") {
    // Yes and No are explicit choices; an optional field can stay unanswered,
    // which a checkbox cannot express (FS-03.R125).
    const choices: Array<[QuestionValue, string]> = [[true, "Yes"], [false, "No"], ...(field.required ? [] : [["", "No answer"] as [QuestionValue, string]])];
    control = choices.map(([choice, text]) => (
      <label key={text} data-slot="option">
        <input
          type="radio"
          name={inputId}
          checked={choice === "" ? typeof value !== "boolean" : value === choice}
          disabled={disabled}
          aria-describedby={describedBy}
          onChange={() => onChange(choice)}
        />
        <span>{text}</span>
      </label>
    ));
  } else {
    const numeric = field.kind === "number" || field.kind === "integer";
    control = (
      <input
        id={inputId}
        type={field.secret ? "password" : numeric ? "number" : INPUT_TYPES[field.format ?? ""] ?? "text"}
        autoComplete={field.secret ? "off" : undefined}
        inputMode={numeric ? (field.kind === "integer" ? "numeric" : "decimal") : undefined}
        step={field.kind === "integer" ? 1 : numeric ? "any" : undefined}
        min={field.minimum}
        max={field.maximum}
        maxLength={field.max_length}
        value={typeof value === "string" ? value : ""}
        disabled={disabled}
        aria-invalid={error ? true : undefined}
        aria-describedby={describedBy}
        aria-label={label}
        onChange={(event) => onChange(event.target.value)}
      />
    );
  }
  return (
    <fieldset data-slot="field" data-state={error ? "error" : undefined}>
      {legend}
      {field.description && <p data-slot="hint" id={hintId}>{field.description}</p>}
      {control}
      {error && <p data-slot="error" id={errorId}>{error}</p>}
    </fieldset>
  );
}

/** The submitted values as the journal records them: secrets hidden. */
function recordedAnswers(fields: QuestionField[], answers: Record<string, unknown>) {
  const out: Record<string, unknown> = {};
  for (const field of fields) {
    if (answers[field.key] === undefined) continue;
    out[field.key] = field.secret ? { hidden: true } : answers[field.key];
  }
  return out;
}

/** Milliseconds left before the server deadline; the server stays authoritative. */
function useRemaining(expiresAt?: string) {
  const deadline = expiresAt ? Date.parse(expiresAt) : NaN;
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (Number.isNaN(deadline)) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [deadline]);
  return Number.isNaN(deadline) ? Infinity : deadline - now;
}

function questionFields(question: QuestionRequest): QuestionField[] {
  const fields = question.fields ?? [];
  if (question.delivery !== "async") return fields;
  return fields.filter((field) => !field.note_for).flatMap((field) => [
    field,
    ...fields.filter((note) => note.note_for === field.key).map((note) => ({
      ...note, title: `Note for ${field.title || field.key}`,
    })),
  ]);
}
