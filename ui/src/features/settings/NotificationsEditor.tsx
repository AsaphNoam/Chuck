import { useState } from "react";
import { configErrorMessage, useConfig, usePutConfig } from "../../api/config";
import type { Config } from "../../schemas/config";
import { useUiStore } from "../../store/uiStore";
import type { NotificationType } from "../../api/types";
import { SettingsHeader } from "./SettingsHeader";
import { SettingsReadError } from "./SettingsReadError";

const notificationTypes: Array<{ type: NotificationType; label: string }> = [
  { type: "done", label: "Done" },
  { type: "waiting_input", label: "Needs input" },
  { type: "permission_required", label: "Permission" },
  { type: "budget_exceeded", label: "Budget" },
  { type: "pipeline_needs_attention", label: "Pipeline needs attention" },
  { type: "pipeline_completed", label: "Pipeline completed" },
];

export function NotificationsEditor() {
  const config = useConfig();
  const putConfig = usePutConfig();
  const pushError = useUiStore((state) => state.pushError);
  const [saving, setSaving] = useState<ReadonlySet<string>>(() => new Set());
  const notifications = config.data?.notifications;
  const readError = config.error ?? (config.data?.appearance_skin_warning === "config_unreadable"
    ? new Error("The saved configuration is unreadable.")
    : undefined);

  const save = async (field: string, next: Partial<Config["notifications"]>, askPermission = false) => {
    setSaving((current) => new Set(current).add(field));
    try {
      if (!askPermission || await Notification.requestPermission() === "granted") {
        await putConfig.mutateAsync({ notifications: next });
      }
    } catch (err) {
      pushError("Saving notifications failed", configErrorMessage(err));
    } finally {
      setSaving((current) => {
        const remaining = new Set(current);
        remaining.delete(field);
        return remaining;
      });
    }
  };

  if (readError) return <SettingsReadError section="notifications" error={readError} retry={() => void config.refetch()} retrying={config.isFetching} />;
  if (!notifications) return <p data-ui="config-editor" data-state="loading" data-variant="notifications">Loading notifications…</p>;

  return (
    <div className="config-editor notifications-editor" data-ui="config-editor" data-variant="notifications">
      <SettingsHeader eyebrow="Notifications" title="Notifications" />
      <div className="notification-desktop">
        <label className="toggle-row toggle-row-primary">
          <input
            type="checkbox"
            checked={notifications.desktop_enabled}
            disabled={saving.has("desktop_enabled")}
            onChange={(event) => void save("desktop_enabled", { desktop_enabled: event.target.checked })}
          />
          Desktop notifications
        </label>
        {"Notification" in window && Notification.permission !== "granted" && (
          <button type="button" className="ad-button-secondary" disabled={saving.has("desktop_enabled")} onClick={() => void save("desktop_enabled", { desktop_enabled: true }, true)}>
            Enable desktop
          </button>
        )}
      </div>
      <div className="notification-mutes">
        {notificationTypes.map((item) => (
          <label key={item.type} className="toggle-row">
            <input
              type="checkbox"
              checked={!notifications.muted[item.type]}
              disabled={saving.has(item.type)}
              onChange={(event) => void save(item.type, { muted: { [item.type]: !event.target.checked } })}
            />
            {item.label}
          </label>
        ))}
      </div>
    </div>
  );
}
