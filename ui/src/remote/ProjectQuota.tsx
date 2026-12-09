import type { AgentState, SubscriptionQuota } from "../api/types";
import { QuotaHpBar } from "./QuotaHpBar";

const WINDOWS = [
  { key: "five_hour", label: "5h" },
  { key: "weekly", label: "Wk" },
] as const;

function knownLeft(used?: number): number | undefined {
  return used !== undefined && Number.isFinite(used) ? Math.round(Math.min(100, Math.max(0, 100 - used))) : undefined;
}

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
    if (WINDOWS.every(({ key }) => knownLeft(quota.windows[key].used_percent) === undefined)) continue;
    const previous = byBackend.get(agent.backend);
    const checked = quota.checked_at ? Date.parse(quota.checked_at) : 0;
    const previousChecked = previous?.checked_at ? Date.parse(previous.checked_at) : 0;
    if (!previous || checked > previousChecked) byBackend.set(agent.backend, quota);
  }
  return [...byBackend].sort(([a], [b]) => a.localeCompare(b)).map(([backend, quota]) => ({ backend, quota }));
}

/** The project heading's active-provider quota summary (FS-20.R66). */
export function ProjectQuota({ agents }: { agents: Iterable<AgentState> }) {
  const entries = activeProviderQuotas(agents);
  if (entries.length === 0) return null;
  return (
    <ul className="phone-project-quota" aria-label="Subscription quota">
      {entries.map(({ backend, quota }) => (
        <li key={backend}>
          <span className="phone-project-quota-name">{backend}</span>
          {WINDOWS.map(({ key, label }) => {
            const left = knownLeft(quota.windows[key].used_percent);
            if (left === undefined) return null;
            return (
              <span className="phone-project-quota-window" key={key}>
                <span aria-hidden="true">{label}</span>
                <QuotaHpBar value={quota} only={key} label={backend} />
                <span aria-hidden="true">{left}%</span>
              </span>
            );
          })}
        </li>
      ))}
    </ul>
  );
}
