import type { Backend, ProviderRuntime } from "../../schemas/backends";
import {
  antigravitySignInCommand,
  describeProviderRuntime,
  providerExecutableKey,
  providerInstallURL,
  providerName,
} from "../../lib/providerRuntime";

export interface ProviderSectionProps {
  backendId: string;
  backend: Backend;
  // The backend-level executable override, edited in place inside the
  // backend env so every other env entry is preserved (FS-09.R76).
  executable: string;
  onExecutableChange: (value: string) => void;
  // Saved next-start metadata for the backend's default model; undefined for
  // an unsaved backend.
  runtime: ProviderRuntime | undefined;
  // True when the Settings draft differs from the saved catalog.
  targetDirty: boolean;
  canSaveAndCheck: boolean;
  catalogStale: boolean;
  advancedOpen: boolean;
  refreshing: boolean;
  // True while another backend's refresh runs; refreshes are serialized.
  otherRefreshing: boolean;
  actionMessage: string | null;
  actionLabel: "Refresh provider" | "Save & check" | "Check again";
  onAction: () => void;
  onImport?: () => void;
}

// ProviderSection shows the installed provider's next-start status and controls.
export function ProviderSection({
  backendId,
  backend,
  executable,
  onExecutableChange,
  runtime,
  targetDirty,
  canSaveAndCheck,
  catalogStale,
  advancedOpen,
  refreshing,
  otherRefreshing,
  actionMessage,
  actionLabel,
  onAction,
  onImport,
}: ProviderSectionProps) {
  const name = providerName(backend.type);
  const antigravity = backend.type === "antigravity-acp";
  const key = providerExecutableKey(backend.type);
  const described = runtime && describeProviderRuntime(backend.type, runtime);
  return (
    <fieldset className="backend-provider-section">
      <legend>Provider</legend>
      <div className="backend-provider-status" aria-live="polite">
        {!targetDirty && runtime ? (
          described && (
            <>
              <span className="backend-provider-runtime">Next start: {described.summary}</span>
              {described.problem && (
                <span className="form-warning">
                  {described.problem}{" "}
                  {runtime.state === "missing" && runtime.source === "detected" && (
                    <a href={providerInstallURL(backend.type)} target="_blank" rel="noreferrer">Install {name}</a>
                  )}
                </span>
              )}
            </>
          )
        ) : <span>{targetDirty ? "This backend has unsaved changes." : "Provider status is not available yet."}</span>}
        <button
          type="button"
          className="ad-button-primary"
          onClick={() => { if (!refreshing && !otherRefreshing) onAction(); }}
          aria-disabled={antigravity ? refreshing || otherRefreshing : undefined}
          disabled={catalogStale || (targetDirty && !canSaveAndCheck) || (!antigravity && (refreshing || otherRefreshing))}
          title={catalogStale ? "Reload the saved catalog before making changes" : targetDirty && !canSaveAndCheck ? "Use the catalog editor to coordinate default or backend changes" : undefined}
        >
          {refreshing ? (actionLabel === "Save & check" ? "Saving & checking…" : "Checking…") : actionLabel}
        </button>
        {targetDirty && !canSaveAndCheck && <span className="backend-provider-hint">Save coordinated catalog changes below before checking.</span>}
        {onImport && <button type="button" onClick={() => { if (!refreshing && !otherRefreshing) onImport(); }} aria-disabled={refreshing || otherRefreshing} disabled={catalogStale || targetDirty}>
          Import models
        </button>}
        {actionMessage && <span role="status">{actionMessage}</span>}
      </div>
      {antigravity && !targetDirty && runtime?.state === "available" && <p className="backend-provider-hint">
        To sign in with Google, run <code>{antigravitySignInCommand(backendId)}</code> in your terminal, then check again.
      </p>}
      {!antigravity && <details className="backend-provider-advanced" open={advancedOpen}>
        <summary>Advanced provider settings</summary>
        <label className="backend-provider-path">
          <span>Executable path</span>
          <input
            value={executable}
            placeholder={`Found on PATH (${key})`}
            onChange={(e) => onExecutableChange(e.target.value)}
          />
        </label>
      </details>}
    </fieldset>
  );
}
