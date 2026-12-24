import { z } from "zod";
import { useEffect, useState } from "react";

/** Re-render once the earliest future reset passes; a later snapshot replaces it. */
export function useQuotaResetWake(resets: (number | undefined)[]) {
  const [wakes, setWakes] = useState(0);
  const now = Date.now();
  const next = resets.reduce<number | undefined>((soonest, at) => (at !== undefined && at > now && (soonest === undefined || at < soonest) ? at : soonest), undefined);
  useEffect(() => {
    if (next === undefined) return;
    const timer = setTimeout(() => setWakes((n) => n + 1), Math.min(next - Date.now(), 2 ** 31 - 1));
    return () => clearTimeout(timer);
  }, [next, wakes]);
}

export const quotaStateSchema = z.object({
  episode_id: z.string().min(1),
  revision: z.number().int().nonnegative(),
  observed_at: z.string().datetime({ offset: true }),
  reset_at: z.string().datetime({ offset: true }).nullable(),
  due_at: z.string().datetime({ offset: true }).nullable(),
  continuation_state: z.enum([
    "disabled",
    "unknown_reset",
    "scheduled",
    "waiting",
    "starting",
    "cancelled",
    "needs_attention",
  ]),
  reason_code: z.string().max(64).optional(),
  progress_confirmed: z.boolean().optional(),
  // An isolated check is distinct from continuing the work; old records omit
  // the action and mean continue (TS-03.R72).
  next_action: z.enum(["continue", "check"]).optional().default("continue"),
  checks_remaining: z.number().int().min(0).max(6).optional(),
});

export type QuotaState = z.infer<typeof quotaStateSchema>;
/** The wire shape, where pre-check records may omit next_action. */
export type QuotaWireState = z.input<typeof quotaStateSchema>;

/** Malformed or partial wire data must not present a false quota interruption. */
export function decodeQuotaState(value: unknown): QuotaState | undefined {
  const result = quotaStateSchema.safeParse(value);
  return result.success ? result.data : undefined;
}

/** Format a server-authoritative RFC3339 time as local time, without a timezone label. */
export function formatQuotaTime(value: string | null | undefined): string | undefined {
  if (!value) return undefined;
  const instant = new Date(value);
  if (!Number.isFinite(instant.getTime())) return undefined;
  return new Intl.DateTimeFormat(undefined, {
    year: "numeric",
    month: "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
  }).format(instant);
}
