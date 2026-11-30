import type { CSSProperties } from "react";
import type { SubscriptionQuota } from "../api/types";

/** Share left at or below which the bar turns amber, then red. */
const LOW_LEFT = 25;
const CRITICAL_LEFT = 10;

/**
 * The phone runtime row's 5-hour quota health bar (FS-20.R64): the share
 * remaining, with no visible numbers. Absent when the 5-hour value is unknown.
 */
export function QuotaHpBar({ value }: { value?: SubscriptionQuota }) {
  const used = value?.windows.five_hour.used_percent;
  if (used === undefined || !Number.isFinite(used)) return null;
  const left = Math.min(100, Math.max(0, 100 - used));
  const level = left <= CRITICAL_LEFT ? "critical" : left <= LOW_LEFT ? "low" : "ok";
  return (
    <div
      className="phone-quota-hp"
      data-level={level}
      role="meter"
      aria-label={`5-hour quota ${Math.round(left)}% left`}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(left)}
      style={{ "--ad-phone-quota-left": `${left}%` } as CSSProperties}
    >
      <span className="phone-quota-hp-fill" />
    </div>
  );
}
