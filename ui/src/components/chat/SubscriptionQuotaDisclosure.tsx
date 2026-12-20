import { useEffect, useRef, useState, type ReactNode } from "react";
import type { SubscriptionQuota, SubscriptionQuotaWindow } from "../../api/types";
import { formatQuotaTime, useQuotaResetWake } from "../../lib/quota";
import { formatResetCountdown, QUOTA_WINDOW_LABEL, quotaWindowView, useMinuteTick, type QuotaWindowKey, type QuotaWindowView } from "../../lib/quotaWindow";
import { VisuallyHidden } from "../ui";

const PROVIDER_LABEL: Record<SubscriptionQuota["provider"], string> = { claude: "Claude", codex: "Codex", antigravity: "Antigravity" };

const REASON_TEXT: Record<NonNullable<SubscriptionQuota["reason_code"]>, string> = {
  unsupported_adapter: "This adapter version cannot read subscription quota.",
  no_subscription: "This sign-in has no subscription quota.",
  unqualified: "Subscription quota is unavailable for this Antigravity selection.",
  read_failed: "The last check failed; showing earlier values.",
  read_timeout: "The last check timed out; showing earlier values.",
};

// With no window to show, a failed check cannot claim earlier values.
const NO_VALUES_REASON_TEXT: Partial<typeof REASON_TEXT> = {
  read_failed: "The check failed. It updates after this backend's next turn.",
  read_timeout: "The check timed out. It updates after this backend's next turn.",
};

const DAY_MS = 86_400_000;

/** A clock time for the desktop panel: the time today, the weekday within a week, otherwise the date. */
function formatClock(ms: number): string {
  const at = new Date(ms);
  const now = new Date();
  const time = new Intl.DateTimeFormat(undefined, { hour: "numeric", minute: "2-digit" }).format(at);
  if (at.toDateString() === now.toDateString()) return time;
  if (Math.abs(ms - now.getTime()) < 6 * DAY_MS) return `${new Intl.DateTimeFormat(undefined, { weekday: "short" }).format(at)} ${time}`;
  return `${new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric" }).format(at)}, ${time}`;
}

/** `optional` omits an unknown window and an unknown reset rather than reading them unknown. */
function WindowRow({ label, window, optional = false, group = false }: { label: string; window: SubscriptionQuotaWindow; optional?: boolean; group?: boolean }) {
  // The provider reports usage; the view shows what is left.
  const left = window.used_percent === undefined ? undefined : Math.min(100, Math.max(0, 100 - window.used_percent));
  const reset = formatQuotaTime(window.reset_at);
  const count = window.remaining_count;
  const resetAt = group && window.reset_at ? Date.parse(window.reset_at) : undefined;
  useQuotaResetWake([resetAt]);
  const expired = resetAt !== undefined && resetAt <= Date.now();
  if (optional && left === undefined && count === undefined && !(group && reset)) return null;
  return (
    <div className="subscription-quota-row">
      <div className="subscription-quota-summary">
        <span>{label}</span>
        <strong>{left !== undefined ? `${Math.round(left)}% left` : count === undefined ? "Unknown" : `${count.toLocaleString()} remaining (count only)`}</strong>
      </div>
      {left !== undefined && <meter min={0} max={100} value={left} aria-label={`${label} ${Math.round(left)}% left`} />}
      {reset ? <em>{expired ? "Last observation expired" : `Resets ${reset}`}</em> : (!optional || group) && <em>Reset time unknown</em>}
    </div>
  );
}

/** A level-coloured track read as a meter of the share left. */
function ShareTrack({ label, view }: { label: string; view: QuotaWindowView }) {
  const left = Math.round(view.left);
  return (
    <span
      className="context-meter-track subscription-quota-track"
      role="meter"
      aria-label={`${label} ${left}% left${view.stale ? " at last check, not current" : ""}`}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={left}
    >
      <span style={{ width: `${view.left}%` }} />
    </span>
  );
}

/** The desktop panel's window row (FS-09.R100): share left, a level-coloured meter and the reset as time until and clock time. */
function PanelRow({ windowKey, value, optional = false, group = false }: { windowKey: QuotaWindowKey; value: SubscriptionQuota; optional?: boolean; group?: boolean }) {
  const label = QUOTA_WINDOW_LABEL[windowKey];
  const window = value.windows[windowKey];
  const view = quotaWindowView(value, windowKey);
  const count = window.remaining_count;
  const resetAt = window.reset_at ? Date.parse(window.reset_at) : undefined;
  const hasReset = resetAt !== undefined && Number.isFinite(resetAt);
  const ahead = hasReset && resetAt > Date.now();
  // The minute tick moves the countdown; the reset wake ages the row at the reset itself.
  useMinuteTick(ahead);
  useQuotaResetWake([hasReset ? resetAt : undefined]);
  if (optional && !view && count === undefined && !(group && hasReset)) return null;
  return (
    <div className="subscription-quota-row" data-level={view?.level} data-stale={view?.stale ? "true" : undefined}>
      <div className="subscription-quota-summary">
        <span>{label}</span>
        <strong>{view ? `${Math.round(view.left)}% left` : count === undefined ? "Unknown" : `${count.toLocaleString()} remaining (count only)`}</strong>
      </div>
      {view && <ShareTrack label={label} view={view} />}
      {hasReset
        ? <em>{ahead ? `Resets in ${formatResetCountdown(resetAt - Date.now())} · ${formatClock(resetAt)}` : "Last observation expired"}</em>
        : (!optional || group) && <em>Reset time unknown</em>}
    </div>
  );
}

/** The window with less left among the known shares, the 5-hour one on a tie. */
function tighterWindow(value: SubscriptionQuota): { key: QuotaWindowKey; view: QuotaWindowView } | undefined {
  const fiveHour = quotaWindowView(value, "five_hour");
  const weekly = quotaWindowView(value, "weekly");
  if (fiveHour && (!weekly || fiveHour.left <= weekly.left)) return { key: "five_hour", view: fiveHour };
  return weekly && { key: "weekly", view: weekly };
}

/** The desktop header's summary: a meter beside Context usage (FS-09.R100). */
function MeterSummary({ value, name }: { value: SubscriptionQuota; name: string }) {
  const shown = tighterWindow(value);
  const ahead = shown?.view.resetAt !== undefined && shown.view.resetAt > Date.now();
  useMinuteTick(ahead);
  useQuotaResetWake([shown?.view.resetAt]);
  const checked = value.checked_at ? Date.parse(value.checked_at) : undefined;
  let line: string;
  let figure: string;
  if (shown) {
    figure = `${Math.round(shown.view.left)}%`;
    const window = QUOTA_WINDOW_LABEL[shown.key];
    line = ahead ? `${window} · resets ${formatResetCountdown(shown.view.resetAt! - Date.now())}` : shown.view.stale ? `${window} · not current` : `${window} left`;
  } else {
    figure = value.availability === "unavailable" ? "Unavailable" : "Unknown";
    line = checked !== undefined && Number.isFinite(checked) ? `Checked ${formatClock(checked)}` : "Not checked yet";
  }
  return (
    <span className="context-meter-detailed subscription-quota-meter" data-level={shown?.view.level} data-stale={shown?.view.stale ? "true" : undefined}>
      {/* The heading row is all a narrow header shows, so it carries the stale state itself. */}
      <span className="context-meter-summary"><span>{name} quota</span><strong>{figure}{shown?.view.stale && <VisuallyHidden>, not current</VisuallyHidden>}</strong></span>
      {shown ? <ShareTrack label={`${name} ${QUOTA_WINDOW_LABEL[shown.key]}`} view={shown.view} /> : <span className="context-meter-track subscription-quota-track" aria-hidden="true" />}
      <em>{line}</em>
    </span>
  );
}

/**
 * The chat header's Subscription quota disclosure (FS-09.R83, TS-08.R162): the
 * backend scope's two windows exactly as delivered. Opening it makes no request
 * and there is no Refresh control; the server keeps the snapshot current.
 * Desktop shows a meter summary whose panel closes on Escape or a press outside
 * it (FS-09.R100, TS-08.R187); the phone keeps its rows (`variant="rows"`).
 */
export function SubscriptionQuotaDisclosure({ value, variant = "meter" }: { value?: SubscriptionQuota; variant?: "meter" | "rows" }) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDetailsElement>(null);
  const meter = variant === "meter";
  useEffect(() => {
    if (!meter || !open) return;
    const onPointerDown = (event: PointerEvent) => {
      if (!ref.current?.contains(event.target as Node)) setOpen(false);
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      const details = ref.current;
      if (details?.contains(document.activeElement)) details.querySelector("summary")?.focus();
      setOpen(false);
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [meter, open]);
  if (!value) return null;
  const unavailable = value.availability === "unavailable";
  const checked = formatQuotaTime(value.checked_at);
  const checkedAt = value.checked_at ? Date.parse(value.checked_at) : undefined;
  const group = value.model_group;
  const reason = value.reason_code ? REASON_TEXT[value.reason_code] : undefined;
  const name = group?.label ?? PROVIDER_LABEL[value.provider];
  const noValues = unavailable && !value.windows.five_hour.observed_at && !value.windows.weekly.observed_at;
  const emptyText = (value.reason_code && NO_VALUES_REASON_TEXT[value.reason_code]) ?? reason ?? (checked ? "The provider reported no 5-hour or Weekly window." : "Not checked yet. It updates after this backend's next turn.");
  let rows: ReactNode;
  if (meter) {
    rows = <>
      {/* Weekly-only subscriptions have no 5-hour window (FS-09.R80). */}
      <PanelRow windowKey="five_hour" value={value} optional group={!!group} />
      <PanelRow windowKey="weekly" value={value} optional={!!group} group={!!group} />
    </>;
  } else {
    rows = <>
      <WindowRow label="5-hour" window={value.windows.five_hour} optional group={!!group} />
      <WindowRow label="Weekly" window={value.windows.weekly} optional={!!group} group={!!group} />
    </>;
  }
  const checkedText = meter
    ? checkedAt !== undefined && Number.isFinite(checkedAt) && `Last checked ${formatClock(checkedAt)}`
    : checked && `Last checked ${checked}`;
  return (
    <details ref={ref} className={meter ? "subscription-quota subscription-quota-header" : "subscription-quota"} {...(meter ? { open, onToggle: (event) => setOpen(event.currentTarget.open) } : {})}>
      {/* The desktop disclosure is controlled from its summary (Enter and Space click it too) so outside presses and Escape can close it. */}
      <summary onClick={meter ? (event) => { event.preventDefault(); setOpen((was) => !was); } : undefined}>{meter ? <MeterSummary value={value} name={name} /> : "Subscription quota"}</summary>
      <div className="subscription-quota-body">
        <p className="subscription-quota-provider">{PROVIDER_LABEL[value.provider]} subscription</p>
        {group && <p>{group.label}</p>}
        {noValues ? <p>{emptyText}</p> : (
          <>
            {rows}
            {reason && <p role="status">{reason}</p>}
          </>
        )}
        {checkedText && <p className="subscription-quota-checked">{checkedText}</p>}
      </div>
    </details>
  );
}
