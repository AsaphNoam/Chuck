import { configErrorMessage } from "../../api/config";

export function SettingsReadError({ section, error, retry, retrying }: {
  section: "roles" | "projects" | "backends" | "notifications";
  error: unknown;
  retry: () => void;
  retrying: boolean;
}) {
  return (
    <div className="config-editor" data-ui="config-editor" data-state="error" data-variant={section}>
      <p className="form-error" role="alert">Could not load {section}. {configErrorMessage(error)}</p>
      <button type="button" className="ad-button-secondary" onClick={retry} disabled={retrying}>
        {retrying ? "Retrying…" : "Retry"}
      </button>
    </div>
  );
}
