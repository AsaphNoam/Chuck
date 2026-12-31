import { useEffect, useState } from "react";
import {
  useQuery,
  useMutation,
  useQueryClient,
  QueryClient,
} from "@tanstack/react-query";
import { useUiStore } from "../store/uiStore";
import type { RoleResponse } from "../schemas/role";
import type { ProjectResponse } from "../schemas/project";
import type {
  BackendsResponse,
  BackendsConfig,
  BackendType,
  Backend,
  CreateBackendResponse,
} from "../schemas/backends";
import { editableBackendsConfig, refreshProviderResponseSchema, withBackendSupport } from "../schemas/backends";
import { configSchema, type Config } from "../schemas/config";
import { expectCreatedAgent, reportWorktreeRecreated, type WorktreeStartNotice } from "./client";

// Query keys — used for cache invalidation.
export const QUERY_KEYS = {
  roles: ["roles"] as const,
  projects: ["projects"] as const,
  backends: ["backends"] as const,
  config: ["config"] as const,
};

// httpError builds the structured error the editors rely on: it preserves the
// status code and parsed body so callers can branch on 409 (in-use) and read
// `body.agents` to offer the ?force=true retry.
async function httpError(res: Response): Promise<Error> {
  const body = await res.json().catch(() => ({}));
  return Object.assign(new Error(`HTTP ${res.status}`), { status: res.status, body });
}

// configErrorMessage extracts a human-readable reason from the structured error
// httpError attaches, so the editors stop showing a bare "HTTP 400"/"HTTP 409"
// and instead surface the field-level validation message or conflict reason the
// server actually sent. Handles all three server envelopes: validation_failed
// ({errors:[{field,message}]}), in-use/duplicate ({message}), and the runtime
// APIError shape ({error:{message}}), falling back to the raw Error message.
export function configErrorMessage(err: unknown): string {
  const e = err as {
    message?: string;
    body?: {
      error?: string | { message?: string };
      message?: string;
      errors?: Array<{ field?: string; message?: string }>;
    };
  };
  const body = e?.body;
  if (body) {
    if (Array.isArray(body.errors) && body.errors.length > 0) {
      const parts = body.errors
        .map((fe) => (fe.field ? `${fe.field}: ${fe.message ?? ""}` : fe.message ?? ""))
        .filter(Boolean);
      if (parts.length > 0) return parts.join("; ");
    }
    if (typeof body.message === "string" && body.message) return body.message;
    if (body.error && typeof body.error === "object" && body.error.message) return body.error.message;
  }
  return e?.message ?? String(err);
}

async function json<T>(input: string, init?: RequestInit): Promise<T> {
  const res = await fetch(input, init);
  if (!res.ok) {
    throw await httpError(res);
  }
  return res.json() as Promise<T>;
}

// The backend catalog is whole-document editable, so its GET/POST/PUT responses
// retain the server's strong ETag beside the JSON payload. It is an HTTP
// validator, not a persisted catalog field.
export type CatalogETagged<T> = T & { catalogEtag?: string };

async function jsonWithCatalogETag<T>(input: string, init?: RequestInit): Promise<CatalogETagged<T>> {
  const res = await fetch(input, init);
  if (!res.ok) {
    throw await httpError(res);
  }
  return { ...(await res.json() as T), catalogEtag: res.headers.get("ETag") ?? undefined };
}

// ---- Roles ----

export function useRoles() {
  return useQuery({
    queryKey: QUERY_KEYS.roles,
    queryFn: () => json<Record<string, Omit<RoleResponse, "role">>>("/api/roles"),
  });
}

export function useCreateRole() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: RoleResponse) =>
      json<RoleResponse>("/api/roles", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(data),
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: QUERY_KEYS.roles }),
  });
}

export function useUpdateRole() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, data }: { id: string; data: Omit<RoleResponse, "role"> }) =>
      json<RoleResponse>(`/api/roles/${id}`, {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(data),
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: QUERY_KEYS.roles }),
  });
}

export function useDeleteRole() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, force }: { id: string; force?: boolean }) =>
      fetch(`/api/roles/${id}${force ? "?force=true" : ""}`, { method: "DELETE" }).then(async (r) => {
        if (!r.ok && r.status !== 204) throw await httpError(r);
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: QUERY_KEYS.roles }),
  });
}

// ---- Directory browsing ----

// pickDirectory opens the host's standard folder panel and resolves to the one
// absolute directory the person selected, or null when they dismissed it
// (TS-03.R26). Cancel is a bodyless 204, so this bypasses json() the same way
// useDeleteProject does. It is a plain function rather than a mutation because
// nothing is cached or invalidated: the answer only fills a form field.
export async function pickDirectory(): Promise<string | null> {
  const res = await fetch("/api/directory-picker", { method: "POST" });
  if (res.status === 204) return null;
  if (!res.ok) throw await httpError(res);
  const body = (await res.json()) as { path?: string };
  return body.path ?? null;
}

// ---- Projects ----

export function useProjects() {
  const qc = useQueryClient();
  useEffect(() => {
    // Two visible windows can exchange focus without a visibility change.
    const reread = () => {
      void qc.cancelQueries({ queryKey: QUERY_KEYS.projects }).then(() =>
        qc.refetchQueries({ queryKey: QUERY_KEYS.projects, type: "active" }));
    };
    window.addEventListener("focus", reread);
    return () => window.removeEventListener("focus", reread);
  }, [qc]);
  return useQuery({
    queryKey: QUERY_KEYS.projects,
    queryFn: () => json<Record<string, Omit<ProjectResponse, "project">>>("/api/projects"),
  });
}

export function useCreateProject() {
  const qc = useQueryClient();
  return useMutation({
    // require_cwd refuses an unusable folder before creating anything (FS-04.R64).
    mutationFn: (data: ProjectResponse & { require_cwd?: boolean }) =>
      json<ProjectResponse>("/api/projects", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(data),
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: QUERY_KEYS.projects }),
  });
}

export function useUpdateProject() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, data }: { id: string; data: Omit<ProjectResponse, "project"> }) =>
      json<ProjectResponse>(`/api/projects/${id}`, {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(data),
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: QUERY_KEYS.projects }),
  });
}

/** The project's group order with this page's unsaved choice in front (FS-02.R94,
 *  TS-03.R102). Writes run one at a time; a refused one falls back to the saved order. */
export function useSaveGroupOrder(project: string | undefined, saved: string[]) {
  const qc = useQueryClient();
  const pushError = useUiStore((state) => state.pushError);
  const [draft, setDraft] = useState<string[] | null>(null);
  const { mutate, isPending } = useMutation({
    scope: { id: `group-order:${project ?? ""}` },
    mutationFn: (groups: string[]) => json<{ project: string; group_order: string[] }>(`/api/projects/${encodeURIComponent(project ?? "")}/groups/order`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ groups }),
    }),
    onSuccess: async (result) => {
      // A list read that began before this write must not put the old order back.
      await qc.cancelQueries({ queryKey: QUERY_KEYS.projects });
      qc.setQueryData<Record<string, Omit<ProjectResponse, "project">>>(QUERY_KEYS.projects, (current) => (
        current?.[result.project] ? { ...current, [result.project]: { ...current[result.project], group_order: result.group_order } } : current
      ));
    },
    onError: (err, groups) => {
      setDraft((current) => current === groups ? null : current);
      pushError("Moving group failed", configErrorMessage(err));
    },
  });
  const settled = draft !== null && !isPending && draft.join("\0") === saved.join("\0");
  useEffect(() => { if (settled) setDraft(null); }, [settled]);
  return { order: draft ?? saved, save: (groups: string[]) => { setDraft(groups); mutate(groups); } };
}

export function useDeleteProject() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, force, deleteCheckout, dirtyKnown, dirty }: { id: string; force?: boolean; deleteCheckout?: boolean; dirtyKnown?: boolean; dirty?: boolean }) => {
      const params = new URLSearchParams();
      if (force) params.set("force", "true");
      if (deleteCheckout) {
        params.set("delete_checkout", "true");
        params.set("dirty_known", String(dirtyKnown ?? false));
        params.set("dirty", String(dirty ?? false));
      }
      const suffix = params.size > 0 ? `?${params}` : "";
      return fetch(`/api/projects/${id}${suffix}`, { method: "DELETE" }).then(async (r) => {
        if (!r.ok && r.status !== 204) throw await httpError(r);
      });
    },
    onSuccess: () => qc.invalidateQueries({ queryKey: QUERY_KEYS.projects }),
  });
}

// ---- Backends ----

export function useBackends() {
  return useQuery({
    queryKey: QUERY_KEYS.backends,
    queryFn: async () => withBackendSupport(await jsonWithCatalogETag<BackendsResponse>("/api/backends")),
  });
}

export interface CreateBackendRequest {
  backend_id: string;
  name: string;
  type: BackendType;
  connect_native_configuration?: boolean;
}

// useCreateBackend adds exactly one backend through the item-scoped create
// (TS-03.R23). It deliberately does NOT invalidate the backends query: the
// Settings editor merges the created card into its draft, so an unrelated
// unsaved edit is never discarded by a background refetch (FS-04.R40).
export function useCreateBackend() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (req: CreateBackendRequest) =>
      jsonWithCatalogETag<CreateBackendResponse>("/api/backends", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(req),
      }),
    // A create-and-connect binds the source server-side, so the already-mounted
    // global config-source query (a sibling backend's panel) is now stale and
    // would render the new backend as unbound with a "Use my … configuration"
    // action (FS-08.A11, TS-03.R23, INV §1/§10). Invalidate that query — but not
    // the backends query, whose refetch must not re-seed the draft. The literal
    // key mirrors configSourcesKey() to avoid a config↔configSources import cycle.
    onSuccess: (res) => {
      if (res.connection?.status === "connected") {
        void qc.invalidateQueries({ queryKey: ["config-sources"] });
      }
    },
  });
}

export function usePutBackends() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ catalogEtag, ...data }: CatalogETagged<BackendsConfig>) =>
      withBackendSupport(await jsonWithCatalogETag<BackendsResponse>("/api/backends", {
        method: "PUT",
        headers: { "Content-Type": "application/json", "If-Match": catalogEtag ?? "" },
        body: JSON.stringify(editableBackendsConfig(data)),
      })),
    onSuccess: () => qc.invalidateQueries({ queryKey: QUERY_KEYS.backends }),
  });
}

// useRefreshProvider runs Refresh provider for one saved backend/model
// (TS-03.R53). It needs the saved catalog's ETag, so it is only offered when
// the Settings draft has no unsaved edits. On success it refreshes the catalog
// and onboarding queries; the caller decides how to fold models into its draft.
export function useRefreshProvider() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ backendId, modelId, catalogEtag, checkOnly, backend }: { backendId: string; modelId?: string; catalogEtag?: string; checkOnly?: boolean; backend?: Backend }) => {
      const res = await jsonWithCatalogETag<unknown>(`/api/backends/${encodeURIComponent(backendId)}/refresh-provider`, {
        method: "POST",
        headers: { "Content-Type": "application/json", "If-Match": catalogEtag ?? "" },
        body: JSON.stringify({ ...(modelId ? { model_id: modelId } : {}), ...(checkOnly ? { check_only: true } : {}), ...(backend ? { backend } : {}) }),
      });
      return { ...refreshProviderResponseSchema.parse(res), catalogEtag: res.catalogEtag };
    },
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: QUERY_KEYS.backends });
      void qc.invalidateQueries({ queryKey: QUERY_KEYS.config });
    },
  });
}

// ---- Config / onboarding ----

export function useConfig() {
  return useQuery({
    queryKey: QUERY_KEYS.config,
    queryFn: async () => {
      const config = await json<Config>("/api/config");
      return {
        ...config,
        auto_continue: configSchema.shape.auto_continue.parse((config as Partial<Config>).auto_continue),
      };
    },
    refetchInterval: 10_000, // poll for onboarding state changes
  });
}

export function usePutConfig() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (data: Partial<Pick<Config, "onboarding_complete" | "default_project" | "default_role" | "appearance_skin" | "task_concurrency" | "auto_continue" | "skip_permissions">> & {
      notifications?: Partial<Config["notifications"]>;
      onboarding_backend?: string;
      onboarding_catalog_etag?: string;
      onboarding_default_project?: string;
    }) =>
      json<Config>("/api/config", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(data),
      }),
    onSuccess: () => qc.invalidateQueries({ queryKey: QUERY_KEYS.config }),
  });
}

// ---- Launch (New Agent) ----

export interface LaunchParams {
  config_source_revision?: string;
  name?: string;
  role: string;
  project: string;
  backend?: string;
  model?: string;
  effort?: string;
  fast?: boolean;
  interface: "chat" | "terminal";
  group?: string;
}

export function useLaunchAgent() {
  return useMutation({
    mutationFn: (params: LaunchParams) =>
      json<{ agent: { agent_id: string; name: string }; worktree?: WorktreeStartNotice }>("/api/sessions", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(params),
      }).then((resp) => reportWorktreeRecreated(resp.agent.agent_id, expectCreatedAgent(resp))),
  });
}

// Shared QueryClient for the app (singleton).
export const queryClient = new QueryClient({
  defaultOptions: {
    queries: { staleTime: 5_000, retry: 1 },
  },
});
