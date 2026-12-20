import { useQuery } from "@tanstack/react-query";
import type { AgentState, SubscriptionQuota } from "../api/types";
import { getRuntimeOptions } from "./api";
import { QUOTA_WINDOW_LABEL, quotaWindowView, ResetCountdown, type QuotaWindowKey, type QuotaWindowView } from "../lib/quotaWindow";
import { useQuotaResetWake } from "../lib/quota";

/** Outer ring 5-hour, inner ring Weekly (FS-20.R66); gaps in degrees. */
const RINGS: { key: QuotaWindowKey; radius: number; gap: number }[] = [
  { key: "five_hour", radius: 16, gap: 8 },
  { key: "weekly", radius: 11.5, gap: 10 },
];
const SIZE = 40;
const SEGMENTS = 4;

/**
 * One snapshot per active quota scope, the most recently checked when
 * several agents share it. Antigravity scopes also group by native model
 * group. Scopes with no known share are omitted
 * (FS-20.R66).
 */
function activeProviderQuotas(agents: Iterable<AgentState>) {
  const scopes = new Map<string, { key: string; backend: string; quota: SubscriptionQuota }>();
  for (const agent of agents) {
    const quota = agent.subscription_quota;
    if (!agent.running || !quota) continue;
    const grouped = quota.provider === "antigravity";
    if (grouped && (!quota.scope_id || !quota.model_group)) continue;
    const key = JSON.stringify(grouped ? [agent.backend, quota.scope_id, quota.model_group?.id] : [agent.backend]);
    const previous = scopes.get(key)?.quota;
    const checked = quota.checked_at ? Date.parse(quota.checked_at) : 0;
    const previousChecked = previous?.checked_at ? Date.parse(previous.checked_at) : 0;
    if (!previous || checked > previousChecked) scopes.set(key, { key, backend: agent.backend, quota });
  }
  return [...scopes.values()]
    .filter(({ quota }) => RINGS.some(({ key }) => quotaWindowView(quota, key)))
    .sort((a, b) => a.backend.localeCompare(b.backend) ||
      (a.quota.model_group?.label ?? "").localeCompare(b.quota.model_group?.label ?? "") ||
      a.key.localeCompare(b.key));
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

function ProviderRings({ backend, quota }: { backend: string; quota: SubscriptionQuota }) {
  const views = RINGS.map((ring) => ({ ...ring, view: quotaWindowView(quota, ring.key) }));
  useQuotaResetWake(views.map(({ view }) => view?.resetAt));
  const now = Date.now();
  // The nearest reset still ahead among the windows shown.
  const nextReset = views.reduce<number | undefined>((soonest, { view }) => {
    const at = view?.resetAt;
    return at !== undefined && at > now && (soonest === undefined || at < soonest) ? at : soonest;
  }, undefined);
  return (
    <li>
      <svg viewBox={`0 0 ${SIZE} ${SIZE}`} width={SIZE} height={SIZE}>
        {views.map(({ key, radius, gap, view }) => view && <Ring key={key} backend={backend} windowKey={key} radius={radius} gap={gap} view={view} />)}
      </svg>
      <span className="phone-project-quota-name" title={backend}>{quota.model_group?.label ?? backend}</span>
      <ResetCountdown at={nextReset} className="phone-project-quota-reset" />
    </li>
  );
}

/** The project heading's active-provider quota rings (FS-20.R66). */
export function ProjectQuota({ agents }: { agents: Iterable<AgentState> }) {
  const entries = activeProviderQuotas(agents);
  const options = useQuery({ queryKey: ["runtime-options"], queryFn: getRuntimeOptions, enabled: entries.length > 0 });
  if (entries.length === 0) return null;
  const backendNames = new Map(options.data?.backends.map(({ id, name }) => [id, name || id]));
  return (
    <ul className="phone-project-quota" aria-label="Subscription quota">
      {entries.map(({ key, backend, quota }) => {
        const name = backendNames.get(backend) ?? backend;
        const label = quota.model_group ? `${name} · ${quota.model_group.label}` : name;
        return <ProviderRings key={key} backend={label} quota={quota} />;
      })}
    </ul>
  );
}
