import { useEffect, useState, type CSSProperties } from "react";
import type { SubscriptionQuota } from "../api/types";

/** Share left at or below which the bar turns amber, then red. */
const LOW_LEFT = 25;
const CRITICAL_LEFT = 10;
/** setTimeout's largest delay; a later reset re-arms on wake. */
const MAX_TIMER_MS = 2 ** 31 - 1;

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

/**
 * The phone runtime row's quota line (FS-20.R64): the 5-hour share remaining,
 * or the Weekly share when the 5-hour value is unknown, notched every 20% and
 * with no visible numbers. Absent when neither window is known. A retained
 * value that is no longer current — the last read failed or timed out, or the
 * shown window's reset has passed before the next read — stays visibly last
 * observed (FS-09.R80/R83).
 */
export function QuotaHpBar({ value, only, label }: { value?: SubscriptionQuota; only?: "five_hour" | "weekly"; label?: string }) {
  const fiveHour = only === "weekly" ? undefined : value?.windows.five_hour;
  const weekly = only === "five_hour" ? undefined : value?.windows.weekly;
  const shown = known(fiveHour?.used_percent) ? { label: "5-hour", window: fiveHour } : known(weekly?.used_percent) ? { label: "Weekly", window: weekly } : undefined;
  const used = shown?.window?.used_percent;
  const resetAt = instant(shown?.window?.reset_at);
  const [wakes, setWakes] = useState(0);
  // Re-render once the displayed reset passes; a later snapshot replaces it.
  useEffect(() => {
    if (resetAt === undefined) return;
    const wait = resetAt - Date.now();
    if (wait <= 0) return;
    const timer = setTimeout(() => setWakes((n) => n + 1), Math.min(wait, MAX_TIMER_MS));
    return () => clearTimeout(timer);
  }, [resetAt, wakes]);
  if (!shown || !known(used)) return null;
  const left = Math.min(100, Math.max(0, 100 - used));
  const level = left <= CRITICAL_LEFT ? "critical" : left <= LOW_LEFT ? "low" : "ok";
  const failed = value?.reason_code === "read_failed" || value?.reason_code === "read_timeout";
  const stale = failed || (resetAt !== undefined && resetAt <= Date.now());
  const name = `${label ? `${label} ` : ""}${shown.label} quota ${Math.round(left)}% left${stale ? " at last check, not current" : ""}`;
  return (
    <div
      className="phone-quota-hp"
      data-level={level}
      data-stale={stale ? "true" : undefined}
      role="meter"
      aria-label={name}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(left)}
      style={{ "--ad-phone-quota-left": `${left}%` } as CSSProperties}
    >
      <span className="phone-quota-hp-fill" />
    </div>
  );
}
