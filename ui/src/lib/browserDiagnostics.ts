// Desktop browser failures reach Chuck's dashboard log as allowlisted words
// only: never console text, paths or page content (TS-03.R92, INV §22).
export type BrowserDiagnosticReason = "error" | "unhandled_rejection" | "render_error" | "shell_missing" | "attachment_refused" | "send_failed";
// attachment_refused names why a dropped item never became a draft tile;
// send_failed names whether a message's bytes or its transport failed.
export type BrowserDiagnosticFailure = "directory" | "unreadable" | "attachment_unreadable" | "transport";
export type BrowserDiagnosticOperation = "prompt" | "steer" | "queue_edit";
export type BrowserDiagnosticDetail = { failure?: BrowserDiagnosticFailure; operation?: BrowserDiagnosticOperation; request_id?: string };

const ROUTE_KINDS: Record<string, string> = {
  "": "dashboard",
  project: "project",
  agent: "agent",
  "think-tank": "think_tank",
  archive: "archive",
  pipelines: "pipelines",
  tasks: "tasks",
  settings: "settings",
};

export function routeKind(pathname: string) {
  return ROUTE_KINDS[pathname.split("/")[1] ?? ""] ?? "other";
}

const visitId = Array.from(crypto.getRandomValues(new Uint8Array(8)), (byte) => byte.toString(16).padStart(2, "0")).join("");
const reported = new Set<string>();
// Request-correlated reports are distinct per request; this caps one visit.
const maxReportsPerVisit = 50;
const requestIdPattern = /^[A-Za-z0-9_-]{1,128}$/;
let shellSeen = false;
let installed = false;

function shellPresent() {
  const present = document.querySelector('[data-ui="app-shell"]') !== null;
  if (present) shellSeen = true;
  return present;
}

// One report per reason, route kind and typed detail per page visit, from the
// desktop bootstrap only: the phone cannot reach this route (TS-13).
export function reportBrowserDiagnostic(reason: BrowserDiagnosticReason, detail: BrowserDiagnosticDetail = {}) {
  if (!installed) return;
  const route = routeKind(window.location.pathname);
  const requestId = detail.request_id && requestIdPattern.test(detail.request_id) ? detail.request_id : undefined;
  const key = [reason, route, detail.failure ?? "", detail.operation ?? "", requestId ?? ""].join(":");
  if (reported.has(key) || reported.size >= maxReportsPerVisit) return;
  reported.add(key);
  const body = {
    reason, route_kind: route, mount_state: shellPresent() ? "mounted" : "missing", visit_id: visitId,
    ...(detail.failure ? { failure: detail.failure } : {}),
    ...(detail.operation ? { operation: detail.operation } : {}),
    ...(requestId ? { request_id: requestId } : {}),
  };
  void fetch("/api/diagnostics/browser", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
    keepalive: true,
  }).catch(() => undefined);
}

// A foreground return that finds a once-mounted shell gone is reported; a
// healthy return stays quiet. The page cannot attest to pixels on screen.
function onVisibility() {
  if (document.visibilityState !== "visible") {
    shellPresent();
    return;
  }
  requestAnimationFrame(() => {
    if (shellSeen && !shellPresent()) reportBrowserDiagnostic("shell_missing");
  });
}

export function installBrowserDiagnostics() {
  if (installed) return;
  installed = true;
  window.addEventListener("error", () => reportBrowserDiagnostic("error"));
  window.addEventListener("unhandledrejection", () => reportBrowserDiagnostic("unhandled_rejection"));
  document.addEventListener("visibilitychange", onVisibility);
}

export function resetBrowserDiagnosticsForTests() {
  reported.clear();
  shellSeen = false;
}
