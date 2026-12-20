import type { CSSProperties } from "react";
import type { SubscriptionQuota } from "../api/types";
import { useQuotaResetWake } from "../lib/quota";
import { QUOTA_WINDOW_LABEL, quotaWindowView, ResetCountdown, type QuotaWindowKey } from "../lib/quotaWindow";

/**
 * The phone runtime row's quota line (FS-20.R64): the 5-hour share remaining,
 * or the Weekly share when the 5-hour value is unknown, as a hairline in four
 * quarters followed by the time until that window resets. Absent when neither
 * window is known. A retained value that is no longer current stays visibly
 * last observed (FS-09.R80/R83).
 */
export function QuotaHpBar({ value }: { value?: SubscriptionQuota }) {
  const fiveHour = quotaWindowView(value, "five_hour");
  const key: QuotaWindowKey = fiveHour ? "five_hour" : "weekly";
  const shown = fiveHour ?? quotaWindowView(value, "weekly");
  useQuotaResetWake([shown?.resetAt]);
  if (!shown) return null;
  const group = value?.model_group;
  const name = `${group ? `${group.label} ` : ""}${QUOTA_WINDOW_LABEL[key]} quota ${Math.round(shown.left)}% left${shown.stale ? " at last check, not current" : ""}`;
  return (
    <div className="phone-quota-hp-group">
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
      <ResetCountdown at={shown.resetAt} className="phone-quota-hp-reset" />
    </div>
  );
}
