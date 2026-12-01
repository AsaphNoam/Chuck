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

/**
 * The phone runtime row's 5-hour quota health bar (FS-20.R64): the share
 * remaining, with no visible numbers. Absent when the 5-hour value is unknown.
 * A retained value that is no longer current — the last read failed or timed
 * out, or its 5-hour reset has passed before the next read — stays visibly
 * last observed (FS-09.R80/R83).
 */
export function QuotaHpBar({ value }: { value?: SubscriptionQuota }) {
  const used = value?.windows.five_hour.used_percent;
  const resetAt = instant(value?.windows.five_hour.reset_at);
  const [wakes, setWakes] = useState(0);
  // Re-render once the displayed reset passes; a later snapshot replaces it.
  useEffect(() => {
    if (resetAt === undefined) return;
    const wait = resetAt - Date.now();
    if (wait <= 0) return;
    const timer = setTimeout(() => setWakes((n) => n + 1), Math.min(wait, MAX_TIMER_MS));
    return () => clearTimeout(timer);
  }, [resetAt, wakes]);
  if (used === undefined || !Number.isFinite(used)) return null;
  const left = Math.min(100, Math.max(0, 100 - used));
  const level = left <= CRITICAL_LEFT ? "critical" : left <= LOW_LEFT ? "low" : "ok";
  const failed = value?.reason_code === "read_failed" || value?.reason_code === "read_timeout";
  const stale = failed || (resetAt !== undefined && resetAt <= Date.now());
  const name = `5-hour quota ${Math.round(left)}% left${stale ? " at last check, not current" : ""}`;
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
