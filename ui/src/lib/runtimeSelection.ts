import {
  antigravityTerminalEligibility,
  launchSupportFor,
  type BackendsConfig,
  type BackendsResponse,
  type TerminalEligibility,
} from "../schemas/backends";

export function terminalTargetEligibility(
  catalog: BackendsResponse | undefined,
  item: string,
  model: string | undefined,
  operation: "launch" | "chat_to_terminal" | "resume",
  hostAvailable: boolean,
  driver?: string,
): TerminalEligibility {
  const exact = antigravityTerminalEligibility(catalog, item, operation, model, driver);
  if (exact) return exact;

  const support = launchSupportFor(catalog?.backend_support, catalog?.backends[item]?.type, "terminal");
  if (!hostAvailable) return { state: "unavailable", reason: "Terminal is unavailable on this host" };
  if (!support) return { state: "unverified", reason: "Launch options could not be loaded" };
  if (!support.available) return { state: "unavailable", reason: "This backend does not support Terminal" };
  return { state: "available" };
}

export interface RuntimeSelection {
  backend: string;
  model: string;
  effort: string;
}

export function defaultRuntimeBackend(backends: BackendsConfig | undefined): string {
  const entries = Object.entries(backends?.backends ?? {});
  return entries.find(([, backend]) => backend.default)?.[0] ?? entries[0]?.[0] ?? "";
}

// Keep every backend/model picker on the same reset path. The catalog permits a
// backend's declared default model to be absent while it is being hand-edited,
// so use its first available model as the consistent fallback.
export function resetRuntimeForBackend(backends: BackendsConfig | undefined, backend: string): RuntimeSelection {
  const selectedBackend = backends?.backends[backend];
  const model = selectedBackend?.models[selectedBackend.default_model]
    ? selectedBackend.default_model
    : Object.keys(selectedBackend?.models ?? {})[0] ?? "";
  return resetRuntimeForModel(backends, backend, model);
}

export function resetRuntimeForModel(backends: BackendsConfig | undefined, backend: string, model: string): RuntimeSelection {
  return {
    backend,
    model,
    effort: backends?.backends[backend]?.models[model]?.default_effort ?? "",
  };
}
