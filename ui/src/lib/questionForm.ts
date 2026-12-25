import type { QuestionField, QuestionOutcome } from "../api/types";

// Client mirror of the server's question validator (TS-04.R118, TS-08.R183).
// The server stays authoritative; this only gates Submit and names fields.

/** Unsaved input: text, numbers as typed, choices, or a checkbox. */
export type QuestionValue = string | string[] | boolean;
export type QuestionValues = Record<string, QuestionValue>;

/** Starting values: supplied defaults for non-secret fields (FS-03.R125). A
 * yes/no field without a default starts unanswered (""), not false. */
export function initialValues(fields: QuestionField[]): QuestionValues {
  const values: QuestionValues = {};
  for (const field of fields) {
    const fallback: QuestionValue = field.kind === "multi" ? [] : "";
    const supplied = field.secret ? undefined : field.default;
    if (supplied === undefined) values[field.key] = fallback;
    else if (field.kind === "number" || field.kind === "integer") values[field.key] = String(supplied);
    else if (field.kind === "boolean") values[field.key] = typeof supplied === "boolean" ? supplied : fallback;
    else if (field.format === "date-time" && typeof supplied === "string") values[field.key] = localDateTime(supplied);
    else values[field.key] = supplied as QuestionValue;
  }
  return values;
}

/** An RFC 3339 instant as the zone-less local text a datetime-local input
 * displays; the same instant goes back on the wire (wireDateTime). Text the
 * input cannot show starts blank rather than submitting unseen. */
export function localDateTime(text: string): string {
  const parsed = new Date(text);
  if (Number.isNaN(parsed.getTime())) return "";
  const two = (n: number) => String(n).padStart(2, "0");
  const date = `${String(parsed.getFullYear()).padStart(4, "0")}-${two(parsed.getMonth() + 1)}-${two(parsed.getDate())}`;
  const seconds = parsed.getSeconds() ? `:${two(parsed.getSeconds())}` : "";
  return `${date}T${two(parsed.getHours())}:${two(parsed.getMinutes())}${seconds}`;
}

const EMAIL = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;

function formatError(format: QuestionField["format"], text: string): string | null {
  switch (format) {
    case "email":
      return EMAIL.test(text) ? null : "Enter an email address.";
    case "uri":
      return /^[a-z][a-z0-9+.-]*:/i.test(text) ? null : "Enter a full address, including its scheme.";
    case "date":
      return /^\d{4}-\d{2}-\d{2}$/.test(text) ? null : "Enter a date.";
    case "date-time":
      return Number.isNaN(Date.parse(text)) ? "Enter a date and time." : null;
  }
  return null;
}

/** The value sent for a datetime-local input, which carries no zone. */
function wireDateTime(text: string) {
  const parsed = new Date(text);
  return Number.isNaN(parsed.getTime()) ? text : parsed.toISOString().replace(/\.\d{3}Z$/, "Z");
}

/** Validates values and builds the answers payload. Empty optional fields are
 * omitted; errors are keyed by field. */
export function buildAnswers(fields: QuestionField[], values: QuestionValues, asynchronous = false) {
  const errors: Record<string, string> = {};
  const answers: Record<string, unknown> = {};
  for (const field of fields) {
    const value = values[field.key];
    switch (field.kind) {
      case "boolean":
        // Unanswered stays omitted; only an explicit choice is sent (FS-03.R125).
        if (typeof value === "boolean") answers[field.key] = value;
        else if (field.required) errors[field.key] = "Choose one.";
        break;
      case "multi": {
        const picks = Array.isArray(value) ? value : [];
        if (picks.length === 0) {
          if (field.required) errors[field.key] = "Choose at least one.";
          break;
        }
        if (field.min_items !== undefined && picks.length < field.min_items) errors[field.key] = `Choose at least ${field.min_items}.`;
        else if (field.max_items !== undefined && picks.length > field.max_items) errors[field.key] = `Choose at most ${field.max_items}.`;
        else answers[field.key] = picks;
        break;
      }
      case "number":
      case "integer": {
        const text = String(value ?? "").trim();
        if (text === "") {
          if (field.required) errors[field.key] = "Required.";
          break;
        }
        const number = Number(text);
        if (!Number.isFinite(number) || (field.kind === "integer" && !Number.isInteger(number))) errors[field.key] = field.kind === "integer" ? "Enter a whole number." : "Enter a number.";
        else if (field.minimum !== undefined && number < field.minimum) errors[field.key] = `Use ${field.minimum} or more.`;
        else if (field.maximum !== undefined && number > field.maximum) errors[field.key] = `Use ${field.maximum} or less.`;
        else answers[field.key] = number;
        break;
      }
      default: {
        const text = String(value ?? "");
        if (text === "" || (asynchronous && field.kind === "text" && !text.trim())) {
          if (field.required) errors[field.key] = field.kind === "single" ? "Choose one." : "Required.";
          break;
        }
        if (field.kind === "single") {
          answers[field.key] = text;
          break;
        }
        const length = [...text].length;
        const problem = field.min_length !== undefined && length < field.min_length ? `Use at least ${field.min_length} characters.`
          : field.max_length !== undefined && length > field.max_length ? `Use at most ${field.max_length} characters.`
          : formatError(field.format, field.format === "date-time" ? wireDateTime(text) : text);
        if (problem) errors[field.key] = problem;
        else answers[field.key] = field.format === "date-time" ? wireDateTime(text) : text;
      }
    }
  }
  return { answers, errors, valid: Object.keys(errors).length === 0 && (!asynchronous || Object.keys(answers).length > 0) };
}

const OUTCOME_LABELS: Record<QuestionOutcome, string> = {
  answered: "Answered",
  skipped: "Skipped",
  timed_out: "Skipped — no answer in 5 minutes",
  cancelled: "Cancelled",
  withdrawn: "Withdrawn",
  superseded: "Closed when a new turn started",
  delivery_unknown: "Delivery could not be confirmed",
};

export function outcomeLabel(outcome: string): string {
  return OUTCOME_LABELS[outcome as QuestionOutcome] ?? "Resolved";
}

/** A recorded answer for the read-only card; a secret reads Hidden (FS-03.R129). */
export function answerText(field: QuestionField, value: unknown): string {
  if (value && typeof value === "object" && !Array.isArray(value) && (value as { hidden?: unknown }).hidden === true) return "Hidden";
  const title = (v: unknown) => field.options?.find((option) => option.value === v)?.title ?? String(v);
  if (Array.isArray(value)) return value.map(title).join(", ");
  if (typeof value === "boolean") return value ? "Yes" : "No";
  return title(value);
}

/** "m:ss" remaining, never negative. */
export function remainingText(ms: number): string {
  const seconds = Math.max(0, Math.ceil(ms / 1000));
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
}
