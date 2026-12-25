import type { PromptResult, SteerOutcome, SteerResult } from "../../api/client";

/** What a 202 submission reply proves (TS-03.R74/R99, TS-08.R188). `admitted`
 * means reserved for a provider turn, never consumed. `unconfirmed` is a
 * defensive case: files were sent and the reply carries no evidence for them. */
export type SubmissionDisposition =
  | "admitted" | "held" | "queued" | "quota_pending" | "released" | "failed" | "unknown" | "unconfirmed";

export type SubmissionReply = {
  disposition: SubmissionDisposition;
  /** Present only when the server recorded which turn took a Steer. */
  turn?: SteerOutcome;
};

/** Admitted to a provider turn: the reply comes at the claim, before the
 * write, so claimed and writing are as sent as submitted (TS-03.R99). */
export function admittedAttachmentDelivery(status: PromptResult["attachment_delivery"]) {
  return status === "claimed" || status === "writing" || status === "submitted";
}

export function interpretSubmissionReply(result: PromptResult | SteerResult, hasFiles = false): SubmissionReply {
  const delivery = "delivery" in result ? result.delivery : undefined;
  const receipt = result.attachment_delivery;
  const either = (value: string) => delivery === value || receipt === value;
  const turn = "outcome" in result && result.outcome ? result.outcome : undefined;
  const as = (disposition: SubmissionDisposition): SubmissionReply => ({ disposition, ...(turn && { turn }) });
  // Automatic continuation owns this input, so its unknown receipt is not an
  // uncertainty for the person to resolve (FS-01.R42).
  if (delivery === "quota_pending") return as("quota_pending");
  // A receipt being withdrawn replies `released` with its raw `withdrawing`.
  if (either("released") || receipt === "withdrawing") return as("released");
  if (either("failed")) return as("failed");
  if (either("unknown")) return as("unknown");
  if (either("held")) return as("held");
  if (either("queued")) return as("queued");
  if (hasFiles && !admittedAttachmentDelivery(receipt)) return as("unconfirmed");
  return as("admitted");
}

/** The outcomes that left the input with recovery instead of accepting it. */
export function needsRecovery({ disposition }: SubmissionReply): boolean {
  return disposition === "released" || disposition === "failed" || disposition === "unknown";
}

/** `refused` needs the server's definite answer. A lost reply, a timeout or a
 * server fault leaves the request `unresolved` and safe only for an exact retry. */
export function interpretSubmissionError(error: unknown, steer: boolean): "uncertain" | "refused" | "unresolved" {
  const { status, code, message } = (error && typeof error === "object" ? error : {}) as { status?: unknown; code?: unknown; message?: unknown };
  if (code === "delivery_uncertain") return "uncertain";
  // The existing Steer writer uses this fixed prefix for a proven refusal,
  // including failed receipt replay. The 500 status alone proves nothing.
  if (steer && status === 500 && code === "internal" &&
    typeof message === "string" && message.startsWith("The agent refused this steered message; nothing was delivered.")) return "refused";
  if (typeof message === "string" && /delivery[_ ]uncertain|may already have reached/i.test(message)) return "uncertain";
  return typeof status === "number" && status >= 400 && status < 500 && status !== 408 ? "refused" : "unresolved";
}
