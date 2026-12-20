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
  onModeChange: (mode: "installed" | "bundled") => void;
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

// ProviderSection is a Claude/Codex backend's provider choice (FS-09.R72,
// R75–R77): Installed by default or the Chuck bundle, the advanced
// executable path, the saved next-start provider, and Refresh provider.
export function ProviderSection({
  backendId,
  backend,
  executable,
  onModeChange,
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
  const bundled = backend.provider_mode === "bundled";
  const key = providerExecutableKey(backend.type);
  const modelOverride = Object.values(backend.models ?? {}).some((m) => (m.env?.[key] ?? "") !== "");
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
                  {!bundled && runtime.state === "missing" && runtime.source === "detected" && (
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
      {antigravity && (
        <div className="backend-provider-modes" role="radiogroup" aria-label="Antigravity runtime">
          <label className="backend-autosync-label">
            <input type="radio" name={`provider-mode-${backendId}`} checked={!bundled} onChange={() => onModeChange("installed")} />
            Installed Antigravity (default)
          </label>
          <label className="backend-autosync-label">
            <input type="radio" name={`provider-mode-${backendId}`} checked={bundled} disabled={!bundled && !runtime?.bundle_available} onChange={() => onModeChange("bundled")} />
            Bundled Antigravity
          </label>
          <p className="backend-provider-hint">
            {!runtime?.bundle_available && !bundled
              ? "This Chuck release has no qualified Antigravity bundle."
              : "A saved choice applies to the next process start. Update Bundled Antigravity through Chuck."}
          </p>
        </div>
      )}
      {!antigravity && <details className="backend-provider-advanced" open={advancedOpen}>
        <summary>Advanced provider settings</summary>
      <div className="backend-provider-modes" role="radiogroup" aria-label={`${name} provider`}>
        <label className="backend-autosync-label">
          <input type="radio" name={`provider-mode-${backendId}`} checked={!bundled} onChange={() => onModeChange("installed")} />
          Installed provider (default)
        </label>
        <label className="backend-autosync-label">
          <input type="radio" name={`provider-mode-${backendId}`} checked={bundled} onChange={() => onModeChange("bundled")} />
          Chuck bundle
        </label>
      </div>
      <p className="backend-provider-hint">
        Installed follows your own {name} updates; the Chuck bundle changes only when Chuck updates.
        Neither promises new models or account access, or that a session can move back to an older version.
        A change applies to the next process start, not running agents.
      </p>
      {bundled ? (
        (executable !== "" || modelOverride) && (
          <p className="backend-provider-hint">
            Executable paths ({key}) are inactive while the Chuck bundle is selected. They are kept and apply again under Installed provider.
          </p>
        )
      ) : (
        <label className="backend-provider-path">
          <span>Executable path</span>
          <input
            value={executable}
            placeholder={`Found on PATH (${key})`}
            onChange={(e) => onExecutableChange(e.target.value)}
          />
        </label>
      )}
      </details>}
    </fieldset>
  );
}
