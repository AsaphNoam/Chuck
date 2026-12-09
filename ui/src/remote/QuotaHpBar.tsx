import { useEffect, useState, type CSSProperties } from "react";
import type { SubscriptionQuota } from "../api/types";

/** Share left at or below which the bar turns amber, then red. */
const LOW_LEFT = 25;
const CRITICAL_LEFT = 10;
/** setTimeout's largest delay; a later reset re-arms on wake. */
const MAX_TIMER_MS = 2 ** 31 - 1;

export type QuotaWindowKey = "five_hour" | "weekly";
export const QUOTA_WINDOW_LABEL: Record<QuotaWindowKey, string> = { five_hour: "5-hour", weekly: "Weekly" };

/** Parse an RFC3339 instant to epoch ms, or undefined when absent or invalid. */
function instant(value?: string): number | undefined {
  if (!value) return undefined;
  const ms = new Date(value).getTime();
  return Number.isFinite(ms) ? ms : undefined;
}

/** A window's used percentage when it is a usable number. */
function known(used?: number): used is number {
  return used !== undefined && Number.isFinite(used);
}

export interface QuotaWindowView {
  /** Share remaining, 0–100. */
  left: number;
  level: "ok" | "low" | "critical";
  /** Retained but no longer current (FS-09.R80/R83). */
  stale: boolean;
  resetAt?: number;
}

/**
 * One window's remaining share, colour level and staleness, or undefined when
 * its used percentage is unknown. A value is stale when the last read failed or
 * timed out, or the window's reset has passed before the next read.
 */
export function quotaWindowView(value: SubscriptionQuota | undefined, key: QuotaWindowKey): QuotaWindowView | undefined {
  const window = value?.windows[key];
  if (!window || !known(window.used_percent)) return undefined;
  const left = Math.min(100, Math.max(0, 100 - window.used_percent));
  const resetAt = instant(window.reset_at);
  const failed = value?.reason_code === "read_failed" || value?.reason_code === "read_timeout";
  return {
    left,
    level: left <= CRITICAL_LEFT ? "critical" : left <= LOW_LEFT ? "low" : "ok",
    stale: failed || (resetAt !== undefined && resetAt <= Date.now()),
    resetAt,
  };
}

/** Re-render once the earliest future reset passes; a later snapshot replaces it. */
export function useQuotaResetWake(resets: (number | undefined)[]) {
  const [wakes, setWakes] = useState(0);
  const now = Date.now();
  const next = resets.reduce<number | undefined>((soonest, at) => (at !== undefined && at > now && (soonest === undefined || at < soonest) ? at : soonest), undefined);
  useEffect(() => {
    if (next === undefined) return;
    const timer = setTimeout(() => setWakes((n) => n + 1), Math.min(next - Date.now(), MAX_TIMER_MS));
    return () => clearTimeout(timer);
  }, [next, wakes]);
}

/**
 * The phone runtime row's quota line (FS-20.R64): the 5-hour share remaining,
 * or the Weekly share when the 5-hour value is unknown, notched every 20% and
 * with no visible numbers. Absent when neither window is known. A retained
 * value that is no longer current stays visibly last observed (FS-09.R80/R83).
 */
export function QuotaHpBar({ value }: { value?: SubscriptionQuota }) {
  const fiveHour = quotaWindowView(value, "five_hour");
  const key: QuotaWindowKey = fiveHour ? "five_hour" : "weekly";
  const shown = fiveHour ?? quotaWindowView(value, "weekly");
  useQuotaResetWake([shown?.resetAt]);
  if (!shown) return null;
  const name = `${QUOTA_WINDOW_LABEL[key]} quota ${Math.round(shown.left)}% left${shown.stale ? " at last check, not current" : ""}`;
  return (
    <div
      className="phone-quota-hp"
      data-level={shown.level}
      data-stale={shown.stale ? "true" : undefined}
      role="meter"
      aria-label={name}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(shown.left)}
      style={{ "--ad-phone-quota-left": `${shown.left}%` } as CSSProperties}
    >
      <span className="phone-quota-hp-fill" />
    </div>
  );
}
