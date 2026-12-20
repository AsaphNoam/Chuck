import { useEffect, useRef } from "react";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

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
  /** Conversation revision a transcript source was saved under (TS-16.R3). */
  history_revision?: number;
  /** A list entry's shortened excerpt; read the item for the exact evidence. */
  excerpt_truncated?: boolean;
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
  /** Lists carry a bounded prefix of the sources; the item read carries all (TS-16.R4). */
  sources: FollowUpSource[] | null;
  source_count?: number;
};

export type FollowUpPage = {
  collection: { collection_id: string; project: string; title: string };
  items: FollowUp[];
  open_counts: Record<string, number>;
  open_total: number;
  next_after?: string;
  /** Active project scope only: unarchived chats bound to this collection,
   * the roster a new item may be attributed to while running (TS-16.R9). */
  origin_agents?: string[];
};

export type FollowUpSourceInput = Omit<FollowUpSource, "source_id" | "ordinal" | "history_revision">;

/**
 * A chat capture names its origin; a project-wide item names the project and
 * its finished prose. The project view names both, so the server admits only a
 * running chat of that project's current collection.
 */
export type FollowUpCapture = {
  request_id: string;
  origin_agent_id?: string;
  project?: string;
  title?: string;
  description?: string;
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

export type FollowUpError = Error & { status?: number; code?: string; details?: { code?: string; current?: FollowUp; items?: FollowUp[]; revisit?: FollowUpRevisit } };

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
export const isCollectionScope = (scope: string) => scope.startsWith(COLLECTION_SCOPE);
const scopeQuery = (scope: string) => scope.startsWith(COLLECTION_SCOPE)
  ? `collection=${encodeURIComponent(scope.slice(COLLECTION_SCOPE.length))}`
  : `project=${encodeURIComponent(scope)}`;

export const readFollowUp = (itemId: string) =>
  request<FollowUp>(`/api/follow-ups/${encodeURIComponent(itemId)}`);

/** Server check of a retained source against current history (FS-23.R4, TS-16.R3). Only exact may be revealed as the source. */
export type FollowUpSourceMatch = { source_id: string; state: "exact" | "superseded" | "missing" | "moved" | "unverified" };

export const matchFollowUpSource = (itemId: string, sourceId: string) =>
  request<FollowUpSourceMatch>(`/api/follow-ups/${encodeURIComponent(itemId)}/sources/${encodeURIComponent(sourceId)}/match`);

export const listFollowUps = (scope: string, options: { after?: string; origin?: string; status?: "open"; limit?: number; formulating?: boolean } = {}) => {
  const params = new URLSearchParams(scopeQuery(scope));
  if (options.formulating) params.set("formulating", "1");
  if (options.after) params.set("after", options.after);
  if (options.origin) params.set("origin", options.origin);
  if (options.status) params.set("status", options.status);
  if (options.limit) params.set("limit", String(options.limit));
  return request<FollowUpPage>(`/api/follow-ups?${params}`);
};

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
    queryFn: () => listFollowUps(project!, { limit: 1 }),
    enabled: Boolean(project),
    refetchInterval: (query) => (generating(query.state.data) ? 1500 : false),
  });
}

const FORMULATING_PAGE = 50;
const formulationKey = (item: FollowUp) => `${item.item_id}:${item.revision}:${item.generation.state}`;

/**
 * Lists load bounded pages; dashboard count reads never fetch all history.
 * While a loaded item formulates, one bounded page of formulating items is
 * polled instead of every loaded page; the pages are read again only when an
 * item leaves that page or changes there (ARCH-POST028-17, TS-16.R4).
 */
export function useFollowUpPages(project: string, origin?: string, status?: "open") {
  const client = useQueryClient();
  const pagesKey = [...FOLLOW_UP_QUERY_KEYS.project(project), "pages", origin ?? "", status ?? ""];
  const pages = useInfiniteQuery({
    queryKey: pagesKey,
    queryFn: ({ pageParam }) => listFollowUps(project, { after: pageParam, origin, status }),
    initialPageParam: "",
    getNextPageParam: (page, _pages, previous) => page.next_after && page.next_after !== previous ? page.next_after : undefined,
  });
  const loaded = (pages.data?.pages ?? []).flatMap((page) => page.items).filter((item) => item.generation.state === "pending" || item.generation.state === "running");
  const formulating = useQuery({
    queryKey: [...FOLLOW_UP_QUERY_KEYS.project(project), "formulating", origin ?? ""],
    queryFn: () => listFollowUps(project, { origin, formulating: true, limit: FORMULATING_PAGE }),
    enabled: loaded.length > 0,
    refetchInterval: 1500,
  });
  const loadedKeys = loaded.map(formulationKey).join(",");
  const seen = useRef<{ pages: string; polled: Set<string> } | null>(null);
  useEffect(() => {
    const data = formulating.data;
    if (!data || !loadedKeys) return;
    const polled = new Set(data.items.map(formulationKey));
    const polledIds = new Set(data.items.map((item) => item.item_id));
    const previous = seen.current?.pages === loadedKeys ? seen.current.polled : undefined;
    seen.current = { pages: loadedKeys, polled };
    // Compare loaded formulating items with the polled page: one that changed
    // there, or left a complete page, has settled. Items beyond a truncated
    // page compare only once they were polled.
    const settled = loadedKeys.split(",").some((key) => {
      const id = key.slice(0, key.indexOf(":"));
      if (polledIds.has(id)) return !polled.has(key);
      return !data.next_after || Boolean(previous && [...previous].some((entry) => entry.startsWith(`${id}:`)));
    });
    if (settled) void client.invalidateQueries({ queryKey: pagesKey, exact: true });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [formulating.data, loadedKeys]);
  return pages;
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

export const listFollowUpRevisits = (scope: string, requestId?: string) =>
  request<{ collection_id: string; revisits: FollowUpRevisit[] }>(`/api/follow-ups/revisits?${scopeQuery(scope)}${requestId ? `&request_id=${encodeURIComponent(requestId)}` : ""}`);

export const discardFollowUpRevisit = (collectionId: string, requestId: string) =>
  request<FollowUpRevisit>(`/api/follow-ups/revisits/${encodeURIComponent(requestId)}?collection=${encodeURIComponent(collectionId)}`, { method: "DELETE" });

/** Unsettled revisit commands; reopening Revisit reconciles them first. */
export function useFollowUpRevisits(scope: string | undefined, requestId?: string) {
  return useQuery({
    queryKey: [...FOLLOW_UP_QUERY_KEYS.project(scope ?? ""), "revisits", requestId ?? ""],
    queryFn: () => listFollowUpRevisits(scope!, requestId),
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
