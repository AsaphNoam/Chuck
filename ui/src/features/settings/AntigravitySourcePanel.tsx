import { useState } from "react";
import { configErrorMessage } from "../../api/config";
import {
  useConfigSources,
  useDeleteConfigSource,
  useMutateAntigravitySource,
  usePreviewConfigSource,
  useRefreshConfigSource,
} from "../../api/configSources";
import type { Backend } from "../../schemas/backends";
import type { BindingView, Effective, PreviewResponse, Report } from "../../schemas/configSources";

type Props = {
  backendId: string;
  persisted?: boolean;
  defaultOpen?: boolean;
  compactOnboarding?: boolean;
  claimMutation?: () => boolean;
  releaseMutation?: () => void;
  models?: Backend["models"];
};

const paths = "~/.gemini/antigravity-cli and ~/.gemini/config";
const skipped: Record<string, string> = {
  trust_unproven: "Project trust could not be verified.",
  extra_discovery_unproven: "Additional discovery scope could not be verified.",
  native_passthrough: "Additional native settings are passed through by Antigravity.",
};

function SourceReport({ effective, report }: { effective: Effective; report?: Report }) {
  return (
    <div className="source-effective" data-slot="effective">
      <div className="source-field-row">
        <span className="source-field-label">Native model</span>
        <span>{effective.antigravity?.model_status === "configured_unconfirmed" ? "Configured in personal settings" : "Inherit the Antigravity default"}</span>
      </div>
      {effective.model && <div className="source-field-row"><span className="source-field-label">Chuck override</span><span>{effective.model}</span></div>}
      <p className="source-hint">The effective model is confirmed when a qualified chat starts.</p>
      {!!effective.assets?.length && (
        <ul className="source-inventory" data-slot="inventory">
          {effective.assets.map((asset) => (
            <li key={`${asset.scope}/${asset.path}`}>
              {asset.path} <span className="source-scope">[{asset.scope}]</span>
              {asset.count != null && ` · ${asset.count} entries`}
            </li>
          ))}
        </ul>
      )}
      {report?.skipped?.map((entry) => (
        <p className="source-hint" key={`${entry.path}/${entry.reason}`}>{skipped[entry.reason] ?? "Some native configuration is unavailable."}</p>
      ))}
      {effective.antigravity?.reserved_mcp && <p className="source-warning">A native MCP declaration conflicts with Chuck messaging.</p>}
    </div>
  );
}

export function AntigravitySourcePanel(props: Props) {
  const { data, isPending } = useConfigSources();
  const binding = data?.bindings?.find((item) => item.backend_id === props.backendId);
  const content = props.persisted === false
    ? <div className="source-panel"><p className="source-hint">Save this backend before previewing native configuration.</p></div>
    : <SourceActions key={`${props.backendId}/${binding?.binding_revision ?? "unbound"}`} {...props} binding={binding} loading={isPending} />;
  if (props.compactOnboarding) {
    return <div className="backend-source-section" data-ui="config-source">{content}</div>;
  }
  return (
    <details className="backend-source-section" data-ui="config-source" open={props.defaultOpen}>
      <summary>Configuration source (Antigravity)</summary>
      {content}
    </details>
  );
}

function SourceActions({ backendId, binding, loading, models, claimMutation, releaseMutation }: Props & {
  binding?: BindingView;
  loading: boolean;
}) {
  const preview = usePreviewConfigSource();
  const mutate = useMutateAntigravitySource(backendId);
  const refresh = useRefreshConfigSource();
  const unlink = useDeleteConfigSource();
  const [consent, setConsent] = useState<PreviewResponse | null>(null);
  const [model, setModel] = useState(binding?.overrides?.model ?? "");
  const [error, setError] = useState<string | null>(null);
  const busy = loading || preview.isPending || mutate.isPending || refresh.isPending || unlink.isPending;
  const begin = () => {
    if (busy || (claimMutation && !claimMutation())) return false;
    setError(null);
    return true;
  };
  const onError = (err: unknown) => setError(configErrorMessage(err));
  const runPreview = () => {
    if (!begin()) return;
    setConsent(null);
    void preview.mutateAsync({ backend_id: backendId, provider: "antigravity", root: "auto", mode: "linked", claims: ["setup"] })
      .then(setConsent, onError).finally(releaseMutation);
  };
  const connect = () => {
    if (!consent || !begin()) return;
    void mutate.mutateAsync({ operation: "connect", preview_token: consent.preview_token })
      .then(() => setConsent(null), (err) => {
        const code = (err as { body?: { error?: { code?: string } } }).body?.error?.code;
        if (code === "approval_required" || code === "source_changed") setConsent(null);
        onError(err);
      }).finally(releaseMutation);
  };
  const override = (value: string | null) => {
    if (!binding?.binding_revision || !begin()) return;
    void mutate.mutateAsync({ operation: "set_model_override", binding_revision: binding.binding_revision, model: value })
      .catch(onError).finally(releaseMutation);
  };
  return (
    <div className="source-panel">
      <p className="source-hint">Preview reads personal setup in <code>{paths}</code>. Connecting approves that source for this backend.</p>
      {binding && (
        <>
          <div className="source-status-row" data-slot="status">
            <span>Connected</span>
            <span className={binding.stale ? "source-warning" : "source-mode"}>{binding.stale ? "Stale" : "Linked"}</span>
          </div>
          {binding.stale && <p className="source-warning">Refresh after repairing the native setup, or unlink.</p>}
          {binding.launch_unavailable_reason && <p className="source-warning">{binding.launch_unavailable_reason}</p>}
          {binding.effective && <SourceReport effective={binding.effective} report={binding.report} />}
          {binding.model_override_available && (
            <div className="source-field-row" data-slot="overrides">
              <label htmlFor={`native-model-${backendId}`}>Model override</label>
              <select id={`native-model-${backendId}`} value={model} onChange={(event) => setModel(event.target.value)}>
                <option value="">Inherit native model</option>
                {binding.model_override_ids?.map((id) =>
                  <option key={id} value={id}>{Object.values(models ?? {}).find((entry) => entry.model === id)?.name ?? id}</option>
                )}
              </select>
              <button type="button" disabled={busy || !model} onClick={() => override(model)}>Apply model override</button>
            </div>
          )}
          <div className="source-actions" data-slot="actions">
            {binding.overrides?.model && <button type="button" disabled={busy} onClick={() => override(null)}>Reset to native</button>}
            <button type="button" disabled={busy} onClick={() => {
              if (begin()) void refresh.mutateAsync(backendId).catch(onError).finally(releaseMutation);
            }}>{refresh.isPending ? "Refreshing…" : "Refresh"}</button>
            <button type="button" className="btn-danger" disabled={busy} onClick={() => {
              if (begin()) void unlink.mutateAsync({ backendId }).catch(onError).finally(releaseMutation);
            }}>Unlink</button>
          </div>
        </>
      )}
      {consent ? (
        <>
          <p className="source-hint">Personal setup preview. Signed-in verification is required to start a connected chat.</p>
          <SourceReport effective={consent.effective} report={consent.report} />
          <div className="source-actions" data-slot="actions">
            <button type="button" className="ad-button-primary" disabled={busy} onClick={connect}>Connect</button>
            <button type="button" disabled={busy} onClick={() => setConsent(null)}>Cancel preview</button>
          </div>
        </>
      ) : (
        <div className="source-actions" data-slot="actions">
          <button type="button" disabled={busy} onClick={runPreview}>{preview.isPending ? "Reading personal setup…" : "Preview native configuration"}</button>
        </div>
      )}
      {error && <p className="form-error" role="alert">{error}</p>}
    </div>
  );
}
