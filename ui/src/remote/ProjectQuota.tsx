import { useEffect, useState } from "react";
import type { AgentState, SubscriptionQuota } from "../api/types";
import { QUOTA_WINDOW_LABEL, quotaWindowView, useQuotaResetWake, type QuotaWindowKey, type QuotaWindowView } from "./QuotaHpBar";

/** Outer ring 5-hour, inner ring Weekly (FS-20.R66); gaps in degrees. */
const RINGS: { key: QuotaWindowKey; radius: number; gap: number }[] = [
  { key: "five_hour", radius: 16, gap: 8 },
  { key: "weekly", radius: 11.5, gap: 10 },
];
const SIZE = 40;
const SEGMENTS = 4;
const MINUTE_MS = 60_000;

/**
 * One snapshot per backend with a running agent, the most recently checked
 * when several agents share it; backends with no known window are omitted
 * (FS-20.R66).
 */
export function activeProviderQuotas(agents: Iterable<AgentState>): { backend: string; quota: SubscriptionQuota }[] {
  const byBackend = new Map<string, SubscriptionQuota>();
  for (const agent of agents) {
    const quota = agent.subscription_quota;
    if (!agent.running || !quota) continue;
    if (RINGS.every(({ key }) => !quotaWindowView(quota, key))) continue;
    const previous = byBackend.get(agent.backend);
    const checked = quota.checked_at ? Date.parse(quota.checked_at) : 0;
    const previousChecked = previous?.checked_at ? Date.parse(previous.checked_at) : 0;
    if (!previous || checked > previousChecked) byBackend.set(agent.backend, quota);
  }
  return [...byBackend].sort(([a], [b]) => a.localeCompare(b)).map(([backend, quota]) => ({ backend, quota }));
}

/** Time until a reset as its two largest units: `3d 5h`, `2h 14m` or `45m`, rounded up to the minute. */
export function formatResetCountdown(ms: number): string {
  const minutes = Math.max(1, Math.ceil(ms / MINUTE_MS));
  const days = Math.floor(minutes / 1440);
  const hours = Math.floor((minutes % 1440) / 60);
  const mins = minutes % 60;
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${mins}m`;
  return `${mins}m`;
}

/** A clockwise arc from the top, in degrees. */
function arc(radius: number, from: number, to: number): string {
  const point = (deg: number) => {
    const rad = ((deg - 90) * Math.PI) / 180;
    return `${(SIZE / 2 + radius * Math.cos(rad)).toFixed(3)} ${(SIZE / 2 + radius * Math.sin(rad)).toFixed(3)}`;
  };
  return `M ${point(from)} A ${radius} ${radius} 0 0 1 ${point(to)}`;
}

/** One hairline ring of four quarter segments, filled clockwise to the share left. */
function Ring({ backend, windowKey, radius, gap, view }: { backend: string; windowKey: QuotaWindowKey; radius: number; gap: number; view: QuotaWindowView }) {
  const span = 360 / SEGMENTS - gap;
  const left = Math.round(view.left);
  return (
    <g
      className="phone-quota-ring"
      data-level={view.level}
      data-stale={view.stale ? "true" : undefined}
      role="meter"
      aria-label={`${backend} ${QUOTA_WINDOW_LABEL[windowKey]} quota ${left}% left${view.stale ? " at last check, not current" : ""}`}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={left}
    >
      {Array.from({ length: SEGMENTS }, (_, i) => {
        const start = i * (360 / SEGMENTS) + gap / 2;
        const share = Math.min(1, Math.max(0, (view.left - i * (100 / SEGMENTS)) / (100 / SEGMENTS)));
        const end = start + span * share;
        return (
          <g key={i}>
            {share < 1 && <path className="phone-quota-ring-track" d={arc(radius, end, start + span)} />}
            {share > 0 && <path className="phone-quota-ring-fill" d={arc(radius, start, end)} />}
          </g>
        );
      })}
    </g>
  );
}

/** Re-render every minute while a countdown is shown. */
function useMinuteTick(active: boolean) {
  const [, setTick] = useState(0);
  useEffect(() => {
    if (!active) return;
    const timer = setInterval(() => setTick((n) => n + 1), MINUTE_MS);
    return () => clearInterval(timer);
  }, [active]);
}

function ProviderRings({ backend, quota }: { backend: string; quota: SubscriptionQuota }) {
  const views = RINGS.map((ring) => ({ ...ring, view: quotaWindowView(quota, ring.key) }));
  useQuotaResetWake(views.map(({ view }) => view?.resetAt));
  const now = Date.now();
  // The nearest reset still ahead among the windows shown.
  const nextReset = views.reduce<number | undefined>((soonest, { view }) => {
    const at = view?.resetAt;
    return at !== undefined && at > now && (soonest === undefined || at < soonest) ? at : soonest;
  }, undefined);
  useMinuteTick(nextReset !== undefined);
  return (
    <li>
      <svg viewBox={`0 0 ${SIZE} ${SIZE}`} width={SIZE} height={SIZE}>
        {views.map(({ key, radius, gap, view }) => view && <Ring key={key} backend={backend} windowKey={key} radius={radius} gap={gap} view={view} />)}
      </svg>
      <span className="phone-project-quota-name">{backend}</span>
      {nextReset !== undefined && (
        <span className="phone-project-quota-reset">
          <span className="ad-visually-hidden">Resets in </span>
          {formatResetCountdown(nextReset - now)}
        </span>
      )}
    </li>
  );
}

/** The project heading's active-provider quota rings (FS-20.R66). */
export function ProjectQuota({ agents }: { agents: Iterable<AgentState> }) {
  const entries = activeProviderQuotas(agents);
  if (entries.length === 0) return null;
  return (
    <ul className="phone-project-quota" aria-label="Subscription quota">
      {entries.map(({ backend, quota }) => <ProviderRings key={backend} backend={backend} quota={quota} />)}
    </ul>
  );
}
