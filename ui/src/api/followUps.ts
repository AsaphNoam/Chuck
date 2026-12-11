import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

// Follow-ups (FS-23, TS-16.R4): one canonical project collection. Both desktop
// views read the same query, so counts and lists agree (TS-16.R6).

export type FollowUpSource = {
  source_id: string;
  ordinal: number;
  label: string;
  kind: "passage" | "file" | "annotation" | "conversation";
  excerpt: string;
  agent_id?: string;
  seq_from?: number;
  seq_to?: number;
  path?: string;
  line_from?: number;
  line_to?: number;
};

export type FollowUpGeneration = {
  state: "none" | "pending" | "running" | "failed" | "completed" | "superseded" | "interrupted";
  error?: string;
  route?: string;
};

export type FollowUp = {
  item_id: string;
  collection_id: string;
  origin_agent_id: string;
  origin_name: string;
  revision: number;
  status: "open" | "resolved";
  title: string;
  description: string;
  capture_selection?: string;
  capture_instruction?: string;
  capture_input?: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  generation: FollowUpGeneration;
  sources: FollowUpSource[] | null;
};

export type FollowUpPage = {
  collection: { collection_id: string; project: string; title: string };
  items: FollowUp[];
  open_counts: Record<string, number>;
  open_total: number;
};

export type FollowUpSourceInput = Omit<FollowUpSource, "source_id" | "ordinal">;

export type FollowUpCapture = {
  request_id: string;
  origin_agent_id: string;
  selection?: string;
  instruction?: string;
  input?: string;
  sources?: FollowUpSourceInput[];
};

export type FollowUpUpdate = {
  request_id: string;
  expected_revision: number;
  title?: string;
  description?: string;
  status?: "open" | "resolved";
  add_sources?: FollowUpSourceInput[];
  retry?: boolean;
};

export type FollowUpError = Error & { status?: number; code?: string; details?: { code?: string; current?: FollowUp } };

export const FOLLOW_UP_QUERY_KEYS = {
  all: ["follow-ups"] as const,
  project: (project: string) => ["follow-ups", project] as const,
};

export const newRequestId = () => (typeof crypto !== "undefined" && "randomUUID" in crypto
  ? crypto.randomUUID()
  : `${Date.now()}-${Math.random().toString(36).slice(2)}`);

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const response = await fetch(url, init);
  if (!response.ok) {
    let message = `${response.status} ${response.statusText}`;
    let code = "";
    let details: FollowUpError["details"];
    try {
      const body = await response.json() as { error?: { code?: string; message?: string; details?: FollowUpError["details"] } };
      code = body.error?.code ?? "";
      details = body.error?.details;
      if (body.error?.message) message = body.error.message;
    } catch { /* keep the status line */ }
    throw Object.assign(new Error(message), { status: response.status, code, details }) as FollowUpError;
  }
  return await response.json() as T;
}

/**
 * A follow-up scope is an active project slug, or a retained collection named
 * by {@link collectionScope} when its project definition is gone or replaced
 * (TS-16.R4). Hooks and query keys take either form.
 */
const COLLECTION_SCOPE = "collection:";
export const collectionScope = (collectionId: string) => `${COLLECTION_SCOPE}${collectionId}`;
const scopeQuery = (scope: string) => scope.startsWith(COLLECTION_SCOPE)
  ? `collection=${encodeURIComponent(scope.slice(COLLECTION_SCOPE.length))}`
  : `project=${encodeURIComponent(scope)}`;

export const listFollowUps = (scope: string) =>
  request<FollowUpPage>(`/api/follow-ups?${scopeQuery(scope)}`);

export const createFollowUp = (body: FollowUpCapture) => request<FollowUp>("/api/follow-ups", {
  method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
});

export const updateFollowUp = (itemId: string, body: FollowUpUpdate) => request<FollowUp>(`/api/follow-ups/${encodeURIComponent(itemId)}`, {
  method: "PATCH", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
});

const generating = (page: FollowUpPage | undefined) =>
  Boolean(page?.items.some((item) => item.generation.state === "pending" || item.generation.state === "running"));

/** The project's follow-ups; refreshes while a formulation is in flight. */
export function useFollowUps(project: string | undefined) {
  return useQuery({
    queryKey: FOLLOW_UP_QUERY_KEYS.project(project ?? ""),
    queryFn: () => listFollowUps(project!),
    enabled: Boolean(project),
    refetchInterval: (query) => (generating(query.state.data) ? 1500 : false),
  });
}

export function useFollowUpMutations(project: string | undefined) {
  const client = useQueryClient();
  const settle = () => client.invalidateQueries({ queryKey: FOLLOW_UP_QUERY_KEYS.project(project ?? "") });
  const create = useMutation({ mutationFn: createFollowUp, onSettled: settle });
  const update = useMutation({
    mutationFn: ({ itemId, body }: { itemId: string; body: FollowUpUpdate }) => updateFollowUp(itemId, body),
    onSettled: settle,
  });
  return { create, update };
}

// ---- Revisit (FS-23.R5, TS-16.R10/R11) ----

export type FollowUpRevisitState = "prepared" | "launching" | "launched" | "sending" | "uncertain" | "delivered" | "discarded";

/** The server's receipt for one revisit command; it owns recovery. */
export type FollowUpRevisit = {
  collection_id: string;
  request_id: string;
  item_ids: string[];
  instructions: string;
  target_kind: "source" | "agent" | "new";
  target_agent_id?: string;
  target_name?: string;
  body: string;
  state: FollowUpRevisitState;
  delivery?: string;
  error?: string;
  created_at: string;
  updated_at: string;
};

export type FollowUpRevisitLaunch = { role: string; name?: string; backend?: string; model?: string; effort?: string; fast?: boolean; group?: string };

export type FollowUpRevisitRequest = {
  request_id: string;
  collection_id?: string;
  items?: { item_id: string; expected_revision: number }[];
  instructions?: string;
  target?: { kind: "source" | "agent" | "new"; agent_id?: string };
  launch?: FollowUpRevisitLaunch;
  /** Continue the recorded command by request id alone. */
  resume?: boolean;
};

export const sendFollowUpRevisit = (body: FollowUpRevisitRequest) => request<FollowUpRevisit>("/api/follow-ups/revisits", {
  method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body),
});

export const listFollowUpRevisits = (scope: string) =>
  request<{ collection_id: string; revisits: FollowUpRevisit[] }>(`/api/follow-ups/revisits?${scopeQuery(scope)}`);

export const discardFollowUpRevisit = (collectionId: string, requestId: string) =>
  request<FollowUpRevisit>(`/api/follow-ups/revisits/${encodeURIComponent(requestId)}?collection=${encodeURIComponent(collectionId)}`, { method: "DELETE" });

/** Unsettled revisit commands; reopening Revisit reconciles them first. */
export function useFollowUpRevisits(scope: string | undefined) {
  return useQuery({
    queryKey: [...FOLLOW_UP_QUERY_KEYS.project(scope ?? ""), "revisits"],
    queryFn: () => listFollowUpRevisits(scope!),
    enabled: Boolean(scope),
  });
}

// ---- Retained collections (TS-16.R4) ----

export type FollowUpCollectionSummary = {
  collection_id: string;
  project: string;
  title: string;
  created_at: string;
  /** Belongs to the project definition that currently uses this slug. */
  active: boolean;
  open_total: number;
  item_total: number;
};

export const listFollowUpCollections = () =>
  request<{ collections: FollowUpCollectionSummary[] }>("/api/follow-ups/collections");

export function useFollowUpCollections() {
  return useQuery({ queryKey: [...FOLLOW_UP_QUERY_KEYS.all, "collections"], queryFn: listFollowUpCollections });
}
